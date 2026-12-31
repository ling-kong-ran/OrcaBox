package store

import (
	"os"
	"path/filepath"
	"testing"

	"orcabox/internal/schema"
)

func TestEditExtensionPreservesPreset(t *testing.T) {
	s, err := Open(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	item := schema.Extra{Name: "安全规范", Kind: "rule", Source: "local"}
	if err = s.SaveExtra(item, true, "first", false); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	first := s.Selected(cfg, schema.Online).Extras[0]
	item.ID = first.ID
	item.Name = "团队规范"
	if err = s.SaveExtra(item, true, "second", true); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(first.Target); !os.IsNotExist(err) {
		t.Fatal("stale asset")
	}
	if _, err = s.Document(item.ID, false); err == nil {
		t.Fatal("personal editor can see a team document")
	}
	if text, err := s.Document(item.ID, true); err != nil || text != "second" {
		t.Fatal(text, err)
	}
	role := schema.Extra{Name: "质量复核", Kind: "role", Source: "local", Alias: "audit"}
	if err = s.SaveExtra(role, false, "review", false); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveExtra(role, false, "again", false); err == nil {
		t.Fatal("duplicate alias")
	}
	role.ID, role.Alias = "role-audit", "other"
	if err = s.SaveExtra(role, false, "changed", true); err == nil {
		t.Fatal("alias changed under another ID")
	}
	reopened, err := Open(s.dir, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = reopened.Read()
	if err != nil {
		t.Fatal(err)
	}
	sent := reopened.Selected(cfg, schema.Online)
	if len(sent.Extras) != 1 || sent.Extras[0].ID != item.ID || sent.Extras[0].Name != item.Name {
		t.Fatal(sent)
	}
	data, err := os.ReadFile(filepath.Join(sent.Extras[0].Target, "AGENTS.md"))
	if err != nil || string(data) != "second" {
		t.Fatal(err, string(data))
	}
}
