package extensions

import (
	"strings"
	"testing"

	"orcabox/internal/schema"
)

func TestImportDocument(t *testing.T) {
	rule, err := ImportDocument("rule", "AGENTS.md", "\ufeff---\r\nalways: true\r\n---\r\nUse UTF-8.\r\n")
	if err != nil || rule.Alias != "" || rule.Content != "---\nalways: true\n---\nUse UTF-8.\n" {
		t.Fatal(rule, err)
	}
	role, err := ImportDocument("role", "auditor.md", "---\nname: 质量复核\ndescription: Review patch\nmodel: vendor/model\ntools: all\nhooks:\n  init: unsafe\n---\n\nInspect changes.\n")
	if err != nil || role.Name != "质量复核" || role.Description != "Review patch" || role.Alias != "auditor" || role.Content != "Inspect changes.\n" {
		t.Fatal(role, err)
	}
	parsed, err := ImportDocument("role", "test.toml", "name='reviewer'\nmodel='skip'\ndeveloper_instructions='Do not edit.'")
	if err != nil || parsed.Alias != "reviewer" || parsed.Content != "Do not edit." {
		t.Fatal(parsed, err)
	}
	prompt, err := ImportDocument("command", "minutes.md", "---\ndescription: Summary\n---\nSummarize $ARGUMENTS")
	if err != nil || prompt.Alias != "minutes" || prompt.Content != "Summarize $ARGUMENTS" {
		t.Fatal(prompt, err)
	}
}

func TestInvalidInputs(t *testing.T) {
	for _, name := range []string{"../../x", "Upper", "my.name", "test/alias", "x--y", "1example", strings.Repeat("a", 49)} {
		if ValidAlias(name) {
			t.Fatal("bad alias", name)
		}
	}
	for _, v := range []string{"", " \n", "\x00text", "<!-- OrcaBox:rules:start -->", strings.Repeat("x", MaxDocument+1)} {
		if ValidateText(v) == nil {
			t.Fatal("bad content accepted")
		}
	}
	for _, name := range []string{"../AGENTS.md", "agent.exe", "x.toml", "a\\b.md"} {
		if _, err := ImportDocument("command", name, "body"); err == nil {
			t.Fatal("accepted", name)
		}
	}
	x := schema.Extra{Kind: "role", ID: "role-a", Alias: "a", Name: "Role", Source: "local"}
	if err := CheckExtra(x); err != nil {
		t.Fatal(err)
	}
	x.Alias = "b"
	if CheckExtra(x) == nil {
		t.Fatal("mismatch")
	}
	x = schema.Extra{Kind: "rule", ID: "team", Name: "<!-- ORCABOX:rules:end -->", Source: "local"}
	if CheckExtra(x) == nil {
		t.Fatal("rule marker in title")
	}
}

func TestImportPortableDefinitions(t *testing.T) {
	for name, body := range map[string]string{
		"review.json": `{"name":"review","prompt":"Review code","tools":["*"],"model":"private"}`,
		"review.yaml": "---\nname: review\nmodel: private\ntools: ['*']\n---\nReview code",
		"review.toml": "name = 'review'\ndeveloper_instructions = 'Review code'\nmodel = 'private'",
	} {
		d, err := ImportDocument("role", name, body)
		if err != nil || d.Content != "Review code" || d.Alias != "review" || d.Description != "" {
			t.Fatal(name, err, d)
		}
	}
	d, err := ImportDocument("command", "notes.toml", "prompt = 'Summarize {{args}}'")
	if err != nil || d.Content != "Summarize $ARGUMENTS" || d.Alias != "notes" {
		t.Fatal(err, d)
	}
	if _, err := ImportDocument("role", "link.json", `{"prompt":"file:///external.txt"}`); err == nil {
		t.Fatal("file reference imported")
	}
}
