package bridge

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

const testNativeLock = ".sample/目录/write.lock"

func TestNativeLockPublication(t *testing.T) {
	home := tempProfile(t)
	path := filepath.Join(home, filepath.FromSlash(testNativeLock))
	release, err := acquireNativeLock(home, testNativeLock)
	must(t, err)
	defer release()
	cur, err := readNativeFile(path)
	must(t, err)
	if cur.info == nil || string(cur.data) != strconv.Itoa(os.Getpid()) || runtime.GOOS != "windows" && cur.info.Mode().Perm() != 0600 {
		t.Fatal("expected one private file containing exactly the decimal PID")
	}
	files, err := os.ReadDir(filepath.Dir(path))
	must(t, err)
	if len(files) != 1 {
		t.Fatal("temporary link remained in the critical section")
	}

	release()
	assertNativeData(t, path, nil)
	next, err := acquireNativeLock(home, testNativeLock)
	must(t, err)
	defer next()
	release()
	assertNativeData(t, path, cur.data)
	next()
	assertNativeData(t, path, nil)
}

func TestNativeLockDoesNotReap(t *testing.T) {
	home := tempProfile(t)
	path := filepath.Join(home, "busy.lock")
	old := []byte("2147483647")
	must(t, os.WriteFile(path, old, 0600))
	longAgo := time.Now().Add(-24 * time.Hour)
	must(t, os.Chtimes(path, longAgo, longAgo))
	before, err := readNativeFile(path)
	must(t, err)
	start := time.Now()
	release, err := acquireNativeLockFor(home, "busy.lock", 60*time.Millisecond)
	if release != nil || !errors.Is(err, errNativeConfig) || !unchangedNative(path, before) {
		t.Fatal("overwrote an existing lock or reported an unsafe error")
	}
	if elapsed := time.Since(start); elapsed < 60*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("unexpected lock wait %s", elapsed)
	}
	files, err := os.ReadDir(home)
	must(t, err)
	if len(files) != 1 {
		t.Fatal("leaked the PID candidate on timeout")
	}
}

func TestNativeLockSerializesWriters(t *testing.T) {
	home := tempProfile(t)
	const writers = 6
	var active atomic.Int32
	start := make(chan struct{})
	results := make(chan error, writers)
	for range writers {
		go func() {
			<-start
			release, err := acquireNativeLock(home, testNativeLock)
			if err == nil {
				if active.Add(1) != 1 {
					err = errors.New("concurrent lock holders")
				}
				time.Sleep(time.Millisecond)
				active.Add(-1)
				release()
			}
			results <- err
		}()
	}
	close(start)
	for range writers {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	files, err := os.ReadDir(filepath.Dir(filepath.Join(home, filepath.FromSlash(testNativeLock))))
	must(t, err)
	if len(files) != 0 {
		t.Fatal("lock or candidate left behind after writers finished")
	}
}

func TestNativeLockContended(t *testing.T) {
	for _, tamper := range []bool{false, true} {
		label := "handoff"
		if tamper {
			label = "extra-link"
		}
		t.Run(label, func(t *testing.T) {
			home := tempProfile(t)
			path := filepath.Join(home, "write.lock")
			first, err := acquireNativeLock(home, "write.lock")
			must(t, err)
			defer first()
			type result struct {
				release func()
				err     error
			}
			done := make(chan result, 1)
			go func() {
				release, err := acquireNativeLockFor(home, "write.lock", 2*time.Second)
				done <- result{release, err}
			}()

			// Wait for a fully written candidate instead of guessing how long
			// a concurrent process will take to start.
			deadline := time.Now().Add(time.Second)
			var candidate chatFile
			for {
				files, err := filepath.Glob(filepath.Join(home, ".orcabox-lock-*"))
				must(t, err)
				if len(files) == 1 {
					candidate, err = readNativeFile(files[0])
					if err == nil && string(candidate.data) == strconv.Itoa(os.Getpid()) {
						if tamper {
							must(t, os.Link(files[0], filepath.Join(home, "alias")))
						}
						break
					}
				}
				if time.Now().After(deadline) {
					first()
					got := <-done
					if got.release != nil {
						got.release()
					}
					t.Fatal("contender did not stage a complete PID")
				}
				time.Sleep(time.Millisecond)
			}
			first()
			got := <-done
			if got.release != nil {
				defer got.release()
			}
			if tamper {
				if got.release != nil || !errors.Is(got.err, errNativeConfig) {
					t.Fatal("accepted a candidate with an unexpected hard link")
				}
				assertNativeData(t, filepath.Join(home, "alias"), candidate.data)
				assertNativeData(t, path, nil)
			} else {
				must(t, got.err)
				current, err := readNativeFile(path)
				must(t, err)
				if got.release == nil || current.info == nil || !os.SameFile(current.info, candidate.info) ||
					string(current.data) != string(candidate.data) {
					t.Fatal("lock was not published from the original PID file")
				}
			}
			files, err := os.ReadDir(home)
			must(t, err)
			if len(files) != 1 {
				t.Fatal("candidate or lock leaked after contention")
			}
		})
	}
}

func TestNativeLockReleaseChecksOwner(t *testing.T) {
	for _, action := range []string{"same-pid-replacement", "deleted-recreated", "edited"} {
		t.Run(action, func(t *testing.T) {
			home := tempProfile(t)
			path := filepath.Join(home, "write.lock")
			release, err := acquireNativeLock(home, "write.lock")
			must(t, err)
			defer release()
			want := []byte("other-owner")
			switch action {
			case "same-pid-replacement":
				must(t, os.Rename(path, filepath.Join(home, "original")))
				want = []byte(strconv.Itoa(os.Getpid()))
			case "deleted-recreated":
				must(t, os.Remove(path))
				want = []byte(strconv.Itoa(os.Getpid()))
			}
			must(t, os.WriteFile(path, want, 0600))
			release()
			assertNativeData(t, path, want)
		})
	}
}

func TestNativeLockRejectsUnsafePaths(t *testing.T) {
	home := tempProfile(t)
	parent := filepath.Dir(home)
	for _, path := range []string{"", "../escape", "a/../b", "a//b", filepath.ToSlash(filepath.Join(parent, "escape"))} {
		if release, err := acquireNativeLock(home, path); release != nil || !errors.Is(err, errNativeConfig) {
			t.Fatal("unsafe lock path accepted")
		}
	}
	assertNativeData(t, filepath.Join(parent, "escape"), nil)
	dir := filepath.Join(parent, "unrelated")
	must(t, os.Mkdir(dir, 0700))
	if err := os.Symlink(dir, filepath.Join(home, "alias")); err != nil {
		t.Skip("directory symlinks are unavailable on this host")
	}
	if release, err := acquireNativeLock(home, "alias/write.lock"); release != nil || !errors.Is(err, errNativeConfig) {
		t.Fatal("followed a directory link")
	}
	assertNativeData(t, filepath.Join(dir, "write.lock"), nil)
}
