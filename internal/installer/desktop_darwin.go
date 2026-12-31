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
	desktopGUI = "orca/Orca.app/Contents/MacOS/Orca"
	desktopCLI = "orca/Orca.app/Contents/Resources/bin/orca"
)

func preparePlatform(parent context.Context, stage string, pkg *schema.Payload) error {
	mount, err := os.MkdirTemp("", "orcabox-image-")
	if err != nil {
		return err
	}
	defer os.Remove(mount)
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	img := filepath.Join(stage, filepath.FromSlash(pkg.Path))
	cmd := exec.CommandContext(ctx, "/usr/bin/hdiutil", "attach", "-readonly", "-nobrowse", "-mountpoint", mount, img)
	if err = cmd.Run(); err != nil {
		return errors.New("无法打开 macOS 版 Orca 安装镜像")
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		exec.CommandContext(ctx, "/usr/bin/hdiutil", "detach", mount).Run()
	}()
	// ditto preserves bundle symlinks, metadata and code-signature resources.
	cmd = exec.CommandContext(ctx, "/usr/bin/ditto", filepath.Join(mount, "Orca.app"), filepath.Join(stage, "orca", "Orca.app"))
	if err = cmd.Run(); err != nil || !desktopReady(stage) {
		return errors.New("无法复制 Orca 应用，请确认安装目录可写")
	}
	return nil
}

func activatePlatform(*schema.State, schema.Progress) error { return nil }
