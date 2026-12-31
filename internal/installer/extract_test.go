package installer

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orcabox/internal/bundlezip"
)

func mixedBundle(t *testing.T, damage bool) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "mixed.zip")
	out, err := os.Create(name)
	must(t, err)
	z := zip.NewWriter(out)
	bundlezip.ConfigureWriter(z)
	src := fixture("full", "1")
	for i := 0; i < 205; i++ {
		path := fmt.Sprintf("agents/codex/src/sub-%02d/document-%03d.txt", i%4, i)
		data := strings.Repeat("test text", 64+i)
		if i%53 == 0 {
			data = strings.Repeat("larger binary file", 25000)
		}
		src.files[path] = data
		src.m.Files[path] = digest(data)
	}
	if damage {
		src.m.Files["agents/codex/src/sub-00/document-000.txt"] = digest("unexpected")
	}
	for path, body := range src.files {
		entry, err := z.CreateHeader(&zip.FileHeader{Name: path, Method: bundlezip.Method(path, int64(len(body)))})
		must(t, err)
		_, err = entry.Write([]byte(body))
		must(t, err)
	}
	w, err := z.Create("manifest.json")
	must(t, err)
	must(t, json.NewEncoder(w).Encode(src.m))
	must(t, z.Close())
	must(t, out.Close())
	return name
}

func TestMixedArchiveExtraction(t *testing.T) {
	for _, mode := range []string{"success", "damage", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			b, err := openBundle(mixedBundle(t, mode == "damage"))
			must(t, err)
			stage := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			previous := 0
			err = b.extract(ctx, stage, false, func(percent int, msg, log string) {
				if percent <= previous || percent > 55 {
					t.Errorf("bad progress %d, %d", previous, percent)
				}
				previous = percent
				if mode == "cancel" {
					cancel()
				}
			})
			must(t, b.Close())
			switch mode {
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatal("cancel failed", err)
				}
			case "damage":
				if err == nil || !strings.Contains(err.Error(), "document-000.txt") {
					t.Fatal("digest mismatch ignored", err)
				}
			default:
				must(t, err)
				if previous < 50 {
					t.Fatal("no progress")
				}
				for path, hash := range b.manifest.Files {
					local := path
					if strings.HasPrefix(path, "skills/") || strings.HasPrefix(path, "mcps/") {
						local = strings.Replace(path, "/", "/builtin/", 1)
					}
					if digest(content(t, filepath.Join(stage, local))) != hash {
						t.Fatal("wrong bytes", local)
					}
				}
			}
			// No worker can still hold an exclusive handle on return.
			must(t, os.RemoveAll(stage))
		})
	}
}
