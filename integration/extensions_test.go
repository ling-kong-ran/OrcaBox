package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"orcabox/internal/bridge"
	"orcabox/internal/bundlezip"
	"orcabox/internal/installer"
	"orcabox/internal/packer"
	"orcabox/internal/schema"
)

// Exercise the real packer, including the directory layout and large
// plugin resources. Nothing in this fixture is registered or executed.
func packExtensions(t *testing.T) string {
	t.Helper()
	items := []schema.Extra{
		{Name: "团队规则", Kind: "rule", ID: "rule-team"},
		{Name: "审校", Kind: "role", ID: "role-editor", Alias: "editor"},
		{Name: "整理", Kind: "command", ID: "command-draft", Alias: "draft"},
		{Name: "示例", Kind: "plugin", ID: "plugin-example"},
	}
	for i, x := range items {
		root := t.TempDir()
		items[i].Target, items[i].Source = root, "local"
		body := "Instructions for " + x.Kind + "\n"
		if x.Kind == "plugin" {
			body = `{"manifestVersion":2,"execution":"data","id":"example","version":"1.0.0","name":"Example"}`
			if err := os.WriteFile(filepath.Join(root, "large.json"), bytes.Repeat([]byte(" "), 300<<10), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(root, schema.ExtensionEntry(x.Kind)), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	file, err := packer.Pack(context.Background(), schema.PackRequest{TargetOS: runtime.GOOS, TargetArch: runtime.GOARCH, PackType: "update-ext", CacheDir: t.TempDir(), OutputDir: t.TempDir(), Extras: items}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestExtensionExchange(t *testing.T) {
	name := packExtensions(t)
	z, err := zip.OpenReader(name)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var large, standard bool
	for _, f := range z.File {
		switch f.Name {
		case "plugins/plugin-example/large.json":
			large = f.Method == bundlezip.Zstandard
		case "manifest.json":
			standard = f.Method == zip.Deflate
		}
	}
	if !large || !standard {
		t.Fatal("incorrect payload compression")
	}
	m, err := installer.Inspect(name)
	if err != nil || m == nil || len(m.Extensions) != 4 || m.ExtraCount() != 4 || len(m.Files) != 5 {
		t.Fatal("manifest mismatch", m, err)
	}
}

func TestInstalledExtensionDistribution(t *testing.T) {
	full := os.Getenv("ORCABOX_FULL_ZIP")
	if full == "" {
		t.Skip("set ORCABOX_FULL_ZIP to a matching full package")
	}
	dir := filepath.Join(t.TempDir(), "内网工作台")
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(name, home)
	}
	ctx := context.Background()
	req := schema.InstallRequest{Isolated: true, InstallDir: dir, ZipPath: full}
	if err := installer.Install(ctx, req, nil); err != nil {
		t.Fatal(err)
	}
	original, err := installer.Detect(dir)
	if err != nil || original == nil {
		t.Fatal(err)
	}
	if len(original.Extensions) > 0 {
		t.Skip("use a baseline without team extensions")
	}
	req.ZipPath = os.Getenv("ORCABOX_EXTENSIONS_ZIP")
	if req.ZipPath == "" {
		req.ZipPath = packExtensions(t)
	}
	delta, err := installer.Inspect(req.ZipPath)
	if err != nil || delta == nil || delta.PackType != "update-ext" || len(delta.Extensions) == 0 {
		t.Fatal("expected extension-only fixture", err)
	}
	if err := installer.Install(ctx, req, nil); err != nil {
		t.Fatal(err)
	}
	saved, err := installer.Detect(dir)
	if err != nil || saved == nil || len(saved.Extensions) != len(delta.Extensions) || !saved.CanRollback {
		t.Fatal("extension delta did not deploy", err)
	}
	// Exercise only the document publisher in this separate test profile.
	documents := *saved
	documents.Isolated = false
	if messages := bridge.SyncDocuments(home, &documents, original); len(messages) > 0 {
		t.Fatal("wrong destinations", messages)
	}
	expected := map[string]bool{}
	for _, e := range delta.Extensions {
		if schema.DocumentKind(e.Kind) {
			expected[e.Kind] = true
		}
	}
	total := 0
	for kind := range expected {
		report := documents.DocumentSync[kind]
		if report == nil || report.Files < 5 || report.Failed > 0 {
			t.Fatal("missing deployment for", kind, report)
		}
		total += report.Files
	}
	if len(documents.DocumentSync) != len(expected) || total != len(documents.ExtensionFiles) {
		t.Fatal("unexpected document destinations", documents.DocumentSync)
	}
	t.Logf("Deployed %d extensions, %d document files, no plugin execution", len(saved.Extensions), len(documents.ExtensionFiles))
	if err := installer.Rollback(ctx, dir, true, nil); err != nil {
		t.Fatal(err)
	}
	restored, err := installer.Detect(dir)
	if err != nil || restored == nil || len(restored.Extensions) > 0 || !restored.InstalledAt.Equal(original.InstalledAt) {
		t.Fatal("failed to restore previous installation", err)
	}
	restored.Isolated = false
	if messages := bridge.RestoreDocuments(home, restored, &documents); len(messages) > 0 {
		t.Fatal(messages)
	}
	for relative := range documents.ExtensionFiles {
		if _, err := os.Lstat(filepath.Join(home, relative)); !os.IsNotExist(err) {
			t.Fatalf("left %s on rollback", relative)
		}
	}
}
