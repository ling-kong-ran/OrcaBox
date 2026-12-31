//go:build linux || darwin

package installer

import (
	"context"
	"time"
)

// The Windows tray fallback is never enabled by a Unix client.
func restartWithBackgroundStop(context.Context, string, time.Time, func() error) error {
	return errDesktopQuit
}
