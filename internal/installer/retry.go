package installer

import (
	"context"
	"errors"
	"os"

	"orcabox/internal/schema"
)

// Only a live task can reuse its work. Never persist a "verified" flag
// next to a ZIP, or accept a directory or source path from a retry request.
type upgradePause struct {
	prompt schema.RetryPrompt
	zip    string
	source os.FileInfo
	stage  string
}

var errRetryChanged = errors.New("等待期间离线包或已展开的文件发生变化，请重新选择离线包安装")

func (p upgradePause) prepare(ctx context.Context, d *deployment, plan func() error) error {
	p.stage = d.stage
	if err := p.check(ctx, func() error {
		err := plan()
		// A previous confirmation only authorizes one close request.
		d.closeOrca = false
		return err
	}); err != nil {
		return err
	}
	// The desktop can reopen after planning. Keep the pending transaction,
	// including its original backup, and retry only the pre-update check.
	if update := d.upgrade; update != nil {
		d.upgrade = func() error { return p.check(ctx, update) }
	}
	return nil
}

func (p upgradePause) check(ctx context.Context, check func() error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := check()
		if err == nil || p.prompt == nil || !(errors.Is(err, errOrcaRunning) || errors.Is(err, errDesktopBusy) ||
			errors.Is(err, errDesktopQuit) || errors.Is(err, errDesktopStatus)) {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.wait(err); err != nil {
			return err
		}
		info, err := os.Stat(p.zip)
		if err != nil || !os.SameFile(p.source, info) || p.source.Size() != info.Size() || !p.source.ModTime().Equal(info.ModTime()) {
			return errRetryChanged
		}
	}
}

func (p upgradePause) wait(reason error) error {
	if p.stage == "" {
		return p.prompt(reason.Error(), "正在等待 Orca 退出，尚未展开离线包")
	}
	// The setup is still verified again immediately before execution. Watch
	// the rest of the verified tree for changes during a manual pause.
	return waitWithStageGuard(p.stage, func() error {
		return p.prompt(reason.Error(), "已保留校验和展开结果，继续时只重新检查工作台状态和升级条件")
	})
}
