package packer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Package managers run with private homes and caches. In particular, do
// not forward NPM_TOKEN, user .npmrc, NODE_OPTIONS, PYTHONPATH or model keys.
func (b *builder) tool(dir, exe string, args ...string) error {
	return b.runTool(b.ctx, dir, exe, args, nil)
}

// A speculative metadata lookup reports counts only. Its diagnostics are
// recoverable and may contain registry URLs, so keep them out of job logs.
func (b *builder) runTool(parent context.Context, dir, exe string, args []string, activity *npmActivity) error {
	home := filepath.Join(b.work, "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	hideWindow(cmd)
	cmd.WaitDelay = 3 * time.Second
	cmd.Dir = dir
	cmd.Env = []string{
		"HOME=" + home, "USERPROFILE=" + home, "APPDATA=" + home, "LOCALAPPDATA=" + home,
		"TMPDIR=" + home, "TMP=" + home, "TEMP=" + home, "PATH=" + filepath.Dir(exe),
		"CI=1", "NO_COLOR=1", "PYTHONNOUSERSITE=1", "PYTHONDONTWRITEBYTECODE=1",
	}
	for _, key := range []string{"SystemRoot", "WINDIR", "COMSPEC", "PATHEXT", "LANG", "LC_ALL", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if val, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+val)
		}
	}
	var log tail
	cmd.Stdout = &log
	interval := 10 * time.Second
	if activity != nil {
		cmd.Stdout = activity
		interval = 3 * time.Second
	}
	cmd.Stderr = cmd.Stdout
	err := cmd.Start()
	if err == nil {
		started := time.Now()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		tick := time.NewTicker(interval)
		defer tick.Stop()
	wait:
		for {
			select {
			case err = <-done:
				break wait
			case now := <-tick.C:
				elapsed := now.Sub(started).Round(time.Second)
				if activity == nil {
					b.log(fmt.Sprintf("正在整理离线依赖 · 已用时 %s", elapsed))
				} else if activity.stalled(elapsed) {
					cancel()
				} else {
					b.log(fmt.Sprintf("正在解析 npm 依赖 · 已处理 %d 次查询，用时 %s", activity.lastCount, elapsed))
				}
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := strings.TrimSpace(string(log))
		for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
			if val := os.Getenv(key); val != "" {
				msg = strings.ReplaceAll(msg, val, "[代理]")
			}
		}
		msg = strings.ReplaceAll(msg, b.work, "[临时目录]")
		if len(msg) > 0 {
			b.log(msg)
		}
		return fmt.Errorf("无法准备离线依赖，请检查网络或目标平台（%w）", err)
	}
	return nil
}

// Limit memory use and the amount of tool output retained in task logs.
type tail []byte

func (t *tail) Write(p []byte) (int, error) {
	const limit = 4096
	n := len(p)
	if n > limit {
		p = p[n-limit:]
	}
	*t = append(*t, p...)
	if len(*t) > limit {
		*t = (*t)[len(*t)-limit:]
	}
	return n, nil
}
