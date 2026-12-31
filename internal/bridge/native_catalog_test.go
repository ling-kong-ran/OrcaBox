package bridge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"orcabox/internal/schema"
	"orcabox/recipes"
)

func catalogFixture(t *testing.T) (string, *schema.State) {
	t.Helper()
	home, s := nativeServiceFixture(t)
	s.InstallDir = filepath.Join(home, "install")
	s.Models = []string{"tenant-A/common", "tenant-b/common", "组织/分组/模型", "original.Raw:V2"}
	s.Model = s.Models[2]
	for _, r := range nativeRules() {
		for _, v := range r.RejectEnv {
			t.Setenv(v, "")
		}
		for _, f := range r.Files {
			if f.HomeEnv != "" {
				t.Setenv(f.HomeEnv, "")
			}
		}
	}
	return home, s
}

func catalogFiles(t *testing.T, home string, r nativeRule) string {
	t.Helper()
	var all strings.Builder
	for _, f := range r.Files {
		resolved, err := f.resolvePath(home, f.Path)
		must(t, err)
		raw, err := os.ReadFile(filepath.Join(home, resolved))
		if os.IsNotExist(err) && (len(f.Catalog) == 0 || len(f.Catalog) == 1 && f.Catalog[0].WhenSelected) {
			continue
		}
		must(t, err)
		doc, err := nativeDocument(f, raw)
		must(t, err)
		data, err := json.Marshal(doc)
		must(t, err)
		all.Write(data)
	}
	return all.String()
}

func TestCatalogRecipes(t *testing.T) {
	var rules map[string]nativeRule
	d := json.NewDecoder(bytes.NewReader(recipes.Gateways))
	d.DisallowUnknownFields()
	must(t, d.Decode(&rules))
	if len(rules) == 0 || len(rules) != len(nativeRules()) {
		t.Fatal("missing native profiles")
	}
	seen := map[string]string{}
	validName := regexp.MustCompile(`^[A-Z_][A-Z_0-9]*$`)
	for id, r := range rules {
		if _, ok := catalogAgents()[id]; !ok || len(r.Files) == 0 || r.Model == "" {
			t.Errorf("unregistered or incomplete rule %s", id)
		}
		for k, v := range r.Environment {
			if !validName.MatchString(k) || (!slices.Contains([]string{"$key", "$anthropic", "$openai"}, v) && !regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`).MatchString(v)) {
				t.Error("nonliteral launcher setting", id)
			}
		}
		for _, file := range r.Files {
			if other, ok := seen[file.Path]; ok {
				t.Errorf("shared file %s and %s", id, other)
			}
			seen[file.Path] = id
			if !filepath.IsLocal(file.Path) {
				t.Fatal("non-local recipe")
			}
		}
	}
}

// Exercise every embedded profile, including future additions. Neither the
// opaque IDs nor the order of the catalog depend on a provider or brand.
func TestCatalogLifecycleAcrossRecipes(t *testing.T) {
	const key = "unpublished-test-secret"
	for _, id := range slices.Sorted(maps.Keys(nativeRules())) {
		t.Run(id, func(t *testing.T) {
			home, s := catalogFixture(t)
			r, a := nativeRules()[id], catalogAgents()[id]
			s.Agents = []schema.Agent{{ID: id, Command: a.Command}}
			s.Model = ""
			save := func(step string) {
				t.Helper()
				if r.API != nil {
					indexes := make([]int, len(s.Models))
					for i := range indexes {
						indexes[i] = i
					}
					s.ModelAPIs = schema.ModelAPIs{r.API.Name: indexes}
				}
				s.NativeConfig = ApplyNativeConfig(s, key)
				n := s.NativeConfig
				if n == nil || len(n.Failed) > 0 || len(n.Skipped) > 0 {
					t.Fatalf("failed %s: %+v", step, n)
				}
				encoded, err := json.Marshal(n)
				must(t, err)
				if bytes.Contains(encoded, []byte(key)) || bytes.Contains(encoded, []byte(home)) {
					t.Fatal("sensitive status")
				}
				if len(s.Models) > 0 {
					if !slices.Contains(n.CatalogApplied, a.Name) || slices.Contains(n.CatalogLimited, a.Name) != r.Partial {
						t.Fatalf("scope was misreported at %s", step)
					}
					files := catalogFiles(t, home, r)
					for _, v := range s.Models {
						if !strings.Contains(files, v) {
							t.Fatalf("a raw model ID was lost during %s", step)
						}
					}
					if strings.Contains(files, `"$id"`) || strings.Contains(files, `"$each"`) || strings.Contains(files, `"$byKey"`) || strings.Contains(files, `"$byID"`) {
						t.Fatal("unresolved template directive")
					}
				}
			}
			save("first discovery")
			s.Model = s.Models[2]
			save("choose")
			save("unchanged")
			if s.NativeConfig.BackedUp {
				t.Fatal("unchanged save wrote native configuration")
			}
			s.Model = s.Models[1]
			save("change default")
			first := s.Models[0]
			s.Models = []string{s.Model, "new/tenant/route"}
			save("remove and add")
			if strings.Contains(catalogFiles(t, home, r), first) {
				t.Fatal("delisted model retained")
			}
			old := s.Model
			s.Models = []string{"different/team", "other/team"}
			s.Model = ""
			save("retired selection")
			if strings.Contains(catalogFiles(t, home, r), old) {
				t.Fatal("unavailable default retained")
			}
			s.Gateway = "https://other.invalid/v1"
			s.Models = nil
			save("change account")
			if files := catalogFiles(t, home, r); strings.Contains(files, "different/team") || strings.Contains(files, "other/team") || strings.Contains(files, "example.invalid/inner") {
				t.Fatal("previous account still advertised")
			}
			s.Models = []string{"new/deployment"}
			s.Model = s.Models[0]
			save("fresh account")
		})
	}
}

func TestCatalogLegacyAndForeignEdits(t *testing.T) {
	home, s := catalogFixture(t)
	previous := s.Models
	s.Models = nil
	s.NativeConfig = ApplyNativeConfig(s, "old-key")
	legacy := s.NativeConfig.Managed["pi"]
	for _, digest := range legacy.CatalogHashes {
		legacy.ProviderHash = digest
	}
	legacy.CatalogHashes = nil
	s.NativeConfig.Managed["pi"] = legacy
	s.Models = previous
	s.NativeConfig = ApplyNativeConfig(s, "old-key")
	if len(s.NativeConfig.CatalogApplied) != 3 || len(s.NativeConfig.Failed) != 0 {
		t.Fatal("upgrade from a single model was blocked")
	}
	for _, rel := range []string{".pi/agent/models.json", ".claude/settings.json", ".codex/orcabox-models.json"} {
		f := filepath.Join(home, rel)
		orig := readChatFixture(t, f)
		custom := strings.ReplaceAll(orig, previous[0], "personal/team")
		if custom == orig {
			t.Fatal("model list was not initialized")
		}
		writeChatFixture(t, f, custom)
	}
	s.Models, s.Model = []string{"another/model"}, "another/model"
	n := ApplyNativeConfig(s, "new-key")
	if len(n.Failed) != 3 || len(n.Applied) > 0 || n.BackedUp {
		t.Fatalf("overwrote externally edited catalogs: %+v", n)
	}
	for _, rel := range []string{".pi/agent/models.json", ".claude/settings.json", ".codex/orcabox-models.json"} {
		if !strings.Contains(readChatFixture(t, filepath.Join(home, rel)), "personal/team") {
			t.Fatal("manual edit removed")
		}
	}
}

func TestCatalogLaunchScope(t *testing.T) {
	home, s := catalogFixture(t)
	s.Agents = nil
	must(t, json.Unmarshal(recipes.Agents, &s.Agents))
	ids := orcaAgentIDs(s.Agents)
	const key = "do-not-embed"
	original := orcaAgentsEnv{"other": {"USER": "preserved"}}
	profiles := map[string]*launchProfile{}
	for _, agent := range s.Agents {
		a, known := knownAgent(agent)
		if !known {
			t.Fatal("unmapped agent")
		}
		profiles[a.OrcaID] = catalogProfile(s, a)
		original[a.OrcaID] = map[string]string{"OPENAI_API_KEY": "stale", "ANTHROPIC_AUTH_TOKEN": "stale", "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST": "1", "KEEP": "preserved"}
	}
	after, err := mergeOrcaEnv(original, ids, s.Gateway, key, profiles, true)
	must(t, err)
	if after["other"]["USER"] != "preserved" {
		t.Fatal("unselected assistant changed")
	}
	for _, id := range ids {
		got := after[id]
		if got["KEEP"] != "preserved" {
			t.Fatal("lost unrelated field")
		}
		if profiles[id] != nil {
			if got["OPENAI_API_KEY"] != "" || got["CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST"] != "" || got["ORCABOX_GATEWAY_URL"] != s.Gateway {
				t.Fatal("re-enabled built-in providers", id)
			}
			if got["ANTHROPIC_AUTH_TOKEN"] != "" && (got["ANTHROPIC_AUTH_TOKEN"] != key || got["ANTHROPIC_BASE_URL"] != GatewayURLs(s.Gateway).Anthropic) {
				t.Fatal("credential without matching gateway route", id)
			}
		} else if got["OPENAI_BASE_URL"] != s.Gateway || got["OPENAI_API_KEY"] != key {
			t.Fatal("missing standard service route", id)
		}
	}
	again, err := mergeOrcaEnv(after, ids, s.Gateway, key, profiles, true)
	must(t, err)
	if !sameOrcaEnv(after, again) {
		t.Fatal("non-idempotent merge")
	}
	parent := append(serviceEnv("https://stale.invalid", "previous"), "KEEP=personal", "ANTHROPIC_MODEL=previous", "ORCABOX_API_KEY=previous")
	env := launchEnv(s, key, parent, home)
	for _, v := range env {
		if strings.Contains(v, "previous") || strings.Contains(v, key) || strings.Contains(v, "stale.invalid") {
			t.Fatal("global credential exposure")
		}
	}
	if !slices.Contains(env, "KEEP=personal") {
		t.Fatal("lost independent variables")
	}
}

func TestCatalogStorageBound(t *testing.T) {
	home, s := catalogFixture(t)
	s.Models = nil
	for i := 0; i < 1024; i++ {
		s.Models = append(s.Models, fmt.Sprintf("tenant/%04d/%s", i, strings.Repeat("名", MaxModelUnits-12)))
	}
	s.Model = s.Models[1010]
	n := ApplyNativeConfig(s, "valid-local-key")
	if len(n.CatalogApplied) != len(s.Agents) {
		t.Fatalf("maximum catalog could not be stored: %v", n.Failed)
	}
	for _, a := range s.Agents {
		if !strings.Contains(catalogFiles(t, home, nativeRules()[a.ID]), s.Models[1023]) {
			t.Fatalf("catalog truncated for %s", a.ID)
		}
	}
}

func TestCatalogConfirmedEmptyDoesNotReenableBuiltins(t *testing.T) {
	home, s := catalogFixture(t)
	const key = "simulated-gateway-credential"
	s.NativeConfig = ApplyNativeConfig(s, key)
	s.CatalogReady, s.Model, s.Models = true, "", nil
	s.NativeConfig = ApplyNativeConfig(s, key)
	if len(s.NativeConfig.Failed) > 0 || len(s.NativeConfig.Managed) > 0 {
		t.Fatal("managed catalog was not retired")
	}
	legacy := serviceEnv(s.Gateway, key)
	for _, a := range s.Agents {
		item, known := knownAgent(a)
		if !known || catalogProfile(s, item) == nil {
			t.Fatal("empty response treated as an installation without discovery")
		}
		if data := catalogFiles(t, home, nativeRules()[a.ID]); strings.Contains(data, "tenant-A/common") {
			t.Fatal("stale catalog in assistant settings")
		}
	}
	if strings.Contains(strings.Join(launchEnv(s, key, legacy, home), "\n"), key) {
		t.Fatal("old universal provider credentials reappeared")
	}
}

func TestCatalogYAMLAndTOMLKeepUnrelatedSettings(t *testing.T) {
	home, s := catalogFixture(t)
	s.Agents = []schema.Agent{{ID: "grok", Command: "grok"}, {ID: "omp", Command: "omp"}}
	cfg := filepath.Join(home, ".omp/agent/config.yaml")
	custom := filepath.Join(home, ".grok/config.toml")
	writeChatFixture(t, cfg, "# personal\nmodelRoles:\n  smol: team/code # preserve\nother: '00123'\n")
	writeChatFixture(t, custom, "# personal\n[models]\ntimeout=7\n[unrelated]\nvalue='private' # preserve\n")
	for _, models := range [][]string{{"tenant-a/same", "tenant-b/same"}, {"tenant-b/same", "new/中文"}} {
		s.Model, s.Models = models[1], models
		s.NativeConfig = ApplyNativeConfig(s, "not-a-real-key")
		if len(s.NativeConfig.CatalogApplied) != 2 {
			t.Fatal("configuration failed", s.NativeConfig.Failed)
		}
		for _, file := range []string{cfg, custom} {
			data := readChatFixture(t, file)
			if !strings.Contains(data, "# personal") || !strings.Contains(data, "# preserve") {
				t.Fatal("unrelated comment lost")
			}
		}
		settings := nativeRead(t, home, ".omp/agent/config.yaml")
		if settings["other"] != "00123" || nativeValue(settings, []string{"modelRoles", "smol"}) != "team/code" {
			t.Fatal("unrelated YAML settings changed")
		}
		if _, err := os.Stat(filepath.Join(home, ".omp/agent/config.yml")); !os.IsNotExist(err) {
			t.Fatal("duplicated an existing alternative file")
		}
	}
	for _, bad := range []string{"# empty\n", "a: &p sample\nb: *p\n", "a: 1\na: 2\n", "a: value\n---\nb: value\n", "a: !vault secret\n"} {
		if _, err := patchNativeYAML([]byte(bad), map[string]any{"enabled": true}); err == nil {
			t.Fatal("ambiguous YAML should not be edited")
		}
	}
}

func TestGatewayDoesNotRequireInventoryOrAModelList(t *testing.T) {
	home, s := catalogFixture(t)
	s.Agents = nil
	s.ServiceAgentIDs = []string{}
	s.AllAgentSettings = true
	s.Model = ""
	s.Models = nil
	s.CatalogReady = false
	result := InstallNativeConfig(s, "test-only")
	if result == nil || len(result.Failed) != 0 {
		t.Fatal("empty model list disabled eligible profiles", result)
	}
	for id, rule := range nativeRules() {
		a := catalogAgents()[id]
		switch {
		case rule.API != nil:
			if !slices.Contains(result.ProtocolLimited, a.Name) || slices.Contains(result.Applied, a.Name) {
				t.Fatalf("unverified profile %s was attempted", id)
			}
		case rule.CatalogOnly:
			if !slices.Contains(result.Skipped, a.Name) {
				t.Fatal("wrote catalog-only profile", id)
			}
		case rule.NeedsModel:
			if !slices.Contains(result.NeedsModel, a.Name) {
				t.Fatal("missing model diagnosis", id)
			}
		default:
			if !slices.Contains(result.Applied, a.Name) {
				t.Fatal("skipped an eligible profile", id)
			}
			var found bool
			for _, file := range rule.Files {
				if data, err := os.ReadFile(filepath.Join(home, file.Path)); err == nil && len(data) > 0 {
					found = true
				}
			}
			if !found {
				t.Fatal("no native configuration", id)
			}
		}
	}
}
