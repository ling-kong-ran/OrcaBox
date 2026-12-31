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
	Seq         int    `json:"-"`
	Kind        string `json:"kind"`
	Status      string `json:"status"`
	Percent     int    `json:"percent"`
	Message     string `json:"message"`
	Log         string `json:"logLine"`
	Output      string `json:"outputPath"`
	RetryID     string `json:"retryId,omitempty"`
	CanStopOrca bool   `json:"canStopOrca,omitempty"`
	Committing  bool   `json:"committing,omitempty"`
}

type task struct {
	id, kind   string
	cancel     context.CancelFunc
	mu         sync.Mutex
	events     []event
	changed    chan struct{}
	retry      chan bool
	committing bool
	done       bool
}

type job func(context.Context, schema.Progress, schema.RetryPrompt) (string, error)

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
var errRetryExpired = errors.New("这次等待已结束，请查看最新任务状态")
var errCommitting = errors.New("正在写入安装文件，无法取消，请等待完成")

func (t *task) requestCancel() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return nil
	}
	if t.committing {
		return errCommitting
	}
	t.cancel()
	return nil
}

func (t *task) beginCommit(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	t.committing = true
	return nil
}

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
		jobContext := schema.WithCommitGate(ctx, func() error { return t.beginCommit(ctx) })
		path, err = run(jobContext, func(percent int, msg, line string) {
			t.publish(event{Status: "running", Percent: min(99, max(0, percent)), Message: msg, Log: line})
		}, func(msg, line string, canStopOrca bool) (bool, error) {
			return t.waitForRetry(ctx, msg, line, canStopOrca, 30*time.Minute)
		})
	}()
	return map[string]string{"taskId": t.id}, nil
}

func (t *task) publish(e event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.publishLocked(e)
}

func (t *task) publishLocked(e event) {
	if t.done {
		return
	}
	e.Kind = t.kind
	e.Committing = t.committing && e.Status == "running"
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
	t.done = e.Status != "running" && e.Status != "waiting"
}

// Keep the original job, its locks and its verified files alive. A retry ID
// only works once, including when another tab replays old progress events.
func (t *task) waitForRetry(ctx context.Context, message, line string, canStopOrca bool, timeout time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	ready := make(chan bool, 1)
	t.mu.Lock()
	t.retry = ready
	t.publishLocked(event{Status: "waiting", Message: message, Log: line, RetryID: localfs.ID(), CanStopOrca: t.kind == "install" && canStopOrca})
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.retry = nil
		t.mu.Unlock()
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-timer.C:
		return false, errors.New("等待继续安装已超时，请重新开始安装")
	case stop := <-ready:
		if err := ctx.Err(); err != nil {
			return false, err
		}
		return stop, nil
	}
}

func (t *task) resume(id string, stopOrcaBackground bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if id == "" || t.done || t.retry == nil {
		return errRetryExpired
	}
	last := t.events[len(t.events)-1]
	if last.RetryID != id || last.Status != "waiting" || (stopOrcaBackground && !last.CanStopOrca) {
		return errRetryExpired
	}
	t.retry <- stopOrcaBackground
	t.retry = nil
	t.publishLocked(event{Status: "running", Message: "正在重新检查 Orca 运行状态"})
	return nil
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
