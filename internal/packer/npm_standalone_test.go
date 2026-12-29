package packer

import (
	"net/http"
	"path/filepath"
	"testing"
)

func TestStandaloneNPMStreamsAndRestoresWithoutStartingNPM(t *testing.T) {
	for _, name := range []string{"@group/tool", "example-mcp"} {
		t.Run(name, func(t *testing.T) {
			pkg := npmPackage{Name: name, Version: "1.0.0"}
			data := tgz(t, map[string]string{"package/package.json": string(npmResolveTestJSON(t, map[string]string{"name": name, "version": pkg.Version})), "package/dist/run.js": "inert executable"})
			asset := "registry.npmjs.org/" + name + "/-/" + filepath.Base(name) + "-1.0.0.tgz"
			pkg.Dist.Tarball = "https://" + asset
			pkg.Dist.Integrity = "sha512-" + sha512b64(data)
			f := fixtures{data: map[string][]byte{asset: data}, calls: map[string]int{}}
			b := transferBuilder(t.TempDir(), &http.Client{Transport: f})
			b.work, b.target = t.TempDir(), platform{"windows", "amd64"}
			for i := 0; i < 2; i++ {
				dir := t.TempDir()
				if err := b.installNPM(dir, pkg); err != nil {
					t.Fatal(err)
				}
				key := "node_modules/" + name + "/dist/run.js"
				if !b.npmEntry(dir, key) || regular(dir, key) || b.npmBundles[dir] == nil || len(b.npmBundles[dir].Files) != 4 || f.calls[asset] != 1 {
					t.Fatal("standalone module failed to use compressed cache")
				}
				if i == 0 {
					delete(f.data, asset)
				}
			}
		})
	}
}
