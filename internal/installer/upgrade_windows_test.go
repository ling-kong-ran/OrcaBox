package installer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"orcabox/internal/schema"
)

// Opt in to local trust-store checks only. No process is started and the
// only extracted file is the package's setup executable in a private temp dir.
func TestRegisteredUpgradeSignatures(t *testing.T) {
	zip, cli := os.Getenv("ORCABOX_FULL_ZIP"), os.Getenv("ORCABOX_TEST_ORCA")
	if zip == "" || cli == "" {
		t.Skip("set ORCABOX_FULL_ZIP and ORCABOX_TEST_ORCA for offline signature checks")
	}
	root := t.TempDir()
	current, err := findUpgradeDesktop(root)
	must(t, err)
	if !strings.EqualFold(cli, current.cli) || current.version == "" {
		t.Fatal("unexpected local Orca registration")
	}
	pin, err := pinWorkbench(current.gui)
	must(t, err)
	must(t, pin.Close())
	bad := current
	bad.version = "999.999.999"
	if signedOrcaVersion(bad) {
		t.Fatal("accepted a registry version different from the signed launcher")
	}
	if launcher, ok := orcaProductVersion(current.cli, "Orca CLI Launcher"); ok && launcher != "" {
		gui, _ := orcaProductVersion(current.gui, "Orca")
		if reported := strings.TrimSuffix(gui, ".0"); reported != launcher {
			bad.version = reported
			if signedOrcaVersion(bad) {
				t.Fatal("accepted approximate GUI version over signed launcher")
			}
		}
	}
	if !validUpdateLocation(current, root) {
		t.Fatal("registered path and signed uninstaller did not pass verification")
	}
	bad = current
	bad.machine = !bad.machine
	if validUpdateLocation(bad, root) {
		t.Fatal("accepted a different installation scope")
	}
	bad = current
	bad.uninstall += " /S"
	if validUpdateLocation(bad, root) || validUpdateLocation(current, filepath.Dir(current.gui)) {
		t.Fatal("accepted an unexpected uninstall argument or overlapping root")
	}
	b, err := openBundle(zip)
	must(t, err)
	defer b.Close()
	if b.manifest.PackType != "full" || b.manifest.Orca == nil {
		t.Fatal("expected a full Windows bundle")
	}
	pkg := *b.manifest.Orca
	src, err := b.Open(pkg.Path)
	must(t, err)
	setup := filepath.Join(root, "Orca Setup.exe")
	err = writePayload(setup, src, 0600)
	must(t, src.Close())
	must(t, err)
	path, err := windows.UTF16PtrFromString(setup)
	must(t, err)
	// Simulate a Windows image with no cached root for this publisher.
	must(t, verifyPublisher(path, windows.Errno(windows.CERT_E_UNTRUSTEDROOT)))
	var d deployment
	defer d.releaseSetup()
	start := time.Now()
	must(t, d.verifyPinnedUpdate(current, root, setup, &pkg))
	first := time.Since(start)
	start = time.Now()
	must(t, d.verifyPinnedUpdate(current, root, setup, &pkg))
	t.Logf("Signature and digest: %s. Recheck with same protected handle: %s.", first, time.Since(start))
	wrong := pkg
	wrong.Version = "999.999.999"
	if verifyOrcaUpdate(current, root, setup, &wrong) == nil {
		t.Fatal("accepted an incorrect package version")
	}
	wrong = pkg
	wrong.SHA256 = strings.Repeat("0", 64)
	if verifyOrcaUpdate(current, root, setup, &wrong) == nil {
		t.Fatal("accepted an incorrect package hash")
	}
	t.Log("Verified signed local Orca", current.version, "and bundled setup", pkg.Version)
}

func TestStagedSetupPin(t *testing.T) {
	dir := physicalTempDir(t)
	setup := filepath.Join(dir, "local setup.exe")
	put(t, setup, "fixture")
	pkg := schema.Payload{Version: "1.2.3", SHA256: digest("fixture")}
	var d deployment
	defer d.releaseSetup()
	check := func() error { return verifySetup(setup, pkg.SHA256) }
	must(t, d.pinSetup(setup, pkg, check))
	if !d.sameSetup(setup, pkg) || d.sameSetup(setup, schema.Payload{}) || d.sameSetup(setup+".other", pkg) {
		t.Fatal("incorrect file or version match")
	}
	if os.WriteFile(setup, []byte("changed"), 0600) == nil || os.Remove(setup) == nil || os.Rename(setup, setup+".moved") == nil {
		t.Fatal("a staged executable was mutable after verification")
	}
	d.releaseSetup()
	must(t, os.WriteFile(setup, []byte("changed"), 0600))
	if d.sameSetup(setup, pkg) || d.pinSetup(setup, pkg, check) == nil || d.setupPin != nil {
		t.Fatal("verification result was reused after releasing the file")
	}
	must(t, os.Remove(setup))
}

func TestOrcaUpgradeVersionOrder(t *testing.T) {
	for _, tc := range []struct {
		next, installed string
		newer           bool
	}{
		{"1.4.326", "1.4.324", true},
		{"v1.10.0", "1.9.999", true},
		{"2.0.0", "v1.10.0", true},
		{"1.2.3.1", "1.2.3", true},
		{"1.2.3", "1.2.3.0", false},
		{"v1.2.3", "1.2.3", false},
		{"1.2.0", "1.3.0", false},
		{"1.0.0.9", "1.0.1", false},
		{"9.0.0-beta", "1.0.0", false},
		{"9.0.0", "1.0.0-rc", false},
		{"9.0.0+build", "1.0.0", false},
		{"9.0", "1.0.0", false},
		{"9.0.0", "", false},
		{"9..0", "1.0.0", false},
		{"4294967296.0.0", "1.0.0", false},
		{"9.0.0.0.1", "1.0.0", false},
		{"9.0.0 /S", "1.0.0", false},
	} {
		if newerOrca(tc.next, tc.installed) != tc.newer {
			t.Errorf("incorrect upgrade decision %q -> %q", tc.installed, tc.next)
		}
	}
}

// These tests exercise real file publication and journal recovery, but all
// desktop discovery, process checks, profile backups and setup calls are fake.
type upgradeFixture struct {
	d                          *deployment
	ops                        upgradeSteps
	current                    registeredDesktop
	backup, old, setup, staged string
	previousState              string
	busy                       bool
	calls                      []string
}

func newUpgradeFixture(t *testing.T, cached bool) *upgradeFixture {
	t.Helper()
	root := filepath.Join(t.TempDir(), "部署 目录")
	stage := filepath.Join(root, ".orcabox-prepare-123")
	path := "orca/Orca-setup.exe"
	const inert = "not executable, sample new setup"
	d := &deployment{
		stage:          stage,
		backupOrcaData: true,
		changed:        map[string]bool{stateName: true},
		state:          schema.State{InstallDir: root, InstalledAt: time.Now().UTC(), CanRollback: true, ReusedOrcaVersion: "1.4.324"},
	}
	d.state.Manifest = schema.Manifest{
		SchemaVersion: schema.SchemaVersion, PackType: "full", CreatedAt: d.state.InstalledAt,
		TargetOS: runtime.GOOS, TargetArch: runtime.GOARCH,
		Orca: &schema.Payload{Path: path, Version: "v1.4.326", SHA256: digest(inert)},
	}
	desktop := filepath.Join(t.TempDir(), "Program Files", "Orca")
	f := &upgradeFixture{
		d: d, old: "not executable, sample old setup",
		current: registeredDesktop{gui: filepath.Join(desktop, "Orca.exe"), cli: filepath.Join(desktop, "resources", "bin", "orca.exe"), version: d.state.ReusedOrcaVersion},
		backup:  filepath.Join(t.TempDir(), "private-backup"),
		setup:   filepath.Join(root, path), staged: filepath.Join(stage, path),
	}
	old := d.state
	old.InstalledAt, old.CanRollback = old.InstalledAt.Add(-time.Hour), false
	if cached {
		// prepareDesktop removes "orca" when the last install already stored
		// the same package but the user originally opted to keep the old IDE.
		f.old = inert
	} else {
		d.changed["orca"] = true
		old.Orca = &schema.Payload{Path: path, Version: "1.4.324", SHA256: digest(f.old)}
	}
	data, err := json.Marshal(old)
	must(t, err)
	f.previousState = string(data)
	put(t, f.setup, f.old)
	put(t, f.staged, inert)
	put(t, filepath.Join(root, stateName), f.previousState)
	f.ops = upgradeSteps{
		find: func(got string) (registeredDesktop, error) {
			if got != root {
				t.Fatal("unexpected installation root")
			}
			f.calls = append(f.calls, "find")
			return f.current, nil
		},
		running: func(registeredDesktop) (desktopUse, error) {
			f.calls = append(f.calls, "running")
			return desktopUse{gui: f.busy, visible: f.busy}, nil
		},
		verify: func(current registeredDesktop, dir, name string, pkg *schema.Payload) error {
			if current != f.current || dir != root || pkg != d.state.Orca {
				t.Fatal("verified a different installation")
			}
			switch name {
			case f.staged:
				f.calls = append(f.calls, "verify staged")
			case f.setup:
				f.calls = append(f.calls, "verify published")
			default:
				t.Fatal("verified an unexpected file")
			}
			return verifySetup(name, pkg.SHA256)
		},
		backup: func(ctx context.Context, version string, progress schema.Progress) (string, error) {
			f.calls = append(f.calls, "backup")
			if version != f.current.version {
				t.Fatal("wrong backup version")
			}
			put(t, filepath.Join(f.backup, "backup.json"), "private fixture")
			return f.backup, ctx.Err()
		},
		apply: func(current registeredDesktop, name string) error {
			if current != f.current || name != f.staged || content(t, name) != inert || f.d.backupOrcaData && content(t, filepath.Join(f.backup, "backup.json")) != "private fixture" {
				t.Fatal("would apply the wrong installer or run before backup")
			}
			f.calls = append(f.calls, "apply")
			f.current.version = "1.4.326"
			return nil
		},
	}
	return f
}

func (f *upgradeFixture) assertUnchanged(t *testing.T) {
	t.Helper()
	root := f.d.state.InstallDir
	if content(t, f.setup) != f.old || content(t, filepath.Join(root, stateName)) != f.previousState {
		t.Fatal("previous deployment was not preserved")
	}
	if _, err := os.Lstat(filepath.Join(root, journalName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected pending transaction")
	}
}

func TestPlanRegisteredUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cached bool
	}{{"new setup", false}, {"cached identical setup", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUpgradeFixture(t, tc.cached)
			var progress []int
			report := func(percent int, message, line string) {
				progress = append(progress, percent)
				if strings.Contains(message+line, f.backup) || strings.Contains(message+line, "private fixture") {
					t.Fatal("private backup data in progress")
				}
			}
			must(t, planUpgrade(context.Background(), f.d, report, f.ops))
			if f.d.upgrade == nil || f.d.changed["orca"] || slices.Contains(f.calls, "apply") {
				t.Fatal("explicit upgrade should be scheduled only for publication")
			}
			f.assertUnchanged(t)
			must(t, f.d.publish(nil))
			want := []string{"find", "verify staged", "running", "backup", "find", "verify staged", "running", "apply", "find"}
			if !slices.Equal(f.calls, want) || !slices.Equal(progress, []int{64, 68, 69, 70, 71}) {
				t.Fatalf("unexpected upgrade sequence %v / %v", f.calls, progress)
			}
			saved, err := Detect(f.d.state.InstallDir)
			must(t, err)
			if saved == nil || !saved.CanRollback || saved.ReusedOrcaVersion != "1.4.326" || saved.OrcaUpgradedFrom != "1.4.324" ||
				saved.OrcaBackupDir != f.backup || saved.Orca.Version != "v1.4.326" {
				t.Fatal("wrong version or recovery metadata")
			}
			if content(t, f.setup) != f.old {
				t.Fatal("replaced the old setup with an extra copy")
			}
		})
	}
}

func TestPlanUpgradeRefusesBeforePublication(t *testing.T) {
	for _, issue := range []string{"isolated", "no package", "same version", "downgrade", "changed registration", "lookup failed", "busy", "unknown process state", "path traversal", "bad setup", "backup failed", "cancelled after backup"} {
		t.Run(issue, func(t *testing.T) {
			f := newUpgradeFixture(t, false)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			injected := errors.New("mock error")
			switch issue {
			case "isolated":
				f.d.state.Isolated = true
			case "no package":
				f.d.state.Orca = nil
			case "same version":
				f.d.state.Orca.Version = "v1.4.324"
			case "downgrade":
				f.d.state.Orca.Version = "1.4.301"
			case "changed registration":
				f.current.version = "1.4.325"
			case "lookup failed":
				f.ops.find = func(string) (registeredDesktop, error) { return registeredDesktop{}, injected }
			case "busy":
				f.busy = true
			case "unknown process state":
				f.ops.running = func(registeredDesktop) (desktopUse, error) { return desktopUse{}, injected }
			case "path traversal":
				f.d.state.Orca.Path = "../other.exe"
			case "bad setup":
				put(t, f.staged, "tampered")
			case "backup failed":
				f.ops.backup = func(context.Context, string, schema.Progress) (string, error) { return "", injected }
			case "cancelled after backup":
				backup := f.ops.backup
				f.ops.backup = func(ctx context.Context, v string, progress schema.Progress) (string, error) {
					name, err := backup(ctx, v, progress)
					cancel()
					return name, err
				}
			}
			err := planUpgrade(ctx, f.d, reporter(nil), f.ops)
			if err == nil || f.d.upgrade != nil || slices.Contains(f.calls, "apply") || f.d.state.OrcaUpgradedFrom != "" {
				t.Fatal("unsafe upgrade scheduled")
			}
			if issue == "busy" && !errors.Is(err, errOrcaRunning) || issue == "unknown process state" && !errors.Is(err, errDesktopStatus) {
				t.Fatal("running desktop was not reported")
			}
			if issue == "cancelled after backup" {
				if !errors.Is(err, context.Canceled) || content(t, filepath.Join(f.backup, "backup.json")) != "private fixture" {
					t.Fatal("lost completed backup on cancellation")
				}
			} else if slices.Contains(f.calls, "backup") {
				t.Fatal("backed up before passing checks")
			}
			f.assertUnchanged(t)
		})
	}
}

func TestUpgradeFailureRestoresDeploymentAndRetainsBackup(t *testing.T) {
	for _, issue := range []string{"registration changed", "now running", "replaced setup", "installer failed", "wrong version", "scope changed", "moved desktop", "moved launcher"} {
		t.Run(issue, func(t *testing.T) {
			f := newUpgradeFixture(t, false)
			apply := f.ops.apply
			f.ops.apply = func(current registeredDesktop, name string) error {
				must(t, apply(current, name))
				switch issue {
				case "installer failed":
					return errors.New("mock setup failure")
				case "wrong version":
					f.current.version = current.version
				case "scope changed":
					f.current.machine = !current.machine
				case "moved desktop":
					f.current.gui += ".other"
				case "moved launcher":
					f.current.cli += ".other"
				default:
					t.Fatal("setup called after failed safety check")
				}
				return nil
			}
			must(t, planUpgrade(context.Background(), f.d, reporter(nil), f.ops))
			if f.d.upgrade == nil {
				t.Fatal("missing simulated update")
			}
			switch issue {
			case "registration changed":
				f.current.uninstall = "other"
			case "now running":
				f.busy = true
			case "replaced setup":
				put(t, f.staged, "tampered after verification")
			}
			err := f.d.publish(nil)
			if err == nil || !strings.Contains(err.Error(), f.backup) {
				t.Fatalf("failed upgrade did not identify its backup: %v", err)
			}
			if content(t, filepath.Join(f.backup, "backup.json")) != "private fixture" {
				t.Fatal("failed upgrade removed backup")
			}
			f.assertUnchanged(t)
		})
	}
}

func TestInPlaceUpgradeBeforeAgentSwitch(t *testing.T) {
	for _, scenario := range []string{"success", "update fails", "agent switch fails"} {
		t.Run(scenario, func(t *testing.T) {
			f := newUpgradeFixture(t, false)
			f.d.backupOrcaData = false
			f.ops.backup = nil // a default update must never touch the profile
			must(t, os.Remove(f.setup))
			f.d.changed["agents/demo"] = true
			live := filepath.Join(f.d.state.InstallDir, "agents", "demo", "tool")
			staged := filepath.Join(f.d.stage, "agents", "demo", "tool")
			put(t, live, "before")
			put(t, staged, "after")
			update := f.ops.apply
			called := false
			f.ops.apply = func(current registeredDesktop, setup string) error {
				called = true
				if setup != f.staged || content(t, live) != "before" || content(t, staged) != "after" {
					t.Fatal("agents were published before the desktop update")
				}
				if scenario == "update fails" {
					return errors.New("simulated setup failure")
				}
				must(t, update(current, setup))
				if scenario == "agent switch fails" {
					// Simulate a missing component at publication. The live
					// agent will already have moved to the rollback snapshot.
					must(t, os.Remove(staged))
					must(t, os.Remove(filepath.Dir(staged)))
				}
				return nil
			}
			must(t, planUpgrade(context.Background(), f.d, reporter(nil), f.ops))
			err := f.d.publish(nil)
			if !called || f.d.changed["orca"] || f.d.state.OrcaBackupDir != "" {
				t.Fatalf("unexpected upgrade plan %v, %v", f.calls, err)
			}
			for _, name := range []string{f.setup, f.backup, filepath.Join(f.d.state.InstallDir, journalName)} {
				if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected leftover %s: %v", name, err)
				}
			}
			if scenario == "success" {
				must(t, err)
				if f.current.version != "1.4.326" || content(t, live) != "after" {
					t.Fatal("desktop or agent did not update")
				}
				return
			}
			if err == nil || content(t, live) != "before" || content(t, filepath.Join(f.d.state.InstallDir, stateName)) != f.previousState {
				t.Fatalf("lost previous agents or state: %v", err)
			}
			if (scenario == "agent switch fails") != strings.Contains(err.Error(), "本机 Orca 已更新") {
				t.Fatalf("wrong update outcome: %v", err)
			}
		})
	}
}

func TestConfirmedQuitOnlyAfterVerifyingUpdate(t *testing.T) {
	for _, scenario := range []string{"confirmed", "invalid setup", "reopened"} {
		t.Run(scenario, func(t *testing.T) {
			f := newUpgradeFixture(t, false)
			f.d.closeOrca, f.busy = true, true
			f.d.backupOrcaData = false
			f.ops.activity = func(exe string, quit bool) (bool, error) {
				if exe != f.current.gui || !quit || !slices.Contains(f.calls, "verify staged") || slices.Contains(f.calls, "quit") {
					t.Fatal("unsafe or repeated close request")
				}
				f.calls = append(f.calls, "quit")
				f.busy = false
				return false, nil
			}
			if scenario == "invalid setup" {
				put(t, f.staged, "wrong contents")
			}
			err := planUpgrade(context.Background(), f.d, reporter(nil), f.ops)
			if scenario == "invalid setup" {
				if err == nil || !f.busy || f.d.upgrade != nil {
					t.Fatal("tampered setup triggered a desktop close or update")
				}
				return
			}
			must(t, err)
			if f.busy {
				t.Fatal("missing close request")
			}
			if scenario == "reopened" {
				f.busy = true
				if err := f.d.publish(nil); !errors.Is(err, errOrcaRunning) || slices.Contains(f.calls, "apply") {
					t.Fatalf("updated while desktop reopened: %v", err)
				}
				f.assertUnchanged(t)
				return
			}
			must(t, f.d.publish(nil))
			if !slices.Contains(f.calls, "apply") {
				t.Fatal("verified update was not applied")
			}
		})
	}
}

func TestOrcaUpgradeCommand(t *testing.T) {
	const setup = `D:\传输 目录\Orca Setup.exe`
	const dir = `C:\Program Files\Orca 工作台`
	for _, tc := range []struct {
		machine bool
		scope   string
	}{{false, "/currentuser"}, {true, "/allusers"}} {
		current := registeredDesktop{gui: filepath.Join(dir, "Orca.exe"), machine: tc.machine}
		want := `"` + setup + `" --updated /S ` + tc.scope + " /D=" + dir
		if got := updateCommand(setup, current); got != want {
			t.Fatalf("expected exact scope and a final unquoted /D parameter, got %q", got)
		}
	}
}

func TestOrcaUpgradeFolderBoundaries(t *testing.T) {
	root := physicalTempDir(t)
	profile := filepath.Join(root, "用户 甲")
	dirs := orcaUserDirs{filepath.Join(profile, "AppData", "Roaming"), profile, filepath.Join(profile, "AppData", "Local")}
	install := filepath.Join(root, "deploy", "OrcaBox")
	standard := filepath.Join(dirs.local, "Programs", "Orca")
	for _, path := range []string{install, standard, filepath.Join(root, "Program Files", "Orca")} {
		must(t, os.MkdirAll(path, 0700))
	}
	for _, dir := range []string{standard, filepath.Join(root, "Program Files", "Orca")} {
		if !safeUpdateFolders(dir, install, dirs) {
			t.Fatal("a normal application location was refused before first launch")
		}
	}
	for _, protected := range []string{
		install, filepath.Join(dirs.roaming, "Orca"), filepath.Join(profile, ".orca"),
		filepath.Join(dirs.local, "OrcaBox", "orca-backups"),
	} {
		child := filepath.Join(protected, "Desktop")
		must(t, os.MkdirAll(child, 0700))
		for _, target := range []string{filepath.Dir(protected), protected, strings.ToUpper(protected), child} {
			if safeUpdateFolders(target, install, dirs) {
				t.Errorf("accepted target %q overlapping %q", target, protected)
			}
		}
		sibling := protected + "-other"
		must(t, os.MkdirAll(sibling, 0700))
		if !safeUpdateFolders(sibling, install, dirs) {
			t.Errorf("confused a shared name prefix with directory containment: %q", sibling)
		}
	}
	if !safeUpdateFolders(standard, install, dirs) {
		t.Fatal("personal data in LocalAppData must not block the standard program location")
	}
	for _, bad := range []string{"", ".", "relative", filepath.VolumeName(root) + `\`, `\\host\share\Orca`,
		`\\?\` + standard, standard + ".", standard + " ", standard + ":stream", standard + `\..\Orca`, standard + "\"\r\n/S"} {
		if safeUpdateFolders(bad, install, dirs) || safeUpdateFolders(standard, bad, dirs) {
			t.Fatalf("accepted an invalid or ambiguous update path %q", bad)
		}
	}
}

func TestOrcaUpgradeRejectsJunctions(t *testing.T) {
	dirs := orcaSandbox(t)
	install := physicalTempDir(t)
	desktop := physicalTempDir(t)
	if !safeUpdateFolders(desktop, install, dirs) {
		t.Fatal("unexpected initial folder check")
	}
	link := filepath.Join(physicalTempDir(t), "alias")
	orcaTestJunction(t, link, desktop)
	f, err := os.Open(link)
	must(t, err)
	defer f.Close()
	h := windows.Handle(f.Fd())
	if matchesOrcaPath(h, link) || !matchesOrcaPath(h, desktop) {
		t.Fatal("could not distinguish the physical directory from its alias")
	}
	if safeUpdateFolders(link, install, dirs) || safeUpdateFolders(desktop, link, dirs) {
		t.Fatal("accepted a redirected application or deployment")
	}
	orcaTestJunction(t, filepath.Join(dirs.local, "OrcaBox"), desktop)
	if safeUpdateFolders(desktop, install, dirs) {
		t.Fatal("ignored a redirected backup parent")
	}
}

func TestWaitForOrcaIdleReasons(t *testing.T) {
	for _, tc := range []struct {
		name     string
		use      desktopUse
		probeErr error
		consent  bool
		want     error
		detail   string
	}{
		{"manual exit not confirmed", desktopUse{gui: true, visible: true}, nil, false, errOrcaRunning, ""},
		{"tray has disappeared", desktopUse{gui: true}, nil, false, errOrcaRunning, "后台"},
		{"cli only", desktopUse{cli: true}, nil, true, errOrcaRunning, "CLI"},
		{"other session", desktopUse{other: true}, nil, true, errOrcaRunning, "其他登录会话"},
		{"both sessions", desktopUse{other: true, gui: true, visible: true}, nil, true, errOrcaRunning, "其他登录会话"},
		{"unknown", desktopUse{gui: true, visible: true}, windows.ERROR_ACCESS_DENIED, true, errDesktopStatus, "核实"},
		{"already closed", desktopUse{}, nil, true, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var quit func() error
			if tc.consent {
				quit = func() error { t.Fatal("unexpected close request"); return nil }
			}
			probe := func(registeredDesktop) (desktopUse, error) { return tc.use, tc.probeErr }
			err := waitForOrcaIdle(context.Background(), registeredDesktop{}, probe, 0, quit)
			if !errors.Is(err, tc.want) || err != nil && !strings.Contains(err.Error(), tc.detail) {
				t.Fatalf("wrong reason: %v", err)
			}
		})
	}
}

func TestWaitForOrcaIdleAfterWindowDisappears(t *testing.T) {
	calls, closes := 0, 0
	probe := func(registeredDesktop) (desktopUse, error) {
		calls++
		switch calls {
		case 1:
			return desktopUse{gui: true, visible: true}, nil
		case 2:
			return desktopUse{gui: true}, nil // only a background helper
		case 3:
			return desktopUse{}, windows.ERROR_ACCESS_DENIED // transient teardown
		case 4:
			return desktopUse{cli: true}, nil
		}
		return desktopUse{}, nil
	}
	err := waitForOrcaIdle(context.Background(), registeredDesktop{}, probe, 3*time.Second, func() error {
		closes++
		return nil
	})
	if err != nil || calls != 5 || closes != 1 {
		t.Fatalf("err=%v polls=%d requests=%d", err, calls, closes)
	}
}

func TestWaitForOrcaIdleCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	probe := func(registeredDesktop) (desktopUse, error) {
		calls++
		if calls == 1 {
			return desktopUse{gui: true, visible: true}, nil
		}
		cancel()
		return desktopUse{cli: true}, nil
	}
	err := waitForOrcaIdle(ctx, registeredDesktop{}, probe, time.Minute, func() error { return nil })
	if !errors.Is(err, context.Canceled) || calls != 2 {
		t.Fatalf("cancel = %v, calls=%d", err, calls)
	}
	if err := waitRegisteredIdle(ctx, "", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("preflight did not honor cancellation: %v", err)
	}
}

func TestUpgradeRechecksAfterSignatureVerification(t *testing.T) {
	f := newUpgradeFixture(t, false)
	// The publication check must observe a reopen during signature verification.
	f.d.backupOrcaData = false
	f.d.closeOrca = true
	verify := f.ops.verify
	f.ops.verify = func(current registeredDesktop, dir, name string, pkg *schema.Payload) error {
		if f.d.upgrade != nil {
			f.busy = true
		}
		return verify(current, dir, name, pkg)
	}
	f.ops.activity = func(string, bool) (bool, error) { t.Fatal("late check requested another close"); return false, nil }
	must(t, planUpgrade(context.Background(), f.d, reporter(nil), f.ops))
	if err := f.d.publish(nil); !errors.Is(err, errOrcaRunning) || slices.Contains(f.calls, "apply") {
		t.Fatalf("late reopen: %v (%v)", err, f.calls)
	}
	f.assertUnchanged(t)
}
