package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"orcabox/internal/schema"
	"orcabox/recipes"
)

func TestOrcaAgentCatalog(t *testing.T) {
	var agents []schema.Agent
	must(t, json.Unmarshal(recipes.Agents, &agents))
	got := orcaAgentIDs(agents)
	if len(got) != len(agents) || len(agents) == 0 {
		t.Fatal("unmapped or duplicate catalog entry")
	}
	for _, id := range []string{"claude", "codex", "kilo", "dsh", "muse", "cursor", "pi", "qwen-code"} {
		if !slices.Contains(got, id) {
			t.Errorf("missing Orca agent %s", id)
		}
	}
	if ids := orcaAgentIDs([]schema.Agent{{ID: "unregistered", Command: "codex"}, {ID: "codex", Command: "unregistered"}}); len(ids) > 0 {
		t.Fatal("untrusted registration became a settings target")
	}
}

func TestGatewayWritesOnlySelectedOrcaAgentVariables(t *testing.T) {
	original := orcaAgentsEnv{
		"claude": {"ANTHROPIC_API_KEY": "old", "OPENAI_BASE_URL": "old-endpoint", "KEEP": "untouched"},
		"codex":  {"OPENAI_API_KEY": "old", "OPENAI_BASE_URL": "old-endpoint"},
		"other":  {"OPENAI_API_KEY": "preserve"},
	}
	ids := []string{"claude", "codex"}
	endpoint := "https://example.invalid/prefix/v1"
	if _, err := mergeOrcaEnv(original, ids, endpoint, "", nil, false); err == nil {
		t.Fatal("URL-only preset redirected existing credentials")
	}
	next, err := mergeOrcaEnv(original, ids, endpoint, "new=key", nil, false)
	must(t, err)
	for _, id := range ids {
		got := next[id]
		if got["ANTHROPIC_BASE_URL"] != "https://example.invalid/prefix" || got["OPENAI_BASE_URL"] != endpoint ||
			got["OPENAI_API_KEY"] != "new=key" || got["ANTHROPIC_AUTH_TOKEN"] != "new=key" || got["ANTHROPIC_API_KEY"] != "" ||
			got["CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST"] != "1" {
			t.Fatal("Orca gateway not configured")
		}
	}
	if original["codex"]["OPENAI_API_KEY"] != "old" || original["claude"]["ANTHROPIC_API_KEY"] != "old" {
		t.Fatal("mutated the preflight snapshot")
	}
	again, err := mergeOrcaEnv(next, ids, endpoint, "new=key", nil, false)
	must(t, err)
	if !sameOrcaEnv(again, next) {
		t.Fatal("non-idempotent gateway plan")
	}
	native, err := mergeOrcaEnv(next, ids, "", "native", nil, false)
	must(t, err)
	for _, id := range ids {
		got := native[id]
		if got["OPENAI_BASE_URL"] != "" || got["ANTHROPIC_BASE_URL"] != "" || got["ANTHROPIC_AUTH_TOKEN"] != "" ||
			got["CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST"] != "" || got["ANTHROPIC_API_KEY"] != "native" {
			t.Fatal("native credential would be sent to a custom provider")
		}
	}
	if native["claude"]["KEEP"] != "untouched" || native["other"]["OPENAI_API_KEY"] != "preserve" {
		t.Fatal("unrelated setting changed")
	}
	original["codex"]["ANTHROPIC_CUSTOM_HEADERS"] = "Authorization: test"
	if _, err := mergeOrcaEnv(original, ids, endpoint, "new=key", nil, false); err == nil {
		t.Fatal("would send a user's custom header to a different host")
	}
}

// Exercise the authenticated, newline-framed local protocol entirely in memory.
func TestOrcaSettingsProtocol(t *testing.T) {
	for _, scenario := range []string{"ok", "legacy", "keepalive", "dropped read", "runtime_unavailable", "runtime_busy",
		"busy write", "remote only", "wrong process", "wrong response", "wrong runtime", "refused", "ignored update", "concurrent", "stale", "offline", "isolated"} {
		t.Run(scenario, func(t *testing.T) {
			home := tempProfile(t)
			t.Setenv("APPDATA", home)
			t.Setenv("ORCA_USER_DATA_PATH", filepath.Join(home, "external"))
			dir, err := os.UserConfigDir()
			must(t, err)
			if rel, err := filepath.Rel(home, dir); err != nil || !filepath.IsLocal(rel) {
				t.Fatal("profile not isolated")
			}
			must(t, os.MkdirAll(filepath.Join(dir, "orca"), 0700))
			desktop := filepath.Join(home, "desktop")
			kind := "unix"
			if runtime.GOOS == "windows" {
				kind = "named-pipe"
			}
			connType := kind
			if scenario == "remote only" {
				connType = "websocket"
			}
			metadata := map[string]any{"runtimeId": "fixture", "pid": 42, "authToken": "private-test-token",
				"transports": []any{map[string]string{"kind": "websocket", "endpoint": "never"}, map[string]string{"kind": connType, "endpoint": "local"}}}
			if scenario == "legacy" {
				delete(metadata, "transports")
				metadata["transport"] = map[string]string{"kind": kind, "endpoint": "local"}
			}
			b, err := json.Marshal(metadata)
			must(t, err)
			if scenario != "offline" {
				must(t, os.WriteFile(filepath.Join(dir, "orca", "orca-runtime.json"), b, 0600))
			}
			calls := 0
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			env := orcaAgentsEnv{"other": {"SIDE": "keep"}}
			dial := func(ctx context.Context, typ, ep string, pid int, exe string) (net.Conn, error) {
				if typ != kind || ep != "local" || pid != 42 || exe != desktop {
					t.Fatal("incorrect runtime selection")
				}
				calls++
				if scenario == "wrong process" {
					return nil, errors.New("private-peer-error")
				}
				client, server := net.Pipe()
				call := calls
				go func() {
					defer server.Close()
					var req struct {
						ID, AuthToken, Method string
						Params                *struct {
							AgentDefaultEnv          orcaAgentsEnv
							Type, Agent, Name, Value string
						}
					}
					if json.NewDecoder(server).Decode(&req) != nil || req.AuthToken != "private-test-token" || req.ID == "" {
						return
					}
					if call == 1 && scenario == "dropped read" {
						return
					}
					if call == 1 && (scenario == "runtime_busy" || scenario == "runtime_unavailable") ||
						scenario == "busy write" && req.Method == "settings.update" {
						code := scenario
						if scenario == "busy write" {
							code = "runtime_busy"
						}
						_ = json.NewEncoder(server).Encode(map[string]any{
							"id": req.ID, "ok": false, "error": map[string]string{"code": code, "message": "private-error"},
						})
						return
					}
					if scenario == "keepalive" {
						_ = json.NewEncoder(server).Encode(map[string]bool{"_keepalive": true})
					}
					reply := map[string]any{"agentDefaultEnv": env}
					switch req.Method {
					case "settings.get":
						if req.Params != nil {
							return
						}
						if scenario == "concurrent" && call == 2 {
							env["codex"] = map[string]string{"SIDE": "edited"}
						}
						if scenario == "stale" && call == 5 {
							env["codex"]["OPENAI_API_KEY"] = "stale"
						}
					case "settings.update":
						if req.Params == nil || req.Params.AgentDefaultEnv["codex"]["OPENAI_API_KEY"] != "synthetic-secret" || req.Params.AgentDefaultEnv["other"]["SIDE"] != "keep" {
							return
						}
						if scenario != "ignored update" {
							env = req.Params.AgentDefaultEnv
							reply["agentDefaultEnv"] = env
						}
					case "settings.mutateAgentLaunch":
						if req.Params == nil || req.Params.Agent != "codex" || req.Params.Type != "environment-set" || req.Params.Value != env["codex"][req.Params.Name] {
							return
						}
						reply = map[string]any{"environmentNames": map[string][]string{"codex": {req.Params.Name}}}
					default:
						return
					}

					id, rt := req.ID, "fixture"
					if scenario == "wrong response" {
						id = "replayed"
					}
					if scenario == "wrong runtime" {
						rt = "other"
					}
					_ = json.NewEncoder(server).Encode(map[string]any{
						"id": id, "ok": scenario != "refused", "_meta": map[string]string{"runtimeId": rt},
						"result": map[string]any{"settings": reply},
						"error":  "private-test-token synthetic-secret",
					})
				}()
				return client, nil
			}
			s := sample(t)
			s.Isolated = scenario == "isolated"
			err = SyncOrcaGateway(ctx, s, "synthetic-secret", desktop, dial, false)
			switch scenario {
			case "dropped read", "runtime_busy", "runtime_unavailable":
				must(t, err)
				if calls != 6 {
					t.Errorf("expected one extra read, got %d calls", calls)
				}
				return
			case "ok", "legacy", "keepalive":
				must(t, err)
				if calls != 5 {
					t.Errorf("expected two reads, one batch, durable commit and verification, got %d calls", calls)
				}
				return
			case "busy write":
				if calls != 3 {
					t.Fatal("write was replayed")
				}
			case "wrong runtime", "wrong response", "refused":
				if calls != 1 {
					t.Fatal("permanent refusal or identity mismatch was retried")
				}
			}
			if scenario == "isolated" {
				must(t, err)
				if calls > 0 {
					t.Fatal("isolated install contacted runtime")
				}
				return
			}
			if err == nil || strings.Contains(err.Error(), "private-") || strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatal("RPC errors must fail closed and stay redacted")
			}
			if scenario == "concurrent" && calls != 2 {
				t.Fatal("edited over a concurrent change")
			}
			if (scenario == "offline" || scenario == "remote only") && calls > 0 {
				t.Fatal("unexpected connection")
			}
		})
	}
}
