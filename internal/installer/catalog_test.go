package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"orcabox/internal/bridge"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

func TestCatalogPaginationAndMetadata(t *testing.T) {
	const key = "test-private-secret"
	var hits atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("followed an untrusted pagination URL")
	}))
	defer remote.Close()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/team/v1/models" || r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("unexpected request")
		}
		switch hits.Add(1) {
		case 1:
			if r.URL.RawQuery != "" {
				t.Error("unexpected first cursor")
			}
			w.Header().Set("Link", `<`+remote.URL+`>; rel="next"`)
			fmt.Fprintf(w, `{"data":[
         {"id":"embedding-name-but-chat"},
         {"id":"dedicated","type":"embedding"},
         {"id":"other","model_type":"rerank"},
         {"id":"chatty","capabilities":{"chat":false}},
         {"id":"vision","capabilities":{"vision":true}},
         {"id":"团队/复合 [r=02]+A@1"}],
         "has_more":true,"last_id":"团队/复合 [r=02]+A@1","next":%q}`, remote.URL)
		case 2:
			if len(r.URL.Query()) != 1 || r.URL.Query().Get("after") != "团队/复合 [r=02]+A@1" {
				t.Error("last_id not carried as an opaque after value")
			}
			io.WriteString(w, `{"data":[
         {"id":"vision"},
         {"id":"Team/x","supported_endpoints":["/v1/embeddings"]},
         {"id":"NoChat","supportsChat":false},
         {"id":"Images","supported_endpoint_types":["images/generations"]},
         {"id":"Embeddings","model_type":"text-embedding"},
         {"id":"team/x","mode":"image_generation","capabilities":{"chat_completion":true}},
         {"id":"tts","supported_endpoints":["/v1/responses","/v1/audio/speech"]},
         {"id":"not-for-chat","capabilities":["moderation","embeddings"]}],
         "pagination":{"next_cursor":"a?b=c+d/d==&next=2","has_more":true}}`)
		case 3:
			if len(r.URL.Query()) != 1 || r.URL.Query().Get("cursor") != "a?b=c+d/d==&next=2" {
				t.Error("cursor was not encoded as one query value")
			}
			fmt.Fprintf(w, `{"data":[{"id":"test-private-secret"},{"id":"%s"},{"id":"foo.v2:XL"}],"has_more":false,"next_cursor":null}`, remote.URL)
		default:
			t.Error("too many pages")
		}
	}))
	defer gateway.Close()
	result, err := CheckServiceModels(context.Background(), ServiceConfig{Gateway: gateway.URL + "/team/v1/responses", APIKey: key})
	must(t, err)
	if hits.Load() != 3 || !slices.Equal(result.Models, []string{"embedding-name-but-chat", "vision", "团队/复合 [r=02]+A@1", "team/x", "tts", "foo.v2:XL"}) {
		t.Fatal("model names were altered, misclassified or leaked")
	}
}

func TestCatalogFailuresKeepPriorSelection(t *testing.T) {
	isolatedServiceProfile(t)
	const key = "fixture-private"
	for _, kind := range []string{"oversize", "too many", "short body", "truncated", "marked truncated", "missing cursor", "loop", "repeated page", "missing page", "wrong total", "truncated next", "external URL", "secret cursor", "bad next", "redirect next", "only unsafe", "malformed", "error field", "failed flag", "empty incomplete", "page cap", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			var hits atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				page := hits.Add(1)
				if page > maxCatalogPages {
					t.Error("pagination not bounded")
					return
				}
				switch kind {
				case "oversize":
					io.WriteString(w, strings.Repeat(" ", maxCatalogSize+1)+`{"data":[{"id":"new"}]}`)
				case "too many":
					ids := make([]map[string]string, maxCatalogModels+1)
					for i := range ids {
						ids[i] = map[string]string{"id": fmt.Sprintf("m%d", i)}
					}
					json.NewEncoder(w).Encode(map[string]any{"data": ids})
				case "short body":
					w.Header().Set("Content-Length", "1000")
					io.WriteString(w, `{"data":[{"id":"new"}]}`)
				case "truncated":
					w.WriteHeader(http.StatusPartialContent)
					io.WriteString(w, `{"data":[{"id":"new"}]}`)
				case "marked truncated":
					io.WriteString(w, `{"data":[{"id":"new"}],"truncated":true,"next_cursor":"next"}`)
				case "missing cursor":
					io.WriteString(w, `{"data":[{"id":"new"}],"has_more":true}`)
				case "loop":
					fmt.Fprintf(w, `{"data":[{"id":"new%d"}],"next_cursor":"again"}`, page)
				case "wrong total":
					io.WriteString(w, `{"data":[{"id":"new"}],"meta":{"total_count":2}}`)
				case "external URL":
					io.WriteString(w, `{"data":[{"id":"new"}],"next_cursor":"https://private.invalid/never"}`)
				case "secret cursor":
					fmt.Fprintf(w, `{"data":[{"id":"new"}],"next_cursor":%q}`, key)
				case "only unsafe":
					fmt.Fprintf(w, `{"data":[{"id":"https://private.invalid/never"},{"id":"--flag"},{"id":%q}]}`, key)
				case "malformed":
					io.WriteString(w, `{"data":[{"id":null}]}`)
				case "error field":
					fmt.Fprintf(w, `{"error":{"message":%q},"data":[]}`, key)
				case "failed flag":
					io.WriteString(w, `{"success":false,"data":[]}`)
				case "empty incomplete":
					io.WriteString(w, `{"data":[],"next_cursor":"next"}`)
				case "page cap":
					fmt.Fprintf(w, `{"data":[{"id":"new%d"}],"next_cursor":"next-%d"}`, page, page)
				case "missing page", "truncated next", "bad next", "redirect next", "repeated page":
					if page == 1 {
						io.WriteString(w, `{"data":[{"id":"new"}],"next_cursor":"next"}`)
						return
					}
					switch kind {
					case "repeated page":
						io.WriteString(w, `{"data":[{"id":"new"}],"has_more":false}`)
					case "missing page":
						io.WriteString(w, `{"data":[]}`)
					case "truncated next":
						io.WriteString(w, `{"data":[{"id":"broken"}`)
					case "bad next":
						http.Error(w, key+" bad gateway", http.StatusForbidden)
					case "redirect next":
						w.Header().Set("Location", "/bad?private="+key)
						w.WriteHeader(http.StatusTemporaryRedirect)
					}
				case "cancelled":
					t.Error("cancelled request reached gateway")
				}
			}))
			defer gateway.Close()
			s := schema.State{InstallDir: t.TempDir(), Gateway: gateway.URL, Model: "trusted", Models: []string{"trusted", "other"}, CatalogReady: true}
			must(t, bridge.PrepareCredential(&s, key))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if kind == "cancelled" {
				cancel()
			}
			err := FetchSavedModels(ctx, &s)
			if err == nil || strings.Contains(err.Error(), key) || strings.Contains(err.Error(), gateway.URL) || strings.Contains(err.Error(), "private.invalid") ||
				!s.CatalogReady || s.Model != "trusted" || !slices.Equal(s.Models, []string{"trusted", "other"}) {
				t.Fatal("failed request exposed response data or replaced the catalog")
			}
			if kind == "loop" && hits.Load() != 2 || kind == "page cap" && hits.Load() != maxCatalogPages || kind == "redirect next" && hits.Load() != 2 || kind == "marked truncated" && hits.Load() != 1 {
				t.Fatal("invalid continuation behavior")
			}
		})
	}
}

func TestCatalogInstallSelection(t *testing.T) {
	isolatedServiceProfile(t)
	ctx := context.Background()
	dir := t.TempDir()
	models := []string{"用户组/模型 A", "account/B"}
	chosen := models[0]
	req := schema.InstallRequest{InstallDir: dir, ZipPath: fixture("full", "1").archive(t), Gateway: "https://example.invalid", APIKey: "synthetic-secret", Isolated: true, Model: &chosen, Models: models}
	bad := "absent"
	req.Model = &bad
	if err := Install(ctx, req, nil); !errors.Is(err, errModelUnavailable) {
		t.Fatal("unknown model passed first install", err)
	}
	req.Model = &chosen
	must(t, Install(ctx, req, nil))
	read := func(want string, version string) {
		t.Helper()
		got, err := Detect(dir)
		must(t, err)
		if got == nil || !got.CatalogReady || got.Model != want || !slices.Equal(got.Models, models) || got.Agents[0].Version != version {
			t.Fatal("install lost model selection or components")
		}
	}
	read(chosen, "1")
	update := schema.InstallRequest{InstallDir: dir, ZipPath: fixture("update-agents", "2").archive(t), Isolated: true, Model: &bad}
	if err := Install(ctx, update, nil); !errors.Is(err, errModelUnavailable) {
		t.Fatal("unknown model passed component update", err)
	}
	read(chosen, "1")
	update.Model = &models[1]
	must(t, Install(ctx, update, nil))
	read(models[1], "2")
	must(t, Rollback(ctx, dir, true, nil))
	read(models[1], "1")
	// A verified empty account must stay distinct from a legacy account
	// throughout publication, component updates and rollback.
	req.InstallDir = t.TempDir()
	req.Models, req.CatalogReady = nil, true
	if err := Install(ctx, req, nil); !errors.Is(err, errModelUnavailable) {
		t.Fatal("installed an unverified model for an empty account", err)
	}
	req.Model = nil
	must(t, Install(ctx, req, nil))
	update.InstallDir, update.Model = req.InstallDir, nil
	must(t, Install(ctx, update, nil))
	must(t, Rollback(ctx, req.InstallDir, true, nil))
	empty, err := Detect(req.InstallDir)
	must(t, err)
	if empty == nil || !empty.CatalogReady || len(empty.Models) != 0 || empty.Model != "" {
		t.Fatal("verified empty catalog lost after installation or rollback")
	}
	req.Models = models
	raw, err := json.Marshal(req)
	must(t, err)
	if strings.Contains(string(raw), "account/B") || strings.Contains(string(raw), `"models"`) || strings.Contains(string(raw), `"catalogReady"`) {
		t.Fatal("server-owned list crossed the request boundary")
	}
}

func TestCatalogOnlyRollbackChange(t *testing.T) {
	home := isolatedServiceProfile(t)
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CODING_AGENT_DIR"} {
		t.Setenv(name, "")
	}
	dir := t.TempDir()
	req := schema.InstallRequest{InstallDir: dir, Gateway: "https://gateway.invalid"}
	prior := plan("", req, fixture("full", "1").m, nil).state
	prior.Model = "same"
	prior.Models = []string{"same", "before"}
	must(t, prepareService(&prior, nil, "temporary-key"))
	must(t, writeLaunchers(dir, &prior))
	must(t, localfs.AtomicJSON(filepath.Join(dir, stateName), &prior))
	stage, err := os.MkdirTemp(dir, ".orcabox-prepare-")
	must(t, err)
	d := plan(stage, req, fixture("full", "2").m, &prior)
	d.changed = map[string]bool{"bin": true}
	must(t, prepareService(&d.state, &prior, ""))
	must(t, writeLaunchers(stage, &d.state))
	must(t, d.publish(nil))
	current, err := Detect(dir)
	must(t, err)
	current.Models = []string{"same", "after"}
	must(t, localfs.AtomicJSON(filepath.Join(dir, stateName), current))
	rel, snap, err := findSnapshot(dir, current)
	must(t, err)
	old, err := readState(filepath.Join(dir, rel), dir)
	must(t, err)
	tx := transaction{snapshot: snap, Rollback: true, Stage: ".orcabox-prepare-900", Backup: rel}
	must(t, tx.retainService(dir, old, current))
	must(t, tx.apply(dir, old))
	restored, err := Detect(dir)
	must(t, err)
	if restored.Model != "same" || !slices.Equal(restored.Models, current.Models) || restored.Agents[0].Version != "1" {
		t.Fatal("catalog-only refresh was reverted with the components")
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); !os.IsNotExist(err) {
		t.Fatal("component rollback changed native configuration")
	}
}

// Exercise the installation journal and the declarative file writer together.
// No desktop or agent executables exist in this synthetic installation.
func TestCatalogPublishesManagedSettings(t *testing.T) {
	home := isolatedServiceProfile(t)
	t.Setenv("CODEX_HOME", "")
	ctx := context.Background()
	dir := t.TempDir()
	const secret = "fixture-private-token"
	var hits atomic.Int32
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("unexpected catalog request")
		}
		if hits.Add(1) < 4 {
			io.WriteString(w, `{"data":[{"id":"first"},{"id":"team/second"}]}`)
		} else {
			io.WriteString(w, `{"data":[{"id":"different"}]}`)
		}
	}))
	defer gw.Close()
	s := plan("", schema.InstallRequest{InstallDir: dir, Gateway: gw.URL}, fixture("full", "1").m, nil).state
	must(t, prepareService(&s, nil, secret))
	must(t, localfs.AtomicJSON(filepath.Join(dir, stateName), &s))
	settings := filepath.Join(home, ".codex", "config.toml")
	directory := filepath.Join(home, ".codex", "orcabox-models.json")
	put(t, settings, "unrelated = 17\n")
	read := func(model string, want ...string) *schema.State {
		t.Helper()
		state, err := Detect(dir)
		must(t, err)
		if state == nil || state.NativeConfig == nil || len(state.NativeConfig.Failed) != 0 || state.Model != model ||
			!slices.Equal(state.Models, want) || !strings.Contains(content(t, settings), "unrelated = 17") ||
			strings.Contains(content(t, filepath.Join(dir, stateName)), secret) {
			t.Fatal("state and managed settings diverged")
		}
		if len(want) != 0 {
			if len(state.NativeConfig.Managed["codex"].CatalogHashes) == 0 || !slices.Contains(state.NativeConfig.CatalogApplied, "Codex") {
				t.Fatal("managed catalog ownership was not saved")
			}
			var saved struct{ Models []struct{ Slug string } }
			must(t, json.Unmarshal([]byte(content(t, directory)), &saved))
			var ids []string
			for _, item := range saved.Models {
				ids = append(ids, item.Slug)
			}
			if !slices.Equal(want, ids) {
				t.Fatal("stale or missing managed entries")
			}
		}
		return state
	}
	must(t, RefreshServiceCatalog(ctx, dir))
	if !read("", "first", "team/second").NativeConfig.BackedUp {
		t.Fatal("original settings were not backed up")
	}
	selected := "team/second"
	launcher := filepath.Join(dir, "bin", LauncherName())
	originalLauncher, err := os.Stat(launcher)
	must(t, err)
	must(t, UpdateService(ServiceConfig{InstallDir: dir, Model: &selected}))
	read(selected, "first", selected)
	updatedLauncher, err := os.Stat(launcher)
	must(t, err)
	if !os.SameFile(originalLauncher, updatedLauncher) || !updatedLauncher.ModTime().Equal(originalLauncher.ModTime()) {
		t.Fatal("model choice replaced an unchanged launcher")
	}
	if !strings.Contains(content(t, settings), selected) || hits.Load() != 1 {
		t.Fatal("a model-only change failed or requested the gateway")
	}
	backups := func() int {
		t.Helper()
		files, err := os.ReadDir(filepath.Join(dir, "backups"))
		must(t, err)
		return len(files)
	}
	count := backups()
	must(t, RefreshServiceCatalog(ctx, dir))
	if read(selected, "first", selected).NativeConfig.BackedUp || backups() != count {
		t.Fatal("an unchanged catalog rewrote native settings or backed up the same launchers")
	}
	// The synthetic deployment has its own independent launcher copy.
	// Damage one byte without changing the size or mode.
	poke := func(corrupt bool) byte {
		t.Helper()
		f, err := os.OpenFile(launcher, os.O_RDWR, 0)
		must(t, err)
		defer f.Close()
		if !localfs.SingleLink(f) {
			t.Fatal("fixture launcher is linked")
		}
		var b [1]byte
		_, err = f.ReadAt(b[:], 0)
		must(t, err)
		if corrupt {
			_, err = f.WriteAt([]byte{b[0] ^ 1}, 0)
			must(t, err)
		}
		return b[0]
	}
	before := poke(true)
	must(t, RefreshServiceCatalog(ctx, dir))
	read(selected, "first", selected)
	if poke(false) != before || backups() != count+1 {
		t.Fatal("same-sized stale launcher did not go through backup and repair")
	}
	must(t, RefreshServiceCatalog(ctx, dir))
	read("", "different")
	if strings.Contains(content(t, settings), selected) {
		t.Fatal("missing selection retained in native settings")
	}
	must(t, UpdateService(ServiceConfig{InstallDir: dir, APIKey: "fixture-new-token"}))
	read("")
	if strings.Contains(content(t, settings), secret) || strings.Contains(content(t, directory), "different") || hits.Load() != 4 {
		t.Fatal("managed credentials or catalog crossed accounts")
	}
}
