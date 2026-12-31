package bridge

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

// Orca describes both shared and private roots. Never infer support from
// an installed binary or a pre-existing folder. Old roots are used only
// to retire exact OrcaBox-managed links from previous installations.
func skillRoots(agents []catalogAgent, includeRetired bool) []string {
	roots := map[string]bool{}
	for _, a := range agents {
		if a.Skills != "" {
			roots[a.Skills] = true
		}
		if includeRetired {
			for _, root := range a.RetiredSkills {
				roots[root] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(roots))
}

func skillLinks(home string, s *schema.State, previous bool) (map[string]string, error) {
	links := map[string]string{}
	if s == nil || len(s.Skills) == 0 || s.Isolated {
		return links, nil
	}
	roots := skillRoots(workbenchAgents(), previous)
	if len(roots) == 0 || !filepath.IsAbs(home) || filepath.Clean(home) != home || filepath.Dir(home) == home ||
		!filepath.IsAbs(s.InstallDir) || filepath.Clean(s.InstallDir) != s.InstallDir {
		return nil, errNativeConfig
	}
	for _, x := range s.Skills {
		if !localfs.SafePath(x.ID) || strings.Contains(x.ID, "/") || !localfs.SafePath(x.Target) || !strings.HasPrefix(x.Target, "skills/") {
			return nil, errNativeConfig
		}
		target := filepath.Join(s.InstallDir, filepath.FromSlash(x.Target))
		for _, root := range roots {
			if !localfs.SafePath(root) {
				return nil, errNativeConfig
			}
			links[filepath.Join(home, filepath.FromSlash(root), x.ID)] = target
		}
	}
	return links, nil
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

// SyncTeamFiles reconciles both kinds of skill entries in order. Release
// previously managed links first, then update documents (including generated
// skill fallbacks), and finally install the new links. A real directory or
// unrelated symlink is never replaced by a link.
func SyncTeamFiles(home string, s, previous *schema.State, rollback bool) []string {
	if s == nil || s.Isolated {
		return nil
	}
	old, oldErr := skillLinks(home, previous, true)
	now, err := skillLinks(home, s, false)
	if oldErr != nil || err != nil {
		return []string{"无法核对技能目录，已保留本机技能"}
	}
	var warnings []string
	for _, link := range slices.Sorted(maps.Keys(old)) {
		target := old[link]
		if replacement := now[link]; replacement != "" && (replacement == target || chatFolder(replacement, false) != nil) {
			continue
		}
		if chatFolder(filepath.Dir(link), false) == nil && sameLink(link, target) {
			if err := os.Remove(link); err != nil {
				warnings = append(warnings, "请手动检查技能链接 "+link)
			}
		}
	}
	if len(s.Extensions) > 0 || previous != nil && len(previous.Extensions) > 0 {
		warnings = append(warnings, syncDocuments(home, s, previous, rollback)...)
	}
	for _, link := range slices.Sorted(maps.Keys(now)) {
		target := now[link]
		if chatFolder(target, false) != nil || chatFolder(filepath.Dir(link), true) != nil {
			warnings = append(warnings, "无法安全使用技能目录 "+link)
			continue
		}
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
		if err := linkDir(target, link); err != nil {
			warnings = append(warnings, "无法创建技能链接 "+link)
		}
	}
	return warnings
}
