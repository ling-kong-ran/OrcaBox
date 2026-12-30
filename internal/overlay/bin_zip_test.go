package overlay

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"orcabox/internal/schema"
)

func TestExportRoundTrip(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "app")
	base := bytes.Repeat([]byte("clean"), 500)
	if runtime.GOOS == "darwin" {
		// Use a genuine Mach-O. codesign can successfully sign an ordinary
		// text fixture via extended attributes, unlike a bundled executable.
		var err error
		exe, err = os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		base, err = os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(exe, base, 0700); err != nil {
		t.Fatal(err)
	}
	skill := t.TempDir()
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("Skill data"), 0600); err != nil {
		t.Fatal(err)
	}
	b := schema.Builtin{AppKind: schema.Offline, Role: "user", Gateway: "https://models.test", Extras: []schema.Extra{{Kind: "skill", Source: "local", ID: "test", Name: "文档", Target: skill}}}
	out, err := Export(exe, dir, b)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "darwin" {
		if filepath.Ext(out) == ".zip" {
			f, err := zip.OpenReader(out)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			out = unpackDistribution(t, &f.Reader, base, "OrcaBox-Installer")
		} else {
			// A signed single-file distribution must keep its complete
			// signature when used as a launcher, including the embedded ZIP.
			base, err = os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
		}
	} else {
		next, err := Export(out, dir, b)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := os.ReadFile(out)
		b2, _ := os.ReadFile(next)
		if !bytes.Equal(a, b2) || !bytes.HasPrefix(a, base) {
			t.Fatal("re-export stacked an overlay or changed the binary")
		}
	}
	launcher := filepath.Join(dir, "start")
	if err := CopyLauncher(out, launcher); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(launcher); err != nil || !bytes.Equal(got, base) {
		t.Fatal("launcher includes team data or changed executable")
	}
	if CopyLauncher(out, launcher) == nil {
		t.Fatal("launcher replaced an existing file")
	}
	loaded, cleanup, err := Load(out, schema.Offline)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if loaded == nil || loaded.Gateway != b.Gateway || len(loaded.Extras) != 1 {
		t.Fatal("missing overlay")
	}
	x := loaded.Extras[0]
	data, err := os.ReadFile(filepath.Join(x.Target, "SKILL.md"))
	if err != nil || string(data) != "Skill data" || x.Target == skill {
		t.Fatal("skill did not travel independently", err)
	}
	if _, _, err := Load(out, schema.Online); err == nil {
		t.Fatal("accepted wrong app kind")
	}
}

func unpackDistribution(t *testing.T, z *zip.Reader, base []byte, app string) string {
	t.Helper()
	dir := t.TempDir()
	if len(z.File) != 2 {
		t.Fatal("expected an executable and one sidecar")
	}
	for _, f := range z.File {
		if f.Name != app && f.Name != sidecar {
			t.Fatal("unexpected file in distribution")
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if f.Name == app && (f.Mode().Perm()&0100 == 0 || !bytes.Equal(data, base)) {
			t.Fatal("sidecar package changed the original executable")
		}
		if err = os.WriteFile(filepath.Join(dir, f.Name), data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, app)
}

// Exercise the fallback even on systems where signing succeeds.
func TestMacSidecarRoundTrip(t *testing.T) {
	base := []byte("original executable")
	cfg := schema.Builtin{AppKind: schema.Offline, Role: "user", Gateway: "https://models.test"}
	var buf bytes.Buffer
	if err := writeDistribution(&buf, "OrcaBox-Installer", io.NewSectionReader(bytes.NewReader(base), 0, int64(len(base))), cfg); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	out := unpackDistribution(t, z, base, "OrcaBox-Installer")
	loaded, cleanup, err := Load(out, schema.Offline)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if loaded == nil || loaded.Gateway != cfg.Gateway || loaded.Role != cfg.Role {
		t.Fatal("missing sidecar settings")
	}
}

func TestRejectBadOverlay(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	f, _ := z.Create("../escaped")
	f.Write([]byte("attack"))
	z.Close()
	r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = extract(r, t.TempDir(), schema.Online); err == nil {
		t.Fatal("unsafe path")
	}
}
