package server

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"orcabox/internal/schema"
)

func TestSuspendedWindows(t *testing.T) {
	var windows windowLifetime
	t0 := time.Now()
	windows.awaitWindow(t0.Add(2 * time.Minute))
	main := windows.attach("main")
	windows.heartbeat("main", true, t0)
	later := t0.Add(24 * time.Hour)
	if windows.idle(later) {
		t.Fatal("a frozen page with an open stream expired")
	}
	windows.detach(main, later)
	if windows.idle(later.Add(10 * time.Minute)) {
		t.Fatal("no reconnect grace for a hidden page")
	}
	reconnected := windows.attach("main")
	replacement := windows.attach("new")
	windows.bye("main", later)
	windows.detach(reconnected, later)
	windows.heartbeat("main", true, later.Add(time.Millisecond))
	if windows.attach("main") != nil {
		t.Fatal("late network traffic reopened a closed window")
	}
	if windows.idle(later.Add(3 * time.Second)) {
		t.Fatal("old pagehide closed the new window")
	}
	later = later.Add(4 * time.Second)
	windows.bye("new", later)
	windows.detach(replacement, later)
	windows.heartbeat("new", true, later.Add(time.Millisecond))
	if windows.idle(later.Add(time.Second)) || !windows.idle(later.Add(windowCloseDelay)) {
		t.Fatal("late stream cleanup or a delayed background heartbeat overrode bye")
	}
}

func TestWindowReconnectAndCleanup(t *testing.T) {
	var windows windowLifetime
	t0 := time.Now()
	first := windows.attach("tab")
	second := windows.attach("tab")
	windows.detach(first, t0)
	if windows.idle(t0.Add(time.Hour)) {
		t.Fatal("one lost connection ended both streams")
	}
	t1 := t0.Add(time.Hour)
	windows.detach(second, t1)
	if windows.idle(t1.Add(reconnectDelay-time.Second)) || !windows.idle(t1.Add(reconnectDelay)) {
		t.Fatal("foreground reconnection grace not measured from disconnect")
	}
	windows.heartbeat("tab", true, t1)
	if windows.idle(t1.Add(2*reconnectDelay)) || !windows.idle(t1.Add(backgroundDelay)) {
		t.Fatal("hidden fallback must tolerate suspension and clean up orphaned windows")
	}
	windows.heartbeat("legacy", true, t1)
	windows.heartbeat("legacy", false, t1)
	if !windows.idle(t1.Add(reconnectDelay)) {
		t.Fatal("foreground did not reset hidden timeout")
	}
	windows.bye("another", t1)
	if !windows.idle(t1.Add(backgroundDelay)) || len(windows.views) != 0 {
		t.Fatal("retained old window state")
	}
}

func TestWakeAfterSleep(t *testing.T) {
	var windows windowLifetime
	before := time.Now()
	after := before.Add(9 * time.Hour)
	windows.heartbeat("suspended", true, before)
	windows.heartbeat("closed", true, before)
	windows.bye("closed", before)
	windows.wake(after)
	if windows.idle(after) {
		t.Fatal("machine sleep expired the suspended page before it could reconnect")
	}
	windows.bye("suspended", after)
	windows.wake(after.Add(time.Minute))
	if !windows.idle(after.Add(time.Minute)) {
		t.Fatal("waking revived an explicitly closed page")
	}
}

func TestWindowEventStream(t *testing.T) {
	app, err := New(Config{Dir: t.TempDir(), Kind: schema.Offline})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(nil)
	s.Config.Handler = app.Handler(s.Listener.Addr().String())
	s.Start()
	defer s.Close()
	client := s.Client()
	client.Timeout = 4 * time.Second
	request := func(method, route string, auth bool, status int) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, s.URL+"/api/app/"+route, nil)
		if err != nil {
			t.Fatal(err)
		}
		if auth {
			req.AddCookie(&http.Cookie{Name: app.cookie, Value: app.session})
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != status {
			res.Body.Close()
			t.Fatalf("%s: got %d, want %d", route, res.StatusCode, status)
		}
		return res
	}
	const id = "?window=abcde000000000000000000000000001"
	request("GET", "events"+id, false, 401).Body.Close()
	request("GET", "events?window=bad", true, 400).Body.Close()
	request("POST", "bye?window=bad", true, 400).Body.Close()
	stream := request("GET", "events"+id, true, 200)
	defer stream.Body.Close()
	reader := bufio.NewReader(stream.Body)
	if line, err := reader.ReadString('\n'); err != nil || !strings.HasPrefix(line, ":") ||
		stream.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal("missing initial SSE flush", err)
	}
	if app.windows.idle(time.Now().Add(48 * time.Hour)) {
		t.Fatal("active stream not counted")
	}
	request("POST", "bye"+id, true, 200).Body.Close()
	if _, err = io.ReadAll(reader); err != nil {
		t.Fatal("bye did not release event stream", err)
	}
	request("POST", "heartbeat"+id+"&background=1", true, 200).Body.Close()
	request("GET", "events"+id, true, http.StatusNoContent).Body.Close()
	if !app.windows.idle(time.Now().Add(3 * time.Second)) {
		t.Fatal("late heartbeat kept server running")
	}
}
