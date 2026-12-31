package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"orcabox/internal/bridge"
	"orcabox/internal/installer"
	"orcabox/internal/schema"
	"orcabox/internal/server"
	"orcabox/internal/store"
)

type serviceReply struct {
	Gateway           string        `json:"gateway"`
	Model             string        `json:"model"`
	Models            []string      `json:"models"`
	CatalogReady      bool          `json:"catalogReady"`
	HasPendingService bool          `json:"hasPendingService"`
	State             *schema.State `json:"detectedState"`
	Message           string        `json:"message"`
	Error             string        `json:"error"`
}

// Exercise the real loopback server and its session cookie. Only the temporary
// profile exists in this process's view of the installation and credentials.
func installerSession(t *testing.T, profile string) func(string, any, int) serviceReply {
	t.Helper()
	// A session can span multiple catalog updates and their on-disk backups.
	// Keep the loopback test deadline outside the gateway's own 12s timeout.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGatewayHTTP$", "--", "gateway-fixture", profile)
	cmd.Dir, cmd.Stderr = profile, os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("installer startup: %v", err)
	}
	u, err := url.Parse(strings.TrimSpace(line))
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" {
		t.Fatal("expected a loopback launch URL")
	}
	params, err := url.ParseQuery(u.Fragment)
	if err != nil || params.Get("token") == "" {
		t.Fatal("missing launcher token")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Transport: &http.Transport{}, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(client.CloseIdleConnections)
	call := func(route string, data any, status int) serviceReply {
		t.Helper()
		target := "http://" + u.Host + "/api/" + route
		var res *http.Response
		var err error
		if data == nil {
			res, err = client.Get(target)
		} else {
			body, marshalErr := json.Marshal(data)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			res, err = client.Post(target, "application/json", bytes.NewReader(body))
		}
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{`"credentialId"`, `"apiKey"`, "fixture-secret-", "upstream-private"} {
			if bytes.Contains(raw, []byte(forbidden)) {
				t.Fatalf("%s exposed private data", route)
			}
		}
		var reply serviceReply
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != status || (reply.Error != "") != (status >= 400) {
			t.Fatalf("%s returned %d, expected %d: %s", route, res.StatusCode, status, reply.Error)
		}
		return reply
	}
	call("session", map[string]string{"token": params.Get("token")}, 200)
	return call
}

// Seed a valid record, without running an installer, an agent or Orca.
func serviceRecord(t *testing.T, dir, gateway, key string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	state := schema.State{
		InstallDir: dir, InstalledAt: time.Unix(1700000000, 0).UTC(), Gateway: gateway,
		// A record must not be able to assert any live process or credential state.
		HasAPIKey: true, OrcaRunning: true,
		Manifest: schema.Manifest{SchemaVersion: schema.SchemaVersion, PackType: "full",
			TargetOS: runtime.GOOS, TargetArch: runtime.GOARCH,
			Orca: &schema.Payload{Path: "orca/fixture", Version: "1.0", SHA256: strings.Repeat("0", 64)}},
	}
	if key != "" {
		if err := bridge.PrepareCredential(&state, key); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, ".orcabox-state.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPendingServiceLifecycle(t *testing.T) {
	profile := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(name, profile)
	}
	a, err := server.New(server.Config{Kind: schema.Offline, Dir: filepath.Join(profile, "installer")})
	if err != nil {
		t.Fatal(err)
	}
	const route = "https://test.invalid/proxy/v1"
	save := func(secret string) *store.PendingService {
		t.Helper()
		if _, err := savePendingService(a, installer.ServiceConfig{Gateway: route, APIKey: secret}); err != nil {
			t.Fatal(err)
		}
		cfg, err := a.Store.Read()
		if err != nil || cfg.PendingService == nil {
			t.Fatal("missing service reference")
		}
		preset := a.Options(cfg)
		if preset.Gateway != "" {
			t.Fatal("a personal service was added to a distribution")
		}
		return cfg.PendingService
	}
	prior := save("first-test-only")
	saved := save("replacement-test-only")
	if _, err := pendingKey(a.Dir, prior, route); err == nil {
		t.Fatal("a replaced pending credential was retained")
	}
	target := filepath.Join(profile, "new-installation")
	for _, tc := range []struct {
		gateway, input, expected string
		reject                   bool
	}{
		{route, "", "replacement-test-only", false},
		{route + "/messages", "", "replacement-test-only", false},
		{"https://other.invalid/v1", "", "", true},
		{"https://test.invalid/another/v1", "", "", true},
		{"https://other.invalid/v1", "manual", "manual", false},
		{"", "", "", false},
	} {
		req := schema.InstallRequest{InstallDir: target, Gateway: tc.gateway, APIKey: tc.input}
		err := resolveInstallService(a.Dir, &req, saved, "https://team.invalid")
		if (err != nil) != tc.reject || req.APIKey != tc.expected {
			t.Error("incorrect pending service resolution for", tc.gateway)
		}
	}
	serviceRecord(t, target, route, "existing-test-only")
	update := schema.InstallRequest{InstallDir: target, Gateway: route}
	if err := resolveInstallService(a.Dir, &update, saved, ""); err != nil || update.APIKey != "" {
		t.Fatal("pending credential applied over a different installation")
	}
	if err := rememberInstallation(a, target, prior); err != nil {
		t.Fatal(err)
	}
	if _, err := pendingKey(a.Dir, saved, route); err != nil {
		t.Fatal("a late completion removed a newer pending credential")
	}
	if err := rememberInstallation(a, target, saved); err != nil {
		t.Fatal(err)
	}
	cfg, err := a.Store.Read()
	if err != nil || cfg.PendingService != nil || cfg.InstallDir != target {
		t.Fatal("did not finalize installation")
	}
	if _, err := pendingKey(a.Dir, saved, route); err == nil {
		t.Fatal("pending credential not retired after install")
	}
}

func TestGatewayHTTP(t *testing.T) {
	if flag.NArg() == 2 && flag.Arg(0) == "gateway-fixture" {
		profile := flag.Arg(1)
		os.Args = []string{os.Args[0], "--headless", "--admin", "--data-dir", profile}
		server.Main(schema.Offline, "fixture", func(ctx context.Context, a *server.App) error {
			a.Exe = filepath.Join(profile, "test-installer")
			if err := a.Store.Update(func(s *store.Settings) error {
				s.InstallDir = filepath.Join(profile, "installed")
				return nil
			}); err != nil {
				return err
			}
			return register(ctx, a)
		})
		return
	}

	profile := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(name, profile)
	}
	current, other := filepath.Join(profile, "installed"), filepath.Join(profile, "other")
	type probe struct{ method, path, authorization string }
	requests := make(chan probe, 16)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- probe{r.Method, r.URL.RequestURI(), r.Header.Get("Authorization")}
		if r.URL.Path == "/denied/v1/models" {
			http.Error(w, "upstream-private "+r.Header.Get("Authorization"), http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"data":[{"id":"team/标准名","description":"upstream-private"},{"id":"team/标准名"},{"id":"<upstream-private>"}]}`)
	}))
	t.Cleanup(gateway.Close)
	call := installerSession(t, profile)
	config := func(dir, address, key string) map[string]string {
		return map[string]string{"installDir": dir, "gateway": address, "apiKey": key}
	}
	expectProbe := func(path, key string) {
		t.Helper()
		select {
		case got := <-requests:
			if got != (probe{"GET", path + "/v1/models", "Bearer " + key}) {
				t.Fatal("unexpected model request path, method or credential")
			}
		default:
			t.Fatal("missing explicit model request")
		}
	}
	expectState := func(reply serviceReply, address string) {
		t.Helper()
		s := reply.State
		if s == nil || s.InstallDir != current || s.Gateway != address || !s.HasAPIKey || s.OrcaRunning ||
			!s.InstalledAt.Equal(time.Unix(1700000000, 0)) {
			t.Fatal("wrong installation, saved gateway, key status or installation timestamp")
		}
	}
	first, second := gateway.URL+"/first/v1", gateway.URL+"/second/v1"
	const keyA, keyB, keyC = "fixture-secret-a", "fixture-secret-b", "fixture-secret-c"
	// A first-run save needs only the complete pair and must not create an
	// installation, change the current directory or send a network request.
	call("gateway", config("", "", keyA), 400)
	call("gateway", config("", first, ""), 400)
	call("gateway", config(current, first, keyA), 400)
	call("gateway", config("", first+"?secret=x", keyA), 400)
	draft := call("gateway", config("", first, keyA), 200)
	if !draft.HasPendingService || draft.Gateway != first || draft.State != nil || len(requests) > 0 {
		t.Fatal("unexpected response or provider request when saving before installation")
	}
	if _, err := os.Stat(current); !os.IsNotExist(err) {
		t.Fatal("pending save created an installation directory")
	}
	call("gateway/test", config("", second, ""), 400)
	call("gateway", config("", second, "invalid key"), 400)
	again := installerSession(t, profile)
	if loaded := again("bootstrap", nil, 200); loaded.Gateway != first || !loaded.HasPendingService || loaded.State != nil {
		t.Fatal("did not preserve a valid pending service across sessions")
	}
	models := again("gateway/test", config("", first, ""), 200)
	if len(models.Models) != 1 || models.Models[0] != "team/标准名" {
		t.Fatal("invalid, duplicated or truncated model list")
	}
	expectProbe("/first", keyA)
	selectModel := config("", first, "")
	selectModel["model"] = models.Models[0]
	if saved := again("gateway", selectModel, 200); saved.Model != "team/标准名" || len(requests) != 0 {
		t.Fatal("saving a model lost the pending service or contacted the gateway")
	}
	if saved := call("bootstrap", nil, 200); saved.Model != "team/标准名" {
		t.Fatal("missing selected model on reload")
	}
	selectModel["gateway"] = second
	again("gateway", selectModel, 400)
	again("gateway", config("", second, keyB), 200)
	call("gateway/test", config("", first, ""), 400)
	call("gateway/test", config("", first, keyA), 200)
	expectProbe("/first", keyA)
	call("gateway/test", config("", second, ""), 200)
	expectProbe("/second", keyB)
	settings, err := os.ReadFile(filepath.Join(profile, schema.Offline, "settings.json"))
	if err != nil || bytes.Contains(settings, []byte("fixture-secret-")) {
		t.Fatal("pending secret in settings file or file not found")
	}
	serviceRecord(t, current, "", "")
	serviceRecord(t, other, second, "fixture-secret-other")
	call("gateway", config("", second, keyB), 400)
	call("gateway/test", config("", second, ""), 400)
	if s := call("bootstrap", nil, 200).State; s == nil || s.HasAPIKey || s.OrcaRunning {
		t.Fatal("unexpected saved credential or running desktop")
	}
	call("install", map[string]any{"installDir": other, "useInstalledOrca": true, "zipPath": filepath.Join(other, "test.zip")}, 400)
	call("launch", map[string]any{"installDir": other, "restart": true}, 400)
	call("launch", map[string]any{"installDir": current, "restart": true, "pid": 42}, 400)
	call("launch", map[string]any{"installDir": current, "restart": "yes"}, 400)
	call("launch", map[string]any{"installDir": current, "stopOrcaBackground": true}, 400)
	call("launch", map[string]any{"installDir": other, "restart": true, "stopOrcaBackground": true}, 400)
	call("launch", map[string]any{"installDir": current, "restart": true, "stopOrcaBackground": true, "confirmedAt": 123}, 400)
	// No ZIP or installation task is involved. A saved key is never returned
	// to the UI, even when another directory has a valid installation record.
	expectState(call("gateway", config(current, first, keyA), 200), first)
	expectState(call("bootstrap", nil, 200), first)
	inspect := func(dir string) serviceReply {
		return call("inspect", map[string]string{"installDir": dir, "zipPath": ""}, 200)
	}
	expectState(inspect(current), first)
	if s := inspect(other).State; s == nil || s.HasAPIKey || s.OrcaRunning {
		t.Fatal("non-current installation exposed live process or credential state")
	}
	call("gateway", config(other, first, keyA), 400)
	call("gateway/test", config(other, "", ""), 400)
	call("gateway/test", config("", first, ""), 400)
	call("gateway/test", config(current, second, ""), 400)
	call("gateway", config(current, second, ""), 400)
	if len(requests) != 0 {
		t.Fatal("save, inspect or rejected operations contacted the gateway")
	}
	// Trying a new endpoint with an explicit key is not a save operation.
	call("gateway/test", config(current, second, keyB), 200)
	expectProbe("/second", keyB)
	expectState(inspect(current), first)
	if call("gateway/test", config(current, "", ""), 200).Message == "" {
		t.Fatal("missing model test result")
	}
	expectProbe("/first", keyA)
	expectState(call("gateway", config(current, second, keyB), 200), second)
	call("gateway/test", config(current, second+"/messages/", ""), 200)
	expectProbe("/second", keyB)
	expectState(call("gateway", config(current, "", keyC), 200), second)
	expectState(call("bootstrap", nil, 200), second)
	expectState(inspect(current), second)
	call("gateway/test", config(current, "", ""), 200)
	expectProbe("/second", keyC)
	call("gateway", config(current, second, "fixture-secret-invalid\nkey"), 400)
	call("gateway/test", config(current, "", ""), 200)
	expectProbe("/second", keyC)
	if res := call("gateway/test", config("", gateway.URL+"/denied", keyA), 400); !strings.Contains(res.Error, "401") {
		t.Fatal("missing gateway authentication diagnostic")
	}
	expectProbe("/denied", keyA)
	if len(requests) != 0 {
		t.Fatal("unexpected automatic requests")
	}
}
