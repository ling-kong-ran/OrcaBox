package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"orcabox/internal/schema"
)

// InstallOrcaTools receives the verified launcher inside the selected Orca
// installation. Its adjacent resources must stay in place, even on Windows.
func InstallOrcaTools(ctx context.Context, exe string, s *schema.State, progress schema.Progress) []string {
	return installOrcaTools(ctx, exe, s, progress, addPathDir, (*exec.Cmd).Run)
}

func orcaCommandName() string {
	switch runtime.GOOS {
	case "windows":
		return "orca.exe"
	case "linux":
		return "orca-ide" // A bare "orca" belongs to the GNOME screen reader.
	default:
		return "orca"
	}
}

func installOrcaTools(ctx context.Context, exe string, s *schema.State, progress schema.Progress,
	addPath func(string) error, run func(*exec.Cmd) error) []string {
	if s.Isolated {
		return nil
	}
	if progress == nil {
		progress = func(int, string, string) {}
	}
	var warnings []string
	warn := func(percent int, message string) []string {
		warnings = append(warnings, message)
		progress(percent, message, "")
		return warnings
	}
	if ctx.Err() != nil {
		return warn(79, "已取消配置 Orca 命令和内置技能")
	}
	name := orcaCommandName()
	const missingCLI = "未找到本机 Orca CLI，已跳过命令和内置技能配置"
	if !filepath.IsAbs(exe) || !strings.EqualFold(filepath.Base(exe), name) {
		return warn(79, missingCLI)
	}
	if info, err := os.Stat(exe); err != nil || !info.Mode().IsRegular() {
		return warn(79, missingCLI)
	}
	dir := filepath.Dir(exe)
	safeDir := true
	if runtime.GOOS == "linux" {
		_, err := os.Lstat(filepath.Join(dir, "orca"))
		safeDir = os.IsNotExist(err)
	}
	if !safeDir || addPath(dir) != nil {
		warn(79, "未能自动设置 Orca CLI 命令路径，请在工作台中检查 CLI 设置")
	} else {
		progress(79, "已配置 Orca CLI", "重新打开终端后可使用 "+strings.TrimSuffix(name, ".exe")+" 命令")
	}

	// Older releases forwarded skill installs to an external package manager.
	// Only invoke a version explicitly documenting the local, offline registry.
	progress(80, "正在检查 Orca 内置技能", "")
	help, err := runSkillCommand(ctx, exe, s, run, 12*time.Second, "--help")
	if ctx.Err() != nil {
		return warn(83, "已取消安装 Orca 内置技能")
	}
	if err != nil || !supportsOfflineSkills(help) {
		return warn(83, "无法确认当前 Orca 支持离线安装内置技能，已跳过。请检查工作台版本")
	}
	progress(81, "正在安装 Orca 内置技能", "")
	data, err := runSkillCommand(ctx, exe, s, run, time.Minute, "--all", "--json")
	// Compare the installer's report against this build's bundled registry.
	// Only counts are logged. The plan can contain private local paths.
	var result struct {
		Executed bool
		Scope    string
		Plan     struct {
			Skills []struct{ Name string }
		}
		Summary struct {
			OK             bool
			LeftAloneCount int
			Skills         []struct {
				Name, Text string
				LeftAlone  []json.RawMessage
			}
		}
	}
	if err != nil || json.Unmarshal(data, &result) != nil || !result.Executed || result.Scope != "global" || !result.Summary.OK {
		return warn(83, "未能确认 Orca 内置技能全部安装成功，请在工作台中检查技能状态")
	}
	expected := make(map[string]bool, len(result.Plan.Skills))
	for _, skill := range result.Plan.Skills {
		if skill.Name != "" {
			expected[skill.Name] = true
		}
	}
	const incomplete = "当前 Orca 未报告完整的内置技能，请在工作台中检查技能状态"
	if len(expected) == 0 || len(expected) != len(result.Plan.Skills) || len(expected) != len(result.Summary.Skills) {
		return warn(83, incomplete)
	}
	attention := false
	for _, skill := range result.Summary.Skills {
		if !expected[skill.Name] {
			return warn(83, incomplete)
		}
		delete(expected, skill.Name)
		attention = attention || len(skill.LeftAlone) != 0 || skill.Text == "Needs attention"
	}
	if result.Summary.LeftAloneCount > 0 || attention {
		return warn(83, "Orca 保留了部分已有技能或跳过了无法写入的位置，请在工作台中查看技能状态")
	}
	progress(83, "已配置 Orca 内置技能", fmt.Sprintf("已安装或确认 %d 项内置技能", len(result.Summary.Skills)))
	return warnings
}

func supportsOfflineSkills(help []byte) bool {
	text := strings.ToLower(strings.Join(strings.Fields(string(help)), " "))
	for _, marker := range []string{"bundled skill registry locally", "needs no network, node, git or npx", "--all", "--json", "--dry-run"} {
		if !strings.Contains(text, marker) {
			return false
		}
	}
	return true
}

func runSkillCommand(parent context.Context, exe string, s *schema.State, run func(*exec.Cmd) error,
	timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := localCommand(ctx, exe, append([]string{"skills", "install"}, args...)...)
	cmd.Dir = s.InstallDir
	attachLocalProfile(cmd, s.InstallDir)
	var out limitedOutput
	cmd.Stdout = &out
	err := run(cmd)
	return out.Bytes(), err
}

func attachLocalProfile(cmd *exec.Cmd, installDir string) {
	// The CLI must see the local profile, but no inherited runtime, pairing,
	// API credentials or agent-specific overrides. It ships its own runtime.
	cmd.Env = append(cmd.Env, "NPM_CONFIG_OFFLINE=true")
	for _, name := range []string{
		"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME",
		"XDG_DATA_HOME", "XDG_CACHE_HOME", "TEMP", "TMP", "TMPDIR",
	} {
		if value := os.Getenv(name); value != "" {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	paths := append(systemPaths(), filepath.Join(installDir, "bin"))
	cmd.Env = append(cmd.Env, "PATH="+strings.Join(paths, string(os.PathListSeparator)))
}
