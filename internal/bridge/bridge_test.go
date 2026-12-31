package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"orcabox/internal/schema"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func tempProfile(t *testing.T) string {
	t.Helper()
	// macOS exposes its temporary root through /var, a link to /private/var.
	// Keep the synthetic home on its physical path, like a real user profile.
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	home := filepath.Join(root, "用户 目录")
	must(t, os.MkdirAll(home, 0700))
	for _, name := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(name, home)
	}
	return home
}

func sample(t *testing.T) *schema.State {
	t.Helper()
	s := &schema.State{InstallDir: filepath.Join(t.TempDir(), "中文 助手 & Orca Box"), InstalledAt: time.Now().UTC(), Gateway: "https://gateway.test/v1"}
	s.Runtimes = map[string]schema.Payload{"node": {Path: "runtimes/node", Entry: "node"}}
	s.Agents = []schema.Agent{{ID: "codex", Command: "codex", Entry: "cli.js", Path: "agents/codex", Runtime: "node"}}
	s.MCPs = []schema.Extra{
		{Kind: "mcp", Source: "http", ID: "wiki", Name: "内网知识库", Target: "https://wiki.test/mcp"},
		{Kind: "mcp", Source: "local", ID: "node.tool", Name: "文档助手", Target: "mcps/user/files", Entry: "main.js", Runtime: "node", Args: []string{"--stdio"}},
	}
	s.Skills = []schema.Extra{{Kind: "skill", Source: "local", ID: "writing", Name: "写作", Target: "skills/user/writing", User: true}}
	must(t, os.MkdirAll(s.InstallDir, 0700))
	return s
}

func TestSecretIsolationAndEnvironment(t *testing.T) {
	home := tempProfile(t)
	state := sample(t)
	key := "private-key-a"
	must(t, SaveKey(state.InstallDir, key))
	must(t, SaveKey(state.InstallDir, ""))
	path, err := keyFile(state.InstallDir)
	must(t, err)
	if rel, err := filepath.Rel(home, path); err != nil || !filepath.IsLocal(rel) {
		t.Fatal("credentials outside private profile")
	}
	data, err := ReadKey(state.InstallDir)
	must(t, err)
	if data != key {
		t.Fatal("key not preserved")
	}
	if key, err := ReadKey(state.InstallDir + "-other"); key != "" || err != nil {
		t.Fatal("key leaked across installations")
	}
	t.Setenv("ORCA_PAIRING_CODE", "unrelated")
	t.Setenv("ORCA_ENVIRONMENT", "another-host")
	t.Setenv("OPENAI_API_KEY", "old-key")
	env := Env(state, key)
	for _, item := range []string{"OPENAI_API_KEY=" + key, "ANTHROPIC_AUTH_TOKEN=" + key, "OPENAI_BASE_URL=" + state.Gateway, "ANTHROPIC_BASE_URL=https://gateway.test", "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST=1"} {
		if !slices.Contains(env, item) {
			t.Errorf("missing %s", strings.Split(item, "=")[0])
		}
	}
	for _, item := range []string{"ORCA_PAIRING_CODE=unrelated", "ORCA_ENVIRONMENT=another-host", "OPENAI_API_KEY=old-key"} {
		if slices.Contains(env, item) {
			t.Fatal("wrong launch context")
		}
	}
	if os.Getenv("OPENAI_API_KEY") != "old-key" {
		t.Fatal("mutated process globals")
	}
	must(t, SaveKey(state.InstallDir, "replacement"))
	if err := SaveKey(state.InstallDir, "bad\nvalue"); err == nil {
		t.Fatal("accepted multiline key")
	}
	if got, err := ReadKey(state.InstallDir); err != nil || got != "replacement" {
		t.Fatal("key replacement failed")
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(path)
		must(t, err)
		if st.Mode().Perm() != 0600 {
			t.Fatalf("insecure secret permissions: %v", st.Mode())
		}
	}
}

func TestSkillLinksRespectManualDirectoriesAndRollback(t *testing.T) {
	home := tempProfile(t)
	s := sample(t)
	s.Agents = nil
	s.InstallDir = filepath.Join(home, "OrcaBox")
	target := filepath.Join(s.InstallDir, s.Skills[0].Target)
	must(t, os.MkdirAll(target, 0700))
	must(t, os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("new"), 0600))
	manual := filepath.Join(home, ".claude", "skills", "writing")
	must(t, os.MkdirAll(manual, 0700))
	must(t, os.WriteFile(filepath.Join(manual, "SKILL.md"), []byte("old"), 0600))
	for i := 0; i < 2; i++ {
		if warnings := SyncTeamFiles(home, s, nil, false); len(warnings) != 1 || !strings.Contains(warnings[0], manual) {
			t.Fatalf("unexpected skill warnings %v", warnings)
		}
	}
	for _, folder := range []string{".cursor", ".agents", ".kiro", ".hermes"} {
		link := filepath.Join(home, folder, "skills", "writing")
		if !sameLink(link, target) {
			t.Fatalf("missing skill link %s", link)
		}
		file, err := os.ReadFile(filepath.Join(link, "SKILL.md"))
		must(t, err)
		if string(file) != "new" {
			t.Fatal("link points to wrong target")
		}
	}
	next := *s
	next.Skills = nil
	if warnings := SyncTeamFiles(home, &next, s, false); len(warnings) > 0 {
		t.Fatal(warnings)
	}
	for _, folder := range []string{".cursor", ".agents", ".kiro", ".hermes"} {
		if _, err := os.Lstat(filepath.Join(home, folder, "skills", "writing")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("rollback left an obsolete link")
		}
	}
	data, err := os.ReadFile(filepath.Join(manual, "SKILL.md"))
	must(t, err)
	if string(data) != "old" {
		t.Fatal("overwrote manual skill")
	}
	if _, err = os.Stat(filepath.Join(target, "SKILL.md")); err != nil {
		t.Fatal("unlink removed source content")
	}
}

func TestPluginApprovalAndInventory(t *testing.T) {
	s := sample(t)
	must(t, WritePlugin(s.InstallDir, s))
	plugin, err := os.ReadFile(filepath.Join(s.InstallDir, PluginDir, pluginFile))
	must(t, err)
	if !strings.Contains(string(plugin), "mcpServers") || strings.Contains(string(plugin), "npx") || strings.Contains(string(plugin), "gateway.test") {
		t.Fatal("wrong plugin content")
	}
	for _, where := range []string{"normal", "bad hash", "bad grant", "wrong name", "wrong key", "inventory mismatch", "already approved"} {
		t.Run(where, func(t *testing.T) {
			const fingerprint = "ap1-12345678901234567890123456789012"
			hash := strings.Repeat("8", 64)
			approved := false
			run := func(args ...string) (reply, error) {
				r := reply{OK: true}
				command := strings.Join(args[:min(len(args), 2)], " ")
				switch command {
				case "plugin inspect":
					r.Result.Valid = true
					r.Result.Plugin.PluginKey = pluginKey
					r.Result.Plugin.Version = pluginVersion(s)
					r.Result.FileCount = 1
					r.Result.ContentHash = hash
				case "plugin install":
					if len(args) == 5 {
						if args[3] != "--approve" || args[4] != fingerprint {
							t.Fatal("did not use the reviewed fingerprint")
						}
						approved = true
						return r, nil
					}
					if where == "already approved" {
						return r, nil
					}
					r.OK = false
					r.Error.Code = "approval_required"
					a := &r.Error.Data
					a.PluginKey = pluginKey
					a.ApprovalFingerprint = fingerprint
					a.Action = "install"
					a.Version = pluginVersion(s)
					a.ContentIdentity = hash
					a.Grants.Execution = "declarative"
					for _, e := range s.MCPs {
						a.Grants.Contributions = append(a.Grants.Contributions, struct{ Kind, Name string }{"mcpServers", serverName(e.ID)})
					}
					switch where {
					case "bad hash":
						a.ContentIdentity = "wrong"
					case "bad grant":
						a.Grants.Capabilities = []json.RawMessage{[]byte("{}")}
					case "wrong name":
						a.Grants.Contributions[0].Name = "another-service"
					case "wrong key":
						a.PluginKey = "other.plugin"
					}
					return r, errors.New("needs approval")
				case "mcp list":
					key := pluginKey
					if where == "inventory mismatch" {
						key = "another.plugin"
					}
					for _, e := range s.MCPs {
						r.Result.Servers = append(r.Result.Servers, struct{ Name, PluginKey string }{serverName(e.ID), key})
					}
				case "open", "plugin system":
				default:
					t.Fatal("unexpected command", command)
				}
				return r, nil
			}
			err := register(run, s)
			if (err == nil) != (where == "normal" || where == "already approved") {
				t.Fatalf("wrong outcome: %v", err)
			}
			if approved != (where == "normal" || where == "inventory mismatch") {
				t.Fatalf("wrong approval state %v", approved)
			}
		})
	}
	must(t, os.WriteFile(filepath.Join(s.InstallDir, PluginDir, pluginFile), []byte("{}"), 0600))
	if register(func(...string) (reply, error) { t.Fatal("CLI must not see a changed plugin"); return reply{}, nil }, s) == nil {
		t.Fatal("accepted altered plugin")
	}
}

// Opt-in static validation against the installed Orca CLI. inspect is offline
// and never starts the application or installs/enables any plugin.
func TestInstalledOrcaInspect(t *testing.T) {
	exe := os.Getenv("ORCABOX_TEST_ORCA")
	if exe == "" {
		t.Skip("set ORCABOX_TEST_ORCA to run offline CLI validation")
	}
	s := sample(t)
	must(t, WritePlugin(s.InstallDir, s))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "plugin", "inspect", filepath.Join(s.InstallDir, PluginDir), "--json")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Orca rejected generated plugin: %v %s", err, out)
	}
	var res reply
	must(t, json.Unmarshal(out, &res))
	p := res.Result
	if !res.OK || !p.Valid || p.Plugin.PluginKey != pluginKey || p.Plugin.Version != pluginVersion(s) || p.FileCount != 1 || len(p.ContentHash) != 64 {
		t.Fatalf("unexpected plugin inspection %s", out)
	}
}

// Spawn this test binary in a temporary installation as a tiny offline agent
// and as a stdio MCP peer. No user CLI, network service or shell profile runs.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "orcabox-test-peer.exe" {
		if len(os.Args) > 1 && os.Args[1] != "--check-env" && (os.Getenv("SAMPLE_PRIVATE_TOKEN") != "" || os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("ORCA_PAIRING_CODE") != "") {
			os.Exit(4)
		}
		if len(os.Args) > 1 && os.Args[1] == "--version" {
			fmt.Println("v1.2.3")
			os.Exit(0)
		}
		if len(os.Args) > 1 && os.Args[1] == "--check-env" {
			if os.Getenv("OPENAI_API_KEY") == "k-private" && os.Getenv("ANTHROPIC_AUTH_TOKEN") == "k-private" && os.Getenv("OPENAI_BASE_URL") == "https://gateway.test/v1" && os.Getenv("ANTHROPIC_BASE_URL") == "https://gateway.test" && os.Getenv("CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST") == "1" {
				fmt.Println("OK")
				os.Exit(0)
			}
			os.Exit(3)
		}
		input := bufio.NewScanner(os.Stdin)
		if !input.Scan() {
			os.Exit(2)
		}
		var request struct {
			Method string
			ID     int
		}
		if json.Unmarshal(input.Bytes(), &request) == nil && request.Method == "initialize" && request.ID == 1 {
			fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestAgentLaunchAndStdioHealthCheck(t *testing.T) {
	tempProfile(t)
	t.Setenv("SAMPLE_PRIVATE_TOKEN", "sensitive")
	t.Setenv("OPENAI_API_KEY", "dummy-key")
	s := sample(t)
	name, err := os.Executable()
	must(t, err)
	in, err := os.Open(name)
	must(t, err)
	defer in.Close()
	peer := filepath.Join(s.InstallDir, "agents", "test", "orcabox-test-peer.exe")
	must(t, os.MkdirAll(filepath.Dir(peer), 0700))
	out, err := os.OpenFile(peer, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	must(t, err)
	_, err = io.Copy(out, in)
	must(t, err)
	must(t, out.Close())
	s.Agents = []schema.Agent{{ID: "test", Command: "sample-agent", Name: "test", Path: "agents/test", Entry: "orcabox-test-peer.exe"}}
	s.MCPs[1].Target = "agents/test"
	s.MCPs[1].Runtime = ""
	s.MCPs[1].Entry = "orcabox-test-peer.exe"
	must(t, SaveKey(s.InstallDir, "k-private"))
	must(t, WriteLaunchers(s.InstallDir, s))
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd.exe", "/d", "/c", "sample-agent.cmd", "--check-env")
	} else {
		cmd = exec.Command(filepath.Join(s.InstallDir, "bin", "sample-agent"), "--check-env")
	}
	cmd.Dir = filepath.Join(s.InstallDir, "bin")
	data, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(data)) != "OK" {
		t.Fatalf("launcher did not pass credentials: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	messages := 0
	if warnings := Verify(ctx, s, func(string) { messages++ }); len(warnings) > 0 || messages != 2 {
		t.Fatalf("expected both probes, got %d %v", messages, warnings)
	}
	s.Agents[0].Entry = "missing"
	s.MCPs[1].Entry = "missing"
	if warnings := Verify(ctx, s, func(string) {}); len(warnings) != 2 {
		t.Fatal("expected two missing entry warnings", warnings)
	}
}
