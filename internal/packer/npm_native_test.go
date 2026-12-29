package packer

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestNativeVariantsFromPublishedMetadata(t *testing.T) {
	win, linux, mac := platform{"windows", "amd64"}, platform{"linux", "arm64"}, platform{"darwin", "amd64"}
	const v = "3.5.1"
	const named = "{\"runner\":\"bin/runner\"}"
	const wrapper = "{\"runner\":\"./wrapper.js\"}"
	type deps = map[string]string
	for _, test := range []struct {
		title, name, bin, command string
		target                    platform
		optional                  deps
		want                      string
	}{
		{"scoped", "@demo/project", wrapper, "runner", win, deps{"@demo/project-win32-x64": v, "@demo/project-darwin-x64": v}, "@demo/project-win32-x64@" + v},
		{"unscoped", "project", named, "", mac, deps{"project-win32-x64": v, "project-darwin-x64": v}, "project-darwin-x64@" + v},
		{"alias", "@demo/project", wrapper, "runner", win, deps{"@demo/project-win32-x64": "npm:@demo/project@" + v + "-win32-x64"}, "@demo/project@" + v + "-win32-x64"},
		{"binary with other family", "project", named, "runner", win, deps{"@vendor/executable-windows-x64": v}, "@vendor/executable-windows-x64@" + v},
		{"baseline", "project", named, "runner", win, deps{"project-windows-x64": v, "project-windows-x64-baseline": v}, "project-windows-x64-baseline@" + v},
		{"glibc", "project", named, "runner", linux, deps{"project-linuxmusl-arm64": v, "project-linux-arm64": v, "project-linux-arm64-baseline-musl": v}, "project-linux-arm64@" + v},
		{"only musl", "project", named, "runner", linux, deps{"project-linuxmusl-arm64": v, "project-linux-arm64-musl": v}, ""},
		{"no matching cpu", "project", named, "runner", win, deps{"project-windows-arm64": v}, ""},
		{"wrong command", "project", named, "other", win, deps{"project-windows-x64": v}, ""},
		{"multiple entrypoints", "project", "{\"a\":\"bin/a\",\"b\":\"bin/b\"}", "", win, deps{"project-win32-x64": v}, ""},
		{"library", "project", wrapper, "runner", win, deps{"binding-win32-x64": v}, ""},
		{"mixed optional", "project", named, "runner", win, deps{"project-windows-x64": v, "other": v}, ""},
		{"mixed families", "project", named, "runner", win, deps{"a-windows-x64": v, "b-linux-x64": v}, ""},
		{"ambiguous labels", "project", named, "runner", win, deps{"project-windows-x64": v, "project-win32-x64": v, "project-windows-x64-baseline": v}, ""},
		{"bad alias", "project", named, "runner", win, deps{"project-win32-x64": "npm:../project@" + v}, ""},
		{"wrong alias version", "project", named, "runner", win, deps{"project-win32-x64": "npm:project@" + v + "-linux-x64"}, ""},
		{"range", "project", named, "runner", win, deps{"project-win32-x64": "^" + v}, ""},
		{"bad name", "project", named, "runner", win, deps{"../project-win32-x64": v}, ""},
	} {
		t.Run(test.title, func(t *testing.T) {
			got, ok := nativeVariant(npmPackage{Name: test.name, Bin: json.RawMessage(test.bin), Version: v, OptionalDependencies: test.optional}, test.command, test.target)
			if ok != (test.want != "") || ok && (got.spec != test.want || got.command != "runner") {
				t.Fatalf("got %+v (%t) expected %q", got, ok, test.want)
			}
		})
	}
}

func TestNativeCandidateDoesNotLeakIntoRegularInstall(t *testing.T) {
	for _, tc := range []struct {
		title, cpu, file string
		handled          bool
	}{
		{"auxiliary library", "x64", "helper.node", false},
		{"wrong architecture", "arm64", "runner.exe", false},
		{"native executable", "x64", "runner.exe", true},
	} {
		t.Run(tc.title, func(t *testing.T) {
			archive := tgz(t, map[string]string{"package/bin/" + tc.file: "test"})
			pkg := npmPackage{Name: "@demo/project-win32-x64", Version: "1.0.0", CPU: npmLabels{tc.cpu}, OS: npmLabels{"win32"}}
			pkg.Dist.Tarball = "https://registry.npmjs.org/@demo/project-win32-x64/-/payload.tgz"
			pkg.Dist.Integrity = "sha512-" + sha512b64(archive)
			data, err := json.Marshal(pkg)
			if err != nil {
				t.Fatal(err)
			}
			f := fixtures{data: map[string][]byte{
				"registry.npmjs.org/@demo/project-win32-x64/1.0.0":         data,
				"registry.npmjs.org/@demo/project-win32-x64/-/payload.tgz": archive,
			}, calls: map[string]int{}}
			b := &builder{ctx: context.Background(), work: t.TempDir(), cache: t.TempDir(), target: platform{"windows", "amd64"}, client: &http.Client{Transport: f}, progress: func(int, string, string) {}}
			dest := filepath.Join(b.work, "package")
			if err := os.Mkdir(dest, 0700); err != nil {
				t.Fatal(err)
			}
			exe, err := b.nativeNPM(dest, npmPackage{Version: "1.0.0"}, nativeRelease{"@demo/project-win32-x64@1.0.0", "runner"})
			if err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(dest)
			if err != nil || (len(entries) > 0) != tc.handled || (exe.entry == "bin/runner.exe") != tc.handled {
				t.Fatal(entries, exe, err)
			}
			if tc.cpu == "arm64" && len(f.calls) != 1 {
				t.Fatal("should skip incompatible payload")
			}
		})
	}
}
