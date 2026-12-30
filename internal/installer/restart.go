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
var errDesktopStatus = errors.New("无法核实 Orca 是否已退出。请稍后重试，若仍失败，请检查当前账户的进程访问权限")
var errDesktopQuit = errors.New("无法请求 Orca 正常退出。请先保存工作并从 Orca 菜单退出后重试")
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
	active, requestErr := activity(exe, true)
	if err := parent.Err(); err != nil {
		return err
	}
	if requestErr != nil && !errors.Is(requestErr, errDesktopStatus) {
		return errDesktopQuit
	}
	if !active && requestErr == nil {
		return nil
	}
	var uncertainSince time.Time
	return pollDesktop(parent, timeout, func() (bool, error) {
		active, err := activity(exe, false)
		if err != nil && !errors.Is(err, errDesktopStatus) {
			return false, errDesktopStatus
		}
		// The OS may deny a token or path query while a process is exiting.
		// Give a fresh snapshot a chance, without ever re-sending the close.
		if err != nil || requestErr != nil && active {
			if uncertainSince.IsZero() {
				uncertainSince = time.Now()
			}
			return time.Since(uncertainSince) < 2*time.Second, errDesktopStatus
		}
		uncertainSince = time.Time{}
		if active {
			return true, errDesktopBusy
		}
		return false, nil
	})
}

// Probe again at the deadline instead of returning a stale busy result from
// the preceding poll. The callback must never send another close request.
func pollDesktop(ctx context.Context, timeout time.Duration, probe func() (retry bool, status error)) error {
	deadline := time.Now().Add(timeout)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		retry, status := probe()
		if err := ctx.Err(); err != nil {
			return err
		}
		delay := time.Until(deadline)
		if !retry || delay <= 0 {
			return status
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(delay, 250*time.Millisecond)):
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
