package localfs

import (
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
	err := os.Rename(source, target)
	for wait := time.Millisecond; wait <= 64*time.Millisecond && (errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)); wait *= 2 {
		time.Sleep(wait)
		err = os.Rename(source, target)
	}
	return err
}
