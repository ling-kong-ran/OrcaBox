package packer

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLockedNPMPlanAndFallback(t *testing.T) {
	root := lockedPackage{Version: "2.3.4", Resolved: "https://registry.npmjs.org/@scope/tool/-/tool-2.3.4.tgz", Integrity: "sha512-" + sha512b64([]byte("pkg"))}
	dep := lockedPackage{Version: "1.0.0", Resolved: "https://registry.npmjs.org/util/-/util-1.0.0.tgz", Integrity: "sha512-" + sha512b64([]byte("dep"))}
	lock := struct {
		LockfileVersion int
		Packages        map[string]lockedPackage
	}{3, map[string]lockedPackage{
		"node_modules/@scope/tool":                   root,
		"node_modules/@scope/tool/node_modules/util": dep, "node_modules/util": dep,
	}}
	raw, err := json.Marshal(lock)
	if err != nil {
		t.Fatal(err)
	}
	pkg := npmPackage{Name: "@scope/tool", Version: root.Version}
	pkg.Dist.Integrity = root.Integrity
	plan, err := lockedPlan(raw, pkg)
	if err != nil || len(plan) != 2 {
		t.Fatalf("unexpected resolution: %v", err)
	}
	seen := map[string]bool{}
	paths := 0
	for _, item := range plan {
		if seen[item.key] || len(item.key) != 128 || !validAssetKey(item.key) {
			t.Fatal("duplicate or invalid SHA-512")
		}
		seen[item.key] = true
		for _, dir := range item.roots {
			entry := lock.Packages[dir]
			if entry.Resolved != item.url || entry.Version != item.version || !strings.HasPrefix(item.url, "https://registry.npmjs.org/") {
				t.Fatalf("unexpected lock resolution %+v", item)
			}
			paths++
		}
	}
	if paths != len(lock.Packages) {
		t.Fatalf("mapped %d of %d paths", paths, len(lock.Packages))
	}
	for _, mode := range []string{"name", "version", "integrity"} {
		t.Run(mode, func(t *testing.T) {
			next := pkg
			switch mode {
			case "name":
				next.Name = "@example/other"
			case "version":
				next.Version += "-changed"
			case "integrity":
				next.Dist.Integrity = "sha512-" + sha512b64([]byte("different content"))
			}
			if matched, err := lockedPlan(raw, next); len(matched) != 0 || err != nil {
				t.Fatalf("did not fall back to npm: %v, %v", matched, err)
			}
		})
	}
}

func TestLockedNPMPlanValidation(t *testing.T) {
	root := lockedPackage{Version: "1.0.0", Resolved: "https://registry.npmjs.org/root/-/root-1.0.0.tgz", Integrity: "sha512-" + sha512b64([]byte("root"))}
	lib := lockedPackage{Version: "1.1.0", Resolved: "https://registry.npmjs.org/lib/-/lib-1.1.0.tgz", Integrity: "sha512-" + sha512b64([]byte("lib"))}
	pkg := npmPackage{Name: "root", Version: root.Version}
	pkg.Dist.Integrity = root.Integrity
	plan := func(name string, dep lockedPackage) ([]npmTarball, error) {
		data, err := json.Marshal(map[string]any{"lockfileVersion": 3, "packages": map[string]lockedPackage{
			"node_modules/root": root, "node_modules/lib": lib, name: dep,
		}})
		if err != nil {
			t.Fatal(err)
		}
		return lockedPlan(data, pkg)
	}
	const nested = "node_modules/root/node_modules/lib"
	items, err := plan(nested, lib)
	if err != nil || len(items) != 2 || !slices.Equal(items[0].roots, []string{"node_modules/lib", nested}) {
		t.Fatalf("lost nested path or duplicate resource: %+v %v", items, err)
	}
	for _, modify := range []func(*lockedPackage){
		func(p *lockedPackage) { p.Dev = true },
		func(p *lockedPackage) { p.Optional = true },
		func(p *lockedPackage) { p.InBundle = true },
		func(p *lockedPackage) { p.OS = []string{"linux"} },
		func(p *lockedPackage) { p.CPU = []string{"arm64"} },
		func(p *lockedPackage) { p.Libc = []string{"musl"} },
		func(p *lockedPackage) { p.OptionalDependencies = map[string]string{"platform": "1.0.0"} },
	} {
		dep := lib
		modify(&dep)
		if got, err := plan(nested, dep); err != nil || len(got) != 0 {
			t.Fatalf("expected npm fallback for %+v", dep)
		}
	}
	for _, key := range []string{"../lib", "node_modules/../lib", "node_modules/user/lib", "node_modules/@x/lib"} {
		if _, err := plan(key, lib); err == nil {
			t.Errorf("accepted unsafe or mismatched path %q", key)
		}
	}
	for _, modify := range []func(*lockedPackage){
		func(p *lockedPackage) { p.Resolved = "https://other.invalid/lib.tgz" },
		func(p *lockedPackage) { p.Version = "../unsafe" },
		func(p *lockedPackage) { p.Integrity = "sha512-YQ==" },
		func(p *lockedPackage) { p.Integrity = root.Integrity },
	} {
		dep := lib
		modify(&dep)
		if _, err := plan(nested, dep); err == nil {
			t.Fatalf("accepted unsafe dependency %+v", dep)
		}
	}
}

func lockedTestTar(t *testing.T, name string) (npmTarball, []byte) {
	t.Helper()
	data := tgz(t, map[string]string{
		"package/package.json": fmt.Sprintf(`{"name":%q,"version":"1.0.0","bin":"main.js"}`, name),
		"package/main.js":      "inert fixture " + name,
	})
	return npmTarball{
		name: name, version: "1.0.0", url: "https://registry.npmjs.org/" + name + "/-/" + name + "-1.0.0.tgz",
		key: fmt.Sprintf("%x", sha512.Sum512(data)), roots: []string{"node_modules/" + name},
	}, data
}

func legacyTestPath(cache, key string) string {
	return filepath.Join(cache, "npm", "_cacache", "content-v2", "sha512", key[:2], key[2:4], key[4:])
}

func lockedReply(r *http.Request, data []byte, offset int) *http.Response {
	res := &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(bytes.NewReader(data[offset:])), ContentLength: int64(len(data) - offset)}
	if offset != 0 {
		res.StatusCode = 206
		res.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, len(data)-1, len(data)))
	}
	return res
}

func TestLockedNPMReuseLegacyTarballs(t *testing.T) {
	req := request(t)
	first, a := lockedTestTar(t, "example")
	second, b := lockedTestTar(t, "util")
	third, c := lockedTestTar(t, "types")
	plan := []npmTarball{first, second, third}
	asset := func(key string) string { return filepath.Join(req.CacheDir, "assets", key) }
	old := func(key string) string { return legacyTestPath(req.CacheDir, key) }
	writeDownloadFile(t, old(first.key), a)
	writeDownloadFile(t, asset(first.key), []byte("corrupt asset"))
	writeDownloadFile(t, partialPath(req.CacheDir, first.key), a[:8])
	writeDownloadFile(t, old(second.key), []byte("bad npm data"))
	writeDownloadFile(t, partialPath(req.CacheDir, second.key), b[:16])
	writeDownloadFile(t, asset(third.key), c)
	var calls atomic.Int32
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.String() != second.url || r.Header.Get("Range") != "bytes=16-" || r.Header.Get("Accept-Encoding") != "identity" {
			t.Errorf("unexpected request %s %q", r.URL, r.Header.Get("Range"))
			return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
		}
		return lockedReply(r, b, 16), nil
	})}
	worker := transferBuilder(req.CacheDir, client)
	worker.percent, worker.itemEnd = 20, 80
	if err := worker.beginCheckpoint(req); err != nil {
		t.Fatal(err)
	}
	var last string
	worker.progress = func(percent int, _, line string) {
		if percent < 20 || percent >= 80 {
			t.Errorf("progress out of range %d", percent)
		}
		last = line
	}
	if err := worker.fetchDependencies("@scope/tool", plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(last, "复用 2 个") || calls.Load() != 1 {
		t.Errorf("unexpected reuse: %s, requests %d", last, calls.Load())
	}
	assertDownloadFile(t, asset(first.key), a)
	assertDownloadFile(t, asset(second.key), b)
	assertDownloadFile(t, asset(third.key), c)
	assertDownloadFile(t, old(first.key), a)
	assertDownloadFile(t, old(second.key), []byte("bad npm data"))
	assertDownloadFile(t, partialPath(req.CacheDir, first.key), a[:8])
	assertNoDownloadFile(t, partialPath(req.CacheDir, second.key))
	if p := Pending(req.CacheDir); p == nil || p.DownloadedBytes != int64(len(a)+len(b)+len(c)) {
		t.Fatalf("pending count did not prefer complete assets: %+v", p)
	}
	// Prove the recovered bytes enter the same checked, reusable archive.
	pkg := npmPackage{Name: first.name, Version: first.version, Bin: json.RawMessage(`"main.js"`)}
	pkg.Dist.Integrity = "sha512-" + sha512b64(a)
	worker.target = platform{"windows", "amd64"}
	_, err := worker.packNPMBundle(worker.npmCacheBase(pkg, true), pkg, func(z *zip.Writer, bundle *npmBundle) error {
		return worker.writeDependencies(z, bundle, plan, []byte("{}"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if !worker.restoreNPM(t.TempDir(), pkg) {
		t.Fatal("verified archive was not reusable")
	}
	if err := worker.fetchDependencies("@scope/tool", plan); err != nil || !strings.Contains(last, "复用 3 个") || calls.Load() != 1 {
		t.Fatalf("warm reuse failed %s (%d calls): %v", last, calls.Load(), err)
	}
	files, err := os.ReadDir(filepath.Join(req.CacheDir, "assets"))
	if err != nil || len(files) != len(plan) {
		t.Fatalf("left a temporary import behind: %v %v", files, err)
	}
}

type stalledDependency struct {
	ctx   context.Context
	start chan<- struct{}
}

func (s stalledDependency) Read([]byte) (int, error) {
	s.start <- struct{}{}
	<-s.ctx.Done()
	return 0, s.ctx.Err()
}

func TestLockedNPMInterruptAndResume(t *testing.T) {
	req := request(t)
	first, a := lockedTestTar(t, "one")
	second, b := lockedTestTar(t, "two")
	third, c := lockedTestTar(t, "three")
	plan := []npmTarball{first, second, third}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	blocked, completed := make(chan struct{}, 2), make(chan struct{}, 1)
	var calls atomic.Int32
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.String() == first.url {
			return lockedReply(r, a, 0), nil
		}
		data := b
		if r.URL.String() == third.url {
			data = c
		}
		res := lockedReply(r, data, 0)
		res.Body = io.NopCloser(io.MultiReader(bytes.NewReader(data[:19]), stalledDependency{r.Context(), blocked}))
		return res, nil
	})}
	worker := transferBuilder(req.CacheDir, client)
	worker.ctx = ctx
	worker.progress = func(_ int, _, line string) {
		if strings.Contains(line, "1 / 3") {
			select {
			case completed <- struct{}{}:
			default:
			}
		}
	}
	if err := worker.beginCheckpoint(req); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- worker.fetchDependencies("@scope/tool", plan) }()
	for _, signal := range []chan struct{}{blocked, blocked, completed} {
		select {
		case <-signal:
		case err := <-done:
			t.Fatalf("first batch ended early: %v", err)
		case <-ctx.Done():
			t.Fatal("downloads did not run concurrently")
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || calls.Load() != 3 {
		t.Fatalf("unexpected interrupted result %v (%d calls)", err, calls.Load())
	}
	assertDownloadFile(t, filepath.Join(req.CacheDir, "assets", first.key), a)
	assertDownloadFile(t, partialPath(req.CacheDir, second.key), b[:19])
	assertDownloadFile(t, partialPath(req.CacheDir, third.key), c[:19])
	next := transferBuilder(req.CacheDir, &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Header.Get("Range") != "bytes=19-" || r.URL.String() == first.url {
			t.Error("resumed an already-complete file or redownloaded the prefix")
			return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
		}
		if r.URL.String() == second.url {
			return lockedReply(r, b, 19), nil
		}
		return lockedReply(r, c, 19), nil
	})})
	if err := next.beginCheckpoint(req); err != nil {
		t.Fatal(err)
	}
	if p := Pending(req.CacheDir); p == nil || p.DownloadedBytes != int64(len(a)+2*19) {
		t.Fatalf("lost completed assets or HTTP prefixes: %+v", p)
	}
	if err := next.fetchDependencies("@scope/tool", plan); err != nil || calls.Load() != 5 {
		t.Fatalf("resume result %v (%d calls)", err, calls.Load())
	}
	for i, data := range [][]byte{a, b, c} {
		assertDownloadFile(t, filepath.Join(req.CacheDir, "assets", plan[i].key), data)
		assertNoDownloadFile(t, partialPath(req.CacheDir, plan[i].key))
	}
}

func TestLockedNPMLegacyCacheBoundaries(t *testing.T) {
	item, data := lockedTestTar(t, "private")
	for _, kind := range []string{"user cache", "hardlink", "symlink", "npm link", "nested link"} {
		t.Run(kind, func(t *testing.T) {
			dir, outside := t.TempDir(), t.TempDir()
			userFile := legacyTestPath(outside, item.key)
			writeDownloadFile(t, userFile, data)
			t.Setenv("npm_config_cache", filepath.Join(outside, "npm"))
			t.Setenv("HOME", outside)
			t.Setenv("USERPROFILE", outside)
			target := legacyTestPath(dir, item.key)
			var err error
			switch kind {
			case "hardlink", "symlink":
				if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
					t.Fatal(err)
				}
				if kind == "hardlink" {
					err = os.Link(userFile, target)
				} else {
					err = os.Symlink(userFile, target)
				}
			case "npm link":
				err = os.Symlink(filepath.Join(outside, "npm"), filepath.Join(dir, "npm"))
			case "nested link":
				if err = os.MkdirAll(filepath.Dir(filepath.Dir(target)), 0700); err != nil {
					t.Fatal(err)
				}
				err = os.Symlink(filepath.Dir(userFile), filepath.Dir(target))
			}
			if err != nil {
				t.Skipf("links unavailable: %v", err)
			}
			var calls atomic.Int32
			worker := transferBuilder(dir, &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				return lockedReply(r, data, 0), nil
			})})
			if err := worker.fetchDependencies("@scope/tool", []npmTarball{item}); err != nil || calls.Load() != 1 {
				t.Fatalf("accepted an external cache reference, %d calls (%v)", calls.Load(), err)
			}
			assertDownloadFile(t, userFile, data)
			assertDownloadFile(t, filepath.Join(dir, "assets", item.key), data)
		})
	}
}

func TestLockedNPMBadBytesNeverPublished(t *testing.T) {
	dir := t.TempDir()
	item, good := lockedTestTar(t, "damaged")
	bad := bytes.Clone(good)
	bad[len(bad)-1] ^= 1
	old := legacyTestPath(dir, item.key)
	writeDownloadFile(t, old, bad)
	worker := transferBuilder(dir, &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		return lockedReply(r, bad, 0), nil
	})})
	if err := worker.fetchDependencies("@scope/tool", []npmTarball{item}); err == nil {
		t.Fatal("accepted corrupt bytes from the legacy cache or the registry")
	}
	files, err := os.ReadDir(filepath.Join(dir, "assets"))
	if err != nil || len(files) != 0 {
		t.Fatalf("left an unverified asset or import file: %v %v", files, err)
	}
	assertDownloadFile(t, old, bad)
	assertNoDownloadFile(t, partialPath(dir, item.key))
}

func TestLockedNPMPendingTracksPromotionsOnce(t *testing.T) {
	req := request(t)
	worker := transferBuilder(req.CacheDir, nil)
	if err := worker.beginCheckpoint(req); err != nil {
		t.Fatal(err)
	}
	a, b := strings.Repeat("a", 128), strings.Repeat("b", 128)
	writeDownloadFile(t, filepath.Join(req.CacheDir, "assets", a), []byte("complete"))
	writeDownloadFile(t, partialPath(req.CacheDir, a), []byte("prefix"))
	writeDownloadFile(t, partialPath(req.CacheDir, b), []byte("part"))
	if err := worker.trackBatch([]string{a, a, b}); err != nil {
		t.Fatal(err)
	}
	if p := Pending(req.CacheDir); p == nil || p.DownloadedBytes != 12 {
		t.Fatalf("one asset counted more than once: %+v", p)
	}
	if err := worker.trackAsset(a); err != nil {
		t.Fatal(err)
	}
	if p := Pending(req.CacheDir); p == nil || p.DownloadedBytes != 8 {
		t.Fatalf("completed bytes lost after promotion: %+v", p)
	}
	if err := worker.trackBatch([]string{"../../outside"}); err != nil {
		t.Fatal(err)
	}
	if p := Pending(req.CacheDir); p != nil {
		t.Fatal("unsafe checkpoint batch accepted")
	}
}
