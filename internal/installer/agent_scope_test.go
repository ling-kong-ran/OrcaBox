package installer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"orcabox/internal/bridge"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

// Make real, inert ZIPs with independently selectable agents. No agent is
// executed during deployment, and all profile paths are isolated.
func scopedBundle(packType, version string, ids ...string) sample {
	f := fixture(packType, version)
	if packType == "update-ext" {
		return f
	}
	delete(f.files, "agents/codex/src/cli.js")
	delete(f.m.Files, "agents/codex/src/cli.js")
	base := f.m.Agents[0]
	f.m.Agents = nil
	for _, id := range ids {
		a := base
		a.ID, a.Path, a.Command, a.Name = id, "agents/"+id, id, id
		switch id {
		case "claude-code":
			a.Name, a.Command = "Claude Code", "claude"
		case "codex":
			a.Name = "Codex"
		case "pi":
			a.Name = "Pi"
		}
		f.m.Agents = append(f.m.Agents, a)
		name := a.Path + "/" + a.Entry
		f.files[name] = "inert " + id + " " + version
		f.m.Files[name] = digest(f.files[name])
	}
	return f
}

func agentScript(dir, name string) string {
	if runtime.GOOS == "windows" {
		name += ".cmd"
	}
	return filepath.Join(dir, "bin", name)
}

func TestScopeFollowsPackageWithoutRemovingEarlierAssistants(t *testing.T) {
	for _, kind := range []string{"full", "update-agents"} {
		t.Run(kind, func(t *testing.T) {
			isolatedServiceProfile(t)
			dir := t.TempDir()
			all := []string{"claude-code", "codex", "pi"}
			ctx := context.Background()
			install := func(f sample, gateway string) {
				must(t, Install(ctx, schema.InstallRequest{InstallDir: dir, Isolated: true, Gateway: gateway, ZipPath: f.archive(t)}, nil))
			}
			inspect := func(ids []string) *schema.State {
				t.Helper()
				s, err := Detect(dir)
				must(t, err)
				if !slices.Equal(agentIDs(s.Agents), all) || !slices.Equal(agentIDs(s.ServiceAgents()), ids) || s.ServiceAgentIDs == nil {
					t.Fatalf("inventory %v scope %v, want %v", agentIDs(s.Agents), s.ServiceAgentIDs, ids)
				}
				return s
			}
			install(scopedBundle("full", "1", all...), "https://first.invalid/v1")
			inspect(all)
			keep := map[string]string{}
			for _, name := range []string{"codex", "claude"} {
				keep[name] = content(t, agentScript(dir, name))
			}
			install(scopedBundle(kind, "1", "pi"), "https://next.invalid/v1")
			current := inspect([]string{"pi"})
			for name, data := range keep {
				if content(t, agentScript(dir, name)) != data {
					t.Fatal("changed unselected launcher", name)
				}
			}
			if !strings.Contains(content(t, agentScript(dir, "pi")), "next.invalid") {
				t.Fatal("missing new service on selected launcher")
			}
			// Recreate the state written by a pre-scope build. The older
			// inventory and version strings cannot distinguish the last ZIP.
			current.ServiceAgentIDs = nil
			current.NativeConfig = &schema.NativeConfig{Applied: []string{"Pi", "Claude Code"}, Failed: []string{"Codex"}, Managed: map[string]schema.NativeSelection{"codex": {Model: "prior"}}}
			save := func(state *schema.State) { must(t, localfs.AtomicJSON(filepath.Join(dir, stateName), state)) }
			save(current)
			recovered := inspect([]string{"pi"})
			if n := recovered.NativeConfig; n == nil || n.Managed["codex"].Model != "prior" || len(n.Applied)+len(n.Failed) != 0 {
				t.Fatal("lost ownership or replayed historical report")
			}
			install(scopedBundle("update-ext", "2"), "")
			extension := inspect([]string{"pi"})
			extension.ServiceAgentIDs = nil
			save(extension)
			inspect([]string{"pi"})
			must(t, Rollback(ctx, dir, true, nil))
			inspect([]string{"pi"})
			must(t, Rollback(ctx, dir, true, nil))
			inspect(all)
		})
	}
}

func TestSharedGatewayIgnoresBundleForNativeProfiles(t *testing.T) {
	for _, ids := range [][]string{{"pi"}, {}} {
		t.Run("bundle-"+strings.Join(ids, "-"), func(t *testing.T) {
			home := isolatedServiceProfile(t)
			dir := t.TempDir()
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer test-only" {
					t.Error("wrong service")
				}
				io.WriteString(w, `{"data":[{"id":"org/first"},{"id":"org/second"}]}`)
			}))
			defer gateway.Close()
			state := plan("", schema.InstallRequest{InstallDir: dir, Gateway: gateway.URL}, scopedBundle("full", "1", ids...).m, nil).state
			state.Model, state.Models, state.CatalogReady = "org/first", []string{"org/first", "org/second"}, true
			state.NativeConfig = &schema.NativeConfig{Failed: []string{"OpenCode"}}
			must(t, prepareService(&state, nil, "test-only"))
			// Reproduce a previous installation that recorded a narrower scope
			// and an unsuccessful write. The gateway catalog is unchanged.
			state.AllAgentSettings = false
			must(t, writeLaunchers(dir, &state))
			must(t, localfs.AtomicJSON(filepath.Join(dir, stateName), &state))
			personal := filepath.Join(home, ".claude", "settings.json")
			put(t, personal, `{"availableModels":["old"],"env":{"ANTHROPIC_AUTH_TOKEN":"prior"},"keep":true}`)
			original := `{"provider":{"manual":{}},"disabled_providers":["default"],"keep":true}`
			old := filepath.Join(home, ".config", "opencode", "opencode.jsonc")
			put(t, old, original)
			check := func(model string) {
				t.Helper()
				s, err := Detect(dir)
				must(t, err)
				if !s.AllAgentSettings || !slices.Equal(s.ServiceAgentIDs, ids) || len(s.Agents) != len(ids) || s.Model != model || !shouldSyncLaunch(s) {
					t.Fatal("program inventory confused with gateway settings")
				}
				n := s.NativeConfig
				if n == nil || len(n.Failed) != 0 || !slices.Contains(n.CatalogApplied, "Claude Code") || !slices.Contains(n.CatalogApplied, "OpenCode") || !slices.Contains(n.CatalogApplied, "Codex") {
					t.Fatal("missing or incomplete profile")
				}
				var cc struct {
					Model           string
					AvailableModels []string
					Env             map[string]string
					Keep            bool
				}
				must(t, json.Unmarshal([]byte(content(t, personal)), &cc))
				if cc.Model != model || !cc.Keep || !slices.Equal(cc.AvailableModels, s.Models) || cc.Env["ANTHROPIC_BASE_URL"] != gateway.URL || cc.Env["ANTHROPIC_AUTH_TOKEN"] != "test-only" {
					t.Fatal("omitted Claude did not receive the complete current gateway")
				}
				var oc struct {
					Model    string
					Provider any
					Keep     bool
				}
				must(t, json.Unmarshal([]byte(content(t, old)), &oc))
				if oc.Model != "orcabox/"+model || oc.Provider != nil || !oc.Keep {
					t.Fatal("old profile not repaired")
				}
				for _, command := range []string{"claude", "opencode", "codex"} {
					if _, err := os.Stat(agentScript(dir, command)); !os.IsNotExist(err) {
						t.Fatal("phantom program launcher", command)
					}
				}
				if strings.Contains(content(t, filepath.Join(dir, stateName)), "test-only") {
					t.Fatal("plaintext in state")
				}
			}
			ctx := context.Background()
			must(t, RefreshServiceCatalog(ctx, dir))
			check("org/first")
			// The fixture redirects both Windows app data roots and XDG.
			// macOS still resolves its config directory below the isolated home.
			config, err := os.UserConfigDir()
			must(t, err)
			backups, err := filepath.Glob(filepath.Join(config, "OrcaBox", "config-backups", "*", ".config", "opencode", "opencode.jsonc"))
			must(t, err)
			if len(backups) != 1 {
				t.Fatalf("expected one profile backup, found %d", len(backups))
			}
			if content(t, backups[0]) != original {
				t.Fatal("profile backup did not preserve the original content")
			}
			second := "org/second"
			must(t, UpdateService(ServiceConfig{InstallDir: dir, Model: &second}))
			check(second)
			must(t, RefreshServiceCatalog(ctx, dir))
			check(second)
		})
	}
}

func TestUnrelatedFailureIsNotSuppressedForIncludedAgent(t *testing.T) {
	home := isolatedServiceProfile(t)
	t.Setenv("CODEX_HOME", "")
	dir := t.TempDir()
	prior := plan("", schema.InstallRequest{InstallDir: dir}, scopedBundle("full", "1", "pi", "claude-code").m, nil).state
	active := plan("", schema.InstallRequest{InstallDir: dir, Gateway: "https://test.invalid/v1"}, scopedBundle("update-agents", "2", "codex").m, &prior).state
	must(t, os.MkdirAll(filepath.Join(home, ".codex", "config.toml"), 0700))
	if n := bridge.ApplyNativeConfig(&active, "test-only"); n == nil || !slices.Equal(n.Failed, []string{"Codex"}) || len(n.Applied) != 0 || len(n.NeedsModel) != 0 {
		t.Fatalf("wrong agent report %+v", n)
	}
}

func TestScopedInstallSkipsMissingPriorEntryAndLeavesLauncherInPlace(t *testing.T) {
	isolatedServiceProfile(t)
	dir := t.TempDir()
	install := func(ids ...string) {
		t.Helper()
		f := scopedBundle("full", "1", ids...)
		must(t, Install(context.Background(), schema.InstallRequest{InstallDir: dir, Isolated: true, ZipPath: f.archive(t)}, nil))
	}
	install("codex", "pi")
	must(t, os.Remove(filepath.Join(dir, "agents", "codex", "src", "cli.js")))
	script := agentScript(dir, "codex")
	before, err := os.Stat(script)
	must(t, err)
	install("pi")
	after, err := os.Stat(script)
	must(t, err)
	if !os.SameFile(before, after) {
		t.Fatal("a component update replaced an omitted launcher")
	}
	install()
	current, err := Detect(dir)
	must(t, err)
	if current.ServiceAgentIDs == nil || len(current.ServiceAgents()) > 0 || len(current.Agents) != 2 {
		t.Fatal("a workbench-only package selected earlier assistants")
	}
}

func TestScopedRollbackRecovery(t *testing.T) {
	tx := transaction{
		Stage: ".orcabox-prepare-123", Rollback: true,
		snapshot: snapshot{InstalledAt: time.Now().UTC(), Changes: []change{
			{"agents/pi", true, true}, {"bin/pi", true, true}, {"bin/new", false, true}, {stateName, true, true},
		}},
		Restage: map[string]bool{"bin/pi": true, stateName: true},
	}
	tx.Backup = "backups/" + tx.InstalledAt.Format(snapshotLayout)
	must(t, tx.validate())
	for _, path := range []string{"bin/codex", "bin/new", "../state", "agents/pi", "bin/PI"} {
		bad := tx
		bad.Restage = map[string]bool{path: true, stateName: true}
		if bad.validate() == nil {
			t.Fatal("unrelated replacement accepted", path)
		}
	}
	moves := tx.moves()
	for i := 0; i <= len(moves); i++ {
		dir := t.TempDir()
		files := map[string]string{
			"bin/codex": "not involved", "bin/pi": "active", "bin/new": "new", "agents/pi/run": "current", stateName: "live",
			tx.Backup + "/agents/pi/run": "prior", tx.Backup + "/bin/pi": "before", tx.Backup + "/" + stateName: "old",
			tx.Stage + "/service/bin/pi": "prepared", tx.Stage + "/service/" + stateName: "updated",
		}
		for path, data := range files {
			put(t, filepath.Join(dir, path), data)
		}
		must(t, localfs.AtomicJSON(filepath.Join(dir, journalName), tx))
		for _, m := range moves[:i] {
			must(t, rename(dir, m, false))
		}
		must(t, recoverTransaction(dir))
		for path, data := range files {
			if got := content(t, filepath.Join(dir, path)); got != data {
				t.Fatalf("rollback lost %s at step %d", path, i)
			}
		}
	}
}
