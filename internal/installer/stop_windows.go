package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	errStopWindow  orcaBusyReason = "Orca 仍有窗口、最小化窗口或保存提示，请先保存工作并关闭窗口后继续"
	errStopChanged orcaBusyReason = "Orca 已重新启动，新进程已保留。请保存工作并退出后点击“已退出，继续安装”。若仅剩后台进程，可在重新检查后再次确认结束"
	errStopDenied  orcaBusyReason = "当前账户没有权限停止 Orca 后台进程，请等待进程自行退出后继续"
	errStopPending orcaBusyReason = "Orca 后台进程尚未结束，请稍后继续检查"
)

var (
	stopWindowVisitor = windows.NewCallback(checkStopWindow)
	desktopIconic     = desktopUser32.NewProc("IsIconic")
	desktopIsWindow   = desktopUser32.NewProc("IsWindow")
	stopThreadWindows = desktopUser32.NewProc("EnumThreadWindows")
)

type stopWindowCheck struct {
	procs map[uint32]windows.Handle
	err   error
}

// A disabled main window, owned dialog or minimized window is still user
// work. Do not apply the narrower WM_CLOSE eligibility rules here.
func checkStopWindow(hwnd windows.HWND, data unsafe.Pointer) uintptr {
	check := (*stopWindowCheck)(data)
	if check.err != nil {
		return 1
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || pid == 0 {
		if ok, _, _ := desktopIsWindow.Call(uintptr(hwnd)); ok != 0 {
			check.err = errDesktopStatus
		}
		return 1
	}
	if check.procs[pid] == 0 {
		return 1
	}
	iconic, _, _ := desktopIconic.Call(uintptr(hwnd))
	var class [128]uint16
	if _, err := windows.GetClassName(hwnd, &class[0], int32(len(class))); err != nil {
		check.err = errDesktopStatus
	} else if windows.IsWindowVisible(hwnd) || iconic != 0 || windows.UTF16ToString(class[:]) == "#32770" {
		check.err = errStopWindow
	}
	return 1
}

func (set *desktopWindows) allowBackgroundStop() error {
	if set.cli || set.other {
		return set.blocked()
	}
	if !set.gui {
		return nil
	}
	check := &stopWindowCheck{procs: set.procs}
	if err := windows.EnumWindows(stopWindowVisitor, unsafe.Pointer(check)); err != nil {
		return errDesktopStatus
	}
	if check.err != nil {
		return check.err
	}
	// Check individual threads too, including windows on other desktops.
	// EnumThreadWindows returns zero when a thread has no windows.
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return errDesktopStatus
	}
	defer windows.CloseHandle(snap)
	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	seen := map[uint32]bool{}
	for err = windows.Thread32First(snap, &entry); err == nil; err = windows.Thread32Next(snap, &entry) {
		if set.procs[entry.OwnerProcessID] == 0 {
			continue
		}
		stopThreadWindows.Call(uintptr(entry.ThreadID), stopWindowVisitor, uintptr(unsafe.Pointer(check)))
		if check.err != nil {
			return check.err
		}
		seen[entry.OwnerProcessID] = true
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) || len(seen) != len(set.procs) {
		return errDesktopStatus
	}
	return nil
}

func stopProcessError(err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return errStopDenied
	}
	return errStopPending
}

// The read-only handle was selected by full image path, session and SID.
// Keep it live across OpenProcess, then verify the newly acquired handle
// refers to that same process before retaining any termination authority.
func openStopTarget(pid uint32, original windows.Handle, confirmedAt time.Time, current registeredDesktop, image os.FileInfo) (windows.Handle, error) {
	if pid == 0 || pid == uint32(os.Getpid()) {
		return 0, errDesktopStatus
	}
	live, err := liveDesktopProcess(original)
	if err != nil {
		return 0, errDesktopStatus
	}
	if !live {
		return 0, nil
	}
	if actual, err := windows.GetProcessId(original); err != nil || actual != pid {
		return 0, errDesktopStatus
	}
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(original, &created, &exited, &kernel, &user) != nil || created.Nanoseconds() <= 0 {
		return 0, errDesktopStatus
	}
	if created.Nanoseconds() >= confirmedAt.UnixNano() {
		return 0, errStopChanged
	}
	h, openErr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, pid)
	live, err = liveDesktopProcess(original)
	if err != nil || !live {
		if h != 0 {
			windows.CloseHandle(h)
		}
		if err != nil {
			return 0, errDesktopStatus
		}
		return 0, nil
	}
	if openErr != nil {
		return 0, stopProcessError(openErr)
	}
	var actual windows.Filetime
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if windows.GetProcessTimes(h, &actual, &exited, &kernel, &user) != nil || actual != created ||
		windows.QueryFullProcessImageName(h, 0, &buf[0], &size) != nil {
		windows.CloseHandle(h)
		return 0, errDesktopStatus
	}
	path := windows.UTF16ToString(buf[:size])
	if !strings.EqualFold(path, current.gui) {
		windows.CloseHandle(h)
		return 0, errDesktopStatus
	}
	file, err := os.Stat(path)
	if err != nil || !os.SameFile(file, image) {
		windows.CloseHandle(h)
		return 0, errDesktopStatus
	}
	return h, nil
}

// Re-enumerate before each stop, including process identity and all top-level
// windows. A newly launched process can veto the operation but can never be
// added to the original set, even if Windows recycled an old PID.
func verifyStopTargets(current registeredDesktop, targets *desktopWindows) error {
	return verifySelectedTargets(current, targets, captureDesktopProcesses)
}

func verifySelectedTargets(current registeredDesktop, targets *desktopWindows, capture desktopCapture) error {
	now, err := capture(current)
	if err != nil {
		return err
	}
	defer now.close()
	for pid := range now.procs {
		h := targets.procs[pid]
		if h == 0 {
			return errStopChanged
		}
		if live, err := liveDesktopProcess(h); err != nil {
			return errDesktopStatus
		} else if !live {
			return errStopChanged
		}
	}
	for pid, h := range targets.procs {
		if live, err := liveDesktopProcess(h); err != nil || live && now.procs[pid] == 0 {
			return errDesktopStatus
		}
	}
	return now.allowBackgroundStop()
}

// Upgrades must check the entire registered installation. A workbench restart
// uses the same safeguards with a narrower selection, excluding services.
func stopOrcaBackground(ctx context.Context, current registeredDesktop, confirmedAt time.Time) error {
	return stopSelectedBackground(ctx, current, confirmedAt, captureDesktopProcesses)
}

// Only called after explicit, one-shot consent and verification of the
// installed application. Never follow children or request elevated access.
func stopSelectedBackground(ctx context.Context, current registeredDesktop, confirmedAt time.Time, capture desktopCapture) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if confirmedAt.IsZero() || confirmedAt.After(time.Now()) ||
		!filepath.IsAbs(current.gui) || filepath.Clean(current.gui) != current.gui ||
		len(filepath.VolumeName(current.gui)) != 2 || strings.EqualFold(current.gui, current.cli) {
		return errDesktopStatus
	}

	set, err := capture(current)
	if err != nil {
		return err
	}
	defer set.close()
	if err := set.allowBackgroundStop(); err != nil {
		return err
	}
	if !set.gui {
		return ctx.Err()
	}

	f, err := os.Open(current.gui)
	if err != nil {
		return errDesktopStatus
	}
	defer f.Close()
	image, err := f.Stat()
	if err != nil || !image.Mode().IsRegular() || !matchesOrcaPath(windows.Handle(f.Fd()), current.gui) {
		return errDesktopStatus
	}
	targets := &desktopWindows{procs: map[uint32]windows.Handle{}}
	defer targets.close()
	// Obtain and check every handle before stopping even the first target.
	for pid, original := range set.procs {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := openStopTarget(pid, original, confirmedAt, current, image)
		if err != nil {
			return err
		}
		if h != 0 {
			targets.procs[pid] = h
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for _, h := range targets.procs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := verifySelectedTargets(current, targets, capture); err != nil {
			return err
		}
		if live, err := liveDesktopProcess(h); err != nil {
			return errDesktopStatus
		} else if !live {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return errStopPending
		}
		if err := windows.TerminateProcess(h, uint32(windows.ERROR_CANCELLED)); err != nil {
			if live, checkErr := liveDesktopProcess(h); checkErr != nil {
				return errDesktopStatus
			} else if live {
				return stopProcessError(err)
			}
			continue
		}
		// TerminateProcess is asynchronous. Wait for this actual handle to
		// signal, with a shared deadline and frequent cancellation points.
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			status, err := windows.WaitForSingleObject(h, 50)
			if err != nil {
				return errDesktopStatus
			}
			if status == windows.WAIT_OBJECT_0 {
				break
			}
			if status != uint32(windows.WAIT_TIMEOUT) {
				return errDesktopStatus
			}
			if time.Now().After(deadline) {
				return errStopPending
			}
		}
	}
	return ctx.Err()
}
