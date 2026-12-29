package sysui

import (
	"context"
	"os/exec"
)

func browsers() []string {
	return []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge", "/Applications/Chromium.app/Contents/MacOS/Chromium"}
}
func open(path string) error { return start("/usr/bin/open", path) }
func dialog(ctx context.Context, folder bool) ([]byte, error) {
	s := "choose file of type {\"zip\"}"
	if folder {
		s = "choose folder"
	}
	return exec.CommandContext(ctx, "/usr/bin/osascript", "-e", "POSIX path of ("+s+")").Output()
}
func ConfirmRestart() bool {
	return exec.Command("/usr/bin/osascript", "-e", `display alert "确认重启 Orca？" message "请先保存工作。确认后会请求 Orca 正常退出，再加载最新配置。" buttons {"稍后","确认重启"} default button "稍后" cancel button "稍后"`).Run() == nil
}

func ShowError(msg string) {
	_ = exec.Command("/usr/bin/osascript", "-e", "on run argv", "-e", "display alert \"OrcaBox\" message (item 1 of argv)", "-e", "end run", msg).Run()
}
