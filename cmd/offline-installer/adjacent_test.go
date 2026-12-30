package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAdjacentSkipsApplicationDistributions(t *testing.T) {
	dir := t.TempDir()
	put := func(name string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	put("OrcaBox-Installer-User.zip")
	put("OrcaBox-Packer-User-123abc45.ZIP")
	if got := adjacent(dir); got != "" {
		t.Fatalf("suggested application ZIP %q", got)
	}
	bundle := put("OrcaBox-windows-amd64-full-20261230-124800.zip")
	if got := adjacent(dir); got != bundle {
		t.Fatalf("expected the only offline bundle, got %q", got)
	}
	put("OrcaBox-windows-amd64-update-ext-20261230-124801.zip")
	if got := adjacent(dir); got != "" {
		t.Fatalf("silently chose between multiple bundles: %q", got)
	}
}
