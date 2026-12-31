package installer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

// Backups are independent of the installation tree and its rollback journal.
// Keep the user's data on this machine, under a fresh private directory.
type orcaUserDirs struct{ roaming, profile, local string }

type orcaBackupFile struct {
	Path     string    `json:"path"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	SHA256   string    `json:"sha256"`
	source   string
}

type orcaBackupIndex struct {
	Version string           `json:"orcaVersion"`
	Created time.Time        `json:"createdAt"`
	Files   []orcaBackupFile `json:"files"`
	Skipped []string         `json:"skipped,omitempty"`
	dirs    []string
	size    int64
}

func backupOrcaData(ctx context.Context, version string, progress schema.Progress) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dirs, err := orcaKnownDirs()
	if err != nil {
		return "", err
	}
	return backupOrcaDataAt(ctx, version, dirs, progress)
}

func orcaKnownDirs() (orcaUserDirs, error) {
	// Resolve Windows' per-user folders instead of trusting an override
	// that could redirect an upgrade's private files to a shared location.
	roaming, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return orcaUserDirs{}, err
	}
	profile, err := windows.KnownFolderPath(windows.FOLDERID_Profile, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return orcaUserDirs{}, err
	}
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return orcaUserDirs{}, err
	}
	return orcaUserDirs{roaming, profile, local}, nil
}

var unsafeOrcaDataPath = errors.New("Orca 数据或备份路径含链接、重定向或非本机目录，请检查文件位置")
var errOrcaDataChanged = errors.New("Orca 用户文件在备份期间发生变化，请完全退出 Orca 后重试")

func isOrcaReparse(info os.FileInfo) bool {
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || attrs.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.Mode()&os.ModeSymlink != 0
}

// Validate every existing component before descending. In particular a
// junction in OrcaBox/orca-backups must never redirect the backup.
func checkOrcaFolder(dir string) error {
	volume := filepath.VolumeName(dir)
	if len(volume) != 2 || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || filepath.Dir(dir) == dir {
		return unsafeOrcaDataPath
	}
	cursor := volume + "\\"
	for _, part := range strings.Split(dir[len(cursor):], "\\") {
		cursor = filepath.Join(cursor, part)
		fi, err := os.Lstat(cursor)
		if err != nil {
			return err
		}
		if !fi.IsDir() || isOrcaReparse(fi) {
			return unsafeOrcaDataPath
		}
	}
	return nil
}

// Exclude only known disposable roots and checkouts, not arbitrary .log,
// .tmp or .db files. Chromium LevelDB journals and SQLite WAL files matter.
func skipOrcaItem(label, rel string, isDir bool) bool {
	s := strings.ToLower(rel)
	if isDir {
		switch s {
		case "worktrees", "checkouts", "cache", ".cache", "tmp", "temp":
			return true
		}
	}
	if label != "Orca" {
		return false
	}
	if strings.HasPrefix(s, "partitions/") {
		parts := strings.SplitN(s, "/", 3)
		if len(parts) == 3 {
			s = parts[2]
		}
	}
	if isDir {
		switch s {
		case "cache", "code cache", "gpucache", "dawncache", "dawngraphitecache", "dawnwebgpucache",
			"graphitedawncache", "shadercache", "grshadercache", "crashpad", "crash reports", "logs",
			"service worker/cachestorage", "service worker/scriptcache":
			return true
		}
	} else {
		switch s {
		case "singletonlock", "singletoncookie", "singletonsocket", "devtoolsactiveport", "orca-github-cache.json":
			return true
		}
	}
	return false
}

func importantOrcaLink(rel string) bool {
	p := strings.ToLower(rel)
	root, _, _ := strings.Cut(p, "/")
	switch root {
	case "local storage", "session storage", "indexeddb", "network", "preferences", "local state", "cookies",
		"sessions", "agy-sessions", "config", "settings", "credentials", "conversations", "storage", "profiles":
		return true
	}
	switch filepath.Ext(p) {
	case ".db", ".db-wal", ".db-shm", ".sqlite", ".sqlite-wal", ".json", ".jsonl", ".toml", ".key", ".pem":
		return true
	}
	return false
}

func scanOrcaData(ctx context.Context, src orcaUserDirs) (orcaBackupIndex, error) {
	var idx orcaBackupIndex
	for _, item := range []struct{ dir, label string }{{src.roaming, "Orca"}, {src.profile, ".orca"}} {
		if err := ctx.Err(); err != nil {
			return idx, err
		}
		if err := checkOrcaFolder(item.dir); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return idx, err
		}
		root := filepath.Join(item.dir, item.label)
		if err := checkOrcaFolder(root); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return idx, err
		}
		err := filepath.WalkDir(root, func(name string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			rel, err := filepath.Rel(root, name)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			dest := item.label
			if rel != "." {
				dest += "/" + rel
			}
			if !safePath(dest) || strings.Count(dest, "/") > 96 || len(idx.Files)+len(idx.dirs)+len(idx.Skipped) >= 250000 {
				return errors.New("Orca 数据目录过深、文件过多或名称异常，已停止升级")
			}
			omit := func() error {
				idx.Skipped = append(idx.Skipped, dest)
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if skipOrcaItem(item.label, rel, d.IsDir()) {
				return omit()
			}
			// NTFS directory listings can retain the size and write time from
			// before a write through another hard link. Query the file itself,
			// without following links, for both scans and the space estimate.
			info, err := os.Lstat(name)
			if err != nil {
				return err
			}
			if isOrcaReparse(info) {
				if rel == "." || importantOrcaLink(rel) {
					return unsafeOrcaDataPath
				}
				return omit()
			}
			if info.IsDir() {
				// A checkout may live beside metadata under projects/. Do
				// not mistake a version-controlled plugin or config for one.
				top, _, nested := strings.Cut(strings.ToLower(rel), "/")
				if nested && (top == "projects" || top == "repos" || top == "repositories" || top == "workspaces") {
					if _, e := os.Lstat(filepath.Join(name, ".git")); e == nil {
						return omit()
					} else if !errors.Is(e, fs.ErrNotExist) {
						return e
					}
				}
				idx.dirs = append(idx.dirs, dest)
				return nil
			}
			if !info.Mode().IsRegular() {
				return unsafeOrcaDataPath
			}
			if info.Size() < 0 || info.Size() > 16<<30 || idx.size+info.Size() > 64<<30 {
				return errors.New("Orca 个人数据过大，无法生成完整备份，已停止升级")
			}
			idx.size += info.Size()
			idx.Files = append(idx.Files, orcaBackupFile{Path: dest, Size: info.Size(), Modified: info.ModTime().UTC(), source: name})
			return nil
		})
		if err != nil {
			return idx, err
		}
	}
	return idx, nil
}

func (idx *orcaBackupIndex) unchanged(other orcaBackupIndex) bool {
	return slices.Equal(idx.dirs, other.dirs) && slices.EqualFunc(idx.Files, other.Files, func(a, b orcaBackupFile) bool {
		return a.Path == b.Path && a.Size == b.Size && a.Modified.Equal(b.Modified)
	})
}

// Create the protected directory atomically. The user-only ACE applies to
// the directory and is inherited by new files and subdirectories.
func createOrcaPrivateDir(dir string, user *windows.SID) error {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.String() + ")")
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	p, err := windows.UTF16PtrFromString("\\\\?\\" + dir)
	if err != nil {
		return err
	}
	return windows.CreateDirectory(p, &sa)
}

func verifyOrcaPrivate(name string, user *windows.SID) error {
	sd, err := windows.GetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if acl == nil || acl.AceCount != 1 || windows.GetAce(acl, 0, &ace) != nil ||
		ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user) {
		return errors.New("无法确保 Orca 备份仅当前用户可读，已停止升级")
	}
	return nil
}

// A normalized DOS path from the open handle exposes redirects and aliases
// that lexical checks on the selected drive letter cannot detect.
func matchesOrcaPath(h windows.Handle, expected string) bool {
	final := make([]uint16, len(expected)+16)
	n, err := windows.GetFinalPathNameByHandle(h, &final[0], uint32(len(final)), 0)
	return err == nil && n > 0 && int(n) < len(final) &&
		strings.EqualFold(strings.TrimPrefix(windows.UTF16ToString(final), "\\\\?\\"), expected)
}

func openOrcaData(item orcaBackupFile) (*os.File, error) {
	p, err := windows.UTF16PtrFromString("\\\\?\\" + item.source)
	if err != nil {
		return nil, err
	}
	// Deny writes and deletion while copying. Refuse a redirected handle,
	// even if a parent changed into a junction after enumeration.
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), item.source)
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() || isOrcaReparse(info) || !matchesOrcaPath(h, item.source) {
		f.Close()
		return nil, unsafeOrcaDataPath
	}
	if info.Size() != item.Size || !info.ModTime().Equal(item.Modified) {
		f.Close()
		return nil, errOrcaDataChanged
	}
	return f, nil
}

func copyOrcaData(ctx context.Context, stage string, item *orcaBackupFile, buf []byte) (err error) {
	in, err := openOrcaData(*item)
	if err != nil {
		return err
	}
	defer in.Close()
	dst := filepath.Join(stage, filepath.FromSlash(item.Path))
	out, err := os.OpenFile(dst, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	sum := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(out, sum), checkedReader{ctx, io.LimitReader(in, item.Size+1)}, buf)
	if err != nil {
		return err
	}
	if n != item.Size {
		return io.ErrUnexpectedEOF
	}
	item.SHA256 = hex.EncodeToString(sum.Sum(nil))
	if err = out.Sync(); err != nil {
		return err
	}
	if _, err = out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	sum.Reset()
	n, err = io.CopyBuffer(sum, checkedReader{ctx, io.LimitReader(out, item.Size+1)}, buf)
	if err != nil {
		return err
	}
	if n != item.Size || hex.EncodeToString(sum.Sum(nil)) != item.SHA256 {
		return errors.New("Orca 备份校验失败")
	}
	mt := windows.NsecToFiletime(item.Modified.UnixNano())
	return windows.SetFileTime(windows.Handle(out.Fd()), nil, nil, &mt)
}

const backupReserve = 128 << 20

func backupSize(bytes uint64) string {
	if bytes >= 1<<30 {
		return fmt.Sprintf("%.2f GiB", float64(bytes)/(1<<30))
	}
	if bytes >= 1<<20 {
		return fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20))
	}
	if bytes >= 1024 {
		return fmt.Sprintf("%.1f KiB", float64(bytes)/1024)
	}
	return fmt.Sprintf("%d B", bytes)
}

func backupSpace(volume string, size, free uint64) (string, error) {
	summary := fmt.Sprintf("备份盘 %s 可用 %s，至少需要 %s（含 128 MiB 余量）", volume, backupSize(free), backupSize(size+backupReserve))
	if free < size+backupReserve {
		return summary, errors.New("备份空间不足。" + summary)
	}
	return summary, nil
}

func backupOrcaDataAt(ctx context.Context, version string, dirs orcaUserDirs, progress schema.Progress) (string, error) {
	progress = reporter(progress)
	idx, err := scanOrcaData(ctx, dirs)
	if err != nil {
		return "", fmt.Errorf("无法读取完整的 Orca 个人数据：%w", err)
	}
	if len(idx.Files) == 0 {
		progress(65, "已检查 Orca 用户数据", "没有需要额外备份的文件")
		return "", nil
	}
	if err = checkOrcaFolder(dirs.local); err != nil {
		return "", err
	}
	drive, _ := windows.UTF16PtrFromString(filepath.VolumeName(dirs.local) + "\\")
	if windows.GetDriveType(drive) != windows.DRIVE_FIXED {
		return "", unsafeOrcaDataPath
	}
	parent := filepath.Join(dirs.local, "OrcaBox", "orca-backups")
	for _, source := range []string{filepath.Join(dirs.roaming, "Orca"), filepath.Join(dirs.profile, ".orca")} {
		if rel, e := filepath.Rel(source, parent); e == nil && filepath.IsLocal(rel) {
			return "", unsafeOrcaDataPath
		}
	}
	free, err := availableBytes(dirs.local)
	if err != nil {
		return "", err
	}
	summary := fmt.Sprintf("用户数据备份 · %d 个文件，共 %s", len(idx.Files), backupSize(uint64(idx.size)))
	space, err := backupSpace(filepath.VolumeName(dirs.local), uint64(idx.size), free)
	progress(65, summary, summary+"。"+space)
	if err != nil {
		return "", err
	}
	token, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	sid := token.User.Sid
	for _, dir := range []string{filepath.Dir(parent), parent} {
		if err = createOrcaPrivateDir(dir, sid); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return "", err
		}
		if err = checkOrcaFolder(dir); err != nil {
			return "", err
		}
	}
	var salt [10]byte
	if _, err = rand.Read(salt[:]); err != nil {
		return "", err
	}
	idx.Version, idx.Created = version, time.Now().UTC()
	id := idx.Created.Local().Format("20060102-150405") + "-" + hex.EncodeToString(salt[:])
	stage, final := filepath.Join(parent, ".partial-"+id), filepath.Join(parent, id)
	if err = createOrcaPrivateDir(stage, sid); err != nil {
		return "", err
	}
	// Only the newly created, never published staging folder is disposable.
	// Never remove an earlier backup, an installation or either source.
	// Obtain the file identity from a directory handle, not from a lazy
	// path-based Stat result that may resolve to a different directory later.
	dirHandle, err := os.Open(stage)
	if err != nil {
		return "", err
	}
	created, err := dirHandle.Stat()
	dirHandle.Close()
	if err != nil {
		return "", err
	}
	published := false
	defer func() {
		if published || checkOrcaFolder(stage) != nil {
			return
		}
		if now, e := os.Lstat(stage); e == nil && os.SameFile(created, now) {
			os.RemoveAll(stage)
		}
	}()
	if err = verifyOrcaPrivate(stage, sid); err != nil {
		return "", err
	}
	for _, dir := range idx.dirs {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		if err = os.Mkdir(filepath.Join(stage, filepath.FromSlash(dir)), 0700); err != nil {
			return "", err
		}
	}
	buf := make([]byte, 128<<10)
	for i := range idx.Files {
		if err = copyOrcaData(ctx, stage, &idx.Files[i], buf); err != nil {
			progress(65, "用户数据备份已停止", "备份未完成 · "+idx.Files[i].Path)
			switch {
			case errors.Is(err, windows.ERROR_SHARING_VIOLATION), errors.Is(err, windows.ERROR_LOCK_VIOLATION):
				return "", errors.New("Orca 用户文件正被占用，请完全退出 Orca 后重试")
			case errors.Is(err, windows.ERROR_DISK_FULL), errors.Is(err, windows.ERROR_HANDLE_DISK_FULL), errors.Is(err, windows.ERROR_DISK_QUOTA_EXCEEDED):
				return "", fmt.Errorf("备份盘 %s 剩余空间或磁盘配额不足", filepath.VolumeName(dirs.local))
			case errors.Is(err, fs.ErrPermission):
				return "", errors.New("没有读取用户文件或写入备份目录的权限")
			}
			return "", err
		}
	}
	current, err := scanOrcaData(ctx, dirs)
	if err != nil {
		return "", err
	}
	if !idx.unchanged(current) {
		return "", errOrcaDataChanged
	}
	record, err := os.OpenFile(filepath.Join(stage, "backup.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	enc := json.NewEncoder(record)
	enc.SetIndent("", "  ")
	err = enc.Encode(idx)
	if err == nil {
		err = record.Sync()
	}
	if err = errors.Join(err, record.Close()); err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	from, _ := windows.UTF16PtrFromString("\\\\?\\" + stage)
	to, _ := windows.UTF16PtrFromString("\\\\?\\" + final)
	// Never repeat the copy or replace an existing backup on a transient
	// sharing conflict. The private directory must still be the same one.
	err = localfs.RetryRename(ctx, func() error {
		return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
	}, func() error {
		if e := checkOrcaFolder(stage); e != nil {
			return e
		}
		if now, e := os.Lstat(stage); e != nil || !os.SameFile(created, now) {
			return errOrcaDataChanged
		}
		return verifyOrcaPrivate(stage, sid)
	})
	if err != nil {
		return "", fmt.Errorf("备份已校验，无法完成备份目录重命名：%w", err)
	}
	published = true
	progress(66, "用户数据备份已完成", "已校验用户数据备份 · "+backupSize(uint64(idx.size)))
	return final, nil
}
