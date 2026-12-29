package sysui

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

func browsers() []string {
	return []string{"microsoft-edge", "google-chrome", "google-chrome-stable", "chromium", "chromium-browser"}
}
func open(path string) error {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("未检测到桌面环境")
	}
	return start("xdg-open", path)
}
func dialog(ctx context.Context, folder bool) ([]byte, error) {
	if _, err := exec.LookPath("zenity"); err == nil {
		opt := "--file-filter=*.zip"
		if folder {
			opt = "--directory"
		}
		return exec.CommandContext(ctx, "zenity", "--file-selection", "--title=OrcaBox", opt).Output()
	}
	if folder {
		return exec.CommandContext(ctx, "kdialog", "--getexistingdirectory").Output()
	}
	return exec.CommandContext(ctx, "kdialog", "--getopenfilename", ".", "*.zip").Output()
}
func ConfirmRestart() bool {
	const msg = "请先保存工作。确认后将请求 Orca 正常退出，再加载最新配置。如窗口未关闭，请从 Orca 菜单退出。"
	if _, err := exec.LookPath("zenity"); err == nil {
		return exec.Command("zenity", "--question", "--title=确认重启 Orca？", "--text="+msg, "--ok-label=确认重启", "--cancel-label=稍后", "--default-cancel").Run() == nil
	}
	return exec.Command("kdialog", "--title", "确认重启 Orca？", "--yesno", msg, "--defaultno").Run() == nil
}

func ShowError(msg string) {
	_ = exec.Command("zenity", "--error", "--title=OrcaBox", "--text="+msg).Run()
}
