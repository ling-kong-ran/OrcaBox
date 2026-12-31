package installer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

func extensionSample(version string) sample {
	f := fixture("update-ext", version)
	f.m.Skills = nil
	f.m.MCPs = nil
	f.files = map[string]string{}
	f.m.Files = map[string]string{}
	f.m.Extensions = []schema.Extra{
		{ID: "rule-office", Name: "协作方式", Kind: "rule", Target: "rules/rule-office", Source: "local"},
		{ID: "role-audit", Alias: "audit", Name: "审查员", Kind: "role", Target: "roles/role-audit", Source: "local"},
		{ID: "command-summary", Alias: "summary", Name: "归纳", Kind: "command", Target: "commands/command-summary", Source: "local"},
		{ID: "plugin-demo", Name: "主题", Kind: "plugin", Target: "plugins/plugin-demo", Source: "local"},
	}
	for _, x := range f.m.Extensions {
		f.files[x.Target+"/"+schema.ExtensionEntry(x.Kind)] = x.Kind + " " + version
	}
	f.files["plugins/plugin-demo/orca-plugin.json"] = `{"manifestVersion":2,"id":"demo","version":"` + version + `.0.0","name":"Demo","execution":"data"}`
	f.files["plugins/plugin-demo/themes/demo.json"] = `{"id":"demo"}`
	for name, data := range f.files {
		f.m.Files[name] = digest(data)
	}
	return f
}

func TestExtensionDeltaAndLocalOverrides(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	req := schema.InstallRequest{ZipPath: fixture("full", "1").archive(t), InstallDir: dir, Isolated: true}
	must(t, Install(ctx, req, nil))
	ext := extensionSample("1")
	req.ZipPath = ext.archive(t)
	req.Extras = []schema.Extra{ext.m.Extensions[2]}
	req.Extras[0].Target = t.TempDir()
	mine := filepath.Join(req.Extras[0].Target, "command.md")
	put(t, mine, "my first command")
	req.Builtins = []schema.Extra{ext.m.Extensions[1]}
	req.Builtins[0].Target = t.TempDir()
	put(t, filepath.Join(req.Builtins[0].Target, "agent.md"), "local team role")
	must(t, Install(ctx, req, nil))
	check := func(version, command string) {
		t.Helper()
		s, err := Detect(dir)
		must(t, err)
		if s == nil || len(s.Extensions) != 4 || len(s.Agents) != 1 || len(s.Skills) != 1 || len(s.MCPs) != 2 || len(s.Plugins) != 0 || len(s.ExtensionFiles) != 0 {
			t.Fatalf("incorrect isolated state %+v", s)
		}
		for path, want := range map[string]string{
			"rules/builtin/rule-office/AGENTS.md":          "rule " + version,
			"roles/builtin/role-audit/agent.md":            "local team role",
			"commands/user/command-summary/command.md":     command,
			"plugins/builtin/plugin-demo/themes/demo.json": `{"id":"demo"}`,
		} {
			if got := content(t, filepath.Join(dir, path)); got != want {
				t.Fatal(path, got, want)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "commands/builtin/command-summary/command.md")); !os.IsNotExist(err) {
			t.Fatal("personal copy shadowed")
		}
	}
	check("1", "my first command")
	put(t, mine, "personal update")
	req.ZipPath = extensionSample("2").archive(t)
	must(t, Install(ctx, req, nil))
	check("2", "personal update")
	req.Extras = nil
	req.ZipPath = extensionSample("3").archive(t)
	must(t, Install(ctx, req, nil))
	check("3", "personal update")
	must(t, Rollback(ctx, dir, true, nil))
	check("2", "personal update")
	must(t, Rollback(ctx, dir, true, nil))
	check("1", "my first command")
	must(t, Rollback(ctx, dir, true, nil))
	s, err := Detect(dir)
	must(t, err)
	if len(s.Extensions) != 0 || s.CanRollback {
		t.Fatal("rollback left extensions")
	}
}

// Exercise the non-isolated integration path with an isolated OS profile,
// no installable agents, and no desktop or network configuration.
func TestTeamDocumentsInstallUpdateRollback(t *testing.T) {
	home, dir := isolatedServiceProfile(t), physicalTempDir(t)
	off := false
	install := schema.InstallRequest{InstallDir: dir, InstallOrcaTools: &off, PreferChat: &off}
	deploy := func(previous *schema.State, text string) *schema.State {
		t.Helper()
		next := &schema.State{InstallDir: dir}
		next.PackType = "update-ext"
		for _, e := range extensionSample("1").m.Extensions {
			if !schema.DocumentKind(e.Kind) {
				continue
			}
			e.Target = extraPath(e)
			next.Extensions = append(next.Extensions, e)
			put(t, filepath.Join(dir, e.Target, schema.ExtensionEntry(e.Kind)), text)
		}
		must(t, integrate(next, previous, install, reporter(nil)))
		var stored schema.State
		must(t, json.Unmarshal([]byte(content(t, filepath.Join(dir, stateName))), &stored))
		files := 0
		for _, e := range next.Extensions {
			r := stored.DocumentSync[e.Kind]
			if r == nil || r.Files < 5 || r.Failed != 0 {
				t.Fatalf("missing sync report for %s: %+v", e.Kind, r)
			}
			files += r.Files
		}
		if len(stored.ExtensionFiles) != files || len(stored.Warnings) != 0 {
			t.Fatal("unexpected sync report", stored.Warnings)
		}
		return &stored
	}
	files := map[string]string{
		"rule":    ".config/opencode/AGENTS.md",
		"role":    ".codex/agents/audit.toml",
		"command": ".gemini/commands/summary.toml",
	}
	created := []string{".claude/CLAUDE.md", ".agents/skills/role-audit/SKILL.md", ".agents/skills/summary/SKILL.md"}
	for _, rel := range files {
		put(t, filepath.Join(home, rel), "personal "+rel)
	}
	check := func(s *schema.State, text string) {
		t.Helper()
		if len(s.Warnings) > 0 {
			t.Fatal(s.Warnings)
		}
		for kind, rel := range files {
			if !strings.Contains(content(t, filepath.Join(home, rel)), text) {
				t.Fatal("wrong deployment", kind, rel)
			}
		}
		for _, rel := range created {
			if !strings.Contains(content(t, filepath.Join(home, rel)), text) {
				t.Fatal("missing generated file", rel)
			}
		}
	}
	initial := &schema.State{InstallDir: dir}
	v1 := deploy(initial, "team 1")
	check(v1, "team 1")
	v2 := deploy(v1, "team 2")
	check(v2, "team 2")
	for kind := range files {
		if v1.DocumentSync[kind].Backups != 1 || v2.DocumentSync[kind].Backups != v2.DocumentSync[kind].Files {
			t.Fatal("incorrect backup scope", kind)
		}
	}
	for _, e := range v1.Extensions {
		put(t, filepath.Join(dir, e.Target, schema.ExtensionEntry(e.Kind)), "team 1")
	}
	must(t, integrate(v1, v2, schema.InstallRequest{}, reporter(nil)))
	check(v1, "team 1")
	must(t, integrate(initial, v1, schema.InstallRequest{}, reporter(nil)))
	for _, rel := range created {
		if _, err := os.Lstat(filepath.Join(home, rel)); !os.IsNotExist(err) {
			t.Fatal("left file on rollback", rel)
		}
	}
	for _, rel := range files {
		if content(t, filepath.Join(home, rel)) != "personal "+rel || len(initial.Warnings) != 0 {
			t.Fatal("second rollback lost the original", rel, initial.Warnings)
		}
	}
}

func TestRejectInvalidDocumentOrMismatchedPlugin(t *testing.T) {
	for _, bad := range []string{"unsafe-alias", "redirect", "mismatched", "marker", "hidden-entry"} {
		t.Run(bad, func(t *testing.T) {
			f := extensionSample("1")
			switch bad {
			case "unsafe-alias":
				f.m.Extensions[1].Alias = "../audit"
			case "redirect":
				f.m.Extensions[0].Target = "agents/codex"
			case "mismatched":
				f.files["plugins/plugin-demo/orca-plugin.json"] = `{"manifestVersion":2,"id":"other","name":"other","version":"1","execution":"data"}`
			case "marker":
				f.files["rules/rule-office/AGENTS.md"] = "<!-- orcabox:rules:end -->"
			case "hidden-entry":
				f.m.Extensions[2].Entry = "main.js"
			}
			for filename, body := range f.files {
				f.m.Files[filename] = digest(body)
			}
			dir := t.TempDir()
			ctx := context.Background()
			req := schema.InstallRequest{ZipPath: fixture("full", "1").archive(t), InstallDir: dir, Isolated: true}
			must(t, Install(ctx, req, nil))
			req.ZipPath = f.archive(t)
			if Install(ctx, req, nil) == nil {
				t.Fatal("malformed extension accepted")
			}
			s, err := Detect(dir)
			must(t, err)
			if len(s.Extensions) != 0 || s.CanRollback {
				t.Fatal("invalid content published")
			}
		})
	}
}
