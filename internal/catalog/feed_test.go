package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"orcabox/internal/schema"
	"orcabox/recipes"
)

func TestTeamRecipes(t *testing.T) {
	c, err := New(t.TempDir(), func(r schema.Recipe) bool { return r.Carrier == "npm_bundle" })
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"http://example.org", "https://user:pass@example.org/", "https://example.org/?key=secret"} {
		if c.SetFeed(addr) == nil {
			t.Fatalf("unsafe address %s accepted", addr)
		}
	}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(recipes.Agents) }))
	defer s.Close()
	if err = c.SetFeed(s.URL); err != nil {
		t.Fatal(err)
	}
	rules, err := readFeed(context.Background(), s.Client(), s.URL)
	if err != nil || len(rules) != 16 {
		t.Fatal("expected sixteen npm recipes", err)
	}
	c.feed.Rules = []schema.Override{{ID: "codex", Package: "team-codex", Command: "codex"}}
	if got := c.Snapshot(nil).Agents[1].Package; got != "team-codex" {
		t.Fatalf("team package ignored (%s)", got)
	}
	if got := c.Snapshot(rules).Agents[1].Package; got != "@openai/codex" {
		t.Fatalf("local override ignored (%s)", got)
	}
	for _, raw := range []string{
		`[{"id":"codex","carrier":"npm_bundle","package":"https://pkg.invalid/file","command":"codex"}]`,
		`[{"id":"codex","carrier":"npm_bundle","package":"pkg","command":"cmd /c test"}]`,
		`[{"id":"codex","carrier":"installer_capture","url":"http://example.invalid"}]`,
	} {
		if _, err = feedRules([]byte(raw)); err == nil {
			t.Fatal("invalid feed accepted")
		}
	}
}
