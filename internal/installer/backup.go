package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

const (
	lockName       = ".orcabox.lock"
	journalName    = ".orcabox-transaction.json"
	snapshotName   = ".orcabox-restore.json"
	snapshotLayout = "20060102-150405.000000000"
)

// All paths in a transaction come from a fixed set of component locations.
// Resolve every existing segment without following a symlink/junction in an
// installation, including nested backup and personal extension directories.
func localPath(root, rel string) (string, error) {
	if !safePath(rel) {
		return "", fmt.Errorf("无效的本地组件路径 %q", rel)
	}
	cursor := root
	for _, part := range strings.Split(rel, "/") {
		cursor = filepath.Join(cursor, part)
		fi, err := os.Lstat(cursor)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return "", err
		}
		if !fi.IsDir() && !fi.Mode().IsRegular() {
			return "", fmt.Errorf("组件路径 %q 包含链接或特殊文件，已停止操作", rel)
		}
	}
	return filepath.Join(root, filepath.FromSlash(rel)), nil
}

func cleanDir(dir string) (string, error) {
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) || strings.ContainsAny(dir, "\r\n\x00") || strings.HasPrefix(dir, `\\`) {
		return "", errors.New("请选择本机的完整安装路径")
	}
	if filepath.Dir(dir) == dir {
		return "", errors.New("请为 OrcaBox 选择独立文件夹，不能直接安装到磁盘根目录")
	}
	info, err := os.Lstat(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if info != nil && !info.IsDir() {
		return "", errors.New("安装位置不能是文件或链接")
	}
	return dir, nil
}

func readJSON(name string, v any) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxManifest+1))
	if err != nil {
		return err
	}
	if len(data) > maxManifest {
		return errors.New("本机记录文件过大")
	}
	return json.Unmarshal(data, v)
}

func readState(root, dir string) (*schema.State, error) {
	name, err := localPath(root, stateName)
	if err != nil {
		return nil, err
	}
	var s schema.State
	if err = readJSON(name, &s); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	s.CatalogReady = s.CatalogReady || len(s.Models) != 0
	if err != nil || s.InstallDir != dir || s.InstalledAt.IsZero() || !validGateway(s.Gateway) ||
		ValidateServiceModels(s.Model, s.Models, s.CatalogReady, "") != nil || s.CatalogReady && s.Gateway == "" {
		return nil, errors.New("安装记录无效，已停止操作以保护现有文件")
	}
	if err := validateManifest(&s.Manifest, true, s.ReusedOrcaVersion != ""); err != nil {
		return nil, err
	}
	restoreServiceScope(&s)
	s.HasAPIKey, s.HasLauncher, s.OrcaRunning = false, false, false
	return &s, nil
}

// Detect is read-only. A missing installation is different from a broken
// state file: a failed parse must never silently start a fresh installation.
func Detect(dir string) (*schema.State, error) {
	dir, err := cleanDir(dir)
	if err != nil {
		return nil, err
	}
	state, err := readState(dir, dir)
	if err != nil || state == nil {
		return state, err
	}
	if state.CanRollback {
		_, _, err := findSnapshot(dir, state)
		state.CanRollback = err == nil
	}
	return state, nil
}

func acquire(dir string) (*os.File, error) {
	// Fail before creating even a lock file in an unrelated directory.
	if _, err := os.Lstat(filepath.Join(dir, stateName)); errors.Is(err, fs.ErrNotExist) {
		if _, err = os.Lstat(filepath.Join(dir, journalName)); errors.Is(err, fs.ErrNotExist) {
			if err = requireEmpty(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	name, err := localPath(dir, lockName)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = localfs.LockFile(f); err != nil {
		f.Close()
		return nil, errors.New("这个文件夹正在安装或回滚，请稍后再试")
	}
	if err = recoverTransaction(dir); err != nil {
		f.Close()
		return nil, fmt.Errorf("上次操作未完成，恢复失败：%w", err)
	}
	return f, nil
}

func requireEmpty(dir string) error {
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.Name() == lockName || f.IsDir() && isStage(f.Name()) {
			continue
		}
		return errors.New("这个文件夹已包含其他文件，请为 OrcaBox 选择一个空文件夹")
	}
	return nil
}

type change struct {
	Path string `json:"path"`
	Had  bool   `json:"had"`
	Has  bool   `json:"has"`
}

type snapshot struct {
	InstalledAt time.Time `json:"installedAt"`
	Changes     []change  `json:"changes"`
}

type transaction struct {
	snapshot
	Stage    string          `json:"stage"`
	Backup   string          `json:"backup,omitempty"`
	Rollback bool            `json:"rollback,omitempty"`
	Refresh  []change        `json:"refresh,omitempty"` // regenerated launchers for a component rollback
	Restage  map[string]bool `json:"restage,omitempty"` // individual snapshot files restored with current settings
}

func isStage(name string) bool {
	n, ok := strings.CutPrefix(name, ".orcabox-prepare-")
	return ok && n != "" && strings.Trim(n, "0123456789") == ""
}

func managed(name string) bool {
	switch name {
	case stateName, "bin", "orca", "orca-mcp-plugin":
		return true
	}
	p := strings.Split(name, "/")
	switch p[0] {
	case "bin":
		return len(p) == 2 && (p[1] == LauncherName() || validID(strings.TrimSuffix(p[1], ".cmd")))
	case "agents", "runtimes":
		return len(p) == 2 && validID(p[1])
	default:
		if !schema.ExtensionDirectory(p[0]) {
			return false
		}
		return len(p) == 3 && (p[1] == "builtin" || p[1] == "user") && validID(p[2])
	}
}

func (t transaction) validate() error {
	invalid := errors.New("安装快照包含无效记录，未移动现有文件")
	if !isStage(t.Stage) || t.InstalledAt.IsZero() || len(t.Changes) == 0 {
		return invalid
	}
	if t.Backup != "" && t.Backup != "backups/"+t.InstalledAt.UTC().Format(snapshotLayout) {
		return invalid
	}
	if t.Rollback && t.Backup == "" {
		return invalid
	}
	seen := map[string]bool{}
	for _, c := range t.Changes {
		key := strings.ToLower(c.Path)
		if !managed(c.Path) || seen[key] || !c.Has || c.Had && t.Backup == "" {
			return invalid
		}
		if c.Path == stateName && t.Backup != "" && !c.Had {
			return invalid
		}
		seen[key] = true
	}
	if !seen[stateName] {
		return invalid
	}
	if len(t.Restage) > 0 {
		if !t.Rollback || len(t.Refresh) > 0 || seen["bin"] || !t.Restage[stateName] {
			return invalid
		}
		// A regenerated file can replace only a matching pre-update file
		// that this transaction would otherwise restore from the snapshot.
		matched := 0
		for _, c := range t.Changes {
			if t.Restage[c.Path] && c.Had && (c.Path == stateName || strings.HasPrefix(c.Path, "bin/")) {
				matched++
			}
		}
		if matched != len(t.Restage) {
			return invalid
		}
	}
	if len(t.Refresh) > 0 {
		if !t.Rollback || !slices.Contains(t.Changes, change{"bin", true, true}) {
			return invalid
		}
		for _, c := range t.Refresh {
			key := strings.ToLower(c.Path)
			if !strings.HasPrefix(c.Path, "bin/") || !managed(c.Path) || seen[key] || !c.Has {
				return invalid
			}
			seen[key] = true
		}
	}
	return nil
}

// Each component moves by rename on the same volume. Unchanged agents,
// runtime trees and personal files are never recopied or swapped.
type move struct{ from, to string }

func (t transaction) moves() []move {
	var result []move
	// Refresh just the generated launchers in the snapshot before restoring
	// bin as a whole. Personal files move with bin, and a failed rollback can
	// reverse both the directory swap and the individual replacements.
	for _, c := range t.Refresh {
		target := t.Backup + "/" + c.Path
		if c.Had {
			result = append(result, move{target, t.Stage + "/superseded/" + c.Path})
		}
		result = append(result, move{t.Stage + "/service/" + c.Path, target})
	}
	for _, c := range t.Changes {
		backup, stage := t.Backup+"/"+c.Path, t.Stage+"/"+c.Path
		if t.Rollback {
			result = append(result, move{c.Path, stage})
			if c.Had {
				if t.Restage[c.Path] || len(t.Refresh) > 0 && c.Path == stateName {
					backup = t.Stage + "/service/" + c.Path
				}
				result = append(result, move{backup, c.Path})
			}
		} else {
			if c.Had {
				result = append(result, move{c.Path, backup})
			}
			result = append(result, move{stage, c.Path})
		}
	}
	return result
}

func rename(root string, m move, undo bool) error {
	src, err := localPath(root, m.from)
	if err != nil {
		return err
	}
	dst, err := localPath(root, m.to)
	if err != nil {
		return err
	}
	// Reversing a move that never ran (or was already reversed) is a no-op.
	if undo {
		src, dst = dst, src
		if _, err = os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
	}
	if _, err = os.Lstat(dst); err == nil {
		if undo {
			return nil
		}
		return fmt.Errorf("已有同名组件 %s，已停止操作", m.to)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

func recoverTransaction(dir string) error {
	name, err := localPath(dir, journalName)
	if err != nil {
		return err
	}
	var t transaction
	if err = readJSON(name, &t); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err = t.validate(); err != nil {
		return err
	}
	moves := t.moves()
	slices.Reverse(moves)
	for _, m := range moves {
		if err := rename(dir, m, true); err != nil {
			return err
		}
	}
	if t.Backup == "" {
		// On a first installation remove empty parents created by the failed
		// publication so that a retry can still use the same folder.
		for _, c := range t.Changes {
			for parent := path.Dir(c.Path); parent != "."; parent = path.Dir(parent) {
				p, err := localPath(dir, parent)
				if err != nil {
					break
				}
				if st, err := os.Lstat(p); err == nil && st.IsDir() {
					_ = os.Remove(p)
				}
			}
		}
	}
	return os.Remove(name)
}

func (t transaction) apply(dir string, s *schema.State) error {
	return t.commit(dir, s, nil, nil)
}

func (t transaction) commit(dir string, s *schema.State, upgrade func() error, progress schema.Progress) error {
	if err := t.validate(); err != nil {
		return err
	}
	if upgrade != nil && (t.Rollback || s.Isolated || s.ReusedOrcaVersion == "" || slices.ContainsFunc(t.Changes, func(c change) bool { return c.Path == "orca" })) {
		return errors.New("无法确认本机 Orca 更新范围，未更改组件")
	}
	journal := filepath.Join(dir, journalName)
	if err := localfs.AtomicJSON(journal, t); err != nil {
		return err
	}
	// Staging has completed but no live CLI, settings or launcher has moved.
	// An external updater cannot be rolled back with our component journal.
	if upgrade != nil {
		if err := upgrade(); err != nil {
			return errors.Join(err, os.Remove(journal))
		}
	}
	var err error
	for _, m := range t.moves() {
		if err = rename(dir, m, false); err != nil {
			break
		}
	}
	if err == nil && !s.Isolated {
		for _, c := range t.Changes {
			if c.Path == "orca" {
				err = activatePlatform(s, progress)
				break
			}
		}
	}
	if err == nil {
		err = os.Remove(journal)
	}
	if err == nil {
		return nil
	}
	if reset := recoverTransaction(dir); reset != nil {
		return fmt.Errorf("切换组件失败：%w。自动恢复遇到问题，请保留安装目录后重试：%v", err, reset)
	}
	if upgrade != nil {
		return fmt.Errorf("本机 Orca 已更新。助手组件切换失败，已恢复原有组件，请关闭占用文件的助手后重试。%w", err)
	}
	return fmt.Errorf("切换组件失败，已恢复原有文件。请关闭正在使用的助手后重试：%w", err)
}

func (d *deployment) publish(progress schema.Progress) error {
	dir := d.state.InstallDir
	if err := localfs.AtomicJSON(filepath.Join(d.stage, stateName), &d.state); err != nil {
		return err
	}
	t := transaction{Stage: filepath.Base(d.stage)}
	t.InstalledAt = d.state.InstalledAt
	var names []string
	for name := range d.changed {
		if name != stateName {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range append(names, stateName) { // state is published last
		dst, err := localPath(dir, name)
		if err != nil {
			return err
		}
		_, err = os.Lstat(dst)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		t.Changes = append(t.Changes, change{name, err == nil, true})
	}
	if d.state.CanRollback {
		t.Backup = "backups/" + t.InstalledAt.UTC().Format(snapshotLayout)
		backup, err := localPath(dir, t.Backup)
		if err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(backup), 0700); err != nil {
			return err
		}
		if err = os.Mkdir(backup, 0700); err != nil {
			return err
		}
		if err = localfs.AtomicJSON(filepath.Join(backup, snapshotName), &t.snapshot); err != nil {
			return err
		}
	}
	return t.commit(dir, &d.state, d.upgrade, progress)
}

func findSnapshot(dir string, s *schema.State) (string, snapshot, error) {
	rel := "backups/" + s.InstalledAt.UTC().Format(snapshotLayout)
	var snap snapshot
	name, err := localPath(dir, rel+"/"+snapshotName)
	if err != nil {
		return "", snap, err
	}
	if err = readJSON(name, &snap); err != nil || !snap.InstalledAt.Equal(s.InstalledAt) {
		return "", snap, errors.New("未找到与当前版本匹配的备份")
	}
	return rel, snap, nil
}
