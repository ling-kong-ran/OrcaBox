package installer

import (
	"context"
	"errors"
	"slices"
	"strings"

	"orcabox/internal/bridge"
	"orcabox/internal/schema"
)

const (
	maxCatalogSize   = 4 << 20
	maxCatalogModels = 1024
)

var (
	errCatalogInvalid    = errors.New("已连接，但没有收到有效模型列表，请检查 API 地址与接口格式")
	errCatalogIncomplete = errors.New("网关返回的模型列表不完整，请检查分页设置后再试")
	errCatalogLarge      = errors.New("模型列表过大，请将网关返回内容限制在 4 MB 和 1024 个模型以内")
	errModelUnavailable  = errors.New("所选模型不在已保存的模型列表中，请重新获取列表或选择其他模型")
)

func ValidateServiceModels(model string, models []string, ready bool, key string) error {
	if len(models) > maxCatalogModels {
		return errCatalogLarge
	}
	if err := ValidateModel(model); err != nil {
		return err
	}
	if key != "" && strings.Contains(model, key) {
		return errors.New("模型名称无效，请重新获取并选择模型")
	}
	seen := make(map[string]bool, len(models))
	for _, id := range models {
		if id == "" || seen[id] || ValidateModel(id) != nil || key != "" && strings.Contains(id, key) {
			return errCatalogInvalid
		}
		seen[id] = true
	}
	if model != "" && (ready || len(models) > 0) && !seen[model] {
		return errModelUnavailable
	}
	return nil
}

// ResolveServiceModels keeps a previous catalog only for the exact saved
// account. Equivalent /v1 endpoint spellings use the same service routes.
// A deliberately supplied choice still works for legacy accounts without
// a catalog, but a stale form must not carry over a previous account's ID.
func ResolveServiceModels(old *schema.State, gateway, key string, requested *string) (string, []string, bool, error) {
	same := old != nil && bridge.GatewayURLs(gateway) == bridge.GatewayURLs(old.Gateway)
	hadCatalog := old != nil && (old.CatalogReady || len(old.Models) > 0)
	if same && !old.Isolated {
		saved, err := bridge.ReadServiceKey(old)
		same = err == nil && saved == key && (saved != "" || !hadCatalog)
	}
	var model string
	var models []string
	if same {
		model, models = old.Model, slices.Clone(old.Models)
	}
	if requested != nil {
		model = *requested
		if !same && old != nil && model != "" {
			switch {
			case model == old.Model:
				model = ""
			case hadCatalog:
				// Only a catalog fetched for the new account can authorize
				// a new default. Never trust another account's options.
				return "", nil, false, errModelUnavailable
			}
		}
	}
	ready := hadCatalog && same
	if err := ValidateServiceModels(model, models, ready, key); err != nil {
		return "", nil, false, err
	}
	return model, models, ready, nil
}

// A pending catalog is server-owned and only available to the initial
// installation. An update always derives its catalog from the locked state.
func resolveInstallModels(req *schema.InstallRequest, old *schema.State) error {
	if old == nil {
		model := ""
		if req.Model != nil {
			model = *req.Model
		}
		req.CatalogReady = req.CatalogReady || len(req.Models) > 0
		if req.CatalogReady && (req.Gateway == "" || req.APIKey == "") {
			return errCatalogInvalid
		}
		return ValidateServiceModels(model, req.Models, req.CatalogReady, req.APIKey)
	}
	gateway, key := req.Gateway, req.APIKey
	if old.Isolated {
		if gateway == "" {
			gateway = old.Gateway
		}
	} else {
		var err error
		gateway, key, err = serviceValues(old, gateway, key)
		if err != nil {
			return err
		}
	}
	model, models, ready, err := ResolveServiceModels(old, gateway, key, req.Model)
	if err != nil {
		return err
	}
	req.Model = &model
	req.CatalogReady = ready
	req.ModelAPIs = nil
	if ready {
		req.ModelAPIs = old.ModelAPIs
	}
	// A non-nil empty list explicitly drops an old account's catalog.
	req.Models = append([]string{}, models...)
	return nil
}

// FetchSavedModels mutates only the caller's private copy. The owner commits
// the complete selection and list together after checking it is still current.
func FetchSavedModels(ctx context.Context, state *schema.State) error {
	if state == nil || state.Gateway == "" || state.Isolated {
		return errors.New("请先保存模型服务地址和密钥")
	}
	key, err := bridge.ReadServiceKey(state)
	if err != nil || key == "" {
		return errors.New("无法读取已保存的密钥，请重新填写")
	}
	if err := ValidateService(state.Gateway, key); err != nil {
		return err
	}
	apis := schema.ModelAPIs{}
	models, err := queryCatalogWithAPIs(ctx, bridge.GatewayURLs(state.Gateway).OpenAI+"/models", key, apis)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errors.New("已取消获取模型列表")
	}
	if current, err := bridge.ReadServiceKey(state); err != nil || current != key {
		return errors.New("服务密钥已更改，请重新获取模型列表")
	}
	switch {
	case state.Model == "" && len(models) == 1:
		state.Model = models[0]
	case state.Model != "" && !slices.Contains(models, state.Model):
		state.Model = ""
	}
	state.Models, state.CatalogReady, state.ModelAPIs = models, true, apis
	return nil
}
