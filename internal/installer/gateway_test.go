package installer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orcabox/internal/bridge"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
	"orcabox/recipes"
)

// Normal fixtures use physical paths just like the OS user directories.
// Windows TEMP can use an 8.3 name and macOS TMPDIR can start with /var.
func physicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	return dir
}

func isolatedServiceProfile(t *testing.T) string {
	t.Helper()
	profile := physicalTempDir(t)
	// Native profiles now cover the full catalog, even on a single-agent
	// install. Never inherit real configuration locations in these tests.
	var rules map[string]struct {
		RejectEnv []string
		Files     []struct{ HomeEnv string }
	}
	must(t, json.Unmarshal(recipes.Gateways, &rules))
	for _, r := range rules {
		for _, v := range r.RejectEnv {
			t.Setenv(v, "")
		}
		for _, f := range r.Files {
			if f.HomeEnv != "" {
				t.Setenv(f.HomeEnv, "")
			}
		}
	}
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(name, profile)
	}
	return profile
}

// The mock deployment is inert. This test never installs any real packages,
// adjusts a real account, registers a plugin or launches a workbench.
func TestServiceOnlyUpdateAndLegacyMigration(t *testing.T) {
	profile := isolatedServiceProfile(t)
	dir := t.TempDir()
	orig := plan("", schema.InstallRequest{InstallDir: dir, Gateway: "https://example.test/prefix/v1"}, fixture("full", "1.2.3").m, nil).state
	orig.CanRollback = true
	snap := filepath.Join(dir, "backups", orig.InstalledAt.Format(snapshotLayout), snapshotName)
	must(t, localfs.AtomicJSON(snap, snapshot{InstalledAt: orig.InstalledAt}))
	must(t, localfs.AtomicJSON(filepath.Join(dir, stateName), &orig))
	must(t, bridge.SaveKey(dir, "legacy-key-private"))
	for _, name := range []string{".claude/settings.json", ".codex/config.toml", ".pi/agent/settings.json", ".orca/settings.json"} {
		put(t, filepath.Join(profile, name), "preserve-me")
	}
	custom := filepath.Join(dir, "bin", "custom-user-script")
	put(t, custom, "personal")
	check := func(want, address string) *schema.State {
		t.Helper()
		s, err := Detect(dir)
		if err != nil || s == nil || s.Gateway != address || !s.CanRollback || !s.InstalledAt.Equal(orig.InstalledAt) {
			t.Fatalf("unexpected deployment state after service-only change: %v", err)
		}
		if k, err := bridge.ReadServiceKey(s); err != nil || k != want {
			t.Fatal("saved key lost")
		}
		if content(t, custom) != "personal" {
			t.Fatal("user file in bin was replaced")
		}
		if strings.Contains(content(t, filepath.Join(dir, stateName)), want) {
			t.Fatal("plaintext in state")
		}
		return s
	}
	req := ServiceConfig{InstallDir: dir, Gateway: "https://other.test/v1"}
	if UpdateService(req) == nil {
		t.Fatal("allowed reuse of previous key on another server")
	}
	check("legacy-key-private", orig.Gateway)
	req.Gateway = "https://example.test/prefix/v1/messages"
	must(t, UpdateService(req))
	migrated := check("legacy-key-private", req.Gateway)
	if migrated.GatewaySync != gatewayPending {
		t.Fatal("offline save must schedule the first native sync")
	}
	if migrated.CredentialID == "" {
		t.Fatal("not migrated")
	}
	if _, err := os.Stat(filepath.Join(dir, "bin", LauncherName())); err != nil {
		t.Fatal("missing workbench launcher", err)
	}
	req.Gateway = "https://other.test/v1"
	req.APIKey = "rotated-key-private"
	must(t, UpdateService(req))
	latest := check(req.APIKey, req.Gateway)
	put(t, filepath.Join(dir, filepath.FromSlash(desktopGUI)), "inert mock desktop")
	latest.ChatDefaultConfigured = true
	cmd, err := desktopCommand(latest)
	must(t, err)
	if len(cmd.Args) != 1 || strings.Contains(cmd.Args[0], req.APIKey) {
		t.Fatal("unexpected arguments or secret in workbench command")
	}
	for _, expected := range []string{"ORCA_SETTINGS_FILE=1", "ANTHROPIC_BASE_URL=https://other.test",
		"OPENAI_BASE_URL=" + req.Gateway, "ANTHROPIC_AUTH_TOKEN=" + req.APIKey, "OPENAI_API_KEY=" + req.APIKey} {
		if !slices.Contains(cmd.Env, expected) {
			t.Fatal("missing desktop environment entry", strings.Split(expected, "=")[0])
		}
	}
	if latest.CredentialID == migrated.CredentialID {
		t.Fatal("reused a reference after rotation")
	}
	if key, err := bridge.ReadServiceKey(migrated); err != nil || key != "legacy-key-private" {
		t.Fatal("changed snapshot credential")
	}
	wrapper := "codex"
	if runtime.GOOS == "windows" {
		wrapper += ".cmd"
	}
	data := content(t, filepath.Join(dir, "bin", wrapper))
	if strings.Contains(data, "key-private") || !strings.Contains(data, req.Gateway) || strings.Contains(data, "example.test") {
		t.Fatal("incorrect generated launcher")
	}
	for _, name := range []string{".claude/settings.json", ".codex/config.toml", ".pi/agent/settings.json", ".orca/settings.json"} {
		if content(t, filepath.Join(profile, name)) != "preserve-me" {
			t.Fatal("personal settings changed", name)
		}
	}
	lock, err := acquire(dir)
	must(t, err)
	if err := UpdateService(ServiceConfig{InstallDir: dir, APIKey: "blocked"}); err == nil {
		t.Fatal("parallel service update accepted")
	}
	lock.Close()
	check(req.APIKey, req.Gateway)
}

func TestComponentRollbackRetainsRotatedService(t *testing.T) {
	isolatedServiceProfile(t)
	dir := t.TempDir()
	req := schema.InstallRequest{InstallDir: dir, Gateway: "https://before.test/v1"}
	prior := plan("", req, fixture("full", "1.2.3").m, nil).state
	must(t, prepareService(&prior, nil, "before-secret"))
	must(t, writeLaunchers(dir, &prior))
	must(t, localfs.AtomicJSON(filepath.Join(dir, stateName), &prior))
	put(t, filepath.Join(dir, "bin", "personal"), "user command")
	stage, err := os.MkdirTemp(dir, ".orcabox-prepare-")
	must(t, err)
	d := plan(stage, req, fixture("full", "2.0.0").m, &prior)
	d.changed = map[string]bool{"bin": true}
	must(t, prepareService(&d.state, &prior, ""))
	must(t, writeLaunchers(stage, &d.state))
	must(t, d.publish(nil))
	req.Gateway = "https://after.test/team/v1"
	must(t, UpdateService(ServiceConfig{InstallDir: dir, Gateway: req.Gateway, APIKey: "after-secret"}))
	current, err := Detect(dir)
	must(t, err)
	rel, snap, err := findSnapshot(dir, current)
	must(t, err)
	old, err := readState(filepath.Join(dir, rel), dir)
	must(t, err)
	tx := transaction{snapshot: snap, Rollback: true, Stage: ".orcabox-prepare-900", Backup: rel}
	must(t, tx.retainService(dir, old, current))
	must(t, tx.apply(dir, old))
	restored, err := Detect(dir)
	must(t, err)
	key, err := bridge.ReadServiceKey(restored)
	must(t, err)
	if restored.Agents[0].Version != "1.2.3" || restored.Gateway != req.Gateway || key != "after-secret" || restored.GatewaySync != gatewayPending {
		t.Fatal("component rollback lost the active service")
	}
	wrapper := "codex"
	if runtime.GOOS == "windows" {
		wrapper += ".cmd"
	}
	script := content(t, filepath.Join(dir, "bin", wrapper))
	if !strings.Contains(script, req.Gateway) || strings.Contains(script, "before.test") || strings.Contains(script, "after-secret") ||
		content(t, filepath.Join(dir, "bin", "personal")) != "user command" {
		t.Fatal("rollback changed personal commands or restored outdated launcher settings")
	}
}

func TestDiscardFailedCredentialRotation(t *testing.T) {
	isolatedServiceProfile(t)
	s := &schema.State{InstallDir: t.TempDir(), Gateway: "https://example.test"}
	must(t, prepareService(s, nil, "original"))
	old := *s
	must(t, prepareService(s, &old, "new-key"))
	discardUnpublished(s, &old)
	if k, err := bridge.ReadServiceKey(s); err != nil || k != "" {
		t.Fatal("failed operation left a new credential")
	}
	must(t, prepareService(s, &old, ""))
	discardUnpublished(s, &old)
	if k, err := bridge.ReadServiceKey(s); err != nil || k != "original" {
		t.Fatal("failed operation removed a reused credential")
	}
}

func TestGatewayModelIDsAreOpaque(t *testing.T) {
	const key = "private-fake-credential"
	want := []string{"9df782cf-01", "team-a/standard", "TEAM-A/standard", "区域/组/标准名:V1.2+3@A",
		"Version [rev=02]", "route/deploy~test_04", "lab/e\u0301", "lab/é", strings.Repeat("𐐀", bridge.MaxModelUnits/2)}
	blocked := []string{"", " ", "--flag", "line\nbreak", "hidden\u202econtrol", "<unsafe>", "last ", "x//a",
		"\x00", strings.Repeat("𐐀", bridge.MaxModelUnits/2) + "A", key, "echo-" + key}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("wrong list request")
		}
		var entries []map[string]string
		for _, id := range slices.Concat(want, blocked, want) {
			entries = append(entries, map[string]string{"id": id, "name": "display", "owned_by": "other"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": entries})
	}))
	defer server.Close()
	got, err := CheckServiceModels(context.Background(), ServiceConfig{Gateway: server.URL, APIKey: key})
	if err != nil || !slices.Equal(got.Models, want) {
		t.Fatal("list must retain each complete ID once, in original order")
	}
}

func TestServiceProbeNeverFollowsRedirectsOrEchoesBodies(t *testing.T) {
	const key = "no-echo-credential"
	var forwarded atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { forwarded.Store(true) }))
	defer target.Close()
	for _, tc := range []struct {
		status         int
		body, expected string
	}{
		{302, "", "重定向"}, {307, "", "重定向"}, {401, "", "401"}, {403, "", "403"}, {404, "", "404"}, {429, "", "429"}, {500, "", "500"},
		{200, "<html>Login page</html>", "有效模型"}, {200, "{\"data\":[]}", "列表为空"}, {200, "{\"data\":[{\"id\":\"fake\"}]}", ""},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/prefix/v1/models" || r.Header.Get("Authorization") != "Bearer "+key || r.ContentLength != 0 {
					t.Error("invalid probe")
				}
				w.Header().Set("Location", target.URL)
				w.WriteHeader(tc.status)
				if tc.status == 200 {
					fmt.Fprint(w, tc.body)
				} else {
					fmt.Fprint(w, "untrusted "+key)
				}
			}))
			defer srv.Close()
			msg, err := CheckService(context.Background(), ServiceConfig{Gateway: srv.URL + "/prefix/v1/chat/completions", APIKey: key})
			if tc.expected == "" {
				if err != nil || !strings.Contains(msg, "1 个模型") {
					t.Fatal("missing success")
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.expected) {
				t.Fatalf("expected rejection containing %s, got %v", tc.expected, err)
			}
			if strings.Contains(fmt.Sprint(msg, err), key) || strings.Contains(fmt.Sprint(msg, err), srv.URL) || forwarded.Load() {
				t.Fatal("probe leaked credentials or followed redirect")
			}
		})
	}
	for _, bad := range []ServiceConfig{{Gateway: "https://example.test/?secret=hidden", APIKey: key}, {Gateway: "http://example.test/#secret", APIKey: key}, {Gateway: "https://example.test", APIKey: "k\r\ninvalid"}, {Gateway: "https://example.test"}, {APIKey: key}} {
		if _, err := CheckService(context.Background(), bad); err == nil {
			t.Fatal("invalid request accepted")
		}
	}
}

func TestDefaultOrcaIntegrationOptions(t *testing.T) {
	no := false
	for _, tc := range []struct {
		name    string
		install bool
		opt     *bool
		enabled bool
	}{
		{"defaults", true, nil, true}, {"opt-out", true, &no, false}, {"rollback", false, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := isolatedServiceProfile(t)
			s := &schema.State{InstallDir: t.TempDir(), InstalledAt: time.Now().UTC()}
			req := schema.InstallRequest{InstallOrcaTools: tc.opt, PreferChat: tc.opt}
			if tc.install {
				req.InstallDir = s.InstallDir
			}
			// No desktop exists in this fixture; a CLI attempt can only return
			// a warning, never an invocation or PATH update.
			must(t, integrate(s, nil, req, reporter(nil)))
			if s.ChatDefaultConfigured != tc.enabled || strings.Contains(strings.Join(s.Warnings, ""), "Orca CLI") != tc.enabled {
				t.Fatalf("option mismatch, chat=%v warnings=%q", s.ChatDefaultConfigured, s.Warnings)
			}
			data, err := os.ReadFile(filepath.Join(home, ".orca", "settings.json"))
			if !tc.enabled {
				if !os.IsNotExist(err) {
					t.Fatal("setting touched without consent")
				}
				return
			}
			must(t, err)
			var settings map[string]string
			must(t, json.Unmarshal(data, &settings))
			if settings["agents.openAs"] != "chat" || len(settings) != 1 {
				t.Fatal("global chat default not configured")
			}
		})
	}
}
