package server

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"orcabox/internal/schema"
)

// Use a real loopback listener and exchange the fragment exactly as the
// browser does. Refresh must not terminate the process, nor may closing
// the last window interrupt a write already in progress.
func TestWindowLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	tmp := t.TempDir()
	opened := make(chan string, 1)
	done := make(chan error, 1)
	jobs := make(chan struct{})
	register := func(ctx context.Context, a *App) error {
		a.API("POST /api/job", func(r *http.Request) (any, error) {
			return a.Start("test", func(ctx context.Context, p schema.Progress) (string, error) {
				select {
				case <-ctx.Done():
				case <-jobs:
				}
				return "", nil
			})
		})
		return nil
	}
	go func() {
		done <- run(ctx, schema.Online, "test", register, true, false, tmp, "", func(url string) error { opened <- url; return nil })
	}()
	var address string
	select {
	case address = <-opened:
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	base, token, ok := strings.Cut(address, "#token=")
	if !ok || !strings.HasPrefix(base, "http://127.0.0.1:") {
		t.Fatal("missing local session")
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: time.Second}
	defer client.CloseIdleConnections()
	post := func(route, body string) {
		t.Helper()
		res, err := client.Post(base+"api/"+route, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d", route, res.StatusCode)
		}
	}
	post("session", "{\"token\":\""+token+"\"}")
	post("app/bye", "")
	post("app/heartbeat", "")
	select {
	case err := <-done:
		t.Fatalf("refresh stopped the server: %v", err)
	case <-time.After(2100 * time.Millisecond):
	}
	post("job", "{}")
	post("app/bye", "")
	select {
	case err := <-done:
		t.Fatalf("closed during a write: %v", err)
	case <-time.After(2100 * time.Millisecond):
	}
	close(jobs)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("still running after close")
	}
}
