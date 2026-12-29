package main

import (
	"errors"
	"path/filepath"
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
	return &schema.State{InstallDir: filepath.Join(profile, "pending-service"), Gateway: ref.Gateway, CredentialID: ref.CredentialID}
}

func savePendingService(a *server.App, req installer.ServiceConfig) (any, error) {
	address := strings.TrimSpace(req.Gateway)
	if address == "" || req.APIKey == "" {
		return nil, errors.New("请填写模型服务地址和 API 密钥")
	}
	if err := installer.ValidateService(address, req.APIKey); err != nil {
		return nil, err
	}
	next := &store.PendingService{Gateway: address}
	state := pendingState(a.Dir, next)
	if err := bridge.PrepareCredential(state, req.APIKey); err != nil {
		return nil, err
	}
	next.CredentialID = state.CredentialID
	var old *store.PendingService
	if err := a.Store.Update(func(s *store.Settings) error {
		old, s.PendingService = s.PendingService, next
		return nil
	}); err != nil {
		bridge.DiscardCredential(state)
		return nil, errors.New("未能保存服务配置，请检查本机目录权限")
	}
	if old != nil {
		bridge.DiscardCredential(pendingState(a.Dir, old))
	}
	return map[string]any{"hasPendingService": true, "gateway": address}, nil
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
	} else if req.APIKey == "" && saved != nil {
		req.APIKey, err = pendingKey(profile, saved, req.Gateway)
	}
	return err
}

// An install that fails or is cancelled leaves the pending pair intact. On
// success the deployment has published its own independent credential.
func rememberInstallation(a *server.App, dir string, used *store.PendingService) error {
	var retired *store.PendingService
	if err := a.Store.Update(func(s *store.Settings) error {
		s.InstallDir = dir
		if used != nil && s.PendingService != nil && *s.PendingService == *used {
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
