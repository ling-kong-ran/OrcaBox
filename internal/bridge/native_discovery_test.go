//go:build windows && amd64

package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orcabox/internal/schema"
)

// Simulate an intranet machine with a stale local profile and a ZIP that
// omitted this CLI. Use Orca's actual list_models and stream-json formats
// without a signed-in Claude account, including the non-default choice.
func TestNativeSharedHTTPGateway(t *testing.T) {
	name := os.Getenv("ORCABOX_NATIVE_CLI_ZIP")
	if name == "" {
		t.Skip("provide the trusted Windows CLI fixture")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	extractNativeCLIs(t, name, root)
	exe := filepath.Join(root, nativeClaude)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("outbound request outside the configured gateway")
		http.Error(w, "offline", http.StatusForbidden)
	}))
	defer proxy.Close()
	base := nativeSmokeEnv(t, root, proxy.URL)
	for _, r := range nativeRules() {
		for _, n := range r.RejectEnv {
			t.Setenv(n, "")
		}
		for _, f := range r.Files {
			if f.HomeEnv != "" {
				t.Setenv(f.HomeEnv, "")
			}
		}
	}
	models := []string{"tenant-a/code", "tenant-b/code", "team/group/custom-3"}
	var current atomic.Value
	current.Store(models[1])
	var received atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+nativeKey {
			t.Error("missing gateway bearer token")
			http.Error(w, "auth", 401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /internal/ai/v1/models":
			w.Header().Set("Content-Type", "application/json")
			items := []map[string]string{}
			for _, id := range models {
				items = append(items, map[string]string{"id": id, "type": "model", "display_name": id})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": items, "has_more": false})
		case "POST /internal/ai/v1/messages":
			var body struct{ Model string }
			if json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&body) != nil || body.Model != current.Load().(string) {
				t.Error("gateway received wrong model")
				http.Error(w, "wrong model", 400)
				return
			}
			received.Add(1)
			nativeSmokeReply(w, true, body.Model)
		default:
			t.Error("wrong gateway endpoint")
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	s := &schema.State{InstallDir: root, Gateway: server.URL + "/internal/ai/v1", Models: models, Model: models[1], CatalogReady: true, AllAgentSettings: true}
	old := filepath.Join(os.Getenv("USERPROFILE"), ".claude", "settings.json")
	writeChatFixture(t, old, `{"model":"old/default","availableModels":["old/default"],"modelPicker":{"options":[{"model":"old/default"}]},"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:1","CLAUDE_CODE_OAUTH_TOKEN":"stale"}}`)
	s.NativeConfig = InstallNativeConfig(s, nativeKey)
	if n := s.NativeConfig; n == nil || !slices.Contains(n.CatalogApplied, "Claude Code") || !n.BackedUp {
		t.Fatal("stale settings not migrated")
	}
	agent := catalogAgents()["claude-code"]
	env, err := mergeOrcaEnv(orcaAgentsEnv{"claude": {"ANTHROPIC_API_KEY": "old", "CLAUDE_CODE_OAUTH_TOKEN": "stale", "ANTHROPIC_CUSTOM_HEADERS": "Authorization: stale"}}, []string{"claude"}, s.Gateway, nativeKey, map[string]*launchProfile{"claude": catalogProfile(s, agent)}, true)
	must(t, err)
	child := launchEnv(s, nativeKey, base, filepath.Join(os.Getenv("SystemRoot"), "System32"))
	for k, v := range env["claude"] {
		child = append(child, k+"="+v)
	}
	for _, separate := range []bool{false, true} {
		args := []string{}
		env := slices.Clone(child)
		if separate {
			other := filepath.Join(root, "Orca account")
			must(t, os.MkdirAll(other, 0700))
			env = append(env, "CLAUDE_CONFIG_DIR="+other)
			flags, err := catalogArguments(s, agent, "")
			must(t, err)
			name, err := launchCatalogPath(agent.ID)
			must(t, err)
			if flags != "--settings \""+filepath.ToSlash(name)+"\"" {
				t.Fatal("wrong profile launch arguments")
			}
			args = []string{"--settings", filepath.ToSlash(name)}
		}
		smokeClaudeCatalog(t, exe, env, s, args...)
		for _, m := range []string{s.Model, models[2]} {
			current.Store(m)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			cmd := exec.CommandContext(ctx, exe, "--setting-sources", "user", "--no-session-persistence", "--strict-mcp-config", "--tools", "", "--disable-slash-commands")
			cmd.Args = append(cmd.Args, args...)
			cmd.Dir = os.Getenv("USERPROFILE")
			cmd.Env = append(slices.Clone(env), "CLAUDE_CODE_ENTRYPOINT=orca")
			HideWindow(cmd)
			cmd.WaitDelay = 2 * time.Second
			smokeClaudeStream(t, cmd, m)
			cancel()
		}
	}
	if received.Load() != 4 {
		t.Fatal("expected one authenticated request per selection")
	}
}

// Use the same control request as an Orca model picker, including its
// resolved "default" alias. A built-in fallback would otherwise look like
// a successful listing even though every item fails on the chosen gateway.
func smokeClaudeCatalog(t *testing.T, binary string, env []string, s *schema.State, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if len(args) == 0 {
		args = []string{"--settings", "{\"disableAllHooks\":true}"}
	}
	cmd := exec.CommandContext(ctx, binary, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--strict-mcp-config", "--setting-sources", "user", "--no-session-persistence")
	cmd.Args = append(cmd.Args, args...)
	HideWindow(cmd)
	cmd.Dir = os.Getenv("USERPROFILE")
	cmd.Env = append(slices.Clone(env), "CLAUDE_CODE_ENTRYPOINT=orca")
	cmd.WaitDelay = 3 * time.Second
	cmd.Stdin = strings.NewReader(`{"type":"control_request","request_id":"discover","request":{"subtype":"list_models"}}
`)
	out, err := cmd.Output()
	must(t, err)
	decoder := json.NewDecoder(bytes.NewReader(out))
	for {
		var frame struct {
			Response struct {
				ID       string `json:"request_id"`
				Response struct {
					Models []struct{ Value, ResolvedModel string }
				}
			}
		}
		if decoder.Decode(&frame) != nil {
			t.Fatal("missing model discovery response")
		}
		if frame.Response.ID != "discover" {
			continue
		}
		seen := map[string]bool{}
		for _, row := range frame.Response.Response.Models {
			if row.Value == "default" {
				if row.ResolvedModel != s.Model {
					t.Fatal("unexpected default alias")
				}
				continue
			}
			if !slices.Contains(s.Models, row.Value) || seen[row.Value] {
				t.Fatal("unexpected native model")
			}
			seen[row.Value] = true
		}
		if len(seen) != len(s.Models) {
			t.Fatalf("only %d of %d models in the picker", len(seen), len(s.Models))
		}
		return
	}
}

// Opt-in test, using a pinned CLI under a fresh home with a synthetic key.
// No account, real endpoint, plugin or user session is opened.
func pinnedNativeCLI(t *testing.T, env string) string {
	t.Helper()
	exe, digest := os.Getenv(env+"_EXE"), os.Getenv(env+"_SHA256")
	if exe == "" {
		t.Skipf("provide %s_EXE and %s_SHA256", env, env)
	}
	if !filepath.IsAbs(exe) || len(digest) != sha256.Size*2 {
		t.Fatal("supply a trusted CLI digest")
	}
	f, err := os.Open(exe)
	must(t, err)
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	must(t, err)
	if !strings.EqualFold(fmt.Sprintf("%x", h.Sum(nil)), digest) {
		t.Fatal("unexpected CLI")
	}
	return exe
}

func TestNativeCodexCatalog(t *testing.T) {
	exe := pinnedNativeCLI(t, "ORCABOX_NATIVE_CODEX")
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("unexpected outgoing traffic")
		http.Error(w, "offline", http.StatusForbidden)
	}))
	defer proxy.Close()
	env := nativeSmokeEnv(t, root, proxy.URL)
	home := filepath.Join(os.Getenv("USERPROFILE"), ".codex")
	t.Setenv("CODEX_HOME", home)
	env = append(env, "CODEX_HOME="+home, "CODEX_DISABLE_UPDATE_CHECK=1", "CODEX_OTEL_ENABLED=0")
	s := &schema.State{InstallDir: root, Gateway: "http://127.0.0.1:1/v1", Models: []string{"team/one", "alpha/group/name", "another/one"}}
	s.Agents = []schema.Agent{{ID: "codex", Command: "codex"}}
	for _, selected := range []string{s.Models[1], s.Models[2]} {
		s.Model = selected
		s.NativeConfig = ApplyNativeConfig(s, nativeKey)
		if s.NativeConfig == nil || len(s.NativeConfig.CatalogApplied) != 1 {
			t.Fatal("catalog publication failed")
		}
		func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "app-server", "--listen", "stdio://")
			HideWindow(cmd)
			cmd.Dir = root
			cmd.Env = env
			cmd.WaitDelay = 3 * time.Second
			in, err := cmd.StdinPipe()
			must(t, err)
			out, err := cmd.StdoutPipe()
			must(t, err)
			must(t, cmd.Start())
			defer func() { _ = in.Close(); cancel(); _ = cmd.Wait() }()
			decoder := json.NewDecoder(out)
			_, err = io.WriteString(in, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"test_orcabox","version":"0.1.2"},"capabilities":{"experimentalApi":true}}}
`)
			must(t, err)
			for {
				var response struct {
					ID     int
					Error  any
					Result struct {
						Data []struct {
							ID, DisplayName string
							IsDefault       bool
						}
					}
				}
				if decoder.Decode(&response) != nil || response.Error != nil {
					t.Fatal("catalog RPC failed")
				}
				if response.ID == 1 {
					_, err = io.WriteString(in, `{"method":"initialized","params":{}}
{"id":2,"method":"model/list","params":{"includeHidden":false,"limit":100}}
`)
					must(t, err)
					continue
				}
				if response.ID != 2 {
					continue
				}
				var got []string
				for _, row := range response.Result.Data {
					if row.DisplayName != row.ID || row.IsDefault != (row.ID == s.Model) {
						t.Fatal("unexpected label or default")
					}
					got = append(got, row.ID)
				}
				want := slices.Clone(s.Models)
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Fatal("unexpected model catalog")
				}
				return
			}
		}()
	}
}

func TestNativeOpenCodeCatalog(t *testing.T) {
	exe := pinnedNativeCLI(t, "ORCABOX_NATIVE_OPENCODE")
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	env := nativeSmokeEnv(t, root, "http://127.0.0.1:1")
	home := os.Getenv("USERPROFILE")
	for _, name := range nativeRules()["opencode"].RejectEnv {
		t.Setenv(name, "")
	}
	env = append(env, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "OPENCODE_TEST_HOME="+home, "OPENCODE_DISABLE_AUTOUPDATE=true", "OPENCODE_DISABLE_MODELS_FETCH=true")
	s := &schema.State{InstallDir: root, Gateway: "http://127.0.0.1:1/internal/v1", Models: []string{"org-a/code", "org-b/code", "team/group/custom"}, CatalogReady: true}
	s.Agents = []schema.Agent{{ID: "opencode", Command: "opencode"}}
	s.Model = s.Models[1]
	main := filepath.Join(home, ".config", "opencode", "opencode.json")
	writeChatFixture(t, main, `{"provider":{"old":{"npm":"unused"}},"enabled_providers":["old"],"model":"old/name"}`)
	writeChatFixture(t, main+"c", `{
	// This file should not undo the gateway selection.
	"providers":{"orcabox":{"name":"old"}},"disabled_providers":["orcabox"],
}`)
	for _, selected := range []string{s.Model, "team/next"} {
		if s.NativeConfig != nil {
			s.Model, s.Models = selected, []string{selected, "team/group/custom"}
		}
		s.NativeConfig = InstallNativeConfig(s, nativeKey)
		if len(s.NativeConfig.CatalogApplied) != 1 || !s.NativeConfig.BackedUp {
			t.Fatal("native OpenCode setup failed")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		cmd := exec.CommandContext(ctx, exe, "models", "--standalone")
		cmd.Env = append(slices.Clone(env), catalogProfile(s, catalogAgents()["opencode"]).entries(s.Gateway, nativeKey)...)
		cmd.Dir = root
		HideWindow(cmd)
		cmd.WaitDelay = 3 * time.Second
		out, err := cmd.Output()
		cancel()
		must(t, err)
		got := strings.Fields(string(out))
		var want []string
		for _, id := range s.Models {
			want = append(want, nativeProviderPrefix+id)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("OpenCode returned unexpected list (%d entries, expected %d)", len(got), len(want))
		}
	}
}
