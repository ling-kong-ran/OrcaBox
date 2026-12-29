package installer

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The Windows TEMP directory may use an 8.3 alias. A normal test location
// must use the actual path, just like the directories returned by KnownFolderPath.
func physicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	return dir
}

// Never resolve the real Windows profile in these tests. All three known
// directories and any junction targets are synthetic, on the test volume.
func orcaSandbox(t *testing.T) orcaUserDirs {
	t.Helper()
	root := physicalTempDir(t)
	dirs := orcaUserDirs{filepath.Join(root, "Roaming"), filepath.Join(root, "用户"), filepath.Join(root, "Local")}
	for _, f := range []string{dirs.roaming, dirs.profile, dirs.local} {
		must(t, os.Mkdir(f, 0700))
	}
	return dirs
}

func TestOrcaDataBackup(t *testing.T) {
	dirs := orcaSandbox(t)
	source := func(path string) string {
		root := dirs.roaming
		if strings.HasPrefix(path, ".orca/") {
			root = dirs.profile
		}
		return filepath.Join(root, filepath.FromSlash(path))
	}
	files := map[string]string{
		"Orca/orca-data.json":                     `{"preference":"private test value"}`,
		"Orca/Preferences":                        "model selection",
		"Orca/profile-state.db":                   "\x00binary\xFF",
		"Orca/profile-state.db-wal":               "new state",
		"Orca/profile-state.db-shm":               "shared",
		"Orca/Local Storage/leveldb/000003.log":   "journal",
		"Orca/Session Storage/CURRENT":            "current",
		"Orca/IndexedDB/state/LOG":                "log",
		"Orca/Partitions/example/Network/Cookies": "local cookies",
		"Orca/agy-sessions/历史/id.jsonl":           "history",
		"Orca/user-data/custom.tmp":               "not disposable",
		"Orca/agent-session-domain.db":            "transcript",
		".orca/projects/演示/session.jsonl":         "session",
		".orca/settings.json":                     "test settings",
		".orca/plugins/my-plugin/.git/config":     "plugin info",
		".orca/plugins/my-plugin/main.js":         "fixture",
		".orca/empty":                             "",
	}
	for p, v := range files {
		put(t, source(p), v)
	}
	ignored := []string{"Orca/Cache/file", "Orca/Code Cache/file", "Orca/GPUCache/file", "Orca/Partitions/example/Cache/file",
		"Orca/Service Worker/CacheStorage/file", "Orca/SingletonLock", "Orca/orca-github-cache.json",
		".orca/worktrees/repo/code", ".orca/projects/checkout/.git/config", ".orca/projects/checkout/code", ".orca/.cache/entry"}
	for _, p := range ignored {
		put(t, source(p), "ignored fixture")
	}
	put(t, filepath.Join(dirs.roaming, "unrelated", "private"), "untouched")
	got, err := backupOrcaDataAt(context.Background(), "1.0.0", dirs, nil)
	must(t, err)
	if !filepath.IsAbs(got) || filepath.Dir(got) != filepath.Join(dirs.local, "OrcaBox", "orca-backups") || strings.HasPrefix(filepath.Base(got), ".") {
		t.Fatalf("unpublished or unexpected backup path %s", got)
	}
	indexFile := filepath.Join(got, "backup.json")
	raw := content(t, indexFile)
	if strings.Contains(raw, "private test value") || strings.Contains(raw, "Roaming") || strings.Contains(raw, "用户") {
		t.Fatal("file contents or absolute source path leaked into metadata")
	}
	var idx orcaBackupIndex
	must(t, json.Unmarshal([]byte(raw), &idx))
	if idx.Version != "1.0.0" || idx.Created.IsZero() || len(idx.Files) != len(files) || !slices.Contains(idx.Skipped, ".orca/projects/checkout") {
		t.Fatalf("unexpected backup index %s", raw)
	}
	token, err := windows.GetCurrentProcessToken().GetTokenUser()
	must(t, err)
	must(t, verifyOrcaPrivate(got, token.User.Sid))
	must(t, verifyOrcaPrivate(indexFile, token.User.Sid))
	for _, row := range idx.Files {
		expected, ok := files[row.Path]
		if !ok || row.SHA256 != digest(expected) || row.Size != int64(len(expected)) {
			t.Fatalf("unexpected backup entry %+v", row)
		}
		delete(files, row.Path)
		dst := filepath.Join(got, filepath.FromSlash(row.Path))
		must(t, verifyOrcaPrivate(dst, token.User.Sid))
		if content(t, dst) != expected || content(t, source(row.Path)) != expected {
			t.Fatalf("data mismatch %s", row.Path)
		}
		fi, err := os.Stat(dst)
		must(t, err)
		if !fi.ModTime().Equal(row.Modified) {
			t.Fatalf("timestamp mismatch %s", row.Path)
		}
	}
	for _, p := range ignored {
		if _, err := os.Lstat(filepath.Join(got, p)); !errors.Is(err, fs.ErrNotExist) || content(t, source(p)) != "ignored fixture" {
			t.Fatalf("cache or project copied or modified %s", p)
		}
	}
	put(t, source("Orca/Preferences"), "updated preference")
	next, err := backupOrcaDataAt(context.Background(), "1.1.0", dirs, nil)
	must(t, err)
	if got == next || content(t, filepath.Join(got, "Orca/Preferences")) != "model selection" || content(t, filepath.Join(next, "Orca/Preferences")) != "updated preference" {
		t.Fatal("new upgrade did not retain both restore points")
	}
}

func TestOrcaDataNoFilesAndCancel(t *testing.T) {
	dirs := orcaSandbox(t)
	for _, cache := range []bool{false, true} {
		if cache {
			put(t, filepath.Join(dirs.roaming, "Orca/Cache/blobs"), "cache")
		}
		path, err := backupOrcaDataAt(context.Background(), "v", dirs, nil)
		if path != "" || err != nil {
			t.Fatalf("empty backup returned %q, %v", path, err)
		}
	}
	put(t, filepath.Join(dirs.profile, ".orca/preferences.json"), "original")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if p, err := backupOrcaDataAt(ctx, "v", dirs, nil); p != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation returned %q, %v", p, err)
	}
	if _, err := os.Stat(filepath.Join(dirs.local, "OrcaBox")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("unexpected backup directory")
	}
}

// NTFS can keep a directory entry's cached size and last write time stale
// when a file is modified through another hard link. No file is changing
// during the backup itself.
func TestOrcaBackupFreshMetadata(t *testing.T) {
	for _, tc := range []string{"size", "mtime"} {
		t.Run(tc, func(t *testing.T) {
			dirs := orcaSandbox(t)
			src := filepath.Join(dirs.roaming, "Orca", "profile.db")
			alias := filepath.Join(dirs.local, "another-name.db")
			want := "before"
			put(t, src, want)
			must(t, os.Link(src, alias))
			if tc == "size" {
				want = "new contents written before the backup"
				put(t, alias, want)
			} else {
				mt := time.Now().Add(-24 * time.Hour)
				must(t, os.Chtimes(alias, mt, mt))
			}
			got, err := backupOrcaDataAt(context.Background(), "test", dirs, nil)
			must(t, err)
			if content(t, filepath.Join(got, "Orca", "profile.db")) != want || content(t, src) != want {
				t.Fatal("missed the latest contents or changed the original")
			}
		})
	}
}

func TestOrcaDataLockedSource(t *testing.T) {
	dirs := orcaSandbox(t)
	put(t, filepath.Join(dirs.roaming, "Orca/a"), "first")
	db := filepath.Join(dirs.roaming, "Orca/z.db")
	put(t, db, "original")
	previous, err := backupOrcaDataAt(context.Background(), "v", dirs, nil)
	must(t, err)
	writer, err := os.OpenFile(db, os.O_WRONLY, 0600)
	must(t, err)
	next, err := backupOrcaDataAt(context.Background(), "v", dirs, nil)
	must(t, writer.Close())
	if err == nil || next != "" {
		t.Fatal("backed up a database still open for writing")
	}
	children, err := os.ReadDir(filepath.Dir(previous))
	must(t, err)
	if len(children) != 1 || children[0].Name() != filepath.Base(previous) || content(t, db) != "original" || content(t, filepath.Join(previous, "Orca/z.db")) != "original" {
		t.Fatal("failure left a partial backup or touched earlier data")
	}
}

func TestOrcaDataChangesAndExistingTarget(t *testing.T) {
	dirs := orcaSandbox(t)
	src := filepath.Join(dirs.profile, ".orca/preferences.json")
	put(t, src, "initial")
	idx, err := scanOrcaData(context.Background(), dirs)
	must(t, err)
	stage := t.TempDir()
	target := filepath.Join(stage, ".orca/preferences.json")
	put(t, target, "previous")
	if err := copyOrcaData(context.Background(), stage, &idx.Files[0], make([]byte, 128)); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("unexpected overwrite result %v", err)
	}
	if content(t, target) != "previous" || content(t, src) != "initial" {
		t.Fatal("overwrite modified original or backup")
	}
	put(t, src, "updated value")
	if f, err := openOrcaData(idx.Files[0]); err == nil {
		f.Close()
		t.Fatal("opened a changed file")
	} else if !errors.Is(err, errOrcaDataChanged) || errors.Is(err, unsafeOrcaDataPath) {
		t.Fatalf("a file change was mistaken for a path rejection: %v", err)
	}
	again, err := scanOrcaData(context.Background(), dirs)
	must(t, err)
	if idx.unchanged(again) {
		t.Fatal("source change was not detected")
	}
	dirs.local = filepath.Join(dirs.profile, ".orca")
	if p, err := backupOrcaDataAt(context.Background(), "v", dirs, nil); p != "" || !errors.Is(err, unsafeOrcaDataPath) {
		t.Fatalf("accepted destination inside source %q %v", p, err)
	}
}

func TestOptionalBackupSpaceReport(t *testing.T) {
	const data = 20 << 20
	summary, err := backupSpace("X:", data, data+backupReserve)
	must(t, err)
	if !strings.Contains(summary, "X:") || !strings.Contains(summary, "148.0 MiB") {
		t.Fatal(summary)
	}
	summary, err = backupSpace("X:", data, data+backupReserve-1)
	if err == nil || !strings.Contains(err.Error(), "空间不足") || !strings.Contains(err.Error(), summary) {
		t.Fatalf("missing capacity and required space in %v", err)
	}
}

func TestOrcaDataDepthLimit(t *testing.T) {
	dirs := orcaSandbox(t)
	deep := filepath.Join(dirs.roaming, "Orca", strings.Repeat("x/", 97), "important.json")
	put(t, deep, "preserved")
	if path, err := backupOrcaDataAt(context.Background(), "v", dirs, nil); err == nil || path != "" || content(t, deep) != "preserved" {
		t.Fatalf("unsafe deep tree returned %q, %v", path, err)
	}
}

// Directory junctions are available on NTFS even without developer mode.
func orcaTestJunction(t *testing.T, name, target string) {
	t.Helper()
	must(t, os.MkdirAll(name, 0700))
	sub, err := windows.UTF16FromString(`\??\` + target)
	must(t, err)
	display, err := windows.UTF16FromString(target)
	must(t, err)
	data := make([]byte, 16+2*(len(sub)+len(display)))
	binary.LittleEndian.PutUint32(data, windows.IO_REPARSE_TAG_MOUNT_POINT)
	binary.LittleEndian.PutUint16(data[4:], uint16(len(data)-8))
	binary.LittleEndian.PutUint16(data[10:], uint16(2*(len(sub)-1)))
	binary.LittleEndian.PutUint16(data[12:], uint16(2*len(sub)))
	binary.LittleEndian.PutUint16(data[14:], uint16(2*(len(display)-1)))
	for i, c := range append(sub, display...) {
		binary.LittleEndian.PutUint16(data[16+2*i:], c)
	}
	path, err := windows.UTF16PtrFromString(name)
	must(t, err)
	h, err := windows.CreateFile(path, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	must(t, err)
	defer windows.CloseHandle(h)
	var written uint32
	must(t, windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &written, nil))
}

func TestOrcaDataJunction(t *testing.T) {
	for _, tc := range []string{"unrelated", "sessions", "profile", "backups"} {
		t.Run(tc, func(t *testing.T) {
			dirs := orcaSandbox(t)
			external := t.TempDir()
			put(t, filepath.Join(external, "unrelated.json"), "outside")
			put(t, filepath.Join(dirs.roaming, "Orca/Preferences"), "source")
			link := filepath.Join(dirs.roaming, "Orca", tc)
			switch tc {
			case "profile":
				link = filepath.Join(dirs.profile, ".orca")
			case "backups":
				link = filepath.Join(dirs.local, "OrcaBox/orca-backups")
			}
			orcaTestJunction(t, link, external)
			got, err := backupOrcaDataAt(context.Background(), "v", dirs, nil)
			if tc == "unrelated" {
				must(t, err)
				if _, err := os.Stat(filepath.Join(got, "Orca", tc)); !errors.Is(err, fs.ErrNotExist) {
					t.Fatal("followed a junction")
				}
			} else if !errors.Is(err, unsafeOrcaDataPath) || got != "" {
				t.Fatalf("accepted a sensitive junction %q, %v", got, err)
			}
			items, err := os.ReadDir(external)
			must(t, err)
			if len(items) != 1 || content(t, filepath.Join(external, "unrelated.json")) != "outside" {
				t.Fatal("wrote into an external folder")
			}
		})
	}
}

func TestOrcaDataParentRedirectedAfterScan(t *testing.T) {
	dirs := orcaSandbox(t)
	src := filepath.Join(dirs.roaming, "Orca", "sessions")
	put(t, filepath.Join(src, "session.json"), "private")
	idx, err := scanOrcaData(context.Background(), dirs)
	must(t, err)
	other := filepath.Join(dirs.roaming, "moved")
	must(t, os.Rename(src, other))
	orcaTestJunction(t, src, other)
	if f, err := openOrcaData(idx.Files[0]); err == nil {
		f.Close()
		t.Fatal("opened a redirected source, even though size and mtime matched")
	}
	if content(t, filepath.Join(other, "session.json")) != "private" {
		t.Fatal("source modified")
	}
}
