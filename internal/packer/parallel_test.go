package packer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSlowDownloadRequiresTimeAndRemainingWork(t *testing.T) {
	for _, tc := range []struct {
		duration  time.Duration
		got, left int64
		split     bool
	}{
		{time.Second, 20000, 80 << 20, false},
		{5 * time.Second, 20000, 3 << 20, false},
		{5 * time.Second, 20000, -1, false},
		{6 * time.Second, 10 << 20, 18 << 20, false},
		{6 * time.Second, 1 << 20, 18 << 20, true},
	} {
		if slowDownload(tc.duration, tc.got, tc.left) != tc.split {
			t.Error(tc)
		}
	}
}

type observedPrimary struct{ closed bool }

func (c *observedPrimary) Close() error { c.closed = true; return nil }

// A real TLS server with a deliberately non-aligned partial file. Flush the
// first range's headers, but deliver bytes only after a later request arrives.
func TestParallelTailIsContiguous(t *testing.T) {
	const prefix int64 = 717
	const total = 5*rangeBytes + prefix + 971
	body := make([]byte, total)
	for i := range body {
		body[i] = byte((i*31 + i/13) % 251)
	}
	for _, mode := range []string{"complete", "reject", "wrong total", "short", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			later := make(chan struct{})
			var release sync.Once
			var started, peak, active atomic.Int64
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				started.Add(1)
				current := active.Add(1)
				defer active.Add(-1)
				for v := peak.Load(); v < current && !peak.CompareAndSwap(v, current); v = peak.Load() {
				}
				var start, last int64
				n, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &last)
				if n != 2 || err != nil || start < prefix || (start-prefix)%rangeBytes != 0 || last != min(total, start+rangeBytes)-1 || r.Header.Get("Accept-Encoding") != "identity" {
					t.Error("invalid range request", r.Header.Get("Range"))
					w.WriteHeader(400)
					return
				}
				if mode == "reject" {
					w.WriteHeader(200)
					return
				}
				length := total
				if mode == "wrong total" {
					length++
				}
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, last, length))
				w.Header().Set("Content-Length", fmt.Sprint(last+1-start))
				w.WriteHeader(206)
				w.(http.Flusher).Flush()
				if mode == "wrong total" {
					return
				}
				if start == prefix {
					select {
					case <-later:
					case <-r.Context().Done():
						return
					}
				} else {
					release.Do(func() {
						if mode == "cancel" {
							cancel()
						}
						close(later)
					})
				}
				if mode == "short" && start == prefix+rangeBytes {
					last -= 50
				}
				_, _ = w.Write(body[start : last+1])
			}))
			defer server.Close()
			b := transferBuilder(t.TempDir(), server.Client())
			b.ctx = ctx
			name := filepath.Join(b.cache, "test.part")
			file, err := os.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			tr := &transfer{file: file, name: "large", want: fmt.Sprintf("%x", sha256.Sum256(body)), hash: sha256.New()}
			if err = tr.appendBytes(body[:prefix]); err != nil {
				t.Fatal(err)
			}
			timer := time.AfterFunc(time.Minute, cancel)
			defer timer.Stop()
			primary := &observedPrimary{}
			handled, err := b.readRanges(ctx, tr, server.URL, total, primary, timer)
			expected := prefix
			switch mode {
			case "reject", "wrong total":
				if handled || primary.closed || err != nil || started.Load() != 1 {
					t.Fatal("original stream lost", handled, err)
				}
			case "cancel":
				if !handled || err == nil || ctx.Err() != context.Canceled {
					t.Fatal("cancellation ignored", handled, err)
				}
			case "complete", "short":
				if !handled || err != nil || !primary.closed || peak.Load() < 2 || peak.Load() > rangeWorkers {
					t.Fatal("parallelism", handled, err, peak.Load())
				}
				if mode == "complete" {
					expected = total
					if !tr.complete() || started.Load() != 6 {
						t.Fatal("invalid final digest or request count", started.Load())
					}
				} else {
					expected += rangeBytes
					if tr.complete() {
						t.Fatal("short range was committed")
					}
				}
			}
			if tr.size != expected {
				t.Fatal(tr.size, expected)
			}
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(file)
			if err != nil || !bytes.Equal(body[:expected], data) {
				t.Fatal("noncontiguous prefix", err)
			}
		})
	}
}
