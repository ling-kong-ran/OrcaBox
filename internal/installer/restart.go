package installer

import (
	"context"
	"errors"
	"time"

	"orcabox/internal/schema"
)

// The first launch request is a probe when another desktop owns Electron's
// single-instance lock. Only a separate user-confirmed request may close it.
var ErrRestartRequired = errors.New("Orca 已在运行。请保存工作，确认后将退出并重新打开 Orca")
var errDesktopStatus = errors.New("无法确认 Orca 的运行状态，请手动退出 Orca 后重试")
var errDesktopQuit = errors.New("无法请求 Orca 正常退出。请先保存工作并从 Orca 菜单退出，再重新打开")
var errDesktopBusy = errors.New("Orca 仍在运行，未强制关闭。请处理未保存的内容，或从系统托盘退出 Orca 后再试")

type desktopActivity func(exe string, requestQuit bool) (running bool, err error)

// This is a UI hint only. Re-evaluate the installation and the live process
// at the time of the action, even if the UI previously reported it stopped.
func DesktopRunning(s *schema.State) bool {
	if s == nil || s.Isolated {
		return false
	}
	exe, err := selectDesktop(s, desktopGUI)
	if err != nil {
		return false
	}
	active, err := desktopStatus(exe, false)
	return err == nil && active
}

func waitForDesktopExit(parent context.Context, exe string, activity desktopActivity, timeout time.Duration) error {
	if err := parent.Err(); err != nil {
		return err
	}
	active, err := activity(exe, true)
	if err != nil {
		return errDesktopQuit
	}
	if !active {
		return nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	poll := time.NewTicker(250 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-parent.Done():
			return parent.Err()
		case <-timer.C:
			return errDesktopBusy
		case <-poll.C:
			active, err = activity(exe, false)
			if err != nil {
				return errDesktopStatus
			}
			if !active {
				return nil
			}
		}
	}
}

func openDesktop(ctx context.Context, exe string, confirmed bool, activity desktopActivity, start func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	active, err := activity(exe, false)
	if err != nil {
		return errDesktopStatus
	}
	if active {
		if !confirmed {
			return ErrRestartRequired
		}
		if err = waitForDesktopExit(ctx, exe, activity, 30*time.Second); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return start()
}
