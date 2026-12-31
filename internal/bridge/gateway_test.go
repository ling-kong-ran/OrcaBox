package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestUnifiedGatewayRouting(t *testing.T) {
	for _, suffix := range []string{"", "/", "/v1", "/v1/", "/v1/messages", "/v1/chat/completions/", "/v1/responses", "/v1/models"} {
		const base = "https://example.test:8443/tenant/claude"
		routes := GatewayURLs(base + suffix)
		if routes.OpenAI != base+"/v1" || routes.Anthropic != base {
			t.Errorf("unexpected routing for %s", suffix)
		}
	}
	state := sample(t)
	state.ChatDefaultConfigured = true
	parent := []string{"Path=old", "OPENAI_API_KEY=stale", "ANTHROPIC_API_KEY=stale", "claude_code_oauth_token=stale", "ANTHROPIC_AUTH_TOKEN=stale", "ANTHROPIC_CUSTOM_HEADERS=stale", "CLAUDE_CODE_USE_VERTEX=stale", "ORCA_SETTINGS_FILE=stale", "UNRELATED=keep"}
	env := launchEnv(state, "unit-test-key", parent, "old")
	for _, v := range env {
		if strings.HasSuffix(v, "=stale") {
			t.Fatal("conflicting setting", strings.Split(v, "=")[0])
		}
	}
	for _, v := range []string{"UNRELATED=keep", "ORCA_SETTINGS_FILE=1", "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST=1", "OPENAI_API_KEY=unit-test-key", "ANTHROPIC_AUTH_TOKEN=unit-test-key"} {
		if !slices.Contains(env, v) {
			t.Fatal("managed environment entry missing", strings.Split(v, "=")[0])
		}
	}
	state.ChatDefaultConfigured = false
	state.Gateway = ""
	parent = append(parent, "Electron_Run_As_Node=1")
	untouched := launchEnv(state, "", parent, "old")
	if slices.Contains(untouched, "Electron_Run_As_Node=1") {
		t.Fatal("GUI launch inherited Node mode")
	}
	if !slices.Contains(untouched, "ANTHROPIC_API_KEY=stale") || !slices.Contains(untouched, "ORCA_SETTINGS_FILE=stale") {
		t.Fatal("unconfigured launch changed user settings")
	}
	if !slices.Contains(launchEnv(state, "test", nil, ""), "ANTHROPIC_API_KEY=test") {
		t.Fatal("direct API key not applied")
	}
}

func TestBoundCredential(t *testing.T) {
	tempProfile(t)
	s := sample(t)
	must(t, PrepareCredential(s, "key-a"))
	prev := *s
	must(t, PrepareCredential(s, "key-b"))
	if k, err := ReadServiceKey(&prev); err != nil || k != "key-a" {
		t.Fatal("changed previous version credential")
	}
	if k, err := ReadServiceKey(s); err != nil || k != "key-b" {
		t.Fatal("new credential missing")
	}
	s.Gateway = "https://other.test"
	if k, err := ReadServiceKey(s); err != nil || k != "" {
		t.Fatal("key leaked to changed endpoint")
	}
}

// Explicitly opt in with a trusted local CLI. No personal settings, shell
// hooks, MCP, real keys or external providers are involved. Request
// validation is performed at the receiving end instead of parsing CLI logs.
func TestLocalClaudeGateway(t *testing.T) {
	exe := os.Getenv("ORCABOX_TEST_CLAUDE")
	if exe == "" {
		t.Skip("set ORCABOX_TEST_CLAUDE to the trusted offline Claude executable")
	}
	if !filepath.IsAbs(exe) {
		t.Fatal("absolute executable path required")
	}
	const key = "local-smoke-no-real-token"
	var received atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proxy/v1/messages" || r.Method != "POST" {
			t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
			http.Error(w, "unknown route", 404)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("gateway did not receive expected bearer token")
			http.Error(w, "wrong credentials", 401)
			return
		}
		var request struct {
			Model    string
			Stream   bool
			Messages []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) == 0 {
			t.Error("no messages")
			http.Error(w, "invalid request", 400)
			return
		}
		received.Add(1)
		t.Logf("mock received %s %s, valid bearer token, stream=%t", r.Method, r.URL.Path, request.Stream)
		start := map[string]any{"id": "msg_orcabox", "type": "message", "role": "assistant", "model": request.Model, "content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": map[string]any{"input_tokens": 3, "output_tokens": 1}}
		if !request.Stream {
			start["stop_reason"] = "end_turn"
			start["content"] = []any{map[string]string{"type": "text", "text": "LOCAL_OK"}}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(start)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		event := func(kind string, obj map[string]any) {
			obj["type"] = kind
			data, _ := json.Marshal(obj)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
			w.(http.Flusher).Flush()
		}
		event("message_start", map[string]any{"message": start})
		event("content_block_start", map[string]any{"index": 0, "content_block": map[string]string{"type": "text", "text": ""}})
		event("content_block_delta", map[string]any{"index": 0, "delta": map[string]string{"type": "text_delta", "text": "LOCAL_OK"}})
		event("content_block_stop", map[string]any{"index": 0})
		event("message_delta", map[string]any{"delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil}, "usage": map[string]int{"output_tokens": 3}})
		event("message_stop", map[string]any{})
	}))
	defer server.Close()
	s := sample(t)
	s.Gateway = server.URL + "/proxy/v1"
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	scratch := t.TempDir()
	c := command{exe, []string{"--bare", "--print", "say OK", "--no-session-persistence", "--model", "claude-sonnet-4-5", "--strict-mcp-config", "--disable-slash-commands", "--tools", ""}}
	cmd := probeCmd(ctx, s, scratch, c)
	cmd.Env = launchEnv(s, key, cmd.Env, strings.Join(systemPaths(), string(os.PathListSeparator)))
	cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+scratch, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_TELEMETRY=1",
		"HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "LOCAL_OK") || received.Load() == 0 {
		t.Fatalf("local gateway check failed: %v; received=%d; %.500s", err, received.Load(), strings.ReplaceAll(string(out), key, "<redacted>"))
	}
}
