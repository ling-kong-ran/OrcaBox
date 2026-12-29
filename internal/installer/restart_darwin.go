package installer

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// NSRunningApplication.terminate asks the owning application to quit and
// permits a save prompt. Never use the forceTerminate variant or a name match.
func desktopStatus(exe string, requestQuit bool) (bool, error) {
	const script = `ObjC.import("AppKit")
function run(argv) {
    const apps = $.NSWorkspace.sharedWorkspace.runningApplications
    let active = false
    for (let i = 0; i < apps.count; i++) {
        const app = apps.objectAtIndex(i)
        const url = app.executableURL
        if (!url || ObjC.unwrap(url.path) !== argv[0]) continue
        active = true
        if (argv[1] === "quit") app.terminate
    }
    return active ? "running" : "stopped"
}`
	action := "check"
	if requestQuit {
		action = "quit"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script, exe, action).Output()
	if err != nil {
		return false, err
	}
	switch strings.TrimSpace(string(data)) {
	case "running":
		return true, nil
	case "stopped":
		return false, nil
	}
	return false, errDesktopStatus
}
