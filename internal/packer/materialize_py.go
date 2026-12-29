package packer

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func (b *builder) ensureUV() error {
	if b.uvHost == "" {
		ext := ".tar.gz"
		if host.os == "windows" {
			ext = ".zip"
		}
		dir := filepath.Join(b.work, "uv-host")
		name := host.exe("uv")
		if _, err := b.githubArchive("astral-sh/uv", "uv-"+host.triple()+ext, dir, keepFile(name)); err != nil {
			return err
		}
		b.uvHost = filepath.Join(dir, name)
		if err := os.Chmod(b.uvHost, 0700); err != nil {
			return err
		}
	}
	if b.pythonHost == "" {
		dir := filepath.Join(b.work, "runtimes", "python")
		entry := b.m.Runtimes["python"].Entry
		if host != b.target {
			dir = filepath.Join(b.work, "python-host")
			var err error
			if entry, _, err = b.cpython(host, dir); err != nil {
				return err
			}
		}
		if !regular(dir, entry) {
			return fmt.Errorf("缺少打包端 Python 环境")
		}
		b.pythonHost = filepath.Join(dir, filepath.FromSlash(entry))
	}
	return nil
}

var pyNameSeparator = regexp.MustCompile("[-_.]+")

func normalizePython(name string) string {
	return pyNameSeparator.ReplaceAllString(strings.ToLower(name), "-")
}

// Resolve console_scripts from the installed wheel itself. Never invoke an
// entry point while preparing a package. uv's generated launchers contain
// absolute build-host paths; the portable launcher below replaces them.
func consoleScript(site, pkg, command string) (name, version string, err error) {
	list, err := os.ReadDir(site)
	if err != nil {
		return "", "", err
	}
	for _, f := range list {
		if !f.IsDir() || !strings.HasSuffix(f.Name(), ".dist-info") {
			continue
		}
		dist, v, ok := strings.Cut(strings.TrimSuffix(f.Name(), ".dist-info"), "-")
		if !ok || normalizePython(dist) != normalizePython(pkg) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(site, f.Name(), "entry_points.txt"))
		if err != nil {
			return "", "", fmt.Errorf("%s 没有提供命令入口", pkg)
		}
		inSection := false
		var names []string
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") {
				inSection = line == "[console_scripts]"
				continue
			}
			if !inSection {
				continue
			}
			key, _, ok := strings.Cut(line, "=")
			key = strings.TrimSpace(key)
			if !ok || !safeID.MatchString(key) {
				continue
			}
			if command == key || command == "" && normalizePython(key) == normalizePython(pkg) {
				return key, v, nil
			}
			names = append(names, key)
		}
		if command == "" && len(names) == 1 {
			return names[0], v, nil
		}
		return "", "", fmt.Errorf("%s 没有匹配的命令入口", pkg)
	}
	return "", "", fmt.Errorf("%s 缺少安装记录", pkg)
}

const pyLauncher = `# OrcaBox portable wheel launcher
import os, sys
from importlib.metadata import distribution
sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "site"))
ep = next(e for e in distribution(%q).entry_points if e.group == "console_scripts" and e.name == %q)
sys.exit(ep.load()())
`

func (b *builder) python(dir, spec, cmd string) (executable, error) {
	parsed := pySpec.FindStringSubmatch(spec)
	if parsed == nil {
		return executable{}, fmt.Errorf("Python 包名无效")
	}
	if err := b.ensureRuntime("python"); err != nil {
		return executable{}, err
	}
	if err := b.ensureUV(); err != nil {
		return executable{}, err
	}
	site := filepath.Join(dir, "site")
	b.log("正在收集 " + spec + " 的离线依赖")
	err := b.tool(dir, b.uvHost, "pip", "install", "--target", site,
		"--python", b.pythonHost, "--python-version", "3.12", "--python-platform", b.target.triple(),
		"--no-python-downloads", "--only-binary", ":all:", "--no-config", "--no-sources",
		"--no-progress", "--link-mode", "copy", "--cache-dir", filepath.Join(b.cache, "uv"),
		"--default-index", "https://pypi.org/simple/", "--", spec)
	if err != nil {
		return executable{}, err
	}
	name, v, err := consoleScript(site, parsed[1], cmd)
	if err != nil {
		return executable{}, err
	}
	// Discard scripts generated for the host, including absolute shebangs.
	for _, folder := range []string{"bin", "Scripts"} {
		if err = os.RemoveAll(filepath.Join(site, folder)); err != nil {
			return executable{}, err
		}
	}
	err = os.WriteFile(filepath.Join(dir, "launch.py"), []byte(fmt.Sprintf(pyLauncher, parsed[1], name)), 0600)
	return executable{version: v, entry: "launch.py", runtime: "python"}, err
}
