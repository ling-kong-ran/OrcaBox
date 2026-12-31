package installer

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"orcabox/internal/schema"
)

const (
	desktopGUI = "orca/squashfs-root/AppRun"
	desktopCLI = "orca/squashfs-root/resources/bin/orca-ide"
)

func preparePlatform(parent context.Context, stage string, pkg *schema.Payload) error {
	// Extract once so the CLI has a stable absolute path and no FUSE service
	// or system installation is needed on a disconnected Linux machine.
	exe := filepath.Join(stage, filepath.FromSlash(pkg.Path))
	if err := os.Chmod(exe, 0700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--appimage-extract")
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Run(); err != nil || !desktopReady(stage) {
		return errors.New("无法展开 Linux 版 Orca，请检查离线包与磁盘执行权限")
	}
	return nil
}

func activatePlatform(*schema.State, schema.Progress) error { return nil }
