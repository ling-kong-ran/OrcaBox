package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"orcabox/internal/catalog"
	"orcabox/internal/packer"
	"orcabox/internal/schema"
	"orcabox/internal/server"
	"orcabox/internal/store"
)

var Version = "dev"
var feed = flag.String("recipes-url", "", "可选的团队 npm 配方 HTTPS 地址")

func main() { server.Main(schema.Online, Version, register) }

func register(ctx context.Context, a *server.App) error {
	c, err := catalog.New(a.Dir, packer.Supported)
	if err != nil {
		return err
	}
	if err := c.SetFeed(*feed); err != nil {
		return err
	}
	go c.Sync(ctx, false)
	cacheDir := filepath.Join(a.Dir, "cache")
	a.Fill = func(b *server.Bootstrap, cfg store.Settings) {
		b.PendingPack = packer.Pending(cacheDir)
		_ = filepath.WalkDir(cacheDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() && strings.HasPrefix(d.Name(), "job-") {
				return filepath.SkipDir
			}
			if d.Type().IsRegular() {
				if info, err := d.Info(); err == nil {
					b.CacheBytes += info.Size()
				}
			}
			return nil
		})
	}
	get := func(r *http.Request) (any, error) {
		cfg, err := a.Store.Read()
		if err != nil {
			return nil, err
		}
		return c.Snapshot(a.Options(cfg).Recipes), nil
	}
	a.API("GET /api/catalog", get)
	a.API("POST /api/catalog/sync", func(r *http.Request) (any, error) {
		c.Sync(r.Context(), true)
		return get(r)
	})
	if a.Admin() {
		a.Write("POST /api/catalog/recipe", func(r *http.Request) (any, error) {
			var o schema.Override
			if err := server.Decode(r, &o); err != nil {
				return nil, err
			}
			if err := catalog.ValidateOverride(o); err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(c.Snapshot(nil).Agents, func(v schema.Recipe) bool { return v.ID == o.ID && !v.Available }) {
				return nil, errors.New("仅允许补充尚未适配的助手")
			}
			if err := a.Store.Update(func(cfg *store.Settings) error {
				cfg.Recipes = slices.DeleteFunc(cfg.Recipes, func(v schema.Override) bool { return v.ID == o.ID })
				cfg.Recipes = append(cfg.Recipes, o)
				return nil
			}); err != nil {
				return nil, err
			}
			return get(r)
		})
	}
	a.Write("DELETE /api/pack/pending", func(r *http.Request) (any, error) {
		return nil, packer.ForgetPending(cacheDir)
	})
	a.Write("DELETE /api/cache", func(r *http.Request) (any, error) {
		if err := packer.ClearCache(cacheDir); err != nil {
			return nil, fmt.Errorf("无法清空缓存：%w", err)
		}
		return map[string]int{"cacheBytes": 0}, nil
	})
	a.API("POST /api/pack", func(r *http.Request) (any, error) {
		var req schema.PackRequest
		if err := server.Decode(r, &req); err != nil {
			return nil, err
		}
		req.CacheDir = cacheDir
		if !filepath.IsAbs(req.OutputDir) {
			return nil, errors.New("请选择完整的输出目录路径")
		}
		if rel, err := filepath.Rel(cacheDir, req.OutputDir); err == nil && filepath.IsLocal(rel) {
			return nil, errors.New("输出目录不能放在应用缓存内")
		}
		return a.Start("pack", func(ctx context.Context, progress schema.Progress) (string, error) {
			cfg, err := a.Store.Read()
			if err != nil {
				return "", err
			}
			b := a.Options(cfg)
			req.Extras = slices.Concat(b.Extras, a.Store.Resolved(cfg.Extras))
			if req.PackType != "update-ext" {
				snap := c.Snapshot(b.Recipes)
				for _, id := range req.AgentIDs {
					i := slices.IndexFunc(snap.Agents, func(x schema.Recipe) bool { return x.ID == id && x.Available })
					if i < 0 {
						return "", errors.New("助手不可用，请同步目录后重新选择")
					}
					req.Recipes = append(req.Recipes, snap.Agents[i])
				}
			}
			output, err := packer.Pack(ctx, req, progress)
			if err != nil {
				return "", err
			}
			if err = a.Store.Update(func(s *store.Settings) error { s.OutputDir = req.OutputDir; return nil }); err != nil {
				progress(99, "离线包已生成", "无法记住输出目录："+err.Error())
			}
			return output, nil
		})
	})
	return nil
}
