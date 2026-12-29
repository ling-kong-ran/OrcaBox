package sysui

import (
	"context"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	createWindow        = user32.NewProc("CreateWindowExW")
	destroyWindow       = user32.NewProc("DestroyWindow")
	getWindowRect       = user32.NewProc("GetWindowRect")
	getWindow           = user32.NewProc("GetWindow")
	setWindowPos        = user32.NewProc("SetWindowPos")
	setForegroundWindow = user32.NewProc("SetForegroundWindow")
	postMessage         = user32.NewProc("PostMessageW")
	setTimer            = user32.NewProc("SetTimer")
	killTimer           = user32.NewProc("KillTimer")

	// A single callback for the process. Per-request Go state is never
	// passed to Windows or retained after the modal loop exits.
	pickerTick   = syscall.NewCallback(onPickerTimer)
	pickerOwners sync.Map // HWND -> *pickerState
)

type pickerState struct {
	ctx      context.Context
	raisedAt time.Time
	released bool
}

// The app runs its own HTTP server and has no GUI window of its own. Use the
// foreground window's position only to choose a monitor. Never disable that
// window: a click may have switched to an entirely unrelated application.
func newOwner() (uintptr, error) {
	const wsPopup = 0x80000000
	const wsExToolWindow = 0x80
	var rect windows.Rect
	getWindowRect.Call(uintptr(windows.GetForegroundWindow()), uintptr(unsafe.Pointer(&rect)))
	x, y := uintptr((rect.Left+rect.Right)/2), uintptr((rect.Top+rect.Bottom)/2)
	hwnd, _, err := createWindow.Call(wsExToolWindow, uintptr(unsafe.Pointer(wide("STATIC"))), uintptr(unsafe.Pointer(wide("OrcaBox"))), wsPopup, x, y, 1, 1, 0, 0, 0, 0)
	if hwnd == 0 {
		return 0, err
	}
	return hwnd, nil
}

const gwOwner = 4

func ownWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid)
	return pid == uint32(os.Getpid())
}

func ownedPopup(owner uintptr) uintptr {
	const gwEnabledPopup = 6
	if !ownWindow(owner) {
		return 0
	}
	hwnd, _, _ := getWindow.Call(owner, gwEnabledPopup)
	// A shell error such as "Location is not available" disables the
	// picker. GW_ENABLEDPOPUP then gives us its child dialog. Require the
	// complete chain of native dialogs to belong to this private owner.
	for w, depth := hwnd, 0; w != owner && depth < 4; depth++ {
		var class [16]uint16
		if !ownWindow(w) || !windows.IsWindowVisible(windows.HWND(w)) {
			return 0
		}
		if _, err := windows.GetClassName(windows.HWND(w), &class[0], int32(len(class))); err != nil ||
			windows.UTF16ToString(class[:]) != "#32770" {
			return 0
		}
		w, _, _ = getWindow.Call(w, gwOwner)
		if w == owner {
			return hwnd
		}
	}
	return 0
}

// IFileDialog::Show pumps these timer events on its STA thread. Posting the
// ordinary IDCANCEL command lets the shell finish initializing first. A
// re-entrant IFileDialog::Close during initialization can hang inside Show.
func onPickerTimer(owner, _, _, _ uintptr) uintptr {
	value, ok := pickerOwners.Load(owner)
	if !ok {
		return 0
	}
	state := value.(*pickerState)
	cancelled := state.ctx.Err() != nil
	if state.released && !cancelled {
		return 0
	}
	hwnd := ownedPopup(owner)
	if hwnd == 0 {
		return 0
	}
	if cancelled {
		parent, _, _ := getWindow.Call(hwnd, gwOwner)
		if parent == owner {
			postMessage.Call(hwnd, 0x0111, 2, 0) // WM_COMMAND, IDCANCEL
		} else if ownWindow(parent) {
			// Dismiss just the blocking modal, never consent to a prompt.
			// The next timer tick can cancel the original picker.
			postMessage.Call(hwnd, 0x0010, 0, 0) // WM_CLOSE
		}
		return 0
	}
	// Raise once, including when Windows denies background activation.
	// Restore the normal stacking order as soon as it receives focus.
	const noMoveOrResize = 0x1 | 0x2
	if state.raisedAt.IsZero() {
		state.raisedAt = time.Now()
		setWindowPos.Call(hwnd, ^uintptr(0), 0, 0, 0, 0, noMoveOrResize)
		setForegroundWindow.Call(hwnd)
	}
	if windows.GetForegroundWindow() == windows.HWND(hwnd) || time.Since(state.raisedAt) > 2*time.Second {
		state.released = true
		setWindowPos.Call(hwnd, ^uintptr(1), 0, 0, 0, 0, noMoveOrResize|0x10) // SWP_NOACTIVATE
	}
	return 0
}

func (d *fileDialog) show(ctx context.Context) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, nil
	}
	owner, err := newOwner()
	if err != nil {
		return nil, err
	}
	defer destroyWindow.Call(owner)
	pickerOwners.Store(owner, &pickerState{ctx: ctx})
	defer pickerOwners.Delete(owner)
	timer, _, err := setTimer.Call(owner, 1, 100, pickerTick)
	if timer == 0 {
		return nil, err
	}
	defer killTimer.Call(owner, timer)
	hr, _, _ := syscall.SyscallN(d.vt.show, uintptr(unsafe.Pointer(d)), owner)
	if uint32(hr) == hrCanceled || ctx.Err() != nil {
		return nil, nil
	}
	if err := checkHR(hr); err != nil {
		return nil, err
	}
	return d.result()
}
