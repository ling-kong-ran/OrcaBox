package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"orcabox/internal/schema"
)

const setupDescription = "Next-gen IDE for parallel agentic development"

// A package may only upgrade a known stable version, never downgrade it
// or guess the ordering of an unrecognised or prerelease version.
func newerOrca(next, installed string) bool {
	parse := func(version string) ([4]uint64, bool) {
		var result [4]uint64
		parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
		if len(parts) < 3 || len(parts) > len(result) {
			return result, false
		}
		for i, s := range parts {
			n, err := strconv.ParseUint(s, 10, 32)
			if err != nil {
				return result, false
			}
			result[i] = n
		}
		return result, true
	}
	a, okA := parse(next)
	b, okB := parse(installed)
	if okA && okB {
		for i := range a {
			if a[i] != b[i] {
				return a[i] > b[i]
			}
		}
	}
	return false
}

const upgradeIdleGrace = 2 * time.Second

// Only the current login may be offered a normal window close. A CLI
// launcher or a process in another session still blocks file replacement.
func orcaRunning(current registeredDesktop) (desktopUse, error) {
	return scanDesktop(current, false)
}

// Keep the retry category without asking a user who already quit the GUI
// to quit it again when the actual blocker is a terminal or another login.
type orcaBusyReason string

func (r orcaBusyReason) Error() string { return string(r) }
func (orcaBusyReason) Unwrap() error   { return errOrcaRunning }

func (use desktopUse) blocked() error {
	switch {
	case use.other:
		return orcaBusyReason("其他登录会话或账户正在使用同一份 Orca，请在对应会话中保存工作并退出 Orca 后继续")
	case use.visible:
		return errOrcaRunning
	case use.cli:
		return orcaBusyReason("Orca CLI 命令仍在运行，请等待命令执行完毕，或在对应终端中正常退出后继续")
	case use.gui:
		return orcaBusyReason("Orca 后台进程仍在运行，请稍后重试。如仍有托盘图标，请从托盘退出 Orca")
	}
	return nil
}

// Passive preflight for a user who has already exited Orca manually. The
// UI's earlier scan can be stale by the time the install request arrives.
func waitRegisteredIdle(ctx context.Context, dir, version string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := findRegisteredDesktop(dir)
	if err != nil || version == "" || current.version != version {
		return errors.New("本机 Orca 已变化，请重新检查后再试")
	}
	return waitForOrcaIdle(ctx, current, orcaRunning, upgradeIdleGrace, nil)
}

// A confirmed close is performed at most once and never during polling.
// After the windows disappear, wait for the CLI and Electron helpers too.
// Transient read failures during teardown must clear before proceeding.
func waitForOrcaIdle(ctx context.Context, current registeredDesktop, inspect func(registeredDesktop) (desktopUse, error), grace time.Duration, quit func() error) error {
	for {
		request := false
		err := pollDesktop(ctx, grace, func() (bool, error) {
			use, err := inspect(current)
			if err != nil {
				return true, errDesktopStatus
			}
			if quit != nil && use.gui && !use.other {
				request = true
				return false, nil
			}
			reason := use.blocked()
			return reason != nil, reason
		})
		if err != nil || !request {
			return err
		}
		if err := quit(); err != nil {
			return err
		}
		quit = nil
	}
}

func RegisteredOrca(dir string, payload *schema.Payload) (*schema.RegisteredOrca, error) {
	current, err := findRegisteredDesktop(dir)
	if err != nil || current.version == "" {
		return nil, err
	}
	running, err := orcaRunning(current)
	return &schema.RegisteredOrca{
		Version:          current.version,
		UpgradeAvailable: payload != nil && newerOrca(payload.Version, current.version) && signedOrcaVersion(current),
		Running:          err == nil && running.gui && !running.other,
	}, nil
}

// The GUI and uninstaller can report only the release line (e.g. 1.4.0).
// The signed CLI launcher carries the exact patch version for comparison
// with the registry, including the post-update registration.
func signedOrcaVersion(current registeredDesktop) bool {
	version := strings.TrimPrefix(current.version, "v")
	return version != "" && checkOrcaSignature(current.cli, "Orca CLI Launcher", version)
}

func findUpgradeDesktop(dir string) (registeredDesktop, error) {
	current, err := findRegisteredDesktop(dir)
	if err == nil && current.version != "" && !signedOrcaVersion(current) {
		return registeredDesktop{}, invalidOrca
	}
	return current, err
}

func installScope(current registeredDesktop) string {
	if current.machine {
		return "/allusers"
	}
	return "/currentuser"
}

func validUpdateLocation(current registeredDesktop, installDir string) bool {
	dir := filepath.Dir(current.gui)
	dirs, err := orcaKnownDirs()
	if err != nil || !strings.EqualFold(current.gui, filepath.Join(dir, "Orca.exe")) ||
		!strings.EqualFold(current.cli, filepath.Join(dir, "resources", "bin", "orca.exe")) ||
		!safeUpdateFolders(dir, installDir, dirs) {
		return false
	}
	// NSIS can call the registered uninstaller. It must belong to the
	// same signed application and use the same user/machine installation.
	path := filepath.Join(dir, "Uninstall Orca.exe")
	expected := "\"" + path + "\" " + installScope(current)
	return strings.EqualFold(strings.TrimSpace(current.uninstall), expected) && signedOrcaFile(path, setupDescription)
}

// An in-place updater can remove everything in its destination. Keep that
// directory separate from both the live deployment and all personal data.
// The standard LocalAppData\Programs\Orca installation is a safe sibling.
func safeUpdateFolders(dir, installDir string, dirs orcaUserDirs) bool {
	for _, root := range []string{dir, installDir} {
		rel := strings.TrimPrefix(root, filepath.VolumeName(root)+"\\")
		if !safePath(filepath.ToSlash(rel)) || checkOrcaFolder(root) != nil {
			return false
		}
		// Reject redirected drive letters and short-name aliases as well.
		f, err := os.Open(root)
		if err != nil {
			return false
		}
		matched := matchesOrcaPath(windows.Handle(f.Fd()), root)
		f.Close()
		if !matched {
			return false
		}
	}
	contains := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		return err == nil && filepath.IsLocal(rel)
	}
	if (contains(dir, installDir) || contains(installDir, dir)) && !existingManagedDesktop(dir, installDir) {
		return false
	}
	for _, other := range []string{
		filepath.Join(dirs.roaming, "Orca"),
		filepath.Join(dirs.profile, ".orca"),
		filepath.Join(dirs.local, "OrcaBox", "orca-backups"),
	} {
		if contains(dir, other) || contains(other, dir) {
			return false
		}
		if err := checkOrcaFolder(other); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

type upgradeSteps struct {
	find     func(string) (registeredDesktop, error)
	running  func(registeredDesktop) (desktopUse, error)
	activity desktopActivity
	verify   func(registeredDesktop, string, string, *schema.Payload) error
	backup   func(context.Context, string, schema.Progress) (string, error)
	apply    func(registeredDesktop, string) error
}

func prepareRegisteredUpgrade(ctx context.Context, d *deployment, progress schema.Progress) error {
	return planUpgrade(ctx, d, progress, upgradeSteps{
		find: findUpgradeDesktop, running: orcaRunning, activity: upgradeWindowStatus, backup: backupOrcaData,
		verify: verifyOrcaUpdate, apply: runOrcaUpdate,
	})
}

func verifyOrcaUpdate(current registeredDesktop, root, setup string, pkg *schema.Payload) error {
	if !validUpdateLocation(current, root) {
		return errors.New("无法核验原有 Orca 的安装位置和卸载程序，已停止升级")
	}
	if !checkOrcaSignature(setup, setupDescription, strings.TrimPrefix(pkg.Version, "v")) {
		return errors.New("离线包中的 Orca 安装程序签名或版本有误，已停止升级")
	}
	return verifySetup(setup, pkg.SHA256)
}

func runOrcaUpdate(current registeredDesktop, setup string) error {
	// An in-place electron-builder update, with no uninstall, force-run
	// or data removal option. NSIS requires /D to be last and unquoted.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, setup)
	cmd.Dir = filepath.Dir(setup)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: updateCommand(setup, current)}
	if err := cmd.Run(); err != nil {
		return errors.New("Orca 升级未完成，请确认工作台已退出，并检查原安装目录的写入权限")
	}
	return nil
}

func updateCommand(setup string, current registeredDesktop) string {
	return syscall.EscapeArg(setup) + " --updated /S " + installScope(current) + " /D=" + filepath.Dir(current.gui)
}

// Plan under the installation lock. Consent is an in-memory callback, never
// a flag read from a bundle, a saved state, or an old rollback snapshot.
func planUpgrade(ctx context.Context, d *deployment, progress schema.Progress, ops upgradeSteps) error {
	s := &d.state
	pkg := s.Orca
	if s.Isolated || pkg == nil || !newerOrca(pkg.Version, s.ReusedOrcaVersion) {
		return errors.New("没有可升级的本机 Orca")
	}
	current, err := ops.find(s.InstallDir)
	if err != nil || current.version != s.ReusedOrcaVersion {
		return errors.New("本机 Orca 已变化，请重新检查后再试")
	}
	check := func(mayClose bool) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		setup, err := localPath(d.stage, pkg.Path)
		if err != nil {
			return "", err
		}
		if err := ops.verify(current, s.InstallDir, setup, pkg); err != nil {
			return "", err
		}
		// Inspect after the potentially long signature and file hash checks.
		// A reopened desktop at publication must never be closed again.
		grace := upgradeIdleGrace
		var quit func() error
		if mayClose {
			grace = 6 * time.Second
			quit = func() error {
				progress(63, "正在等待 Orca 正常退出", "请处理保存提示。如仍在托盘，请从 Orca 菜单退出")
				return waitForDesktopExit(ctx, current.gui, ops.activity, 30*time.Second)
			}
		}
		if err := waitForOrcaIdle(ctx, current, ops.running, grace, quit); err != nil {
			return "", err
		}
		return setup, nil
	}
	if _, err = check(d.closeOrca); err != nil {
		return err
	}
	var backup string
	if d.backupOrcaData {
		progress(64, "正在统计 Orca 用户数据", "已选择升级前额外备份用户数据")
		backup, err = ops.backup(ctx, current.version, progress)
		if err != nil {
			return fmt.Errorf("用户数据备份未完成，未执行升级。%w", err)
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if backup != "" {
		s.OrcaBackupDir, s.OrcaUpgradedFrom = backup, current.version
	}
	s.ReusedOrcaVersion = strings.TrimPrefix(pkg.Version, "v")
	// Run the signed setup from staging. Do not publish it or replace a
	// previous copy used by an older rollback snapshot.
	delete(d.changed, "orca")
	d.upgrade = func() (failure error) {
		defer func() {
			if failure != nil && backup != "" {
				failure = fmt.Errorf("%w。升级前的数据备份已保留在 %s", failure, backup)
			}
		}()
		now, err := ops.find(s.InstallDir)
		if err != nil || now != current {
			return errors.New("本机 Orca 已变化，已停止升级")
		}
		setup, err := check(false)
		if err != nil {
			return err
		}
		progress(68, "正在原位更新 Orca", current.version+" → "+s.ReusedOrcaVersion+" · 使用官方签名安装程序")
		if err := ops.apply(current, setup); err != nil {
			return err
		}
		after, err := ops.find(s.InstallDir)
		if err != nil || after.version != s.ReusedOrcaVersion || after.machine != current.machine ||
			!strings.EqualFold(after.gui, current.gui) || !strings.EqualFold(after.cli, current.cli) {
			return errors.New("未能确认原位置的 Orca 已升级，请检查本机工作台版本")
		}
		progress(70, "本机 Orca 已更新", "已核验原安装位置、工作台版本和 Orca CLI")
		progress(71, "正在更新助手 CLI 和扩展", "正在切换离线包中的助手和运行环境")
		return nil
	}
	return nil
}
