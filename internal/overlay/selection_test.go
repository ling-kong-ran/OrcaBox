package overlay

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"orcabox/internal/schema"
)

// A signed Windows application must carry the selection in the separate
// preset without changing the executable. Header-only PE fixtures never run.
func TestAgentSelectionSidecar(t *testing.T) {
	image := withCertificateTable(t, unsignedPE(t, false))
	exe := filepath.Join(t.TempDir(), "release.exe")
	writeFixture(t, exe, image)
	active := schema.Builtin{Role: "user", AppKind: schema.Online, DefaultAgentIDs: []string{"pi", "codex"}}
	for _, defaults := range [][]string{active.DefaultAgentIDs, nil} {
		active.DefaultAgentIDs = defaults
		exe = checkPEExport(t, exe, t.TempDir(), image, active)
		got, cleanup, err := Load(exe, schema.Online)
		if err != nil || got == nil || !slices.Equal(got.DefaultAgentIDs, defaults) {
			t.Fatal("sidecar retained or lost an assistant selection", err)
		}
		cleanup()
	}
}

func TestAgentSelectionRejectsMalformedOverlay(t *testing.T) {
	for _, ids := range [][]string{{"pi", "PI"}, {"../codex"}, {"name with spaces"}} {
		b := schema.Builtin{Role: "user", AppKind: schema.Online, DefaultAgentIDs: ids}
		if writePack(&bytes.Buffer{}, 0, b) == nil {
			t.Fatal("exported invalid preset")
		}
		// Bypass the writer to make sure incoming data is checked as well.
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		f, err := w.Create("builtin.json")
		if err != nil {
			t.Fatal(err)
		}
		if err := json.NewEncoder(f).Encode(b); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := extract(z, t.TempDir(), schema.Online); err == nil {
			t.Fatal("accepted invalid defaults from incoming overlay")
		}
	}
}
