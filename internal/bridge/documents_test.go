package bridge

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
	"orcabox/internal/schema"
)

func documentFixtures(t *testing.T, home string) *schema.State {
	t.Helper()
	s := &schema.State{InstallDir: filepath.Join(home, "OrcaBox")}
	s.Extensions = []schema.Extra{
		{ID: "rule-team", Name: "团队规范", Kind: "rule", Source: "local", Target: "rules/builtin/rule-team"},
		{ID: "role-auditor", Name: "复核", Description: "Review: \"API\" & tests", Alias: "auditor", Kind: "role", Source: "local", Target: "roles/builtin/role-auditor"},
		{ID: "command-minutes", Name: "纪要", Alias: "minutes", Kind: "command", Source: "local", Target: "commands/builtin/command-minutes"},
	}
	bodies := []string{"Use short sentences.\n", "Review changes.\nDo not edit.", "Summarize $ARGUMENTS"}
	for i, e := range s.Extensions {
		writeChatFixture(t, filepath.Join(s.InstallDir, e.Target, schema.ExtensionEntry(e.Kind)), bodies[i])
	}
	return s
}

func TestDocumentDeliveryAndRollback(t *testing.T) {
	home := tempProfile(t)
	s := documentFixtures(t, home)
	path := func(rel string) string { return filepath.Join(home, rel) }
	rules := path(".codex/AGENTS.md")
	const personal = "\ufeffKeep my policy.\r\n"
	writeChatFixture(t, rules, personal)
	writeChatFixture(t, path(".claude/CLAUDE.md"), "")
	if warnings := SyncDocuments(home, s, nil); len(warnings) != 0 || s.DocumentSync["rule"] == nil || s.DocumentSync["rule"].Files < 5 || s.DocumentSync["rule"].Backups != 2 || len(s.ExtensionFiles) != s.DocumentSync["rule"].Files+s.DocumentSync["role"].Files+s.DocumentSync["command"].Files {
		t.Fatalf("first sync %#v %#v", warnings, s.ExtensionFiles)
	}
	original := readChatFixture(t, rules)
	if original != "Use short sentences.\n" || readChatFixture(t, path(".claude/CLAUDE.md")) != original {
		t.Fatal(original)
	}
	var role struct {
		Name         string `toml:"name"`
		Description  string `toml:"description"`
		Instructions string `toml:"developer_instructions"`
	}
	must(t, toml.Unmarshal([]byte(readChatFixture(t, path(".codex/agents/auditor.toml"))), &role))
	if role.Name != "auditor" || role.Description != s.Extensions[1].Description || role.Instructions != "Review changes.\nDo not edit." {
		t.Fatal(role)
	}
	for rel, match := range map[string]string{
		".claude/agents/auditor.md":            "name: auditor",
		".config/opencode/agents/auditor.md":   "mode: subagent",
		".agents/skills/role-auditor/SKILL.md": "name: role-auditor",
		".claude/commands/minutes.md":          "Summarize $ARGUMENTS",
		".pi/agent/prompts/minutes.md":         "Summarize $ARGUMENTS",
		".config/opencode/commands/minutes.md": "Summarize $ARGUMENTS",
		".agents/skills/minutes/SKILL.md":      "name: minutes",
	} {
		data := readChatFixture(t, path(rel))
		if !strings.Contains(data, match) {
			t.Fatalf("%s missing %q: %s", rel, match, data)
		}
		header, _, ok := strings.Cut(strings.TrimPrefix(data, "---\n"), "\n---\n")
		var fields map[string]string
		must(t, yaml.Unmarshal([]byte(header), &fields))
		if !ok || fields["description"] == "" {
			t.Fatalf("missing front matter in %s", rel)
		}
	}
	same := *s
	if warnings := SyncDocuments(home, &same, s); len(warnings) != 0 || !maps.Equal(same.ExtensionFiles, s.ExtensionFiles) || same.DocumentSync["rule"].Backups != 0 || readChatFixture(t, rules) != original {
		t.Fatal("repeat changed files", warnings)
	}
	writeChatFixture(t, rules, original+"My suffix\r\n")
	writeChatFixture(t, filepath.Join(s.InstallDir, s.Extensions[0].Target, "AGENTS.md"), "New team instructions.")
	changed := same
	if warnings := SyncDocuments(home, &changed, &same); len(warnings) != 0 {
		t.Fatal(warnings)
	}
	data := readChatFixture(t, rules)
	if data != "New team instructions." || changed.DocumentSync["rule"].Backups != s.DocumentSync["rule"].Files {
		t.Fatal("rules were not fully replaced", data, changed.DocumentSync["rule"])
	}
	// The previous installation has its own deployed source again by
	// the time the installer calls RestoreDocuments.
	writeChatFixture(t, filepath.Join(s.InstallDir, s.Extensions[0].Target, "AGENTS.md"), original)
	if warnings := RestoreDocuments(home, &same, &changed); len(warnings) != 0 || readChatFixture(t, rules) != original+"My suffix\r\n" {
		t.Fatal("did not restore the edit made before update", warnings)
	}
	if warnings := RestoreDocuments(home, s, &same); len(warnings) != 0 || readChatFixture(t, rules) != original+"My suffix\r\n" {
		t.Fatal("no-op update rewound an extra version", warnings)
	}
	// A user edit after the original installation is protected on undo.
	writeChatFixture(t, rules, original)
	rollback := &schema.State{InstallDir: s.InstallDir}
	if warnings := RestoreDocuments(home, rollback, s); len(warnings) != 0 || len(rollback.ExtensionFiles) > 0 || rollback.DocumentSync["rule"] != nil {
		t.Fatal(warnings)
	}
	if readChatFixture(t, rules) != personal || readChatFixture(t, path(".claude/CLAUDE.md")) != "" {
		t.Fatal("lost original bytes on rollback")
	}
	for rel, r := range s.ExtensionFiles {
		if r.Created {
			if _, err := os.Stat(path(rel)); !os.IsNotExist(err) {
				t.Fatal("left extension", rel, err)
			}
		}
	}
}

func TestDocumentsKeepConflictsAndPersonalEdits(t *testing.T) {
	home := tempProfile(t)
	s := documentFixtures(t, home)
	existing := filepath.Join(home, ".claude/agents/auditor.md")
	writeChatFixture(t, existing, "private role")
	if warnings := SyncDocuments(home, s, nil); len(warnings) != 0 || s.DocumentSync["role"].Backups != 1 || readChatFixture(t, existing) == "private role" {
		t.Fatal(warnings, s.ExtensionFiles)
	}
	rules := filepath.Join(home, ".config/opencode/AGENTS.md")
	modified := strings.ReplaceAll(readChatFixture(t, rules), "short", "long")
	writeChatFixture(t, rules, modified)
	prompt := filepath.Join(home, ".pi/agent/prompts/minutes.md")
	writeChatFixture(t, prompt, "edited")
	empty := &schema.State{InstallDir: s.InstallDir}
	if warnings := RestoreDocuments(home, empty, s); len(warnings) < 2 {
		t.Fatal("hand edits not reported", warnings)
	}
	for p, want := range map[string]string{existing: "private role", rules: modified, prompt: "edited"} {
		if got := readChatFixture(t, p); got != want {
			t.Fatalf("overwrote %s", p)
		}
	}
}

func TestDocumentsDoNotFollowAliasesOrLinks(t *testing.T) {
	home := tempProfile(t)
	s := documentFixtures(t, home)
	s.Extensions[1].Alias = "../outside"
	if _, err := planDocuments(s, false); err == nil {
		t.Fatal("unsafe alias")
	}
	s.Extensions[1].Alias = "auditor"
	dir := t.TempDir()
	if err := os.Symlink(dir, filepath.Join(home, ".claude")); err != nil {
		t.Skip(err)
	}
	if warnings := SyncDocuments(home, s, nil); len(warnings) == 0 {
		t.Fatal("accepted link")
	}
	files, err := os.ReadDir(dir)
	must(t, err)
	if len(files) != 0 {
		t.Fatal("wrote through linked directory")
	}
}
