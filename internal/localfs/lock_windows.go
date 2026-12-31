package localfs

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// LockFile holds an exclusive process lock until f is closed.
func LockFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY|windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}

func SingleLink(f *os.File) bool {
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) == nil && info.NumberOfLinks == 1
}

// Antivirus software and concurrent readers can transiently block a
// replacement, even when they opened the old file with FILE_SHARE_DELETE.
func ReplaceFile(source, target string) error {
	return RetryRename(context.Background(), func() error { return os.Rename(source, target) }, nil)
}

// RetryRename handles brief Windows sharing conflicts on a completed file
// or staged directory. Callers with stronger identity or permission checks
// must pass those checks so they run again before each retry.
func RetryRename(ctx context.Context, rename, recheck func() error) error {
	for delay := time.Millisecond; ; delay *= 2 {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := rename()
		if err == nil || delay > 128*time.Millisecond ||
			(!errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_LOCK_VIOLATION)) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		if recheck != nil {
			if err := recheck(); err != nil {
				return err
			}
		}
	}
}
