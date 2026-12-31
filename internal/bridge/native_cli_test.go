//go:build windows && amd64

package bridge

import (
	"archive/zip"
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

	"orcabox/internal/bundlezip"
	"orcabox/internal/schema"
)

const (
	nativeClaude   = "agents/claude-code/claude.exe"
	nativeNode     = "runtimes/node/node.exe"
	nativePi       = "agents/pi/node_modules/@earendil-works/pi-coding-agent/"
	nativeKey      = "local-smoke-no-real-token"
	nativeTestRule = "ORCABOX_SYNTHETIC_POLICY_47290"
)

// Pin the reviewed offline fixture, not just the names in its manifest. Never
// extract an installer, launcher, system-wide tool, or unrelated npm package.
func extractNativeCLIs(t *testing.T, name, root string) {
	t.Helper()
	digest := os.Getenv("ORCABOX_NATIVE_CLI_SHA256")
	if !filepath.IsAbs(name) || len(digest) != 2*sha256.Size {
		t.Fatal("provide an absolute offline package path and its trusted ORCABOX_NATIVE_CLI_SHA256")
	}
	f, err := os.Open(name)
	must(t, err)
	defer f.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, f)
	must(t, err)
	if !strings.EqualFold(fmt.Sprintf("%x", hash.Sum(nil)), digest) {
		t.Fatal("unexpected offline package digest")
	}
	z, err := zip.NewReader(f, size)
	must(t, err)
	bundlezip.ConfigureReader(z)
	for _, entry := range z.File {
		if entry.Name != nativeClaude && entry.Name != nativeNode && entry.Name != nativePi+"package.json" &&
			!strings.HasPrefix(entry.Name, nativePi+"dist/bundle/") {
			continue
		}
		if !filepath.IsLocal(entry.Name) || !entry.Mode().IsRegular() {
			t.Fatal("invalid CLI entry")
		}
		dst := filepath.Join(root, entry.Name)
		must(t, os.MkdirAll(filepath.Dir(dst), 0700))
		in, err := entry.Open()
		must(t, err)
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0700)
		must(t, err)
		_, err = io.Copy(out, in)
		must(t, out.Close())
		must(t, in.Close())
		must(t, err)
	}
}

// No settings, PATH, API keys, or agent environment inherited from the host.
func nativeSmokeEnv(t *testing.T, root, proxy string) []string {
	t.Helper()
	sys := os.Getenv("SystemRoot")
	if !filepath.IsAbs(sys) {
		t.Fatal("missing SystemRoot")
	}
	env := []string{
		"SystemRoot=" + sys, "WINDIR=" + sys, "PATH=" + filepath.Join(sys, "System32"),
		"HTTP_PROXY=" + proxy, "HTTPS_PROXY=" + proxy, "ALL_PROXY=" + proxy, "NO_PROXY=127.0.0.1",
		"NODE_USE_ENV_PROXY=1", "PI_OFFLINE=1", "PI_SKIP_VERSION_CHECK=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_TELEMETRY=1",
		"DISABLE_AUTOUPDATER=1", "DO_NOT_TRACK=1", "CI=1", "NO_COLOR=1",
	}
	for name, rel := range map[string]string{
		"HOME": "home", "USERPROFILE": "home", "APPDATA": "roaming", "LOCALAPPDATA": "local",
		"XDG_CONFIG_HOME": "config", "XDG_DATA_HOME": "data", "XDG_CACHE_HOME": "cache",
		"XDG_STATE_HOME": "state", "XDG_RUNTIME_DIR": "run", "XDG_CONFIG_DIRS": "config",
		"XDG_DATA_DIRS": "data", "TEMP": "tmp", "TMP": "tmp", "TMPDIR": "tmp",
		"CLAUDE_CONFIG_DIR": "home/.claude", "PI_CODING_AGENT_DIR": "home/.pi/agent",
	} {
		value := filepath.Join(root, rel)
		must(t, os.MkdirAll(value, 0700))
		t.Setenv(name, value)
		env = append(env, name+"="+value)
	}
	return env
}

// Run only with an explicitly chosen ZIP and an independently pinned digest.
// Both surfaces read their URL and key from native configuration. The print
// cases also rely on the saved model. Chat then makes an explicit model pick.
func TestNativeCLIGateway(t *testing.T) {
	name := os.Getenv("ORCABOX_NATIVE_CLI_ZIP")
	if name == "" {
		t.Skip("set ORCABOX_NATIVE_CLI_ZIP and ORCABOX_NATIVE_CLI_SHA256 to use a trusted Windows fixture")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	extractNativeCLIs(t, name, root)
	// Context discovery probes every ancestor up to the drive root, even
	// above .git. Keep Node's file sandbox in force. Outside it, present
	// denied existence probes as absent instead of aborting discovery.
	must(t, os.WriteFile(filepath.Join(root, "sandbox.cjs"), []byte(`
const fs = require("node:fs")
const exists = fs.existsSync
fs.existsSync = path => {
  try { return exists(path) } catch (error) {
    if (error.code === "ERR_ACCESS_DENIED" && error.permission === "FileSystemRead") return false
    throw error
  }
}
require("node:module").syncBuiltinESMExports()
`), 0600))
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("blocked unexpected outbound proxy request")
		http.Error(w, "offline", http.StatusForbidden)
	}))
	defer proxy.Close()
	for i, model := range []string{"opaque-519b", "team-a/model-name", "Org/route/Release-V2.0", "渠道/标准名"} {
		group := fmt.Sprintf("model-%d", i)
		t.Run(group, func(t *testing.T) {
			env := nativeSmokeEnv(t, filepath.Join(root, group), proxy.URL)
			home := os.Getenv("USERPROFILE")
			docs := documentFixtures(t, home)
			docs.Extensions = docs.Extensions[:1]
			writeChatFixture(t, filepath.Join(docs.InstallDir, docs.Extensions[0].Target, "AGENTS.md"), nativeTestRule)
			if w := SyncDocuments(home, docs, nil); len(w) != 0 {
				t.Fatal("team rules in temporary profile", w)
			}
			runNativeModel(t, root, env, model)
		})
	}
}

func runNativeModel(t *testing.T, root string, env []string, nativeModel string) {
	t.Helper()
	for _, agent := range []schema.Agent{{ID: "claude-code", Command: "claude"}, {ID: "pi", Command: "pi"}} {
		t.Run(agent.ID, func(t *testing.T) {
			claude := agent.Command == "claude"
			var received atomic.Int32
			gateway := nativeSmokeGateway(t, claude, &received, nativeModel)
			s := &schema.State{InstallDir: root, Gateway: gateway + "/v1", Model: nativeModel,
				Models: []string{"org-one/same", nativeModel, "org-two/same"}}
			s.Agents = []schema.Agent{agent}
			result := ApplyNativeConfig(s, nativeKey)
			if result == nil || len(result.Applied) != 1 || len(result.Failed)+len(result.Skipped) != 0 {
				t.Fatal("could not prepare temporary native profile")
			}
			// Reproduce a desktop whose parent still exports credentials from
			// a previous deployment. Neither discovery nor chat should use them.
			legacy := append(slices.Clone(env), serviceEnv("http://127.0.0.1:1/v1", "old-local-key")...)
			child := launchEnv(s, nativeKey, legacy, filepath.Join(os.Getenv("SystemRoot"), "System32"))
			known, _ := knownAgent(agent)
			child = append(child, catalogProfile(s, known).entries(s.Gateway, nativeKey)...)
			binary, chatMode := nativeNode, "rpc"
			args := []string{"--no-global-search-paths", "--permission", "--allow-fs-read=" + root, "--allow-fs-write=" + root,
				"--require", filepath.Join(root, "sandbox.cjs"),
				filepath.Join(root, nativePi, "dist/bundle/cli.js"), "--offline", "--no-session", "--no-approve",
				"--no-tools", "--no-extensions", "--no-skills", "--no-mcp", "--no-prompt-templates", "--no-themes"}
			if claude {
				binary, chatMode = nativeClaude, "stream-json"
				smokeClaudeCatalog(t, filepath.Join(root, binary), child, s)
				child = append(child, "CLAUDE_CODE_ENTRYPOINT=orca")
				args = []string{"--setting-sources", "user", "--no-session-persistence",
					"--strict-mcp-config", "--tools", "", "--disable-slash-commands"}
			}
			for _, mode := range []string{"print", chatMode} {
				t.Run(mode, func(t *testing.T) {
					before := received.Load()
					ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
					defer cancel()
					cmd := exec.CommandContext(ctx, filepath.Join(root, binary), args...)
					HideWindow(cmd)
					cmd.Env, cmd.WaitDelay = child, 3*time.Second
					cmd.Dir = filepath.Join(os.Getenv("USERPROFILE"), agent.Command+"-"+mode)
					must(t, os.Mkdir(cmd.Dir, 0700))
					must(t, os.Mkdir(filepath.Join(cmd.Dir, ".git"), 0700))
					if !claude {
						// Stop the Pi project trust probe before it scans any ancestors.
						must(t, os.MkdirAll(filepath.Join(cmd.Dir, ".agents", "skills"), 0700))
					}
					switch mode {
					case "print":
						cmd.Args = append(cmd.Args, "--print", "ping")
						out, err := cmd.Output()
						if err != nil || !bytes.Contains(out, []byte("ORCABOX_PONG")) {
							t.Fatal("CLI did not return the simulated response")
						}
					case "stream-json":
						smokeClaudeStream(t, cmd, nativeModel)
					case "rpc":
						smokePiRPC(t, cmd, s)
					}
					if received.Load() == before {
						t.Fatal("no authenticated request reached the local gateway")
					}
				})
			}
		})
	}
}

// Do not print CLI errors, raw event data, or configuration even on failure.
func smokeClaudeStream(t *testing.T, cmd *exec.Cmd, nativeModel string) {
	t.Helper()
	cmd.Args = append(cmd.Args, "--print", "--verbose", "--model", nativeModel,
		"--input-format", "stream-json", "--output-format", "stream-json", "--include-partial-messages")
	cmd.Stdin = strings.NewReader(`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"ping"}]},"parent_tool_use_id":null,"session_id":""}` + "\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal("Claude stream-json failed")
	}
	events := json.NewDecoder(bytes.NewReader(out))
	assistant, result := false, false
	for {
		var frame struct {
			Type, Subtype, Result string
			Message               struct{ Model string }
		}
		if err := events.Decode(&frame); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal("invalid Claude stream-json frame")
		}
		switch frame.Type {
		case "assistant":
			assistant = frame.Message.Model == nativeModel
		case "result":
			result = frame.Subtype == "success" && frame.Result == "ORCABOX_PONG"
		}
	}
	if !assistant || !result {
		t.Fatal("Claude did not confirm the selected model and stream-json reply")
	}
}

func smokePiRPC(t *testing.T, cmd *exec.Cmd, s *schema.State) {
	t.Helper()
	cmd.Args = append(cmd.Args, "--mode", "rpc")
	in, err := cmd.StdinPipe()
	must(t, err)
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	encode, decode := json.NewEncoder(in), json.NewDecoder(out)
	type model struct{ Provider, ID string }
	want := model{"orcabox", s.Model}
	var reply strings.Builder
	for _, request := range []map[string]string{
		{"type": "get_state"},
		{"type": "get_available_models"},
		{"type": "set_model", "provider": want.Provider, "modelId": want.ID},
		{"type": "prompt", "message": "ping"},
	} {
		command := request["type"]
		request["id"] = command
		must(t, encode.Encode(request))
		// A prompt acknowledgement is independent of its streamed turn.
		accepted, settled := false, command != "prompt"
		for !accepted || !settled {
			var frame struct {
				Type, Command, ID string
				Success           bool
				Data              struct {
					Provider, ID string
					Model        model
					Models       []model
				}
				AssistantMessageEvent struct{ Type, Delta string }
			}
			if decode.Decode(&frame) != nil {
				t.Fatalf("invalid or missing Pi %s response", command)
			}
			switch frame.Type {
			case "response":
				if !frame.Success || frame.Command != command || frame.ID != command {
					t.Fatalf("Pi rejected or mismatched %s", command)
				}
				data := frame.Data
				if command == "get_available_models" {
					if len(data.Models) != len(s.Models) {
						t.Fatalf("received %d models, want only %d gateway models", len(data.Models), len(s.Models))
					}
					for _, id := range s.Models {
						if !slices.Contains(data.Models, model{"orcabox", id}) {
							t.Fatal("missing gateway model")
						}
					}
				}
				if (command == "get_state" && data.Model != want) ||
					(command == "get_available_models" && !slices.Contains(data.Models, want)) ||
					(command == "set_model" && (model{data.Provider, data.ID}) != want) {
					t.Fatalf("unexpected Pi provider or model for %s", command)
				}
				accepted = true
			case "message_update":
				if frame.AssistantMessageEvent.Type == "text_delta" {
					reply.WriteString(frame.AssistantMessageEvent.Delta)
				}
			case "agent_settled":
				settled = true
			}
		}
	}
	must(t, in.Close())
	_, err = io.Copy(io.Discard, out)
	if err != nil || cmd.Wait() != nil || reply.String() != "ORCABOX_PONG" {
		t.Fatal("Pi RPC did not complete the simulated turn")
	}
}

func nativeSmokeGateway(t *testing.T, claude bool, received *atomic.Int32, nativeModel string) string {
	t.Helper()
	route := "/v1/chat/completions"
	if claude {
		route = "/v1/messages"
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if claude && r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			if r.Header.Get("Authorization") != "Bearer "+nativeKey && r.Header.Get("X-Api-Key") != nativeKey {
				t.Error("model discovery omitted credential")
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{
				{"id": "org-one/same"}, {"id": nativeModel}, {"id": "org-two/same"},
			}})
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != route {
			t.Error("unexpected gateway route")
			http.NotFound(w, r)
			return
		}
		var auth string
		switch {
		case r.Header.Get("Authorization") == "Bearer "+nativeKey:
			auth = "Bearer"
		case r.Header.Get("X-Api-Key") == nativeKey:
			auth = "X-Api-Key"
		default:
			t.Error("missing synthetic authentication")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			Model    string
			System   json.RawMessage
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			Stream bool
		}
		err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req)
		ping := false
		hasRule := bytes.Contains(req.System, []byte(nativeTestRule))
		for _, msg := range req.Messages {
			hasRule = hasRule || bytes.Contains(msg.Content, []byte(nativeTestRule))
			if msg.Role == "user" && bytes.Contains(msg.Content, []byte(`"ping"`)) {
				ping = true
			}
		}
		if err != nil || req.Model != nativeModel || !ping || !req.Stream {
			t.Error("expected streaming request with the exact model and test prompt")
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if !hasRule {
			t.Error("the CLI did not include the global team rule in its request")
		}
		received.Add(1)
		t.Logf("POST %s verified exact model, global rule, user prompt and %s authentication, stream=%t", route, auth, req.Stream)
		nativeSmokeReply(w, claude, nativeModel)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func nativeSmokeReply(w http.ResponseWriter, claude bool, nativeModel string) {
	w.Header().Set("Content-Type", "text/event-stream")
	if claude {
		fmt.Fprintf(w, `event: message_start
data: {"type":"message_start","message":{"id":"msg_test","type":"message","role":"assistant","model":%q,"content":[],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ORCABOX_PONG"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}

`, nativeModel)
		return
	}
	fmt.Fprintf(w, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","model":%[1]q,"choices":[{"index":0,"delta":{"role":"assistant","content":"ORCABOX_PONG"},"finish_reason":null}]}

data: {"id":"chatcmpl-test","object":"chat.completion.chunk","model":%[1]q,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`, nativeModel)
}
