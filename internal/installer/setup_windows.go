package installer

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

var errSetupSpace = errors.New("无法创建 Orca 安装所需的私有临时目录，请检查本机 NTFS 磁盘的空间和写入权限")
var errSetupFailed = errors.New("Orca 官方安装程序未能完成，请确认工作台已退出，并检查磁盘空间及安装目录写入权限")

type setupLocation struct {
	parent string
	free   uint64
	same   bool
}

// Use only existing, physical directories on fixed local NTFS volumes.
// NSIS can empty the destination while moving the old version aside.
func setupLocationAt(dest, parent string) (setupLocation, bool) {
	volume := filepath.VolumeName(parent)
	if len(volume) != 2 || !filepath.IsAbs(parent) || filepath.Clean(parent) != parent {
		return setupLocation{}, false
	}
	if rel, err := filepath.Rel(dest, parent); err == nil && filepath.IsLocal(rel) {
		return setupLocation{}, false
	}
	root := volume + `\`
	p, err := windows.UTF16PtrFromString(root)
	if err != nil || windows.GetDriveType(p) != windows.DRIVE_FIXED {
		return setupLocation{}, false
	}
	var fs [32]uint16
	if windows.GetVolumeInformation(p, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))) != nil || !strings.EqualFold(windows.UTF16ToString(fs[:]), "NTFS") {
		return setupLocation{}, false
	}
	if parent != root && (!safePath(filepath.ToSlash(strings.TrimPrefix(parent, root))) || checkOrcaFolder(parent) != nil) {
		return setupLocation{}, false
	}
	handle, err := os.Open(parent)
	if err != nil {
		return setupLocation{}, false
	}
	defer handle.Close()
	if !matchesOrcaPath(windows.Handle(handle.Fd()), parent) {
		return setupLocation{}, false
	}
	free, err := availableBytes(parent)
	return setupLocation{parent, free, strings.EqualFold(volume, filepath.VolumeName(dest))}, err == nil
}

// This is a placement heuristic, not a claim about the unpacked size. Allow
// room for the archive, 7z output and the final copy. When local space is
// tight try a roomier volume, otherwise favor same-volume renames.
func rankSetupLocations(choices []setupLocation, packed uint64) {
	ample := func(free uint64) bool { return free >= 1<<30 && free/8 >= packed }
	slices.SortStableFunc(choices, func(a, b setupLocation) int {
		ampleA, ampleB := ample(a.free), ample(b.free)
		switch {
		case ampleA != ampleB:
			if ampleA {
				return -1
			}
			return 1
		case !ampleA && a.free != b.free:
			return cmp.Compare(b.free, a.free)
		case a.same != b.same:
			if a.same {
				return -1
			}
			return 1
		default:
			return cmp.Compare(len(a.parent), len(b.parent))
		}
	})
}

type setupSpace struct {
	path    string
	same    bool
	created os.FileInfo
}

func createSetupSpace(dest string, bases []string, packed uint64) (*setupSpace, error) {
	if !filepath.IsAbs(dest) || len(filepath.VolumeName(dest)) != 2 || filepath.Clean(dest) != dest || filepath.Dir(dest) == dest {
		return nil, errSetupSpace
	}
	if err := checkOrcaFolder(dest); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errSetupSpace
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, errSetupSpace
	}
	var choices []setupLocation
	seen := map[string]bool{}
	for _, base := range bases {
		key := strings.ToLower(base)
		if seen[key] {
			continue
		}
		seen[key] = true
		if c, ok := setupLocationAt(dest, base); ok && c.free > packed {
			choices = append(choices, c)
		}
	}
	rankSetupLocations(choices, packed)
	for _, c := range choices {
		path := filepath.Join(c.parent, "ob-"+localfs.ID()[:16])
		// NSIS and its plug-ins can still use MAX_PATH-bound buffers.
		if chars, err := windows.UTF16FromString(path); err != nil || len(chars) > 160 {
			continue
		}
		if createOrcaPrivateDir(path, user.User.Sid) != nil {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		created, err := f.Stat()
		valid := err == nil && created.IsDir() && matchesOrcaPath(windows.Handle(f.Fd()), path)
		f.Close()
		if !valid {
			continue
		}
		work := &setupSpace{path, c.same, created}
		if work.intact() && verifyOrcaPrivate(path, user.User.Sid) == nil {
			return work, nil
		}
		work.remove()
	}
	return nil, errSetupSpace
}

func (s *setupSpace) intact() bool {
	if checkOrcaFolder(s.path) != nil {
		return false
	}
	now, err := os.Lstat(s.path)
	return err == nil && os.SameFile(s.created, now)
}

func (s *setupSpace) remove() bool {
	return s.intact() && os.RemoveAll(s.path) == nil
}

const (
	setupRunning = "Orca 官方安装程序正在运行"
	setupMoving  = "正在移出旧版 Orca 文件"
	setupArchive = "正在处理 Orca 程序包"
	setupUnpack  = "正在解压并复制 Orca 文件"
)

// Observe only top-level entries of this run's NSIS plug-in directories.
// Never walk the old or new application, nor read any file contents.
func (s *setupSpace) observe() (string, bool) {
	if !s.intact() {
		return setupRunning, false
	}
	root, err := os.Open(s.path)
	if err != nil {
		return setupRunning, false
	}
	entries, _ := root.ReadDir(24)
	root.Close()
	var old, archive, unpack bool
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(s.path, entry.Name())
		if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || isOrcaReparse(fi) {
			continue
		}
		plugin, err := os.Open(dir)
		if err != nil {
			continue
		}
		names, _ := plugin.ReadDir(40)
		plugin.Close()
		for _, item := range names {
			switch strings.ToLower(item.Name()) {
			case "old-install":
				old = old || item.IsDir()
			case "app-64.7z", "app-arm64.7z", "app-32.7z":
				archive = archive || item.Type().IsRegular()
			case "7z-out":
				unpack = unpack || item.IsDir()
			}
		}
	}
	switch {
	case unpack:
		return setupUnpack, old
	case archive:
		return setupArchive, old
	case old:
		return setupMoving, true
	default:
		return setupRunning, false
	}
}

func runWindowsSetup(setup, dest, command string, machine bool, percent int, progress schema.Progress) error {
	return launchSetup(machine, windows.GetCurrentProcessToken().IsElevated(), func() error {
		return runUserSetup(setup, dest, command, percent, progress)
	}, func() error {
		return runElevatedSetup(setup, dest, command, percent, progress, shellRunAs)
	})
}

func runUserSetup(setup, dest, command string, percent int, progress schema.Progress) error {
	info, err := os.Stat(setup)
	if err != nil || !info.Mode().IsRegular() {
		return errSetupFailed
	}
	// The setup can live inside a disposable bundle staging directory.
	// Do not put the updater's recovery files under that directory.
	bases := []string{filepath.VolumeName(dest) + `\`, filepath.Dir(dest), os.TempDir(), filepath.VolumeName(setup) + `\`}
	if local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DONT_VERIFY); err == nil {
		bases = append(bases, filepath.Join(local, "Temp"), local)
	}
	work, err := createSetupSpace(dest, bases, uint64(info.Size()))
	if err != nil {
		return err
	}
	cmd := exec.Command(setup)
	cmd.Dir = filepath.Dir(setup)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: command}
	return work.run(cmd, percent, progress, 6*time.Second)
}

func (s *setupSpace) run(cmd *exec.Cmd, percent int, progress schema.Progress, interval time.Duration) (result error) {
	progress = reporter(progress)
	inUse := false
	defer func() {
		if inUse {
			return
		} // e.g. the event consumer panicked while NSIS was running
		if result != nil {
			if _, old := s.observe(); old {
				progress(percent, "官方安装程序未完成", "检测到尚未移回的旧版文件，已保留本次安装的私有临时目录")
				return
			}
		}
		if !s.remove() {
			progress(percent, "正在检查安装结果", "未能安全清理本次安装的临时目录，已保留剩余文件")
		}
	}()
	if !s.intact() {
		return errSetupSpace
	}
	// Pin this exact directory through process exit. Close the handle before
	// the identity-checked deferred cleanup attempts to remove the directory.
	guard, err := os.Open(s.path)
	if err != nil {
		return errSetupSpace
	}
	defer guard.Close()
	if info, err := guard.Stat(); err != nil || !os.SameFile(info, s.created) || !matchesOrcaPath(windows.Handle(guard.Fd()), s.path) {
		return errSetupSpace
	}
	// os/exec keeps the last duplicate environment variable on Windows.
	// Only this process and its own children receive our private workspace.
	cmd.Env = append(cmd.Environ(), "TEMP="+s.path, "TMP="+s.path)
	start := time.Now()
	if err := cmd.Start(); err != nil {
		// Only a failed CreateProcess can justify a second launch. A
		// program returning the same exit code may already have made changes.
		if errors.Is(err, windows.ERROR_ELEVATION_REQUIRED) {
			return windows.ERROR_ELEVATION_REQUIRED
		}
		return errSetupFailed
	}
	inUse = true
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	line := "正在使用其他本机磁盘的私有临时目录"
	if s.same {
		line = "正在使用工作台所在磁盘的私有临时目录"
	}
	progress(percent, setupRunning, line)
	timer := time.NewTicker(interval)
	defer timer.Stop()
	last := setupRunning
	// Once files are being replaced, a timeout must not kill the updater.
	for {
		select {
		case err := <-finished:
			inUse = false
			if err != nil {
				return errSetupFailed
			}
			return nil
		case <-timer.C:
			stage, _ := s.observe()
			elapsed := int(time.Since(start) / time.Second)
			duration := fmt.Sprintf("%d 秒", elapsed)
			if elapsed >= 60 {
				duration = fmt.Sprintf("%d 分 %02d 秒", elapsed/60, elapsed%60)
			}
			msg := stage + " · 已用时 " + duration
			log := ""
			if stage != last {
				log = msg
				last = stage
			}
			progress(percent, msg, log)
		}
	}
}
