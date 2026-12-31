package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"orcabox/internal/schema"
)

func savedProfile(t *testing.T, id string) (string, *schema.State, func()) {
	t.Helper()
	home, s := catalogFixture(t)
	a := catalogAgents()[id]
	s.Agents = []schema.Agent{{ID: a.ID, Command: a.Command}}
	return home, s, func() {
		t.Helper()
		s.NativeConfig = InstallNativeConfig(s, "fixture-credential")
		if n := s.NativeConfig; n == nil || len(n.Failed) > 0 || len(n.Skipped) > 0 {
			t.Fatalf("native sync failed %+v", n)
		}
	}
}

func TestProfileJSON5PreservesPersonalModels(t *testing.T) {
	home, s, save := savedProfile(t, "openclaw")
	const rel = ".openclaw/openclaw.json"
	const raw = `{
  // Notes from the original file
  versionLarge: 9007199254740993,
  agents:{defaults:{model:'personal/preferred',models:{'personal/preferred':{alias:'keep'}}}},
  models:{providers:{private:{note:'personal'}}},
 }`
	file := filepath.Join(home, rel)
	writeChatFixture(t, file, raw)
	save()
	doc := nativeRead(t, home, rel)
	get := func(keys ...string) any { return nativeValue(doc, keys) }
	if get("versionLarge") != json.Number("9007199254740993") || get("agents", "defaults", "model") != "orcabox/"+s.Model || get("models", "providers", "private", "note") != "personal" {
		t.Fatal("JSON5 values or scalar selection lost")
	}
	allow, _ := get("agents", "defaults", "modelPolicy", "allow").([]any)
	if len(allow) != len(s.Models) {
		t.Fatal("wrong list of available models")
	}
	for i, id := range s.Models {
		if allow[i] != "orcabox/"+id {
			t.Fatal("non-gateway model in allow list")
		}
	}
	base, err := configBase()
	must(t, err)
	backups, err := filepath.Glob(filepath.Join(base, "OrcaBox", "config-backups", "*", rel))
	must(t, err)
	if len(backups) != 1 || readChatFixture(t, backups[0]) != raw {
		t.Fatal("backup lost the original JSON5 document")
	}
	save()
	if s.NativeConfig.BackedUp {
		t.Fatal("repeated save rewrote file")
	}
	old := s.Model
	s.Gateway = "https://other.invalid/proxy/v1"
	s.Models = []string{"fresh/team"}
	s.Model = s.Models[0]
	save()
	doc = nativeRead(t, home, rel)
	if get("agents", "defaults", "models", "personal/preferred", "alias") != "keep" || get("agents", "defaults", "models", "orcabox/"+s.Model) == nil || strings.Contains(readChatFixture(t, file), old) {
		t.Fatal("replacing one provider damaged unrelated model settings")
	}
}

func TestProfileSelectedFirstKeepsOtherRows(t *testing.T) {
	home, s, save := savedProfile(t, "continue")
	const rel = ".continue/config.yaml"
	const raw = "# user config\nname: Personal\nversion: 1.2.3\nschema: v1\nmodels:\n  - name: Local\n    provider: ollama\n    model: personal/first\n"
	file := filepath.Join(home, rel)
	writeChatFixture(t, file, raw)
	order := slices.Clone(s.Models)
	verify := func() {
		t.Helper()
		doc := nativeRead(t, home, rel)
		rows, _ := doc["models"].([]any)
		if doc["name"] != "Personal" || doc["version"] != "1.2.3" || !strings.Contains(readChatFixture(t, file), "# user config") || len(rows) != len(order)+1 || rows[0].(map[string]any)["model"] != s.Model || rows[len(order)].(map[string]any)["model"] != "personal/first" || !slices.Equal(order, s.Models) {
			t.Fatal("lost user rows or rewrote gateway order")
		}
	}
	save()
	verify()
	save()
	if s.NativeConfig.BackedUp {
		t.Fatal("rewrote identical catalog")
	}
	s.Model = s.Models[1]
	save()
	verify()
	// The CLI may move another provider to the front of its model picker.
	// Explicitly re-applying the same default must restore precedence.
	doc := nativeRead(t, home, rel)
	rows := doc["models"].([]any)
	doc["models"] = append([]any{rows[len(rows)-1]}, rows[:len(rows)-1]...)
	data, err := yaml.Marshal(doc)
	must(t, err)
	writeChatFixture(t, file, "# user config\n"+string(data))
	save()
	verify()
	save()
	if s.NativeConfig.BackedUp {
		t.Fatal("default ordering keeps changing")
	}
}

func TestProfileConnectionsHaveStableReferences(t *testing.T) {
	home, s, save := savedProfile(t, "freebuff")
	r := nativeRules()["freebuff"]
	file := filepath.Join(home, r.Files[0].Path)
	settings := r.Files[1].Path
	writeChatFixture(t, file, `[{"name":"personal","id":"unrelated","baseUrl":"https://private.invalid"}]`)
	writeChatFixture(t, filepath.Join(home, settings), `{"theme":"dark"}`)
	selected := func() map[string]any {
		t.Helper()
		save()
		data, err := os.ReadFile(file)
		must(t, err)
		if strings.Contains(string(data), "fixture-credential") {
			t.Fatal("raw credential stored")
		}
		doc, err := nativeDocument(r.Files[0], data)
		must(t, err)
		rows := doc["items"].([]any)
		if len(rows) != len(s.Models)+1 || rows[0].(map[string]any)["name"] != "personal" {
			t.Fatal("lost another connection")
		}
		linked := nativeRead(t, home, settings)
		ref := linked["byokConnection"].(map[string]any)
		if linked["theme"] != "dark" || ref["model"] != s.Model || !validRecordID(ref["id"].(string)) {
			t.Fatal("invalid connection reference")
		}
		for _, row := range rows {
			m := row.(map[string]any)
			if m["id"] == ref["id"] && m["revision"] == ref["revision"] && m["model"] == ref["model"] && m["credentialRef"] == "env:ORCABOX_API_KEY" {
				return m
			}
		}
		t.Fatal("dangling selection")
		return nil
	}
	original := selected()
	slices.Reverse(s.Models)
	same := selected()
	if original["id"] != same["id"] || same["revision"] != json.Number("1") || original["updatedAt"] != same["updatedAt"] {
		t.Fatal("reordering invalidated the selection")
	}
	s.Gateway = "https://another.invalid/v1"
	updated := selected()
	if original["id"] != updated["id"] || updated["revision"] != json.Number("2") || original["createdAt"] != updated["createdAt"] || updated["baseUrl"] != s.Gateway {
		t.Fatal("route did not advance its revision")
	}
}

func TestProfilePatchWaitsForSelection(t *testing.T) {
	home, s, save := savedProfile(t, "deepseek-harness")
	path := filepath.Join(home, ".dsh", "cordis.patch.yml")
	writeChatFixture(t, path, "- id: personal\n  config: { keep: true }\n- id: agent-default-model\n  config: { model: personal/before }\n")
	s.Model = ""
	save()
	data := readChatFixture(t, path)
	if !strings.Contains(data, "personal/before") || !strings.Contains(data, s.Models[1]) || strings.Contains(data, "auxiliary-model") {
		t.Fatal("discovery changed the default before a selection")
	}
	s.Model = s.Models[1]
	save()
	data = readChatFixture(t, path)
	if strings.Count(data, "agent-default-model") != 1 || !strings.Contains(data, "auxiliary-model") || strings.Contains(data, "personal/before") || !strings.Contains(data, "keep:") {
		t.Fatal("default update lost a sibling or duplicated a patch")
	}
	s.Model = ""
	save()
	data = readChatFixture(t, path)
	if strings.Contains(data, "agent-default-model") || strings.Contains(data, "auxiliary-model") || !strings.Contains(data, s.Models[0]) || !strings.Contains(data, "keep:") {
		t.Fatal("selection reset removed the wrong rows")
	}
}

func TestProfileDelimiterConflictDoesNotCorruptList(t *testing.T) {
	home, s, save := savedProfile(t, "openclaude")
	save()
	path := filepath.Join(home, ".openclaude.json")
	before := readChatFixture(t, path)
	s.Models = append(s.Models, "org/one,two")
	save()
	if len(s.NativeConfig.Incompatible) != 1 || s.NativeConfig.BackedUp || readChatFixture(t, path) != before {
		t.Fatal("ambiguous ID split the old list")
	}
}
