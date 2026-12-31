package installer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	desktopUser32      = windows.NewLazySystemDLL("user32.dll")
	desktopWindowOwner = desktopUser32.NewProc("GetWindow")
	desktopEnabled     = desktopUser32.NewProc("IsWindowEnabled")
	desktopClose       = desktopUser32.NewProc("PostMessageW")
	visitDesktopWindow = windows.NewCallback(collectDesktopWindow)
)

type desktopUse struct {
	gui, cli bool // same login and installation
	other    bool // same installation in another session or under another user
	visible  bool
	windows  []windows.HWND // only the windows eligible for a normal close
}

type desktopWindows struct {
	desktopUse
	procs map[uint32]windows.Handle
}

func collectDesktopWindow(hwnd windows.HWND, data unsafe.Pointer) uintptr {
	set := (*desktopWindows)(data)
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || set.procs[pid] == 0 || !windows.IsWindowVisible(hwnd) {
		return 1
	}
	set.visible = true
	// Send a normal window close only to enabled top-level windows. Never
	// dismiss or respond to an editor's save prompt or another owned dialog.
	owner, _, _ := desktopWindowOwner.Call(uintptr(hwnd), 4) // GW_OWNER
	enabled, _, _ := desktopEnabled.Call(uintptr(hwnd))
	var class [128]uint16
	if _, err := windows.GetClassName(hwnd, &class[0], int32(len(class))); err == nil &&
		owner == 0 && enabled != 0 && windows.UTF16ToString(class[:]) != "#32770" {
		set.windows = append(set.windows, hwnd)
	}
	return 1
}

func sameDesktopUser(h windows.Handle, sid *windows.SID) bool {
	same, err := desktopProcessUser(h, sid)
	return err == nil && same
}

func desktopProcessUser(h windows.Handle, sid *windows.SID) (bool, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return false, err
	}
	defer token.Close()
	u, err := token.GetTokenUser()
	if err != nil {
		return false, err
	}
	return sid.Equals(u.User.Sid), nil
}

// A process object can outlive its executable. A successful OpenProcess or
// QueryFullProcessImageName alone does not establish that the PID is live.
func liveDesktopProcess(h windows.Handle) (bool, error) {
	status, err := windows.WaitForSingleObject(h, 0)
	if err != nil {
		return false, err
	}
	switch status {
	case windows.WAIT_OBJECT_0:
		return false, nil
	case uint32(windows.WAIT_TIMEOUT):
		return true, nil
	}
	return false, errDesktopStatus
}

func (set *desktopWindows) inspect(pid, session uint32, sid *windows.SID, current registeredDesktop, buf []uint16) error {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) { // vanished since the snapshot
		return nil
	}
	if err != nil {
		return err
	}
	defer func() {
		if set.procs[pid] != h {
			windows.CloseHandle(h)
		}
	}()
	if live, err := liveDesktopProcess(h); err != nil || !live {
		return err
	}

	size := uint32(len(buf))
	err = windows.QueryFullProcessImageName(h, 0, &buf[0], &size)
	var gui, cli, own bool
	if err == nil {
		image := filepath.Clean(windows.UTF16ToString(buf[:size]))
		gui, cli = strings.EqualFold(image, current.gui), strings.EqualFold(image, current.cli)
		if !gui && !cli {
			return nil
		}
		var other uint32
		if err = windows.ProcessIdToSessionId(pid, &other); err == nil && session == other {
			own, err = desktopProcessUser(h, sid)
		}
	}
	// Token and image queries can race with teardown. Ignore the result,
	// including a query error, only when this same handle proves exit.
	if live, waitErr := liveDesktopProcess(h); waitErr != nil || !live {
		return waitErr
	}
	if err != nil {
		return err
	}
	if !own {
		set.other = true
	} else if gui {
		set.gui = true
		set.procs[pid] = h
	} else if cli {
		set.cli = true
	}
	return nil
}

func desktopStatus(exe string, requestQuit bool) (bool, error) {
	use, err := inspectDesktopWindows(registeredDesktop{gui: exe}, requestQuit, captureWorkbench)
	return use.gui, err
}

// For upgrades give visible windows time to save, then switch to a shorter
// read-only wait for tray processes, Electron helpers and CLI launchers.
func upgradeWindowStatus(exe string, requestQuit bool) (bool, error) {
	use, err := scanDesktop(registeredDesktop{gui: exe}, requestQuit)
	return use.visible, err
}

func (set *desktopWindows) close() {
	for _, h := range set.procs {
		windows.CloseHandle(h)
	}
}

// The caller owns the returned read-only handles. Never address an action
// by a bare PID obtained from a stale snapshot.
func captureDesktopProcesses(current registeredDesktop) (*desktopWindows, error) {
	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil {
		return nil, errDesktopStatus
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, errDesktopStatus
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, errDesktopStatus
	}
	defer windows.CloseHandle(snap)
	group := &desktopWindows{procs: map[uint32]windows.Handle{}}
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	gui, cli := filepath.Base(current.gui), filepath.Base(current.cli)
	buf := make([]uint16, 32768)
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if !strings.EqualFold(name, gui) && !strings.EqualFold(name, cli) {
			continue
		}
		if err := group.inspect(entry.ProcessID, session, user.User.Sid, current, buf); err != nil {
			group.close()
			return nil, errDesktopStatus
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		group.close()
		return nil, errDesktopStatus
	}
	return group, nil
}

type desktopCapture func(registeredDesktop) (*desktopWindows, error)

func scanDesktop(current registeredDesktop, requestQuit bool) (desktopUse, error) {
	return inspectDesktopWindows(current, requestQuit, captureDesktopProcesses)
}

// Keep process handles through dispatch to guard against PID reuse. The CLI,
// helpers in another session and other installations must never receive WM_CLOSE.
func inspectDesktopWindows(current registeredDesktop, requestQuit bool, capture desktopCapture) (desktopUse, error) {
	group, err := capture(current)
	if err != nil {
		return desktopUse{}, err
	}
	defer group.close()
	if !group.gui {
		return group.desktopUse, nil
	}
	if err := windows.EnumWindows(visitDesktopWindow, unsafe.Pointer(group)); err != nil {
		return desktopUse{}, errDesktopStatus
	}
	if !requestQuit {
		return group.desktopUse, nil
	}
	for _, hwnd := range group.windows {
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil {
			continue
		}
		h := group.procs[pid]
		if h == 0 {
			continue
		}
		if live, err := liveDesktopProcess(h); err != nil {
			return desktopUse{}, errDesktopStatus
		} else if !live {
			continue
		}
		if ok, _, err := desktopClose.Call(uintptr(hwnd), 0x0010, 0, 0); ok == 0 {
			if errors.Is(err, windows.ERROR_INVALID_WINDOW_HANDLE) {
				continue
			}
			if live, waitErr := liveDesktopProcess(h); waitErr == nil && !live {
				continue
			}
			return group.desktopUse, errDesktopQuit
		}
	}
	return group.desktopUse, nil
}
