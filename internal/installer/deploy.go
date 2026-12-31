package installer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"orcabox/internal/bridge"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

func reporter(p schema.Progress) schema.Progress {
	if p == nil {
		return func(int, string, string) {}
	}
	return p
}

// Install accepts either a full bundle or a delta for an existing installation.
// The isolated path exercises the very same extraction, merge, launcher and
// snapshot logic, without starting programs or changing user configuration.
func Install(ctx context.Context, req schema.InstallRequest, progress schema.Progress) error {
	return InstallWithRetry(ctx, req, progress, nil)
}

// InstallWithRetry can pause at desktop checks. The same invocation owns the
// archive, private staging directory and installation lock until completion.
func InstallWithRetry(ctx context.Context, req schema.InstallRequest, progress schema.Progress, retry schema.RetryPrompt) error {
	requestedAt := time.Now()
	if err := ctx.Err(); err != nil {
		return err
	}
	if req.StopOrcaBackground && (!req.UpgradeOrca || !req.CloseOrca || req.Isolated) {
		return errors.New("仅在确认退出并更新本机 Orca 时可以结束后台进程")
	}
	progress = reporter(progress)
	progress(2, "正在检查离线包", "")
	dir, err := cleanDir(req.InstallDir)
	if err != nil {
		return err
	}
	req.InstallDir = dir
	req.Gateway = strings.TrimSpace(req.Gateway)
	if err = ValidateService(req.Gateway, req.APIKey); err != nil {
		return err
	}
	if req.Model != nil {
		if err := ValidateModel(*req.Model); err != nil {
			return err
		}
	}
	b, err := openBundle(req.ZipPath)
	if err != nil {
		return err
	}
	defer b.Close()
	pause := upgradePause{prompt: retry, zip: req.ZipPath, source: b.source}
	if (req.BackupOrcaData || req.CloseOrca) && !req.UpgradeOrca {
		return errors.New("仅在升级本机 Orca 时可以选择退出或额外备份")
	}
	var current *schema.RegisteredOrca
	if req.UseInstalledOrca || req.UpgradeOrca {
		if req.Isolated {
			return errors.New("隔离安装不支持更新本机 Orca")
		}
		current, err = RegisteredOrca(dir, b.manifest.Orca)
		if err != nil {
			return err
		}
		if current == nil {
			return errors.New("未找到原有 Orca，请重新检查离线包")
		}
		if req.UpgradeOrca && !current.UpgradeAvailable {
			return errors.New("未检测到可升级的本机 Orca，请重新选择离线包")
		}
		if req.UpgradeOrca && !req.CloseOrca {
			if err := pause.check(ctx, func() error { return waitRegisteredIdle(ctx, dir, current.Version) }); err != nil {
				return err
			}
		}
	}
	lock, err := acquire(dir)
	if err != nil {
		return fmt.Errorf("无法使用这个安装目录：%w", err)
	}
	defer lock.Close()
	old, err := readState(dir, dir)
	if err != nil {
		return err
	}
	if old == nil {
		if b.manifest.PackType != "full" && !(current != nil && b.manifest.PackType == "update-agents") {
			return errors.New("请先使用完整离线包安装，再使用更新包")
		}
		if err = requireEmpty(dir); err != nil {
			return err
		}
	} else if old.Isolated != req.Isolated {
		return errors.New("不能混用测试目录和正式安装目录")
	}
	if err := resolveInstallModels(&req, old); err != nil {
		return err
	}
	skipSetup := current != nil && !req.UpgradeOrca
	if required := b.stagingSize(skipSetup); required > 0 {
		if free, err := availableBytes(dir); err == nil && free < required {
			return fmt.Errorf("组件所在磁盘空间不足，至少需要 %.1f MiB，当前可用 %.1f MiB", float64(required)/(1<<20), float64(free)/(1<<20))
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".orcabox-prepare-")
	if err != nil {
		return err
	}
	defer discardStage(dir, stage)
	if err = b.extract(ctx, stage, skipSetup, progress); err != nil {
		return err
	}
	progress(56, "正在合并团队与个人扩展", "")
	d := plan(stage, req, b.manifest, old)
	d.closeOrca = req.CloseOrca
	if req.StopOrcaBackground && current != nil && current.Running {
		d.stopOrcaBefore = requestedAt
	}
	if current != nil {
		d.state.ReusedOrcaVersion = current.Version
	}
	if err = d.addLocal(ctx, req.Builtins, false); err != nil {
		return err
	}
	if err = d.addLocal(ctx, req.Extras, true); err != nil {
		return err
	}
	if err = d.checkFiles(); err != nil {
		return err
	}
	progress(61, "正在配置助手与工作台", "")
	if err = prepareService(&d.state, old, req.APIKey); err != nil {
		return err
	}
	// An extension-only update must not reapply a service configuration
	// the user has since adjusted in Orca's own settings.
	if old != nil && req.Gateway == "" && req.APIKey == "" && old.Model == d.state.Model &&
		old.CatalogReady == d.state.CatalogReady && slices.Equal(old.Models, d.state.Models) && old.ModelAPIs.Equal(d.state.ModelAPIs) && b.manifest.PackType == "update-ext" {
		d.state.GatewaySync = old.GatewaySync
		d.state.AllAgentSettings = old.AllAgentSettings
	}
	published := false
	defer func() {
		if !published {
			discardUnpublished(&d.state, old)
		}
	}()
	if err = d.stageLaunchers(); err != nil {
		return fmt.Errorf("创建助手启动程序失败：%w", err)
	}
	if err = bridge.WritePlugin(stage, &d.state); err != nil {
		return fmt.Errorf("保存工作台插件失败：%w", err)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = prepareDesktop(ctx, d, old); err != nil {
		return err
	}
	if current != nil && d.state.ReusedOrcaVersion != current.Version {
		return errors.New("本机 Orca 在准备期间发生变化，请重新检查后再试")
	}
	if req.UpgradeOrca {
		defer d.releaseSetup()
		if err := pause.prepare(ctx, d, func() error {
			return prepareRegisteredUpgrade(ctx, d, progress)
		}); err != nil {
			return err
		}
	}
	if old != nil {
		progress(67, "正在准备组件更新", "保留已有配置，只切换包内的组件")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// Cancellation is accepted up to publication. Once we start renaming,
	// always finish or restore the transaction before returning.
	if d.upgrade == nil {
		if err = schema.BeginCommit(ctx); err != nil {
			return err
		}
		progress(71, "正在安装助手和扩展", "")
	}
	if err = d.publish(progress); err != nil {
		return err
	}
	d.releaseSetup()
	published = true
	if err = integrate(&d.state, old, req, progress); err != nil {
		return err
	}
	progress(99, "已完成离线部署", "")
	return nil
}

func discardStage(dir, stage string) {
	// Preserve staged files if recovery itself failed. An interrupted rename
	// can then be reversed on the next invocation under the same file lock.
	if _, err := os.Lstat(filepath.Join(dir, journalName)); errors.Is(err, fs.ErrNotExist) {
		os.RemoveAll(stage)
	}
}

func integrate(s, old *schema.State, req schema.InstallRequest, progress schema.Progress) error {
	if s.Isolated {
		return nil
	}
	s.Warnings = nil
	if s.ReusedOrcaVersion != "" {
		progress(76, "正在配置本机工作台", "本机 Orca "+s.ReusedOrcaVersion)
	}
	key, err := bridge.ReadServiceKey(s)
	if err != nil {
		key = ""
		s.Warnings = append(s.Warnings, "无法读取本机密钥，请重新配置")
	}
	installing := req.InstallDir != "" // rollback keeps current desktop preferences
	if installing && (req.PreferChat == nil || *req.PreferChat) {
		progress(77, "正在设置图形聊天", "")
		if err := bridge.ConfigureChatDefault(); err != nil {
			s.Warnings = append(s.Warnings, "无法安全修改 Orca 聊天偏好，已保留原设置。可在工作台的「智能体」设置中选择「聊天」")
		} else {
			s.ChatDefaultConfigured = true
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		step := "正在同步团队扩展"
		if !installing {
			step = "正在恢复团队扩展"
		}
		progress(79, step, "")
		s.Warnings = append(s.Warnings, bridge.SyncTeamFiles(home, s, old, !installing)...)
		if installing {
			for _, kind := range slices.Sorted(maps.Keys(s.DocumentSync)) {
				r := s.DocumentSync[kind]
				progress(79, step, fmt.Sprintf("%s已同步到 %d 个文件，备份 %d 个，未完成 %d 个", schema.DocumentTitle(kind), r.Files, r.Backups, r.Failed))
			}
		}
	} else if len(s.Skills)+len(s.Extensions) > 0 {
		s.Warnings = append(s.Warnings, "找不到用户目录，暂时无法共享技能及团队扩展")
	}
	if len(s.Agents) > 0 {
		if err := bridge.AddPath(s.InstallDir); err != nil {
			s.Warnings = append(s.Warnings, "未能自动设置助手命令路径，请从安装器打开工作台")
		}
	}
	if installing && (req.InstallOrcaTools == nil || *req.InstallOrcaTools) {
		cli, err := selectDesktop(s, desktopCLI)
		if err != nil {
			s.Warnings = append(s.Warnings, "找不到 Orca CLI，未能配置内置技能")
		} else {
			s.Warnings = append(s.Warnings, bridge.InstallOrcaTools(context.Background(), cli, s, progress)...)
		}
	}
	if len(s.MCPs) > 0 || old != nil && len(old.MCPs) > 0 {
		progress(84, "正在连接工作台扩展", "")
		cli, err := selectDesktop(s, desktopCLI)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			err = bridge.Register(ctx, cli, s, key)
			cancel()
		}
		if err != nil {
			s.Warnings = append(s.Warnings, err.Error())
		}
	}
	if slices.ContainsFunc(s.Extensions, func(e schema.Extra) bool { return e.Kind == "plugin" }) || old != nil && len(old.Plugins) > 0 {
		progress(88, "正在检查 Orca 插件", "通过本机 Orca 核对插件和所需权限")
		cli, _ := selectDesktop(s, desktopCLI)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		s.Warnings = append(s.Warnings, bridge.SyncPlugins(ctx, cli, s, old)...)
		cancel()
		for _, plugin := range s.Plugins {
			msg := plugin.Note
			if plugin.State == "installed" {
				msg = "已安装"
			}
			progress(89, "正在接入 Orca 插件", plugin.Name+" · "+msg)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	check := *s
	if s.PackType == "update-ext" {
		check.ServiceAgentIDs = []string{}
	}
	s.Warnings = append(s.Warnings, bridge.Verify(ctx, &check, func(line string) { progress(92, "正在检查助手和扩展", line) })...)
	if installing && s.HasServiceTargets() && s.Gateway != "" && key != "" &&
		(old == nil || len(req.Gateway) > 0 || req.APIKey != "" || old.Model != s.Model ||
			old.CatalogReady != s.CatalogReady || !slices.Equal(old.Models, s.Models) || !old.ModelAPIs.Equal(s.ModelAPIs) || s.PackType != "update-ext") {
		progress(94, "正在设置助手的模型服务", "正在为 Orca 的所有助手配置服务，修改前备份原文件")
		s.NativeConfig = bridge.InstallNativeConfig(s, key)
		if n := s.NativeConfig; n != nil && len(n.Failed) > 0 {
			progress(94, "部分助手配置未写入", "可在服务配置中点“获取模型”重试。未完成的助手："+strings.Join(n.Failed, "、"))
		}
	}
	if installing && s.GatewaySync == gatewayPending {
		progress(95, "正在同步 Orca 智能体设置", "")
		syncRunningOrca(s)
		switch s.GatewaySync {
		case gatewaySynced:
			progress(96, "已同步到本机 Orca", "网关设置已写入智能体启动环境，新建会话时使用")
		case gatewayPending:
			progress(96, "已保存服务配置", "从安装器打开 Orca 时将自动同步智能体启动设置")
		case gatewayFailed:
			progress(96, "已保存服务配置", "未能完成 Orca 设置同步，请从安装器重新打开 Orca 后重试")
		}
	}
	for _, w := range s.Warnings {
		progress(98, "请留意以下安装提示", w)
	}
	if err := localfs.AtomicJSON(filepath.Join(s.InstallDir, stateName), s); err != nil {
		return errors.New("组件已部署，保存最终检查记录失败，请检查安装目录权限")
	}
	return nil
}

func Rollback(ctx context.Context, dir string, isolated bool, progress schema.Progress) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	progress = reporter(progress)
	progress(5, "正在查找最近备份", "")
	dir, err := cleanDir(dir)
	if err != nil {
		return err
	}
	if _, err = os.Stat(dir); err != nil {
		return errors.New("找不到原安装目录")
	}
	lock, err := acquire(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	current, err := readState(dir, dir)
	if err != nil {
		return err
	}
	if current == nil || !current.CanRollback {
		return errors.New("此安装没有可用的备份")
	}
	if current.Isolated != isolated {
		return errors.New("不能混用测试目录和正式安装目录")
	}
	rel, snap, err := findSnapshot(dir, current)
	if err != nil {
		return err
	}
	saved := filepath.Join(dir, filepath.FromSlash(rel))
	old, err := readState(saved, dir)
	if err != nil || old == nil || old.Isolated != isolated {
		return errors.New("备份中的安装记录无效，已取消回滚")
	}
	stage, err := os.MkdirTemp(dir, ".orcabox-prepare-")
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			discardStage(dir, stage)
		}
	}()
	t := transaction{snapshot: snap, Stage: filepath.Base(stage), Backup: rel, Rollback: true}
	if err = t.validate(); err != nil {
		return err
	}
	if err = refreshDesktop(old, slices.ContainsFunc(t.Changes, func(c change) bool { return c.Path == "orca" })); err != nil {
		return err
	}
	// Preserve personal settings independently of the component versions.
	old.OrcaBackupDir, old.OrcaUpgradedFrom = current.OrcaBackupDir, current.OrcaUpgradedFrom
	old.ChatDefaultConfigured = current.ChatDefaultConfigured
	if err = t.retainService(dir, old, current); err != nil {
		return err
	}
	progress(34, "正在检查备份文件", "")
	for _, move := range t.moves() {
		name, err := localPath(dir, move.from)
		if err == nil {
			_, err = os.Lstat(name)
		}
		if err != nil {
			return errors.New("备份或已安装的组件不完整，已取消回滚")
		}
	}
	if err = schema.BeginCommit(ctx); err != nil {
		return err
	}
	progress(60, "正在恢复原有组件", "")
	if err = t.commit(dir, old, nil, progress); err != nil {
		return err
	}
	committed = true
	// Keep the reverted files for manual recovery, including personal items
	// added between updates. The restored state points to its own predecessor.
	if err = os.Rename(stage, filepath.Join(saved, "reverted")); err != nil {
		progress(73, "已恢复原有版本", "撤回的文件仍保留在 "+stage)
	}
	// External desktop updates and personal settings are independent of
	// component rollback. Never reapply an upgrade or reconfigure skills here.
	if err = integrate(old, current, schema.InstallRequest{}, progress); err != nil {
		return err
	}
	progress(99, "已恢复原有版本", "")
	return nil
}
