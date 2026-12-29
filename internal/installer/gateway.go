package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"orcabox/internal/bridge"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

type ServiceConfig struct {
	InstallDir string `json:"installDir"`
	Gateway    string `json:"gateway"`
	APIKey     string `json:"apiKey"`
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
	if len(s.Agents) > 0 && (gateway != "" || resolved != "") {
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
	if strings.TrimSpace(req.Gateway) == "" && req.APIKey == "" {
		return errors.New("请填写要更新的模型服务地址或密钥")
	}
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
	stage, err := os.MkdirTemp(dir, ".orcabox-prepare-")
	if err != nil {
		return err
	}
	defer discardStage(dir, stage)
	next := *old
	next.Gateway = req.Gateway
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
	if err = t.apply(dir, &next); err != nil {
		return err
	}
	published = true
	syncRunningOrca(&next)
	if next.GatewaySync != gatewayPending && next.GatewaySync != "" {
		return saveSyncState(&next)
	}
	return nil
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
	if old.Isolated || old.Gateway == current.Gateway && old.CredentialID == current.CredentialID && old.GatewaySync == current.GatewaySync {
		return nil
	}
	old.Gateway, old.CredentialID, old.GatewaySync = current.Gateway, current.CredentialID, current.GatewaySync
	if len(old.Agents) == 0 {
		old.GatewaySync = ""
	}
	saved, err := localPath(dir, t.Backup)
	if err != nil {
		return err
	}
	t.Refresh, err = stageServiceFiles(filepath.Join(dir, t.Stage, "service"), saved, old)
	if err != nil {
		return err
	}
	return t.validate()
}

// CheckService is called solely by the explicit connection test. No
// redirects, chat requests, service response text or credential logging.
func CheckService(ctx context.Context, req ServiceConfig) (string, error) {
	var current *schema.State
	if req.InstallDir != "" {
		s, err := Detect(req.InstallDir)
		if err != nil || s == nil || s.Isolated {
			return "", errors.New("未找到原有安装，请填写服务地址和密钥")
		}
		current = s
	}
	gateway, key, err := serviceValues(current, req.Gateway, req.APIKey)
	if err != nil {
		return "", err
	}
	if gateway == "" || key == "" {
		return "", errors.New("请填写模型服务地址和密钥后测试")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	url := bridge.GatewayURLs(gateway).OpenAI + "/models"
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", errors.New("模型服务地址无效")
	}
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("Accept", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return "", errors.New("连接已取消或超时，请检查内网和服务地址")
		}
		return "", errors.New("无法连接网关，请检查服务地址、网络和 HTTPS 证书")
	}
	defer resp.Body.Close()
	code := resp.StatusCode
	switch {
	case code == 401 || code == 403:
		return "", fmt.Errorf("网关拒绝了密钥（HTTP %d），请检查密钥和访问权限", code)
	case code == 404 || code == 405:
		return "", fmt.Errorf("网关未提供模型列表（HTTP %d），请检查服务地址和接口前缀", code)
	case code >= 300 && code < 400:
		return "", errors.New("网关返回了重定向，已停止发送密钥，请填写最终服务地址")
	case code < 200 || code >= 300:
		return "", fmt.Errorf("请求模型列表失败（HTTP %d），请检查网关状态", code)
	}
	var models struct {
		Data []json.RawMessage `json:"data"`
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil || json.Unmarshal(data, &models) != nil || models.Data == nil {
		return "", errors.New("已连接，但没有收到有效模型列表，请检查 API 地址与接口格式")
	}
	if len(models.Data) == 0 {
		return "", errors.New("已连接，但模型列表为空，请检查密钥的模型权限")
	}
	return fmt.Sprintf("连接成功，网关返回 %d 个模型。此测试只查询模型列表。", len(models.Data)), nil
}
