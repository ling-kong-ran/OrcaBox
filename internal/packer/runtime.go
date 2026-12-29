package packer

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"orcabox/internal/schema"
)

func (b *builder) ensureRuntime(name string) error {
	if _, ok := b.m.Runtimes[name]; name == "" || ok {
		return nil
	}
	dest := "runtimes/" + name
	dir := filepath.Join(b.work, filepath.FromSlash(dest))
	var entry, v string
	var err error
	switch name {
	case "node":
		entry = b.target.exe("node")
		v, err = b.node(b.target, dir, false)
	case "bun":
		entry = b.target.exe("bun")
		cpu := b.target.cpu()
		if cpu == "arm64" {
			cpu = "aarch64"
		}
		if cpu == "x64" && b.target.os != "darwin" {
			cpu += "-baseline"
		}
		filename := "bun-" + b.target.os + "-" + cpu + ".zip"
		v, err = b.githubArchive("oven-sh/bun", filename, dir, keepFile(entry))
		v = strings.TrimPrefix(v, "bun-v")
	case "python":
		entry, v, err = b.cpython(b.target, dir)
	default:
		return fmt.Errorf("未知的运行环境：%s", name)
	}
	if err != nil {
		return fmt.Errorf("准备 %s 离线环境失败：%w", name, err)
	}
	if !regular(dir, entry) {
		return fmt.Errorf("未找到 %s 的运行程序", name)
	}
	b.m.Runtimes[name] = schema.Payload{Version: v, Path: dest, Entry: entry}
	b.sources = append(b.sources, source{dir, dest, path.Join(dest, entry)})
	return nil
}

func (b *builder) githubArchive(repo, name, dir string, filter selector) (string, error) {
	asset, v, err := b.github(repo, exact(name))
	if err != nil {
		return "", err
	}
	file, err := b.download(name, asset.URL, asset.Digest)
	if err != nil {
		return "", err
	}
	return v, b.unpack(file, name, dir, filter)
}

// Select the current Node 24 LTS patch, required by current versions of
// DeepSeek Harness, Kimi and several MCP packages. Resolve at build time.
func (b *builder) node(p platform, dir string, withNPM bool) (string, error) {
	const dist = "https://nodejs.org/dist/"
	if b.nodeVersion == "" {
		var index []struct {
			Version string
			LTS     any
		}
		if err := b.json(dist+"index.json", &index); err != nil {
			return "", err
		}
		for _, item := range index {
			if lts, ok := item.LTS.(string); ok && lts != "" && strings.HasPrefix(item.Version, "v24.") && releaseTag.MatchString(item.Version) && !strings.Contains(item.Version, "-") {
				b.nodeVersion = item.Version
				break
			}
		}
		if b.nodeVersion == "" {
			return "", fmt.Errorf("无法找到兼容的 Node.js 长期支持版")
		}
	}
	version := b.nodeVersion
	prefix := "node-" + version + "-" + p.os + "-" + p.cpu()
	filename := prefix + ".tar.gz"
	executable := "bin/node"
	npmDir := "lib/node_modules/npm/"
	if p.os == "windows" {
		prefix = "node-" + version + "-win-" + p.cpu()
		filename = prefix + ".zip"
		executable = "node.exe"
		npmDir = "node_modules/npm/"
	}
	base := dist + version + "/"
	data, err := b.metadata(base + "SHASUMS256.txt")
	if err != nil {
		return "", err
	}
	var want string
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == filename {
			want = fields[0]
			break
		}
	}
	if want == "" {
		return "", fmt.Errorf("未找到 %s 的官方校验信息", filename)
	}
	file, err := b.download(filename, base+filename, want)
	if err != nil {
		return "", err
	}
	err = b.unpack(file, filename, dir, func(raw string) string {
		s, ok := strings.CutPrefix(raw, prefix+"/")
		if !ok {
			return ""
		}
		switch {
		case s == executable:
			return p.exe("node")
		case s == "LICENSE":
			return s
		case withNPM && strings.HasPrefix(s, npmDir):
			return "npm/" + strings.TrimPrefix(s, npmDir)
		default:
			return ""
		}
	})
	if err != nil {
		return "", err
	}
	if !regular(dir, p.exe("node")) || withNPM && !regular(dir, "npm/bin/npm-cli.js") {
		return "", fmt.Errorf("%s 缺少必要的文件", filename)
	}
	return strings.TrimPrefix(version, "v"), nil
}

func (b *builder) cpython(p platform, dir string) (entry, version string, err error) {
	const repo = "astral-sh/python-build-standalone"
	suffix := "-" + p.triple() + "-install_only_stripped.tar.gz"
	asset, _, err := b.github(repo, func(s string) bool {
		return strings.HasPrefix(s, "cpython-3.12.") && strings.HasSuffix(s, suffix)
	})
	if err != nil {
		return "", "", err
	}
	version, _, _ = strings.Cut(strings.TrimPrefix(asset.Name, "cpython-"), "+")
	file, err := b.download(asset.Name, asset.URL, asset.Digest)
	if err != nil {
		return "", "", err
	}
	err = b.unpack(file, asset.Name, dir, func(s string) string {
		// Terminal definitions include case-only aliases (Eterm/eterm).
		// They are not used by the portable interpreter and cannot coexist
		// on a Windows or default macOS packaging host.
		if strings.HasPrefix(s, "python/share/terminfo/") || strings.HasPrefix(s, "python/share/man/") {
			return ""
		}
		if strings.HasPrefix(s, "python/") {
			return strings.TrimPrefix(s, "python/")
		}
		return ""
	})
	if err != nil {
		return "", "", err
	}
	entry = "bin/python3.12"
	if p.os == "windows" {
		entry = "python.exe"
	}
	if !regular(dir, entry) {
		return "", "", fmt.Errorf("%s 缺少解释器", asset.Name)
	}
	return entry, version, nil
}

func (b *builder) ensureNPM() error {
	if b.nodeHost != "" {
		return nil
	}
	dir := filepath.Join(b.work, "node-host")
	if _, err := b.node(host, dir, true); err != nil {
		return err
	}
	b.nodeHost = filepath.Join(dir, host.exe("node"))
	b.npmCLI = filepath.Join(dir, "npm", "bin", "npm-cli.js")
	return os.Chmod(b.nodeHost, 0700)
}
