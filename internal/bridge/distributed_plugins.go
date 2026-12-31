package bridge

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"orcabox/internal/extensions"
	"orcabox/internal/schema"
)

// Keep a team plugin separate from the MCP bundle. In particular, the MCP
// bundle's grant cannot be used to grant access to arbitrary local code.
func teamPluginCLI(ctx context.Context, exe string, s *schema.State) cli {
	cmd := localCommand(ctx, exe)
	attachLocalProfile(cmd, s.InstallDir)
	return pluginCLI(ctx, exe, s, cmd.Env)
}

func describeGrants(g pluginGrants) []string {
	profile := map[string]string{
		"data":           "只提供主题、语法或其他静态内容",
		"declarative":    "可在工作台中添加命令、快捷键或工具",
		"sandboxed-ui":   "可在隔离界面中显示面板或编辑器",
		"trusted-worker": "会以当前用户权限在本机运行代码，可访问本机数据",
	}
	out := []string{profile[g.Execution]}
	for _, raw := range g.Capabilities {
		var item struct{ Kind, Description string }
		if json.Unmarshal(raw, &item) != nil || item.Kind == "" {
			return nil
		}
		out = append(out, item.Kind+" · "+item.Description)
	}
	for _, item := range g.Contributions {
		out = append(out, item.Kind+" · "+item.Name)
	}
	for _, item := range g.Replacements {
		out = append(out, "替换 "+item.Action+" · "+item.Command)
	}
	return out
}

func grantHash(g pluginGrants) string {
	data, err := json.Marshal(g)
	if err != nil {
		return ""
	}
	return extensions.Digest(data)
}

func listedPlugin(run cli, key string) (*pluginRecord, error) {
	r, err := run("plugin", "list")
	if err != nil && r.Error.Code == "runtime_unavailable" {
		if _, openErr := run("open"); openErr == nil {
			r, err = run("plugin", "list")
		}
	}
	if err != nil || !r.OK || r.Result.Plugins == nil {
		return nil, errOrcaNotReady
	}
	for _, p := range r.Result.Plugins {
		if p.PluginKey == key {
			return &p, nil
		}
	}
	return nil, nil
}

func samePluginSource(record *pluginRecord, dir string) bool {
	if record == nil || record.IsDev || record.Source.Kind != "local-path" || !filepath.IsAbs(record.Source.Reference) {
		return false
	}
	from, to := filepath.Clean(record.Source.Reference), filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(from, to)
	}
	return from == to
}

func pluginReady(record *pluginRecord, status schema.PluginStatus) bool {
	return record != nil && record.Version == status.Version && record.Source.ContentHash == status.ContentHash &&
		!record.NeedsReconsent && (record.Status == "running" || record.Status == "idle" || record.Status == "restarting")
}

func pluginIssue(status schema.PluginStatus, state, message string) schema.PluginStatus {
	status.State, status.Note = state, message
	return status
}

func integratePlugin(run cli, s *schema.State, item schema.Extra, consent *schema.PluginStatus) schema.PluginStatus {
	status := schema.PluginStatus{ID: item.ID, Name: item.Name}
	dir := filepath.Join(s.InstallDir, filepath.FromSlash(item.Target))
	if item.Kind != "plugin" || chatFolder(dir, false) != nil || extensions.ValidateLocal(item, dir) != nil {
		return pluginIssue(status, "failed", "找不到有效的插件目录，请重新安装扩展包")
	}
	inspect, err := run("plugin", "inspect", dir)
	result := inspect.Result
	plugin := result.Plugin
	hash, hashErr := hex.DecodeString(result.ContentHash)
	_, id, ok := strings.Cut(plugin.PluginKey, ".")
	if err != nil || !inspect.OK || !result.Valid || !ok || "plugin-"+id != item.ID || plugin.PluginKey == pluginKey ||
		plugin.Version == "" || hashErr != nil || len(hash) != 32 || result.FileCount < 1 {
		return pluginIssue(status, "failed", "Orca 未通过插件检查，请核对插件文件和工作台版本")
	}
	status.Key, status.Version, status.ContentHash = plugin.PluginKey, plugin.Version, result.ContentHash
	status.Access = describeGrants(plugin.Grants)
	status.Approval = grantHash(plugin.Grants)
	if len(status.Access) == 0 || status.Access[0] == "" || status.Approval == "" {
		return pluginIssue(status, "failed", "无法确认插件权限，请检查 Orca 版本")
	}
	needs := plugin.NeedsApproval || plugin.Grants.Execution != "data" || len(plugin.Grants.Capabilities) > 0 || len(plugin.Grants.Replacements) > 0
	approved := consent != nil && consent.ID == status.ID && consent.Key == status.Key && consent.Version == status.Version &&
		consent.ContentHash == status.ContentHash && consent.Approval == status.Approval && slices.Equal(consent.Access, status.Access)
	if needs && !approved {
		if previous := pluginStatus(s, item.ID); previous != nil && previous.State == "installed" && previous.ContentHash == status.ContentHash {
			if live, err := listedPlugin(run, status.Key); err == nil && samePluginSource(live, dir) && pluginReady(live, status) {
				return pluginIssue(status, "installed", "")
			}
		}
		return pluginIssue(status, "approval", "请核对插件权限，仅允许信任的插件")
	}
	before, err := listedPlugin(run, status.Key)
	if err != nil {
		return pluginIssue(status, "failed", "请打开 Orca，确认插件功能已开启后再试")
	}
	if before != nil {
		if !samePluginSource(before, dir) {
			return pluginIssue(status, "kept", "Orca 已有其他来源的同名插件，保留原插件")
		}
		if before.Status == "disabled" {
			return pluginIssue(status, "kept", "该插件已在 Orca 中停用，保留停用状态")
		}
		if pluginReady(before, status) {
			return pluginIssue(status, "installed", "")
		}
	}
	installed, err := run("plugin", "install", dir)
	if err != nil && installed.Error.Code == "approval_required" {
		a := installed.Error.Data
		token := a.ApprovalFingerprint
		_, parseErr := hex.DecodeString(strings.TrimPrefix(token, "ap1-"))
		if !approved || a.Action != "install" || a.IsDev || a.PluginKey != status.Key || a.Version != status.Version ||
			a.ContentIdentity != status.ContentHash || grantHash(a.Grants) != status.Approval || !strings.HasPrefix(token, "ap1-") ||
			len(token) != 36 || parseErr != nil {
			return pluginIssue(status, "approval", "内容或权限待确认，尚未授权")
		}
		installed, err = run("plugin", "install", dir, "--approve", token)
	}
	if err != nil || !installed.OK || installed.Result.PluginKey != status.Key || installed.Result.ContentHash != status.ContentHash ||
		installed.Result.Version != status.Version {
		return pluginIssue(status, "failed", "请检查 Orca 的插件开关、版本和权限后再试")
	}
	after, err := listedPlugin(run, status.Key)
	if err != nil || !samePluginSource(after, dir) || !pluginReady(after, status) {
		return pluginIssue(status, "failed", "请在 Orca 的插件设置中检查启用状态")
	}
	return pluginIssue(status, "installed", "")
}

func pluginStatus(s *schema.State, id string) *schema.PluginStatus {
	if s != nil {
		for i := range s.Plugins {
			if s.Plugins[i].ID == id {
				return &s.Plugins[i]
			}
		}
	}
	return nil
}

// The button sends the displayed item's ID and digest, never a path or
// approval fingerprint. Re-inspect on the verified local host before use.
func ConfirmPlugin(ctx context.Context, exe string, s *schema.State, id, digest string, allow bool) error {
	record := pluginStatus(s, id)
	if s.Isolated || record == nil || record.ContentHash != digest || (allow && record.State != "approval") {
		return errors.New("插件状态已变化，请刷新后重新检查")
	}
	for _, item := range s.Extensions {
		if item.Kind == "plugin" && item.ID == id {
			var consent *schema.PluginStatus
			if allow {
				consent = record
			}
			*record = integratePlugin(teamPluginCLI(ctx, exe, s), s, item, consent)
			return nil
		}
	}
	return errors.New("未找到已部署的插件")
}

// Rollback never uninstalls a plugin (that deletes the user's data).
// Disable only a new, unchanged plugin from this exact deployment.
func syncPlugins(run cli, s, old *schema.State) []string {
	var warnings []string
	var statuses []schema.PluginStatus
	for _, item := range s.Extensions {
		if item.Kind != "plugin" {
			continue
		}
		status := schema.PluginStatus{ID: item.ID, Name: item.Name}
		if run == nil {
			status = pluginIssue(status, "failed", "未找到 Orca 命令行，请检查工作台后再试")
		} else {
			status = integratePlugin(run, s, item, nil)
		}
		statuses = append(statuses, status)
	}
	s.Plugins = statuses
	if old == nil {
		return warnings
	}
	for _, x := range old.Extensions {
		if x.Kind != "plugin" || pluginStatus(s, x.ID) != nil {
			continue
		}
		record := pluginStatus(old, x.ID)
		if record == nil || record.State != "installed" {
			continue
		}
		failed := "请在 Orca 中核对插件「" + x.Name + "」的启用状态，已保留插件数据"
		if run == nil {
			warnings = append(warnings, failed)
			continue
		}
		live, err := listedPlugin(run, record.Key)
		if err == nil && (live == nil || live.Status == "disabled") {
			continue
		}
		dir := filepath.Join(old.InstallDir, filepath.FromSlash(x.Target))
		if err != nil || !samePluginSource(live, dir) || !pluginReady(live, *record) {
			warnings = append(warnings, failed)
			continue
		}
		reply, err := run("plugin", "disable", record.Key)
		if err != nil || !reply.OK {
			warnings = append(warnings, failed)
		}
	}
	return warnings
}

func SyncPlugins(ctx context.Context, exe string, s, old *schema.State) []string {
	if s.Isolated {
		return nil
	}
	if exe == "" {
		return syncPlugins(nil, s, old)
	}
	return syncPlugins(teamPluginCLI(ctx, exe, s), s, old)
}
