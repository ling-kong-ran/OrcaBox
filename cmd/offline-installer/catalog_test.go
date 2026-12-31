package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"orcabox/internal/bridge"
	"orcabox/internal/installer"
	"orcabox/internal/schema"
	"orcabox/internal/server"
	"orcabox/internal/store"
)

func catalogHome(t *testing.T) string {
	t.Helper()
	profile, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(name, profile)
	}
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CODING_AGENT_DIR"} {
		t.Setenv(name, "")
	}
	return profile
}

func TestCatalogHTTP(t *testing.T) {
	profile := catalogHome(t)
	current, other := filepath.Join(profile, "installed"), filepath.Join(profile, "other")
	const first = "fixture-secret-a"
	const second = "fixture-secret-b"
	var mode, calls atomic.Int32
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/team/v1/models" || r.Header.Get("Authorization") != "Bearer "+first {
			t.Error("contacted an unsaved service or used a wrong account")
		}
		switch mode.Load() {
		case 0:
			fmt.Fprint(w, `{"data":[{"id":"Alpha"},{"id":"team/模型 B","supported_endpoint_types":["gemini"]},{"id":"fixture-secret-a"},{"id":"https://upstream-private.invalid/endpoint"}]}`)
		case 1:
			fmt.Fprint(w, `{"data":[{"id":"Only"}]}`)
		case 2:
			fmt.Fprint(w, `{"data":[{"id":"Other"}],"has_more":true}`)
		case 4:
			fmt.Fprint(w, `{"data":[]}`)
		case 5:
			fmt.Fprint(w, `{"data":[{"id":"Only","type":"embedding"},{"id":"Other","capabilities":{"chat":false}}]}`)
		default:
			http.Error(w, "upstream-private "+first, http.StatusBadGateway)
		}
	}))
	defer gw.Close()
	address := gw.URL + "/team/v1"
	call := installerSession(t, profile)
	cfg := func(dir, addr, key string) map[string]string {
		return map[string]string{"installDir": dir, "gateway": addr, "apiKey": key}
	}
	refresh := func(dir string, status int) serviceReply {
		t.Helper()
		return call("gateway/catalog", map[string]string{"installDir": dir}, status)
	}
	choose := func(dir, model string, status int) serviceReply {
		t.Helper()
		return call("gateway", map[string]string{"installDir": dir, "model": model}, status)
	}
	expect := func(reply serviceReply, installed bool, model string, list ...string) {
		t.Helper()
		if installed {
			if reply.HasPendingService || reply.State == nil || !reply.State.HasAPIKey || reply.State.Model != model || !slices.Equal(reply.State.Models, list) {
				t.Fatal("installed catalog was not applied to the current account")
			}
		} else if !reply.HasPendingService || reply.State != nil || reply.Model != model || !slices.Equal(reply.Models, list) {
			t.Fatal("pending catalog changed or was not returned")
		}
	}
	for _, body := range []any{map[string]any{}, map[string]any{"installDir": nil}, cfg("", address, first), map[string]any{"installDir": "", "models": []string{"fabricated"}}, map[string]any{"installDir": "", "catalogReady": true}} {
		call("gateway/catalog", body, 400)
	}
	for _, route := range []string{"gateway", "gateway/test", "install"} {
		call(route, map[string]any{"installDir": "", "gateway": address, "apiKey": first, "models": []string{"fabricated"}}, 400)
		call(route, map[string]any{"installDir": "", "gateway": address, "apiKey": first, "catalogReady": true}, 400)
		call(route, map[string]any{"installDir": "", "gateway": address, "apiKey": first, "modelAPIs": map[string][]int{"generateContent": {0}}}, 400)
	}
	refresh("", 400)
	refresh(other, 400)
	expect(call("gateway", cfg("", address, first), 200), false, "")
	if calls.Load() != 0 {
		t.Fatal("save or invalid request contacted the gateway")
	}
	expect(refresh("", 200), false, "", "Alpha", "team/模型 B")
	choose("", "alpha", 400)
	expect(choose("", "team/模型 B", 200), false, "team/模型 B", "Alpha", "team/模型 B")
	expect(call("gateway", cfg("", address+"/messages", first), 200), false, "team/模型 B", "Alpha", "team/模型 B")
	if calls.Load() != 1 {
		t.Fatal("saving the selected model queried the gateway")
	}
	call = installerSession(t, profile)
	expect(call("bootstrap", nil, 200), false, "team/模型 B", "Alpha", "team/模型 B")
	storeDir := filepath.Join(profile, schema.Offline)
	st, err := store.Open(storeDir, false)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := st.Read()
	if err != nil || settings.PendingService == nil {
		t.Fatal("missing saved profile")
	}
	exported, err := json.Marshal(st.Selected(settings, schema.Offline))
	if err != nil || strings.Contains(string(exported), "Alpha") || strings.Contains(string(exported), "模型 B") {
		t.Fatal("pending list escaped to a team preset")
	}
	migration := schema.InstallRequest{InstallDir: current, Gateway: address}
	if err := resolveInstallService(storeDir, &migration, settings.PendingService, ""); err != nil || !migration.CatalogReady || migration.APIKey != first || migration.Model == nil || *migration.Model != "team/模型 B" || !slices.Equal(migration.Models, []string{"Alpha", "team/模型 B"}) {
		t.Fatal("installation lost the pending account catalog")
	}
	if !slices.Equal(migration.ModelAPIs.Models("generateContent", migration.Models), []string{"team/模型 B"}) || strings.Contains(string(exported), "generateContent") {
		t.Fatal("pending capability snapshot lost or exported")
	}
	unknown := "missing"
	invalid := schema.InstallRequest{InstallDir: current, Gateway: address, Model: &unknown}
	if err := resolveInstallService(storeDir, &invalid, settings.PendingService, ""); err == nil {
		t.Fatal("accepted unknown choice on migration")
	}
	changed := schema.InstallRequest{InstallDir: current, Gateway: address, APIKey: second}
	if err := resolveInstallService(storeDir, &changed, settings.PendingService, ""); err != nil || len(changed.ModelAPIs) != 0 || len(changed.Models) != 0 || changed.Model == nil || *changed.Model != "" {
		t.Fatal("catalog crossed accounts during migration")
	}
	changed.Model = &unknown
	if err := resolveInstallService(storeDir, &changed, settings.PendingService, ""); err == nil {
		t.Fatal("accepted a choice from an unverified account")
	}
	changed.Model = &settings.PendingService.Model
	if err := resolveInstallService(storeDir, &changed, settings.PendingService, ""); err != nil || changed.Model == nil || *changed.Model != "" {
		t.Fatal("stale default migrated across accounts")
	}
	mode.Store(1)
	call("gateway/test", cfg("", address, ""), 200)
	expect(call("bootstrap", nil, 200), false, "team/模型 B", "Alpha", "team/模型 B")
	// A disappeared default must not be silently replaced by a singleton.
	expect(refresh("", 200), false, "", "Only")
	expect(choose("", "Only", 200), false, "Only", "Only")
	mode.Store(2)
	refresh("", 400)
	expect(call("bootstrap", nil, 200), false, "Only", "Only")
	mode.Store(4)
	call("gateway/test", cfg("", address, ""), 400)
	expect(call("bootstrap", nil, 200), false, "Only", "Only")
	empty := refresh("", 200)
	expect(empty, false, "")
	if !empty.CatalogReady || !call("bootstrap", nil, 200).CatalogReady {
		t.Fatal("verified empty pending catalog lost")
	}
	choose("", "Only", 400)
	settings, err = st.Read()
	if err != nil || settings.PendingService == nil {
		t.Fatal("missing empty account")
	}
	migration = schema.InstallRequest{InstallDir: current, Gateway: address}
	if err := resolveInstallService(storeDir, &migration, settings.PendingService, ""); err != nil || !migration.CatalogReady || len(migration.Models) != 0 {
		t.Fatal("verified empty pending catalog lost during migration")
	}
	reset := call("gateway", cfg("", address, second), 200)
	expect(reset, false, "")
	if reset.CatalogReady {
		t.Fatal("new account inherited empty catalog status")
	}
	if _, err := os.Stat(current); !os.IsNotExist(err) {
		t.Fatal("refresh created an installation")
	}
	serviceRecord(t, current, address, first)
	serviceRecord(t, other, address, "fixture-secret-other")
	// The extra directory has its own private catalog. Its list must not be exposed.
	otherState, err := installer.Detect(other)
	if err != nil {
		t.Fatal(err)
	}
	otherState.Models = []string{"upstream-private"}
	otherState.Model = otherState.Models[0]
	raw, err := json.Marshal(otherState)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(other, ".orcabox-state.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if s := call("inspect", map[string]string{"installDir": other}, 200).State; s == nil || s.Model != "" || len(s.Models) > 0 || s.CatalogReady {
		t.Fatal("inspecting another installation exposed its catalog")
	}
	before := calls.Load()
	refresh("", 400)
	refresh(other, 400)
	refresh("relative", 400)
	call("gateway/catalog", cfg(current, address, second), 400)
	if calls.Load() != before {
		t.Fatal("untrusted catalog request issued a network call")
	}
	mode.Store(1)
	expect(refresh(current, 200), true, "Only", "Only")
	mode.Store(0)
	expect(refresh(current, 200), true, "", "Alpha", "team/模型 B")
	expect(choose(current, "Alpha", 200), true, "Alpha", "Alpha", "team/模型 B")
	choose(current, "not-verified", 400)
	expect(refresh(current, 200), true, "Alpha", "Alpha", "team/模型 B")
	mode.Store(3)
	refresh(current, 400)
	call = installerSession(t, profile)
	boot := call("bootstrap", nil, 200)
	expect(boot, true, "Alpha", "Alpha", "team/模型 B")
	if boot.Model != "Alpha" || !boot.CatalogReady || !boot.State.CatalogReady || !slices.Equal(boot.Models, boot.State.Models) {
		t.Fatal("top-level catalog lost during reload")
	}
	before = calls.Load()
	expect(call("gateway", cfg(current, address+"/chat/completions", first), 200), true, "Alpha", "Alpha", "team/模型 B")
	expect(call("gateway", cfg(current, "", second), 200), true, "")
	expect(call("bootstrap", nil, 200), true, "")
	if calls.Load() != before {
		t.Fatal("configuration updates made implicit network requests")
	}
	mode.Store(0)
	call("gateway", cfg(current, address, first), 200)
	expect(refresh(current, 200), true, "", "Alpha", "team/模型 B")
	choose(current, "Alpha", 200)
	mode.Store(5)
	empty = refresh(current, 200)
	expect(empty, true, "")
	if !empty.State.CatalogReady || !call("bootstrap", nil, 200).CatalogReady {
		t.Fatal("all-non-chat response failed to clear the account")
	}
	choose(current, "Alpha", 400)
	reset = call("gateway", cfg(current, gw.URL+"/another/v1", first), 200)
	expect(reset, true, "")
	if reset.State.CatalogReady {
		t.Fatal("new address inherited account status")
	}
}

func TestCatalogPendingRotationDuringFetch(t *testing.T) {
	profile := catalogHome(t)
	app, err := server.New(server.Config{Kind: schema.Offline, Dir: filepath.Join(profile, "profile")})
	if err != nil {
		t.Fatal(err)
	}
	const original = "fixture-secret-original"
	const replacement = "fixture-secret-rotated"
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := savePendingService(app, installer.ServiceConfig{Gateway: "https://other.invalid", APIKey: replacement}); err != nil {
			t.Error("could not simulate a concurrent account change")
		}
		fmt.Fprint(w, `{"data":[{"id":"old-account-only"}]}`)
	}))
	defer gw.Close()
	if _, err := savePendingService(app, installer.ServiceConfig{Gateway: gw.URL, APIKey: original}); err != nil {
		t.Fatal(err)
	}
	cfg, err := app.Store.Read()
	if err != nil {
		t.Fatal(err)
	}
	stale := cfg.PendingService
	if _, err := refreshPendingModels(context.Background(), app, stale); err == nil {
		t.Fatal("stale refresh was accepted")
	}
	cfg, err = app.Store.Read()
	if err != nil || cfg.PendingService.Gateway != "https://other.invalid" || len(cfg.PendingService.Models) != 0 || cfg.PendingService.Model != "" {
		t.Fatal("new account was overwritten")
	}
	key, err := bridge.ReadServiceKey(pendingState(app.Dir, cfg.PendingService))
	if err != nil || key != replacement {
		t.Fatal("new account credential lost")
	}
	if err := publishPending(app, stale, stale); err == nil {
		t.Fatal("stale compare-and-swap succeeded")
	}
}
