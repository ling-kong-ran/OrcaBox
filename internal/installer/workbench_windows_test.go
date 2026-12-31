package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// All processes in these tests are private copies of this test executable.
// No installed desktop, terminal or user session is opened or stopped.
func TestWorkbenchRestartFromTray(t *testing.T) {
	for _, mode := range []string{"tray", "background"} {
		t.Run(mode, func(t *testing.T) {
			current, other := stopFixtureApp(t), stopFixtureApp(t)
			target := startStopFixture(t, current.gui, mode)
			keep := []windows.Handle{
				startStopFixture(t, other.gui, "background"),
				startStopFixture(t, current.cli, "background"),
				startStopFixture(t, current.gui, "background", filepath.Join("path with spaces", "daemon-entry.js"), "--socket", "test"),
				startStopFixture(t, current.gui, "background", filepath.Join("resources", "app.asar.unpacked", "out", "cli", "index.js"), "open"),
				startStopFixture(t, current.gui, "background", "--orca-internal-child=plugin-host-entry"),
				startStopFixture(t, current.gui, "background", "--type=renderer"),
				startStopFixture(t, current.gui, "background", "--serve", "--serve-json"),
			}
			if err := openDesktop(context.Background(), current.gui, false, desktopStatus, nil); !errors.Is(err, ErrRestartRequired) {
				t.Fatal("no confirmation requested", err)
			}
			assertStopFixture(t, target, true)
			// Reproduce the old timeout from the screenshot. Its normal
			// close hides the window, but the main process still owns the lock.
			if mode == "background" {
				err := waitForDesktopExit(context.Background(), current.gui, desktopStatus, 30*time.Millisecond)
				if !errors.Is(err, errDesktopBusy) {
					t.Fatal("graceful-only request unexpectedly stopped a tray app", err)
				}
				assertStopFixture(t, target, true)
			}
			starts := 0
			begin := time.Now()
			err := restartPinnedWorkbench(context.Background(), current.gui, begin, 2*time.Second, 120*time.Millisecond, func() error {
				starts++
				if time.Since(begin) < 120*time.Millisecond {
					t.Fatal("no grace period")
				}
				assertStopFixture(t, target, false)
				if live, err := desktopStatus(current.gui, false); live || err != nil {
					t.Fatal("workers blocked restart", err)
				}
				if use, err := orcaRunning(current); err != nil || !use.gui || !use.cli {
					t.Fatal("narrowing restart disabled upgrade occupancy checks")
				}
				return nil
			})
			must(t, err)
			if starts != 1 {
				t.Fatal("unexpected number of launches", starts)
			}
			if err := confirmWorkbenchStarted(context.Background(), current.gui, 50*time.Millisecond); !errors.Is(err, errRestartNotStarted) {
				t.Fatal("surviving helpers counted as a fresh launch", err)
			}
			for _, h := range keep {
				assertStopFixture(t, h, true)
			}
		})
	}
}

func TestWorkbenchRestartGuards(t *testing.T) {
	never := func() error { t.Fatal("unexpected launch"); return nil }
	for _, mode := range []string{"visible", "minimized", "dialog", "new-instance", "multiple", "cancelled", "unverified"} {
		t.Run(mode, func(t *testing.T) {
			current := stopFixtureApp(t)
			exe := current.gui
			fixture := mode
			if mode == "cancelled" || mode == "new-instance" || mode == "multiple" || mode == "unverified" {
				fixture = "background"
			}
			if mode == "unverified" {
				exe = filepath.Join(filepath.Dir(exe), "Orca.exe")
			}
			h := startStopFixture(t, exe, fixture)
			want := errRestartBusy
			if mode == "multiple" {
				second := startStopFixture(t, exe, "tray")
				defer assertStopFixture(t, second, true)
				want = errRestartAmbiguous
			}
			before := time.Now()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "new-instance" {
				before = time.Now().Add(-time.Minute)
				want = errRestartChanged
			} else if mode == "cancelled" {
				cancel()
				want = context.Canceled
			}
			var err error
			if mode == "unverified" {
				want = errRestartUnverified
				err = restartWithBackgroundStop(ctx, exe, before, never)
			} else {
				err = restartPinnedWorkbench(ctx, exe, before, 50*time.Millisecond, 50*time.Millisecond, never)
			}
			if !errors.Is(err, want) || strings.Contains(err.Error(), "托盘") {
				t.Fatalf("got %v, want %v", err, want)
			}
			assertStopFixture(t, h, true)
		})
	}
}

func TestWorkbenchWaitsForGracefulShutdown(t *testing.T) {
	t.Run("destroyed", func(t *testing.T) {
		testGracefulShutdown(t, "saving", 50*time.Millisecond)
	})
	t.Run("hidden before destruction", func(t *testing.T) {
		testGracefulShutdown(t, "saving-after-hide", 450*time.Millisecond)
	})
}

func testGracefulShutdown(t *testing.T, mode string, grace time.Duration) {
	t.Helper()
	current := stopFixtureApp(t)
	h := startStopFixture(t, current.gui, mode)
	var starts int
	err := restartPinnedWorkbench(context.Background(), current.gui, time.Now(), 3*time.Second, grace, func() error {
		starts++
		var code uint32
		must(t, windows.GetExitCodeProcess(h, &code))
		if code != 0 {
			t.Fatal("workbench was interrupted while saving", code)
		}
		return nil
	})
	must(t, err)
	if starts != 1 {
		t.Fatal("failed to reopen after a graceful exit", starts)
	}
}

func TestWorkbenchRestartNoWindowAndNoProcess(t *testing.T) {
	current := stopFixtureApp(t)
	starts := 0
	start := func() error { starts++; return nil }
	must(t, restartPinnedWorkbench(context.Background(), current.gui, time.Now(), time.Second, time.Second, start))
	if starts != 1 {
		t.Fatal("an already stopped workbench did not open")
	}
	if err := LaunchDesktop(context.Background(), t.TempDir(), LaunchOptions{StopOrcaBackground: true}); err == nil || !strings.Contains(err.Error(), "确认重启") {
		t.Fatal("background termination permitted without restart")
	}
}

func TestWorkbenchRole(t *testing.T) {
	for _, name := range []string{"--type=gpu-process", "--type=utility", "--serve", "--serve-port=42", "--serve-json",
		"--pid-record", "--launch-nonce=test", filepath.Join("profile", "daemon-entry.js"), "daemon-relay-entry.js",
		"--orca-internal-child", "--orca-uninstall-cleanup", "serve", "--serve-no-pairing", "-e", "--require",
		"--eval=...", "--inspect-brk", "server.MJS", "cli-entry.cjs", "index.js", "stdio-bridge.ts"} {
		if isWorkbenchCommand([]string{"Orca.exe", name}) {
			t.Error("worker matched the desktop", name)
		}
	}
	if !isWorkbenchCommand([]string{"Orca.exe", "--updated", filepath.Join(os.TempDir(), "my project")}) {
		t.Fatal("normal GUI invocation excluded")
	}
}
