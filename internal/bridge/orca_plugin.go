package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"orcabox/internal/schema"
)

const (
	PluginDir  = "orca-mcp-plugin"
	pluginID   = "orcabox-mcp-bundle"
	pluginKey  = "local." + pluginID
	pluginFile = "orca-plugin.json"
)

type mcpServer struct {
	Name    string   `json:"name"`
	URL     string   `json:"url,omitempty"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
}

// Orca uses ASCII identifiers up to 64 bytes. Keep an eligible name stable,
// and avoid collisions when turning a longer, dotted ID into an identifier.
func serverName(id string) string {
	if len(id) > 0 && len(id) <= 64 && !strings.Contains(id, ".") && id[0] != '_' {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return fmt.Sprintf("mcp-%s-%x", strings.ReplaceAll(id[:min(len(id), 48)], ".", "-"), sum[:5])
}

func server(s *schema.State, e schema.Extra) mcpServer {
	m := mcpServer{Name: serverName(e.ID)}
	if e.Source == "http" {
		m.URL = e.Target
		return m
	}
	c := resolve(s, e.Target, e.Entry, e.Runtime, e.Args)
	m.Command, m.Args = c.path, c.args
	return m
}

func pluginVersion(s *schema.State) string { return fmt.Sprintf("1.0.%d", s.InstalledAt.UnixMilli()) }

func pluginJSON(s *schema.State) ([]byte, error) {
	list := make([]mcpServer, 0, len(s.MCPs))
	for _, e := range s.MCPs {
		list = append(list, server(s, e))
	}
	return json.MarshalIndent(map[string]any{
		"manifestVersion": 2, "execution": "declarative", "id": pluginID,
		"name": "OrcaBox MCP Bundle", "version": pluginVersion(s),
		"engines":     map[string]string{"orca": ">=1.4.276"},
		"contributes": map[string]any{"mcpServers": list},
	}, "", "  ")
}

func WritePlugin(stage string, s *schema.State) error {
	data, err := pluginJSON(s)
	if err != nil {
		return err
	}
	dir := filepath.Join(stage, PluginDir)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, pluginFile), data, 0600)
}

type pluginGrants struct {
	Execution            string
	ExecutionDescription string
	Capabilities         []json.RawMessage
	Contributions        []struct{ Kind, Name string }
	Replacements         []struct{ Command, Action string }
}

type pluginRecord struct {
	PluginKey, Version, Status string
	IsDev, NeedsReconsent      bool
	Source                     struct{ Kind, Reference, ContentHash string }
}

type reply struct {
	OK     bool
	Result struct {
		Valid  bool
		Plugin struct {
			PluginKey, Version, Name string
			NeedsApproval            bool
			Grants                   pluginGrants
		}
		PluginKey, Version string
		Plugins            []pluginRecord
		ContentHash        string
		FileCount          int
		Servers            []struct{ Name, PluginKey string }
	}
	Error struct {
		Code string
		Data struct {
			PluginKey, Action, Version, ContentIdentity, ApprovalFingerprint string
			IsDev                                                            bool
			Grants                                                           pluginGrants
		}
	}
}

type cli func(...string) (reply, error)

// Register installs only the generated local declarative plugin. A grant is
// accepted only for that exact inspected file and the requested MCP servers.
func Register(ctx context.Context, exe string, s *schema.State, key string) error {
	return register(pluginCLI(ctx, exe, s, Env(s, key)), s)
}

func pluginCLI(ctx context.Context, exe string, s *schema.State, env []string) cli {
	return func(args ...string) (reply, error) {
		var res reply
		timeout, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		if len(args) < 2 || args[1] != "inspect" {
			args = append(args, "--environment", "local")
		}
		cmd := exec.CommandContext(timeout, exe, append(args, "--json")...)
		cmd.WaitDelay = time.Second
		cmd.Env = env
		cmd.Dir = s.InstallDir
		HideWindow(cmd)
		var out limitedOutput
		cmd.Stdout = &out
		err := cmd.Run()
		if json.Unmarshal(out.Bytes(), &res) != nil || !res.OK && err == nil {
			return res, errors.New("Orca 没有返回可识别的结果")
		}
		return res, err
	}
}

func register(run cli, s *schema.State) error {
	dir := filepath.Join(s.InstallDir, PluginDir)
	expected, err := pluginJSON(s)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(dir, pluginFile))
	if err != nil || !bytes.Equal(data, expected) {
		return errors.New("插件文件被更改，已停止授权")
	}
	check, err := run("plugin", "inspect", dir)
	p := check.Result
	if err != nil || !check.OK || !p.Valid || p.Plugin.PluginKey != pluginKey || p.Plugin.Version != pluginVersion(s) || p.FileCount != 1 || len(p.ContentHash) != 64 {
		return errors.New("Orca 未通过扩展检查，请检查 MCP 配置与工作台版本")
	}
	if _, err = run("open"); err != nil {
		return errors.New("Orca 尚未就绪，请打开工作台后重新安装扩展")
	}
	if _, err = run("plugin", "system", "on"); err != nil {
		return errors.New("Orca 未启用插件，请检查团队策略或插件设置")
	}
	res, err := run("plugin", "install", dir)
	if err != nil && res.Error.Code == "approval_required" {
		a := res.Error.Data
		token := a.ApprovalFingerprint
		_, parseErr := hex.DecodeString(strings.TrimPrefix(token, "ap1-"))
		valid := a.PluginKey == pluginKey && a.Action == "install" && a.Version == pluginVersion(s) &&
			!a.IsDev && a.ContentIdentity == p.ContentHash && a.Grants.Execution == "declarative" &&
			len(a.Grants.Capabilities) == 0 && len(a.Grants.Contributions) == len(s.MCPs) &&
			len(token) == 36 && strings.HasPrefix(token, "ap1-") && parseErr == nil
		expectedNames := make(map[string]bool, len(s.MCPs))
		for _, e := range s.MCPs {
			expectedNames[serverName(e.ID)] = true
		}
		for _, item := range a.Grants.Contributions {
			if item.Kind != "mcpServers" || (item.Name != "" && !expectedNames[item.Name]) {
				valid = false
			}
			delete(expectedNames, item.Name)
		}
		if !valid {
			return errors.New("Orca 返回的插件权限与安装内容不一致，已停止自动授权")
		}
		_, err = run("plugin", "install", dir, "--approve", token)
	}
	if err != nil {
		return errors.New("工作台未接入本地插件，请在 Orca 中检查插件权限")
	}
	list, err := run("mcp", "list")
	if err != nil {
		return errors.New("未能确认工作台中的 MCP 列表，请检查 Orca 设置")
	}
	names := map[string]bool{}
	for _, item := range list.Result.Servers {
		if item.PluginKey == pluginKey {
			names[item.Name] = true
		}
	}
	for _, e := range s.MCPs {
		if !names[serverName(e.ID)] {
			return fmt.Errorf("请在 Orca 的 MCP 设置中确认 %s 是否已启用", e.Name)
		}
	}
	if len(names) > len(s.MCPs) {
		return errors.New("工作台中的 MCP 列表尚未刷新，请重新启动 Orca")
	}
	return nil
}
