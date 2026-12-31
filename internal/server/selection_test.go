package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"orcabox/internal/overlay"
	"orcabox/internal/schema"
)

// Exercise the same preset, distribution and bootstrap handlers as the UI.
// Only a synthetic byte fixture is ever exported. Never execute the result.
func TestAgentSelectionDistribution(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, home)
	}
	conf := Config{Kind: schema.Online, Dir: filepath.Join(home, "admin"), Exe: filepath.Join(home, "inert-app")}
	if err := os.WriteFile(conf.Exe, bytes.Repeat([]byte("not-an-application"), 256), 0600); err != nil {
		t.Fatal(err)
	}
	admin, err := New(conf)
	if err != nil {
		t.Fatal(err)
	}
	call := func(a *App, method, path string, body any, status int, result any) {
		t.Helper()
		const host = "127.0.0.1:9100"
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "http://"+host+"/api/"+path, bytes.NewReader(data))
		r.AddCookie(&http.Cookie{Name: a.cookie, Value: a.session})
		w := httptest.NewRecorder()
		a.Handler(host).ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, status)
		}
		if result != nil {
			if err := json.Unmarshal(w.Body.Bytes(), result); err != nil {
				t.Fatal(err)
			}
		}
	}
	presets := func(ids []string) map[string]any {
		return map[string]any{"activeId": "team", "presets": []any{
			map[string]any{"id": "other", "name": "不导出", "gateway": "https://other.invalid", "defaultAgentIds": []string{"pi"}},
			map[string]any{"id": "team", "name": "团队", "gateway": "https://team.invalid", "defaultAgentIds": ids},
		}}
	}
	want := []string{"codex", "claude-code"}
	call(admin, "PUT", "presets", presets(want), 200, nil)
	for _, bad := range [][]string{{"pi", "pi"}, {"pi", "PI"}, {"../codex"}, {"invalid/id"}, {""}} {
		call(admin, "PUT", "presets", presets(bad), 400, nil)
	}
	// Reopen after failed edits. Only the active preset's defaults survive.
	admin, err = New(conf)
	if err != nil {
		t.Fatal(err)
	}
	var boot Bootstrap
	call(admin, "GET", "bootstrap", nil, 200, &boot)
	if boot.Admin == nil || boot.Admin.ActiveID != "team" || !slices.Equal(boot.DefaultAgentIDs, want) {
		t.Fatal("invalid request replaced an active preset")
	}
	cfg, err := admin.Store.Read()
	if err != nil {
		t.Fatal(err)
	}
	chosen := admin.Options(cfg)
	if chosen.Gateway != "" || len(admin.Store.Selected(cfg, schema.Offline).DefaultAgentIDs) != 0 {
		t.Fatal("preset crossed application boundaries")
	}
	chosen.DefaultAgentIDs[0] = "local-only"
	if !slices.Equal(cfg.Admin.Presets[1].DefaultAgentIDs, want) {
		t.Fatal("selection aliases mutable preset data")
	}
	chosen = admin.Options(cfg)
	// macOS distribution needs a signed executable. Its sidecar format is
	// exercised separately by the overlay tests without invoking codesign.
	if runtime.GOOS != "darwin" {
		var out struct{ OutputPath string }
		call(admin, "POST", "distribute", map[string]string{"outputDir": filepath.Join(home, "output")}, 200, &out)
		loaded, cleanup, err := overlay.Load(out.OutputPath, schema.Online)
		if err != nil || loaded == nil {
			t.Fatal("missing distributed preset", err)
		}
		defer cleanup()
		chosen = *loaded
	}
	call(admin, "PUT", "presets", presets([]string{}), 200, nil)
	var cleared Bootstrap
	call(admin, "GET", "bootstrap", nil, 200, &cleared)
	if len(cleared.DefaultAgentIDs) != 0 {
		t.Fatal("empty preset failed to reset to recommended assistants")
	}
	// Even if the user reuses an admin data directory, the distribution's
	// own frozen selection wins, and no admin-only details are exposed.
	conf.Builtin = &chosen
	user, err := New(conf)
	if err != nil {
		t.Fatal(err)
	}
	var got Bootstrap
	call(user, "GET", "bootstrap", nil, 200, &got)
	if got.Role != "user" || got.Admin != nil || got.Gateway != "" || !slices.Equal(got.DefaultAgentIDs, want) {
		t.Fatal("user edition dropped or replaced exported defaults")
	}
	call(user, "PUT", "presets", presets([]string{"pi"}), 403, nil)
}

func TestInstallRequestUsesOnlyDeclaredFields(t *testing.T) {
	read := func(body string) (*schema.InstallRequest, error) {
		r := httptest.NewRequest("POST", "/api/install", strings.NewReader(body))
		var req schema.InstallRequest
		return &req, DecodeKnownFields(r, &req)
	}
	want := &schema.InstallRequest{ZipPath: "bundle.zip", InstallDir: "dest"}
	for _, extra := range []string{
		`"agentIds":["other"]`, `"agentIds":[]`, `"defaultAgentIds":["other"]`, `"agents":[{"entry":"other"}]`,
		`"unknown":{"a":true}`, `"isolated":true,"builtins":[{}],"models":["other"]`,
	} {
		body := `{"zipPath":"bundle.zip","installDir":"dest",` + extra + `}`
		if got, err := read(body); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("unexpected effect from extra field %s: %+v, %v", extra, got, err)
		}
	}
	for _, body := range []string{`{"zipPath":123}`, `{"zipPath":`, `{} {}`} {
		if _, err := read(body); err == nil {
			t.Fatal("malformed request was accepted")
		}
	}
	if Decode(httptest.NewRequest("POST", "/api/other", strings.NewReader(`{"unknown":true}`)), &struct{}{}) == nil {
		t.Fatal("default decoder must still validate the request fields")
	}
}
