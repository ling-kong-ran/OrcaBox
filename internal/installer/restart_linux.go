package installer

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func ownsDesktopPID(pid, exe string) bool {
	if n, err := strconv.Atoi(pid); err != nil || n <= 0 {
		return false
	}
	base := filepath.Join("/proc", pid)
	info, err := os.Stat(base)
	if err != nil {
		return false
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Getuid()) {
		return false
	}
	actual, err := os.Readlink(filepath.Join(base, "exe"))
	if err != nil {
		return false
	}
	// The extracted AppImage may use AppRun to exec its adjacent GUI.
	return actual == exe || (filepath.Base(exe) == "AppRun" && actual == filepath.Join(filepath.Dir(exe), "orca-ide"))
}

func desktopStatus(exe string, requestQuit bool) (bool, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false, err
	}
	found := false
	for _, entry := range entries {
		if ownsDesktopPID(entry.Name(), exe) {
			found = true
			break
		}
	}
	if !found || !requestQuit {
		return found, nil
	}
	// A window-manager close allows Orca to confirm unsaved changes. On
	// Wayland or without wmctrl the user can quit while the launcher waits.
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	const wm = "/usr/bin/wmctrl"
	listing, err := exec.CommandContext(ctx, wm, "-lp").Output()
	if err != nil {
		return true, nil
	}
	for _, line := range strings.Split(string(listing), "\n") {
		cols := strings.Fields(line)
		if len(cols) < 3 || !ownsDesktopPID(cols[2], exe) {
			continue
		}
		if _, err := strconv.ParseUint(cols[0], 0, 32); err != nil {
			continue
		}
		_ = exec.CommandContext(ctx, wm, "-ic", cols[0]).Run()
	}
	return true, nil
}
