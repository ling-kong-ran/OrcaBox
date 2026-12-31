//go:build linux || darwin

package bridge

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func configBase() (string, error)       { return os.UserConfigDir() }
func restrictKey(name string) error     { return os.Chmod(name, 0600) }
func HideWindow(*exec.Cmd)              {}
func linkDir(target, name string) error { return os.Symlink(target, name) }

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func writeLauncher(dir, _, id string, c command, gateway, key string, profile *launchProfile) error {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	routes := GatewayURLs(gateway)
	if gateway == "" {
		b.WriteString("if [ -r " + quote(key) + " ]; then\n")
	}
	b.WriteString("unset " + strings.Join(providerOverrides, " ") + " OPENAI_BASE_URL ANTHROPIC_BASE_URL\n")
	if profile != nil {
		b.WriteString("unset " + strings.Join(modelOverrides, " ") + "\n")
		for _, setting := range profile.settings {
			name, value, _ := strings.Cut(setting, "=")
			b.WriteString("export " + name + "=" + quote(value) + "\n")
		}
		if profile.readySuffix != "" {
			b.WriteString("[ -f " + quote(key+profile.readySuffix) + " ] || { echo 'Please refresh models in OrcaBox.' >&2; exit 1; }\n")
		}
		for _, name := range profile.secrets {
			b.WriteString("IFS= read -r " + name + " < " + quote(key) + " || exit 1\nexport " + name + "\n")
		}
	} else {
		if gateway != "" {
			b.WriteString("export OPENAI_BASE_URL=" + quote(routes.OpenAI) + " ANTHROPIC_BASE_URL=" + quote(routes.Anthropic) + "\n")
			b.WriteString("if [ -r " + quote(key) + " ]; then\n  export CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST=1\n")
		}
		b.WriteString("  IFS= read -r OPENAI_API_KEY < " + quote(key) + " || exit 1\n  export OPENAI_API_KEY " + routes.authName() + "=\"$OPENAI_API_KEY\"\nfi\n")
	}
	b.WriteString("exec " + quote(c.path))
	for _, arg := range c.args {
		b.WriteString(" " + quote(arg))
	}
	b.WriteString(" \"$@\"\n")
	return os.WriteFile(filepath.Join(dir, id), []byte(b.String()), 0700)
}

func addPathDir(bin string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if strings.Contains(bin, ":") {
		return errors.New("安装目录包含冒号，无法自动设置命令路径")
	}
	// Only append, and never rewrite symlinked dotfiles or change existing
	// permissions. Profiles contain no key or gateway.
	line := "case \":$PATH:\" in *:" + quote(bin) + ":*) ;; *) export PATH=\"$PATH\":" + quote(bin) + " ;; esac"
	first := ".profile"
	if runtime.GOOS == "darwin" {
		first = ".zshrc"
	}
	configured := false
	for _, profile := range []string{".profile", ".bashrc", ".bash_profile", ".zshrc"} {
		name := filepath.Join(home, profile)
		info, err := os.Lstat(name)
		if err == nil {
			if !info.Mode().IsRegular() {
				continue
			}
			data, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			if strings.Contains(string(data), line) {
				configured = true
				continue
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		} else if profile != first {
			continue
		}
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
		if err != nil {
			return err
		}
		_, err = f.WriteString("\n# OrcaBox\n" + line + "\n")
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		configured = true
	}
	if !configured {
		return errors.New("无法安全更新用户的终端配置文件")
	}
	return nil
}

func prepareChatTemp(_, dst string, _ bool) error { return restrictKey(dst) }

func preserveChatPermissions(_, dst string, mode os.FileMode) error {
	return os.Chmod(dst, mode.Perm())
}
