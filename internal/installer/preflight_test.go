package installer

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"orcabox/internal/schema"
)

func TestRejectInvalidBundleMetadata(t *testing.T) {
	cases := map[string]func(*sample){
		"platform":          func(f *sample) { f.m.TargetOS = "other" },
		"arch":              func(f *sample) { f.m.TargetArch = "wrong" },
		"format":            func(f *sample) { f.m.SchemaVersion = "0.5" },
		"type":              func(f *sample) { f.m.PackType = "unknown" },
		"mixed update":      func(f *sample) { f.m.PackType = "update-ext" },
		"missing desktop":   func(f *sample) { f.m.Orca = nil },
		"desktop digest":    func(f *sample) { f.m.Orca.SHA256 = digest("changed") },
		"missing entry":     func(f *sample) { delete(f.files, "agents/codex/src/cli.js") },
		"entry not listed":  func(f *sample) { delete(f.m.Files, "agents/codex/src/cli.js") },
		"missing checksum":  func(f *sample) { f.m.Files["mcps/tools/main.js"] = "bad" },
		"unlisted asset":    func(f *sample) { f.files["agents/codex/secret"] = "unlisted" },
		"invalid payload":   func(f *sample) { f.files["bin/codex"] = "x"; f.m.Files["bin/codex"] = digest("x") },
		"scope escape":      func(f *sample) { f.m.Skills[0].Target = "skills/user/writing" },
		"invalid endpoint":  func(f *sample) { f.m.MCPs[0].Target = "file:///tmp/secret" },
		"embedded password": func(f *sample) { f.m.MCPs[0].Target = "https://admin:secret@docs.test" },
		"shell command":     func(f *sample) { f.m.Agents[0].Command = "codex&other" },
		"agent path":        func(f *sample) { f.m.Agents[0].Path = "agents/../bin" },
		"agent entry":       func(f *sample) { f.m.Agents[0].Entry = "../src/cli.js" },
		"missing runtime":   func(f *sample) { f.m.Agents[0].Runtime = "unknown" },
		"runtime traversal": func(f *sample) { f.m.Runtimes["../bin"] = schema.Payload{Path: "bin"} },
		"duplicate agent":   func(f *sample) { f.m.Agents = append(f.m.Agents, f.m.Agents[0]) },
		"duplicate mcp":     func(f *sample) { e := f.m.MCPs[0]; e.ID = "DOCS"; f.m.MCPs = append(f.m.MCPs, e) },
		"malformed skill": func(f *sample) {
			delete(f.files, "skills/writing/SKILL.md")
			delete(f.m.Files, "skills/writing/SKILL.md")
		},
	}
	for name, alter := range cases {
		t.Run(name, func(t *testing.T) {
			f := fixture("full", "1")
			alter(&f)
			if _, err := Inspect(f.archive(t)); err == nil {
				t.Error("invalid bundle was accepted")
			}
		})
	}
}

func TestRejectAmbiguousZipEntries(t *testing.T) {
	for _, name := range []string{"manifest.json", "MANIFEST.JSON", "../outside", "agents/codex/../outside", `agents\codex\alias`, `C:/drive/path`, "/absolute", "agents/codex//empty", "agents/codex/./dot", "agents/codex/file:stream", "agents/codex/link", "agents/codex/src/CLI.JS"} {
		t.Run(name, func(t *testing.T) {
			f := fixture("full", "1")
			h := &zip.FileHeader{Name: name}
			if name == "agents/codex/link" {
				h.SetMode(os.ModeSymlink | 0777)
			}
			f.m.Files[name] = digest("x")
			if _, err := Inspect(f.archive(t, h)); err == nil {
				t.Errorf("accepted unsafe entry %q", name)
			}
		})
	}
}

func TestMalformedStateFailsClosed(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, stateName), "{")
	if s, err := Detect(dir); err == nil || s != nil {
		t.Fatal("broken state must not be treated as fresh")
	}
	for _, x := range []string{"", ".", "/", "../directory", "relative/path"} {
		if _, err := cleanDir(x); err == nil {
			t.Errorf("unsafe install dir %q", x)
		}
	}
	if runtime.GOOS == "windows" {
		for _, x := range []string{`C:\`, `\\share\remote\path`, `\\?\C:\tmp`, "//share/remote/path"} {
			if _, err := cleanDir(x); err == nil {
				t.Errorf("unsafe install dir %q", x)
			}
		}
	}
	if !filepath.IsAbs(DefaultDir()) {
		t.Fatal("recommended install path not absolute")
	}
}

func TestLocalExtensionsAndMissingRuntime(t *testing.T) {
	req := schema.InstallRequest{Isolated: true, InstallDir: filepath.Join(t.TempDir(), "root"), ZipPath: fixture("full", "1").archive(t)}
	tool := t.TempDir()
	put(t, filepath.Join(tool, "main.py"), "inert")
	req.Extras = []schema.Extra{{Kind: "mcp", Name: "本地", ID: "local", Source: "local", Target: tool, Entry: "main.py"}}
	if err := Install(context.Background(), req, nil); err == nil {
		t.Fatal("missing python runtime should not be accepted")
	}
	put(t, filepath.Join(tool, "main.js"), "inert")
	req.Extras[0].Entry = "main.js"
	must(t, Install(context.Background(), req, nil))
	s, err := Detect(req.InstallDir)
	must(t, err)
	if e := s.MCPs[len(s.MCPs)-1]; e.Runtime != "node" || !e.User || e.Target != "mcps/user/local" {
		t.Fatal("bad local extension", e)
	}
}

func FuzzSafePath(f *testing.F) {
	for _, seed := range []string{"../../outside", "agents/codex/cli.js", "..", "", `C:\windows\file.exe`, "a\x00b"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !safePath(s) {
			return
		}
		base := filepath.Join("root", "children")
		p := filepath.Join(base, filepath.FromSlash(s))
		r, err := filepath.Rel(base, p)
		if err != nil || !filepath.IsLocal(r) || r == "." {
			t.Errorf("unsafe path %q normalized as %q", s, r)
		}
	})
}
