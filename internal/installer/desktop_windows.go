package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"orcabox/internal/schema"
)

const (
	desktopGUI = "desktop/Orca.exe"
	desktopCLI = "desktop/resources/bin/orca.exe"
)

func preparePlatform(_ context.Context, _ string, pkg *schema.Payload) error {
	if !strings.EqualFold(filepath.Ext(pkg.Path), ".exe") {
		return errors.New("离线包不是 Windows 版 Orca 安装程序")
	}
	return nil
}

// The Windows NSIS installer needs a permanent destination. The final /D=
// parameter must be unquoted, including when it contains spaces.
func activatePlatform(s *schema.State) error {
	// Recheck just before invoking NSIS. Its update routine can move a
	// previously registered application even when /D names a new location.
	registered, err := findRegisteredDesktop(s.InstallDir)
	if err != nil {
		return err
	}
	if registered.version != s.ReusedOrcaVersion {
		return errors.New("本机工作台已变化，请重新检查后再试")
	}
	if registered.version != "" {
		return nil
	}
	setup, err := localPath(s.InstallDir, s.Orca.Path)
	if err != nil {
		return err
	}
	dest, err := localPath(s.InstallDir, "desktop")
	if err != nil {
		return err
	}
	if err = preparePlatform(context.Background(), "", s.Orca); err != nil {
		return err
	}
	// Rollback uses the saved installer. Refuse to run it if the snapshot
	// has changed since the original transfer.
	if err := verifySetup(setup, s.Orca.SHA256); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, setup)
	cmd.Dir = filepath.Dir(setup)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: syscall.EscapeArg(setup) + " /S /D=" + dest}
	if err = cmd.Run(); err != nil {
		return errors.New("工作台安装失败，请退出正在运行的 Orca，并检查安装目录权限")
	}
	if !desktopReady(s.InstallDir) {
		return errors.New("工作台没有安装到指定目录，请关闭 Orca 后重试")
	}
	return nil
}

func verifySetup(setup, expected string) error {
	input, err := os.Open(setup)
	if err != nil {
		return err
	}
	defer input.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, input); err != nil || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), expected) {
		return errors.New("Orca 安装程序校验失败")
	}
	return nil
}
