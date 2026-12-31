package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"orcabox/internal/bridge"
	"orcabox/internal/localfs"
)

func ReviewPlugin(ctx context.Context, installDir, id, digest string, allow bool) error {
	dir, err := cleanDir(installDir)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(filepath.Join(dir, stateName)); err != nil {
		return errors.New("请先完成安装")
	}
	lock, err := acquire(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	s, err := readState(dir, dir)
	if err != nil || s == nil || s.Isolated {
		return errors.New("找不到本机已安装的扩展")
	}
	exe, err := selectDesktop(s, desktopCLI)
	if err != nil {
		return errors.New("未找到可用的 Orca，请先检查工作台安装")
	}
	timeout, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err = bridge.ConfirmPlugin(timeout, exe, s, id, digest, allow); err != nil {
		return err
	}
	return localfs.AtomicJSON(filepath.Join(dir, stateName), s)
}
