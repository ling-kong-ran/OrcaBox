package packer

import (
	"context"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func npmResolveTestJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Produce a complete registry-style lock, without using a user profile,
// invoking npm or downloading any packages.
func resolvedNPMFixture(t *testing.T, name, version string) (*builder, npmPackage, npmLockFile) {
	t.Helper()
	b := transferBuilder(t.TempDir(), &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected registry request")
		return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
	})})
	b.work, b.target = t.TempDir(), platform{"windows", "amd64"}
	b.nodeHost, b.npmCLI = filepath.Join(b.work, "node"), filepath.Join(b.work, "npm-cli.js")
	lib, libData := lockedTestTar(t, "util")
	pkg := npmPackage{Name: name, Version: version, Dependencies: map[string]string{lib.name: lib.version}, Bin: json.RawMessage(`{"agent":"dist/main.js"}`)}
	root := map[string]any{"name": pkg.Name, "version": pkg.Version, "dependencies": pkg.Dependencies, "bin": pkg.Bin}
	main := tgz(t, map[string]string{"package/package.json": string(npmResolveTestJSON(t, root)), "package/dist/main.js": "inert NPM fixture"})
	pkg.Dist.Integrity = "sha512-" + sha512b64(main)
	pkg.Dist.Tarball = "https://registry.npmjs.org/" + pkg.Name + "/-/" + path.Base(pkg.Name) + "-" + pkg.Version + ".tgz"
	root["integrity"], root["resolved"] = pkg.Dist.Integrity, pkg.Dist.Tarball
	lock := npmLockFile{LockfileVersion: 3, Requires: true, Packages: map[string]json.RawMessage{
		"":                         npmResolveTestJSON(t, map[string]any{"dependencies": map[string]string{pkg.Name: pkg.Version}}),
		"node_modules/" + pkg.Name: npmResolveTestJSON(t, root),
		"node_modules/" + lib.name: npmResolveTestJSON(t, map[string]string{"version": lib.version, "resolved": lib.url, "integrity": "sha512-" + sha512b64(libData)}),
	}}
	writeDownloadFile(t, filepath.Join(b.cache, "assets", fmt.Sprintf("%x", sha512.Sum512(main))), main)
	writeDownloadFile(t, filepath.Join(b.cache, "assets", lib.key), libData)
	return b, pkg, lock
}

func TestResolvedNPMFreshTreeAndWarmCache(t *testing.T) {
	for _, item := range []struct{ name, version string }{{"@example/agent", "2.0.0"}, {"mcp-tool", "3.0.0"}} {
		t.Run(item.name, func(t *testing.T) {
			b, pkg, lock := resolvedNPMFixture(t, item.name, item.version)
			dir := t.TempDir()
			var scratch string
			run := func(ctx context.Context, work string, args []string) error {
				scratch = work
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > npmResolveLimit {
					t.Fatal("resolver does not have its own time limit")
				}
				if filepath.Dir(work) != b.work || work == dir {
					t.Fatal("resolver not isolated")
				}
				for _, want := range []string{b.npmCLI, "install", "--prefix=" + work, "--package-lock-only", "--lockfile-version=3",
					"--ignore-scripts", "--allow-git=none", "--allow-file=none", "--allow-directory=none", "--allow-remote=none",
					"--no-bin-links", "--no-audit", "--no-fund", "--omit=dev", "--include=optional",
					"--registry=https://registry.npmjs.org/", "--prefer-offline", "--cache=" + filepath.Join(b.cache, "npm"), "--maxsockets=20",
					"--cpu=x64", "--os=win32", "--userconfig=" + filepath.Join(b.work, "user.npmrc"), "--globalconfig=" + filepath.Join(b.work, "global.npmrc")} {
					if !slices.Contains(args, want) {
						t.Errorf("missing argument %s", want)
					}
				}
				for _, forbid := range []string{"--no-save", "--no-package-lock", "--libc=glibc"} {
					if slices.Contains(args, forbid) {
						t.Errorf("unexpected argument %s", forbid)
					}
				}
				name := filepath.Join(work, "package-lock.json")
				assertNoDownloadFile(t, name)
				var manifest struct {
					Private      bool
					Dependencies map[string]string
				}
				body, err := os.ReadFile(filepath.Join(work, "package.json"))
				if err != nil || json.Unmarshal(body, &manifest) != nil || !manifest.Private || len(manifest.Dependencies) != 1 || manifest.Dependencies[pkg.Name] != pkg.Version {
					t.Fatal("unbounded or unexpected package request")
				}
				writeDownloadFile(t, name, npmResolveTestJSON(t, lock))
				return nil
			}
			if used, err := b.installResolvedNPM(dir, pkg, run); !used || err != nil {
				t.Fatalf("new lock not used: %v %v", used, err)
			}
			assertNoDownloadFile(t, scratch)
			assertNoDownloadFile(t, filepath.Join(dir, "node_modules"))
			bundle := b.npmBundles[dir]
			if bundle == nil || !b.npmEntry(dir, "node_modules/"+pkg.Name+"/dist/main.js") {
				t.Fatal("compiled archive has no valid NPM entry")
			}
			file, z, err := b.openBundleZIP(bundle)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			hidden, err := z.Open("node_modules/.package-lock.json")
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(hidden)
			hidden.Close()
			var published npmLockFile
			if err != nil || json.Unmarshal(raw, &published) != nil || len(published.Packages) != 2 || published.Packages[""] != nil {
				t.Fatal("temporary project entry leaked into the hidden lock")
			}
			next := transferBuilder(b.cache, b.client)
			next.target = b.target
			dest := t.TempDir()
			if err = next.installNPM(dest, pkg); err != nil || next.npmBundles[dest] == nil {
				t.Fatalf("second job did not restore ready archive: %v", err)
			}
		})
	}
}

func TestResolvedNPMUnsupportedFallsBack(t *testing.T) {
	b, pkg, clean := resolvedNPMFixture(t, "@example/agent", "3.0.0")
	for _, mode := range []string{"npm error", "resolver timeout", "no root", "wrong version", "wrong integrity", "wrong source", "wrong metadata", "missing dependency", "optional", "platform", "link", "wrong lock version", "wrong project", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			var doc npmLockFile
			if err := json.Unmarshal(npmResolveTestJSON(t, clean), &doc); err != nil {
				t.Fatal(err)
			}
			var scratch string
			run := func(_ context.Context, dir string, _ []string) error {
				scratch = dir
				name := filepath.Join(dir, "package-lock.json")
				head := "node_modules/" + pkg.Name
				leaf := "node_modules/util"
				var root, dep map[string]any
				if json.Unmarshal(doc.Packages[head], &root) != nil || json.Unmarshal(doc.Packages[leaf], &dep) != nil {
					t.Fatal("bad fixture")
				}
				switch mode {
				case "npm error":
					return errors.New("test resolver failure")
				case "resolver timeout":
					return context.DeadlineExceeded
				case "malformed":
					writeDownloadFile(t, name, []byte("{"))
					return nil
				case "no root":
					root = nil
				case "wrong version":
					root["version"] = "0.0.1"
				case "wrong integrity":
					root["integrity"] = "sha512-" + sha512b64([]byte("other release"))
				case "wrong source":
					dep["resolved"] = "https://untrusted.invalid/util.tgz"
				case "wrong metadata":
					root["dependencies"] = map[string]string{"util": "2.0.0"}
				case "optional":
					dep["optional"] = true
				case "platform":
					dep["os"] = []string{"darwin"}
				case "link":
					dep["link"] = true
				case "wrong lock version":
					doc.LockfileVersion = 2
				case "wrong project":
					doc.Packages[""] = json.RawMessage(`{"dependencies":{}}`)
				}
				doc.Packages[head] = npmResolveTestJSON(t, root)
				doc.Packages[leaf] = npmResolveTestJSON(t, dep)
				if mode == "missing dependency" {
					delete(doc.Packages, leaf)
				}
				writeDownloadFile(t, name, npmResolveTestJSON(t, doc))
				return nil
			}
			dir := t.TempDir()
			if used, err := b.installResolvedNPM(dir, pkg, run); used || err != nil || b.npmBundles[dir] != nil || scratch == "" {
				t.Fatalf("expected normal npm fallback, got %v %v", used, err)
			}
			assertNoDownloadFile(t, scratch)
			assertNoDownloadFile(t, filepath.Join(dir, "package-lock.json"))
			assertNoDownloadFile(t, filepath.Join(dir, "package.json"))
		})
	}
}

func TestResolvedNPMCancellationAndOtherPackages(t *testing.T) {
	b, pkg, _ := resolvedNPMFixture(t, "@example/agent", "3.0.0")
	run := func(context.Context, string, []string) error { t.Fatal("did not skip unsupported package"); return nil }
	for _, mode := range []string{"bad name", "sri"} {
		next := pkg
		switch mode {
		case "bad name":
			next.Name = "../unsafe"
		case "sri":
			next.Dist.Integrity = "wrong"
		}
		if used, err := b.installResolvedNPM(t.TempDir(), next, run); used || err != nil {
			t.Errorf("unexpected resolution %s: %v", mode, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b.ctx = ctx
	used, err := b.installResolvedNPM(t.TempDir(), pkg, func(context.Context, string, []string) error { cancel(); return context.Canceled })
	if used || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation triggered fallback: %v %v", used, err)
	}
	b.target = platform{"linux", "arm64"}
	args := b.npmInstallArgs(t.TempDir())
	for _, flag := range []string{"--os=linux", "--cpu=arm64", "--libc=glibc"} {
		if !slices.Contains(args, flag) {
			t.Fatalf("missing %s", flag)
		}
	}
}

func TestResolvedNPMOrdinaryInstallIntegrity(t *testing.T) {
	_, pkg, lock := resolvedNPMFixture(t, "example-mcp", "2.0.0")
	dir := t.TempDir()
	delete(lock.Packages, "")
	writeDownloadFile(t, filepath.Join(dir, "node_modules", ".package-lock.json"), npmResolveTestJSON(t, lock))
	if err := verifyNPMInstall(dir, pkg); err != nil {
		t.Fatal(err)
	}
	pkg.Dist.Integrity = "sha512-" + sha512b64([]byte("new content under the same version"))
	if err := verifyNPMInstall(dir, pkg); !errors.Is(err, errNPMMetadata) {
		t.Fatal("ordinary npm install accepted a stale root")
	}
}

func TestResolvedNPMOptionalTargetTree(t *testing.T) {
	for _, tc := range []struct {
		target platform
		want   []string
	}{
		{platform{"windows", "amd64"}, []string{"win-x64", "win-helper"}},
		{platform{"windows", "arm64"}, []string{"win-arm"}},
		{platform{"darwin", "arm64"}, []string{"darwin", "unix"}},
		{platform{"linux", "amd64"}, []string{"linux-glibc", "unix"}},
	} {
		t.Run(tc.target.os+"-"+tc.target.arch, func(t *testing.T) {
			_, pkg, lock := resolvedNPMFixture(t, "@example/cli", "2.4.1")
			head := "node_modules/" + pkg.Name
			var root map[string]any
			if err := json.Unmarshal(lock.Packages[head], &root); err != nil {
				t.Fatal(err)
			}
			pkg.OptionalDependencies = map[string]string{}
			entries := map[string]map[string]any{
				"win-x64":     {"os": "win32", "cpu": []string{"x64"}, "dependencies": map[string]string{"win-helper": "1.0.0"}},
				"win-helper":  {"dependencies": map[string]string{"util": "1.0.0"}},
				"win-arm":     {"os": []string{"win32"}, "cpu": "arm64"},
				"darwin":      {"os": []string{"darwin", "!win32"}},
				"linux-glibc": {"os": "linux", "libc": "glibc"},
				"linux-musl":  {"os": "linux", "libc": []string{"musl"}},
				"unix":        {"os": []string{"!win32"}, "cpu": []string{"any"}},
			}
			for name, meta := range entries {
				meta["version"] = "1.0.0"
				meta["integrity"] = "sha512-" + sha512b64([]byte(name))
				meta["resolved"] = "https://registry.npmjs.org/" + name + "/-/" + name + "-1.0.0.tgz"
				meta["optional"] = true
				key := "node_modules/" + name
				if name == "win-helper" {
					key = "node_modules/win-x64/" + key
				} else {
					pkg.OptionalDependencies[name] = "1.0.0"
				}
				lock.Packages[key] = npmResolveTestJSON(t, meta)
			}
			root["optionalDependencies"] = pkg.OptionalDependencies
			root["peerDependencies"] = map[string]string{"absent-peer": "*"}
			root["peerDependenciesMeta"] = map[string]any{"absent-peer": map[string]bool{"optional": true}}
			lock.Packages[head] = npmResolveTestJSON(t, root)
			plan, err := lock.targetPlan(pkg, tc.target)
			if err != nil || len(plan) != len(tc.want)+2 || len(lock.Packages) != len(plan) {
				t.Fatalf("unexpected plan: %+v %v", plan, err)
			}
			var names []string
			for _, a := range plan {
				names = append(names, a.name)
			}
			for _, name := range append(tc.want, pkg.Name, "util") {
				if !slices.Contains(names, name) {
					t.Errorf("missing %s in %v", name, names)
				}
			}
			if lock.Packages[""] != nil || lock.Packages["node_modules/linux-musl"] != nil {
				t.Fatal("project or foreign libc package included")
			}
		})
	}
}

func TestResolvedNPMRequiresConsistentTree(t *testing.T) {
	for _, mode := range []string{"missing peer", "missing nested required", "incompatible required", "bundled", "orphan", "platform type"} {
		t.Run(mode, func(t *testing.T) {
			b, pkg, lock := resolvedNPMFixture(t, "@vendor/cli", "1.0.0")
			var dep map[string]any
			if err := json.Unmarshal(lock.Packages["node_modules/util"], &dep); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "missing peer":
				dep["peerDependencies"] = map[string]string{"absent": "*"}
			case "missing nested required":
				dep["dependencies"] = map[string]string{"absent": "*"}
			case "incompatible required":
				dep["cpu"] = []string{"x64", "!x64"}
			case "bundled":
				dep["inBundle"] = true
			case "orphan":
				lock.Packages["node_modules/orphan"] = lock.Packages["node_modules/util"]
			case "platform type":
				dep["os"] = 7
			}
			lock.Packages["node_modules/util"] = npmResolveTestJSON(t, dep)
			if plan, err := lock.targetPlan(pkg, b.target); err == nil || len(plan) > 0 {
				t.Fatalf("incorrectly accelerated %s", mode)
			}
		})
	}
}
