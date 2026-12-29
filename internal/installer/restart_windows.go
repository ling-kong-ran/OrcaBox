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

type desktopWindows struct {
	procs   map[uint32]windows.Handle
	windows []windows.HWND
}

func collectDesktopWindow(hwnd windows.HWND, data unsafe.Pointer) uintptr {
	set := (*desktopWindows)(data)
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || set.procs[pid] == 0 || !windows.IsWindowVisible(hwnd) {
		return 1
	}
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
	var token windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	u, err := token.GetTokenUser()
	return err == nil && sid.Equals(u.User.Sid)
}

// The CLI, Electron helpers, and other installations can have the same file
// name. Only address windows owned by this login and the selected GUI path.
// Keep read-only process handles through dispatch to guard against PID reuse.
func desktopStatus(exe string, requestQuit bool) (bool, error) {
	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil {
		return false, err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, err
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(snap)
	group := &desktopWindows{procs: map[uint32]windows.Handle{}}
	defer func() {
		for _, h := range group.procs {
			windows.CloseHandle(h)
		}
	}()
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	name := filepath.Base(exe)
	buf := make([]uint16, 32768)
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), name) {
			continue
		}
		pid := entry.ProcessID
		var other uint32
		if windows.ProcessIdToSessionId(pid, &other) != nil || other != session {
			continue
		}
		h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
		if e != nil {
			continue
		}
		size := uint32(len(buf))
		if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) != nil ||
			!strings.EqualFold(filepath.Clean(windows.UTF16ToString(buf[:size])), filepath.Clean(exe)) ||
			!sameDesktopUser(h, user.User.Sid) {
			windows.CloseHandle(h)
			continue
		}
		group.procs[pid] = h
		if !requestQuit {
			return true, nil
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return false, err
	}
	if len(group.procs) == 0 {
		return false, nil
	}
	if err := windows.EnumWindows(visitDesktopWindow, unsafe.Pointer(group)); err != nil {
		return true, err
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
		if status, err := windows.WaitForSingleObject(h, 0); err != nil || status != uint32(windows.WAIT_TIMEOUT) {
			continue
		}
		if ok, _, err := desktopClose.Call(uintptr(hwnd), 0x0010, 0, 0); ok == 0 {
			return true, err
		} // WM_CLOSE
	}
	// No visible window may mean the app is minimized to the tray. The
	// caller waits for a manual exit and times out without forcing one.
	return true, nil
}
