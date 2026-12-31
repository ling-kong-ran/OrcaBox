package installer

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"orcabox/internal/schema"
)

// This process never invokes a real setup. It simulates the top-level
// directories produced by electron-builder's NSIS plug-ins and waits for
// the test observer to acknowledge each stage before advancing.
func TestSetupWorkspaceFixture(t *testing.T) {
	mode := os.Getenv("ORCABOX_TEST_SETUP")
	if mode == "" {
		return
	}
	dir := os.Getenv("ORCABOX_TEST_TEMP")
	root, err := os.Getwd()
	must(t, err)
	if dir == "" || !strings.HasPrefix(filepath.Base(dir), "ob-") || filepath.Dir(dir) != root ||
		os.Getenv("TMP") != dir || os.Getenv("TEMP") != dir || os.TempDir() != dir {
		t.Fatal("child did not receive private TEMP and TMP")
	}
	work := filepath.Join(dir, "nsMock.tmp")
	must(t, os.Mkdir(work, 0700))
	must(t, os.WriteFile(filepath.Join(work, "test.tmp"), nil, 0600))
	if mode == "fail" {
		os.Exit(7)
	}
	must(t, os.Mkdir(filepath.Join(work, "old-install"), 0700))
	// Exercise the same-volume rename that motivates the placement. The
	// identity of the small synthetic file must survive the move.
	previous := filepath.Join(root, "模拟工作台", "existing.txt")
	moved := filepath.Join(work, "old-install", "existing.txt")
	put(t, previous, "saved")
	original, err := os.Open(previous)
	must(t, err)
	before, err := original.Stat()
	must(t, original.Close())
	must(t, err)
	must(t, os.Rename(previous, moved))
	after, err := os.Stat(moved)
	must(t, err)
	if !os.SameFile(before, after) {
		t.Fatal("old file was copied instead of moved")
	}
	if mode == "interrupted" {
		os.Exit(9)
	}
	wait := func(name string) {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("missing %s", name)
	}
	wait("moved")
	must(t, os.WriteFile(filepath.Join(work, "app-64.7z"), nil, 0600))
	wait("archive")
	must(t, os.Mkdir(filepath.Join(work, "7z-out"), 0700))
	wait("copied")
	put(t, previous, "new")
}

func TestSetupSpacePrivateAndChildOnly(t *testing.T) {
	originalTMP, originalTEMP := os.Getenv("TMP"), os.Getenv("TEMP")
	self, err := os.Executable()
	must(t, err)
	self, err = filepath.EvalSymlinks(self)
	must(t, err)
	var d deployment
	defer d.releaseSetup()
	// Exercise actual CreateProcess with the same write/delete-denying
	// handle used for a signed setup, without running a real updater.
	must(t, d.pinSetup(self, schema.Payload{}, func() error { return nil }))
	for _, mode := range []string{"success", "fail", "interrupted"} {
		t.Run(mode, func(t *testing.T) {
			root := physicalTempDir(t)
			dest := filepath.Join(root, "模拟工作台")
			scratch, err := createSetupSpace(dest, []string{root}, 1024)
			must(t, err)
			if !scratch.same || filepath.Dir(scratch.path) != root || !scratch.intact() {
				t.Fatal("wrong workspace")
			}
			user, err := windows.GetCurrentProcessToken().GetTokenUser()
			must(t, err)
			must(t, verifyOrcaPrivate(scratch.path, user.User.Sid))
			// Use an isolated directory and a minimal environment even though
			// the real updater inherits the normal Windows environment.
			cmd := exec.Command(self)
			cmd.Dir = root
			cmd.Env = []string{
				"SystemRoot=" + os.Getenv("SystemRoot"), "GORACE=atexit_sleep_ms=0", "Tmp=bad", "temp=bad",
				"ORCABOX_TEST_SETUP=" + mode, "ORCABOX_TEST_TEMP=" + scratch.path,
			}
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: syscall.EscapeArg(self) + " -test.run=^TestSetupWorkspaceFixture$"}
			var output bytes.Buffer
			cmd.Stderr, cmd.Stdout = &output, &output
			var stages []string
			var preserved bool
			ack := map[string]string{setupMoving: "moved", setupArchive: "archive", setupUnpack: "copied"}
			report := func(percent int, msg, line string) {
				if percent != 68 || strings.Contains(msg+line, root) {
					t.Errorf("misleading or private progress: %d %s %s", percent, msg, line)
				}
				if os.Getenv("TMP") != originalTMP || os.Getenv("TEMP") != originalTEMP {
					t.Error("parent environment modified")
				}
				if strings.Contains(line, "已保留") {
					preserved = true
				}
				stage, _, _ := strings.Cut(msg, " · ")
				if marker, ok := ack[stage]; ok && !slices.Contains(stages, stage) {
					if !strings.Contains(msg, "已用时") {
						t.Error("missing elapsed time")
					}
					stages = append(stages, stage)
					if e := os.WriteFile(filepath.Join(scratch.path, marker), nil, 0600); e != nil {
						t.Error(e)
					}
				}
			}
			err = scratch.run(cmd, 68, report, 15*time.Millisecond)
			if mode == "success" {
				if err != nil || !slices.Equal(stages, []string{setupMoving, setupArchive, setupUnpack}) {
					t.Fatalf("stages %v, err=%v, child %s", stages, err, output.String())
				}
			} else if !errors.Is(err, errSetupFailed) || cmd.ProcessState.ExitCode() != map[string]int{"fail": 7, "interrupted": 9}[mode] {
				t.Fatalf("error %v, child %s", err, output.String())
			}
			if mode == "interrupted" {
				if !preserved || content(t, filepath.Join(scratch.path, "nsMock.tmp", "old-install", "existing.txt")) != "saved" {
					t.Fatal("lost old installation")
				}
				return
			}
			if _, err := os.Stat(scratch.path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("temporary directory was not removed: %v", err)
			}
		})
	}
}

func TestSetupSpaceLocation(t *testing.T) {
	root := physicalTempDir(t)
	dest := filepath.Join(root, "target")
	// Test the read-only root probe. All creates in these tests remain
	// confined to the isolated temporary tree, even on writable volumes.
	if c, ok := setupLocationAt(dest, filepath.VolumeName(root)+`\`); !ok || !c.same {
		t.Fatal("did not recognize the fixed NTFS volume of the fixture")
	}
	inside := filepath.Join(dest, "temp")
	fallback := filepath.Join(root, "备用")
	must(t, os.MkdirAll(inside, 0700))
	must(t, os.Mkdir(fallback, 0700))
	junction := filepath.Join(root, "redirect")
	orcaTestJunction(t, junction, fallback)
	if _, err := createSetupSpace(junction, []string{fallback}, 1); !errors.Is(err, errSetupSpace) {
		t.Fatalf("redirected installation allowed: %v", err)
	}
	blocked := []string{dest, inside, junction, filepath.Join(junction, "child"), "relative", `\\host\share\temp`, `\\?\` + root, root + `\..\escape`}
	for _, name := range blocked {
		if _, ok := setupLocationAt(dest, name); ok {
			t.Errorf("unsafe parent accepted: %s", name)
		}
	}
	if _, err := createSetupSpace(dest, blocked, 1); !errors.Is(err, errSetupSpace) {
		t.Fatal("invalid fallback", err)
	}
	if _, err := createSetupSpace(dest, []string{fallback}, ^uint64(0)); !errors.Is(err, errSetupSpace) {
		t.Fatal("insufficient space accepted", err)
	}
	a, err := createSetupSpace(dest, append(blocked, fallback), 1)
	must(t, err)
	b, err := createSetupSpace(dest, []string{fallback}, 1)
	must(t, err)
	if a.path == b.path || filepath.Dir(a.path) != fallback || !a.remove() || !b.intact() || !b.remove() {
		t.Fatal("workspaces were not independent")
	}
}

func TestSetupSpacePlacement(t *testing.T) {
	const gib = uint64(1 << 30)
	choices := []setupLocation{
		{"other", 16 * gib, false},
		{"same-but-long", 8 * gib, true},
		{"same", 8 * gib, true},
	}
	rankSetupLocations(choices, gib/2)
	if choices[0].parent != "same" {
		t.Fatal("did not prefer a short path on target volume", choices)
	}
	rankSetupLocations(choices, 2*gib)
	if choices[0].parent != "other" {
		t.Fatal("did not choose a roomier local drive", choices)
	}
	rankSetupLocations(choices, 3*gib)
	if choices[0].parent != "other" {
		t.Fatal("did not maximize remaining space", choices)
	}
}

func TestSetupSpaceCleanup(t *testing.T) {
	root := physicalTempDir(t)
	dest := filepath.Join(root, "dest")
	scratch, err := createSetupSpace(dest, []string{root}, 1)
	must(t, err)
	must(t, os.Rename(scratch.path, filepath.Join(root, "detached")))
	marker := filepath.Join(scratch.path, "keep.txt")
	put(t, marker, "unrelated")
	if scratch.remove() || content(t, marker) != "unrelated" {
		t.Fatal("removed a replaced directory")
	}

	work, err := createSetupSpace(dest, []string{root}, 1)
	must(t, err)
	target := filepath.Join(root, "unrelated")
	keep := filepath.Join(target, "7z-out", "keep.txt")
	put(t, keep, "private")
	orcaTestJunction(t, filepath.Join(work.path, "nsFake.tmp"), target)
	if stage, old := work.observe(); old || stage != setupRunning {
		t.Fatal("followed a junction while probing", stage)
	}
	if !work.remove() || content(t, keep) != "private" {
		t.Fatal("followed a junction during cleanup")
	}

	unused, err := createSetupSpace(dest, []string{root}, 1)
	must(t, err)
	if err := unused.run(exec.Command(filepath.Join(root, "missing.exe")), 71, nil, time.Hour); !errors.Is(err, errSetupFailed) {
		t.Fatalf("start failure %v", err)
	}
	if _, err := os.Stat(unused.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing start failure cleanup", err)
	}
}

func TestSetupElevationScope(t *testing.T) {
	for _, tc := range []struct {
		label             string
		machine, admin    bool
		ordinaryErr       error
		ordinary, request int
		want              error
	}{
		{"user", false, false, nil, 1, 0, nil},
		{"machine", true, false, nil, 0, 1, errSetupCancelled},
		{"already elevated", true, true, nil, 1, 0, nil},
		{"denied by policy", false, false, errSetupFailed, 1, 0, errSetupFailed},
		{"elevation required", false, false, windows.ERROR_ELEVATION_REQUIRED, 1, 1, errSetupCancelled},
		{"no loop", false, true, windows.ERROR_ELEVATION_REQUIRED, 1, 0, errSetupFailed},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var starts, prompts int
			err := launchSetup(tc.machine, tc.admin, func() error { starts++; return tc.ordinaryErr }, func() error { prompts++; return errSetupCancelled })
			if starts != tc.ordinary || prompts != tc.request || !errors.Is(err, tc.want) {
				t.Fatalf("starts %d, prompts %d, result %v", starts, prompts, err)
			}
		})
	}
}

// Mock only the OS consent dialog. Validation and the installer lock run
// normally. No real installation or UAC prompt is allowed during tests.
func TestSetupElevationRequiresTrustedPayload(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "Orca Desktop")
	exe := filepath.Join(root, "Orca Setup.exe")
	put(t, exe, "unsigned")
	requested := false
	cancel := func(path, arguments string) (windows.Handle, error) {
		requested = true
		if path != exe || arguments != "--updated /S /allusers /D="+target {
			t.Fatal("wrong elevation arguments")
		}
		return 0, windows.ERROR_CANCELLED
	}
	cmd := func() string {
		return updateCommand(exe, registeredDesktop{gui: filepath.Join(target, "Orca.exe"), machine: true})
	}
	if err := runElevatedSetup(exe, target, cmd(), 68, nil, cancel); err == nil || requested {
		t.Fatal("elevated untrusted setup")
	}
	if sample := os.Getenv("ORCABOX_TEST_NEW_SETUP"); sample != "" {
		exe = sample
		if err := runElevatedSetup(exe, target, cmd()+" /unexpected", 68, nil, cancel); err == nil || requested {
			t.Fatal("accepted additional arguments")
		}
		if err := runElevatedSetup(exe, target, cmd(), 68, nil, cancel); !errors.Is(err, errSetupCancelled) || !requested {
			t.Fatalf("failed before simulated UAC: %v", err)
		}
	}
}
