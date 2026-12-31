// Package extensions validates local content shared by both applications.
// Packaging only reads files. It never runs a plugin, command or prompt.
package extensions

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

const MaxDocument = 128 << 10

var (
	identifier       = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	pluginIdentifier = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

func ValidAlias(value string) bool {
	return len(value) <= 48 && identifier.MatchString(value) && localfs.SafePath(value)
}

func CheckExtra(e schema.Extra) error {
	if schema.ExtensionEntry(e.Kind) == "" || e.Source != "local" || e.Entry != "" || len(e.Args) != 0 || e.Runtime != "" ||
		len(e.Description) > 4096 || len(e.Name) > 200 || strings.TrimSpace(e.Name) == "" || strings.Contains(strings.ToLower(e.Name), "<!-- orcabox:") || strings.ContainsAny(e.Name, "\x00\r\n") {
		return errors.New("扩展名称、类型或来源无效")
	}
	if e.Kind == "command" || e.Kind == "role" {
		if !ValidAlias(e.Alias) || e.ID != e.Kind+"-"+e.Alias {
			return errors.New("调用名请用小写字母开头，可包含数字及短横线，最多 48 个字符")
		}
	} else if e.Alias != "" {
		return errors.New("该扩展类型无需填写调用名")
	}
	return nil
}

func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func ValidateText(text string) error {
	if len(text) > MaxDocument || !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0 || strings.TrimSpace(text) == "" {
		return errors.New("请填写非空的 UTF-8 文本，最多 128 KiB")
	}
	if strings.Contains(strings.ToLower(text), "<!-- orcabox:") {
		return errors.New("请先移除 OrcaBox 自动生成的分隔标记")
	}
	return nil
}

type Draft struct {
	Name        string `json:"name"`
	Alias       string `json:"alias"`
	Description string `json:"description"`
	Content     string `json:"content"`
}

// Only import descriptive metadata and the instructions. Never adopt
// executable hooks, permissions or model overrides from a role definition.
func ImportDocument(kind, filename, content string) (Draft, error) {
	var d Draft
	if !schema.DocumentKind(kind) || filepath.Base(filename) != filename || strings.ContainsAny(filename, "\\/\x00\r\n") {
		return d, errors.New("请选择规则、智能体或快捷指令文件")
	}
	text := strings.TrimPrefix(strings.ReplaceAll(content, "\r\n", "\n"), "\ufeff")
	if err := ValidateText(text); err != nil {
		return d, err
	}
	ext := strings.ToLower(filepath.Ext(filename))
	stem := strings.TrimSuffix(filename, filepath.Ext(filename))
	d.Name, d.Content = stem, text
	switch ext {
	case ".json", ".toml":
		var fields struct {
			Name         string `toml:"name" json:"name"`
			Description  string `toml:"description" json:"description"`
			Prompt       string `toml:"prompt" json:"prompt"`
			Instructions string `toml:"developer_instructions" json:"developer_instructions"`
		}
		decode := toml.Unmarshal
		if ext == ".json" {
			decode = json.Unmarshal
		}
		if kind == "rule" || decode([]byte(text), &fields) != nil {
			return d, errors.New("请检查文件格式，或直接粘贴正文")
		}
		d.Name, d.Description, d.Content = fields.Name, fields.Description, fields.Prompt
		if kind == "role" && fields.Instructions != "" {
			d.Content = fields.Instructions
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(d.Content)), "file://") {
			return d, errors.New("请选择包含实际正文的文件，或直接粘贴正文")
		}
	case ".md", ".markdown", ".txt", ".yaml", ".yml":
		if ext == ".yaml" || ext == ".yml" {
			if kind == "rule" || !strings.HasPrefix(text, "---\n") {
				return d, errors.New("请选择带文件头和正文的定义文件")
			}
		}
		if kind != "rule" && strings.HasPrefix(text, "---\n") {
			head, body, ok := strings.Cut(text[4:]+"\n", "\n---\n")
			var fields struct{ Name, Description string }
			if !ok || yaml.Unmarshal([]byte(head), &fields) != nil {
				return d, errors.New("文件头格式不正确，可直接粘贴正文")
			}
			if fields.Name != "" {
				d.Name = fields.Name
			}
			d.Description = fields.Description
			d.Content = strings.TrimPrefix(strings.TrimSuffix(body, "\n"), "\n")
		}
	default:
		return d, errors.New("请选择支持的文档格式，或直接粘贴正文")
	}
	if d.Name == "" {
		d.Name = stem
	}
	if kind != "rule" {
		if kind == "command" {
			d.Content = strings.ReplaceAll(d.Content, "{{args}}", "$ARGUMENTS")
		}
		if a := strings.ToLower(d.Name); ValidAlias(a) {
			d.Alias = a
		} else if a := strings.ToLower(stem); ValidAlias(a) {
			d.Alias = a
		}
	}
	return d, ValidateText(d.Content)
}

func ReadFile(dir, entry string, limit int64) ([]byte, error) {
	if !filepath.IsAbs(dir) || filepath.Base(entry) != entry || !localfs.SafePath(entry) {
		return nil, errors.New("扩展文件路径无效")
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("请选择本地扩展目录")
	}
	name := filepath.Join(dir, entry)
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("找不到 %s 或文件过大", entry)
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, fmt.Errorf("无法读取 %s", entry)
	}
	defer f.Close()
	snap, err := f.Stat()
	if err != nil || !os.SameFile(info, snap) || !localfs.SingleLink(f) {
		return nil, errors.New("扩展文件已变更或指向其他文件")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != info.Size() || !utf8.Valid(data) {
		return nil, fmt.Errorf("请检查 %s 的文件内容和 UTF-8 编码", entry)
	}
	return bytes.TrimPrefix(data, []byte("\ufeff")), nil
}

type Plugin struct {
	ManifestVersion int    `json:"manifestVersion"`
	ID              string `json:"id"`
	Name            string `json:"name"`
	Version         string `json:"version"`
	Execution       string `json:"execution"`
}

func ReadPlugin(dir string) (Plugin, error) {
	var meta Plugin
	data, err := ReadFile(dir, "orca-plugin.json", 1<<20)
	if err != nil {
		return meta, err
	}
	if json.Unmarshal(data, &meta) != nil || meta.ManifestVersion != 2 || !pluginIdentifier.MatchString(meta.ID) || len(meta.ID) > 90 ||
		meta.ID == "orcabox-mcp-bundle" || meta.ID == "constructor" || meta.ID == "prototype" || strings.HasPrefix(meta.ID, "orca-") ||
		strings.TrimSpace(meta.Name) == "" || len(meta.Name) > 200 || meta.Version == "" || len(meta.Version) > 128 ||
		strings.ContainsAny(meta.Name+meta.Version, "\r\n\x00") {
		return meta, errors.New("请选择带有效 orca-plugin.json 的 Orca v2 本地插件，不能使用保留标识")
	}
	switch meta.Execution {
	case "data", "declarative", "sandboxed-ui", "trusted-worker":
		return meta, nil
	}
	return meta, errors.New("插件未声明有效的 execution 类型")
}

func ValidateLocal(e schema.Extra, dir string) error {
	if err := CheckExtra(e); err != nil {
		return err
	}
	if e.Kind == "plugin" {
		p, err := ReadPlugin(dir)
		if err != nil {
			return err
		}
		if e.ID != "plugin-"+p.ID {
			return errors.New("插件标识与清单不一致")
		}
		return nil
	}
	data, err := ReadFile(dir, schema.ExtensionEntry(e.Kind), MaxDocument)
	if err != nil {
		return err
	}
	return ValidateText(string(data))
}
