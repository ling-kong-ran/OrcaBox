package store

import (
	"os"
	"path/filepath"
	"testing"

	"orcabox/internal/schema"
)

func TestManagedAssets(t *testing.T) {
	s, err := Open(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "paper")
	if err = os.Mkdir(src, 0700); err != nil {
		t.Fatal(err)
	}
	orig := filepath.Join(src, "SKILL.md")
	if err = os.WriteFile(orig, []byte("v1"), 0600); err != nil {
		t.Fatal(err)
	}
	item := schema.Extra{Kind: "skill", Source: "local", Target: src, Name: "文稿"}
	if err = s.Add(item, true); err != nil {
		t.Fatal(err)
	}
	if err = s.Add(item, true); err == nil {
		t.Fatal("duplicate accepted")
	}
	if err = os.WriteFile(orig, []byte("v2"), 0600); err != nil {
		t.Fatal(err)
	}
	read, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	b := s.Selected(read, schema.Online)
	if len(b.Extras) != 1 || b.Extras[0].ID != "paper" {
		t.Fatal("missing selection")
	}
	managed := filepath.Join(b.Extras[0].Target, "SKILL.md")
	if data, err := os.ReadFile(managed); err != nil || string(data) != "v1" {
		t.Fatal("source was not copied on import")
	}
	if err = s.Delete("paper", true); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(managed); !os.IsNotExist(err) {
		t.Fatal("managed file was not removed")
	}
	if data, err := os.ReadFile(orig); err != nil || string(data) != "v2" {
		t.Fatal("deleted original")
	}
	if err = s.Update(func(a *Settings) error { a.Admin.ActiveID = "missing"; return nil }); err == nil {
		t.Fatal("invalid preset accepted")
	}
	if _, err = s.Read(); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidImports(t *testing.T) {
	s, err := Open(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []schema.Extra{
		{Kind: "mcp", Source: "npm", Target: "abc", Name: "a"},
		{Kind: "mcp", Source: "http", Target: "https://secret@host", Name: "b"},
		{Kind: "skill", Source: "http", Target: "https://host", Name: "c"},
		{Kind: "mcp", Source: "local", Target: t.TempDir(), Entry: "../file", Name: "d"},
	} {
		if err := s.Add(x, false); err == nil {
			t.Fatal("invalid extra accepted", x)
		}
	}
}
