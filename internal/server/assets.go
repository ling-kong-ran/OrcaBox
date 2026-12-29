package server

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"orcabox/web"
)

// Production binaries embed precompressed assets. The same handler also
// accepts uncompressed source files so go run doesn't need a build step.
func serveAsset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	data, err := web.FS.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if bytes.HasPrefix(data, []byte{0x1f, 0x8b}) {
		w.Header().Set("Vary", "Accept-Encoding")
		accepts := false
		for _, v := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
			encoding, quality, _ := strings.Cut(strings.TrimSpace(v), ";")
			if encoding == "gzip" && strings.TrimSpace(quality) != "q=0" {
				accepts = true
			}
		}
		if accepts {
			w.Header().Set("Content-Encoding", "gzip")
		} else {
			zr, e := gzip.NewReader(bytes.NewReader(data))
			if e != nil {
				http.Error(w, "资源不可用", 500)
				return
			}
			defer zr.Close()
			data, err = io.ReadAll(zr)
			if err != nil {
				http.Error(w, "资源不可用", 500)
				return
			}
		}
	}
	// Windows file associations can map .js to text/plain. Module scripts
	// require an explicit JavaScript MIME type under nosniff.
	mime := map[string]string{".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".svg": "image/svg+xml"}
	w.Header().Set("Content-Type", mime[path.Ext(name)])
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}
