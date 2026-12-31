package store

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"orcabox/internal/extensions"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

var (
	validID    = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,99}$")
	npmName    = regexp.MustCompile("^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$")
	pythonName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]*$")
)

func ValidID(id string) bool    { return validID.MatchString(id) && localfs.SafePath(id) }
func ValidNPM(name string) bool { return len(name) <= 214 && npmName.MatchString(name) }
func WebURL(addr string) bool {
	u, err := url.Parse(addr)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == "" && len(addr) <= 4096 && !strings.ContainsAny(addr, "\r\n\x00\"\\")
}

func ValidGateway(addr string) bool {
	return addr == "" || WebURL(addr) && !strings.Contains(addr, "?")
}

// A distribution may run on another platform with a different catalog.
// Default IDs are only hints. Packaging still resolves the current recipes.
func ValidAgentDefaults(ids []string) bool {
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		key := strings.ToLower(id)
		if !ValidID(id) || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func validatePresets(a schema.Admin) error {
	if len(a.Presets) == 0 || len(a.Presets) > 100 {
		return errors.New("请保留 1 至 100 个预设方案")
	}
	ids := map[string]bool{}
	for _, p := range a.Presets {
		if !ValidID(p.ID) || ids[p.ID] || strings.TrimSpace(p.Name) == "" || len(p.Name) > 200 {
			return errors.New("预设名称或标识无效，请检查重复项")
		}
		ids[p.ID] = true
		if !ValidGateway(p.Gateway) {
			return errors.New("模型服务地址应为完整的 HTTP 或 HTTPS 地址，不能包含登录凭据或查询参数")
		}
		if !ValidAgentDefaults(p.DefaultAgentIDs) {
			return errors.New("默认勾选的助手重复或无效，请重新选择")
		}
		selected := map[string]bool{}
		for _, id := range p.ExtraIDs {
			if selected[id] || !slices.ContainsFunc(a.Builtins, func(x schema.Extra) bool { return x.ID == id }) {
				return errors.New("方案中的扩展重复或不存在，请重新选择")
			}
			selected[id] = true
		}
	}
	if !ids[a.ActiveID] {
		return errors.New("请选择有效的预设方案")
	}
	return nil
}

func ValidateExtra(x *schema.Extra, online bool) error {
	x.Name = strings.TrimSpace(x.Name)
	x.Target = strings.TrimSpace(x.Target)
	x.Entry = strings.ReplaceAll(strings.TrimSpace(x.Entry), "\\", "/")
	x.Runtime = ""
	if !ValidID(x.ID) || x.Name == "" || len(x.Name) > 200 || len(x.Description) > 4096 || len(x.Args) > 128 || strings.ContainsAny(x.Name, "\x00\r\n") {
		return errors.New("请检查扩展名称和说明")
	}
	if schema.ExtensionEntry(x.Kind) != "" {
		return extensions.ValidateLocal(*x, x.Target)
	}
	if x.Alias != "" || x.Kind != "skill" && x.Kind != "mcp" {
		return errors.New("不支持此扩展类型")
	}
	if x.Kind == "skill" && (x.Source != "local" || x.Entry != "" || len(x.Args) != 0) {
		return errors.New("技能需要选择包含 SKILL.md 的本地目录")
	}
	for _, a := range x.Args {
		if len(a) > 4096 || strings.ContainsRune(a, 0) {
			return errors.New("启动参数不正确")
		}
	}
	if x.Source != "local" && x.Entry != "" {
		return errors.New("只有本地工具需要指定入口文件")
	}
	switch x.Source {
	case "local":
		if !filepath.IsAbs(x.Target) {
			return errors.New("请选择完整的本地目录路径")
		}
		x.Target = filepath.Clean(x.Target)
		file := "SKILL.md"
		if x.Kind == "mcp" {
			if !localfs.SafePath(x.Entry) {
				return errors.New("请填写目录内的入口文件，例如 index.js")
			}
			file = x.Entry
			switch strings.ToLower(filepath.Ext(file)) {
			case ".js", ".cjs", ".mjs":
				x.Runtime = "node"
			case ".py":
				x.Runtime = "python"
			}
		}
		if info, err := os.Stat(filepath.Join(x.Target, filepath.FromSlash(file))); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("目录内找不到 %s，请检查所选目录", file)
		}
	case "http":
		if !WebURL(x.Target) || len(x.Args) != 0 {
			return errors.New("请填写有效的 HTTP 或 HTTPS 服务地址")
		}
	case "npm":
		if !online || !ValidNPM(x.Target) {
			return errors.New("请在外网端填写不带版本号的 npm 包名")
		}
	case "uvx":
		if !online || len(x.Target) > 214 || !pythonName.MatchString(x.Target) {
			return errors.New("请在外网端填写 Python 包名")
		}
	default:
		return errors.New("不支持此扩展来源")
	}
	return nil
}
