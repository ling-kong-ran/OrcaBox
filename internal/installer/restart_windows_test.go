package installer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// An off-screen, non-activating test window with the normal Win32 close
// handler. The helper exits only after its own window has been destroyed.
func TestDesktopWindowHelper(t *testing.T) {
	if os.Getenv("ORCABOX_WINDOW_FIXTURE") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, err := desktopUser32.NewProc("CreateWindowExW").Call(
		0x08000080, uintptr(unsafe.Pointer(name)), 0, 0x10cf0000,
		30000, 30000, 120, 80, 0, 0, 0, 0,
	)
	if hwnd == 0 {
		t.Fatal(err)
	}
	if err := os.WriteFile("ready", nil, 0600); err != nil {
		t.Fatal(err)
	}
	var msg [8]uint64
	get := desktopUser32.NewProc("GetMessageW")
	dispatch := desktopUser32.NewProc("DispatchMessageW")
	isWindow := desktopUser32.NewProc("IsWindow")
	for {
		if n, _, err := get.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0); n == 0 || n == ^uintptr(0) {
			t.Fatal("message loop", err)
		}
		dispatch.Call(uintptr(unsafe.Pointer(&msg[0])))
		if ok, _, _ := isWindow.Call(hwnd); ok == 0 {
			return
		}
	}
}

func TestDesktopWindowsSelectedCopy(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	t.Cleanup(cancel)
	start := func(subdir string) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), subdir)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		exe := filepath.Join(dir, "OrcaBoxWindowFixture.exe")
		if err := os.WriteFile(exe, body, 0700); err != nil {
			t.Fatal(err)
		}
		child, stop := context.WithCancel(ctx)
		cmd := exec.CommandContext(child, exe, "-test.run=^TestDesktopWindowHelper$")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "ORCABOX_WINDOW_FIXTURE=1")
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Start(); err != nil {
			stop()
			t.Fatal(err)
		}
		done := make(chan struct{})
		var waitErr error
		go func() { waitErr = cmd.Wait(); close(done) }()
		t.Cleanup(func() {
			stop()
			<-done
			if waitErr != nil {
				t.Errorf("window helper: %v %s", waitErr, output.String())
			}
		})
		for {
			select {
			case <-done:
				t.Fatalf("fixture closed before ready: %v %s", waitErr, output.String())
			case <-time.After(25 * time.Millisecond):
				if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
					return exe
				}
			}
		}
	}
	target := start("测试 1")
	other := start("测试 2")
	check := func(exe string, want bool) {
		t.Helper()
		if running, err := orcaRunning(registeredDesktop{gui: exe}); err != nil || running.gui != want {
			t.Fatalf("update status %s: got %v (%v), want %v", exe, running, err, want)
		}
		if running, err := desktopStatus(exe, false); err != nil || running != want {
			t.Fatalf("desktop status %s: got %v (%v), want %v", exe, running, err, want)
		}
	}
	check(target, true)
	check(other, true)
	if err := openDesktop(ctx, target, false, desktopStatus, nil); !errors.Is(err, ErrRestartRequired) {
		t.Fatal("missing confirmation", err)
	}
	started := false
	if err := openDesktop(ctx, target, true, desktopStatus, func() error {
		check(target, false)
		check(other, true)
		started = true
		return nil
	}); err != nil || !started {
		t.Fatal("restart", err)
	}
	if err := waitForDesktopExit(ctx, other, desktopStatus, 5*time.Second); err != nil {
		t.Fatal("other", err)
	}
}

// A non-windowed CLI fixture. It exits voluntarily on a private marker, with
// a hard deadline internal to the child in case the parent stops.
func TestDesktopCLIFixture(t *testing.T) {
	if os.Getenv("ORCABOX_FAKE_CLI") != "1" {
		return
	}
	must(t, os.WriteFile("ready", nil, 0600))
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat("release"); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("parent never released fixture")
}

func TestDesktopCLIAndSessionBoundaries(t *testing.T) {
	self, err := os.Executable()
	must(t, err)
	data, err := os.ReadFile(self)
	must(t, err)
	dir := t.TempDir()
	const name = "OrcaBoxCLIExitFixture.exe"
	current := registeredDesktop{gui: filepath.Join(dir, name), cli: filepath.Join(dir, "resources", "bin", name)}
	must(t, os.MkdirAll(filepath.Dir(current.cli), 0700))
	must(t, os.WriteFile(current.cli, data, 0700))
	cmd := exec.Command(current.cli, "-test.run=^TestDesktopCLIFixture$")
	cmd.Dir = dir
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "ORCABOX_FAKE_CLI=1", "GORACE=atexit_sleep_ms=0"}
	var output bytes.Buffer
	cmd.Stderr, cmd.Stdout = &output, &output
	must(t, cmd.Start())
	done := make(chan struct{})
	var childErr error
	go func() { childErr = cmd.Wait(); close(done) }()
	release := func() error { return os.WriteFile(filepath.Join(dir, "release"), nil, 0600) }
	t.Cleanup(func() {
		_ = release()
		<-done
		if childErr != nil {
			t.Errorf("fixture: %v %s", childErr, output.String())
		}
	})
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		select {
		case <-done:
			t.Fatal("CLI fixture closed before ready")
		case <-time.After(10 * time.Millisecond):
		}
	}
	pid := uint32(cmd.Process.Pid)
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	must(t, err)
	defer windows.CloseHandle(h)
	if live, err := liveDesktopProcess(h); err != nil || !live {
		t.Fatalf("live process: %t, %v", live, err)
	}

	// Simulate a different session number while inspecting only our own
	// fixture. A foreign GUI can block an upgrade but must never enter the
	// set of processes eligible for window close requests.
	var session uint32
	must(t, windows.ProcessIdToSessionId(pid, &session))
	set := desktopWindows{procs: map[uint32]windows.Handle{}}
	must(t, set.inspect(pid, session+1, nil, registeredDesktop{gui: current.cli}, make([]uint16, 32768)))
	if !set.other || set.gui || len(set.procs) != 0 {
		t.Fatalf("wrong session classification %+v", set.desktopUse)
	}

	// Even with an explicit close request for the desktop this launcher
	// cannot receive one. Delay the CLI's exit until the first idle probe.
	if active, err := desktopStatus(current.gui, true); err != nil || active {
		t.Fatalf("CLI matched the GUI: %v, %v", active, err)
	}
	calls := 0
	inspect := func(app registeredDesktop) (desktopUse, error) {
		use, err := orcaRunning(app)
		calls++
		if calls == 1 {
			if err != nil || !use.cli || use.gui || use.other {
				t.Fatalf("CLI classification %+v, %v", use, err)
			}
			must(t, release())
		}
		return use, err
	}
	err = waitForOrcaIdle(context.Background(), current, inspect, 4*time.Second, func() error {
		t.Fatal("unexpected close request for CLI")
		return nil
	})
	must(t, err)
	if calls < 2 {
		t.Fatal("did not wait for launcher")
	}
	<-done
	// The handle still exists after cmd.Wait. It must no longer count as
	// a running process even when its image path remains available.
	if live, err := liveDesktopProcess(h); err != nil || live {
		t.Fatalf("exited process marked active: %v, %v", live, err)
	}
}
