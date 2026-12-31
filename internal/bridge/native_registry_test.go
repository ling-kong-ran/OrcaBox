package bridge

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"orcabox/internal/schema"
	"orcabox/recipes"
)

func TestEveryLaunchProfileHasAGatewayDecision(t *testing.T) {
	entries, targets := launchEntries(), workbenchAgents()
	if len(entries) != len(targets) || len(entries) == 0 {
		t.Fatal("incomplete launch registry")
	}
	registered := map[string]bool{}
	for i, a := range targets {
		entry := entries[i]
		if a.ID == "" || a.Name == "" || a.Command == "" || a.OrcaID != entry.ID {
			t.Fatalf("no trusted profile metadata for %s", entry.ID)
		}
		_, supported := nativeRules()[a.ID]
		if supported == (entry.GatewayLimit != "") {
			t.Fatalf("declare either a native profile or a documented limitation for %s", entry.ID)
		}
		if supported {
			registered[a.ID] = true
		}
	}
	for id, r := range nativeRules() {
		if !registered[id] {
			t.Fatalf("unreachable profile %s", id)
		}
		if r.LaunchKey && !slices.Contains(slices.Collect(maps.Values(r.Environment)), "$key") {
			t.Fatalf("missing credential binding for %s", id)
		}
	}
	t.Logf("%d launch targets, %d distinct native profiles", len(targets), len(registered))
}

func TestNativeScopeIncludesUndownloadableCLIsExactlyOnce(t *testing.T) {
	home, s := catalogFixture(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	s.Agents, s.ServiceAgentIDs, s.AllAgentSettings = nil, []string{}, true
	var packed []schema.Agent
	must(t, json.Unmarshal(recipes.Agents, &packed))
	// Neither inventory, fake package names, nor a protocol name embedded
	// in an opaque model ID are authority to add new native paths.
	s.NativeConfig = InstallNativeConfig(s, "first-service-key")
	if len(s.NativeConfig.Failed) != 0 || s.NativeConfig.BackedUp {
		t.Fatalf("first sync failed %v", s.NativeConfig.Failed)
	}
	var outside int
	for id, rule := range nativeRules() {
		name := catalogAgents()[id].Name
		if rule.API != nil {
			if !slices.Contains(s.NativeConfig.ProtocolLimited, name) {
				t.Fatal("unsupported format was activated", id)
			}
			continue
		}
		if !slices.Contains(s.NativeConfig.Applied, name) {
			t.Fatal("missing profile", id)
		}
		if !slices.ContainsFunc(packed, func(a schema.Agent) bool { return a.ID == id }) {
			outside++
		}
	}
	if outside == 0 {
		t.Fatal("native profiles restricted to offline artifacts")
	}
	before := s.NativeConfig
	s.Agents = []schema.Agent{{ID: "bogus", Command: "fake"}}
	s.NativeConfig = InstallNativeConfig(s, "first-service-key")
	if s.NativeConfig.BackedUp || !slices.Equal(before.Applied, s.NativeConfig.Applied) || len(s.NativeConfig.Failed) > 0 {
		t.Fatal("changing inventory changed the profile set or forced a rewrite", s.NativeConfig.Failed)
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "settings.json")); !os.IsNotExist(err) {
		t.Fatal("legacy client was modified")
	}
	data, err := json.Marshal(s.NativeConfig)
	must(t, err)
	if strings.Contains(string(data), "first-service-key") || strings.Contains(string(data), "example.invalid") {
		t.Fatal("private data in service report")
	}
}

func TestCredentialBoundToCompatibleEndpoint(t *testing.T) {
	home, s := catalogFixture(t)
	s.AllAgentSettings = true
	s.Gateway = "http://intranet.test/site/v1"
	const key = "private-test-credential"
	s.NativeConfig = InstallNativeConfig(s, key)
	if len(s.NativeConfig.Failed) > 0 || !slices.Contains(s.NativeConfig.RequiresHTTPS, "Freebuff") ||
		!slices.Contains(s.NativeConfig.CatalogApplied, "Cline CLI") {
		t.Fatal("a client-specific transport constraint blocked other assistants", s.NativeConfig.Failed)
	}
	for _, a := range workbenchAgents() {
		r, known := nativeRules()[a.ID]
		entries := catalogProfile(s, a).entries(s.Gateway, key)
		if !known || r.API != nil || r.SecureRemote {
			if strings.Contains(strings.Join(entries, " "), key) {
				t.Fatalf("credential published to unsupported route %s", a.ID)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "freebuff")); !os.IsNotExist(err) {
		t.Fatal("incompatible client created settings")
	}
	a := catalogAgents()["ante"]
	s.NativeConfig.Failed = []string{a.Name}
	before := orcaAgentsEnv{a.OrcaID: {"ORCABOX_API_KEY": "stale", "KEEP": "personal"}}
	result, err := mergeOrcaEnv(before, []string{a.OrcaID}, s.Gateway, key, map[string]*launchProfile{a.OrcaID: catalogProfile(s, a)}, true)
	must(t, err)
	if result[a.OrcaID]["KEEP"] != "personal" || result[a.OrcaID]["ORCABOX_API_KEY"] != "" {
		t.Fatal("new credential paired with the old native URL")
	}
}

func TestDeclaredProtocolControlsLaunchBindings(t *testing.T) {
	_, s := catalogFixture(t)
	s.Gateway = "http://lan.invalid/prefix/v1"
	s.ModelAPIs = schema.ModelAPIs{"generateContent": {1, 2}}
	// A different protocol can have longer IDs than this client accepts.
	s.Models = append(s.Models, strings.Repeat("a", MaxModelUnits))
	a := catalogAgents()["antigravity"]
	s.Agents = []schema.Agent{{ID: a.ID, Command: a.Command}}
	const key = "fixture-only-key"
	s.NativeConfig = InstallNativeConfig(s, key)
	if !slices.Contains(s.NativeConfig.CatalogApplied, a.Name) {
		t.Fatal("unrelated row blocked compatible models")
	}
	merge := func(before orcaAgentsEnv) orcaAgentsEnv {
		t.Helper()
		env, err := mergeOrcaEnv(before, []string{a.OrcaID}, s.Gateway, key, map[string]*launchProfile{a.OrcaID: catalogProfile(s, a)}, true)
		must(t, err)
		return env
	}
	active := merge(orcaAgentsEnv{a.OrcaID: {"KEEP": "value"}})
	if active[a.OrcaID]["GOOGLE_GEMINI_BASE_URL"] != "http://lan.invalid/prefix" || active[a.OrcaID]["GEMINI_API_KEY"] != key {
		t.Fatal("route or key was not passed to the selected client")
	}
	s.ModelAPIs = nil
	s.NativeConfig = InstallNativeConfig(s, key)
	after := merge(active)[a.OrcaID]
	if after["GOOGLE_GEMINI_BASE_URL"] != "" || after["GEMINI_API_KEY"] != "" || after["KEEP"] != "value" {
		t.Fatal("retired route retained its old key")
	}
	active[a.OrcaID]["GOOGLE_GEMINI_BASE_URL"] = "http://personal.invalid"
	active[a.OrcaID]["GEMINI_API_KEY"] = "own-account"
	if got := merge(active)[a.OrcaID]; got["GEMINI_API_KEY"] != "own-account" || got["GOOGLE_GEMINI_BASE_URL"] != "http://personal.invalid" {
		t.Fatal("retirement changed a personal override")
	}
}
