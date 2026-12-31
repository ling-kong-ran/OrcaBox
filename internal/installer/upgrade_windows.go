package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"orcabox/internal/localfs"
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

func (use desktopUse) blocked() error {
	switch {
	case use.other:
		return orcaBusyReason("其他登录会话或账户正在使用同一份 Orca，请在对应会话中保存工作并退出 Orca 后继续")
	case use.visible:
		return errOrcaRunning
	case use.cli:
		return orcaBusyReason("Orca CLI 命令仍在运行，请等待命令执行完毕，或在对应终端中正常退出后继续")
	case use.gui:
		return errOrcaBackground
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
	err = waitForOrcaIdle(ctx, current, orcaRunning, upgradeIdleGrace, nil)
	// A background-only blocker can be handled in-app, but don't offer or
	// perform a stop until the update and its destination are both verified.
	if errors.Is(err, errOrcaBackground) {
		return nil
	}
	return err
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

// Newer releases put the full version on the signed launcher, older ones
// on the signed desktop. Both files were authenticated by checkRegistration.
func signedOrcaVersion(current registeredDesktop) bool {
	version := strings.TrimPrefix(current.version, "v")
	if version == "" {
		return false
	}
	launcher, ok := orcaProductVersion(current.cli, "Orca CLI Launcher")
	if !ok {
		return false
	}
	if launcher != "" {
		return launcher == version
	}
	return orcaProductInfo(current.gui, "Orca", version)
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
	return strings.EqualFold(strings.TrimSpace(current.uninstall), expected) && validOrcaUninstaller(path, current.version)
}

// Some older signed NSIS packages embed an unsigned uninstaller. Only the
// byte-identical payload extracted from a verified official setup qualifies.
// A registry entry, filename or product string alone cannot grant trust.
func validOrcaUninstaller(path, version string) bool {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || isOrcaReparse(fi) {
		return false
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	trust := verifyTrust(p, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, nil)
	if errors.Is(trust, windows.Errno(windows.TRUST_E_NOSIGNATURE)) {
		// Provenance and outer setup digest: docs/windows-offline.md.
		const embeddedDigest = "f807c9f8a5f9574c6a030ec020ac2ae2ad72872e79ee422e9ce4a51b4fba815f"
		return version != "" && orcaProductInfo(path, setupDescription, strings.TrimPrefix(version, "v")) && verifySetup(path, embeddedDigest) == nil
	}
	return verifyPublisher(p, trust) == nil && orcaProductInfo(path, setupDescription, "")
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
	stop     func(context.Context, registeredDesktop, time.Time) error
	verify   func(registeredDesktop, string, string, *schema.Payload) error
	backup   func(context.Context, string, schema.Progress) (string, error)
	apply    func(registeredDesktop, string) error
}

func prepareRegisteredUpgrade(ctx context.Context, d *deployment, progress schema.Progress) error {
	progress = reporter(progress)
	return planUpgrade(ctx, d, progress, upgradeSteps{
		find: findUpgradeDesktop, running: orcaRunning, activity: upgradeWindowStatus, backup: backupOrcaData,
		verify: d.verifyPinnedUpdate, stop: stopOrcaBackground,
		apply: func(current registeredDesktop, setup string) error {
			return runOrcaUpdate(current, setup, progress)
		},
	})
}

func verifyOrcaUpdate(current registeredDesktop, root, setup string, pkg *schema.Payload) error {
	if !validUpdateLocation(current, root) {
		return errors.New("无法核验原有 Orca 的安装位置和卸载程序，已停止升级")
	}
	if err := verifyOrcaFile(setup, setupDescription, strings.TrimPrefix(pkg.Version, "v")); err != nil {
		return fmt.Errorf("离线包中的 Orca 安装程序%w", err)
	}
	return verifySetup(setup, pkg.SHA256)
}

// Only the staged setup is immutable. Verify the live destination and its
// uninstaller on every attempt, including retries after a desktop restart.
func (d *deployment) verifyPinnedUpdate(current registeredDesktop, root, setup string, pkg *schema.Payload) error {
	if d.setupPin != nil {
		if !d.sameSetup(setup, *pkg) {
			return errRetryChanged
		}
		if !validUpdateLocation(current, root) {
			return errors.New("无法核验原有 Orca 的安装位置和卸载程序，已停止升级")
		}
		return nil
	}
	return d.pinSetup(setup, *pkg, func() error {
		return verifyOrcaUpdate(current, root, setup, pkg)
	})
}

// A timestamp or cached digest alone is not proof. Open with FILE_SHARE_READ
// only before Authenticode and SHA-256 verification. Hold this exact file
// through CreateProcess, and never persist the result across tasks.
func (d *deployment) pinSetup(name string, pkg schema.Payload, verify func() error) error {
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || isOrcaReparse(info) {
		return errRetryChanged
	}
	f, err := openOrcaData(orcaBackupFile{source: name, Size: info.Size(), Modified: info.ModTime()})
	if err != nil {
		return errors.New("无法锁定离线安装程序，请检查安装目录权限或文件占用")
	}
	d.setupPin, d.verifiedSetup = f, pkg
	if !d.sameSetup(name, pkg) {
		d.releaseSetup()
		return errRetryChanged
	}
	if err = verify(); err != nil {
		d.releaseSetup()
		return err
	}
	return nil
}

func (d *deployment) sameSetup(name string, pkg schema.Payload) bool {
	f := d.setupPin
	if f == nil || name != f.Name() || d.verifiedSetup != pkg || !localfs.SingleLink(f) ||
		!matchesOrcaPath(windows.Handle(f.Fd()), name) {
		return false
	}
	held, err := f.Stat()
	current, pathErr := os.Lstat(name)
	return err == nil && pathErr == nil && current.Mode().IsRegular() && !isOrcaReparse(current) && os.SameFile(held, current)
}

func runOrcaUpdate(current registeredDesktop, setup string, progress schema.Progress) error {
	// An in-place electron-builder update, with no uninstall, force-run
	// or data removal option. NSIS requires /D to be last and unquoted.
	return runWindowsSetup(setup, filepath.Dir(current.gui), updateCommand(setup, current), current.machine, 68, progress)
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
		// A reopened desktop must not inherit the initial close permission.
		grace := upgradeIdleGrace
		var quit func() error
		if mayClose {
			grace = 6 * time.Second
			quit = func() error {
				progress(63, "正在等待 Orca 正常退出", "如有保存提示，请先处理。窗口关闭后将检查后台进程")
				return waitForDesktopExit(ctx, current.gui, ops.activity, 30*time.Second)
			}
		}
		if !d.stopOrcaBefore.IsZero() {
			grace = upgradeIdleGrace
		}
		err = waitForOrcaIdle(ctx, current, ops.running, grace, quit)
		if errors.Is(err, errOrcaBackground) && !d.stopOrcaBefore.IsZero() && ops.stop != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			progress(63, "正在结束 Orca 后台进程", "已确认窗口关闭，仅处理当前账户下这次更新的 Orca")
			if err := ops.stop(ctx, current, d.stopOrcaBefore); err != nil {
				return "", err
			}
			// Do not extend the stop to processes that appeared during or
			// after the request. Recheck every upgrade blocker before applying.
			err = waitForOrcaIdle(ctx, current, ops.running, upgradeIdleGrace, nil)
		}
		if err != nil {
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
		// The recheck may have paused for user input. Cancellation remains
		// available until that pause is over and the signed update can start.
		if err := schema.BeginCommit(ctx); err != nil {
			return err
		}
		progress(68, "正在离线更新 Orca", current.version+" → "+s.ReusedOrcaVersion+" · 已验证离线包内的官方安装程序")
		started := time.Now()
		if err := ops.apply(current, setup); err != nil {
			return err
		}
		progress(69, "正在核验本机版本", fmt.Sprintf("离线更新程序耗时 %.1f 秒，正在核验安装位置、工作台版本和 Orca CLI", time.Since(started).Seconds()))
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
