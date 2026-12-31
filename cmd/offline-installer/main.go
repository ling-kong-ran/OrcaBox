package main

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"orcabox/internal/bridge"
	"orcabox/internal/installer"
	"orcabox/internal/schema"
	"orcabox/internal/server"
	"orcabox/internal/store"
	"orcabox/internal/sysui"
)

var Version = "dev"

func main() {
	if exe, err := os.Executable(); err == nil && strings.EqualFold(filepath.Base(exe), installer.LauncherName()) && strings.EqualFold(filepath.Base(filepath.Dir(exe)), "bin") {
		// The persistent launcher takes no external directory, URL, command
		// line arguments or browser input. Settings are loaded afresh on launch.
		if len(os.Args) != 1 {
			sysui.ShowError("请直接打开 OrcaBox-Start，无需添加启动参数")
			os.Exit(1)
		}
		dir := filepath.Dir(filepath.Dir(exe))
		err = installer.Launch(dir)
		if errors.Is(err, installer.ErrRestartRequired) {
			if !sysui.ConfirmRestart() {
				return
			}
			err = installer.LaunchDesktop(context.Background(), dir, installer.LaunchOptions{
				Restart: true, StopOrcaBackground: runtime.GOOS == "windows",
			})
		}
		if err != nil {
			sysui.ShowError(err.Error())
			os.Exit(1)
		}
		return
	}
	server.Main(schema.Offline, Version, register)
}

// Never choose silently between multiple bundles beside the executable.
func adjacent(dir string) string {
	list, _ := os.ReadDir(dir)
	var selected string
	for _, e := range list {
		name := strings.ToLower(e.Name())
		if !e.Type().IsRegular() || !strings.HasSuffix(name, ".zip") || !strings.HasPrefix(e.Name(), "OrcaBox-") {
			continue
		}
		// An exported application ZIP carries a preset, not a bundle manifest.
		if strings.HasPrefix(name, "orcabox-installer-user") || strings.HasPrefix(name, "orcabox-packer-user") {
			continue
		}
		if selected != "" {
			return ""
		}
		selected = filepath.Join(dir, e.Name())
	}
	return selected
}

func detect(dir string, current bool) (*schema.State, error) {
	s, err := installer.Detect(dir)
	if s != nil {
		s.Files = nil
		s.HasAPIKey = false
		s.HasLauncher = false
		if current && !s.Isolated {
			s.OrcaRunning = installer.DesktopRunning(s)
			key, keyErr := bridge.ReadServiceKey(s)
			s.HasAPIKey = keyErr == nil && key != ""
			if (!s.HasAPIKey && s.CatalogReady) || installer.ValidateServiceModels(s.Model, s.Models, s.CatalogReady, key) != nil {
				s.Models, s.Model, s.CatalogReady = nil, "", false
			}
			if s.GatewaySync == "" && s.HasServiceTargets() && (s.Gateway != "" || s.HasAPIKey) {
				s.GatewaySync = "pending"
			}
			fi, err := os.Lstat(filepath.Join(s.InstallDir, "bin", installer.LauncherName()))
			s.HasLauncher = err == nil && fi.Mode().IsRegular()
		} else {
			s.Models, s.Model, s.CatalogReady = nil, "", false
		}
		s.CredentialID = ""
		s.ModelAPIs = nil
		s.OrcaModel = ""
		s.ExtensionFiles = nil
		for i := range s.Plugins {
			s.Plugins[i].Approval = ""
		}
		if s.NativeConfig != nil {
			s.NativeConfig.Managed = nil
		}
	}
	return s, err
}

func register(ctx context.Context, a *server.App) error {
	def := installer.DefaultDir()
	// An existing signed workbench owns its installation path. Keep its
	// separate CLI payloads under the installer's own user data, and always
	// honor a previous OrcaBox installation rather than moving user assets.
	if cfg, err := a.Store.Read(); err == nil && cfg.InstallDir == "" {
		if previous, err := installer.Detect(def); err == nil && previous == nil {
			if desktop, err := installer.RegisteredOrca(def, nil); err == nil && desktop != nil {
				def = filepath.Join(a.Dir, "tools")
			}
		}
	}
	currentDir := func(cfg store.Settings) string {
		if cfg.InstallDir == "" {
			return def
		}
		return cfg.InstallDir
	}
	// Dragging a ZIP onto the application selects it without starting installation.
	var dropped string
	if flag.NArg() == 1 && strings.EqualFold(filepath.Ext(flag.Arg(0)), ".zip") {
		dropped, _ = filepath.Abs(flag.Arg(0))
	}
	a.Fill = func(b *server.Bootstrap, cfg store.Settings) {
		b.InstallDir = currentDir(cfg)
		b.ZipPath = dropped
		if b.ZipPath == "" {
			b.ZipPath = adjacent(filepath.Dir(a.Exe))
		}
		state, err := detect(b.InstallDir, true)
		if err != nil {
			b.Warning = err.Error()
			return
		}
		b.Detected = state
		if state == nil || !state.Isolated {
			b.Registered, err = installer.RegisteredOrca(b.InstallDir, nil)
			if err != nil {
				b.DesktopIssue = err.Error()
			}
		}
		if state != nil {
			b.Gateway = state.Gateway
			b.Model = state.Model
			b.Models = state.Models
			b.CatalogReady = state.CatalogReady
		} else if saved := cfg.PendingService; saved != nil {
			key, err := pendingKey(a.Dir, saved, saved.Gateway)
			if err == nil {
				err = installer.ValidateServiceModels(saved.Model, saved.Models, saved.CatalogReady, key)
			}
			if err == nil {
				b.Gateway = saved.Gateway
				b.Model = saved.Model
				b.Models = saved.Models
				b.CatalogReady = saved.CatalogReady
				b.HasPendingService = true
			} else {
				b.Warning = err.Error()
			}
		}
	}
	a.API("POST /api/inspect", func(r *http.Request) (any, error) {
		var body struct {
			InstallDir string `json:"installDir"`
			ZipPath    string `json:"zipPath"`
		}
		if err := server.Decode(r, &body); err != nil {
			return nil, err
		}
		var m *schema.Manifest
		var s *schema.State
		var registered *schema.RegisteredOrca
		var desktopIssue string
		var err error
		if body.InstallDir != "" {
			cfg, cfgErr := a.Store.Read()
			if cfgErr != nil {
				return nil, cfgErr
			}
			s, err = detect(body.InstallDir, filepath.Clean(body.InstallDir) == currentDir(cfg))
			if err != nil {
				return nil, err
			}
		}
		if body.ZipPath != "" {
			m, err = installer.Inspect(body.ZipPath)
			if err != nil {
				return nil, err
			}
			m.Files = nil
		}
		if body.InstallDir != "" && (s == nil || !s.Isolated) {
			var payload *schema.Payload
			if m != nil {
				payload = m.Orca
			}
			registered, err = installer.RegisteredOrca(body.InstallDir, payload)
			if err != nil {
				// Keep a valid ZIP preview even when local desktop validation
				// fails. Install independently checks before touching Orca.
				desktopIssue = err.Error()
			}
		}
		return map[string]any{"manifest": m, "detectedState": s, "registeredOrca": registered, "desktopIssue": desktopIssue}, nil
	})
	a.API("POST /api/install", func(r *http.Request) (any, error) {
		var req schema.InstallRequest
		if err := server.DecodeKnownFields(r, &req); err != nil {
			return nil, err
		}
		if req.UseInstalledOrca {
			cfg, err := a.Store.Read()
			if err != nil {
				return nil, err
			}
			if req.InstallDir != "" && filepath.Clean(req.InstallDir) != currentDir(cfg) {
				return nil, errors.New("本机更新使用现有助手位置，请重新检查离线包")
			}
			req.InstallDir = currentDir(cfg)
		}
		if !filepath.IsAbs(req.InstallDir) || !filepath.IsAbs(req.ZipPath) {
			return nil, errors.New("请填写完整的离线包路径和安装目录")
		}
		req.InstallDir = filepath.Clean(req.InstallDir)
		return a.StartWithRetry("install", func(ctx context.Context, p schema.Progress, retry schema.RetryPrompt) (string, error) {
			cfg, err := a.Store.Read()
			if err != nil {
				return "", err
			}
			b := a.Options(cfg)
			req.Builtins = b.Extras
			req.Extras = a.Store.Resolved(cfg.Extras)
			pending := cfg.PendingService
			if pending != nil && req.InstallDir != currentDir(cfg) {
				// A pending profile cannot be borrowed from another live installation.
				if state, err := installer.Detect(currentDir(cfg)); err != nil || state != nil {
					pending = nil
				}
			}
			if err = resolveInstallService(a.Dir, &req, pending, b.Gateway); err != nil {
				return "", err
			}
			if err = installer.InstallWithRetry(ctx, req, p, retry); err != nil {
				return "", err
			}
			if err = rememberInstallation(a, req.InstallDir, pending); err != nil {
				p(99, "已安装", "无法记住安装位置："+err.Error())
			}
			return req.InstallDir, nil
		})
	})
	// An empty directory selects a first-run save or a connection test.
	// Never let another installation read or replace the current key.
	serviceTarget := func(dir string) (store.Settings, error) {
		cfg, err := a.Store.Read()
		if err != nil {
			return cfg, err
		}
		current := currentDir(cfg)
		if dir == "" {
			state, err := installer.Detect(current)
			if err != nil || state != nil {
				return cfg, errors.New("请使用当前安装的服务配置")
			}
		} else if !filepath.IsAbs(dir) || filepath.Clean(dir) != current {
			return cfg, errors.New("只能使用当前安装的服务配置，请确认安装目录")
		}
		return cfg, nil
	}
	service := func(r *http.Request, test bool) (installer.ServiceConfig, error) {
		var req installer.ServiceConfig
		if err := server.Decode(r, &req); err != nil {
			return req, err
		}
		if test && req.InstallDir == "" && req.APIKey != "" {
			return req, nil
		}
		cfg, err := serviceTarget(req.InstallDir)
		if err != nil {
			return req, err
		}
		if req.InstallDir == "" {
			if test {
				req.APIKey, err = pendingKey(a.Dir, cfg.PendingService, req.Gateway)
			}
			return req, err
		}
		req.InstallDir = currentDir(cfg)
		return req, nil
	}
	a.API("POST /api/gateway/test", func(r *http.Request) (any, error) {
		req, err := service(r, true)
		if err != nil {
			return nil, err
		}
		return installer.CheckServiceModels(r.Context(), req)
	})
	a.Write("POST /api/gateway", func(r *http.Request) (any, error) {
		req, err := service(r, false)
		if err != nil {
			return nil, err
		}
		if req.InstallDir == "" {
			return savePendingService(a, req)
		}
		if err = installer.UpdateService(req); err != nil {
			return nil, err
		}
		state, err := detect(req.InstallDir, true)
		return map[string]any{"detectedState": state}, err
	})
	a.Write("POST /api/gateway/catalog", func(r *http.Request) (any, error) {
		var req struct {
			InstallDir   *string  `json:"installDir"`
			OnlyAgentIDs []string `json:"onlyAgentIds"`
		}
		if err := server.Decode(r, &req); err != nil || req.InstallDir == nil {
			return nil, errors.New("请确认当前服务配置所属的安装目录")
		}
		cfg, err := serviceTarget(*req.InstallDir)
		if err != nil {
			return nil, err
		}
		if *req.InstallDir == "" {
			return refreshPendingModels(r.Context(), a, cfg.PendingService)
		}
		dir := currentDir(cfg)
		if err = installer.RefreshSelectedCatalog(r.Context(), dir, req.OnlyAgentIDs); err != nil {
			return nil, err
		}
		state, err := detect(dir, true)
		return map[string]any{"detectedState": state}, err
	})
	type folder struct {
		InstallDir string `json:"installDir"`
	}
	a.API("POST /api/rollback", func(r *http.Request) (any, error) {
		var req folder
		if err := server.Decode(r, &req); err != nil {
			return nil, err
		}
		return a.Start("rollback", func(ctx context.Context, p schema.Progress) (string, error) {
			if err := installer.Rollback(ctx, req.InstallDir, false, p); err != nil {
				return "", err
			}
			if err := a.Store.Update(func(s *store.Settings) error { s.InstallDir = filepath.Clean(req.InstallDir); return nil }); err != nil {
				p(99, "已回滚", "无法记住安装位置："+err.Error())
			}
			return req.InstallDir, nil
		})
	})
	a.Write("POST /api/plugin/review", func(r *http.Request) (any, error) {
		var input struct {
			ID, ContentHash string
			Approve         bool
		}
		if err := server.Decode(r, &input); err != nil {
			return nil, err
		}
		cfg, err := a.Store.Read()
		if err != nil {
			return nil, err
		}
		dir := currentDir(cfg)
		if err := installer.ReviewPlugin(r.Context(), dir, input.ID, input.ContentHash, input.Approve); err != nil {
			return nil, err
		}
		state, err := detect(dir, true)
		return map[string]any{"detectedState": state}, err
	})
	a.Write("POST /api/launch", func(r *http.Request) (any, error) {
		var req struct {
			InstallDir string `json:"installDir"`
			installer.LaunchOptions
		}
		if err := server.Decode(r, &req); err != nil {
			return nil, err
		}
		cfg, err := a.Store.Read()
		if err != nil {
			return nil, err
		}
		path := filepath.Clean(req.InstallDir)
		if path != currentDir(cfg) {
			return nil, errors.New("请先在当前目录完成安装")
		}
		syncStatus, err := installer.LaunchDesktopWithStatus(r.Context(), path, req.LaunchOptions)
		if errors.Is(err, installer.ErrRestartRequired) {
			return map[string]bool{"restartRequired": true}, nil
		}
		if err != nil {
			return nil, err
		}
		if syncStatus != "" {
			return map[string]string{"gatewaySync": syncStatus}, nil
		}
		return nil, nil
	})
	return nil
}
