//go:build linux || darwin

package localfs

import (
	"os"

	"golang.org/x/sys/unix"
)

// LockFile holds an exclusive process lock until f is closed.
func LockFile(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

func SingleLink(f *os.File) bool {
	var info unix.Stat_t
	return unix.Fstat(int(f.Fd()), &info) == nil && info.Nlink == 1
}

func ReplaceFile(source, target string) error { return os.Rename(source, target) }
