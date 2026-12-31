package bridge

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"

	"orcabox/internal/localfs"
)

// Publish the complete decimal PID with an exclusive hard link. Other clients
// rely on this format to recognize a live writer. Never reap another lock,
// even if its PID looks stale or happens to match ours.
func acquireNativeLock(home, rel string) (release func(), err error) {
	return acquireNativeLockFor(home, rel, 5*time.Second)
}

func acquireNativeLockFor(home, rel string, wait time.Duration) (release func(), err error) {
	name, err := nativeTarget(home, nativeFile{Path: rel})
	if err != nil {
		return nil, err
	}
	dir, base := filepath.Dir(name), filepath.Base(name)
	if chatFolder(dir, true) != nil {
		return nil, errNativeConfig
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errNativeConfig
	}
	defer func() {
		if release == nil {
			_ = root.Close()
		}
	}()

	tmp := ".orcabox-lock-" + localfs.ID()
	path := filepath.Join(dir, tmp)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, errNativeConfig
	}
	created, err := f.Stat()
	// Anchor cleanup in the original directory, even if another writer moves
	// the directory or substitutes a link during the wait.
	owned := func(leaf string) bool {
		info, e := root.Lstat(leaf)
		return created != nil && e == nil && info.Mode().IsRegular() && os.SameFile(created, info)
	}
	remove := func(leaf string) bool {
		return owned(leaf) && root.Remove(leaf) == nil
	}
	defer func() {
		if release == nil {
			_ = f.Close()
			remove(tmp)
		}
	}()

	pid := strconv.Itoa(os.Getpid())
	if err != nil || !owned(tmp) || !localfs.SingleLink(f) || chatFolder(dir, false) != nil || restrictKey(path) != nil {
		return nil, errNativeConfig
	}
	if _, err = f.WriteString(pid); err != nil || f.Sync() != nil || !localfs.SingleLink(f) {
		return nil, errNativeConfig
	}
	// Pin the inode on Unix so a replacement cannot reuse its identity.
	// Windows requires closing this handle before unlinking the candidate.
	if runtime.GOOS == "windows" && f.Close() != nil {
		return nil, errNativeConfig
	}
	written, err := root.Lstat(tmp)
	if err != nil || !os.SameFile(created, written) {
		return nil, errNativeConfig
	}
	// Check the parent chain, identity, link count and exact PID length.
	size := int64(len(pid))
	matches := func(file string) bool {
		if !owned(filepath.Base(file)) {
			return false
		}
		cur, e := readSettingsFile(file, size, size)
		return e == nil && cur.info != nil && os.SameFile(created, cur.info) &&
			cur.info.ModTime().Equal(written.ModTime()) && string(cur.data) == pid
	}
	deadline := time.Now().Add(wait)
	for {
		if !matches(path) {
			return nil, errNativeConfig
		}
		if err = os.Link(path, name); err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, errNativeConfig
		}
		info, e := root.Lstat(base)
		if e != nil && !errors.Is(e, os.ErrNotExist) || e == nil && !info.Mode().IsRegular() {
			return nil, errNativeConfig
		}
		left := time.Until(deadline)
		if left <= 0 {
			return nil, errNativeConfig
		}
		time.Sleep(min(left, 25*time.Millisecond))
	}
	if !owned(base) || !remove(tmp) || !matches(name) {
		remove(base)
		return nil, errNativeConfig
	}
	return sync.OnceFunc(func() {
		defer root.Close()
		defer f.Close()
		// A peer reading the PID on Windows may briefly deny delete sharing.
		for delay := 4 * time.Millisecond; matches(name) && !remove(base); delay *= 4 {
			if delay >= 64*time.Millisecond {
				break
			}
			time.Sleep(delay)
		}
	}), nil
}
