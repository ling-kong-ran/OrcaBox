package packer

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (fn transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestInterruptedTransfer(t *testing.T) {
	for _, mode := range []string{"resume", "restart", "bad range"} {
		t.Run(mode, func(t *testing.T) {
			b, _ := testSource(t, host)
			calls := 0
			b.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				data := "123456789"
				res := &http.Response{StatusCode: 200, Header: make(http.Header), ContentLength: int64(len(data)), Request: req}
				if calls == 1 {
					data = data[:4] // simulate a short body
				} else {
					if req.Header.Get("Range") != "bytes=4-" {
						t.Fatalf("bad range %q", req.Header.Get("Range"))
					}
					if mode != "restart" {
						res.StatusCode = 206
						res.Header.Set("Content-Range", "bytes 4-8/9")
						if mode == "bad range" {
							res.Header.Set("Content-Range", "bytes 3-8/9")
						}
						data = data[4:]
						res.ContentLength = int64(len(data))
					}
				}
				res.Body = io.NopCloser(strings.NewReader(data))
				return res, nil
			})
			file, err := b.download("test", "https://example.com/file", fmt.Sprintf("%x", sha256.Sum256([]byte("123456789"))))
			if calls != 2 {
				t.Errorf("expected two requests, got %d", calls)
			}
			if mode == "bad range" {
				if err == nil {
					t.Fatal("accepted bad continuation")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(file); err != nil || string(data) != "123456789" {
				t.Errorf("got %s (%v)", data, err)
			}
		})
	}
}

func testSource(t *testing.T, p platform) (*builder, fixtures) {
	t.Helper()
	f := fixtures{data: map[string][]byte{}, calls: map[string]int{}}
	b := &builder{ctx: context.Background(), client: &http.Client{Transport: f},
		cache: t.TempDir(), work: t.TempDir(), target: p, releases: map[string]ghRelease{},
		m:        schema.Manifest{Files: map[string]string{}, Runtimes: map[string]schema.Payload{}},
		progress: func(int, string, string) {},
	}
	return b, f
}

func (f fixtures) put(url string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	f.data[url] = data
}

func (f fixtures) asset(repo, tag, name string, payload []byte) {
	url := "github.com/" + repo + "/releases/download/" + tag + "/" + name
	f.data[url] = payload
	f.put("api.github.com/repos/"+repo+"/releases/latest", ghRelease{
		Tag:    tag,
		Assets: []ghAsset{{Name: name, URL: "https://" + url, Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(payload))}},
	})
}

func TestStaticCapture(t *testing.T) {
	for _, id := range []string{"cursor-cli", "antigravity", "kiro", "muse-code"} {
		t.Run(id, func(t *testing.T) {
			b, f := testSource(t, platform{"linux", "arm64"})
			dir := t.TempDir()
			switch id {
			case "cursor-cli":
				raw := "downloads.cursor.com/lab/1.2.3/linux/arm64/agent-cli-package.tar.gz"
				data := tgz(t, map[string]string{"dist/cursor-agent": "cursor"})
				f.data["cursor.com/install"] = []byte("DOWNLOAD_URL=\"https://downloads.cursor.com/lab/1.2.3/$OS/$ARCH/agent-cli-package.tar.gz\"")
				f.data[raw+".sha256"] = []byte(fmt.Sprintf("%x  agent-cli-package.tar.gz", sha256.Sum256(data)))
				f.data[raw] = data
			case "antigravity":
				data := tgz(t, map[string]string{"antigravity": "agy"})
				url := "storage.googleapis.com/antigravity-public/antigravity-cli/1.2.3/package.tar.gz"
				f.put("antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_arm64.json", map[string]any{
					"version": "1.2.3", "url": "https://" + url, "sha512": fmt.Sprintf("%x", sha512.Sum512(data)),
				})
				f.data[url] = data
			case "kiro":
				data := zipped(t, map[string]string{"bin/kiro-cli": "kiro", "bin/kiro-cli-chat": "chat"})
				const root = "prod.download.cli.kiro.dev/stable/"
				f.put(root+"latest/manifest.json", map[string]any{"version": "1.2.3", "packages": []map[string]string{{
					"targetTriple": "aarch64-unknown-linux-gnu", "fileType": "zip", "download": "1.2.3/kiro.zip", "sha256": fmt.Sprintf("%x", sha256.Sum256(data)),
				}}})
				f.data[root+"1.2.3/kiro.zip"] = data
			case "muse-code":
				const base = "lookaside.facebook.com/lookaside/muse/download/?file="
				f.put("api.meta.ai/muse-code/channels/muse-stable", map[string]string{"version": "1.2.3", "state": "public", "manifest_url": "https://" + base + "manifest.json"})
				f.put(base+"manifest.json", map[string]any{
					"version": "1.2.3", "checksum_algorithm": "sha256",
					"artifacts": map[string]any{"aarch64_linux": map[string]string{
						"url": "https://" + base + "muse", "checksum": fmt.Sprintf("%x", sha256.Sum256([]byte("muse"))),
					}},
				})
				f.data[base+"muse"] = []byte("muse")
			}
			x, err := b.capture(dir, id)
			if err != nil {
				t.Fatal(err)
			}
			if !regular(dir, x.entry) || x.version != "1.2.3" {
				t.Fatalf("wrong entry: %+v", x)
			}
		})
	}
}

func TestReleaseArchivePlatforms(t *testing.T) {
	b, f := testSource(t, platform{"windows", "amd64"})
	f.asset("aaif-goose/goose", "v2.5.3", "goose-x86_64-pc-windows-msvc.zip", zipped(t, map[string]string{
		"goose-package/goose.exe": "native", "goose-package/helper.dll": "helper",
	}))
	x, err := b.capture(t.TempDir(), "goose")
	if err != nil || x.version != "2.5.3" || x.entry != "goose-package/goose.exe" {
		t.Fatalf("goose entry: %+v %v", x, err)
	}
	f.asset("oven-sh/bun", "bun-v1.9.0", "bun-windows-x64-baseline.zip", zipped(t, map[string]string{
		"bun-windows-x64-baseline/bun.exe": "bun",
	}))
	if err = b.ensureRuntime("bun"); err != nil {
		t.Fatal(err)
	}
	if got := b.m.Runtimes["bun"]; got.Version != "1.9.0" || got.Entry != "bun.exe" {
		t.Fatalf("bun runtime: %+v", got)
	}
	b.target = platform{"linux", "arm64"}
	f.asset("astral-sh/python-build-standalone", "20270101", "cpython-3.12.42+20270101-aarch64-unknown-linux-gnu-install_only_stripped.tar.gz", tgz(t, map[string]string{
		"python/bin/python3.12":         "python",
		"python/share/terminfo/e/Eterm": "not needed",
		"python/share/terminfo/e/eterm": "case variant",
	}))
	if err = b.ensureRuntime("python"); err != nil {
		t.Fatal(err)
	}
	if got := b.m.Runtimes["python"]; got.Version != "3.12.42" || got.Entry != "bin/python3.12" {
		t.Fatalf("python runtime: %+v", got)
	}
	if err = b.ensureRuntime("python"); err != nil || len(b.sources) != 2 {
		t.Fatalf("duplicate runtime: %v %+v", err, b.sources)
	}
}

func TestPortableWheelEntrypoints(t *testing.T) {
	site := t.TempDir()
	metadata := filepath.Join(site, "my_agent-1.2.3.dist-info")
	if err := os.Mkdir(metadata, 0700); err != nil {
		t.Fatal(err)
	}
	data := "[console_scripts]\nmy-agent = my_agent.cli:main\nhelper = my_agent.init:start\n[other]\nx=other:main\n"
	if err := os.WriteFile(filepath.Join(metadata, "entry_points.txt"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"", "my-agent", "helper"} {
		got, v, err := consoleScript(site, "my-agent", cmd)
		if err != nil || got == "" || cmd != "" && got != cmd || v != "1.2.3" {
			t.Errorf("console script: %q %q %v", got, v, err)
		}
	}
	if _, _, err := consoleScript(site, "my-agent", "x"); err == nil {
		t.Error("non-console entry accepted")
	}
}

func TestUnpackRejectsEscape(t *testing.T) {
	b, _ := testSource(t, host)
	for _, s := range []string{"/tmp/file", "../escape", "a/../../x", "name:stream", "a\\b", "drive:/path", "NUL.bin", "a/b.", "a/?", "a/\nfile", "foo/./bar", "CON"} {
		if safePath(s) {
			t.Errorf("accepted unsafe name %q", s)
		}
	}
	for _, name := range []string{"bad.zip", "bad.tar.gz"} {
		dir := t.TempDir()
		file := filepath.Join(dir, name)
		data := map[string]string{"../escape": "x"}
		var body []byte
		if strings.HasSuffix(name, ".zip") {
			body = zipped(t, data)
		} else {
			body = tgz(t, data)
		}
		if err := os.WriteFile(file, body, 0600); err != nil {
			t.Fatal(err)
		}
		if err := b.unpack(file, name, filepath.Join(dir, "stage"), keepAll); err == nil {
			t.Errorf("accepted unsafe %s", name)
		}
		if _, err := os.Stat(filepath.Join(dir, "escape")); !os.IsNotExist(err) {
			t.Errorf("wrote outside staging area: %v", err)
		}
	}
}

func TestTrustedBinarySourcesAndPlatforms(t *testing.T) {
	if len(artifacts()) < 5 {
		t.Fatal("incomplete catalog")
	}
	for id, r := range artifacts() {
		if !Supported(r.Recipe) {
			t.Fatal("missing source", id)
		}
		for _, field := range []string{"command", "id", "url", "package"} {
			changed := r.Recipe
			switch field {
			case "command":
				changed.Command = "different"
			case "id":
				changed.ID = "custom"
			case "url":
				changed.URL = "https://example.invalid/install"
			case "package":
				changed.Package = "different/repo"
			}
			if Supported(changed) {
				t.Fatal("accepted untrusted metadata", id, field)
			}
		}
		if len(r.Platforms) > 0 {
			recipe := r.Recipe
			recipe.Platforms = nil
			req := schema.PackRequest{TargetOS: "windows", TargetArch: "amd64", PackType: "full", OutputDir: t.TempDir(), CacheDir: t.TempDir(), Recipes: []schema.Recipe{recipe}}
			if validate(req) == nil {
				t.Fatal("bypassed trusted platform limits", id)
			}
			req.TargetOS = r.Platforms[0]
			if err := validate(req); err != nil {
				t.Fatal(err)
			}
		}
	}
}
