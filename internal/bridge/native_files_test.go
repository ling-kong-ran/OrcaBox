package bridge

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"orcabox/internal/localfs"
)

func nativeFileFixture(t *testing.T, home, rel, old string) nativeChange {
	t.Helper()
	name := filepath.Join(home, filepath.FromSlash(rel))
	if old != "" {
		must(t, os.MkdirAll(filepath.Dir(name), 0700))
		must(t, os.WriteFile(name, []byte(old), 0644))
	}
	before, err := readChatFile(name)
	must(t, err)
	return nativeChange{name: name, relative: filepath.FromSlash(rel), before: before, after: []byte(`{"key":"synthetic-new"}`)}
}

func assertNativeData(t *testing.T, name string, want []byte) {
	t.Helper()
	data, err := os.ReadFile(name)
	if want == nil {
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("new file retained after rollback")
		}
		return
	}
	must(t, err)
	if !bytes.Equal(data, want) {
		t.Fatal("wrong contents after native update")
	}
}

func assertNoNativeTemps(t *testing.T, home string) {
	t.Helper()
	must(t, filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), ".orcabox-config-") {
			t.Error("temporary credential file left behind")
		}
		return err
	}))
}

func TestNativeFilesPrivateBackups(t *testing.T) {
	home := tempProfile(t)
	backup := filepath.Join(home, "backups", "run")
	a := nativeFileFixture(t, home, ".sample/models.json", `{"key":"synthetic-old"}`)
	b := nativeFileFixture(t, home, ".sample/settings.json", "")
	saved, err := commitNative([]nativeChange{a, b}, backup)
	must(t, err)
	if !saved {
		t.Fatal("missing backup report")
	}
	original := filepath.Join(backup, a.relative)
	assertNativeData(t, original, a.before.data)
	assertNativeData(t, filepath.Join(backup, b.relative), nil)
	for _, name := range []string{original, a.name, b.name} {
		f, err := os.Open(name)
		must(t, err)
		info, err := f.Stat()
		must(t, err)
		if !localfs.SingleLink(f) || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			t.Error("credential file is not private or has aliases")
		}
		must(t, f.Close())
	}
	assertNativeData(t, a.name, a.after)
	assertNativeData(t, b.name, b.after)
	assertNoNativeTemps(t, home)
}

func TestNativeFilesConcurrentCommits(t *testing.T) {
	home := tempProfile(t)
	first := nativeFileFixture(t, home, ".sample/first.json", "original first")
	second := nativeFileFixture(t, home, ".sample/second.json", "original second")
	type result struct {
		id    string
		saved bool
		err   error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, id := range []string{"one", "two"} {
		go func() {
			changes := []nativeChange{first, second}
			for i := range changes {
				changes[i].after = []byte(id)
			}
			<-start
			saved, err := commitNative(changes, filepath.Join(home, "backups", id))
			results <- result{id, saved, err}
		}()
	}
	close(start)
	winner, stale := <-results, <-results
	if winner.err != nil {
		winner, stale = stale, winner
	}
	if !winner.saved || winner.err != nil || stale.saved || !errors.Is(stale.err, errNativeConfig) {
		t.Fatalf("stale plan was not rejected: %+v, %+v", winner, stale)
	}
	for _, c := range []nativeChange{first, second} {
		assertNativeData(t, c.name, []byte(winner.id))
		assertNativeData(t, filepath.Join(home, "backups", winner.id, c.relative), c.before.data)
		assertNativeData(t, filepath.Join(home, "backups", stale.id, c.relative), nil)
	}
	assertNoNativeTemps(t, home)
}

func TestNativeFilesRollbackAfterPublishedFailure(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "new last file", true: "existing last file"}[existing], func(t *testing.T) {
			home := tempProfile(t)
			a := nativeFileFixture(t, home, ".sample/a.json", `{"key":"synthetic-old"}`)
			b := nativeFileFixture(t, home, ".sample/b.json", "")
			c := nativeFileFixture(t, home, ".sample/c.json", map[bool]string{true: "{}"}[existing])
			changes := []nativeChange{a, b, c}
			count := 0
			// Model a failed read-back after the filesystem operation already
			// committed. A new or replaced final file must both be restored.
			err := publishNativeChanges(changes, func(name string, before chatFile, data []byte) (chatFile, error) {
				receipt, err := publishPrivate(name, before, data)
				must(t, err)
				count++
				if name == c.name {
					return receipt, errors.New("synthetic-new")
				}
				return receipt, nil
			})
			if !errors.Is(err, errNativeConfig) || strings.Contains(err.Error(), "synthetic") || count != 3 {
				t.Fatalf("unexpected outcome: %v", err)
			}
			for _, change := range changes {
				assertNativeData(t, change.name, change.before.data)
			}
			assertNoNativeTemps(t, home)
		})
	}
}

func TestNativeFilesRollbackPreservesConcurrentEdits(t *testing.T) {
	for _, kind := range []string{"edited in place", "replacement with identical bytes", "linked after publication", "edit detected in final check"} {
		t.Run(kind, func(t *testing.T) {
			home := tempProfile(t)
			a := nativeFileFixture(t, home, ".sample/a.json", "first")
			b := nativeFileFixture(t, home, ".sample/b.json", "second")
			c := nativeFileFixture(t, home, ".sample/c.json", "")
			edited := []byte("concurrent edit")
			err := publishNativeChanges([]nativeChange{a, b, c}, func(name string, before chatFile, data []byte) (chatFile, error) {
				receipt, err := publishPrivate(name, before, data)
				must(t, err)
				if name != c.name {
					return receipt, nil
				}
				switch kind {
				case "edited in place", "edit detected in final check":
					must(t, os.WriteFile(b.name, edited, 0600))
				case "replacement with identical bytes":
					replacement := filepath.Join(home, "replacement")
					must(t, os.WriteFile(replacement, b.after, 0600))
					must(t, os.Rename(replacement, b.name))
					edited = b.after
				case "linked after publication":
					must(t, os.Link(b.name, filepath.Join(home, "alias")))
					edited = b.after
				}
				if kind == "edit detected in final check" {
					return receipt, nil
				}
				return receipt, errors.New("synthetic-new")
			})
			if !errors.Is(err, errNativeRecovery) || strings.Contains(err.Error(), "synthetic") {
				t.Fatalf("manual recovery was not reported: %v", err)
			}
			assertNativeData(t, a.name, a.before.data)
			assertNativeData(t, b.name, edited)
			assertNativeData(t, c.name, nil)
			assertNoNativeTemps(t, home)
		})
	}
}

func TestNativeFilesRejectBeforePublishing(t *testing.T) {
	for _, kind := range []string{"preexisting backup", "new target appeared", "hard link", "read only", "stale edit", "out of tree backup"} {
		t.Run(kind, func(t *testing.T) {
			home := tempProfile(t)
			backup := filepath.Join(home, "backups", "run")
			a := nativeFileFixture(t, home, ".sample/a.json", "first")
			b := nativeFileFixture(t, home, ".sample/b.json", "second")
			expected := b.before.data
			switch kind {
			case "preexisting backup":
				path := filepath.Join(backup, b.relative)
				must(t, os.MkdirAll(filepath.Dir(path), 0700))
				must(t, os.WriteFile(path, []byte("old backup"), 0600))
				defer assertNativeData(t, path, []byte("old backup"))
			case "new target appeared":
				b.before = chatFile{}
			case "hard link":
				must(t, os.Link(b.name, filepath.Join(home, "external")))
			case "read only":
				must(t, os.Chmod(b.name, 0400))
				defer os.Chmod(b.name, 0600)
				var err error
				b.before, err = readChatFile(b.name)
				must(t, err)
			case "stale edit":
				expected = []byte("newer")
				must(t, os.WriteFile(b.name, expected, 0600))
			case "out of tree backup":
				b.relative = filepath.Join("..", "forbidden")
			}
			expectedErr := errNativeConfig
			if kind == "preexisting backup" {
				expectedErr = errNativeBackup
			}
			if _, err := commitNative([]nativeChange{a, b}, backup); !errors.Is(err, expectedErr) {
				t.Fatalf("unsafe write accepted: %v", err)
			}
			assertNativeData(t, a.name, a.before.data)
			assertNativeData(t, b.name, expected)
			assertNativeData(t, filepath.Join(home, "backups", "forbidden"), nil)
			assertNoNativeTemps(t, home)
		})
	}
}

func TestNativeFilesRejectLinkedDirectory(t *testing.T) {
	home := tempProfile(t)
	other := filepath.Join(home, "unrelated")
	must(t, os.Mkdir(other, 0700))
	link := filepath.Join(home, "linked")
	if err := os.Symlink(other, link); err != nil {
		t.Skip("directory symlinks unavailable on this host")
	}
	if _, err := nativeTarget(home, nativeFile{Path: "linked/agent/config.json"}); !errors.Is(err, errNativeConfig) {
		t.Fatal("redirected assistant directory was accepted")
	}
	change := nativeFileFixture(t, home, ".sample/a.json", "first")
	if saved, err := commitNative([]nativeChange{change}, link); saved || !errors.Is(err, errNativeBackup) {
		t.Fatal("redirected backup directory was accepted")
	}
	assertNativeData(t, change.name, change.before.data)
	children, err := os.ReadDir(other)
	must(t, err)
	if len(children) != 0 {
		t.Fatal("followed a link during preparation")
	}
	assertNoNativeTemps(t, home)
}

func TestNativeTargetOnlyDefaultHome(t *testing.T) {
	home := tempProfile(t)
	file := nativeFile{Path: ".sample/agent/settings.json", HomeEnv: "ORCABOX_TEST_ASSISTANT_HOME"}
	target := filepath.Join(home, filepath.FromSlash(file.Path))
	allowed := []string{"", filepath.Dir(target), filepath.Dir(target) + string(os.PathSeparator)}
	if runtime.GOOS == "windows" {
		allowed = append(allowed, strings.ToUpper(filepath.Dir(target)))
	}
	for _, dir := range allowed {
		t.Setenv(file.HomeEnv, dir)
		name, err := nativeTarget(home, file)
		if err != nil || name != target {
			t.Fatalf("default home refused: %v", err)
		}
	}
	for _, dir := range []string{home, "relative", filepath.Join(home, "project"), filepath.Join(home, ".other"), filepath.Join(filepath.Dir(home), "outside"), filepath.Dir(target) + "/link/.."} {
		t.Setenv(file.HomeEnv, dir)
		if name, err := nativeTarget(home, file); name != "" || !errors.Is(err, errNativeLocation) {
			t.Fatalf("redirected home allowed: %v", err)
		}
	}
	t.Setenv(file.HomeEnv, "")
	for _, bad := range []string{"../overlap.json", "/untrusted.json", "nested/../../escape", "C:/external.json"} {
		if _, err := nativeTarget(home, nativeFile{Path: bad}); err == nil {
			t.Fatal("invalid path accepted")
		}
	}
	if _, err := os.Stat(filepath.Dir(target)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("path check created directories")
	}
}
