package installer

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"orcabox/internal/bridge"
	"orcabox/internal/overlay"
	"orcabox/internal/schema"
)

func LauncherName() string {
	if runtime.GOOS == "windows" {
		return "OrcaBox-Start.exe"
	}
	return "OrcaBox-Start"
}

func writeLaunchers(stage string, s *schema.State) error {
	if err := bridge.WriteLaunchers(stage, s); err != nil || s.Isolated {
		return err
	}
	// Reuse the installer entry point. The copy holds no personal gateway
	// values, resolves only its own parent installation and never opens HTTP.
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return overlay.CopyLauncher(exe, filepath.Join(stage, "bin", LauncherName()))
}

func desktopExecutable(dir, rel string) (string, error) {
	exe, err := filepath.EvalSymlinks(filepath.Join(dir, filepath.FromSlash(rel)))
	if err == nil {
		base, err := filepath.EvalSymlinks(dir)
		if err == nil {
			path, err := filepath.Rel(base, exe)
			if err == nil && filepath.IsLocal(path) {
				if stat, err := os.Stat(exe); err == nil && stat.Mode().IsRegular() {
					return exe, nil
				}
			}
		}
	}
	return "", errors.New("找不到 Orca 工作台，请使用完整离线包修复")
}

func desktopReady(dir string) bool {
	_, a := desktopExecutable(dir, desktopGUI)
	_, b := desktopExecutable(dir, desktopCLI)
	return a == nil && b == nil
}

// No external executable path is ever accepted from state or an offline
// bundle. A reused application must be rediscovered from the local OS.
type registeredDesktop struct {
	gui, cli, version string
	uninstall         string
	machine           bool
}

var errOrcaRunning = errors.New("请先保存工作并完全退出 Orca，再升级本机工作台")

// Only a verified, windowless desktop in the current login may offer to
// stop its background processes. Other occupancy reasons remain read-only.
type orcaBusyReason string

func (r orcaBusyReason) Error() string { return string(r) }
func (orcaBusyReason) Unwrap() error   { return errOrcaRunning }

const errOrcaBackground = orcaBusyReason("Orca 窗口已关闭，后台进程仍在占用更新文件。")

func selectDesktop(s *schema.State, rel string) (string, error) {
	if s.ReusedOrcaVersion == "" {
		return desktopExecutable(s.InstallDir, rel)
	}
	registered, err := findRegisteredDesktop(s.InstallDir)
	if err != nil {
		return "", err
	}
	if registered.version == "" {
		return "", errors.New("原有工作台已移除，请使用完整离线包修复")
	}
	if rel == desktopCLI {
		return registered.cli, nil
	}
	return registered.gui, nil
}

func refreshDesktop(s *schema.State, withInstaller bool) error {
	if s.Isolated {
		return nil
	}
	current, err := findRegisteredDesktop(s.InstallDir)
	if err != nil {
		return err
	}
	s.ReusedOrcaVersion = current.version
	if current.version == "" && !withInstaller && !desktopReady(s.InstallDir) {
		return errors.New("未找到本机工作台，请使用完整离线包修复")
	}
	return nil
}

// Launch starts only the verified registered or managed desktop executable.
// No browser-supplied executable name, shell fragment or task argument is used.
func Launch(dir string) error {
	return LaunchDesktop(context.Background(), dir, LaunchOptions{})
}

// Neither flag is stored in an installation or inherited by a later launch.
// Older clients which requested only a restart get a graceful close only.
type LaunchOptions struct {
	Restart            bool     `json:"restart"`
	StopOrcaBackground bool     `json:"stopOrcaBackground"`
	OnlyAgentIDs       []string `json:"onlyAgentIds,omitempty"`
}

func LaunchDesktop(ctx context.Context, dir string, options LaunchOptions) error {
	_, err := LaunchDesktopWithStatus(ctx, dir, options)
	return err
}

// A launch from the ZIP preview can target fewer agents than the last saved
// profile. Return that launch's own status without changing the saved scope.
func LaunchDesktopWithStatus(ctx context.Context, dir string, options LaunchOptions) (string, error) {
	requestedAt := time.Now()
	if options.StopOrcaBackground && (!options.Restart || runtime.GOOS != "windows") {
		return "", errors.New("仅在 Windows 确认重启 Orca 时才能结束残留的后台进程")
	}
	s, err := Detect(dir)
	if err != nil {
		return "", err
	}
	if s == nil || s.Isolated {
		return "", errors.New("该目录没有可启动的 Orca 工作台")
	}
	lock, err := acquire(s.InstallDir)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	s, err = readState(s.InstallDir, s.InstallDir)
	if err != nil || s == nil || s.Isolated {
		return "", errors.New("无法确认当前安装，请重新检查后再试")
	}
	preview := limitServiceAgents(s, options.OnlyAgentIDs)
	cmd, err := desktopCommand(s)
	if err != nil {
		return "", err
	}
	start := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		if err := cmd.Process.Release(); err != nil {
			return err
		}
		// A previous success belongs to the profile that was active at the
		// time. A launch can select a different profile. Older records also
		// have no gatewaySync. Read it back and only mutate changed fields.
		if shouldSyncLaunch(s) {
			syncAgentSettings(ctx, s, cmd.Path, true)
			if !preview {
				return saveSyncState(s)
			}
		}
		return nil
	}
	if options.StopOrcaBackground {
		err = restartWithBackgroundStop(ctx, cmd.Path, requestedAt, start)
	} else {
		err = openDesktop(ctx, cmd.Path, options.Restart, desktopStatus, start)
	}
	return s.GatewaySync, err
}

func shouldSyncLaunch(s *schema.State) bool {
	if s.Isolated || !s.HasServiceTargets() {
		return false
	}
	if s.Gateway != "" || s.GatewaySync != "" {
		return true
	}
	// A legacy key-only record can have no gateway or credential ID. Never
	// copy an unrelated inherited key from the parent environment.
	key, err := bridge.ReadServiceKey(s)
	return err == nil && key != ""
}

func desktopCommand(s *schema.State) (*exec.Cmd, error) {
	exe, err := selectDesktop(s, desktopGUI)
	if err != nil {
		return nil, err
	}
	key, err := bridge.ReadServiceKey(s)
	if err != nil {
		return nil, errors.New("无法读取本机密钥，请在服务配置中重新保存")
	}
	cmd := exec.Command(exe)
	cmd.Env = bridge.Env(s, key)
	cmd.Dir = filepath.Dir(exe)
	return cmd, nil
}

func prepareDesktop(ctx context.Context, d *deployment, old *schema.State) error {
	if err := refreshDesktop(&d.state, d.changed["orca"]); err != nil {
		return err
	}
	if d.state.Isolated || !d.changed["orca"] {
		return nil
	}
	if d.state.ReusedOrcaVersion != "" {
		delete(d.changed, "orca")
		return nil
	}
	pkg := d.state.Orca
	if old != nil && old.Orca != nil && old.Orca.Path == pkg.Path && strings.EqualFold(old.Orca.SHA256, pkg.SHA256) && desktopReady(d.state.InstallDir) {
		delete(d.changed, "orca")
		return nil
	}
	return preparePlatform(ctx, d.stage, pkg)
}
