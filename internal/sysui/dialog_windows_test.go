package sysui

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestPickAlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, folder := range []bool{false, true} {
		if path, err := Pick(ctx, folder); err != nil || path != "" {
			t.Fatalf("canceled picker returned %q %v", path, err)
		}
	}
}

func TestWideLongPath(t *testing.T) {
	s := `D:\OrcaBox\` + strings.Repeat(`含空格 的路径\`, 60) + "离线包 🐋.zip"
	if got := windows.UTF16PtrToString(wide(s)); got != s {
		t.Fatal("Unicode or long path was truncated")
	}
}

// These tests deliberately show a native modal window. Normal CI runs are
// non-interactive; opt in with ORCABOX_TEST_DIALOG=1 on a Windows desktop.
// No global key/mouse input, window enumeration or foreground-window closing.
func TestInteractiveWindowsDialog(t *testing.T) {
	if os.Getenv("ORCABOX_TEST_DIALOG") != "1" {
		t.Skip("requires a Windows desktop")
	}
	dir := filepath.Join(t.TempDir(), "中文 目录 & 版本")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "OrcaBox 离线包.zip")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		folder   bool
		selected string
	}{
		{"cancel initializing", false, ""},
		{"cancel request", false, ""},
		{"cancel blocked picker", false, ""},
		{"cancel folder", true, ""},
		{"choose zip", false, file},
		{"choose folder", true, dir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			type result struct {
				path string
				err  error
			}
			done := make(chan result, 1)
			go func() {
				if tc.selected == "" {
					v, err := dialog(ctx, tc.folder)
					done <- result{string(v), err}
				} else {
					v, err := preselectedDialog(ctx, tc.folder, tc.selected)
					done <- result{string(v), err}
				}
			}()
			tick := time.NewTicker(50 * time.Millisecond)
			defer tick.Stop()
			var owner, hwnd uintptr
			var visible time.Time
			acted := false
			deadline := time.After(10 * time.Second)
			for {
				select {
				case result := <-done:
					if result.err != nil || result.path != tc.selected || !acted {
						t.Fatalf("picker result %q (%v), visible %v, want %q", result.path, result.err, acted, tc.selected)
					}
					if _, exists := pickerOwners.Load(owner); exists {
						t.Fatal("owner registration leaked")
					}
					if windows.IsWindowVisible(windows.HWND(hwnd)) {
						t.Fatal("picker window leaked")
					}
					return
				case <-tick.C:
					if ctx.Err() != nil && !acted {
						t.Fatal("picker not visible before timeout")
					}
					if acted {
						continue
					}
					if hwnd == 0 {
						pickerOwners.Range(func(key, _ any) bool {
							owner = key.(uintptr)
							if tc.name == "cancel initializing" {
								cancel()
								acted = true
								return false
							}
							hwnd = ownedPopup(owner)
							return hwnd == 0
						})
						if hwnd != 0 {
							visible = time.Now()
						}
					} else if time.Since(visible) > 850*time.Millisecond {
						parent, _, _ := getWindow.Call(hwnd, gwOwner)
						if ownedPopup(owner) != hwnd || parent != owner {
							t.Fatal("picker lost ownership")
						}
						t.Logf("visible process-owned dialog, foreground=%t", windows.GetForegroundWindow() == windows.HWND(hwnd))
						acted = true
						if tc.name == "cancel request" {
							cancel()
							continue
						}
						if tc.name == "cancel blocked picker" {
							cancelBlockedDialog(t, owner, hwnd, cancel)
							continue
						}
						msg, wparam := uintptr(0x0010), uintptr(0) // WM_CLOSE
						if tc.selected != "" {
							msg, wparam = 0x0111, 1
						} // WM_COMMAND, IDOK
						posted, _, err := user32.NewProc("PostMessageW").Call(hwnd, msg, wparam, 0)
						if posted == 0 {
							t.Fatal(err)
						}
					}
				case <-deadline:
					t.Fatal("dialog did not exit")
				}
			}
		})
	}
}

// Reproduce the modal shell error shown for a missing Desktop or bad path.
// Closing it must never accept a confirmation or leave the picker hanging.
func cancelBlockedDialog(t *testing.T, owner, hwnd uintptr, cancel context.CancelFunc) {
	t.Helper()
	answer := make(chan int32, 1)
	go func() {
		code, _ := windows.MessageBox(windows.HWND(hwnd), wide("测试文件夹不可用"), wide("OrcaBox 测试"), windows.MB_OKCANCEL)
		answer <- code
	}()
	deadline := time.After(4 * time.Second)
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	blocked := false
	for {
		select {
		case <-tick.C:
			if !blocked {
				child := ownedPopup(owner)
				if parent, _, _ := getWindow.Call(child, gwOwner); child != 0 && parent == hwnd {
					blocked = true
					cancel()
				}
			}
		case code := <-answer:
			if !blocked || code != 2 { // IDCANCEL
				t.Fatalf("expected cancellation of our blocking dialog, got %d", code)
			}
			return
		case <-deadline:
			t.Fatal("blocked picker did not cancel")
		}
	}
}

// Configure a known, temporary directory and initial file choice using the
// same STA and picker as production, before confirming just our own window.
func preselectedDialog(ctx context.Context, folder bool, selected string) ([]byte, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
		return nil, err
	}
	defer windows.CoUninitialize()
	d, err := newFileDialog()
	if err != nil {
		return nil, err
	}
	self := uintptr(unsafe.Pointer(d))
	defer syscall.SyscallN(d.vt.release, self)
	if err = d.configure(folder); err != nil {
		return nil, err
	}
	var opts uint32
	hr, _, _ := syscall.SyscallN(d.vt.getOptions, self, uintptr(unsafe.Pointer(&opts)))
	if err = checkHR(hr); err != nil {
		return nil, err
	}
	if (opts&fosPickFolders != 0) != folder || opts&fosForceFileSystem == 0 {
		return nil, fmt.Errorf("wrong picker flags 0x%x", opts)
	}
	dir := selected
	if !folder {
		dir = filepath.Dir(selected)
	}
	iid, err := windows.GUIDFromString("{43826d1e-e718-42ee-bc55-a1e261c37bfe}")
	if err != nil {
		return nil, err
	}
	var item *shellItem
	create := windows.NewLazySystemDLL("shell32.dll").NewProc("SHCreateItemFromParsingName")
	hr, _, _ = create.Call(uintptr(unsafe.Pointer(wide(dir))), 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&item)))
	if err = checkHR(hr); err != nil {
		return nil, err
	}
	defer syscall.SyscallN(item.vt.release, uintptr(unsafe.Pointer(item)))
	hr, _, _ = syscall.SyscallN(d.vt.setFolder, self, uintptr(unsafe.Pointer(item)))
	if err = checkHR(hr); err != nil {
		return nil, err
	}
	if !folder {
		hr, _, _ = syscall.SyscallN(d.vt.setFileName, self, uintptr(unsafe.Pointer(wide(filepath.Base(selected)))))
		if err = checkHR(hr); err != nil {
			return nil, err
		}
	}
	return d.show(ctx)
}
