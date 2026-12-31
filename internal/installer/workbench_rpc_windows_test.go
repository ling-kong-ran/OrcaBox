package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orcabox/internal/bridge"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
	"orcabox/recipes"
)

// Exercise the entire handoff from a hidden workbench to a new process at the
// same path. Only the two ends (a signed application and its RPC handlers) are
// fixtures. The process checks, named pipe, credential lookup and RPC are real.
func TestWorkbenchRestartThenSync(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { testWorkbenchScope(t, false, false) })
	t.Run("shared HTTP gateway", func(t *testing.T) { testWorkbenchScope(t, false, true) })
	t.Run("retained assistants", func(t *testing.T) { testWorkbenchScope(t, true, false) })
}

func testWorkbenchScope(t *testing.T, scoped, shared bool) {
	profile := isolatedServiceProfile(t)
	current := stopFixtureApp(t)
	old := startStopFixture(t, current.gui, "tray")
	s := &schema.State{InstallDir: t.TempDir(), Gateway: "https://gateway.invalid/v1", Model: "team/标准名", GatewaySync: gatewayFailed}
	s.Agents = []schema.Agent{
		{ID: "claude-code", Command: "claude"}, {ID: "pi", Command: "pi"}, {ID: "codex", Command: "codex"},
	}
	if shared {
		s.AllAgentSettings = true
		s.Agents = s.Agents[1:2]
		s.ServiceAgentIDs = []string{"pi"}
		s.Models = []string{s.Model, "org/other"}
		s.Gateway = "http://gateway.invalid/internal/v1"
	}
	must(t, bridge.PrepareCredential(s, "fixture-key"))
	dir := filepath.Join(profile, "orca")
	must(t, os.Mkdir(dir, 0700))
	// A stale record must not receive credentials or permanently block the next process.
	put(t, filepath.Join(dir, "orca-runtime.json"), "{}")
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	var output bytes.Buffer
	cmd := exec.CommandContext(ctx, current.gui, "-test.run=^TestWorkbenchMockRuntime$")
	cmd.Dir = profile
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "ORCABOX_RPC_TEST=" + profile, "GORACE=atexit_sleep_ms=0"}
	if scoped {
		cmd.Env = append(cmd.Env, "ORCABOX_TEST_RETAIN_OTHERS=1")
		s.ServiceAgentIDs = []string{"pi"}
	}
	if shared {
		cmd.Env = append(cmd.Env, "ORCABOX_TEST_SHARED=1")
	}
	cmd.Stdout, cmd.Stderr = &output, &output
	err := restartPinnedWorkbench(ctx, current.gui, time.Now(), 2*time.Second, 100*time.Millisecond, func() error {
		assertStopFixture(t, old, false)
		if err := cmd.Start(); err != nil {
			return err
		}
		if err := confirmWorkbenchStarted(ctx, current.gui, 3*time.Second); err != nil {
			cancel()
			_ = cmd.Wait()
			return err
		}
		syncAgentSettings(ctx, s, current.gui, true)
		return cmd.Wait()
	})
	if shared {
		backups, err := filepath.Glob(filepath.Join(profile, "OrcaBox", "config-backups", "*", "orca", "agentDefaultEnv.json"))
		must(t, err)
		if len(backups) != 1 {
			t.Fatal("missing original environment backup")
		}
		var prior map[string]map[string]string
		must(t, json.Unmarshal([]byte(content(t, backups[0])), &prior))
		if prior["claude"]["CLAUDE_CODE_OAUTH_TOKEN"] != "previous-user-login" || prior["claude"]["KEEP"] != "" || prior["other"] != nil || prior["claude"]["ANTHROPIC_AUTH_TOKEN"] != "" {
			t.Fatal("wrong environment backup scope")
		}
	}
	if err != nil || s.GatewaySync != gatewaySynced || s.OrcaModel != s.Model {
		t.Fatalf("restart and sync: %v (%s), %s", err, s.GatewaySync, output.String())
	}
}

func TestWorkbenchMockRuntime(t *testing.T) {
	profile := os.Getenv("ORCABOX_RPC_TEST")
	if profile == "" {
		return
	}
	cwd, err := os.Getwd()
	must(t, err)
	if cwd != profile || filepath.Base(os.Args[0]) != "OrcaBoxStopTestSample.exe" {
		t.Fatal("expected private workbench fixture")
	}
	ln, kind, addr := listenOrcaTestPeer(t)
	defer time.AfterFunc(8*time.Second, func() { _ = ln.Close() }).Stop()
	time.Sleep(250 * time.Millisecond) // the process starts before its runtime
	must(t, localfs.AtomicJSON(filepath.Join(profile, "orca", "orca-runtime.json"), map[string]any{
		"runtimeId": "restarted", "pid": os.Getpid(), "authToken": "private-test-token",
		"transports": []map[string]string{{"kind": kind, "endpoint": addr}},
	}))

	env := map[string]map[string]string{"claude": {"KEEP": "user"}, "other": {"KEEP": "untouched"}}
	choices := map[string]map[string]string{}
	want := map[string]string{"claude": "team/标准名", "pi": "orcabox/team/标准名", "codex": "team/标准名"}
	scoped := os.Getenv("ORCABOX_TEST_RETAIN_OTHERS") == "1"
	if scoped {
		env["codex"] = map[string]string{"OPENAI_API_KEY": "personal"}
		choices["claude"] = map[string]string{"model": "custom"}
		want = map[string]string{"pi": "orcabox/team/标准名"}
	}
	shared := os.Getenv("ORCABOX_TEST_SHARED") == "1"
	if shared {
		env["claude"]["ANTHROPIC_API_KEY"] = "old"
		env["claude"]["CLAUDE_CODE_OAUTH_TOKEN"] = "previous-user-login"
		var agents []struct{ ID string }
		must(t, json.Unmarshal(recipes.OrcaAgents, &agents))
		for _, a := range agents {
			want[a.ID] = ""
		}
	}
	userArgs := map[string]string{"claude": "--verbose", "other": "--untouched"}
	methods := []string{
		"settings.get", // temporary readiness failure
		"settings.get", "settings.get", "settings.update", "settings.mutateAgentLaunch", "settings.get",
		"settings.getAgentLaunch",
	}
	for range want {
		methods = append(methods, "settings.mutateAgentLaunch")
	}
	methods = append(methods, "settings.getAgentLaunch")
	for i, method := range methods {
		conn, err := ln.Accept()
		must(t, err)
		must(t, conn.SetDeadline(time.Now().Add(3*time.Second)))
		var req struct {
			ID, Method, AuthToken string
			Params                struct {
				AgentDefaultEnv          map[string]map[string]string
				Type, Agent, Name, Value string
				UserArgs                 *string
				Patch                    struct{ Model string }
			}
		}
		must(t, json.NewDecoder(conn).Decode(&req))
		if req.AuthToken != "private-test-token" || req.Method != method || req.ID == "" {
			t.Fatal("unexpected local settings request", i)
		}
		p := req.Params
		settings := map[string]any{}
		switch method {
		case "settings.update":
			env = p.AgentDefaultEnv
		case "settings.mutateAgentLaunch":
			switch p.Type {
			case "environment-set":
				if p.Value == "" || env[p.Agent][p.Name] != p.Value {
					t.Fatal("uncommitted environment")
				}
				settings["environmentNames"] = map[string][]string{p.Agent: {p.Name}}
			case "launch-choices":
				if p.UserArgs != nil {
					userArgs[p.Agent] = *p.UserArgs
				}
				choices[p.Agent] = map[string]string{"model": p.Patch.Model}
			default:
				t.Fatal("unexpected mutation type")
			}
		}
		if method == "settings.get" || method == "settings.update" {
			settings["agentDefaultEnv"] = env
		} else {
			settings["agentChoices"] = map[string]any{"defaults": choices, "userArgs": userArgs}
		}
		reply := map[string]any{"id": req.ID, "ok": i != 0, "_meta": map[string]string{"runtimeId": "restarted"}}
		if i == 0 {
			reply["error"] = map[string]string{"code": "runtime_unavailable", "message": "not ready"}
		} else {
			reply["result"] = map[string]any{"settings": settings}
		}
		must(t, json.NewEncoder(conn).Encode(reply))
		must(t, conn.Close())
	}
	if env["claude"]["KEEP"] != "user" || env["other"]["KEEP"] != "untouched" {
		t.Fatal("overwrote unrelated values")
	}
	if scoped && (len(env["claude"]) != 1 || len(env["codex"]) != 1 || env["codex"]["OPENAI_API_KEY"] != "personal" ||
		choices["claude"]["model"] != "custom" || choices["codex"] != nil) {
		t.Fatal("restart changed settings for a retained assistant")
	}
	if shared {
		if !strings.HasPrefix(userArgs["claude"], "--settings \"") ||
			userArgs["claude"] != userArgs["claude-agent-teams"]+" --verbose" ||
			!strings.HasSuffix(userArgs["claude-agent-teams"], "/OrcaBox/launch/claude-code.json\"") ||
			len(userArgs) != 3 || userArgs["other"] != "--untouched" {
			t.Fatal("incorrect launch file or changed unrelated arguments")
		}
		for id := range want {
			if len(env[id]) == 0 || choices[id]["model"] == "" {
				t.Fatal("missing workbench target", id)
			}
		}
		for _, id := range []string{"claude", "claude-agent-teams"} {
			if env[id]["ANTHROPIC_AUTH_TOKEN"] != "fixture-key" || env[id]["ANTHROPIC_BASE_URL"] != "http://gateway.invalid/internal" || env[id]["ANTHROPIC_API_KEY"] != "" || env[id]["CLAUDE_CODE_OAUTH_TOKEN"] != "" ||
				env[id]["CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY"] != "1" || choices[id]["model"] != "team/标准名" {
				t.Fatal("missing direct HTTP route", id)
			}
		}
		for _, id := range []string{"opencode", "opencode2"} {
			if env[id]["ORCABOX_API_KEY"] != "fixture-key" || choices[id]["model"] != "orcabox/team/标准名" {
				t.Fatal("wrong OpenCode gateway")
			}
		}
		if choices["other"] != nil || len(env["other"]) != 1 {
			t.Fatal("unknown agent received gateway")
		}
		return
	}
	for id, model := range want {
		if env[id]["OPENAI_BASE_URL"] != "https://gateway.invalid/v1" || env[id]["OPENAI_API_KEY"] != "fixture-key" ||
			env[id]["ANTHROPIC_BASE_URL"] != "https://gateway.invalid" || env[id]["ANTHROPIC_AUTH_TOKEN"] != "fixture-key" ||
			choices[id]["model"] != model {
			t.Error("incomplete launch settings", id)
		}
	}
}
