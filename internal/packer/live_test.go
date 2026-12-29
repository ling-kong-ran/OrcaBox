package packer

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"orcabox/internal/schema"
	"orcabox/recipes"
)

// Explicit opt-in only. Exercises real upstream metadata, archives and
// package managers. No downloaded assistant, MCP or install hook is run.
func TestLiveSource(t *testing.T) {
	which := os.Getenv("ORCABOX_TEST_PACKAGE")
	if which == "" {
		t.Skip("set ORCABOX_TEST_PACKAGE to an npm package or a supported recipe id")
	}
	cache := os.Getenv("ORCABOX_TEST_CACHE")
	if cache == "" {
		cache = t.TempDir()
	}
	if !filepath.IsAbs(cache) {
		t.Fatal("cache must be absolute")
	}
	work, err := os.MkdirTemp(cache, "live-job-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(work)
	target := platform{runtime.GOOS, runtime.GOARCH}
	if v := os.Getenv("ORCABOX_TEST_OS"); v != "" {
		target.os = v
	}
	if v := os.Getenv("ORCABOX_TEST_ARCH"); v != "" {
		target.arch = v
	}
	b := &builder{
		ctx: context.Background(), client: &http.Client{Timeout: 20 * time.Minute}, cache: cache, work: work, target: target,
		progress: func(p int, msg, line string) { t.Log(p, msg, line) }, releases: map[string]ghRelease{},
		m:        schema.Manifest{PackType: "update-agents", Files: map[string]string{}, Runtimes: map[string]schema.Payload{}, CreatedAt: time.Now().UTC()},
		nodeHost: os.Getenv("ORCABOX_TEST_NODE"), npmCLI: os.Getenv("ORCABOX_TEST_NPM"),
		uvHost: os.Getenv("ORCABOX_TEST_UV"), pythonHost: os.Getenv("ORCABOX_TEST_PYTHON"),
	}
	var exe executable
	dir := filepath.Join(work, "pkg")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	switch which {
	case "cursor-cli", "kiro", "antigravity", "muse-code":
		exe, err = b.capture(dir, which)
	case "goose":
		exe, err = b.goose(dir)
	case "hermes":
		exe, err = b.python(dir, "hermes-agent", "hermes")
	case "uvx":
		exe, err = b.python(dir, "mcp-server-time", "")
	case "node", "python", "bun":
		err = b.ensureRuntime(which)
		if err != nil {
			t.Fatal(err)
		}
		t.Log(b.m.Runtimes[which])
		return
	default:
		var list []schema.Recipe
		if err = json.Unmarshal(recipes.Agents, &list); err != nil {
			t.Fatal(err)
		}
		pkg, cmd := which, ""
		for _, r := range list {
			if r.Carrier == "npm_bundle" && (which == r.ID || which == r.Package) {
				pkg, cmd = r.Package, r.Command
				break
			}
		}
		exe, err = b.npm(dir, pkg, cmd)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !b.npmEntry(dir, exe.entry) {
		t.Fatalf("missing %q", exe.entry)
	}
	t.Logf("verified %s/%s %s: %+v", target.os, target.arch, which, exe)
	if os.Getenv("ORCABOX_TEST_ZIP") != "" {
		b.sources = append(b.sources, source{dir, "agents/test", "agents/test/" + exe.entry})
		f, err := b.archive(work)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("written %d files, %.1f MiB", len(b.m.Files), float64(info.Size())/(1<<20))
	}
}
