// Package sysui isolates native shell and browser operations.
package sysui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func start(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func Browser(addr string) error {
	for _, bin := range browsers() {
		if err := start(bin, "--app="+addr, "--window-size=1060,880", "--no-first-run"); err == nil {
			return nil
		}
	}
	return open(addr)
}

func OpenFolder(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("请提供完整的目录路径")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		path = filepath.Dir(path)
	}
	return open(filepath.Clean(path))
}

func Pick(ctx context.Context, folder bool) (string, error) {
	data, err := dialog(ctx, folder)
	if err != nil {
		var code *exec.ExitError
		if errors.As(err, &code) && code.ExitCode() == 1 {
			return "", nil
		}
		return "", errors.New("当前系统无法打开选择窗口，请手动填写完整路径")
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}
