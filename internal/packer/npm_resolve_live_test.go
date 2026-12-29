package packer

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Opt in with a registry package spec and explicit trusted local Node / npm
// executables. Only resolve metadata, using a test-owned HOME and npm cache.
func TestResolvedNPMCold(t *testing.T) {
	spec := os.Getenv("ORCABOX_TEST_NPM_RESOLVE")
	if spec == "" {
		t.Skip("set ORCABOX_TEST_NPM_RESOLVE to an npm package spec")
	}
	b := transferBuilder(t.TempDir(), &http.Client{Timeout: 30 * time.Second})
	b.work, b.target = t.TempDir(), host
	b.nodeHost, b.npmCLI = os.Getenv("ORCABOX_TEST_NODE"), os.Getenv("ORCABOX_TEST_NPM")
	if !filepath.IsAbs(b.nodeHost) || !filepath.IsAbs(b.npmCLI) {
		t.Fatal("provide explicit Node and npm CLI paths")
	}
	pkg, err := b.npmMetadata(spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"cold", "retry"} {
		start := time.Now()
		var total int
		raw, plan, err := b.resolveNPMLock(pkg, func(ctx context.Context, dir string, args []string) error {
			if err := b.runNPMResolver(ctx, dir, args); err != nil {
				return err
			}
			if _, err := os.Lstat(filepath.Join(dir, "node_modules")); !os.IsNotExist(err) {
				t.Fatal("unexpected node_modules tree")
			}
			src, err := readNPMLock(filepath.Join(dir, "package-lock.json"))
			if err != nil {
				return err
			}
			total = len(src.Packages) - 1
			return nil
		})
		if err != nil || len(plan) == 0 {
			t.Fatalf("cannot accelerate %s@%s (%d total paths): %v", pkg.Name, pkg.Version, total, err)
		}
		var lock npmLockFile
		if json.Unmarshal(raw, &lock) != nil || lock.Packages[""] != nil {
			t.Fatal("bad output lock")
		}
		t.Logf("%s %s@%s: %d/%d target paths, %d distinct archives, %s", phase, pkg.Name, pkg.Version, len(lock.Packages), total, len(plan), time.Since(start).Round(time.Millisecond))
	}
}

// Exercise the regular --no-package-lock install independently. It must
// still provide a checked hidden lock and never write the user's profile.
func TestNPMDirectoryLiveFallback(t *testing.T) {
	spec := os.Getenv("ORCABOX_TEST_NPM_DIRECTORY")
	if spec == "" {
		t.Skip("set ORCABOX_TEST_NPM_DIRECTORY to an npm package spec")
	}
	b := transferBuilder(t.TempDir(), &http.Client{Timeout: 30 * time.Second})
	b.work, b.target = t.TempDir(), host
	b.nodeHost, b.npmCLI = os.Getenv("ORCABOX_TEST_NODE"), os.Getenv("ORCABOX_TEST_NPM")
	if !filepath.IsAbs(b.nodeHost) || !filepath.IsAbs(b.npmCLI) {
		t.Fatal("provide explicit Node and npm CLI paths")
	}
	pkg, err := b.npmMetadata(spec)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	b.progress = func(_ int, _, msg string) { t.Log(msg) }
	start := time.Now()
	if err = b.installNPMDirectory(dir, pkg); err != nil {
		t.Fatal(err)
	}
	assertNoDownloadFile(t, filepath.Join(dir, "package-lock.json"))
	if err = verifyNPMInstall(dir, pkg); err != nil {
		t.Fatal(err)
	}
	if !b.restoreNPM(t.TempDir(), pkg) {
		t.Fatal("ordinary install cannot be reused")
	}
	t.Logf("verified %s@%s, %d files, %s", pkg.Name, pkg.Version, len(b.npmBundles[dir].Files), time.Since(start).Round(time.Millisecond))
}
