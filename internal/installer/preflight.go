// Package installer validates offline bundles and publishes verified payloads.
// No executable from a bundle runs before every file has passed verification.
package installer

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"orcabox/internal/bundlezip"
	"orcabox/internal/extensions"
	"orcabox/internal/schema"
)

const (
	maxManifest = 64 << 20
	maxFile     = 16 << 30
	maxExpanded = 128 << 30
	maxEntries  = 500_000
	stateName   = ".orcabox-state.json"
)

type bundle struct {
	*zip.Reader
	file     *os.File
	manifest schema.Manifest
	expanded uint64
	source   os.FileInfo
}

func (b *bundle) Close() error { return b.file.Close() }

// Inspect checks the platform, manifest, and ZIP directory, without executing
// or inflating the payload. Install verifies the bytes from its own open file.
func Inspect(zipPath string) (*schema.Manifest, error) {
	b, err := openBundle(zipPath)
	if err != nil {
		return nil, err
	}
	defer b.Close()
	return &b.manifest, nil
}

func openBundle(name string) (*bundle, error) {
	info, err := os.Stat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("找不到离线包，请重新选择 ZIP 文件")
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, errors.New("离线包无法打开，请检查文件是否可读")
	}
	// File.Stat captures the ID from the open handle. On Windows an
	// os.Stat result can resolve its ID lazily after a path was replaced.
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("无法读取离线包文件信息")
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil {
		f.Close()
		return nil, errors.New("离线包无法打开，请检查文件是否完整")
	}
	bundlezip.ConfigureReader(z)
	b := &bundle{Reader: z, file: f, source: info}
	if err = b.checkIndex(); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

func (b *bundle) checkIndex() error {
	if len(b.File) > maxEntries {
		return errors.New("离线包包含的文件过多")
	}
	names := make(map[string]bool, len(b.File))
	var manifest *zip.File
	for _, f := range b.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !safePath(name) || names[strings.ToLower(name)] || f.Flags&1 != 0 {
			return fmt.Errorf("离线包中存在不安全、重复或加密的文件 %q", f.Name)
		}
		names[strings.ToLower(name)] = true
		if f.FileInfo().IsDir() && f.Mode().Type() == fs.ModeDir && f.UncompressedSize64 == 0 {
			continue
		}
		if !f.Mode().IsRegular() || !bundlezip.Supported(f.Method) {
			return fmt.Errorf("不支持离线包中的链接或特殊文件 %q", f.Name)
		}
		if f.UncompressedSize64 > maxFile || b.expanded+f.UncompressedSize64 > maxExpanded {
			return errors.New("离线包展开后过大，请拆分为多个更新包")
		}
		b.expanded += f.UncompressedSize64
		if name == "manifest.json" {
			manifest = f
		}
	}
	if manifest == nil || manifest.UncompressedSize64 > maxManifest {
		return errors.New("缺少有效的 OrcaBox 离线包清单")
	}
	r, err := manifest.Open()
	if err != nil {
		return errors.New("离线包清单无法打开")
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, maxManifest+1))
	if err != nil || len(data) > maxManifest || json.Unmarshal(data, &b.manifest) != nil {
		return errors.New("离线包清单损坏或格式不正确")
	}
	m := &b.manifest
	if err := validateManifest(m, false, false); err != nil {
		return err
	}
	// Only declared components can be written to staging. No archive path can
	// target generated launchers, personal records, snapshots, or app state.
	roots := make(map[string]bool)
	for _, rt := range m.Runtimes {
		roots[rt.Path] = true
	}
	for _, a := range m.Agents {
		roots[a.Path] = true
	}
	for _, x := range m.Extensions {
		roots[x.Target] = true
	}
	for _, s := range m.Skills {
		roots[s.Target] = true
	}
	for _, x := range m.MCPs {
		if x.Source != "http" {
			roots[x.Target] = true
		}
	}
	count := 0
	for _, f := range b.File {
		if f == manifest || f.FileInfo().IsDir() {
			continue
		}
		parts := strings.SplitN(f.Name, "/", 3)
		if (m.Orca == nil || f.Name != m.Orca.Path) && (len(parts) != 3 || !roots[parts[0]+"/"+parts[1]]) {
			return fmt.Errorf("离线包包含清单之外的内容 %q", f.Name)
		}
		if !validHash(m.Files[f.Name]) {
			return fmt.Errorf("文件 %q 缺少有效校验值", f.Name)
		}
		count++
	}
	if count != len(m.Files) {
		return errors.New("离线包缺少清单中列出的文件，请重新打包")
	}
	return nil
}

func validHash(s string) bool {
	if len(s) != 2*sha256.Size {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// ZIP names are always slash-separated. Checking volume syntax and platform
// aliases before joining also blocks streams, device names and trailing dots.
func safePath(s string) bool {
	if !utf8.ValidString(s) || len(s) > 32767 || s == "." || !fs.ValidPath(s) || strings.ContainsAny(s, "\\:\x00\r\n") || !filepath.IsLocal(filepath.FromSlash(s)) {
		return false
	}
	if runtime.GOOS == "windows" {
		if strings.ContainsAny(s, `<>*?"|`) {
			return false
		}
		for _, part := range strings.Split(s, "/") {
			if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
				return false
			}
		}
	}
	return true
}

func validID(id string) bool {
	if len(id) > 160 || !safePath(id) || id[0] == '.' || id[0] == '-' {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' || r == '.' || r == '-') {
			return false
		}
	}
	return true
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && u.Fragment == "" && !strings.ContainsAny(raw, "\r\n\x00\"\\")
}

func validGateway(raw string) bool {
	return raw == "" || validURL(raw) && !strings.Contains(raw, "?")
}

func validateManifest(m *schema.Manifest, installed, registered bool) error {
	if m.SchemaVersion != schema.SchemaVersion {
		return errors.New("此离线包格式不受支持，请使用相同版本的打包器和安装器")
	}
	if m.TargetOS != runtime.GOOS || m.TargetArch != runtime.GOARCH {
		return fmt.Errorf("此离线包适用于 %s/%s，本机需要 %s/%s 的版本", m.TargetOS, m.TargetArch, runtime.GOOS, runtime.GOARCH)
	}
	switch m.PackType {
	case "full":
		if m.Orca == nil {
			return errors.New("完整离线包中缺少 Orca 工作台")
		}
	case "update-agents":
		if !installed && (m.ExtraCount() != 0 || (len(m.Agents) == 0 && m.Orca == nil)) {
			return errors.New("助手更新包中的组件不正确")
		}
	case "update-ext":
		if !installed && (len(m.Agents) != 0 || m.Orca != nil || m.ExtraCount() == 0) {
			return errors.New("扩展更新包中的组件不正确")
		}
	default:
		return errors.New("无法识别该离线包的类型")
	}
	entry := func(root, rel string) bool {
		return safePath(rel) && (installed || m.Files[root+"/"+rel] != "")
	}
	if o := m.Orca; o != nil {
		if !safePath(o.Path) || path.Dir(o.Path) != "orca" || o.Version == "" || !validHash(o.SHA256) || (!installed && !strings.EqualFold(o.SHA256, m.Files[o.Path])) {
			return errors.New("Orca 安装程序路径、版本或校验信息有误")
		}
	} else if installed && !registered {
		return errors.New("已安装记录中缺少 Orca")
	}
	for k, r := range m.Runtimes {
		if !validID(k) || r.Path != "runtimes/"+k || !entry(r.Path, r.Entry) || r.Version == "" {
			return fmt.Errorf("运行环境 %q 的入口无效", k)
		}
	}
	seen := map[string]bool{}
	unique := func(kind, id string) bool {
		key := kind + "/" + strings.ToLower(id)
		if !validID(id) || seen[key] {
			return false
		}
		seen[key] = true
		return true
	}
	validRuntime := func(name string) bool {
		if name == "" {
			return true
		}
		if !validID(name) {
			return false
		}
		_, ok := m.Runtimes[name]
		return ok || (!installed && m.PackType != "full")
	}
	for _, a := range m.Agents {
		if !unique("agent", a.ID) || !unique("command", a.Command) || a.Name == "" || a.Version == "" || a.Path != "agents/"+a.ID || !entry(a.Path, a.Entry) || !validRuntime(a.Runtime) {
			return fmt.Errorf("助手 %q 的名称、启动命令或入口无效", a.ID)
		}
	}
	for _, e := range m.Extensions {
		if err := extensions.CheckExtra(e); err != nil {
			return err
		}
		target := e.Kind + "s/" + e.ID
		if installed {
			target = extraPath(e)
		}
		if !unique(e.Kind, e.ID) || target != e.Target || !entry(target, schema.ExtensionEntry(e.Kind)) {
			return fmt.Errorf("扩展 %q 的标识重复、路径无效或缺少文件", e.Name)
		}
	}
	for _, set := range []struct {
		kind  string
		items []schema.Extra
	}{{"skill", m.Skills}, {"mcp", m.MCPs}} {
		for _, e := range set.items {
			if e.Kind != set.kind || !unique(set.kind, e.ID) || e.Name == "" || len(e.Args) > 256 {
				return fmt.Errorf("扩展 %q 的标识重复或无效", e.ID)
			}
			if e.Source == "http" {
				if e.Kind != "mcp" || !validURL(e.Target) || e.Entry != "" || e.Runtime != "" {
					return fmt.Errorf("扩展 %q 的服务地址无效", e.ID)
				}
				continue
			}
			target := set.kind + "s/" + e.ID
			if installed {
				target = extraPath(e)
			}
			if e.Target != target {
				return fmt.Errorf("扩展 %q 的目标目录无效", e.ID)
			}
			if e.Kind == "skill" {
				if e.Source != "local" || !entry(e.Target, "SKILL.md") {
					return fmt.Errorf("技能 %q 缺少 SKILL.md", e.ID)
				}
				continue
			}
			if (e.Source != "local" && e.Source != "npm" && e.Source != "uvx") || !entry(e.Target, e.Entry) || !validRuntime(e.Runtime) {
				return fmt.Errorf("服务 %q 缺少本机可用的启动程序或运行环境，请重新打包", e.Name)
			}
			for _, arg := range e.Args {
				if strings.ContainsRune(arg, 0) {
					return fmt.Errorf("服务 %q 的参数无效", e.Name)
				}
			}
		}
	}
	return nil
}

func extraPath(x schema.Extra) string {
	scope := "builtin"
	if x.User {
		scope = "user"
	}
	return x.Kind + "s/" + scope + "/" + x.ID
}
