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
		if running, err := orcaRunning(registeredDesktop{gui: exe}); err != nil || running != want {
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
