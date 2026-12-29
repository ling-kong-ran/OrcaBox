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

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

// A pending service belongs only to this local installer profile. Its key
// stays in the per-user credential store, outside presets and distributions.
type PendingService struct {
	Gateway      string `json:"gateway"`
	CredentialID string `json:"credentialId"`
}

type Settings struct {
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
	x.User = false
	x.ID = strings.TrimSpace(x.Name)
	if x.Kind == "skill" {
		x.ID = filepath.Base(strings.TrimSpace(x.Target))
	}
	if !ValidID(x.ID) {
		x.ID = x.Kind + "-" + localfs.ID()[:12]
	}
	if err := ValidateExtra(&x, s.online); err != nil {
		return err
	}
	var dst string
	if x.Source == "local" {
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
			os.RemoveAll(dst)
			return err
		}
		x.Target = rel
	}
	err := s.Update(func(a *Settings) error {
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
	if err != nil && dst != "" {
		os.RemoveAll(dst)
	}
	return err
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
