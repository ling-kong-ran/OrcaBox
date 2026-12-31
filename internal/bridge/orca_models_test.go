package bridge

import (
	"context"
	"encoding/json"
	"net"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"orcabox/internal/schema"
)

// The response to settings.getAgentLaunch differs from settings.get: choices
// are stored separately from the environment and must be mutated by patch.
func TestOrcaLaunchChoices(t *testing.T) {
	for _, scenario := range []string{"set", "unchanged", "clear", "lost protocol", "ignored", "stale read", "conflicted assistant"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			const alias = "team/标准名"
			state := &schema.State{Model: alias}
			state.Agents = []schema.Agent{
				{ID: "claude-code", Command: "claude"}, {ID: "pi", Command: "pi"},
			}
			choices := map[string]string{"other": "other-model"}
			if scenario == "unchanged" || scenario == "clear" {
				choices["claude"] = alias
				choices["pi"] = "orcabox/" + alias
			}
			if scenario == "clear" {
				state.OrcaModel, state.Model = alias, ""
				choices["claude"] = "user-edit"
			}
			if scenario == "lost protocol" {
				state.NativeConfig = &schema.NativeConfig{ProtocolLimited: []string{"Pi"}}
				state.OrcaModel = alias
				choices["pi"] = "orcabox/" + alias
				choices["claude"] = alias
			}
			safe := []string{"claude", "pi"}
			if scenario == "conflicted assistant" {
				safe = safe[1:]
			}
			var mu sync.Mutex
			var changed []string
			reads := 0
			kind := "unix"
			if runtime.GOOS == "windows" {
				kind = "named-pipe"
			}
			rt := &orcaRuntime{RuntimeID: "runtime-test", AuthToken: "local-only", PID: 42}
			rt.Transports = append(rt.Transports, struct{ Kind, Endpoint string }{kind, "only"})
			rt.dial = func(_ context.Context, typ, ep string, pid int, exe string) (net.Conn, error) {
				if typ != kind || ep != "only" || pid != 42 {
					t.Fatal("not a local request")
				}
				client, server := net.Pipe()
				go func() {
					defer server.Close()
					var request struct {
						ID, Method, AuthToken string
						Params                map[string]any
					}
					if json.NewDecoder(server).Decode(&request) != nil || request.AuthToken != "local-only" {
						return
					}
					mu.Lock()
					defer mu.Unlock()
					switch request.Method {
					case "settings.getAgentLaunch":
						reads++
						if scenario == "stale read" && reads > 1 {
							choices["pi"] = "stale"
						}
					case "settings.mutateAgentLaunch":
						p := request.Params
						agent, _ := p["agent"].(string)
						patch, _ := p["patch"].(map[string]any)
						want, _ := patch["model"].(string)
						if !slices.Contains(safe, agent) || len(p) != 3 || p["type"] != "launch-choices" || len(patch) != 1 {
							t.Error("mutation must address a known model only")
							return
						}
						if scenario == "clear" || scenario == "lost protocol" {
							if val, ok := patch["model"]; !ok || val != nil || agent != "pi" {
								t.Error("wrong reset")
							}
						} else if agent == "pi" && want != "orcabox/"+alias || agent == "claude" && want != alias {
							t.Error("model name changed")
						}
						changed = append(changed, agent)
						if scenario != "ignored" {
							choices[agent] = want
						}
					default:
						t.Error("unexpected RPC")
						return
					}
					defaults := map[string]map[string]string{}
					for id, model := range choices {
						if model != "" {
							defaults[id] = map[string]string{"model": model}
						}
					}
					settings := map[string]any{"agentChoices": map[string]any{"defaults": defaults, "userArgs": map[string]string{"claude": "--keep"}}}
					_ = json.NewEncoder(server).Encode(map[string]any{"id": request.ID, "ok": true, "result": map[string]any{"settings": settings}})
				}()
				return client, nil
			}
			err := rt.publishModels(ctx, state, safe)
			mu.Lock()
			defer mu.Unlock()
			if (err != nil) != (scenario == "ignored" || scenario == "stale read") {
				t.Fatalf("unexpected confirmation result %v", err)
			}
			if choices["other"] != "other-model" {
				t.Fatal("unrelated choice changed")
			}
			switch scenario {
			case "unchanged":
				if len(changed) != 0 || reads != 1 {
					t.Fatal("idempotent launch should be read-only")
				}
			case "clear":
				if !slices.Equal(changed, []string{"pi"}) || choices["claude"] != "user-edit" {
					t.Fatal("reset altered user selection")
				}
			case "lost protocol":
				if !slices.Equal(changed, []string{"pi"}) || choices["pi"] != "" || choices["claude"] != alias {
					t.Fatal("cleared a compatible selection or left an unsupported one")
				}
			case "set", "conflicted assistant":
				if !slices.Equal(changed, safe) || reads != 2 {
					t.Fatal("not all selected models were written and rechecked")
				}
			}
		})
	}
}
