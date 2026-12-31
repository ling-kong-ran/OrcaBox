package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAccountLaunchCatalog(t *testing.T) {
	home, s := catalogFixture(t)
	for _, n := range []string{"LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(n, filepath.Join(home, "Local profile"))
	}
	s.AllAgentSettings = true
	s.Models = append(s.Models, "tenant/$model")
	agent := catalogAgents()["claude-code"]
	const custom = "--verbose --add-dir \"some folder\""
	name, err := launchCatalogPath(agent.ID)
	must(t, err)
	expect := "--settings \"" + filepath.ToSlash(name) + "\""
	args, err := catalogArguments(s, agent, custom)
	must(t, err)
	if args != expect+" "+custom {
		t.Fatal("changed custom args or placed model information on command line")
	}
	verify := func() os.FileInfo {
		t.Helper()
		f, err := readNativeFile(name)
		must(t, err)
		var doc struct {
			Model           string
			Env             map[string]string
			AvailableModels []string
			ModelPicker     struct {
				Options               []struct{ Model string }
				ReplaceBuiltInOptions bool
			}
		}
		must(t, json.Unmarshal(f.data, &doc))
		if strings.Contains(string(f.data), s.Gateway) || strings.Contains(string(f.data), "AUTH_TOKEN") ||
			strings.Contains(string(f.data), "API_KEY") || doc.Model != s.Model || !doc.ModelPicker.ReplaceBuiltInOptions ||
			!slices.Equal(doc.AvailableModels, s.Models) || len(doc.ModelPicker.Options) != len(s.Models) {
			t.Fatal("unexpected launch settings")
		}
		for i, row := range doc.ModelPicker.Options {
			if row.Model != s.Models[i] {
				t.Fatal("model order or ID changed")
			}
		}
		for _, value := range doc.Env {
			if s.Model == "" || value != s.Model {
				t.Fatal("unexpected non-model value")
			}
		}
		return f.info
	}
	original := verify()
	again, err := catalogArguments(s, agent, args)
	must(t, err)
	if args != again || !os.SameFile(original, verify()) {
		t.Fatal("repeated refresh duplicated arguments or replaced identical settings")
	}
	s.Models, s.Model = s.Models[1:2], ""
	again, err = catalogArguments(s, agent, args)
	must(t, err)
	if args != again || os.SameFile(original, verify()) {
		t.Fatal("catalog not refreshed after the default was retired")
	}
	for _, existing := range []string{"--settings=file.json", "--settings \"my file.json\"", "--verbose --settings custom.json"} {
		got, err := catalogArguments(s, agent, existing)
		must(t, err)
		if got != existing {
			t.Fatal("conflicting settings file was overridden")
		}
	}
	s.Models = nil
	cleared, err := catalogArguments(s, agent, args)
	must(t, err)
	if cleared != custom {
		t.Fatal("unable to restore user's command line")
	}
}

func TestCatalogArgumentIsolation(t *testing.T) {
	home, s := catalogFixture(t)
	agent := catalogAgents()["claude-code"]
	for _, a := range []catalogAgent{agent, catalogAgents()["pi"]} {
		got, err := catalogArguments(s, a, "--keep")
		must(t, err)
		if got != "--keep" {
			t.Fatal("legacy launch changed")
		}
	}
	s.AllAgentSettings = true
	if got, err := catalogArguments(s, agent, strings.Repeat("x", 8192)); err == nil || len(got) != 8192 {
		t.Fatal("argument overflow should preserve original")
	}
	for _, n := range []string{"LOCALAPPDATA", "XDG_CONFIG_HOME", "HOME", "USERPROFILE"} {
		t.Setenv(n, filepath.Join(home, "$unsafe"))
	}
	if _, err := launchCatalogPath(agent.ID); err == nil {
		t.Fatal("unsafe shell path")
	}
}
