package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"orcabox/internal/bridge"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

type ServiceConfig struct {
	InstallDir   string   `json:"installDir"`
	Gateway      string   `json:"gateway"`
	APIKey       string   `json:"apiKey"`
	Model        *string  `json:"model,omitempty"`
	OnlyAgentIDs []string `json:"onlyAgentIds,omitempty"`
}

// Treat IDs as opaque data. Do not infer a vendor, strip a namespace or
// rewrite casing. The same value can reach a launch option and a CLI.
func ValidateModel(model string) error {
	invalid := errors.New("网关返回的模型名称无效，请重新获取并选择模型")
	if strings.TrimSpace(model) != model || strings.HasPrefix(model, "-") || strings.HasPrefix(model, "/") ||
		strings.Contains(model, "//") || strings.ContainsAny(model, "<>\"'\\`$;|&%!^") {
		return invalid
	}
	units := 0
	for _, r := range model {
		units += utf16.RuneLen(r)
		if units > bridge.MaxModelUnits || r == utf8.RuneError || !unicode.IsPrint(r) {
			return invalid
		}
	}
	return nil
}

// ValidateService checks the same address and credential syntax before
// saving locally, installing a bundle or testing a connection.
func ValidateService(gateway, key string) error {
	if len(gateway) > 4096 || !validGateway(gateway) || strings.ContainsAny(gateway, "# \t") {
		return errors.New("请填写有效的模型服务地址，不能包含账号、密钥或查询参数")
	}
	return bridge.ValidateKey(key)
}

// Never implicitly reuse a credential on another origin or proxy route.
// The check uses the same route normalization as both desktop and wrappers.
func serviceValues(old *schema.State, gateway, key string) (string, string, error) {
	gateway = strings.TrimSpace(gateway)
	if err := ValidateService(gateway, key); err != nil {
		return "", "", err
	}
	if old != nil {
		if gateway == "" {
			gateway = old.Gateway
		}
		if key == "" {
			saved, err := bridge.ReadServiceKey(old)
			if err != nil {
				return "", "", errors.New("无法读取原有密钥，请重新填写")
			}
			if saved != "" && bridge.GatewayURLs(gateway) != bridge.GatewayURLs(old.Gateway) {
				return "", "", errors.New("服务地址已更改，请重新填写此地址对应的密钥")
			}
			key = saved
		}
	}
	return gateway, key, nil
}

func prepareService(s, old *schema.State, key string) error {
	if s.Isolated {
		return nil
	}
	gateway, resolved, err := serviceValues(old, s.Gateway, key)
	if err != nil {
		return err
	}
	s.Gateway = gateway
	s.GatewaySync = ""
	s.AllAgentSettings = gateway != "" && resolved != ""
	if s.HasServiceTargets() && (gateway != "" || resolved != "") {
		s.GatewaySync = gatewayPending
	}
	if old != nil && key == "" && old.CredentialID != "" && bridge.GatewayURLs(old.Gateway) == bridge.GatewayURLs(gateway) {
		s.CredentialID = old.CredentialID
		return nil
	}
	return bridge.PrepareCredential(s, resolved)
}

func discardUnpublished(s, old *schema.State) {
	if s.CredentialID == "" || old != nil && s.CredentialID == old.CredentialID {
		return
	}
	// Recovery may still need the new key if restoring a failed commit
	// was interrupted. Leave both versions alone until recovery finishes.
	if _, err := os.Lstat(filepath.Join(s.InstallDir, journalName)); errors.Is(err, os.ErrNotExist) {
		bridge.DiscardCredential(s)
	}
}

// UpdateService changes only managed launchers and the local service
// reference. Use the same publication journal as a component update, but
// keep the original installation date and rollback chain intact.
func UpdateService(req ServiceConfig) error {
	if strings.TrimSpace(req.Gateway) == "" && req.APIKey == "" && req.Model == nil {
		return errors.New("请填写要更新的模型服务地址或密钥")
	}
	if req.Model != nil {
		if err := ValidateModel(*req.Model); err != nil {
			return err
		}
	}
	return updateService(context.Background(), req, false)
}

// RefreshServiceCatalog uses only the installed account. Hold the installation
// lock across the query and publication so a concurrent rotation cannot
// attach these results to a different credential.
func RefreshServiceCatalog(ctx context.Context, dir string) error {
	return RefreshSelectedCatalog(ctx, dir, nil)
}

func RefreshSelectedCatalog(ctx context.Context, dir string, only []string) error {
	return updateService(ctx, ServiceConfig{InstallDir: dir, OnlyAgentIDs: only}, true)
}

func updateService(ctx context.Context, req ServiceConfig, refresh bool) error {
	dir, err := cleanDir(req.InstallDir)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(filepath.Join(dir, stateName)); err != nil {
		return errors.New("请先在当前目录完成安装")
	}
	lock, err := acquire(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	old, err := readState(dir, dir)
	if err != nil || old == nil || old.Isolated {
		return errors.New("未找到可配置的 OrcaBox 安装")
	}
	next := *old
	limitServiceAgents(&next, req.OnlyAgentIDs)
	if refresh {
		if err := FetchSavedModels(ctx, &next); err != nil {
			return err
		}
	} else {
		gateway, key, err := serviceValues(old, req.Gateway, req.APIKey)
		if err != nil {
			return err
		}
		next.Gateway = gateway
		next.Model, next.Models, next.CatalogReady, err = ResolveServiceModels(old, gateway, key, req.Model)
		if !next.CatalogReady {
			next.ModelAPIs = nil
		}
		if err != nil {
			return err
		}
	}
	stage, err := os.MkdirTemp(dir, ".orcabox-prepare-")
	if err != nil {
		return err
	}
	defer discardStage(dir, stage)
	if err = prepareService(&next, old, req.APIKey); err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			discardUnpublished(&next, old)
		}
	}()
	// Service-only changes do not consume component rollback.
	t := transaction{Stage: filepath.Base(stage)}
	t.InstalledAt = time.Now().UTC()
	t.Backup = "backups/" + t.InstalledAt.Format(snapshotLayout)
	files, err := stageServiceFiles(stage, dir, &next)
	if err != nil {
		return err
	}
	if refresh || req.Model != nil && req.APIKey == "" && next.Gateway == old.Gateway {
		// Refreshes and model-only changes can be frequent. Do not
		// accumulate backup copies of unchanged launchers.
		// Always generate and compare the current build, so an outdated,
		// damaged or missing launcher is still repaired via the journal.
		files = slices.DeleteFunc(files, func(file change) bool {
			return file.Had && launcherMatches(stage, dir, file.Path)
		})
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(files) == 0 && old.CredentialID == next.CredentialID &&
			old.Model == next.Model && old.CatalogReady == next.CatalogReady && slices.Equal(old.Models, next.Models) && old.ModelAPIs.Equal(next.ModelAPIs) {
			return syncSavedService(&next, refresh || req.APIKey != "")
		}
	}
	t.Changes = append(files, change{stateName, true, true})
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
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = t.apply(dir, &next); err != nil {
		return err
	}
	published = true
	return syncSavedService(&next, refresh || req.APIKey != "")
}

func syncSavedService(next *schema.State, replace bool) error {
	if key, err := bridge.ReadServiceKey(next); err == nil {
		if replace {
			next.NativeConfig = bridge.InstallNativeConfig(next, key)
		} else {
			next.NativeConfig = bridge.ApplyNativeConfig(next, key)
		}
	} else {
		next.NativeConfig = nil
		next.GatewaySync = gatewayFailed
	}
	syncRunningOrca(next)
	return saveSyncState(next)
}

// An uncertain match means republish. Bound both reads by the size of
// the fresh staged file and reject replaced or linked destinations.
func launcherMatches(stage, dir, rel string) bool {
	target, err := localPath(dir, rel)
	if err != nil {
		return false
	}
	src, err := os.Open(filepath.Join(stage, filepath.FromSlash(rel)))
	if err != nil {
		return false
	}
	defer src.Close()
	want, err := src.Stat()
	if err != nil || !want.Mode().IsRegular() {
		return false
	}
	before, err := os.Lstat(target)
	if err != nil || before.Mode() != want.Mode() || before.Size() != want.Size() {
		return false
	}
	dst, err := os.Open(target)
	if err != nil {
		return false
	}
	defer dst.Close()
	have, err := dst.Stat()
	if err != nil || !os.SameFile(have, before) || !localfs.SingleLink(dst) {
		return false
	}
	var a, b [32 << 10]byte
	for left := want.Size(); left > 0; {
		n := min(left, int64(len(a)))
		if _, err := io.ReadFull(src, a[:n]); err != nil {
			return false
		}
		if _, err := io.ReadFull(dst, b[:n]); err != nil || !bytes.Equal(a[:n], b[:n]) {
			return false
		}
		left -= n
	}
	after, err := os.Lstat(target)
	return err == nil && after.Size() == want.Size() && after.Mode() == want.Mode() &&
		after.ModTime().Equal(have.ModTime()) && os.SameFile(have, after)
}

// Prepare state and just the generated files in bin, preserving personal
// commands both on a service-only update and during component rollback.
func stageServiceFiles(stage, dst string, next *schema.State) ([]change, error) {
	if err := writeLaunchers(stage, next); err != nil {
		return nil, errors.New("未能创建启动程序，原配置已保留")
	}
	if err := localfs.AtomicJSON(filepath.Join(stage, stateName), next); err != nil {
		return nil, errors.New("保存新配置失败，原配置已保留")
	}
	entries, err := os.ReadDir(filepath.Join(stage, "bin"))
	if err != nil {
		return nil, err
	}
	var files []change
	for _, entry := range entries {
		name := "bin/" + entry.Name()
		target, err := localPath(dst, name)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(target)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err == nil && !info.Mode().IsRegular() {
			return nil, errors.New("启动程序与已有目录重名，原配置已保留")
		}
		files = append(files, change{name, err == nil, true})
	}
	return files, nil
}

// A component snapshot can predate a credential rotation. Keep the current
// route, key reference and sync status together, without contacting Orca.
func (t *transaction) retainService(dir string, old, current *schema.State) error {
	old.NativeConfig = current.NativeConfig
	old.AllAgentSettings = current.AllAgentSettings
	old.OrcaModel = current.OrcaModel
	different := !slices.Equal(old.ServiceAgentIDs, current.ServiceAgentIDs)
	if !different && old.Gateway == current.Gateway && old.Model == current.Model && old.CatalogReady == current.CatalogReady && slices.Equal(old.Models, current.Models) && old.ModelAPIs.Equal(current.ModelAPIs) &&
		old.CredentialID == current.CredentialID && old.GatewaySync == current.GatewaySync {
		return nil
	}
	old.Model = current.Model
	old.CatalogReady = current.CatalogReady
	old.Models = slices.Clone(current.Models)
	old.ModelAPIs = current.ModelAPIs
	old.Gateway, old.CredentialID, old.GatewaySync = current.Gateway, current.CredentialID, current.GatewaySync
	if different {
		resetAgentReport(old)
		if old.Gateway != "" || old.GatewaySync != "" {
			old.GatewaySync = gatewayPending
		}
	}
	if !old.HasServiceTargets() {
		old.GatewaySync = ""
	}
	saved, err := localPath(dir, t.Backup)
	if err != nil {
		return err
	}
	files, err := stageServiceFiles(filepath.Join(dir, t.Stage, "service"), saved, old)
	if err != nil {
		return err
	}
	if slices.Contains(t.Changes, change{"bin", true, true}) {
		t.Refresh = files
	} else {
		// A partial update journal lists individual scripts. Restore only
		// those, leaving even locked or manually changed siblings in place.
		t.Restage = map[string]bool{stateName: true}
		for _, f := range files {
			if f.Had && slices.Contains(t.Changes, f) {
				t.Restage[f.Path] = true
			}
		}
	}
	return t.validate()
}

type ServiceCheck struct {
	Message string   `json:"message"`
	Models  []string `json:"models"`
}

func CheckService(ctx context.Context, req ServiceConfig) (string, error) {
	result, err := CheckServiceModels(ctx, req)
	if err != nil {
		return "", err
	}
	return result.Message, nil
}

// Only an explicit connection test or catalog refresh calls the gateway. Do not follow
// redirects, send chat requests, or return arbitrary service response text.
func CheckServiceModels(ctx context.Context, req ServiceConfig) (*ServiceCheck, error) {
	var current *schema.State
	if req.InstallDir != "" {
		s, err := Detect(req.InstallDir)
		if err != nil || s == nil || s.Isolated {
			return nil, errors.New("未找到原有安装，请填写服务地址和密钥")
		}
		current = s
	}
	gateway, key, err := serviceValues(current, req.Gateway, req.APIKey)
	if err != nil {
		return nil, err
	}
	if gateway == "" || key == "" {
		return nil, errors.New("请填写模型服务地址和密钥后测试")
	}
	models, err := queryCatalog(ctx, bridge.GatewayURLs(gateway).OpenAI+"/models", key)
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, errors.New("已连接，但模型列表为空或没有可用的对话模型，请检查密钥的模型权限")
	}
	result := &ServiceCheck{Models: models}
	result.Message = fmt.Sprintf("连接成功，网关返回 %d 个模型。此测试只查询模型列表。", len(models))
	if req.Model != nil && *req.Model != "" && !slices.Contains(models, *req.Model) {
		result.Message = "连接成功，当前模型不在返回的列表里，请检查模型选择。"
	}
	return result, nil
}
