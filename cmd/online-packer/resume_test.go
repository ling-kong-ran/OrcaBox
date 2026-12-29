package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orcabox/internal/schema"
)

// Run the real headless entry point so each restart gets a new in-memory
// task queue, launcher token and session. Its only upstream is the fixture.
type fixtureTransport struct {
	addr      string
	transport http.Transport
}

func (f *fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	local := r.Clone(r.Context())
	local.Host = r.URL.Host
	local.URL.Scheme, local.URL.Host = "http", f.addr
	return f.transport.RoundTrip(local)
}

type packClient struct {
	t      *testing.T
	client *http.Client
	base   string
	stop   func()
}

func launchPacker(t *testing.T, profile, upstream string) *packClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPackerHTTPResume$", "--", "serve-fixture", profile, upstream)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(func() { cancel(); _ = cmd.Wait() })
	t.Cleanup(stop)
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("packer startup: %v", err)
	}
	u, err := url.Parse(strings.TrimSpace(line))
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" {
		t.Fatal("expected a loopback launcher URL")
	}
	params, err := url.ParseQuery(u.Fragment)
	if err != nil || params.Get("token") == "" {
		t.Fatal("missing launcher token")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Jar: jar, Transport: &http.Transport{}, Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(c.CloseIdleConnections)
	app := &packClient{t, c, "http://" + u.Host + "/api/", stop}
	app.call("POST", "session", map[string]string{"token": params.Get("token")}, 200)
	return app
}

func (a *packClient) call(method, route string, data any, want int) []byte {
	a.t.Helper()
	var body io.Reader
	if data != nil {
		raw, err := json.Marshal(data)
		if err != nil {
			a.t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.base+route, body)
	if err != nil {
		a.t.Fatal(err)
	}
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.client.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		a.t.Fatal(err)
	}
	if res.StatusCode != want {
		a.t.Fatalf("%s %s: expected %d, got %d %s", method, route, want, res.StatusCode, raw)
	}
	if strings.HasSuffix(route, "/events") && !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		a.t.Fatal("expected an SSE progress stream")
	}
	return raw
}

// Decode the wire fields used by the UI independently of server.Bootstrap.
type packState struct {
	TaskID      string              `json:"taskId"`
	PendingPack *schema.PendingPack `json:"pendingPack"`
	OutputDir   string              `json:"defaultOutputDir"`
	CacheBytes  int64               `json:"cacheBytes"`
}

func (a *packClient) bootstrap() packState {
	a.t.Helper()
	var b packState
	if err := json.Unmarshal(a.call("GET", "bootstrap", nil, 200), &b); err != nil {
		a.t.Fatal(err)
	}
	return b
}

func (a *packClient) start(req schema.PackRequest) string {
	a.t.Helper()
	var reply struct {
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(a.call("POST", "pack", req, 200), &reply); err != nil || reply.TaskID == "" {
		a.t.Fatalf("expected a task ID: %v", err)
	}
	return reply.TaskID
}

func (a *packClient) terminal(id, want string) string {
	a.t.Helper()
	events := a.call("GET", "tasks/"+id+"/events", nil, 200)
	var e struct{ Kind, Status, OutputPath string }
	for _, line := range strings.Split(string(events), "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			if err := json.Unmarshal([]byte(data), &e); err != nil {
				a.t.Fatal(err)
			}
		}
	}
	if e.Kind != "pack" || e.Status != want {
		a.t.Fatalf("expected %s, got %s: %s", want, e.Status, events)
	}
	return e.OutputPath
}

func (a *packClient) pauseAt(req schema.PackRequest, at int64) string {
	a.t.Helper()
	id := a.start(req)
	deadline := time.Now().Add(5 * time.Second)
	for {
		b := a.bootstrap()
		if b.TaskID != id {
			a.t.Fatalf("task ended before pause: %s", a.call("GET", "tasks/"+id+"/events", nil, 200))
		}
		if b.PendingPack != nil && b.PendingPack.DownloadedBytes == at {
			return id
		}
		if time.Now().After(deadline) {
			a.t.Fatalf("expected %d partial bytes, got %+v", at, b.PendingPack)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (a *packClient) interrupt(req schema.PackRequest, at int64) *schema.PendingPack {
	a.t.Helper()
	id := a.pauseAt(req, at)
	a.call("DELETE", "pack/pending", nil, http.StatusConflict)
	a.call("DELETE", "cache", nil, http.StatusConflict)
	a.call("POST", "tasks/"+id+"/cancel", nil, 200)
	if p := a.terminal(id, "cancelled"); p != "" {
		a.t.Fatalf("cancel published %q", p)
	}
	b := a.bootstrap()
	p := b.PendingPack
	if b.TaskID != "" || p == nil || p.DownloadedBytes != at || !reflect.DeepEqual(p.PackRequest, req) || !reflect.DeepEqual(p.AgentNames, []string{"Goose"}) {
		a.t.Fatalf("wrong checkpoint after cancellation: %+v", p)
	}
	return p
}

// A non-aligned prefix catches off-by-one Range errors.
const prefixBytes = 384*1024 + 13

type desktopReply struct {
	from, to int  // requested offset and exclusive response end
	pause    bool // wait for cancellation instead of closing a short response
}

func releaseFixture(t *testing.T, desktop []byte, replies ...desktopReply) string {
	t.Helper()
	var zipbuf bytes.Buffer
	z := zip.NewWriter(&zipbuf)
	file, err := z.Create("goose.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(file, "test agent"); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha512.Sum512(desktop)
	const gooseName = "goose-x86_64-pc-windows-msvc.zip"
	const gooseURL = "github.com/aaif-goose/goose/releases/download/v1.0.0/" + gooseName
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Host + r.URL.Path {
		case "orca.dev/docs/agents/supported.md", "orca.dev/docs/agents/native-chat.md":
			// Use the embedded recipes even during a failed background sync.
			w.WriteHeader(http.StatusServiceUnavailable)
		case "github.com/stablyai/orca/releases/latest/download/latest.yml":
			fmt.Fprintf(w, "version: 2.0.0\nfiles:\n  - url: orca-windows-setup.exe\n    sha512: %s\n", base64.StdEncoding.EncodeToString(sum[:]))
		case "github.com/stablyai/orca/releases/download/v2.0.0/orca-windows-setup.exe":
			attempt := int(requests.Add(1))
			if attempt > len(replies) {
				t.Errorf("unexpected desktop request #%d", attempt)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reply := replies[attempt-1]
			want := ""
			if reply.from > 0 {
				want = fmt.Sprintf("bytes=%d-", reply.from)
			}
			if got := r.Header.Get("Range"); got != want {
				t.Errorf("desktop request #%d: Range %q, expected %q", attempt, got, want)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if reply.to == 0 {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(desktop)-reply.from))
			if reply.from > 0 {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", reply.from, len(desktop)-1, len(desktop)))
				w.WriteHeader(http.StatusPartialContent)
			}
			_, _ = w.Write(desktop[reply.from:reply.to])
			if reply.pause {
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}
		case "api.github.com/repos/aaif-goose/goose/releases/latest":
			fmt.Fprintf(w, `{"tag_name":"v1.0.0","assets":[{"name":%q,"browser_download_url":%q,"digest":"sha256:%x"}]}`, gooseName, "https://"+gooseURL, sha256.Sum256(zipbuf.Bytes()))
		case gooseURL:
			_, _ = w.Write(zipbuf.Bytes())
		default:
			t.Errorf("unmocked download %s%s", r.Host, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(func() {
		s.Close()
		if n := int(requests.Load()); n != len(replies) {
			t.Errorf("expected %d asset requests, got %d", len(replies), n)
		}
	})
	return s.Listener.Addr().String()
}

func TestPackerHTTPResume(t *testing.T) {
	if flag.NArg() == 3 && flag.Arg(0) == "serve-fixture" {
		host, _, err := net.SplitHostPort(flag.Arg(2))
		if err != nil || !net.ParseIP(host).IsLoopback() {
			t.Fatal("non-local test upstream")
		}
		http.DefaultTransport = &fixtureTransport{addr: flag.Arg(2)}
		os.Args = []string{os.Args[0], "--headless", "--admin", "--data-dir", flag.Arg(1)}
		main()
		return
	}

	profile := t.TempDir()
	out := filepath.Join(profile, "测试 output")
	desktop := bytes.Repeat([]byte("OrcaBox fixture 1234567890"), 50000)
	addr := releaseFixture(t, desktop,
		desktopReply{to: prefixBytes, pause: true}, // cancelled before restart
		desktopReply{from: prefixBytes, to: len(desktop)},
		desktopReply{to: prefixBytes, pause: true},                        // fresh after clearing cache
		desktopReply{from: prefixBytes, to: 2 * prefixBytes, pause: true}, // record forgotten, cached bytes retained
	)
	req := schema.PackRequest{PackType: "update-agents", TargetOS: "windows", TargetArch: "amd64", AgentIDs: []string{"goose"}, OutputDir: out}
	first := launchPacker(t, profile, addr)
	pending := first.interrupt(req, prefixBytes)
	if entries, err := os.ReadDir(out); err != nil || len(entries) > 0 {
		t.Fatalf("partial output files: %v, %v", entries, err)
	}
	first.stop()

	next := launchPacker(t, profile, addr)
	b := next.bootstrap()
	if b.TaskID != "" || !reflect.DeepEqual(b.PendingPack, pending) {
		t.Fatalf("restart lost checkpoint: %+v", b.PendingPack)
	}
	path := next.terminal(next.start(b.PendingPack.PackRequest), "done")
	if filepath.Dir(path) != out {
		t.Fatalf("unexpected output path %q", path)
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	content, err := fs.ReadFile(z, "orca/orca-windows-setup.exe")
	if err != nil || !bytes.Equal(content, desktop) {
		t.Fatalf("resumed ZIP contains incorrect desktop: %v", err)
	}
	agent, err := fs.ReadFile(z, "agents/goose/goose.exe")
	if err != nil || string(agent) != "test agent" {
		t.Fatalf("resumed ZIP missing selected agent: %v", err)
	}
	b = next.bootstrap()
	if b.PendingPack != nil || b.CacheBytes < int64(len(desktop)) || b.OutputDir != out {
		t.Fatalf("bad completed state: %+v", b)
	}

	// Forgetting removes the request but leaves its prefix reusable.
	next.call("DELETE", "cache", nil, 200)
	next.interrupt(req, prefixBytes)
	next.call("DELETE", "pack/pending", nil, 200)
	b = next.bootstrap()
	if b.PendingPack != nil || b.CacheBytes < prefixBytes {
		t.Fatalf("forget removed cached bytes or kept the request: %+v", b)
	}
	next.interrupt(req, 2*prefixBytes)
	next.call("DELETE", "cache", nil, 200)
	b = next.bootstrap()
	if b.PendingPack != nil || b.CacheBytes != 0 {
		t.Fatalf("clear left stale download data: %+v", b)
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatalf("clear removed published ZIP: %v", err)
	}
}

func TestPackerHTTPNetworkInterruption(t *testing.T) {
	profile := t.TempDir()
	desktop := bytes.Repeat([]byte("interrupted transfer"), 60000)
	addr := releaseFixture(t, desktop,
		desktopReply{to: prefixBytes},                     // connection closes before the promised Content-Length
		desktopReply{from: prefixBytes},                   // automatic retry denied
		desktopReply{from: prefixBytes, to: len(desktop)}, // manual retry succeeds
	)
	req := schema.PackRequest{PackType: "update-agents", TargetOS: "windows", TargetArch: "amd64", AgentIDs: []string{"goose"}, OutputDir: filepath.Join(profile, "output")}
	app := launchPacker(t, profile, addr)
	app.terminal(app.start(req), "error")
	b := app.bootstrap()
	if b.PendingPack == nil || b.PendingPack.DownloadedBytes != prefixBytes || !reflect.DeepEqual(b.PendingPack.PackRequest, req) {
		t.Fatalf("interrupted transfer lost progress: %+v", b.PendingPack)
	}
	app.terminal(app.start(b.PendingPack.PackRequest), "done")
	if app.bootstrap().PendingPack != nil {
		t.Fatal("completed retry left a pending request")
	}
}

func TestPackerHTTPProcessLoss(t *testing.T) {
	profile := t.TempDir()
	desktop := bytes.Repeat([]byte("process stopped mid-response"), 50000)
	addr := releaseFixture(t, desktop,
		desktopReply{to: prefixBytes, pause: true},
		desktopReply{from: prefixBytes, to: len(desktop)},
	)
	req := schema.PackRequest{PackType: "update-agents", TargetOS: "windows", TargetArch: "amd64", AgentIDs: []string{"goose"}, OutputDir: filepath.Join(profile, "output")}
	app := launchPacker(t, profile, addr)
	app.pauseAt(req, prefixBytes)
	app.stop() // no cancellation request, no terminal event or deferred cleanup

	restarted := launchPacker(t, profile, addr)
	b := restarted.bootstrap()
	if b.TaskID != "" || b.PendingPack == nil || b.PendingPack.DownloadedBytes != prefixBytes {
		t.Fatalf("process restart lost its partial file: %+v", b)
	}
	restarted.terminal(restarted.start(b.PendingPack.PackRequest), "done")
}
