package installer

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

func TestGatewayInterfaceMetadataStaysWithCatalog(t *testing.T) {
	home := isolatedServiceProfile(t)
	dir := t.TempDir()
	var requests atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/prefix/v1/models" || r.Header.Get("Authorization") != "Bearer test-only" {
			t.Error("unexpected request")
		}
		if requests.Add(1) == 1 {
			io.WriteString(w, `{"data":[
   {"id":"vectors","type":"embedding","supported_endpoint_types":["gemini"]},
   {"id":"org/gemini"},
   {"id":"org/opaque","supported_endpoint_types":["GEMINI"],"url":"https://bad.invalid/forward"},
   {"id":"org/opaque"},
   {"id":"other/standard","supportedGenerationMethods":["streamGenerateContent"]}]}`)
		} else {
			io.WriteString(w, `{"data":[{"id":"org/gemini"},{"id":"org/opaque"},{"id":"other/standard"}]}`)
		}
	}))
	defer gateway.Close()
	state := plan("", schema.InstallRequest{InstallDir: dir, Gateway: gateway.URL + "/prefix"}, scopedBundle("full", "1", "pi").m, nil).state
	state.Model = "org/opaque"
	must(t, prepareService(&state, nil, "test-only"))
	must(t, writeLaunchers(dir, &state))
	must(t, localfs.AtomicJSON(filepath.Join(dir, stateName), &state))
	path := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	put(t, path, `{"keep":"personal"}`)
	refresh := func() *schema.State {
		t.Helper()
		must(t, RefreshServiceCatalog(context.Background(), dir))
		s, err := Detect(dir)
		must(t, err)
		if !slices.Equal(s.Models, []string{"org/gemini", "org/opaque", "other/standard"}) || s.Model != "org/opaque" || s.NativeConfig == nil || len(s.NativeConfig.Failed) != 0 {
			t.Fatal("unexpected catalog or profile failure")
		}
		return s
	}
	snapshot := refresh()
	if !slices.Equal(snapshot.ModelAPIs.Models("generateContent", snapshot.Models), []string{"org/opaque", "other/standard"}) {
		t.Fatal("indexes changed by duplicate or unsupported models")
	}
	first := content(t, path)
	if !strings.Contains(first, "gemini-api://models/org/opaque") || !strings.Contains(first, "other/standard") || strings.Contains(first, "org/gemini") || strings.Contains(first, "bad.invalid") || strings.Contains(first, "test-only") {
		t.Fatal("wrong model, identity or untrusted destination")
	}
	snapshot = refresh()
	if len(snapshot.ModelAPIs) != 0 || requests.Load() != 2 || len(snapshot.NativeConfig.ProtocolLimited) == 0 {
		t.Fatal("a metadata-only change failed to retire a protocol")
	}
	if after := content(t, path); strings.Contains(after, "org/opaque") || strings.Contains(after, "other/standard") || !strings.Contains(after, "personal") {
		t.Fatal("previous models still active or personal data lost")
	}
}
