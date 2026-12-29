package server

import (
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	windowCloseDelay = 1750 * time.Millisecond
	reconnectDelay   = 90 * time.Second
	backgroundDelay  = 30 * time.Minute
)

// A browser can suspend JS timers while keeping the document and its HTTP
// stream alive. Only use a deadline when there is no live connection. One
// document's delayed pagehide must not close another document on refresh.
type windowLifetime struct {
	mu    sync.Mutex
	until time.Time
	views map[string]*windowView
}

type windowView struct {
	streams    int
	background bool
	until      time.Time
	departed   bool
	closed     chan struct{}
}

func (v *windowView) renew(now time.Time) {
	wait := reconnectDelay
	if v.background {
		wait = backgroundDelay
	}
	v.until = now.Add(wait)
}

func (l *windowLifetime) awaitWindow(until time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.until = until
}

// Below, the caller holds l.mu. Retire each page's unique ID on pagehide:
// an earlier hidden beacon or pending stream can arrive after the bye.
func (l *windowLifetime) view(id string) *windowView {
	if l.views == nil {
		l.views = make(map[string]*windowView)
	}
	if l.views[id] == nil {
		l.views[id] = &windowView{closed: make(chan struct{})}
	}
	if l.views[id].departed {
		return nil
	}
	l.until = time.Time{}
	return l.views[id]
}

func (l *windowLifetime) heartbeat(id string, background bool, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := l.view(id)
	if v == nil {
		return
	}
	v.background = background
	v.renew(now)
}

func (l *windowLifetime) attach(id string) *windowView {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := l.view(id)
	if v != nil {
		v.streams++
	}
	return v
}

func (l *windowLifetime) detach(v *windowView, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	v.streams--
	// A network interruption is not an explicit close. Start the reconnection
	// grace period now, even if the last JS heartbeat was hours ago.
	if v.streams == 0 && !v.departed {
		v.renew(now)
	}
}

func (l *windowLifetime) bye(id string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if v := l.view(id); v != nil {
		close(v.closed)
		v.departed = true
		v.until = now.Add(reconnectDelay)
		if id == "" {
			delete(l.views, id)
		}
	}
	l.until = now.Add(windowCloseDelay)
}

// A suspended computer may resume after a disconnected page's entire
// reconnect window. Let the browser run again before considering it gone.
// A page which explicitly closed must never be revived by a wakeup.
func (l *windowLifetime) wake(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, v := range l.views {
		if !v.departed && v.streams == 0 && v.until.Before(now.Add(reconnectDelay)) {
			v.until = now.Add(reconnectDelay)
		}
	}
}

func (l *windowLifetime) idle(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	idle := !now.Before(l.until)
	for id, v := range l.views {
		if v.streams == 0 && !now.Before(v.until) {
			delete(l.views, id)
		} else if !v.departed {
			idle = false
		}
	}
	return idle
}

func windowID(r *http.Request) (string, error) {
	id := r.URL.Query().Get("window")
	if id == "" { // legacy heartbeat and bye
		return "", nil
	}
	if len(id) != 32 {
		return "", errors.New("无效的窗口编号")
	}
	if _, err := hex.DecodeString(id); err != nil {
		return "", errors.New("无效的窗口编号")
	}
	return id, nil
}

func (a *App) windowRoutes() {
	a.API("POST /api/app/heartbeat", func(r *http.Request) (any, error) {
		id, err := windowID(r)
		if err == nil {
			a.windows.heartbeat(id, r.URL.Query().Get("background") == "1", time.Now())
		}
		return nil, err
	})
	a.API("POST /api/app/bye", func(r *http.Request) (any, error) {
		id, err := windowID(r)
		if err == nil {
			a.windows.bye(id, time.Now())
		}
		return nil, err
	})
	a.mux.HandleFunc("GET /api/app/events", a.windowEvents)
}

func (a *App) windowEvents(w http.ResponseWriter, r *http.Request) {
	id, err := windowID(r)
	if err != nil || id == "" || r.Method != http.MethodGet {
		fail(w, http.StatusBadRequest, "无效的窗口连接")
		return
	}
	v := a.windows.attach(id)
	if v == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	defer func() { a.windows.detach(v, time.Now()) }()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	out := http.NewResponseController(w)
	for {
		// A comment flushes the stream without queuing UI messages while
		// the page is frozen. No JS callback is required to stay connected.
		_ = out.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err := io.WriteString(w, ": window\n\n")
		if err != nil || out.Flush() != nil {
			return
		}
		_ = out.SetWriteDeadline(time.Time{})
		select {
		case <-v.closed:
			return
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}
