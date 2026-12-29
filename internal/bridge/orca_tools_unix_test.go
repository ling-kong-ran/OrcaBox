//go:build linux || darwin

package bridge

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCLIPathUsesUserProfilesOnlyOnce(t *testing.T) {
	home := tempProfile(t)
	dir := filepath.Join(home, "用户's 工作台", "resources", "bin")
	rc := filepath.Join(home, ".bashrc")
	const initial = "export PATH=\"/custom/bin:$PATH\"\n"
	must(t, os.WriteFile(rc, []byte(initial), 0600))
	linked := filepath.Join(home, "external-profile")
	must(t, os.WriteFile(linked, []byte("unrelated"), 0600))
	must(t, os.Symlink(linked, filepath.Join(home, ".bash_profile")))
	for i := 0; i < 2; i++ {
		must(t, addPathDir(dir))
	}
	data, err := os.ReadFile(rc)
	must(t, err)
	if !strings.HasPrefix(string(data), initial) || strings.Count(string(data), "# OrcaBox") != 1 {
		t.Fatal("existing profile was changed or duplicate entries were added")
	}
	content, err := os.ReadFile(linked)
	must(t, err)
	if string(content) != "unrelated" {
		t.Fatal("unexpected write through profile symlink")
	}
	// Source only the synthetic profile with a minimal child environment.
	cmd := exec.Command("/bin/sh", "-c", `. "$1"; printf '%s' "$PATH"`, "test", rc)
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	must(t, err)
	if string(out) != "/custom/bin:/usr/bin:/bin:"+dir {
		t.Fatalf("wrong shell PATH %q", out)
	}
}

func TestLinuxCLIProtectsScreenReader(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux CLI name")
	}
	tempProfile(t)
	s := sample(t)
	exe := mockOrca(t)
	if filepath.Base(exe) != "orca-ide" {
		t.Fatal("must not use the screen reader command")
	}
	must(t, os.WriteFile(filepath.Join(filepath.Dir(exe), "orca"), []byte("existing"), 0600))
	noPath := func(string) error { t.Fatal("must not expose a competing orca executable"); return nil }
	legacy := func(*exec.Cmd) error { return nil }
	if len(installOrcaTools(context.Background(), exe, s, nil, noPath, legacy)) != 2 {
		t.Fatal("expected PATH and offline capability warnings")
	}
}

func TestCLIPathDoesNotRewriteLinkedProfiles(t *testing.T) {
	home := tempProfile(t)
	external := filepath.Join(home, "external")
	must(t, os.WriteFile(external, []byte("keep"), 0600))
	for _, profile := range []string{".profile", ".bashrc", ".bash_profile", ".zshrc"} {
		must(t, os.Symlink(external, filepath.Join(home, profile)))
	}
	if addPathDir(filepath.Join(home, "bin")) == nil {
		t.Fatal("should report when no profile was safe to update")
	}
	got, err := os.ReadFile(external)
	must(t, err)
	if string(got) != "keep" {
		t.Fatal("modified a linked user profile")
	}
}
