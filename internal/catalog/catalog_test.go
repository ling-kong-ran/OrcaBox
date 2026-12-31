package catalog

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"orcabox/internal/schema"
)

func TestCacheAndMerge(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/native-chat.md" {
			fmt.Fprint(w, "Structured chat covers **Example Agent** and **Pi**.")
			return
		}
		fmt.Fprint(w, "| Agent | Notes | Docs |\n|---|---|---|\n| Kimi | launcher | link |\n| Example Agent | npm install -g @org/example | |\n| Other | | |\n| Foo | | |\n| Bar | | |\n| Baz | | |\n| Gemini CLI | deprecated | |")
	}))
	defer s.Close()
	dir := t.TempDir()
	supported := func(r schema.Recipe) bool { return r.Package != "" }
	c, err := New(dir, supported)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.Snapshot(nil).Agents); n != 22 {
		t.Fatalf("unexpected builtins: %d", n)
	}
	c.base = s.URL + "/"
	c.Sync(context.Background(), false)
	restored, err := New(dir, supported)
	if err != nil {
		t.Fatal(err)
	}
	restored.base = c.base
	restored.Sync(context.Background(), false)
	if calls.Load() != 2 {
		t.Fatal("cache missed")
	}
	s.Close()
	restored.Sync(context.Background(), true)
	snap := restored.Snapshot([]schema.Override{{ID: "other", Package: "other-cli", Command: "other"}})
	if snap.Warning == "" || snap.SyncedAt == "" || len(snap.Agents) != 27 {
		t.Fatalf("cache not retained: %+v", snap)
	}
	if a := snap.Agents[22]; !a.Chat || a.Package != "@org/example" || !a.Available {
		t.Fatalf("invalid npm fallback: %+v", a)
	}
	if a := snap.Agents[23]; a.Package != "other-cli" || !a.Available {
		t.Fatalf("invalid override: %+v", a)
	}
	featured := 0
	for _, a := range snap.Agents {
		if a.Featured {
			featured++
		}
	}
	if featured != 6 {
		t.Fatalf("featured: %d", featured)
	}
}

func TestLiveCatalog(t *testing.T) {
	if os.Getenv("ORCABOX_LIVE") != "1" {
		t.Skip("opt in with ORCABOX_LIVE=1")
	}
	c, err := New(t.TempDir(), func(r schema.Recipe) bool { return r.Package != "" })
	if err != nil {
		t.Fatal(err)
	}
	c.Sync(context.Background(), true)
	s := c.Snapshot(nil)
	if s.Warning != "" || len(s.Agents) < 25 {
		t.Fatalf("live sync: %s (%d)", s.Warning, len(s.Agents))
	}
	t.Logf("live catalog: %d agents, %s", len(s.Agents), s.SyncedAt)
}

func TestCatalogAliasesAndRetirementAreDataDriven(t *testing.T) {
	const table = "| Agent | Notes |\n| --- | --- |\n| Gemini CLI | working |\n| Old sample | DEPRECATED |\n| Another sample | no longer supported |\n| Custom | launcher |\n| OMP (oh-my-pi) | launcher |\n| OMP | duplicate |"
	rows := parse(table, "Structured chat covers **OMP**.")
	if len(rows) != 3 || rows[0].ID != "gemini-cli" || rows[1].ID != "custom" || rows[2].ID != "omp" || !rows[2].Chat {
		t.Fatal(rows)
	}
	c, err := New(t.TempDir(), func(schema.Recipe) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range c.builtins {
		if normalize(r.Name) != r.ID || normalize(r.ID) != r.ID {
			t.Fatalf("ambiguous catalog alias %s", r.ID)
		}
		if r.Featured && (r.Card == nil || r.Card.Mark == "" || r.Card.Description == "" || r.Card.Tone == "") {
			t.Fatal("missing card", r.ID)
		}
	}
}
