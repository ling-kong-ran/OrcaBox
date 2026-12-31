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
		for i := 0; i < 3; i++ {
			stop, err := ask("等待退出", "保留已校验的文件", i != 0)
			if err != nil {
				return "", err
			}
			if stop != (i == 1) {
				return "", errors.New("unexpected stop authorization")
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
	if first.Percent != 61 || first.RetryID == "" || first.CanStopOrca || a.tasks.activeID() != id {
		t.Fatalf("lost progress or active task: %+v", first)
	}
	if _, err := a.Start("install", nil); !errors.Is(err, errBusy) {
		t.Fatal("allowed a second installation while waiting")
	}
	key := fmt.Sprintf(`{"retryId":%q}`, first.RetryID)
	confirm := func(id string) string {
		return fmt.Sprintf(`{"retryId":%q,"stopOrcaBackground":true}`, id)
	}
	request(key, false, 401)
	request(`{"retryId":"wrong"}`, true, 409)
	request(`{"retryId":"wrong","closeOrca":true}`, true, 400)
	request(confirm(first.RetryID), true, 409)
	request(key, true, 200)
	next := nextTaskState(t, task, "waiting", first.Seq)
	if next.RetryID == first.RetryID || next.Percent != first.Percent || !next.CanStopOrca {
		t.Fatalf("stale retry or progress lost: %+v", next)
	}
	request(key, true, 409)
	request(confirm(next.RetryID), false, 401)
	request(confirm(next.RetryID), true, 200)
	again := nextTaskState(t, task, "waiting", next.Seq)
	request(confirm(next.RetryID), true, 409)
	request(fmt.Sprintf(`{"retryId":%q}`, again.RetryID), true, 200)
	end := nextTaskState(t, task, "done", again.Seq)
	if end.Output != "installed" || a.tasks.activeID() != "" {
		t.Fatal("wrong result or slot not released")
	}
	request(key, true, 409)
	req := httptest.NewRequest("GET", "/api/tasks/"+id+"/events", nil)
	w := httptest.NewRecorder()
	a.mux.ServeHTTP(w, req)
	body := w.Body.String()
	if strings.Count(body, "已展开一次") != 1 || strings.Count(body, `"status":"waiting"`) != 3 ||
		strings.Count(body, `"canStopOrca":true`) != 2 || strings.Contains(body, "stopOrcaBackground") ||
		!strings.Contains(body, first.RetryID) || !strings.Contains(body, next.RetryID) || !strings.Contains(body, `"status":"done"`) {
		t.Fatal(body)
	}
}

func TestWaitingTaskCancellationAndTimeout(t *testing.T) {
	q := new(tasks)
	_, err := q.start("install", func(ctx context.Context, p schema.Progress, ask schema.RetryPrompt) (string, error) {
		_, err := ask("等待退出", "", true)
		return "", err
	})
	if err != nil {
		t.Fatal(err)
	}
	job := q.find(q.activeID())
	retry := nextTaskState(t, job, "waiting", 0)
	job.cancel()
	nextTaskState(t, job, "cancelled", retry.Seq)
	if q.activeID() != "" || !errors.Is(job.resume(retry.RetryID, true), errRetryExpired) {
		t.Fatal("cancelled task still live")
	}
	task := &task{changed: make(chan struct{})}
	_, err = task.waitForRetry(context.Background(), "等待退出", "", false, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "超时") || task.retry != nil {
		t.Fatalf("unexpected wait result %v", err)
	}
}

func TestCancellationStopsAtCommit(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(fmt.Sprintf("early=%v", early), func(t *testing.T) {
			a, err := New(Config{Dir: t.TempDir(), Kind: schema.Offline})
			if err != nil {
				t.Fatal(err)
			}
			resume := make(chan struct{})
			defer close(resume)
			result, err := a.Start("install", func(ctx context.Context, p schema.Progress) (string, error) {
				if early {
					p(67, "准备更新", "")
					<-resume
				}
				if err := schema.BeginCommit(ctx); err != nil {
					return "", err
				}
				p(68, "开始更新", "")
				<-resume
				return "", errors.New("安装程序返回错误")
			})
			if err != nil {
				t.Fatal(err)
			}
			id := result.(map[string]string)["taskId"]
			task := a.tasks.find(id)
			phase := nextTaskState(t, task, "running", 1)
			if phase.Committing == early {
				t.Fatal("wrong cancellation state")
			}
			req := httptest.NewRequest("POST", "/api/tasks/"+id+"/cancel", strings.NewReader("{}"))
			w := httptest.NewRecorder()
			a.mux.ServeHTTP(w, req)
			resume <- struct{}{}
			if early {
				if w.Code != http.StatusOK {
					t.Fatalf("expected early cancel, got %d", w.Code)
				}
				nextTaskState(t, task, "cancelled", phase.Seq)
			} else {
				if w.Code != http.StatusConflict {
					t.Fatalf("accepted late cancellation, got %d", w.Code)
				}
				if end := nextTaskState(t, task, "error", phase.Seq); end.Committing || end.Message != "安装程序返回错误" {
					t.Fatalf("lost real failure: %+v", end)
				}
			}
		})
	}
}
