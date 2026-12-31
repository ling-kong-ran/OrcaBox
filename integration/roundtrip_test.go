// Package integration tests the boundary between the separately linked apps.
package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"orcabox/internal/bridge"
	"orcabox/internal/installer"
	"orcabox/internal/packer"
	"orcabox/internal/schema"
)

func skill(t *testing.T, id string) schema.Extra {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# "+id), 0600); err != nil {
		t.Fatal(err)
	}
	return schema.Extra{ID: id, Name: id, Kind: "skill", Source: "local", Target: dir}
}

func delta(t *testing.T) string {
	t.Helper()
	req := schema.PackRequest{
		TargetOS: runtime.GOOS, TargetArch: runtime.GOARCH, PackType: "update-ext", CacheDir: t.TempDir(), OutputDir: t.TempDir(),
		Extras: []schema.Extra{skill(t, "team"), {ID: "wiki", Name: "内部知识库", Kind: "mcp", Source: "http", Target: "https://wiki.example.invalid/mcp"}},
	}
	out, err := packer.Pack(context.Background(), req, nil)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOfflineExchange(t *testing.T) {
	out := delta(t)
	m, err := installer.Inspect(out)
	if err != nil || len(m.Skills) != 1 || len(m.MCPs) != 1 || len(m.Files) != 1 {
		t.Fatal("mismatched manifest", m, err)
	}
	err = installer.Install(context.Background(), schema.InstallRequest{ZipPath: out, InstallDir: t.TempDir(), Isolated: true}, nil)
	if err == nil {
		t.Fatal("delta accepted on a new computer")
	}
	z, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 2 {
		t.Fatal("unrelated files included in extension package")
	}
}

// Opt-in: use a genuine full package without running any of its programs,
// changing global settings, or writing to the current user's home directory.
func TestFullRoundTrip(t *testing.T) {
	bundle := os.Getenv("ORCABOX_FULL_ZIP")
	if bundle == "" {
		t.Skip("pass a matching full package in ORCABOX_FULL_ZIP")
	}
	m, err := installer.Inspect(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if m.PackType != "full" || m.Orca == nil || len(m.Agents) == 0 {
		t.Fatal("expected a full agent package")
	}
	dir := filepath.Join(t.TempDir(), "内网 助手")
	ctx := context.Background()
	local := skill(t, "personal")
	const gateway = "https://models.example.invalid/v1"
	req := schema.InstallRequest{Isolated: true, ZipPath: bundle, InstallDir: dir, Gateway: gateway, APIKey: "test-not-a-real-secret", Extras: []schema.Extra{local}}
	if err = installer.Install(ctx, req, nil); err != nil {
		t.Fatal(err)
	}
	before, err := installer.Detect(dir)
	if err != nil || before == nil || before.CanRollback || len(before.Agents) != len(m.Agents) {
		t.Fatal("first installation", err)
	}
	if len(before.ServiceAgentIDs) != len(m.Agents) {
		t.Fatal("service scope did not follow the full ZIP")
	}
	for i, a := range m.Agents {
		if before.ServiceAgentIDs[i] != a.ID || before.Agents[i].ID != a.ID {
			t.Fatal("installation does not match the ZIP", a.ID)
		}
		if _, err := os.Stat(filepath.Join(dir, a.Path, a.Entry)); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("installed %d files, %d agents, Orca %s", len(m.Files), len(before.Agents), before.Orca.Version)
	if err = installer.Install(ctx, schema.InstallRequest{Isolated: true, ZipPath: delta(t), InstallDir: dir}, nil); err != nil {
		t.Fatal(err)
	}
	after, err := installer.Detect(dir)
	if err != nil || after == nil || !after.CanRollback || after.Gateway != gateway || len(after.Skills) < 2 {
		t.Fatal("failed to retain existing settings", err)
	}
	plugin, err := os.ReadFile(filepath.Join(dir, bridge.PluginDir, "orca-plugin.json"))
	if err != nil || !json.Valid(plugin) || !bytes.Contains(plugin, []byte("wiki.example.invalid")) {
		t.Fatal("invalid MCP plugin", err)
	}
	if err = installer.Rollback(ctx, dir, true, nil); err != nil {
		t.Fatal(err)
	}
	restored, err := installer.Detect(dir)
	if err != nil || restored == nil || restored.Gateway != gateway || !restored.InstalledAt.Equal(before.InstalledAt) {
		t.Fatal("snapshot was not restored", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "skills", "user", "personal", "SKILL.md")); err != nil || string(data) != "# personal" {
		t.Fatal("lost personal skills", err)
	}
	state, err := os.ReadFile(filepath.Join(dir, ".orcabox-state.json"))
	if err != nil || bytes.Contains(state, []byte(req.APIKey)) {
		t.Fatal("invalid stored state", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "builtin", "team")); !os.IsNotExist(err) {
		t.Fatal("unexpected team skill after rollback")
	}
}
