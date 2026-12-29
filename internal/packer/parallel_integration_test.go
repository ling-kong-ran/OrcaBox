package packer

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Drive the real sampling clock once. After the first successful part, one
// bounded request fails and the next unbounded read must start at the exact
// committed prefix. Test all the way through final digest and publication.
func TestSlowDownloadFallbackToContiguousRange(t *testing.T) {
	if testing.Short() {
		t.Skip("samples a slow download using wall time")
	}
	const total = rangeWorkers*rangeBytes + 4096
	payload := make([]byte, total)
	for i := range payload {
		payload[i] = byte(i % 229)
	}
	var first, resumed atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		span := r.Header.Get("Range")
		if span == "" {
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", fmt.Sprint(total))
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(4200 * time.Millisecond):
			}
			w.Write(payload[:512])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		var start, last int64
		if strings.HasSuffix(span, "-") {
			if _, err := fmt.Sscanf(span, "bytes=%d-", &start); err != nil {
				w.WriteHeader(400)
				return
			}
			last = total - 1
			resumed.Store(start)
		} else {
			if _, err := fmt.Sscanf(span, "bytes=%d-%d", &start, &last); err != nil {
				w.WriteHeader(400)
				return
			}
			first.CompareAndSwap(0, start)
			if start == first.Load()+rangeBytes {
				w.WriteHeader(503)
				return
			}
		}
		if start < 0 || last >= total || last < start {
			w.WriteHeader(416)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, last, total))
		w.Header().Set("Content-Length", fmt.Sprint(last+1-start))
		w.WriteHeader(206)
		w.Write(payload[start : last+1])
	}))
	defer server.Close()
	b := transferBuilder(t.TempDir(), server.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	b.ctx = ctx
	dst, err := b.download("payload", server.URL, fmt.Sprintf("%x", sha256.Sum256(payload)))
	if err != nil {
		t.Fatal(err)
	}
	if first.Load() == 0 || resumed.Load() != first.Load()+rangeBytes {
		t.Fatalf("first part at %d, recovery at %d", first.Load(), resumed.Load())
	}
	assertDownloadFile(t, dst, payload)
}
