package bridge

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

func TestReplaceNativeGatewayProfile(t *testing.T) {
	const (
		main = ".config/opencode/opencode.json"
		alt  = main + "c"
		key  = "fake-key-test-only"
	)
	for _, tc := range []struct {
		name  string
		files map[string]string
	}{
		{"new", nil},
		{"empty", map[string]string{main: ""}},
		{"non-utf8", map[string]string{main: "\xff\xfe{\x00}\x00"}},
		{"old-provider", map[string]string{main: `{"provider":{"old":{"options":{"apiKey":"old-secret"}}},"enabled_providers":["old"],"model":"old/default","keep":true}`}},
		{"jsonc", map[string]string{alt: "{\n// personal\n\"disabled_providers\":[\"x\"],\"keep\":true,\n}"}},
		{"two-files", map[string]string{main: `{"model":"old/a","keep":true}`, alt: `{"provider":{},"keep":true}`}},
		{"untracked", map[string]string{main: `{"providers":{"orcabox":{"old":true},"mine":{}},"policies":[{"action":"tool.execute","resource":"*","effect":"deny"},{"action":"provider.use","resource":"*","effect":"allow"}],"keep":true}`}},
		{"broken", map[string]string{main: `{"provider":`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, s := catalogFixture(t)
			s.Agents = []schema.Agent{{ID: "opencode", Command: "opencode"}}
			for rel, raw := range tc.files {
				writeChatFixture(t, filepath.Join(home, rel), raw)
			}
			save := func() {
				t.Helper()
				s.NativeConfig = InstallNativeConfig(s, key)
				if n := s.NativeConfig; n == nil || len(n.Failed) > 0 || !slices.Equal(n.CatalogApplied, []string{"OpenCode"}) || !slices.Equal(n.Applied, n.CatalogApplied) {
					t.Fatalf("gateway write failed: %+v", n)
				}
			}
			save()
			if s.NativeConfig.BackedUp != (len(tc.files) > 0) {
				t.Fatal("incorrect backup status")
			}
			save()
			if s.NativeConfig.BackedUp {
				t.Fatal("identical settings were rewritten")
			}
			base, err := configBase()
			must(t, err)
			for _, rel := range []string{main, alt} {
				old, exists := tc.files[rel]
				name := filepath.Join(home, rel)
				if !exists && (rel != main || len(tc.files) > 0) {
					if _, err := os.Stat(name); !os.IsNotExist(err) {
						t.Fatal("extra config created")
					}
					continue
				}
				if exists {
					backups, err := filepath.Glob(filepath.Join(base, "OrcaBox", "config-backups", "*", rel))
					must(t, err)
					if len(backups) != 1 || readChatFixture(t, backups[0]) != old {
						t.Fatal("missing exact original backup")
					}
				}
				got := nativeRead(t, home, rel)
				models, _ := nativeValue(got, []string{"providers", "orcabox", "models"}).(map[string]any)
				if got["model"] != "orcabox/"+s.Model || len(models) != len(s.Models) || models[s.Model] == nil || got["provider"] != nil || got["enabled_providers"] != nil || got["disabled_providers"] != nil {
					t.Fatal("unexpected catalog or obsolete provider options")
				}
				raw := readChatFixture(t, name)
				if strings.Contains(raw, key) || strings.Contains(raw, "old-secret") || strings.Contains(old, "keep") && got["keep"] != true || strings.Contains(old, "// personal") && !strings.Contains(raw, "// personal") {
					t.Fatal("unrelated settings changed or credentials exposed")
				}
				if tc.name == "untracked" && (nativeValue(got, []string{"providers", "mine"}) == nil || !strings.Contains(raw, "tool.execute") || strings.Count(raw, "provider.use") != 2) {
					t.Fatal("unrelated provider or policy was lost")
				}
			}
		})
	}
}
