package bridge

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

func nativeServiceFixture(t *testing.T) (string, *schema.State) {
	t.Helper()
	home := tempProfile(t)
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CODING_AGENT_DIR", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA"} {
		val := ""
		if name == "XDG_CONFIG_HOME" || name == "APPDATA" || name == "LOCALAPPDATA" {
			val = home
		}
		t.Setenv(name, val)
	}
	s := &schema.State{Gateway: "https://example.invalid/inner/v1", Model: "team/标准名"}
	s.Agents = []schema.Agent{{ID: "claude-code", Command: "claude"}, {ID: "pi", Command: "pi"}, {ID: "codex", Command: "codex"}}
	return home, s
}

func nativeRead(t *testing.T, home, rel string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, rel))
	must(t, err)
	doc, err := nativeDocument(nativeFile{Path: rel}, raw)
	must(t, err)
	return doc
}

func TestNativeConfigEndToEnd(t *testing.T) {
	home, s := nativeServiceFixture(t)
	const key = "synthetic-key#only"
	const personal = "{\r\n  // user comment\r\n  \"hooks\": {\"count\": 9223372036854775807},\r\n  \"env\": {\"KEEP\":\"personal\",\"ANTHROPIC_API_KEY\":\"previous-key\"},\r\n}\r\n"
	old := map[string]string{
		".claude/settings.json":   personal,
		".pi/agent/models.json":   "{\"providers\":{\"personal\":{\"baseUrl\":\"https://old.invalid\"}}}",
		".pi/agent/settings.json": "{\"theme\":\"light\"}",
		".codex/config.toml":      "# Keep this\nsandbox_mode = 'read-only'\n",
	}
	for rel, raw := range old {
		writeChatFixture(t, filepath.Join(home, rel), raw)
	}
	s.NativeConfig = ApplyNativeConfig(s, key)
	if n := s.NativeConfig; n == nil || !n.BackedUp || len(n.Failed) != 0 || !slices.Equal(n.Applied, []string{"Claude Code", "Pi", "Codex"}) {
		t.Fatalf("unexpected result %+v", n)
	}
	data, _ := json.Marshal(s.NativeConfig)
	if bytes.Contains(data, []byte(key)) || bytes.Contains(data, []byte(home)) {
		t.Fatal("secret or path in status")
	}
	config, err := configBase()
	must(t, err)
	backups := filepath.Join(config, "OrcaBox", "config-backups")
	dirs, err := os.ReadDir(backups)
	must(t, err)
	if len(dirs) != 1 {
		t.Fatal("one backup per group")
	}
	for rel, raw := range old {
		if readChatFixture(t, filepath.Join(backups, dirs[0].Name(), rel)) != raw {
			t.Fatal("backup changed", rel)
		}
	}
	c := nativeRead(t, home, ".claude/settings.json")
	env := c["env"].(map[string]any)
	if c["model"] != s.Model || env["KEEP"] != "personal" || env["ANTHROPIC_API_KEY"] != nil || env["ANTHROPIC_BASE_URL"] != "https://example.invalid/inner" || env["ANTHROPIC_AUTH_TOKEN"] != key || env["ANTHROPIC_DEFAULT_HAIKU_MODEL"] != s.Model {
		t.Fatal("Claude settings do not route to the requested service")
	}
	if raw := readChatFixture(t, filepath.Join(home, ".claude/settings.json")); !strings.Contains(raw, "// user comment") || !strings.Contains(raw, "9223372036854775807") {
		t.Fatal("unrelated data changed")
	}
	p := nativeRead(t, home, ".pi/agent/models.json")["providers"].(map[string]any)
	ours := p["orcabox"].(map[string]any)
	if ours["apiKey"] != key || ours["baseUrl"] != s.Gateway || p["personal"] == nil {
		t.Fatal("Pi provider not isolated")
	}
	ps := nativeRead(t, home, ".pi/agent/settings.json")
	if ps["theme"] != "light" || ps["defaultModel"] != s.Model || ps["defaultProvider"] != "orcabox" {
		t.Fatal("wrong model default")
	}
	codex := nativeRead(t, home, ".codex/config.toml")
	if codex["model_provider"] != "orcabox" || codex["sandbox_mode"] != "read-only" || codex["model"] != s.Model ||
		nativeValue(codex, []string{"model_providers", "orcabox", "experimental_bearer_token"}) != key {
		t.Fatal("incorrect TOML gateway configuration")
	}
	if again := ApplyNativeConfig(s, key); again.BackedUp || len(again.Applied) != 3 {
		t.Fatal("repeated save changed a file")
	}
	s.Gateway = "https://new.invalid/v1"
	s.Model = "org/updated"
	s.NativeConfig = ApplyNativeConfig(s, "new-key")
	if len(s.NativeConfig.Applied) != 3 {
		t.Fatal("rotation failed")
	}
	for rel := range old {
		raw := readChatFixture(t, filepath.Join(home, rel))
		if strings.Contains(raw, key) || strings.Contains(raw, "team/标准名") {
			t.Fatal("stale route", rel)
		}
	}
	s.Model = ""
	s.NativeConfig = ApplyNativeConfig(s, "new-key")
	if len(s.NativeConfig.Failed) != 0 || !slices.Equal(s.NativeConfig.NeedsModel, []string{"Pi"}) {
		t.Fatal("unexpected reset")
	}
	if nativeRead(t, home, ".claude/settings.json")["model"] != nil || nativeRead(t, home, ".pi/agent/settings.json")["defaultProvider"] != nil ||
		nativeRead(t, home, ".codex/config.toml")["model"] != nil || nativeValue(nativeRead(t, home, ".pi/agent/models.json"), []string{"providers", "orcabox"}) != nil {
		t.Fatal("managed selection remained")
	}
}

func TestNativeConfigIsolationAndConflicts(t *testing.T) {
	for _, tc := range []struct{ name, rel, data string }{
		{"same provider name", ".pi/agent/models.json", "{\"providers\":{\"orcabox\":{\"apiKey\":\"personal\"}}}"},
		{"auth priority", ".pi/agent/auth.json", "{\"orcabox\":{\"type\":\"api_key\",\"key\":\"old-value\"}}"},
		{"malformed", ".pi/agent/settings.json", "not-json"},
		{"duplicate key", ".pi/agent/settings.json", "{\"defaultModel\":\"a\",\"default\\u004dodel\":\"b\"}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, s := nativeServiceFixture(t)
			name := filepath.Join(home, tc.rel)
			writeChatFixture(t, name, tc.data)
			n := ApplyNativeConfig(s, "local-only")
			if !slices.Equal(n.Applied, []string{"Claude Code", "Codex"}) || !slices.Equal(n.Failed, []string{"Pi"}) || readChatFixture(t, name) != tc.data {
				t.Fatal("failure was not isolated")
			}
			if tc.rel != ".pi/agent/models.json" {
				if _, err := os.Stat(filepath.Join(home, ".pi/agent/models.json")); !os.IsNotExist(err) {
					t.Fatal("half configured profile")
				}
			}
		})
	}
	home, s := nativeServiceFixture(t)
	s.Isolated = true
	if ApplyNativeConfig(s, "private") != nil {
		t.Fatal("isolated install was not isolated")
	}
	s.Isolated = false
	s.Agents[0].Command = "unexpected"
	s.Agents = s.Agents[:1]
	if n := ApplyNativeConfig(s, "private"); len(n.Applied) > 0 || len(n.Skipped) != 1 {
		t.Fatal("unknown command used a trusted recipe")
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatal("wrote to an isolated profile")
	}
}

func TestNativeConfigPreservesExistingAuthOverrides(t *testing.T) {
	for _, field := range []string{"auth", "aws", "http_headers", "env_http_headers", "query_params"} {
		t.Run(field, func(t *testing.T) {
			home, s := nativeServiceFixture(t)
			name := filepath.Join(home, ".codex/config.toml")
			original := "[model_providers.orcabox]\n" + field + " = { custom = 'personal' }\n"
			writeChatFixture(t, name, original)
			n := ApplyNativeConfig(s, "local-only")
			if !slices.Equal(n.Failed, []string{"Codex"}) || len(n.Applied) != 2 || readChatFixture(t, name) != original {
				t.Fatal("redirected custom authentication or blocked unrelated assistants")
			}
		})
	}
}

func TestNativeResetPreservesManualChanges(t *testing.T) {
	home, s := nativeServiceFixture(t)
	s.NativeConfig = ApplyNativeConfig(s, "!not-a-command$HOME")
	p := filepath.Join(home, ".pi/agent/models.json")
	current := readChatFixture(t, p)
	if !strings.Contains(current, "$!not-a-command$$HOME") {
		t.Fatal("credential interpolation was enabled")
	}
	manual := strings.Replace(current, "openai-completions", "custom-api", 1)
	if current == manual {
		t.Fatal("fixture missing provider")
	}
	writeChatFixture(t, p, manual)
	c := filepath.Join(home, ".claude/settings.json")
	changed := strings.ReplaceAll(readChatFixture(t, c), s.Model, "user-picked")
	writeChatFixture(t, c, changed)
	s.Model = ""
	s.NativeConfig = ApplyNativeConfig(s, "updated")
	if !slices.Contains(s.NativeConfig.Failed, "Pi") || readChatFixture(t, p) != manual || nativeRead(t, home, ".claude/settings.json")["model"] != "user-picked" {
		t.Fatal("reset removed manual settings")
	}
	writeChatFixture(t, p, current)
	s.NativeConfig = ApplyNativeConfig(s, "updated")
	if len(s.NativeConfig.Failed) > 0 || strings.Contains(readChatFixture(t, p), "not-a-command") {
		t.Fatal("failed reset could not be retried")
	}
}

func TestNativeJSONEdits(t *testing.T) {
	for _, raw := range []string{
		"{\"k\":1 /* a, b */, \"other\": true}",
		"{\"other\": true,\"k\":1 // a, b\n,}",
		"{\"other\":true,\"k\":1/* a, b */}",
	} {
		after, err := patchNativeJSON([]byte(raw), map[string]any{"k": nil, "other": false})
		must(t, err)
		doc, err := nativeDocument(nativeFile{Path: "test.jsonc"}, after)
		must(t, err)
		if !bytes.Contains(after, []byte("a, b")) || len(doc) != 1 || doc["other"] != false {
			t.Fatal("invalid JSONC edit")
		}
	}
}
