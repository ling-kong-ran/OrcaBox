package installer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

func TestRegistrationRejectsArbitraryExecutables(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(t.TempDir(), "other")
	r := registration{dir: dir, displayName: "Orca", publisher: "stablyai", version: "1.2.3", icon: filepath.Join(dir, "Orca.exe") + ",0"}
	put(t, filepath.Join(dir, "Orca.exe"), "not an official application")
	put(t, filepath.Join(dir, "resources/bin/orca.exe"), "not an official launcher")
	if _, err := checkRegistration(r, root); err == nil {
		t.Fatal("unsigned application accepted")
	}
	r.dir = filepath.Join(root, "desktop")
	if found, err := checkRegistration(r, root); err != nil || found.version != "" {
		t.Fatal("managed installation incorrectly treated as external")
	}
	for _, name := range []string{`\\host\shared\orca`, `C:\`, `.\portable`} {
		r.dir = name
		if _, err := checkRegistration(r, root); err == nil {
			t.Fatalf("unsafe installation path %q", name)
		}
	}
}

// Use an extracted official Windows distribution, never the live registry
// or an installer process. The early .NET stub omits product information.
func TestOfficialOrcaUpgradeFromLegacyLauncher(t *testing.T) {
	dir := os.Getenv("ORCABOX_TEST_OLD_ORCA_DIR")
	if dir == "" {
		t.Skip("set ORCABOX_TEST_OLD_ORCA_DIR to an extracted 1.4.184 desktop")
	}
	root := t.TempDir()
	r := registration{dir: dir, displayName: "Orca", publisher: "stablyai", version: "1.4.184",
		icon: filepath.Join(dir, "Orca.exe") + ",0", uninstall: `"` + filepath.Join(dir, "Uninstall Orca.exe") + `" /currentuser`}
	if setup := os.Getenv("ORCABOX_TEST_OLD_SETUP"); setup != "" {
		must(t, verifySetup(setup, "7765f7f085d04b7fe662ec664825fedd81427dd586023f945182a46e0a0cf5be"))
		must(t, verifyOrcaFile(setup, setupDescription, r.version))
	}
	current, err := checkRegistration(r, root)
	must(t, err)
	if !signedOrcaVersion(current) || !validUpdateLocation(current, root) {
		t.Fatal("official old desktop not eligible for in-place update")
	}
	if setup := os.Getenv("ORCABOX_TEST_NEW_SETUP"); setup != "" {
		must(t, verifyOrcaUpdate(current, root, setup, &schema.Payload{Version: "1.4.326", SHA256: "cf6863de9fe14456745c42846596471e520a793fbbca100b0198857674f18508"}))
	}
	current.version = "1.4.185"
	if signedOrcaVersion(current) {
		t.Fatal("registry version disagreement ignored")
	}
}

// Only read registry and signed application metadata. Do not open, execute,
// install or update any programs during this optional integration test.
func TestLocalOrcaRegistration(t *testing.T) {
	cli := os.Getenv("ORCABOX_TEST_ORCA")
	if cli == "" {
		t.Skip("set ORCABOX_TEST_ORCA to check the actual installed application")
	}
	root := t.TempDir()
	current, err := findRegisteredDesktop(root)
	must(t, err)
	if !strings.EqualFold(current.cli, cli) || current.version == "" {
		t.Fatalf("unexpected registered desktop %+v", current)
	}
	state := &schema.State{InstallDir: root}
	state.Orca = &schema.Payload{Version: "package"}
	must(t, refreshDesktop(state, false))
	if state.ReusedOrcaVersion != current.version || state.Orca.Version != "package" {
		t.Fatal("package and reused desktop versions were conflated")
	}
	for rel, want := range map[string]string{desktopGUI: current.gui, desktopCLI: current.cli} {
		got, err := selectDesktop(state, rel)
		must(t, err)
		if got != want {
			t.Fatalf("incorrect reused application path %q", got)
		}
	}
	// Exercise update and rollback selection without invoking the external
	// installer, launching Orca or changing any registry value.
	for _, withInstaller := range []bool{false, true} {
		d := deployment{state: *state, changed: map[string]bool{"orca": withInstaller}}
		d.state.ReusedOrcaVersion = ""
		d.state.Orca = &schema.Payload{Path: "orca/fixture.exe", Version: "new-package"}
		must(t, prepareDesktop(context.Background(), &d, state))
		if d.changed["orca"] || d.state.ReusedOrcaVersion != current.version || d.state.Orca.Version != "new-package" {
			t.Fatal("update lost track of registered Orca")
		}
		must(t, refreshDesktop(state, withInstaller))
		if state.ReusedOrcaVersion != current.version || state.Orca.Version != "package" {
			t.Fatal("rollback lost track of registered Orca")
		}
	}
	t.Log("Confirmed registered Orca", current.version)
}
