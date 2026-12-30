package overlay

import (
	"archive/zip"
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

// Header-only images exercise PE32 and PE32+ on every CI platform. No test
// creates a real signature or executes the synthetic file.
func unsignedPE(t *testing.T, pe32 bool) []byte {
	t.Helper()
	dos := make([]byte, 128)
	copy(dos, "MZ")
	binary.LittleEndian.PutUint32(dos[0x3c:], uint32(len(dos)))
	var b bytes.Buffer
	b.Write(dos)
	b.WriteString("PE\x00\x00")
	machine := uint16(pe.IMAGE_FILE_MACHINE_AMD64)
	var h any = pe.OptionalHeader64{Magic: 0x20b, NumberOfRvaAndSizes: 16}
	if pe32 {
		machine = pe.IMAGE_FILE_MACHINE_I386
		h = pe.OptionalHeader32{Magic: 0x10b, NumberOfRvaAndSizes: 16}
	}
	header := pe.FileHeader{Machine: machine, SizeOfOptionalHeader: uint16(binary.Size(h))}
	for _, data := range []any{header, h} {
		if err := binary.Write(&b, binary.LittleEndian, data); err != nil {
			t.Fatal(err)
		}
	}
	return b.Bytes()
}

func withCertificateTable(t *testing.T, unsigned []byte) []byte {
	t.Helper()
	image := bytes.Clone(unsigned)
	optional := binary.LittleEndian.Uint32(image[0x3c:]) + 24
	dirs := optional + 112
	if binary.LittleEndian.Uint16(image[optional:]) == 0x10b {
		dirs = optional + 96
	}
	entry := image[dirs+pe.IMAGE_DIRECTORY_ENTRY_SECURITY*8:][:8]
	if binary.LittleEndian.Uint64(entry) != 0 {
		t.Fatal("fixture needs an unsigned PE")
	}
	const size = 72 << 10 // Larger than ZIP's end-of-directory search window.
	offset := (len(image) + 7) &^ 7
	binary.LittleEndian.PutUint32(entry, uint32(offset))
	binary.LittleEndian.PutUint32(entry[4:], size)
	image = append(image, make([]byte, offset-len(image)+size)...)
	binary.LittleEndian.PutUint32(image[offset:], size)
	binary.LittleEndian.PutUint16(image[offset+4:], 0x200)
	binary.LittleEndian.PutUint16(image[offset+6:], 2)
	return image
}

func writeFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func checkPEExport(t *testing.T, exe, output string, data []byte, cfg schema.Builtin) string {
	t.Helper()
	path, err := Export(exe, output, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(path) != ".zip" || !strings.HasPrefix(filepath.Base(path), appName(cfg.AppKind)+"-User") {
		t.Fatalf("expected Windows application ZIP, got %s", path)
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	return unpackDistribution(t, &z.Reader, data, appName(cfg.AppKind)+"-User.exe")
}

func TestPECertificateDistribution(t *testing.T) {
	for _, kind := range []string{schema.Offline, schema.Online} {
		t.Run(kind, func(t *testing.T) {
			data := withCertificateTable(t, unsignedPE(t, kind == schema.Online))
			exe := filepath.Join(t.TempDir(), "release.exe")
			writeFixture(t, exe, data)
			if got, _, err := Load(exe, kind); err != nil || got != nil {
				t.Fatal("clean release should have no preset", err)
			}
			skill := t.TempDir()
			writeFixture(t, filepath.Join(skill, "SKILL.md"), []byte("old team"))
			cfg := schema.Builtin{AppKind: kind, Role: "user", Extras: []schema.Extra{
				{Kind: "skill", Source: "local", ID: "shared", Name: "shared", Target: skill},
			}}
			dest := t.TempDir()
			first := checkPEExport(t, exe, dest, data, cfg)
			// An official release in the same directory must not pick up a
			// neighboring distribution's gateway or tools.
			release := filepath.Join(filepath.Dir(first), appName(kind)+"-windows-amd64.exe")
			writeFixture(t, release, data)
			if got, _, err := Load(release, kind); err == nil || got != nil {
				t.Fatal("silently accepted conflicting executable and preset")
			}
			got, clean, err := Load(first, kind)
			defer clean()
			if err != nil || got == nil || len(got.Extras) != 1 {
				t.Fatal("missing preset", err)
			}
			content, err := os.ReadFile(filepath.Join(got.Extras[0].Target, "SKILL.md"))
			if err != nil || string(content) != "old team" {
				t.Fatal("missing sidecar assets", err)
			}
			cfg.Extras = nil
			next := checkPEExport(t, first, dest, data, cfg)
			loaded, cleanup, err := Load(next, kind)
			defer cleanup()
			if err != nil || loaded == nil || len(loaded.Extras) != 0 {
				t.Fatal("old preset survived re-export", err)
			}
			launcher := filepath.Join(t.TempDir(), "OrcaBox-Start.exe")
			if err := CopyLauncher(first, launcher); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(launcher); err != nil || !bytes.Equal(got, data) {
				t.Fatal("launcher changed the PE", err)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(launcher), sidecar)); !os.IsNotExist(err) {
				t.Fatal("copied team preset alongside launcher")
			}
			if err := os.Remove(filepath.Join(filepath.Dir(next), sidecar)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := Load(next, kind); err == nil {
				t.Fatal("partial extraction silently enabled administrator mode")
			}
		})
	}
}

func TestPECertificateRejectsOldOverlay(t *testing.T) {
	cfg := schema.Builtin{AppKind: schema.Offline, Role: "user", Gateway: "https://old.test"}
	addPreset := func(image []byte) []byte {
		b := bytes.NewBuffer(bytes.Clone(image))
		if err := writePack(b, int64(len(image)), cfg); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	plain := unsignedPE(t, false)
	cert := withCertificateTable(t, plain)
	damaged := addPreset(plain)
	dirHeader := bytes.Index(damaged, []byte("PK\x01\x02"))
	if dirHeader < 0 {
		t.Fatal("fixture missing central directory")
	}
	damaged[dirHeader] = 0
	for name, data := range map[string][]byte{
		"before-certificate": withCertificateTable(t, addPreset(plain)),
		"damaged-directory":  withCertificateTable(t, damaged),
		"after-certificate":  addPreset(cert),
		"truncated":          cert[:len(cert)-1],
	} {
		t.Run(name, func(t *testing.T) {
			exe := filepath.Join(t.TempDir(), "app.exe")
			writeFixture(t, exe, data)
			dir := t.TempDir()
			if _, err := Export(exe, dir, cfg); err == nil {
				t.Fatal("exported an ambiguous executable")
			}
			if err := CopyLauncher(exe, filepath.Join(dir, "launcher.exe")); err == nil {
				t.Fatal("copied ambiguous launcher")
			}
			if _, _, err := Load(exe, cfg.AppKind); err == nil {
				t.Fatal("unexpected preset fallback")
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal("unexpected output left on disk", err)
			}
		})
	}
}

func TestPECompanionValidation(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "OrcaBox-Installer-User.exe")
	cfg := schema.Builtin{Role: "user", AppKind: schema.Offline}
	writeFixture(t, exe, withCertificateTable(t, unsignedPE(t, false)))
	path := filepath.Join(dir, sidecar)
	var b bytes.Buffer
	if err := writePack(&b, 0, cfg); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, path, b.Bytes())
	if _, _, err := Load(exe, schema.Online); err == nil {
		t.Fatal("accepted the wrong kind of companion")
	}
	b.Reset()
	b.WriteString("prefix")
	if err := writePack(&b, int64(b.Len()), cfg); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, path, b.Bytes())
	if _, _, err := Load(exe, schema.Offline); err == nil {
		t.Fatal("accepted an appended preset in place of a sidecar")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(exe, schema.Offline); err == nil {
		t.Fatal("accepted a directory in place of a sidecar")
	}
}

func TestWindowsExecutableDistribution(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("requires the Windows Go test executable")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg := schema.Builtin{Role: "user", AppKind: schema.Offline, Gateway: "https://team.test"}
	legacy, err := Export(exe, dir, cfg)
	if err != nil || filepath.Ext(legacy) != ".exe" {
		t.Fatal("unsigned executable should still support single-file exports", err)
	}
	got, cleanup, err := Load(legacy, cfg.AppKind)
	defer cleanup()
	if err != nil || got == nil || got.Gateway != cfg.Gateway {
		t.Fatal("legacy application failed to load", err)
	}
	cert := withCertificateTable(t, raw)
	original := filepath.Join(dir, "test-with-table.exe")
	writeFixture(t, original, cert)
	checkPEExport(t, original, dir, cert, cfg)
}
