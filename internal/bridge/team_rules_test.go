package bridge

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"orcabox/internal/extensions"
	"orcabox/internal/schema"
)

func ruleFixture(t *testing.T, home string) *schema.State {
	t.Helper()
	s := documentFixtures(t, home)
	s.Extensions = s.Extensions[:1]
	return s
}

func TestTeamRuleScopeIndependentOfInventory(t *testing.T) {
	home := tempProfile(t)
	s := ruleFixture(t, home)
	s.Extensions = append(s.Extensions, schema.Extra{
		ID: "rule-extra", Name: "第二条", Kind: "rule", Source: "local", Target: "rules/builtin/rule-extra",
	})
	writeChatFixture(t, filepath.Join(s.InstallDir, s.Extensions[1].Target, "AGENTS.md"), "Second rule.")
	const want = "Use short sentences.\n\nSecond rule."
	// No agent, model, key, gateway, or previous installation. Resolve the
	// full catalog, including launchers without an OrcaBox packaging recipe.
	if w := SyncDocuments(home, s, nil); len(w) != 0 {
		t.Fatal(w)
	}
	var unsupported []string
	targets := map[string]bool{}
	for _, a := range workbenchAgents() {
		target, _ := a.targetFor("rule", runtime.GOOS)
		if target.Path == "" {
			unsupported = append(unsupported, a.OrcaID)
			continue
		}
		targets[target.Path] = true
		r := s.ExtensionFiles[target.Path]
		if !r.Created || r.Hash != extensions.Digest([]byte(want)) || r.BackupID != "" || readChatFixture(t, filepath.Join(home, target.Path)) != want {
			t.Fatalf("missed %s at %s", a.OrcaID, target.Path)
		}
		if target.Override != "" {
			if _, err := os.Lstat(filepath.Join(home, target.Override)); !os.IsNotExist(err) {
				t.Fatal("introduced a new override", a.OrcaID)
			}
		}
	}
	slices.Sort(unsupported)
	if !slices.Equal(unsupported, []string{"aider", "cursor", "hermes", "openclaw"}) {
		t.Fatalf("review user-level instructions for catalog changes: %v", unsupported)
	}
	if s.DocumentSync["rule"] == nil || s.DocumentSync["rule"].Files != len(targets) || len(s.ExtensionFiles) != len(targets) || s.DocumentSync["rule"].Backups+s.DocumentSync["rule"].Failed != 0 {
		t.Fatalf("incorrect deduplication or report: %+v", s.DocumentSync["rule"])
	}
	t.Logf("%d workbench entries use %d distinct rule files", len(workbenchAgents())-len(unsupported), len(targets))
	again := *s
	again.Agents = []schema.Agent{{ID: "untrusted", Command: "../../other"}}
	again.ServiceAgentIDs = []string{"untrusted"}
	again.AllAgentSettings = true
	if w := SyncDocuments(home, &again, s); len(w) != 0 || !maps.Equal(again.ExtensionFiles, s.ExtensionFiles) || again.DocumentSync["rule"].Backups != 0 {
		t.Fatal("inventory changed rule sync", w)
	}
	if _, err := os.Stat(filepath.Join(home, "OrcaBox", "config-backups")); !os.IsNotExist(err) {
		t.Fatal("duplicate backup for identical content", err)
	}
}

func TestTeamRuleBackupsAndOverrides(t *testing.T) {
	home := tempProfile(t)
	s := ruleFixture(t, home)
	s.Agents = []schema.Agent{{ID: "pi", Command: "pi"}}
	const original = "user-edited text\r\n\x00\xff"
	const desired = "Use short sentences.\n"
	const base = ".codex/AGENTS.md"
	const override = ".codex/AGENTS.override.md"
	untouched := []string{base, "some-project/AGENTS.md", ".claude/settings.json", ".kiro/steering/private.md", ".hermes/SOUL.md", ".openclaw/workspace/AGENTS.md"}
	for _, rel := range untouched {
		writeChatFixture(t, filepath.Join(home, rel), "personal file")
	}
	writeChatFixture(t, filepath.Join(home, override), original)
	writeChatFixture(t, filepath.Join(home, ".claude/CLAUDE.md"), desired)
	if w := SyncDocuments(home, s, nil); len(w) != 0 || s.DocumentSync["rule"].Backups != 1 {
		t.Fatal(w, s.DocumentSync["rule"])
	}
	if s.ExtensionFiles[base].Hash != "" || readChatFixture(t, filepath.Join(home, override)) != desired {
		t.Fatal("did not replace only the preferred file")
	}
	r := s.ExtensionFiles[override]
	dir, err := configBase()
	must(t, err)
	if !backupBatch.MatchString(r.BackupID) || readChatFixture(t, filepath.Join(dir, "OrcaBox", "config-backups", r.BackupID, override)) != original {
		t.Fatal("missing byte-exact backup")
	}
	stored, err := json.Marshal(s)
	must(t, err)
	if strings.Contains(string(stored), "user-edited text") || strings.Contains(string(stored), "Use short sentences") {
		t.Fatal("state leaked file contents")
	}
	var current schema.State
	must(t, json.Unmarshal(stored, &current))
	if w := RestoreDocuments(home, &schema.State{}, &current); len(w) != 0 {
		t.Fatal(w)
	}
	if readChatFixture(t, filepath.Join(home, override)) != original || readChatFixture(t, filepath.Join(home, ".claude/CLAUDE.md")) != desired {
		t.Fatal("rollback removed or changed pre-existing data")
	}
	for _, rel := range untouched {
		if readChatFixture(t, filepath.Join(home, rel)) != "personal file" {
			t.Fatal("unrelated file changed", rel)
		}
	}
}

func TestTeamRuleBackupFailureAndCorruption(t *testing.T) {
	home := tempProfile(t)
	s := ruleFixture(t, home)
	const rel = ".config/opencode/AGENTS.md"
	name := filepath.Join(home, rel)
	writeChatFixture(t, name, "keep before backup")
	base, err := configBase()
	must(t, err)
	block := filepath.Join(base, "OrcaBox", "config-backups")
	writeChatFixture(t, block, "blocked")
	w := SyncDocuments(home, s, nil)
	if len(w) != 1 || !strings.Contains(w[0], "备份") || s.DocumentSync["rule"].Failed != 1 || s.DocumentSync["rule"].Files == 0 || s.ExtensionFiles[rel].Hash != "" || readChatFixture(t, name) != "keep before backup" {
		t.Fatal("a failed backup must protect just its own destination", w)
	}
	must(t, os.Remove(block))
	retry := *s
	if w := SyncDocuments(home, &retry, s); len(w) != 0 || retry.DocumentSync["rule"].Backups != 1 {
		t.Fatal("retry did not isolate the failed target", w)
	}
	rec := retry.ExtensionFiles[rel]
	saved := filepath.Join(block, rec.BackupID, rel)
	writeChatFixture(t, saved, "tampered")
	if w := RestoreDocuments(home, s, &retry); len(w) != 1 || !strings.Contains(w[0], "备份") || readChatFixture(t, name) != "Use short sentences.\n" {
		t.Fatal("corrupt backup was not rejected", w)
	}
	rec.BackupID = "../outside"
	rec.BackupHash = extensions.Digest([]byte("outside"))
	writeChatFixture(t, filepath.Join(base, "OrcaBox", "outside", rel), "outside")
	retry.ExtensionFiles[rel] = rec
	if w := RestoreDocuments(home, s, &retry); len(w) != 1 || readChatFixture(t, name) != "Use short sentences.\n" {
		t.Fatal("untrusted state selected a restore path", w)
	}
}

func TestTeamRuleScopeGuards(t *testing.T) {
	for _, targets := range [][]documentTarget{
		{{Path: "../escape"}},
		{{Path: ".config/ok", Override: "../escape"}},
		{{Path: ".config/first"}, {Path: ".config/FIRST"}},
		{{Path: ".config/first"}, {Path: ".config/first", Override: ".config/other"}},
		{{Path: ".config/first"}, {Path: ".config/other", Override: ".config/first"}},
	} {
		var agents []catalogAgent
		for _, target := range targets {
			target.Format = "text"
			agents = append(agents, catalogAgent{Documents: map[string]documentTarget{"rule": target}})
		}
		if _, err := documentTargets("rule", agents); err == nil {
			t.Fatal("accepted unsafe rule targets")
		}
	}
	home := tempProfile(t)
	rules := ruleFixture(t, home)
	rules.Isolated = true
	for _, s := range []*schema.State{rules, {}} {
		if w := SyncDocuments(home, s, nil); len(w) != 0 || len(s.ExtensionFiles) > 0 || s.DocumentSync["rule"] != nil {
			t.Fatal("unexpected changes", w)
		}
	}
	for _, a := range workbenchAgents() {
		target, _ := a.targetFor("rule", runtime.GOOS)
		if target.Path != "" {
			if _, err := os.Lstat(filepath.Join(home, target.Path)); !os.IsNotExist(err) {
				t.Fatal("wrote rules without a deployment", target.Path)
			}
		}
	}
}

func TestTeamRuleChangingOverrideKeepsEarlierBackup(t *testing.T) {
	home := tempProfile(t)
	first := ruleFixture(t, home)
	const base = ".codex/AGENTS.md"
	const override = ".codex/AGENTS.override.md"
	path := func(rel string) string { return filepath.Join(home, rel) }
	writeChatFixture(t, path(base), "base before installation")
	if w := SyncDocuments(home, first, nil); len(w) != 0 {
		t.Fatal(w)
	}
	writeChatFixture(t, path(override), "added between installations")
	second := *first
	if w := SyncDocuments(home, &second, first); len(w) != 0 || second.ExtensionFiles[override].BackupID == "" {
		t.Fatal("override backup missing", w)
	}
	if w := RestoreDocuments(home, first, &second); len(w) != 0 || first.ExtensionFiles[base].BackupID == "" || readChatFixture(t, path(override)) != "added between installations" {
		t.Fatal("wrong file restored", w)
	}
	if w := RestoreDocuments(home, &schema.State{}, first); len(w) != 0 || readChatFixture(t, path(base)) != "base before installation" {
		t.Fatal("base backup lost", w)
	}
}
