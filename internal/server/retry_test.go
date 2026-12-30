package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"orcabox/internal/schema"
)

func nextTaskState(t *testing.T, task *task, status string, after int) event {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		task.mu.Lock()
		last := task.events[len(task.events)-1]
		changed, done := task.changed, task.done
		task.mu.Unlock()
		if last.Status == status && last.Seq > after {
			return last
		}
		if done {
			t.Fatalf("unexpected terminal event %+v", last)
		}
		select {
		case <-changed:
		case <-timeout:
			t.Fatalf("timed out waiting for %q after event %d, last %+v", status, after, last)
		}
	}
}

func TestRetryKeepsTaskAndRejectsReplayedClicks(t *testing.T) {
	a, err := New(Config{Dir: t.TempDir(), Kind: schema.Offline})
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.StartWithRetry("install", func(ctx context.Context, p schema.Progress, ask schema.RetryPrompt) (string, error) {
		p(61, "准备更新", "已展开一次")
		for i := 0; i < 2; i++ {
			if err := ask("等待退出", "保留已校验的文件"); err != nil {
				return "", err
			}
		}
		return "installed", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	id := result.(map[string]string)["taskId"]
	task := a.tasks.find(id)
	defer task.cancel()
	const host = "127.0.0.1:9012"
	h := a.Handler(host)
	request := func(body string, auth bool, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "http://"+host+"/api/tasks/"+id+"/retry", strings.NewReader(body))
		if auth {
			req.AddCookie(&http.Cookie{Name: a.cookie, Value: a.session})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("retry %s: got %d, want %d, %s", body, w.Code, want, w.Body.String())
		}
	}
	first := nextTaskState(t, task, "waiting", 0)
	if first.Percent != 61 || first.RetryID == "" || a.tasks.activeID() != id {
		t.Fatalf("lost progress or active task: %+v", first)
	}
	if _, err := a.Start("install", nil); !errors.Is(err, errBusy) {
		t.Fatal("allowed a second installation while waiting")
	}
	key := fmt.Sprintf(`{"retryId":%q}`, first.RetryID)
	request(key, false, 401)
	request(`{"retryId":"wrong"}`, true, 409)
	request(`{"retryId":"wrong","closeOrca":true}`, true, 400)
	request(key, true, 200)
	next := nextTaskState(t, task, "waiting", first.Seq)
	if next.RetryID == first.RetryID || next.Percent != first.Percent {
		t.Fatalf("stale retry or progress lost: %+v", next)
	}
	request(key, true, 409)
	request(fmt.Sprintf(`{"retryId":%q}`, next.RetryID), true, 200)
	end := nextTaskState(t, task, "done", next.Seq)
	if end.Output != "installed" || a.tasks.activeID() != "" {
		t.Fatal("wrong result or slot not released")
	}
	request(key, true, 409)
	req := httptest.NewRequest("GET", "/api/tasks/"+id+"/events", nil)
	w := httptest.NewRecorder()
	a.mux.ServeHTTP(w, req)
	body := w.Body.String()
	if strings.Count(body, "已展开一次") != 1 || strings.Count(body, `"status":"waiting"`) != 2 ||
		!strings.Contains(body, first.RetryID) || !strings.Contains(body, next.RetryID) || !strings.Contains(body, `"status":"done"`) {
		t.Fatal(body)
	}
}

func TestWaitingTaskCancellationAndTimeout(t *testing.T) {
	q := new(tasks)
	_, err := q.start("install", func(ctx context.Context, p schema.Progress, ask schema.RetryPrompt) (string, error) {
		return "", ask("等待退出", "")
	})
	if err != nil {
		t.Fatal(err)
	}
	job := q.find(q.activeID())
	retry := nextTaskState(t, job, "waiting", 0)
	job.cancel()
	nextTaskState(t, job, "cancelled", retry.Seq)
	if q.activeID() != "" || !errors.Is(job.resume(retry.RetryID), errRetryExpired) {
		t.Fatal("cancelled task still live")
	}
	task := &task{changed: make(chan struct{})}
	err = task.waitForRetry(context.Background(), "等待退出", "", time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "超时") || task.retry != nil {
		t.Fatalf("unexpected wait result %v", err)
	}
}
