// Package store owns editable local settings and imported extension copies.
// Only relative paths to managed assets are persisted. Admin and personal
// data have independent lists, even when they refer to the same source.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"orcabox/internal/extensions"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

// A pending service belongs only to this local installer profile. Its key
// stays in the per-user credential store, outside presets and distributions.
type PendingService struct {
	ModelAPIs    schema.ModelAPIs `json:"modelAPIs,omitempty"`
	Gateway      string           `json:"gateway"`
	Model        string           `json:"model,omitempty"`
	Models       []string         `json:"models,omitempty"`
	CatalogReady bool             `json:"catalogReady,omitempty"`
	CredentialID string           `json:"credentialId"`
}

func (s *PendingService) Equal(other *PendingService) bool {
	return s == other || s != nil && other != nil && s.Gateway == other.Gateway &&
		s.CredentialID == other.CredentialID && s.Model == other.Model &&
		s.CatalogReady == other.CatalogReady && slices.Equal(s.Models, other.Models) && s.ModelAPIs.Equal(other.ModelAPIs)
}

type Settings struct {
	GuideDismissed bool              `json:"guideDismissed,omitempty"`
	PendingService *PendingService   `json:"pendingService,omitempty"`
	Admin          schema.Admin      `json:"admin"`
	Extras         []schema.Extra    `json:"extras"`
	Recipes        []schema.Override `json:"recipes,omitempty"`
	InstallDir     string            `json:"installDir,omitempty"`
	OutputDir      string            `json:"outputDir,omitempty"`
}

type Store struct {
	mu     sync.Mutex
	dir    string
	online bool
}

func Open(dir string, online bool) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, online: online}
	_, err := s.Read()
	return s, err
}

func (s *Store) Read() (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

func (s *Store) read() (Settings, error) {
	var a Settings
	b, err := os.ReadFile(filepath.Join(s.dir, "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		a.Admin = schema.Admin{ActiveID: "default", Presets: []schema.Preset{{ID: "default", Name: "默认方案", ExtraIDs: []string{}}}, Builtins: []schema.Extra{}}
		a.Extras = []schema.Extra{}
		return a, nil
	}
	if err != nil {
		return a, err
	}
	if err = json.Unmarshal(b, &a); err != nil {
		return a, fmt.Errorf("无法读取本地配置，请检查 %s：%w", s.dir, err)
	}
	if saved := a.PendingService; saved != nil && len(saved.Models) != 0 {
		saved.CatalogReady = true
	}
	if err = validatePresets(a.Admin); err != nil {
		return a, err
	}
	for _, x := range slices.Concat(a.Admin.Builtins, a.Extras) {
		if !ValidID(x.ID) || (x.Source == "local" && (!localfs.SafePath(x.Target) || !strings.HasPrefix(x.Target, "assets/") || strings.Count(x.Target, "/") != 1)) {
			return a, errors.New("托管扩展路径无效")
		}
	}
	return a, nil
}

func (s *Store) Update(fn func(*Settings) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.read()
	if err != nil {
		return err
	}
	if err = fn(&a); err != nil {
		return err
	}
	if err = validatePresets(a.Admin); err != nil {
		return err
	}
	return localfs.AtomicJSON(filepath.Join(s.dir, "settings.json"), a)
}

func (s *Store) Resolved(items []schema.Extra) []schema.Extra {
	out := slices.Clone(items)
	for i, x := range out {
		if x.Source == "local" {
			out[i].Target = filepath.Join(s.dir, filepath.FromSlash(x.Target))
		}
	}
	return out
}

func (s *Store) Selected(a Settings, kind string) schema.Builtin {
	b := schema.Builtin{Role: "user", AppKind: kind, Recipes: a.Recipes}
	for _, p := range a.Admin.Presets {
		if p.ID != a.Admin.ActiveID {
			continue
		}
		if kind == schema.Offline {
			b.Gateway = p.Gateway
		} else if kind == schema.Online && s.online {
			b.DefaultAgentIDs = slices.Clone(p.DefaultAgentIDs)
		}
		for _, x := range a.Admin.Builtins {
			if slices.Contains(p.ExtraIDs, x.ID) {
				b.Extras = append(b.Extras, x)
			}
		}
	}
	b.Extras = s.Resolved(b.Extras)
	return b
}

func (s *Store) Add(x schema.Extra, builtin bool) error {
	return s.SaveExtra(x, builtin, "", false)
}

// SaveExtra stages a new immutable copy. Updating the same ID preserves
// every preset reference and never modifies the original import path.
func (s *Store) SaveExtra(x schema.Extra, builtin bool, content string, edit bool) error {
	requested := x.ID
	x.User = false
	x.Name = strings.TrimSpace(x.Name)
	x.ID = x.Name
	var dst, oldAsset string
	if schema.DocumentKind(x.Kind) {
		if x.Target != "" || x.Source != "local" {
			return errors.New("请直接填写扩展正文")
		}
		content = strings.TrimPrefix(content, "\ufeff")
		if err := extensions.ValidateText(content); err != nil {
			return err
		}
		hash := extensions.Digest([]byte(x.Name))[:12]
		if x.Kind == "rule" {
			x.ID = "rule-" + hash
			if edit {
				x.ID = requested
			}
		} else {
			x.Alias = strings.TrimSpace(x.Alias)
			if x.Alias == "" {
				x.Alias = strings.ToLower(x.Name)
				if !extensions.ValidAlias(x.Alias) {
					x.Alias = x.Kind + "-" + hash[:8]
				}
			}
			x.ID = x.Kind + "-" + x.Alias
		}
		if err := extensions.CheckExtra(x); err != nil {
			return err
		}
		dst = filepath.Join(s.dir, "assets", localfs.ID())
		if err := localfs.NewFile(filepath.Join(dst, schema.ExtensionEntry(x.Kind)), strings.NewReader(content), 0600, extensions.MaxDocument); err != nil {
			os.RemoveAll(dst)
			return err
		}
		x.Target = dst
	} else {
		if content != "" {
			return errors.New("该扩展类型不支持文本正文")
		}
		if x.Kind == "skill" {
			x.ID = filepath.Base(strings.TrimSpace(x.Target))
		}
		if x.Kind == "plugin" {
			p, err := extensions.ReadPlugin(strings.TrimSpace(x.Target))
			if err != nil {
				return err
			}
			x.ID = "plugin-" + p.ID
			if x.Name == "" {
				x.Name = p.Name
			}
		}
		if !ValidID(x.ID) {
			x.ID = x.Kind + "-" + localfs.ID()[:12]
		}
	}
	committed := false
	defer func() {
		if dst != "" && !committed {
			_ = os.RemoveAll(dst)
		}
	}()
	if edit && (requested != x.ID || schema.ExtensionEntry(x.Kind) == "") {
		return errors.New("更新时请保留原调用名或插件标识")
	}
	if err := ValidateExtra(&x, s.online); err != nil {
		return err
	}
	if schema.DocumentKind(x.Kind) {
		x.Target = "assets/" + filepath.Base(dst)
	} else if x.Source == "local" {
		// A fresh directory per import prevents deleting another item's data.
		rel := "assets/" + localfs.ID()
		dst = filepath.Join(s.dir, filepath.FromSlash(rel))
		src, err := filepath.EvalSymlinks(x.Target)
		if err != nil {
			return err
		}
		dataDir, err := filepath.EvalSymlinks(s.dir)
		if err != nil {
			return err
		}
		if r, err := filepath.Rel(src, dataDir); err == nil && filepath.IsLocal(r) {
			return errors.New("所选目录包含应用数据，请直接选择扩展所在的子目录")
		}
		err = localfs.WalkTree(src, func(name, file string, info fs.FileInfo) error {
			f, err := os.Open(file)
			if err != nil {
				return err
			}
			defer f.Close()
			return localfs.NewFile(filepath.Join(dst, filepath.FromSlash(name)), f, info.Mode(), info.Size())
		})
		if err != nil {
			return err
		}
		if x.Kind == "plugin" {
			if err := extensions.ValidateLocal(x, dst); err != nil {
				return err
			}
		}
		x.Target = rel
	}
	err := s.Update(func(a *Settings) error {
		if edit {
			list := a.Extras
			if builtin {
				list = a.Admin.Builtins
			}
			for i, old := range list {
				if old.ID == x.ID && old.Kind == x.Kind && old.Source == "local" {
					oldAsset = old.Target
					list[i] = x
					return nil
				}
			}
			return errors.New("待更新的扩展已不存在")
		}
		for _, v := range slices.Concat(a.Admin.Builtins, a.Extras) {
			if strings.EqualFold(x.ID, v.ID) {
				return fmt.Errorf("已存在同名扩展 %s，请先删除旧项或更换名称", v.Name)
			}
		}
		if builtin {
			a.Admin.Builtins = append(a.Admin.Builtins, x)
			for i, p := range a.Admin.Presets {
				if p.ID == a.Admin.ActiveID {
					a.Admin.Presets[i].ExtraIDs = append(p.ExtraIDs, x.ID)
				}
			}
		} else {
			a.Extras = append(a.Extras, x)
		}
		return nil
	})
	if err != nil {
		return err
	}
	committed = true
	if oldAsset != "" {
		_ = os.RemoveAll(filepath.Join(s.dir, filepath.FromSlash(oldAsset)))
	}
	return nil
}

func (s *Store) Document(id string, builtin bool) (string, error) {
	cfg, err := s.Read()
	if err != nil {
		return "", err
	}
	list := cfg.Extras
	if builtin {
		list = cfg.Admin.Builtins
	}
	for _, item := range list {
		if item.ID == id && schema.DocumentKind(item.Kind) && item.Source == "local" {
			data, err := extensions.ReadFile(filepath.Join(s.dir, filepath.FromSlash(item.Target)), schema.ExtensionEntry(item.Kind), extensions.MaxDocument)
			return string(data), err
		}
	}
	return "", errors.New("找不到可编辑的扩展")
}

func (s *Store) Delete(id string, builtin bool) error {
	var asset string
	err := s.Update(func(a *Settings) error {
		list := &a.Extras
		if builtin {
			list = &a.Admin.Builtins
		}
		i := slices.IndexFunc(*list, func(x schema.Extra) bool { return x.ID == id })
		if i < 0 {
			return errors.New("扩展不存在")
		}
		if x := (*list)[i]; x.Source == "local" {
			asset = x.Target
		}
		*list = slices.Delete(*list, i, i+1)
		if builtin {
			for i, p := range a.Admin.Presets {
				a.Admin.Presets[i].ExtraIDs = slices.DeleteFunc(p.ExtraIDs, func(v string) bool { return v == id })
			}
		}
		return nil
	})
	if err == nil && asset != "" {
		return os.RemoveAll(filepath.Join(s.dir, filepath.FromSlash(asset)))
	}
	return err
}
