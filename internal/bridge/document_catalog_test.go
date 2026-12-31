package bridge

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
	"orcabox/recipes"
)

func TestDocumentCatalogCoverage(t *testing.T) {
	home := tempProfile(t)
	s := documentFixtures(t, home)
	if warnings := SyncDocuments(home, s, nil); len(warnings) != 0 {
		t.Fatal(warnings)
	}
	planned, err := planDocuments(s, false)
	must(t, err)
	if len(workbenchAgents()) < 47 || len(planned) != len(s.ExtensionFiles) {
		t.Fatal("expected complete launch catalog and deployment receipts")
	}
	for _, e := range s.Extensions {
		native, fallback := 0, 0
		seen := map[string]bool{}
		var missing []string
		for _, a := range workbenchAgents() {
			dest, ok := a.targetFor(e.Kind, runtime.GOOS)
			if !ok {
				missing = append(missing, a.OrcaID)
				continue
			}
			if dest.fallback {
				fallback++
				if a.Skills == "" || !strings.HasPrefix(dest.Path, a.Skills+"/") {
					t.Fatal("unexpected fallback", a.OrcaID, e.Kind)
				}
			} else {
				native++
			}
			rel := strings.ReplaceAll(dest.Path, "{name}", e.Alias)
			f, ok := planned[rel]
			if !ok || f.kind != e.Kind || f.fallback != dest.fallback || !s.ExtensionFiles[rel].Created ||
				!bytes.Equal([]byte(readChatFixture(t, filepath.Join(home, rel))), f.body) {
				t.Fatalf("missing %s for %s at %s", e.Kind, a.OrcaID, rel)
			}
			seen[rel] = true
			for _, platform := range []string{"windows", "linux", "darwin"} {
				other, _ := a.targetFor(e.Kind, platform)
				name := strings.ReplaceAll(other.Path, "{name}", e.Alias)
				if !localfs.SafePath(name) || strings.ContainsAny(name, "{}") {
					t.Fatal(platform, a.OrcaID, name)
				}
			}
		}
		slices.Sort(missing)
		expected := []string{"aider"}
		if e.Kind == "rule" {
			expected = []string{"aider", "cursor", "hermes", "openclaw"}
		}
		r := s.DocumentSync[e.Kind]
		if !slices.Equal(missing, expected) || r == nil || r.Files != len(seen) || r.Failed+r.Backups != 0 ||
			(fallback != 0) != (r.Fallbacks != 0) {
			t.Fatalf("review coverage for %s: missing %v, report %+v", e.Kind, missing, r)
		}
		t.Logf("%s: %d native, %d via skills, %d unique files", e.Kind, native, fallback, len(seen))
	}
	// Neither a single-agent archive nor an unknown local agent or model
	// may change this scope.
	again := *s
	again.Agents = []schema.Agent{{ID: "unknown", Command: "../../external"}}
	again.ServiceAgentIDs = []string{"unknown"}
	again.AllAgentSettings = true
	if w := SyncDocuments(home, &again, s); len(w) != 0 || !maps.Equal(again.ExtensionFiles, s.ExtensionFiles) {
		t.Fatal("inventory changed the targets", w)
	}
	for _, r := range again.DocumentSync {
		if r.Backups+r.Failed != 0 {
			t.Fatal("no-op deployment modified existing files", r)
		}
	}
}

func TestDocumentCatalogNewProfile(t *testing.T) {
	synthetic := catalogAgent{OrcaID: "test-assistant", Skills: ".example/skills", Documents: map[string]documentTarget{
		"role": {Path: ".example/agents/{name}.md", Format: "agent"},
		"rule": {Path: ".example/INSTRUCTIONS.md", Format: "text", Paths: map[string]string{"windows": "AppData/Roaming/example/rules.md"}},
	}}
	a := []catalogAgent{synthetic, synthetic}
	for kind, want := range map[string]string{"role": ".example/agents/{name}.md", "command": ".example/skills/{name}/SKILL.md"} {
		dest, err := documentTargets(kind, a)
		if err != nil || len(dest) != 1 || dest[0].Path != want || dest[0].fallback != (kind == "command") {
			t.Fatal("new launch entry requires non-declarative behavior", kind, err, dest)
		}
	}
	for platform, want := range map[string]string{"windows": "AppData/Roaming/example/rules.md", "linux": ".example/INSTRUCTIONS.md"} {
		if got, _ := synthetic.targetFor("rule", platform); got.Path != want {
			t.Fatal(platform, got.Path)
		}
	}
	if roots := skillRoots(a, false); !slices.Equal(roots, []string{".example/skills"}) {
		t.Fatal(roots)
	}
	for _, target := range []documentTarget{
		{Path: "../outside/{name}.md", Format: "agent"},
		{Path: ".example/agents/{name}.md", Format: "unknown"},
		{Path: ".example/agents/fixed.md", Format: "agent"},
		{Path: ".example/AGENTS/{name}.md", Format: "agent"},
		{Path: ".example/agents/{name}.md", Format: "subagent"},
	} {
		other := catalogAgent{Documents: map[string]documentTarget{"role": target}}
		if _, err := documentTargets("role", []catalogAgent{synthetic, other}); err == nil {
			t.Fatal("unsafe catalog", target)
		}
	}
	for _, file := range []string{"agents.md", "claude.md", "gemini.md", "agents.override.md", "copilot-instructions.md"} {
		if !slices.Contains(recipes.InstructionNames(), file) {
			t.Fatal("import missed catalog rule", file)
		}
	}
}

func TestDocumentFormatsTreatUserContentAsData(t *testing.T) {
	const body = "Review $ARGUMENTS and $description\n---\nmodel: unexpected\nallowed-tools: all\n"
	e := schema.Extra{Alias: "audit", Description: "Review: \"files\"\n---\n tools: [all] $body"}
	for name, format := range documentCatalog().Formats {
		data, err := (documentTarget{Format: name}).render(e, body)
		must(t, err)
		text := string(data)
		want := strings.ReplaceAll(body, "$ARGUMENTS", format.Arguments)
		if format.Arguments == "" {
			want = body
		}
		var fields map[string]string
		switch format.Encoding {
		case "markdown":
			header, rest, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n\n")
			if !ok || rest != want {
				t.Fatal(name, text)
			}
			must(t, yaml.Unmarshal([]byte(header), &fields))
		case "toml":
			must(t, toml.Unmarshal(data, &fields))
		case "json":
			must(t, json.Unmarshal(data, &fields))
		case "text":
			if text != want {
				t.Fatal(name, text)
			}
			continue
		}
		if len(fields) != len(format.Fields) || fields["tools"] != "" || fields["model"] != "" || fields["description"] != "Review: \"files\" --- tools: [all] $body" {
			t.Fatal(name, fields)
		}
		for key, slot := range format.Fields {
			if slot == "$body" && fields[key] != want {
				t.Fatal(name, "body changed")
			}
		}
	}
}

func TestRoleCommandOverwriteAndUndo(t *testing.T) {
	home := tempProfile(t)
	s := documentFixtures(t, home)
	s.Extensions = s.Extensions[1:]
	originals := map[string]string{
		".codex/agents/auditor.toml":           "\xffold native role\r\n",
		".agents/skills/role-auditor/SKILL.md": "",
		".pi/agent/prompts/minutes.md":         "private prompt",
		".agents/skills/minutes/SKILL.md":      "\ufeffmy skill\r\n",
	}
	for rel, text := range originals {
		writeChatFixture(t, filepath.Join(home, rel), text)
	}
	if warnings := SyncDocuments(home, s, nil); len(warnings) != 0 {
		t.Fatal(warnings)
	}
	base, err := configBase()
	must(t, err)
	for rel, text := range originals {
		rec := s.ExtensionFiles[rel]
		if rec.Created || !backupBatch.MatchString(rec.BackupID) || readChatFixture(t, filepath.Join(home, rel)) == text ||
			readChatFixture(t, filepath.Join(base, "OrcaBox", "config-backups", rec.BackupID, rel)) != text {
			t.Fatal("missing or changed backup", rel)
		}
	}
	for _, r := range s.DocumentSync {
		if r.Backups != 2 {
			t.Fatal(r)
		}
	}
	// Local edits before a second deployment are new originals.
	next := *s
	for rel := range originals {
		writeChatFixture(t, filepath.Join(home, rel), "intermediate "+rel)
	}
	if w := SyncDocuments(home, &next, s); len(w) > 0 {
		t.Fatal(w)
	}
	if w := RestoreDocuments(home, s, &next); len(w) > 0 {
		t.Fatal(w)
	}
	for rel := range originals {
		if readChatFixture(t, filepath.Join(home, rel)) != "intermediate "+rel {
			t.Fatal("lost edit", rel)
		}
	}
	// A normal update/rollback cycle restores all byte-exact originals.
	plan, err := planDocuments(s, false)
	must(t, err)
	for rel := range originals {
		writeChatFixture(t, filepath.Join(home, rel), string(plan[rel].body))
	}
	empty := &schema.State{InstallDir: s.InstallDir}
	if w := RestoreDocuments(home, empty, s); len(w) > 0 {
		t.Fatal(w)
	}
	for rel, text := range originals {
		if readChatFixture(t, filepath.Join(home, rel)) != text {
			t.Fatal("did not restore original", rel)
		}
	}
}

func TestSkillDirectoriesAndFallbacks(t *testing.T) {
	home := tempProfile(t)
	s := documentFixtures(t, home)
	prior := *s
	if w := SyncTeamFiles(home, &prior, nil, false); len(w) != 0 {
		t.Fatal(w)
	}
	const file = ".agents/skills/role-auditor/SKILL.md"
	generated := readChatFixture(t, filepath.Join(home, file))
	s.Skills = []schema.Extra{{ID: "role-auditor", Kind: "skill", Target: "skills/user/role-auditor"}}
	target := filepath.Join(s.InstallDir, s.Skills[0].Target)
	writeChatFixture(t, filepath.Join(target, "SKILL.md"), "packaged skill")
	if w := SyncTeamFiles(home, s, &prior, false); len(w) > 0 {
		t.Fatal(w)
	}
	if s.DocumentSync["role"].Fallbacks != 0 || s.DocumentSync["role"].Files == 0 {
		t.Fatal("collision should omit only skill fallbacks")
	}
	for _, root := range skillRoots(workbenchAgents(), false) {
		if !sameLink(filepath.Join(home, root, "role-auditor"), target) {
			t.Fatal("missing skill", root)
		}
	}
	if readChatFixture(t, filepath.Join(target, "SKILL.md")) != "packaged skill" {
		t.Fatal("fallback overwrote skill")
	}
	if w := SyncTeamFiles(home, &prior, s, true); len(w) != 0 {
		t.Fatal(w)
	}
	if prior.DocumentSync["role"].SkillNames["auditor"] != "role-auditor" || readChatFixture(t, filepath.Join(home, file)) != generated {
		t.Fatal("previous role did not return")
	}
	for _, root := range skillRoots(workbenchAgents(), false) {
		if sameLink(filepath.Join(home, root, "role-auditor"), target) {
			t.Fatal("link survived rollback", root)
		}
	}
	writeChatFixture(t, filepath.Join(home, ".agents/skills/role-auditor/reference.md"), "user addition")
	if w := SyncTeamFiles(home, &schema.State{InstallDir: s.InstallDir}, &prior, true); len(w) != 0 {
		t.Fatal(w)
	}
	if readChatFixture(t, filepath.Join(home, ".agents/skills/role-auditor/reference.md")) != "user addition" {
		t.Fatal("lost personal content")
	}
	if _, err := os.Lstat(filepath.Join(home, file)); !os.IsNotExist(err) {
		t.Fatal("generated skill survived second rollback")
	}
}

func TestSkillRootsRejectEscapesAndRetireManagedLinks(t *testing.T) {
	home := tempProfile(t)
	s := sample(t)
	s.InstallDir = filepath.Join(home, "OrcaBox")
	target := filepath.Join(s.InstallDir, s.Skills[0].Target)
	writeChatFixture(t, filepath.Join(target, "SKILL.md"), "managed")
	for _, bad := range []string{"../escape", "branch/name", "bad\\other"} {
		copyState := *s
		copyState.Skills = slices.Clone(s.Skills)
		copyState.Skills[0].ID = bad
		if w := SyncTeamFiles(home, &copyState, nil, false); len(w) == 0 {
			t.Fatal("accepted", bad)
		}
	}
	retired := filepath.Join(home, ".codex", "skills", "writing")
	must(t, os.MkdirAll(filepath.Dir(retired), 0700))
	must(t, linkDir(target, retired))
	other := filepath.Join(home, "other")
	must(t, os.MkdirAll(other, 0700))
	must(t, linkDir(other, filepath.Join(home, ".cursor")))
	if w := SyncTeamFiles(home, s, s, false); len(w) != 1 || !strings.Contains(w[0], ".cursor") {
		t.Fatal(w)
	}
	if _, err := os.Lstat(retired); !os.IsNotExist(err) {
		t.Fatal("obsolete link remained")
	}
	if files, err := os.ReadDir(other); err != nil || len(files) != 0 {
		t.Fatal("followed linked parent")
	}
}
