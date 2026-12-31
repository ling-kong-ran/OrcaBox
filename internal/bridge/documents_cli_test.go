//go:build windows && amd64

package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Use the same read-only, hash-pinned fixture as the native gateway smoke
// test. Only query discovery, never send a prompt or run a tool.
func TestNativeDocumentDiscovery(t *testing.T) {
	archive := os.Getenv("ORCABOX_NATIVE_CLI_ZIP")
	if archive == "" {
		t.Skip("set ORCABOX_NATIVE_CLI_ZIP and ORCABOX_NATIVE_CLI_SHA256")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	extractNativeCLIs(t, archive, root)
	env := nativeSmokeEnv(t, root, "http://127.0.0.1:1")
	home := os.Getenv("USERPROFILE")
	s := documentFixtures(t, home)
	if warnings := SyncDocuments(home, s, nil); len(warnings) != 0 {
		t.Fatal(warnings)
	}
	work := filepath.Join(home, "project")
	must(t, os.MkdirAll(filepath.Join(work, ".agents", "skills"), 0700))
	// Bound repository discovery inside the synthetic read-only fixture.
	must(t, os.Mkdir(filepath.Join(work, ".git"), 0700))
	run := func(t *testing.T, binary string, args []string, input string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(root, binary), args...)
		HideWindow(cmd)
		cmd.Env = append(slices.Clone(env), "CLAUDE_CODE_ENTRYPOINT=orca")
		cmd.Dir = work
		cmd.Stdin = strings.NewReader(input + "\n")
		cmd.WaitDelay = 3 * time.Second
		out, err := cmd.Output()
		if err != nil {
			t.Fatal("discovery unavailable", err)
		}
		return out
	}
	t.Run("role_and_command", func(t *testing.T) {
		args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--strict-mcp-config", "--setting-sources", "user", "--no-session-persistence", "--settings", `{"disableAllHooks":true}`}
		out := run(t, nativeClaude, args, `{"type":"control_request","request_id":"inspect","request":{"subtype":"initialize"}}`)
		decoder := json.NewDecoder(bytes.NewReader(out))
		var response struct {
			Response struct {
				ID       string `json:"request_id"`
				Response struct{ Agents, Commands []struct{ Name string } }
			}
		}
		for {
			if err := decoder.Decode(&response); err == io.EOF {
				t.Fatal("missing discovery response")
			} else if err != nil {
				t.Fatal(err)
			}
			if response.Response.ID != "inspect" {
				continue
			}
			hasRole, hasCommand := false, false
			for _, it := range response.Response.Response.Agents {
				hasRole = hasRole || it.Name == "auditor"
			}
			for _, it := range response.Response.Response.Commands {
				hasCommand = hasCommand || it.Name == "minutes"
			}
			if !hasRole || !hasCommand {
				t.Fatalf("Claude role=%t command=%t", hasRole, hasCommand)
			}
			break
		}
	})
	t.Run("prompt_and_role_skill", func(t *testing.T) {
		args := []string{"--no-global-search-paths", "--permission", "--allow-fs-read=" + root, "--allow-fs-write=" + root, filepath.Join(root, nativePi, "dist/bundle/cli.js"),
			"--offline", "--no-session", "--no-approve", "--no-tools", "--no-context-files", "--no-extensions", "--no-mcp", "--no-themes", "--mode", "rpc"}
		out := run(t, nativeNode, args, `{"id":"inspect","type":"get_commands"}`)
		decoder := json.NewDecoder(bytes.NewReader(out))
		var frame struct {
			Data struct {
				Commands []struct{ Name, Source string }
			}
		}
		var native, skill bool
		for decoder.Decode(&frame) == nil {
			for _, command := range frame.Data.Commands {
				name := strings.TrimPrefix(command.Name, "skill:")
				native = native || (command.Name == "minutes" && command.Source == "prompt")
				skill = skill || (name == "role-auditor" && command.Source == "skill")
			}
		}
		if !native || !skill {
			t.Fatalf("native prompt=%t role skill=%t (discovered: %v)", native, skill, frame.Data.Commands)
		}
	})
}
