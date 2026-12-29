package bridge

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"orcabox/internal/schema"
)

func skillLinks(home string, s *schema.State) map[string]string {
	links := map[string]string{}
	if s == nil {
		return links
	}
	roots := []string{filepath.Join(home, ".agents", "skills")}
	agents := map[string]string{"claude-code": ".claude", "codex": ".codex", "pi": ".pi/agent", "opencode": ".config/opencode"}
	enabled := map[string]bool{}
	for _, a := range s.Agents {
		enabled[a.ID] = true
	}
	for id, sub := range agents {
		parent := filepath.Join(home, filepath.FromSlash(sub))
		if info, err := os.Stat(parent); enabled[id] || err == nil && info.IsDir() {
			roots = append(roots, filepath.Join(parent, "skills"))
		}
	}
	for _, x := range s.Skills {
		target := filepath.Join(s.InstallDir, filepath.FromSlash(x.Target))
		for _, root := range roots {
			links[filepath.Join(root, x.ID)] = target
		}
	}
	return links
}

func sameLink(link, target string) bool {
	v, err := os.Readlink(link)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(v) {
		v = filepath.Join(filepath.Dir(link), v)
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(v), filepath.Clean(target))
	}
	return filepath.Clean(v) == filepath.Clean(target)
}

// SyncSkills never overwrites a locally edited directory or an unrelated
// symlink. Rollback removes only links with the exact previous managed target.
func SyncSkills(home string, s, previous *schema.State) []string {
	old, now := skillLinks(home, previous), skillLinks(home, s)
	var warnings []string
	for link, target := range old {
		if now[link] != target && sameLink(link, target) {
			if err := os.Remove(link); err != nil {
				warnings = append(warnings, "请手动检查技能链接 "+link)
			}
		}
	}
	for link, target := range now {
		if sameLink(link, target) {
			continue
		}
		if _, err := os.Lstat(link); err == nil {
			warnings = append(warnings, fmt.Sprintf("已保留本机已有的同名技能 %s", link))
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			warnings = append(warnings, "无法检查技能目录 "+link)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			warnings = append(warnings, "无法创建技能目录 "+filepath.Dir(link))
			continue
		}
		if err := linkDir(target, link); err != nil {
			warnings = append(warnings, "无法创建技能链接 "+link)
		}
	}
	return warnings
}
