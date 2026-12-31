package installer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// This helper is only launched from a private copy of the test binary. Its
// windows are off screen, never activate, and belong to the fixture alone.
func TestStopOrcaFixture(t *testing.T) {
	mode := os.Getenv("ORCABOX_STOP_FIXTURE")
	if mode == "" {
		return
	}
	if mode != "background" {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		class := "STATIC"
		style := uintptr(0x80000000) // WS_POPUP
		switch mode {
		case "visible", "tray", "saving", "saving-after-hide":
			style |= 0x10000000 // WS_VISIBLE
		case "minimized":
			style |= 0x20000000 // WS_MINIMIZE, even without WS_VISIBLE
		case "dialog":
			class = "#32770" // hidden save dialog
		default:
			t.Fatal("unknown fixture mode")
		}
		name, _ := windows.UTF16PtrFromString(class)
		hwnd, _, err := desktopUser32.NewProc("CreateWindowExW").Call(0x08000080, uintptr(unsafe.Pointer(name)), 0, style,
			30000, 30000, 120, 80, 0, 0, 0, 0)
		if hwnd == 0 {
			t.Fatal(err)
		}
		defer desktopUser32.NewProc("DestroyWindow").Call(hwnd)
		if mode == "tray" || mode == "saving" || mode == "saving-after-hide" {
			// Simulate both permanent close-to-tray and a transient hidden
			// window while the desktop is processing a normal close.
			must(t, os.WriteFile("ready", nil, 0600))
			peek := desktopUser32.NewProc("PeekMessageW")
			dispatch := desktopUser32.NewProc("DispatchMessageW")
			show := desktopUser32.NewProc("ShowWindow")
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				var msg struct {
					window windows.HWND
					id     uint32
					rest   [7]uintptr
				}
				if available, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1); available != 0 {
					if msg.id == 0x0010 {
						if mode == "saving" || mode == "saving-after-hide" {
							if mode == "saving-after-hide" {
								show.Call(hwnd, 0)
								time.Sleep(350 * time.Millisecond)
							}
							dispatch.Call(uintptr(unsafe.Pointer(&msg)))
							time.Sleep(600 * time.Millisecond) // finishing persistence after window destruction
							return
						}
						show.Call(hwnd, 0) // SW_HIDE, keeping the tray process
						break
					}
					dispatch.Call(uintptr(unsafe.Pointer(&msg)))
				}
				if _, err := os.Stat("release"); err == nil {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		if mode == "minimized" {
			if iconic, _, _ := desktopIconic.Call(hwnd); iconic == 0 {
				t.Fatal("fixture is not minimized")
			}
		}
	}
	must(t, os.WriteFile("ready", nil, 0600))
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat("release"); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("fixture timed out")
}

func stopFixtureApp(t *testing.T) registeredDesktop {
	t.Helper()
	// Process and file handles expose the full image path, even if TEMP
	// names the same directory through an 8.3 alias on Windows.
	root := physicalTempDir(t)
	const name = "OrcaBoxStopTestSample.exe"
	return registeredDesktop{gui: filepath.Join(root, name), cli: filepath.Join(root, "resources", "bin", name)}
}

func startStopFixture(t *testing.T, exe, mode string, args ...string) windows.Handle {
	t.Helper()
	if _, err := os.Stat(exe); errors.Is(err, os.ErrNotExist) {
		self, err := os.Executable()
		must(t, err)
		data, err := os.ReadFile(self)
		must(t, err)
		must(t, os.MkdirAll(filepath.Dir(exe), 0700))
		must(t, os.WriteFile(exe, data, 0700))
	}
	cmd := exec.Command(exe, "-test.run=^TestStopOrcaFixture$")
	if len(args) > 0 {
		cmd.Args = append(append(cmd.Args, "--"), args...)
	}
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "ORCABOX_STOP_FIXTURE=" + mode, "GORACE=atexit_sleep_ms=0"}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	must(t, cmd.Start())
	done := make(chan struct{})
	var childErr error
	go func() { childErr = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = os.WriteFile(filepath.Join(cmd.Dir, "release"), nil, 0600)
		<-done
		if childErr != nil && cmd.ProcessState.ExitCode() != int(windows.ERROR_CANCELLED) {
			t.Errorf("helper: %v %s", childErr, output.String())
		}
	})
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	must(t, err)
	t.Cleanup(func() { windows.CloseHandle(h) })
	for {
		if _, err := os.Stat(filepath.Join(cmd.Dir, "ready")); err == nil {
			return h
		}
		select {
		case <-done:
			t.Fatalf("helper exited early: %v %s", childErr, output.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func assertStopFixture(t *testing.T, h windows.Handle, alive bool) {
	t.Helper()
	if live, err := liveDesktopProcess(h); err != nil || live != alive {
		t.Fatalf("live=%t, want %t, err=%v", live, alive, err)
	}
	if !alive {
		var code uint32
		must(t, windows.GetExitCodeProcess(h, &code))
		if code != uint32(windows.ERROR_CANCELLED) {
			t.Fatalf("wrong exit code %d", code)
		}
	}
}

func TestStopOrcaBackgroundOnlySelectedInstallation(t *testing.T) {
	current, other := stopFixtureApp(t), stopFixtureApp(t)
	target := startStopFixture(t, current.gui, "background")
	second := startStopFixture(t, current.gui, "background")
	independent := startStopFixture(t, other.gui, "background")
	must(t, stopOrcaBackground(context.Background(), current, time.Now()))
	assertStopFixture(t, target, false)
	assertStopFixture(t, second, false)
	assertStopFixture(t, independent, true)
	// A repeated passive check has nothing to stop in the selected directory.
	must(t, stopOrcaBackground(context.Background(), current, time.Now()))
	assertStopFixture(t, independent, true)
}

func TestStopOrcaBackgroundProtectsLiveWork(t *testing.T) {
	for _, kind := range []string{"visible", "minimized", "dialog", "cli"} {
		t.Run(kind, func(t *testing.T) {
			current := stopFixtureApp(t)
			background := startStopFixture(t, current.gui, "background")
			exe, mode := current.gui, kind
			if kind == "cli" {
				exe, mode = current.cli, "background"
			}
			protected := startStopFixture(t, exe, mode)
			initial, err := captureDesktopProcesses(current)
			must(t, err)
			defer initial.close()
			for _, err := range []error{
				verifyStopTargets(current, initial),
				stopOrcaBackground(context.Background(), current, time.Now()),
			} {
				if !errors.Is(err, errOrcaRunning) || strings.Contains(err.Error(), "托盘") {
					t.Fatalf("unsafe or unhelpful result %v", err)
				}
				if kind == "cli" && !strings.Contains(err.Error(), "CLI") || kind != "cli" && !errors.Is(err, errStopWindow) {
					t.Fatalf("wrong reason %v", err)
				}
			}
			assertStopFixture(t, background, true)
			assertStopFixture(t, protected, true)
		})
	}
}

func TestStopOrcaBackgroundRejectsNewOrUnverifiedTargets(t *testing.T) {
	current := stopFixtureApp(t)
	initial := startStopFixture(t, current.gui, "background")
	original, err := captureDesktopProcesses(current)
	must(t, err)
	defer original.close()

	pid, err := windows.GetProcessId(initial)
	must(t, err)
	var session uint32
	must(t, windows.ProcessIdToSessionId(pid, &session))
	wrongUser, err := windows.CreateWellKnownSid(windows.WinNullSid)
	must(t, err)
	// Simulate a different login without querying or changing any account.
	for _, sidSession := range []uint32{session, session + 1} {
		set := desktopWindows{procs: map[uint32]windows.Handle{}}
		must(t, set.inspect(pid, sidSession, wrongUser, current, make([]uint16, 32768)))
		defer set.close()
		if !set.other || set.gui || len(set.procs) != 0 || !errors.Is(set.allowBackgroundStop(), errOrcaRunning) {
			t.Fatal("foreign process eligible for stop")
		}
	}
	var created, exit, kernel, user windows.Filetime
	must(t, windows.GetProcessTimes(initial, &created, &exit, &kernel, &user))
	confirmed := time.Unix(0, created.Nanoseconds()+100)
	late := startStopFixture(t, current.gui, "background")
	for _, err := range []error{
		verifyStopTargets(current, original),
		stopOrcaBackground(context.Background(), current, confirmed),
	} {
		if !errors.Is(err, errStopChanged) {
			t.Fatalf("new process not protected: %v", err)
		}
	}
	for _, when := range []time.Time{{}, time.Now().Add(time.Hour)} {
		if err := stopOrcaBackground(context.Background(), current, when); !errors.Is(err, errDesktopStatus) {
			t.Fatalf("invalid consent: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := stopOrcaBackground(ctx, current, time.Now()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel ignored: %v", err)
	}
	if err := stopProcessError(windows.ERROR_ACCESS_DENIED); !errors.Is(err, errOrcaRunning) || !strings.Contains(err.Error(), "权限") {
		t.Fatal("unexpected access failure", err)
	}
	assertStopFixture(t, initial, true)
	assertStopFixture(t, late, true)
}
