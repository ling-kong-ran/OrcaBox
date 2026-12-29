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
	if err := os.WriteFile(exe, base, 0700); err != nil {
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
		f, err := zip.OpenReader(out)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		for _, file := range f.File {
			if file.Name == sidecar {
				r, err := file.Open()
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				cfg, err := io.ReadAll(r)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(dir, sidecar), cfg, 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
		out = exe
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
