package packer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func transferBuilder(cache string, client *http.Client) *builder {
	return &builder{ctx: context.Background(), cache: cache, client: client, progress: func(int, string, string) {}}
}

func writeDownloadFile(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func assertDownloadFile(t *testing.T, name string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s: got %d bytes (%v), want %d exact bytes", filepath.Base(name), len(got), err, len(want))
	}
}

func assertNoDownloadFile(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected file %s: %v", name, err)
	}
}

// A real HTTPS peer closes the stream early on every attempt in the first
// job. The replacement builder has no in-memory state and uses a different
// signed URL. Check both the requested offsets and the bytes transferred.
func TestDownloadResumeAcrossBuilders(t *testing.T) {
	req := request(t)
	req.AgentIDs = []string{"codex"}
	body := bytes.Repeat([]byte("payload\x00\xed\xff"), 35000)
	key := fmt.Sprintf("%x", sha512.Sum512(body))
	cuts := []int{0, 51301, 118183, 180031, len(body)}
	var calls, served atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		if n >= len(cuts) {
			t.Errorf("unexpected request %d", n)
			w.WriteHeader(404)
			return
		}
		start, stop := cuts[n-1], cuts[n]
		path, offset := "/old", ""
		if n == 4 {
			path = "/fresh"
		}
		if start > 0 {
			offset = fmt.Sprintf("bytes=%d-", start)
		}
		if r.URL.Path != path || r.Header.Get("Range") != offset || r.Header.Get("Accept-Encoding") != "identity" {
			t.Errorf("attempt %d: got %s, range %q, encoding %q", n, r.URL.Path, r.Header.Get("Range"), r.Header.Get("Accept-Encoding"))
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)-start))
		if start > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(body)-1, len(body)))
			w.WriteHeader(http.StatusPartialContent)
		}
		served.Add(int64(stop - start))
		if _, err := w.Write(body[start:stop]); err != nil {
			t.Errorf("response %d: %v", n, err)
		}
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 8 * time.Second
	begin := func() *builder {
		b := transferBuilder(req.CacheDir, client)
		if err := b.beginCheckpoint(req); err != nil {
			t.Fatal(err)
		}
		b.progress = func(_ int, msg, line string) {
			if strings.Contains(msg+line, "signed-secret") {
				t.Error("a signed URL leaked into progress")
			}
		}
		return b
	}
	_, err := begin().download("Orca", server.URL+"/old?sig=signed-secret", "sha512:"+key)
	if err == nil || strings.Contains(err.Error(), "signed-secret") || calls.Load() != 3 {
		t.Fatalf("first job: %d requests, %v", calls.Load(), err)
	}
	part := partialPath(req.CacheDir, key)
	asset := filepath.Join(req.CacheDir, "assets", key)
	assertDownloadFile(t, part, body[:cuts[3]])
	assertNoDownloadFile(t, asset)
	raw, err := os.ReadFile(filepath.Join(req.CacheDir, pendingFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"signed-secret", "wiki.internal", "@openai/codex", "技能 文件", key + ".part"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("checkpoint exposed %q", secret)
		}
	}
	next := begin()
	p := Pending(req.CacheDir)
	if p == nil || p.DownloadedBytes != int64(cuts[3]) || !slices.Equal(p.AgentIDs, req.AgentIDs) || !slices.Equal(p.AgentNames, []string{"Codex"}) || len(p.Extras)+len(p.Recipes) != 0 || p.CacheDir != "" {
		t.Fatalf("failed to restore the interrupted selection: %+v", p)
	}
	file, err := next.download("Orca", server.URL+"/fresh?sig=renewed", "sha512:"+key)
	if err != nil || file != asset {
		t.Fatalf("resume: %s %v", file, err)
	}
	assertDownloadFile(t, file, body)
	assertNoDownloadFile(t, part)
	if got, err := begin().download("Orca", server.URL+"/must-not-be-used", "sha512:"+key); err != nil || got != asset {
		t.Fatalf("reuse: %s %v", got, err)
	}
	if calls.Load() != 4 || served.Load() != int64(len(body)) {
		t.Fatalf("requests %d, total delivered %d, want 4 and %d", calls.Load(), served.Load(), len(body))
	}
}

// In-memory replies make malformed or deliberately inconsistent protocol
// responses deterministic, without depending on a particular HTTP server.
type downloadReply struct {
	wantRange                    string
	status                       int
	contentRange, body, encoding string
}

func scriptedClient(t *testing.T, replies ...downloadReply) *http.Client {
	t.Helper()
	calls := 0
	t.Cleanup(func() {
		if calls != len(replies) {
			t.Errorf("got %d requests, expected %d", calls, len(replies))
		}
	})
	return &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if calls == len(replies) {
			t.Fatalf("unexpected request, range %q", r.Header.Get("Range"))
		}
		step := replies[calls]
		calls++
		if got := r.Header.Get("Range"); got != step.wantRange {
			t.Fatalf("request %d: range %q, want %q", calls, got, step.wantRange)
		}
		h := make(http.Header)
		if step.contentRange != "" {
			h.Set("Content-Range", step.contentRange)
		}
		if step.encoding != "" {
			h.Set("Content-Encoding", step.encoding)
		}
		return &http.Response{StatusCode: step.status, Header: h, Body: io.NopCloser(strings.NewReader(step.body)), ContentLength: int64(len(step.body)), Request: r}, nil
	})}
}

const fixtureDownloadURL = "https://download.invalid/asset"

func TestDownloadRangeRecovery(t *testing.T) {
	const full = "abcdefghij"
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(full)))
	get := downloadReply{status: 200, body: full}
	tail := downloadReply{wantRange: "bytes=4-", status: 206, contentRange: "bytes 4-9/10", body: "efghij"}
	denied := downloadReply{wantRange: "bytes=4-", status: 416}
	cases := []struct {
		name, prefix string
		replies      []downloadReply
	}{
		{"server ignores range", "abcd", []downloadReply{{wantRange: "bytes=4-", status: 200, body: full}}},
		{"range not satisfiable", "abcd", []downloadReply{denied, get}},
		{"damaged prefix", "xxxx", []downloadReply{tail, get}},
		{"crash just before promotion", full, nil},
		{"multiple capped segments", "abcd", []downloadReply{
			{wantRange: "bytes=4-", status: 206, contentRange: "bytes 4-5/*", body: "ef"},
			{wantRange: "bytes=6-", status: 206, contentRange: "bytes 6-7/10", body: "gh"},
			{wantRange: "bytes=8-", status: 206, contentRange: "bytes 8-9/10", body: "ij"},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := transferBuilder(t.TempDir(), scriptedClient(t, tc.replies...))
			part := partialPath(b.cache, key)
			writeDownloadFile(t, part, []byte(tc.prefix))
			path, err := b.download("test", fixtureDownloadURL, "sha256:"+key)
			if err != nil {
				t.Fatal(err)
			}
			assertDownloadFile(t, path, []byte(full))
			assertNoDownloadFile(t, part)
		})
	}
}

func TestDownloadInvalidResponsePreservesPrefix(t *testing.T) {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte("abcdefghij")))
	for _, cr := range []string{"", "garbage", "bytes 3-8/10", "bytes 5-10/11", "bytes 4-3/10", "bytes 4-8/10", "bytes 4-9/9", "bytes 4-9/4294967297", "bytes 4-9/99999999999999999999", "bytes 4-9/10"} {
		t.Run(cr, func(t *testing.T) {
			step := downloadReply{wantRange: "bytes=4-", status: 206, contentRange: cr, body: "efghij"}
			if cr == "bytes 4-9/10" {
				step.encoding = "gzip"
			}
			b := transferBuilder(t.TempDir(), scriptedClient(t, step))
			part := partialPath(b.cache, key)
			writeDownloadFile(t, part, []byte("abcd"))
			if _, err := b.download("component", fixtureDownloadURL, key); err == nil {
				t.Fatal("accepted invalid range or encoding")
			}
			assertDownloadFile(t, part, []byte("abcd"))
			assertNoDownloadFile(t, filepath.Join(b.cache, "assets", key))
		})
	}
	t.Run("416 and inaccessible fallback", func(t *testing.T) {
		b := transferBuilder(t.TempDir(), scriptedClient(t, downloadReply{wantRange: "bytes=4-", status: 416}, downloadReply{status: 403}))
		part := partialPath(b.cache, key)
		writeDownloadFile(t, part, []byte("abcd"))
		if _, err := b.download("component", fixtureDownloadURL, key); err == nil {
			t.Fatal("inaccessible fallback succeeded")
		}
		assertDownloadFile(t, part, []byte("abcd"))
	})
}

type interruptRead struct{ cancel context.CancelFunc }

func (r interruptRead) Read([]byte) (int, error) { r.cancel(); return 0, context.Canceled }

func TestDownloadCancellationAndChangedDigest(t *testing.T) {
	req := request(t)
	key := fmt.Sprintf("%x", sha256.Sum256([]byte("abcdefghij")))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		body := io.MultiReader(strings.NewReader("abcd"), interruptRead{cancel})
		return &http.Response{StatusCode: 200, ContentLength: 10, Body: io.NopCloser(body), Request: r}, nil
	})}
	b := transferBuilder(req.CacheDir, client)
	b.ctx = ctx
	if err := b.beginCheckpoint(req); err != nil {
		t.Fatal(err)
	}
	if _, err := b.download("component", fixtureDownloadURL, key); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancel: %d requests, %v", calls, err)
	}
	old := partialPath(req.CacheDir, key)
	assertDownloadFile(t, old, []byte("abcd"))
	if p := Pending(req.CacheDir); p == nil || p.DownloadedBytes != 4 {
		t.Fatalf("bad interrupted byte count: %+v", p)
	}
	req.TargetArch = "arm64"
	next := transferBuilder(req.CacheDir, scriptedClient(t, downloadReply{status: 200, body: "new content"}))
	if err := next.beginCheckpoint(req); err != nil {
		t.Fatal(err)
	}
	if p := Pending(req.CacheDir); p == nil || p.DownloadedBytes != 0 {
		t.Fatalf("different selection inherited previous progress %+v", p)
	}
	changed := fmt.Sprintf("%x", sha256.Sum256([]byte("new content")))
	path, err := next.download("component", fixtureDownloadURL, changed)
	if err != nil {
		t.Fatal(err)
	}
	assertDownloadFile(t, path, []byte("new content"))
	assertDownloadFile(t, old, []byte("abcd"))
	retry := transferBuilder(req.CacheDir, scriptedClient(t, downloadReply{wantRange: "bytes=4-", status: 206, contentRange: "bytes 4-9/10", body: "efghij"}))
	path, err = retry.download("component", fixtureDownloadURL, key)
	if err != nil {
		t.Fatal(err)
	}
	assertDownloadFile(t, path, []byte("abcdefghij"))
}

func TestDownloadCacheLockForgetAndClear(t *testing.T) {
	req := request(t)
	b := transferBuilder(req.CacheDir, nil)
	if err := b.beginCheckpoint(req); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("a", 64)
	if err := b.trackAsset(key); err != nil {
		t.Fatal(err)
	}
	part := partialPath(req.CacheDir, key)
	writeDownloadFile(t, part, []byte("safe"))
	lock, err := lockCache(req.CacheDir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if ClearCache(req.CacheDir) == nil || ForgetPending(req.CacheDir) == nil {
		t.Fatal("locked cache was writable")
	}
	assertDownloadFile(t, part, []byte("safe"))
	if p := Pending(req.CacheDir); p == nil || p.DownloadedBytes != 4 {
		t.Fatalf("pending selection lost while locked %+v", p)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ForgetPending(req.CacheDir); err != nil {
		t.Fatal(err)
	}
	if Pending(req.CacheDir) != nil {
		t.Fatal("job still visible after dismissal")
	}
	assertDownloadFile(t, part, []byte("safe"))
	if err := ClearCache(req.CacheDir); err != nil {
		t.Fatal(err)
	}
	assertNoDownloadFile(t, req.CacheDir)
}

func TestDownloadPartialRefusesLinks(t *testing.T) {
	for _, kind := range []string{"hard link", "symbolic link", "linked directory"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			part := partialPath(dir, strings.Repeat("1", 64))
			target := filepath.Join(t.TempDir(), filepath.Base(part))
			writeDownloadFile(t, target, []byte("must stay unchanged"))
			var err error
			if kind == "linked directory" {
				err = os.Symlink(filepath.Dir(target), filepath.Dir(part))
			} else {
				if err = os.MkdirAll(filepath.Dir(part), 0700); err != nil {
					t.Fatal(err)
				}
				if kind == "hard link" {
					err = os.Link(target, part)
				} else {
					err = os.Symlink(target, part)
				}
			}
			if err != nil {
				t.Skipf("link not supported on this volume: %v", err)
			}
			if f, err := openPartial(part); err == nil {
				f.Close()
				t.Fatal("opened a linked partial for writing")
			}
			assertDownloadFile(t, target, []byte("must stay unchanged"))
		})
	}
}

func TestDownloadUnverifiedBytesAreNeverPublished(t *testing.T) {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte("abcdefghij")))
	b := transferBuilder(t.TempDir(), scriptedClient(t,
		downloadReply{wantRange: "bytes=4-", status: 206, contentRange: "bytes 4-9/10", body: "xxxxxx"},
		downloadReply{status: 200, body: "yyyyyyyyyy"},
	))
	part := partialPath(b.cache, key)
	writeDownloadFile(t, part, []byte("abcd"))
	if _, err := b.download("test", fixtureDownloadURL, key); err == nil {
		t.Fatal("published bytes with an incorrect digest after a clean retry")
	}
	assertNoDownloadFile(t, part)
	assertNoDownloadFile(t, filepath.Join(b.cache, "assets", key))
}

func TestDownloadMalformedCheckpoint(t *testing.T) {
	req := request(t)
	path := filepath.Join(req.CacheDir, pendingFile)
	bad := [][]byte{[]byte("{"), bytes.Repeat([]byte(" "), 1<<20+1)}
	for _, item := range []struct{ dir, key string }{
		{"relative", strings.Repeat("a", 64)},
		{req.OutputDir, "../hidden"},
		{req.OutputDir, strings.Repeat("../", 21) + "a"},
		{req.OutputDir, strings.Repeat("x", 128)},
		{req.OutputDir, strings.Repeat("a", 65)},
	} {
		data, err := json.Marshal(map[string]string{"outputDir": item.dir, "partial": item.key})
		if err != nil {
			t.Fatal(err)
		}
		bad = append(bad, data)
	}
	for i, data := range bad {
		writeDownloadFile(t, path, data)
		if p := Pending(req.CacheDir); p != nil {
			t.Fatalf("accepted unsafe checkpoint %d: %+v", i, p)
		}
	}
	// A broken selection should not block saving a fresh one.
	b := transferBuilder(req.CacheDir, nil)
	if err := b.beginCheckpoint(req); err != nil {
		t.Fatal(err)
	}
	if p := Pending(req.CacheDir); p == nil || p.DownloadedBytes != 0 || p.OutputDir != req.OutputDir {
		t.Fatalf("could not recover from broken selection: %+v", p)
	}
}
