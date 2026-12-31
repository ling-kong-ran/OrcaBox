package bridge

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"orcabox/internal/localfs"
)

var (
	errNativeBackup   = errors.New("无法备份助手配置，已保留原文件")
	errNativeRecovery = errors.New("部分助手配置未能自动恢复，请检查该助手的配置和本次备份后再使用")
	errNativeLocation = errors.New("助手使用非标准配置目录，已跳过写入，请在该助手中手动设置服务")
	nativeCommitMu    sync.Mutex
)

// A change is prepared and checked in full before the first native file
// changes. Backups are outside the installation, distribution and logs.
type nativeChange struct {
	rebuilt        bool
	name, relative string
	before         chatFile
	after          []byte
	installed      chatFile
}

func unchangedNative(name string, expected chatFile) bool {
	current, err := readNativeFile(name)
	if err != nil {
		return false
	}
	if expected.info == nil {
		return current.info == nil
	}
	return current.info != nil && os.SameFile(current.info, expected.info) &&
		current.info.ModTime().Equal(expected.info.ModTime()) && current.info.Mode() == expected.info.Mode() &&
		bytes.Equal(current.data, expected.data)
}

// Windows readers can transiently block replacement. Revalidate both files
// after every wait so an editor's save during a retry is never overwritten.
func replaceNative(tmp, name string, receipt, before chatFile) bool {
	for delay := 4 * time.Millisecond; ; delay *= 4 {
		if !unchangedNative(tmp, receipt) || !unchangedNative(name, before) {
			return false
		}
		if os.Rename(tmp, name) == nil {
			return true
		}
		if runtime.GOOS != "windows" || delay > 64*time.Millisecond {
			return false
		}
		time.Sleep(delay)
	}
}

// Copies containing old or new credentials must be private before writing.
// The return value is a publication receipt: after a successful link/rename,
// even a failed verification must identify the file *we* just installed.
func publishPrivate(name string, before chatFile, data []byte) (chatFile, error) {
	var empty chatFile
	dir := filepath.Dir(name)
	if len(data) > maxNativeSettings || chatFolder(dir, true) != nil {
		return empty, errNativeConfig
	}
	tmp, err := os.CreateTemp(dir, ".orcabox-config-*")
	if err != nil {
		return empty, errNativeConfig
	}
	tmpName := tmp.Name()
	created, err := tmp.Stat()
	defer func() {
		_ = tmp.Close()
		// The old temporary name may have been reused after publication.
		if created != nil && chatFolder(dir, false) == nil {
			if fi, e := os.Lstat(tmpName); e == nil && fi.Mode().IsRegular() && os.SameFile(created, fi) {
				_ = os.Remove(tmpName)
			}
		}
	}()
	if err != nil || !localfs.SingleLink(tmp) || restrictKey(tmpName) != nil {
		return empty, errNativeConfig
	}
	if _, err = tmp.Write(data); err != nil || tmp.Sync() != nil || !localfs.SingleLink(tmp) || tmp.Close() != nil {
		return empty, errNativeConfig
	}
	// On Windows the last-write timestamp is final only after close.
	// readNativeFile captures identity from an open handle, not a lazy Stat.
	receipt, err := readNativeFile(tmpName)
	if err != nil || receipt.info == nil || !os.SameFile(created, receipt.info) || !bytes.Equal(receipt.data, data) {
		return empty, errNativeConfig
	}
	if before.info == nil {
		// Exclusive publication protects a file created between plan and write.
		if !unchangedNative(tmpName, receipt) || !unchangedNative(name, before) || os.Link(tmpName, name) != nil {
			return empty, errNativeConfig
		}
		if fi, err := os.Lstat(tmpName); err != nil || !os.SameFile(fi, receipt.info) || os.Remove(tmpName) != nil {
			return receipt, errNativeConfig
		}
	} else {
		if before.info.Mode().Perm()&0200 == 0 || !unchangedNative(name, before) {
			return empty, errNativeConfig
		}
		f, err := os.OpenFile(name, os.O_RDWR, 0)
		if err != nil {
			return empty, errNativeConfig
		}
		info, err := f.Stat()
		ok := err == nil && os.SameFile(info, before.info) && localfs.SingleLink(f)
		if f.Close() != nil || !ok || !replaceNative(tmpName, name, receipt, before) {
			return empty, errNativeConfig
		}
	}
	if !unchangedNative(name, receipt) {
		return receipt, errNativeConfig
	}
	return receipt, nil
}

// Never overwrite a newer edit, a link, or a replacement that just happens
// to have the same content. Continue restoring independent files on failure.
func rollbackNative(changes []nativeChange) error {
	var recovery error
	for i := len(changes) - 1; i >= 0; i-- {
		c := changes[i]
		if c.installed.info == nil {
			continue
		}
		if !unchangedNative(c.name, c.installed) {
			if !unchangedNative(c.name, c.before) {
				recovery = errNativeRecovery
			}
			continue
		}
		if c.before.info == nil {
			if os.Remove(c.name) != nil || !unchangedNative(c.name, chatFile{}) {
				recovery = errNativeRecovery
			}
		} else {
			restored, err := publishPrivate(c.name, c.installed, c.before.data)
			if err != nil && (restored.info == nil || !unchangedNative(c.name, restored)) {
				recovery = errNativeRecovery
			}
		}
	}
	return recovery
}

func commitNative(changes []nativeChange, backup string) (bool, error) {
	nativeCommitMu.Lock()
	defer nativeCommitMu.Unlock()
	saved := false
	for _, c := range changes {
		if !localfs.SafePath(filepath.ToSlash(c.relative)) || len(c.after) == 0 || len(c.after) > maxNativeSettings || !unchangedNative(c.name, c.before) {
			return saved, errNativeConfig
		}
		if c.before.info == nil {
			continue
		}
		if c.before.info.Mode().Perm()&0200 == 0 {
			return saved, errNativeConfig
		}
		if _, err := publishPrivate(filepath.Join(backup, c.relative), chatFile{}, c.before.data); err != nil {
			return saved, errNativeBackup
		}
		saved = true
	}
	return saved, publishNativeChanges(changes, publishPrivate)
}

func publishNativeChanges(changes []nativeChange, publish func(string, chatFile, []byte) (chatFile, error)) error {
	failed := func(written []nativeChange) error {
		if err := rollbackNative(written); err != nil {
			return err
		}
		return errNativeConfig
	}
	for i := range changes {
		c := &changes[i]
		var err error
		c.installed, err = publish(c.name, c.before, c.after)
		if err != nil || c.installed.info == nil {
			return failed(changes[:i+1])
		}
	}
	for _, c := range changes {
		if !unchangedNative(c.name, c.installed) {
			return failed(changes)
		}
	}
	return nil
}

// XDG and Windows roaming folders may be redirected. Resolve only the
// fixed subpath from the recipe and only within this user's actual home.
// The same checked relative path is used by the backup and the receipt.
func (f nativeFile) resolvePath(home, path string) (string, error) {
	var base, suffix string
	switch {
	case f.WindowsPath != "" && runtime.GOOS == "windows":
		base, suffix = os.Getenv("APPDATA"), path
	case f.XDG:
		base, suffix = os.Getenv("XDG_CONFIG_HOME"), strings.TrimPrefix(path, ".config/")
		if base == "" {
			return path, nil
		}
	default:
		return path, nil
	}
	rel, err := filepath.Rel(home, base)
	if err != nil || !filepath.IsAbs(base) || !filepath.IsLocal(rel) ||
		strings.Contains(filepath.ToSlash(base)+"/", "/../") || !localfs.SafePath(suffix) {
		return "", errNativeLocation
	}
	return filepath.ToSlash(filepath.Join(rel, filepath.FromSlash(suffix))), nil
}

// Honor a configured home only when it resolves lexically to the catalog's
// standard location. Never write a secret to a project or another agent.
func nativeTarget(home string, file nativeFile) (string, error) {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || filepath.Dir(home) == home || !localfs.SafePath(file.Path) {
		return "", errNativeConfig
	}
	name := filepath.Join(home, filepath.FromSlash(file.Path))
	if file.HomeEnv != "" {
		if custom := os.Getenv(file.HomeEnv); custom != "" {
			rel, err := filepath.Rel(filepath.Dir(name), custom)
			// A symlink followed by ".." need not resolve to its lexical parent.
			if !filepath.IsAbs(custom) || strings.Contains(filepath.ToSlash(custom)+"/", "/../") || err != nil || rel != "." {
				return "", errNativeLocation
			}
		}
	}
	if err := chatFolder(filepath.Dir(name), false); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", errNativeConfig
	}
	return name, nil
}
