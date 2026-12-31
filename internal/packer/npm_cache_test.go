package packer

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orcabox/internal/bundlezip"
	"orcabox/internal/schema"
)

const (
	cacheTestModule   = "@team/example"
	cacheTestEntry    = "node_modules/@team/example/dist/启动.js"
	cacheTestMetadata = "node_modules/@team/example/package.json"
)

func npmCacheFixture(t testing.TB) (*builder, npmPackage, string) {
	t.Helper()
	dir := t.TempDir()
	b := &builder{
		ctx: context.Background(), cache: t.TempDir(), target: platform{"windows", "amd64"},
		progress: func(int, string, string) {},
		m:        schema.Manifest{SchemaVersion: schema.SchemaVersion, CreatedAt: time.Now().UTC(), Files: map[string]string{}},
	}
	pkg := npmPackage{Name: cacheTestModule, Version: "1.4.2", Dependencies: map[string]string{"tool": "1.0.0"}}
	pkg.Dist.Integrity = "sha512-" + sha512b64([]byte("registry tarball"))
	pkg.Bin, _ = json.Marshal(map[string]string{"example": "dist/启动.js"})
	for name, body := range map[string]string{
		"package.json":                 "{\"private\":true}",
		cacheTestMetadata:              "{\"name\":\"@team/example\",\"version\":\"1.4.2\"}",
		cacheTestEntry:                 strings.Repeat("console.log('ok');", 300),
		"node_modules/tool/index.js":   strings.Repeat("export default 1;", 130),
		"node_modules/tool/bin/helper": "helper",
	} {
		cacheTestWrite(t, filepath.Join(dir, filepath.FromSlash(name)), []byte(body))
	}
	return b, pkg, dir
}

func cacheTestWrite(t testing.TB, file string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPreparedNPMReuse(t *testing.T) {
	cold, pkg, dir := npmCacheFixture(t)
	if cold.restoreNPM(dir, pkg) {
		t.Fatal("empty cache hit")
	}
	cold.saveNPM(dir, pkg)
	if len(cold.m.Files) != 0 || cold.npmBundles[dir] == nil || !cold.npmEntry(dir, cacheTestEntry) {
		t.Fatal("cache was not published separately from the final manifest")
	}
	for _, pass := range []string{"cold", "restored"} {
		t.Run(pass, func(t *testing.T) {
			b := *cold
			b.m.Files = map[string]string{}
			src := dir
			if pass == "restored" {
				src = t.TempDir()
				b.npmBundles = nil
				// installNPM must return before trying to locate npm or Node.
				b.client = nil
				if err := b.installNPM(src, pkg); err != nil {
					t.Fatal(err)
				}
				if list, err := os.ReadDir(src); err != nil || len(list) != 0 {
					t.Fatalf("copied cache into work directory: %v %v", list, err)
				}
			}
			if !b.npmEntry(src, cacheTestEntry) || b.npmEntry(src, "node_modules/absent.js") {
				t.Fatal("entry mismatch")
			}
			other := t.TempDir()
			if !b.restoreNPM(other, pkg) {
				t.Fatal("same package could not be reused twice")
			}
			b.sources = []source{
				{src, "agents/a", "agents/a/" + cacheTestEntry},
				{other, "mcps/b", "mcps/b/" + cacheTestEntry},
			}
			out, err := b.archive(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			m := inspect(t, out)
			if len(m.Files) != 10 || m.Files["agents/a/"+cacheTestEntry] == "" || m.Files["agents/a/"+cacheTestEntry] != m.Files["mcps/b/"+cacheTestEntry] {
				t.Fatalf("bad archive: %v", m.Files)
			}
			z, err := zip.OpenReader(out)
			if err != nil {
				t.Fatal(err)
			}
			defer z.Close()
			for _, f := range z.File {
				if strings.HasSuffix(f.Name, cacheTestEntry) && (f.Mode()&0111 == 0 || f.Method != zip.Deflate) {
					t.Errorf("missing executable/compression attributes for %s", f.Name)
				}
				if strings.HasSuffix(f.Name, "bin/helper") && strings.HasPrefix(f.Name, "agents/") && f.Mode()&0111 == 0 {
					t.Error("lost helper mode")
				}
			}
		})
	}
}

func TestPreparedNPMIsolation(t *testing.T) {
	b, pkg, dir := npmCacheFixture(t)
	b.saveNPM(dir, pkg)
	key := b.npmCacheKey(pkg)
	if key == "" {
		t.Fatal("no cache key")
	}
	for _, field := range []string{"name", "version", "integrity", "os", "cpu", "missing", "invalid"} {
		t.Run(field, func(t *testing.T) {
			changed := *b
			changed.npmBundles = nil
			p := pkg
			switch field {
			case "name":
				p.Name = "other"
			case "version":
				p.Version = "1.4.3"
			case "integrity":
				p.Dist.Integrity = "sha512-" + sha512b64([]byte("different"))
			case "os":
				changed.target.os = "linux"
			case "cpu":
				changed.target.arch = "arm64"
			case "missing":
				p.Dist.Integrity = ""
			case "invalid":
				p.Dist.Integrity = "sha512-xyz"
			}
			if changed.npmCacheKey(p) == key || changed.restoreNPM(t.TempDir(), p) {
				t.Errorf("wrong cache reused for %s", field)
			}
		})
	}
}

func TestPreparedNPMRejectsCorruption(t *testing.T) {
	for _, kind := range []string{"corrupt zip", "bad sha", "missing file", "extra file", "spoofed hash", "wrong key", "bad json", "repacked metadata", "traversal", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			b, pkg, dir := npmCacheFixture(t)
			b.saveNPM(dir, pkg)
			bundle := b.npmBundles[dir]
			if bundle == nil {
				t.Fatal("cache missing")
			}
			record := b.npmCacheBase(pkg, false) + ".json"
			switch kind {
			case "corrupt zip":
				cacheTestWrite(t, bundle.archive, []byte("bad zip"))
			case "bad sha":
				bundle.SHA256 = strings.Repeat("0", 64)
			case "missing file":
				delete(bundle.Files, cacheTestEntry)
			case "extra file":
				bundle.Files["node_modules/secret"] = strings.Repeat("0", 64)
			case "spoofed hash":
				bundle.Files[cacheTestEntry] = strings.Repeat("0", 64)
			case "wrong key":
				bundle.Key = "another package"
			case "bad json":
				cacheTestWrite(t, record, []byte("{"))
			case "repacked metadata", "traversal", "symlink":
				files := map[string]string{
					"package.json":    "{}",
					cacheTestMetadata: "{\"name\":\"@team/example\",\"version\":\"1.4.2\"}",
					cacheTestEntry:    "ok",
				}
				if kind == "repacked metadata" {
					files[cacheTestMetadata] = "{\"name\":\"x\",\"version\":\"1.4.2\"}"
				}
				if kind == "traversal" {
					files["node_modules/../../outside"] = "bad"
				}
				if kind == "symlink" {
					files["node_modules/link"] = "outside"
				}
				var buf bytes.Buffer
				w := zip.NewWriter(&buf)
				bundle.Files = map[string]string{}
				for name, content := range files {
					h := &zip.FileHeader{Name: name}
					if name == "node_modules/link" {
						h.SetMode(os.ModeSymlink | 0777)
					}
					dst, err := w.CreateHeader(h)
					if err != nil {
						t.Fatal(err)
					}
					if _, err = io.WriteString(dst, content); err != nil {
						t.Fatal(err)
					}
					bundle.Files[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
				cacheTestWrite(t, bundle.archive, buf.Bytes())
				bundle.SHA256 = fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))
			}
			if kind != "bad json" {
				data, err := json.Marshal(bundle)
				if err != nil {
					t.Fatal(err)
				}
				cacheTestWrite(t, record, data)
			}
			dest := t.TempDir()
			if b.restoreNPM(dest, pkg) || b.npmBundles[dest] != nil {
				t.Fatal("damaged cache hit")
			}
			b.saveNPM(dir, pkg)
			if !b.restoreNPM(dest, pkg) {
				t.Fatal("cache could not be repaired")
			}
		})
	}
}

func TestPreparedNPMGuards(t *testing.T) {
	b, pkg, dir := npmCacheFixture(t)
	b.saveNPM(dir, pkg)
	src := source{dir, "agents/example", "agents/example/" + cacheTestEntry}
	run := func(s source, names map[string]bool, expanded int64) error {
		w := zip.NewWriter(io.Discard)
		hit, err := b.writeNPM(w, s, names, &expanded)
		if !hit {
			t.Fatal("unregistered cache")
		}
		return err
	}
	bad := src
	bad.executable = "agents/example/missing"
	if run(bad, map[string]bool{}, 0) == nil {
		t.Error("missing entry accepted")
	}
	if run(src, map[string]bool{"agents/example/package.json": true}, 0) == nil {
		t.Error("duplicate file accepted")
	}
	if run(src, map[string]bool{}, 128<<30) == nil {
		t.Error("expanded size limit bypassed")
	}
	cacheTestWrite(t, b.npmBundles[dir].archive, []byte("damage after cache hit"))
	if run(src, map[string]bool{}, 0) == nil {
		t.Error("post-restore damage not detected")
	}
}

func TestPreparedNPMNoPartialSave(t *testing.T) {
	b, pkg, dir := npmCacheFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b.ctx = ctx
	b.saveNPM(dir, pkg)
	b.ctx = context.Background()
	if b.restoreNPM(t.TempDir(), pkg) {
		t.Fatal("canceled operation created a cache")
	}
	cacheTestWrite(t, filepath.Join(dir, ".npmrc"), []byte("fake user setting"))
	b.saveNPM(dir, pkg)
	if b.restoreNPM(t.TempDir(), pkg) {
		t.Fatal("saved unrecognized project files")
	}
}

func TestPreparedNPMStream(t *testing.T) {
	b, pkg, _ := npmCacheFixture(t)
	base := b.npmCacheBase(pkg, true)
	write := func(files map[string]string) func(*zip.Writer, *npmBundle) error {
		return func(z *zip.Writer, bundle *npmBundle) error {
			for name, body := range files {
				dst, err := z.Create(name)
				if err != nil {
					return err
				}
				if _, err = io.WriteString(dst, body); err != nil {
					return err
				}
				bundle.Files[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
			}
			return nil
		}
	}
	files := map[string]string{
		"package.json":    "{}",
		cacheTestMetadata: "{\"name\":\"@team/example\",\"version\":\"1.4.2\"}",
	}
	if _, err := b.packNPMBundle(base, pkg, write(files)); err == nil {
		t.Fatal("incomplete stream accepted")
	}
	files[cacheTestEntry] = "valid"
	bundle, err := b.packNPMBundle(base, pkg, write(files))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.packNPMBundle(base, pkg, func(*zip.Writer, *npmBundle) error { return io.ErrUnexpectedEOF }); err == nil {
		t.Fatal("writer failure ignored")
	}
	if parts, _ := filepath.Glob(filepath.Join(filepath.Dir(base), ".npm-*.part")); len(parts) > 0 {
		t.Errorf("partial files left: %s", parts)
	}
	dir := t.TempDir()
	if !b.restoreNPM(dir, pkg) || b.npmBundles[dir].SHA256 != bundle.SHA256 {
		t.Fatal("stream did not preserve last successful cache")
	}
	b.sources = []source{{dir, "agents/stream", "agents/stream/" + cacheTestEntry}}
	out, err := b.archive(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if m := inspect(t, out); len(m.Files) != len(files) {
		t.Errorf("missing stream files: %s", m.Files)
	}
}

func TestPreparedNPMLockedTarballs(t *testing.T) {
	b, pkg, _ := npmCacheFixture(t)
	makeTar := func(name, version string, files map[string]string) npmTarball {
		files["package/package.json"] = fmt.Sprintf("{\"name\":%q,\"version\":%q}", name, version)
		data := tgz(t, files)
		key := fmt.Sprintf("%x", sha512.Sum512(data))
		cacheTestWrite(t, filepath.Join(b.cache, "assets", key), data)
		return npmTarball{name: name, version: version, key: key, roots: []string{"node_modules/" + name}}
	}
	main := makeTar(pkg.Name, pkg.Version, map[string]string{"package/dist/启动.js": "console.log(1)"})
	dep := makeTar("lib", "1.2.3", map[string]string{"package/README.md": "library"})
	dep.roots = append(dep.roots, "node_modules/"+pkg.Name+"/node_modules/lib")
	base := b.npmCacheBase(pkg, true)
	pack := func() (*npmBundle, error) {
		return b.packNPMBundle(base, pkg, func(z *zip.Writer, bundle *npmBundle) error {
			return b.writeDependencies(z, bundle, []npmTarball{main, dep}, []byte("{}"))
		})
	}
	bundle, err := pack()
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Files) != 8 || !b.restoreNPM(t.TempDir(), pkg) {
		t.Fatalf("bad tarball cache: %v", bundle.Files)
	}
	cacheTestWrite(t, filepath.Join(b.cache, "assets", dep.key), []byte("corrupt"))
	if _, err = pack(); err == nil {
		t.Fatal("damaged dependency accepted")
	}
	if !b.restoreNPM(t.TempDir(), pkg) {
		t.Fatal("last successful cache was lost")
	}
}

func TestPreparedNPMReadAhead(t *testing.T) {
	body := bytes.Repeat([]byte("1234567890"), 30)
	src := bytes.NewReader(body)
	r := &npmReadAhead{file: src, buf: make([]byte, 0, 50)}
	for _, pair := range [][2]int{{0, 4}, {5, 8}, {49, 20}, {48, 13}, {205, 150}, {290, 12}, {300, 9}, {250, 50}, {0, 250}, {300, 0}} {
		off, count := int64(pair[0]), pair[1]
		got, want := make([]byte, count), make([]byte, count)
		n, err := r.ReadAt(got, off)
		m, e := src.ReadAt(want, off)
		if count > 0 && (n != m || err != e || !bytes.Equal(got, want)) {
			t.Errorf("read %d at %d: %d %v, want %d %v", count, off, n, err, m, e)
		}
	}
}

func BenchmarkPreparedNPMRestore(b *testing.B) {
	worker, pkg, dir := npmCacheFixture(b)
	body := bytes.Repeat([]byte("module.exports = 42;"), 200)
	for i := 0; i < 2000; i++ {
		cacheTestWrite(b, filepath.Join(dir, "node_modules", "extra", fmt.Sprintf("module-%04d.js", i)), body)
	}
	worker.saveNPM(dir, pkg)
	src := source{b.TempDir(), "agents/bench", "agents/bench/" + cacheTestEntry}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !worker.restoreNPM(src.local, pkg) {
			b.Fatal("cache miss")
		}
		z := zip.NewWriter(io.Discard)
		var n int64
		if _, err := worker.writeNPM(z, src, map[string]bool{}, &n); err != nil {
			b.Fatal(err)
		}
		if err := z.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPreparedLargeDependencyUsesCachedZstandard(t *testing.T) {
	b, pkg, dir := npmCacheFixture(t)
	data := bytes.Repeat([]byte("export default {value: 'local'}\n"), 24000)
	cacheTestWrite(t, filepath.Join(dir, cacheTestEntry), data)
	b.saveNPM(dir, pkg)
	target := t.TempDir()
	b.npmBundles = nil
	if !b.restoreNPM(target, pkg) {
		t.Fatal("cannot restore Zstandard dependency")
	}
	b.sources = []source{{target, "agents/demo", "agents/demo/" + cacheTestEntry}}
	out, err := b.archive(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var packed []byte
	for _, file := range []string{b.npmBundles[target].archive, out} {
		z, err := zip.OpenReader(file)
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		bundlezip.ConfigureReader(&z.Reader)
		found := false
		for _, entry := range z.File {
			if !strings.HasSuffix(entry.Name, cacheTestEntry) {
				continue
			}
			if entry.Method != bundlezip.Zstandard {
				t.Fatal("unexpected method", entry.Method)
			}
			raw, err := entry.OpenRaw()
			if err != nil {
				t.Fatal(err)
			}
			payload, err := io.ReadAll(raw)
			if err != nil || packed != nil && !bytes.Equal(packed, payload) {
				t.Fatal("changed cached compressed stream", err)
			}
			packed = payload
			reader, err := entry.Open()
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(reader)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal("invalid payload", err)
			}
			if err = reader.Close(); err != nil {
				t.Fatal(err)
			}
			found = true
		}
		if !found {
			t.Fatal("missing payload")
		}
	}
}
