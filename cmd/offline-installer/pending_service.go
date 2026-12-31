package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"orcabox/internal/bridge"
	"orcabox/internal/installer"
	"orcabox/internal/schema"
	"orcabox/internal/server"
	"orcabox/internal/store"
)

// A first-run save must not create an installation record, choose a target
// folder, or modify a workstation before its assistants have been selected.
func pendingState(profile string, ref *store.PendingService) *schema.State {
	if ref == nil {
		return nil
	}
	return &schema.State{InstallDir: filepath.Join(profile, "pending-service"), Gateway: ref.Gateway,
		Model: ref.Model, Models: slices.Clone(ref.Models), ModelAPIs: ref.ModelAPIs, CatalogReady: ref.CatalogReady, CredentialID: ref.CredentialID}
}

func pendingReply(ref *store.PendingService) map[string]any {
	return map[string]any{"hasPendingService": true, "gateway": ref.Gateway, "model": ref.Model,
		"models": append([]string{}, ref.Models...), "catalogReady": ref.CatalogReady}
}

func publishPending(a *server.App, previous, next *store.PendingService) error {
	changed := errors.New("服务配置已更改，请重新打开服务设置")
	err := a.Store.Update(func(s *store.Settings) error {
		if !s.PendingService.Equal(previous) {
			return changed
		}
		s.PendingService = next
		return nil
	})
	if err != nil && !errors.Is(err, changed) {
		return errors.New("未能保存服务配置，请检查本机目录权限")
	}
	return err
}

func refreshPendingModels(ctx context.Context, a *server.App, previous *store.PendingService) (any, error) {
	if previous == nil || len(previous.CredentialID) != 32 {
		return nil, errors.New("请先保存模型服务地址和密钥")
	}
	state := pendingState(a.Dir, previous)
	if err := installer.FetchSavedModels(ctx, state); err != nil {
		return nil, err
	}
	next := *previous
	next.Model, next.Models, next.CatalogReady = state.Model, state.Models, state.CatalogReady
	next.ModelAPIs = state.ModelAPIs
	if err := publishPending(a, previous, &next); err != nil {
		return nil, err
	}
	return pendingReply(&next), nil
}

func savePendingService(a *server.App, req installer.ServiceConfig) (any, error) {
	cfg, err := a.Store.Read()
	if err != nil {
		return nil, err
	}
	old := cfg.PendingService
	address := strings.TrimSpace(req.Gateway)
	if address == "" && old != nil && req.APIKey == "" && req.Model != nil {
		address = old.Gateway
	}
	if address == "" || req.APIKey == "" && req.Model == nil {
		return nil, errors.New("请填写模型服务地址和 API 密钥")
	}
	reuse := req.APIKey == ""
	if reuse {
		req.APIKey, err = pendingKey(a.Dir, old, address)
		if err != nil {
			return nil, err
		}
	}
	if err := installer.ValidateService(address, req.APIKey); err != nil {
		return nil, err
	}
	next := &store.PendingService{Gateway: address}
	next.Model, next.Models, next.CatalogReady, err = installer.ResolveServiceModels(pendingState(a.Dir, old), address, req.APIKey, req.Model)
	if err != nil {
		return nil, err
	}
	if next.CatalogReady && old != nil {
		next.ModelAPIs = old.ModelAPIs
	}
	if reuse {
		next.CredentialID = old.CredentialID
		if err := publishPending(a, old, next); err != nil {
			return nil, err
		}
		return pendingReply(next), nil
	}
	state := pendingState(a.Dir, next)
	if err := bridge.PrepareCredential(state, req.APIKey); err != nil {
		return nil, err
	}
	next.CredentialID = state.CredentialID
	if err := publishPending(a, old, next); err != nil {
		bridge.DiscardCredential(state)
		return nil, err
	}
	if old != nil {
		bridge.DiscardCredential(pendingState(a.Dir, old))
	}
	return pendingReply(next), nil
}

// Require an explicit matching address even for a connection test. Do not
// send the saved credential to a different server, route or team default.
func pendingKey(profile string, ref *store.PendingService, address string) (string, error) {
	if ref == nil || address == "" || installer.ValidateService(address, "") != nil ||
		bridge.GatewayURLs(ref.Gateway) != bridge.GatewayURLs(address) {
		return "", errors.New("服务地址已更改，请重新填写此地址对应的密钥")
	}
	if len(ref.CredentialID) == 32 {
		key, err := bridge.ReadServiceKey(pendingState(profile, ref))
		if err == nil && key != "" {
			return key, nil
		}
	}
	return "", errors.New("无法读取已保存的密钥，请重新填写")
}

// A blank gateway on updates always preserves the existing setting.
func resolveInstallService(profile string, req *schema.InstallRequest, saved *store.PendingService, preset string) error {
	if saved == nil && (req.Gateway != "" || preset == "") {
		return nil
	}
	current, err := installer.Detect(req.InstallDir)
	if err != nil || current != nil {
		return err
	}
	if req.Gateway == "" {
		req.Gateway = preset
	} else if saved != nil {
		if req.APIKey == "" {
			req.APIKey, err = pendingKey(profile, saved, req.Gateway)
		}
		if err != nil {
			return err
		}
		model, models, ready, err := installer.ResolveServiceModels(pendingState(profile, saved), req.Gateway, req.APIKey, req.Model)
		if err != nil {
			return err
		}
		req.Model, req.Models, req.CatalogReady = &model, models, ready
		if ready {
			req.ModelAPIs = saved.ModelAPIs
		}
	}
	return err
}

// An install that fails or is cancelled leaves the pending pair intact. On
// success the deployment has published its own independent credential.
func rememberInstallation(a *server.App, dir string, used *store.PendingService) error {
	var retired *store.PendingService
	if err := a.Store.Update(func(s *store.Settings) error {
		s.InstallDir = dir
		if used != nil && s.PendingService.Equal(used) {
			retired, s.PendingService = s.PendingService, nil
		}
		return nil
	}); err != nil {
		return err
	}
	if retired != nil {
		bridge.DiscardCredential(pendingState(a.Dir, retired))
	}
	return nil
}
