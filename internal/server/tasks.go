package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

type event struct {
	Seq     int    `json:"-"`
	Kind    string `json:"kind"`
	Status  string `json:"status"`
	Percent int    `json:"percent"`
	Message string `json:"message"`
	Log     string `json:"logLine"`
	Output  string `json:"outputPath"`
}

type task struct {
	id, kind string
	cancel   context.CancelFunc
	mu       sync.Mutex
	events   []event
	changed  chan struct{}
	done     bool
}

type job func(context.Context, schema.Progress) (string, error)

type tasks struct {
	mu     sync.Mutex
	active *task
	recent []*task
	// serialize long jobs with configuration changes, but never block
	// progress streams, heartbeats or native file pickers.
	writer sync.Mutex
}

func (q *tasks) activeID() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.active == nil {
		return ""
	}
	return q.active.id
}

var errBusy = errors.New("另一项任务正在进行，请稍后再试")

func (q *tasks) start(kind string, run job) (any, error) {
	if !q.writer.TryLock() {
		return nil, errBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &task{id: localfs.ID(), kind: kind, cancel: cancel, changed: make(chan struct{})}
	t.publish(event{Status: "running", Message: "正在准备"})
	q.mu.Lock()
	q.active = t
	if len(q.recent) >= 12 {
		q.recent = q.recent[1:]
	}
	q.recent = append(q.recent, t)
	q.mu.Unlock()
	go func() {
		defer cancel()
		var path string
		var err error
		defer func() {
			if recover() != nil {
				err = errors.New("任务异常停止，请检查文件后重试")
			}
			end := event{Status: "done", Percent: 100, Message: "任务已完成", Output: path}
			if err != nil {
				end.Status = "error"
				end.Message = err.Error()
				end.Percent = -1
				if errors.Is(err, context.Canceled) || ctx.Err() != nil {
					end.Status = "cancelled"
					end.Message = "任务已取消"
				}
			}
			q.mu.Lock()
			q.active = nil
			q.writer.Unlock()
			t.publish(end)
			q.mu.Unlock()
		}()
		path, err = run(ctx, func(percent int, msg, line string) {
			t.publish(event{Status: "running", Percent: min(99, max(0, percent)), Message: msg, Log: line})
		})
	}()
	return map[string]string{"taskId": t.id}, nil
}

func (t *task) publish(e event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return
	}
	e.Kind = t.kind
	e.Seq = 1
	if n := len(t.events); n > 0 {
		last := t.events[n-1]
		e.Seq = last.Seq + 1
		e.Percent = max(last.Percent, e.Percent)
		if e.Message == "" {
			e.Message = last.Message
		}
	}
	if len(e.Log) > 8192 {
		e.Log = e.Log[:8192] + "…"
	}
	if len(t.events) >= 512 {
		t.events = t.events[1:]
	}
	t.events = append(t.events, e)
	close(t.changed)
	t.changed = make(chan struct{})
	t.done = e.Status != "running"
}

func (q *tasks) find(id string) *task {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, t := range q.recent {
		if t.id == id {
			return t
		}
	}
	return nil
}

func (q *tasks) events(w http.ResponseWriter, r *http.Request) {
	t := q.find(r.PathValue("id"))
	if t == nil {
		fail(w, 404, "找不到该任务")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	last, _ := strconv.Atoi(r.Header.Get("Last-Event-ID"))
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		t.mu.Lock()
		done, changed := t.done, t.changed
		var pending []event
		for _, e := range t.events {
			if e.Seq > last {
				pending = append(pending, e)
			}
		}
		t.mu.Unlock()
		for _, e := range pending {
			data, _ := json.Marshal(e)
			if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.Seq, data); err != nil {
				return
			}
			last = e.Seq
		}
		if err := http.NewResponseController(w).Flush(); err != nil || done {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
		}
	}
}
