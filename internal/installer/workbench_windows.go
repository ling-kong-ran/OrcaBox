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
	"orcabox/internal/localfs"
)

// The terminal daemon can run out of the same Orca.exe as the desktop and
// is meant to outlive it. A restart must neither wait for nor stop that
// daemon, a standalone server or Electron child processes. An upgrade still
// uses captureDesktopProcesses because it needs exclusive file access.
func isWorkbenchCommand(args []string) bool {
	if len(args) == 0 || args[0] == "" {
		return false
	}
	for _, arg := range args[1:] {
		option, _, _ := strings.Cut(arg, "=")
		option = strings.ToLower(option)
		switch option {
		case "--type", "serve", "--serve", "--orca-internal-child", "--launch-nonce", "--pid-record", "--entry-path",
			"-e", "--eval", "-p", "--print", "-r", "--require", "--import", "--input-type":
			return false
		}
		if strings.HasPrefix(option, "--serve-") || strings.HasPrefix(option, "--orca-uninstall-") || strings.HasPrefix(option, "--inspect") {
			return false
		}
		// The Windows CLI launcher may start the signed GUI executable in
		// Node mode with a script path, including out/cli/index.js.
		switch strings.ToLower(filepath.Ext(arg)) {
		case ".js", ".cjs", ".mjs", ".ts", ".cts", ".mts":
			return false
		}
	}
	return true
}

// Called only on a pinned handle after full path, user and session checks.
// Command lines can contain private values; never retain, return or log them.
func isWorkbenchProcess(h windows.Handle, buf []byte) (bool, error) {
	defer clear(buf)
	var used uint32
	data := unsafe.Pointer(&buf[0])
	if err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, data, uint32(len(buf)), &used); err != nil {
		return false, errDesktopStatus
	}
	header := (*windows.NTUnicodeString)(data)
	offset := uintptr(unsafe.Pointer(header.Buffer)) - uintptr(data)
	size := uintptr(header.Length)
	// UNICODE_STRING reports bytes. Only decode the range returned inside
	// this buffer, without trusting the returned pointer or spare capacity.
	if used > uint32(len(buf)) || offset < unsafe.Sizeof(*header) || offset > uintptr(used) ||
		offset%2 != 0 || size == 0 || size%2 != 0 || size > uintptr(used)-offset || header.Length > header.MaximumLength {
		return false, errDesktopStatus
	}
	line := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[offset])), size/2)
	args, err := windows.DecomposeCommandLine(windows.UTF16ToString(line))
	if err != nil || len(args) == 0 {
		return false, errDesktopStatus
	}
	return isWorkbenchCommand(args), nil
}

func captureWorkbench(current registeredDesktop) (*desktopWindows, error) {
	group, err := captureDesktopProcesses(current)
	if err != nil || !group.gui {
		return group, err
	}
	buf := make([]byte, 65536+unsafe.Sizeof(windows.NTUnicodeString{}))
	for pid, handle := range group.procs {
		main, err := isWorkbenchProcess(handle, buf)
		if err != nil {
			if live, statusErr := liveDesktopProcess(handle); statusErr != nil || live {
				group.close()
				return nil, errDesktopStatus
			}
		}
		if !main {
			delete(group.procs, pid)
			windows.CloseHandle(handle)
		}
	}
	group.gui = len(group.procs) != 0
	return group, nil
}

var (
	errRestartChanged    = errors.New("Orca 已重新打开，已保留新窗口。请确认是否还要重启")
	errRestartAmbiguous  = errors.New("检测到多个 Orca 工作台，已保留所有进程。请先退出其他工作台，再确认重启")
	errRestartBusy       = errors.New("Orca 仍有窗口或保存提示。请保存工作并关闭窗口，再点“确认重启”")
	errRestartUnverified = errors.New("无法核实当前 Orca 程序，已保留原进程。请检查安装位置后重试")
	errRestartNotStarted = errors.New("旧工作台已退出，未检测到新的 Orca 工作台。请稍后重新打开 Orca")
)

// Keep the exact signed GUI file locked across the close, verification and
// relaunch. The installer supplies its path, never the browser or a package.
func pinWorkbench(exe string) (*os.File, error) {
	if !filepath.IsAbs(exe) || filepath.Clean(exe) != exe || len(filepath.VolumeName(exe)) != 2 ||
		!strings.EqualFold(filepath.Base(exe), "Orca.exe") {
		return nil, errRestartUnverified
	}
	info, err := os.Lstat(exe)
	if err != nil || !info.Mode().IsRegular() || isOrcaReparse(info) {
		return nil, errRestartUnverified
	}
	pin, err := openOrcaData(orcaBackupFile{source: exe, Size: info.Size(), Modified: info.ModTime()})
	if err != nil {
		return nil, errRestartUnverified
	}
	if !localfs.SingleLink(pin) || !signedOrcaFile(exe, "Orca") {
		pin.Close()
		return nil, errRestartUnverified
	}
	return pin, nil
}

func restartWithBackgroundStop(ctx context.Context, exe string, before time.Time, start func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	pin, err := pinWorkbench(exe)
	if err != nil {
		return err
	}
	defer pin.Close()
	info, err := pin.Stat()
	if err != nil {
		return errRestartUnverified
	}
	return restartPinnedWorkbench(ctx, exe, before, 40*time.Second, 4*time.Second, func() error {
		now, err := os.Lstat(exe)
		if err != nil || !os.SameFile(now, info) || !matchesOrcaPath(windows.Handle(pin.Fd()), exe) {
			return errRestartUnverified
		}
		if err := start(); err != nil {
			return err
		}
		return confirmWorkbenchStarted(ctx, exe, 3*time.Second)
	})
}

// CreateProcess can succeed even if Electron immediately exits. Observe the
// replacement across two snapshots, without ever retrying the launch itself.
func confirmWorkbenchStarted(ctx context.Context, exe string, timeout time.Duration) error {
	var lastPID uint32
	return pollDesktop(ctx, timeout, func() (bool, error) {
		set, err := captureWorkbench(registeredDesktop{gui: exe})
		if err != nil {
			lastPID = 0
			return true, errDesktopStatus
		}
		defer set.close()
		if len(set.procs) > 1 {
			return false, errRestartAmbiguous
		}
		if !set.gui {
			lastPID = 0
			return true, errRestartNotStarted
		}
		for pid := range set.procs {
			if pid == lastPID {
				return false, nil
			}
			lastPID = pid
		}
		return true, errRestartNotStarted
	})
}

func restartPinnedWorkbench(ctx context.Context, exe string, before time.Time, windowTimeout, grace time.Duration, start func() error) error {
	target := registeredDesktop{gui: exe}
	// A process that appeared after the click is never part of this consent,
	// even if a previous instance has already released its single-instance lock.
	capture := func(current registeredDesktop) (*desktopWindows, error) {
		set, err := captureWorkbench(current)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			set.close()
			return nil, err
		}
		for _, h := range set.procs {
			var created, exited, kernel, user windows.Filetime
			if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil || created.Nanoseconds() <= 0 {
				set.close()
				return nil, errDesktopStatus
			}
			if created.Nanoseconds() >= before.UnixNano() {
				set.close()
				return nil, errRestartChanged
			}
		}
		if len(set.procs) > 1 {
			set.close()
			return nil, errRestartAmbiguous
		}
		return set, nil
	}
	check := func(quit bool) (desktopUse, error) {
		return inspectDesktopWindows(target, quit, capture)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	use, err := check(true)
	if err != nil {
		return err
	}
	if use.visible {
		// Ask once, then give any save dialog time to finish. Closing the
		// last window may merely hide the desktop in the system tray.
		err = pollDesktop(ctx, windowTimeout, func() (bool, error) {
			state, err := check(false)
			if err != nil {
				return errors.Is(err, errDesktopStatus), err
			}
			if state.visible {
				return true, errRestartBusy
			}
			return false, nil
		})
		if err != nil {
			return err
		}
	}
	waitForExit := func() (bool, error) {
		state, err := check(false)
		if err != nil {
			return errors.Is(err, errDesktopStatus), err
		}
		if state.visible {
			return false, errRestartBusy
		}
		if state.gui {
			return true, errOrcaBackground
		}
		return false, nil
	}
	deadline := time.Now().Add(windowTimeout)
	err = pollDesktop(ctx, grace, waitForExit)
	// WM_CLOSE may hide a window just before destroying it. Only classify
	// it as a tray window if it is still hidden after the short wait. When
	// it is gone, allow the remaining shutdown time to flush user data.
	if errors.Is(err, errOrcaBackground) && use.visible && grace < windowTimeout && !hasHiddenWindow(use.windows) {
		err = pollDesktop(ctx, time.Until(deadline), waitForExit)
	}
	if errors.Is(err, errOrcaBackground) {
		err = stopSelectedBackground(ctx, target, before, capture)
		switch {
		case errors.Is(err, errStopWindow):
			return errRestartBusy
		case errors.Is(err, errStopChanged):
			return errRestartChanged
		}
	}
	if err != nil {
		return err
	}
	// Verify that the old desktop actually exited. Never issue a second
	// stop, including when another instance acquired the lock during exit.
	state, err := check(false)
	if err != nil {
		return err
	}
	if state.gui {
		return errRestartChanged
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return start()
}

func hasHiddenWindow(original []windows.HWND) bool {
	for _, hwnd := range original {
		if valid, _, _ := desktopIsWindow.Call(uintptr(hwnd)); valid != 0 && !windows.IsWindowVisible(hwnd) {
			return true
		}
	}
	return false
}
