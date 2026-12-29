package packer

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

type fixtures struct {
	data  map[string][]byte
	calls map[string]int
}

func (s fixtures) RoundTrip(r *http.Request) (*http.Response, error) {
	k := r.URL.Host + r.URL.RequestURI()
	s.calls[k]++
	data, ok := s.data[k]
	if !ok {
		return nil, fmt.Errorf("unexpected download %s", k)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data)), Request: r}, nil
}

func tgz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	tw := tar.NewWriter(gz)
	for name, s := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(s))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func zipped(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for k, v := range files {
		w, err := z.Create(k)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(w, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func sha512b64(data []byte) string {
	sum := sha512.Sum512(data)
	return base64.StdEncoding.EncodeToString(sum[:])
}

func offline(t *testing.T) fixtures {
	t.Helper()
	s := fixtures{map[string][]byte{}, map[string]int{}}
	const orca = "github.com/stablyai/orca/releases/"
	desktop := []byte("workbench")
	s.data[orca+"latest/download/latest.yml"] = []byte("version: 2.3.4\nfiles:\n  - url: orca-windows-setup.exe\n    sha512: " + sha512b64(desktop))
	s.data[orca+"download/v2.3.4/orca-windows-setup.exe"] = desktop
	const dist = "nodejs.org/dist/"
	const filename = "node-v24.2.1-win-x64.zip"
	node := zipped(t, map[string]string{"node-v24.2.1-win-x64/node.exe": "node", "node-v24.2.1-win-x64/node_modules/npm/bin/npm-cli.js": "not shipped"})
	s.data[dist+"index.json"] = []byte("[{\"version\":\"v26.0.0\",\"lts\":false},{\"version\":\"v24.2.1\",\"lts\":\"LTS\"}]")
	s.data[dist+"v24.2.1/SHASUMS256.txt"] = []byte(fmt.Sprintf("%x  %s\n", sha256.Sum256(node), filename))
	s.data[dist+"v24.2.1/"+filename] = node
	const registry = "registry.npmjs.org/"
	s.data[registry+"@openai/codex/latest"] = []byte(`{"name":"@openai/codex","version":"1.2.0","optionalDependencies":{"@openai/codex-win32-x64":"npm:@openai/codex@1.2.0-win32-x64"}}`)
	addPackage := func(spec, name, version, bin string, pkg []byte) {
		file := registry + name + "/-/payload.tgz"
		meta := map[string]any{"name": name, "version": version, "bin": bin, "dist": map[string]string{"integrity": "sha512-" + sha512b64(pkg), "tarball": "https://" + file}}
		s.data[registry+spec], _ = json.Marshal(meta)
		s.data[file] = pkg
	}
	addPackage("@openai/codex/1.2.0-win32-x64", "@openai/codex", "1.2.0-win32-x64", "", tgz(t, map[string]string{
		"package/vendor/x86_64-pc-windows-msvc/bin/codex.exe": "codex native",
		"package/vendor/x86_64-pc-windows-msvc/bin/rg.exe":    "rg helper",
	}))
	addPackage("@corp/tools/latest", "@corp/tools", "2.0.0", "./dist/main.js", tgz(t, map[string]string{"package/dist/main.js": strings.Repeat("console.log('test');", 100)}))
	return s
}

func request(t *testing.T) schema.PackRequest {
	t.Helper()
	dir := t.TempDir()
	skill := filepath.Join(dir, "技能 文件")
	if err := os.Mkdir(skill, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte(strings.Repeat("技能内容\n", 120)), 0600); err != nil {
		t.Fatal(err)
	}
	return schema.PackRequest{
		PackType: "full", TargetOS: "windows", TargetArch: "amd64", OutputDir: filepath.Join(dir, "output"), CacheDir: filepath.Join(dir, "cache"),
		Recipes: []schema.Recipe{{ID: "codex", Name: "Codex", Carrier: "npm_bundle", Package: "@openai/codex", Command: "codex"}},
		Extras: []schema.Extra{
			{ID: "docs", Kind: "skill", Source: "local", Name: "文档", Target: skill, User: true},
			{ID: "wiki", Kind: "mcp", Source: "http", Name: "内部知识", Target: "https://wiki.internal/mcp"},
			{ID: "tools", Kind: "mcp", Source: "npm", Name: "Tools", Target: "@corp/tools", Args: []string{"hello world"}},
		},
	}
}

func inspect(t *testing.T, file string) schema.Manifest {
	t.Helper()
	z, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	hashes := map[string]string{}
	var m schema.Manifest
	for _, entry := range z.File {
		if !entry.Mode().IsRegular() || !safePath(entry.Name) {
			t.Fatalf("unsafe file %s", entry.Name)
		}
		r, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if entry.Name == "manifest.json" {
			if err = json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte("技能 文件")) {
				t.Fatal("source path leaked into manifest")
			}
			continue
		}
		hash := sha256.Sum256(data)
		hashes[entry.Name] = hex.EncodeToString(hash[:])
	}
	if m.SchemaVersion != schema.SchemaVersion || len(m.Files) != len(hashes) {
		t.Fatalf("invalid file count: %+v", m)
	}
	for file, want := range hashes {
		if got := m.Files[file]; got != want {
			t.Fatalf("digest mismatch for %s: %s != %s", file, got, want)
		}
	}
	return m
}

func TestFullAndUpdates(t *testing.T) {
	req := request(t)
	s := offline(t)
	client := &http.Client{Transport: s}
	build := func(kind string) schema.Manifest {
		req.PackType = kind
		last := 0
		file, err := pack(context.Background(), req, func(p int, msg, line string) {
			if p < last || p > 100 {
				t.Errorf("invalid progress %d -> %d", last, p)
			}
			last = p
		}, client)
		if err != nil {
			t.Fatal(err)
		}
		if last < 98 {
			t.Fatalf("progress ended at %d", last)
		}
		return inspect(t, file)
	}
	full := build("full")
	if full.Orca == nil || full.Orca.Version != "2.3.4" || full.Orca.SHA256 != full.Files[full.Orca.Path] || full.Runtimes["node"].Version != "24.2.1" {
		t.Fatalf("missing desktop or node: %+v", full)
	}
	if len(full.Agents) != 1 || full.Agents[0].Version != "1.2.0" || full.Agents[0].Runtime != "" || !strings.HasSuffix(full.Agents[0].Entry, "/codex.exe") {
		t.Fatalf("native agent: %+v", full.Agents)
	}
	if len(full.Skills) != 1 || !full.Skills[0].User || full.Skills[0].Target != "skills/docs" || len(full.MCPs) != 2 || full.MCPs[1].Runtime != "node" || full.MCPs[1].Target != "mcps/tools" {
		t.Fatalf("extras: %+v %+v", full.Skills, full.MCPs)
	}
	if len(full.Files) != 6 {
		t.Fatalf("unexpected files: %+v", full.Files)
	}
	agents := build("update-agents")
	if agents.Orca == nil || len(agents.Agents) != 1 || len(agents.Skills)+len(agents.MCPs)+len(agents.Runtimes) != 0 {
		t.Fatalf("invalid update: %+v", agents)
	}
	ext := build("update-ext")
	if ext.Orca != nil || len(ext.Agents) != 0 || len(ext.MCPs) != 2 || len(ext.Runtimes) != 1 {
		t.Fatalf("invalid update: %+v", ext)
	}
	for url, n := range s.calls {
		if strings.HasSuffix(url, ".exe") || strings.HasSuffix(url, ".tgz") || strings.HasSuffix(url, ".zip") {
			if n != 1 {
				t.Errorf("not cached: %s fetched %d times", url, n)
			}
		}
	}
	files, err := os.ReadDir(filepath.Join(req.CacheDir, "assets"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err = os.WriteFile(filepath.Join(req.CacheDir, "assets", f.Name()), []byte("tamper"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	build("full")
	if s.calls["github.com/stablyai/orca/releases/download/v2.3.4/orca-windows-setup.exe"] != 2 {
		t.Error("tampered cache reused")
	}
}

func TestLocalExtensionsNeverDownload(t *testing.T) {
	req := request(t)
	req.PackType = "update-ext"
	req.Extras = req.Extras[:2]
	for _, extras := range [][]schema.Extra{req.Extras, req.Extras[1:]} {
		req.Extras = extras
		s := offline(t)
		file, err := pack(context.Background(), req, nil, &http.Client{Transport: s})
		if err != nil {
			t.Fatal(err)
		}
		m := inspect(t, file)
		if len(s.calls) != 0 || len(m.Files) != len(extras)-1 {
			t.Fatalf("unexpected payload: %+v %v", m, s.calls)
		}
	}
}

func TestFailureDoesNotPublish(t *testing.T) {
	for _, kind := range []string{"bad checksum", "canceled", "injection", "missing file", "duplicate", "bad target", "overlap", "traversal"} {
		t.Run(kind, func(t *testing.T) {
			req := request(t)
			s := offline(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch kind {
			case "bad checksum":
				s.data["github.com/stablyai/orca/releases/download/v2.3.4/orca-windows-setup.exe"] = []byte("wrong")
			case "injection":
				req.Recipes[0].Package = "--ignore-scripts=false"
			case "missing file":
				req.Extras[0].Target = t.TempDir()
			case "duplicate":
				req.Recipes = append(req.Recipes, req.Recipes[0])
			case "bad target":
				req.TargetOS = "other"
			case "overlap":
				req.OutputDir = req.Extras[0].Target
			case "traversal":
				req.Extras[0].ID = "../outside"
			}
			_, err := pack(ctx, req, func(p int, msg, line string) {
				if kind == "canceled" && p >= 75 {
					cancel()
				}
			}, &http.Client{Transport: s})
			if err == nil {
				t.Fatal("invalid build succeeded")
			}
			if kind == "canceled" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			files, _ := os.ReadDir(req.OutputDir)
			if kind != "overlap" && len(files) != 0 {
				t.Fatalf("partial files: %+v", files)
			}
			jobs, _ := filepath.Glob(filepath.Join(req.CacheDir, "job-*"))
			if len(jobs) > 0 {
				t.Fatalf("job not cleaned: %s", jobs)
			}
		})
	}
}
