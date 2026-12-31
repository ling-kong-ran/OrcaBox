package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"orcabox/internal/schema"
)

func TestLoopback(t *testing.T) {
	a, err := New(Config{Dir: t.TempDir(), Kind: schema.Offline, Builtin: &schema.Builtin{Role: "user"}})
	if err != nil {
		t.Fatal(err)
	}
	const host = "127.0.0.1:9000"
	handler := a.Handler(host)
	var cookie *http.Cookie
	call := func(method, path, body, origin string, code int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%s %s: expected %d, got %d %s", method, path, code, w.Code, w.Body.String())
		}
		return w
	}
	call("GET", "/", "", "", 200)
	call("GET", "/api/bootstrap", "", "", 401)
	call("POST", "/api/session", "{}", "", 403)
	login := call("POST", "/api/session", fmt.Sprintf("{\"token\":%q}", a.token), "", 200)
	cookie = login.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie not protected")
	}
	call("GET", "/api/bootstrap", "", "https://elsewhere.invalid", 403)
	call("GET", "/api/bootstrap", "", "", 200)
	call("POST", "/api/guide/dismiss", `{"apiKey":"unwanted"}`, "", 400)
	call("POST", "/api/guide/dismiss", "{}", "https://elsewhere.invalid", 403)
	if strings.Contains(call("GET", "/api/bootstrap", "", "", 200).Body.String(), "guideDismissed") {
		t.Fatal("bad request changed guide preference")
	}
	call("POST", "/api/guide/dismiss", "{}", "", 200)
	reopened, err := New(a.Config)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := reopened.Store.Read()
	if err != nil || !settings.GuideDismissed || !strings.Contains(call("GET", "/api/bootstrap", "", "", 200).Body.String(), `"guideDismissed":true`) {
		t.Fatal("guide skip did not survive reopening the distributed installer")
	}
	call("POST", "/api/system/cancel-pick", "{}", "", 400)
	const picker = `{"requestId":"00000000000000000000000000000001"}`
	call("POST", "/api/system/cancel-pick", picker, "", 200)
	if got := call("POST", "/api/system/pick-zip", picker, "", 200); !strings.Contains(got.Body.String(), `"path":""`) {
		t.Fatal("early cancellation was not respected")
	}
	call("POST", "/api/distribute", "{}", "", 403)
	call("GET", "/api/presets", "", "", 403)
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		call(method, "/api/builtins?id=role-auditor", "{}", "", 403)
	}
	call("POST", "/api/extension-document", `{"kind":"rule","filename":"AGENTS.md","content":"policy"}`, "", 200)
	call("POST", "/api/user-extras", `{"kind":"role","name":"复核","source":"local","alias":"auditor","content":"first"}`, "", 200)
	call("PUT", "/api/user-extras", `{"id":"role-auditor","kind":"role","name":"审查","source":"local","alias":"auditor","content":"new instructions"}`, "", 200)
	if got := call("GET", "/api/user-extras?id=role-auditor", "", "", 200); !strings.Contains(got.Body.String(), "new instructions") {
		t.Fatal("editor cannot read own document")
	}
	call("DELETE", "/api/user-extras", `{"id":"role-auditor"}`, "", 200)
	call("POST", "/api/user-extras", "{\"name\":\"wiki\",\"source\":\"http\",\"target\":\"https://example.org/mcp\",\"kind\":\"mcp\"}", "", 200)
	call("POST", "/api/app/bye", "", "", 200)
	req := httptest.NewRequest("GET", "http://rebound.test/api/bootstrap", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("unexpected host accepted")
	}
}

func TestTargetedPickerCancellation(t *testing.T) {
	var p pickerSession
	ctx, done := p.begin(context.Background(), "first")
	next, finish := p.begin(context.Background(), "second")
	defer finish()
	if ctx.Err() == nil {
		t.Fatal("new dialog did not cancel old picker")
	}
	done()
	p.stop("first")
	if next.Err() != nil {
		t.Fatal("late cancel closed the new picker")
	}
	p.stop("second")
	if next.Err() == nil {
		t.Fatal("cancel did not close the matching picker")
	}
}

func TestTaskExclusionCancelAndReplay(t *testing.T) {
	a, err := New(Config{Dir: t.TempDir(), Kind: schema.Online})
	if err != nil {
		t.Fatal(err)
	}
	fn := func(ctx context.Context, p schema.Progress) (string, error) {
		p(52, "准备", "示例")
		<-ctx.Done()
		return "", ctx.Err()
	}
	_, err = a.Start("pack", fn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Start("pack", fn); err != errBusy {
		t.Fatal("concurrent tasks allowed")
	}
	id := a.tasks.activeID()
	task := a.tasks.find(id)
	task.cancel()
	stream := func(offset string) string {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/tasks/"+id+"/events", nil)
		r.Header.Set("Last-Event-ID", offset)
		a.mux.ServeHTTP(w, r)
		return w.Body.String()
	}
	if body := stream(""); !strings.Contains(body, "示例") || !strings.Contains(body, "cancelled") {
		t.Fatal(body)
	}
	if body := stream("2"); strings.Contains(body, "示例") || !strings.Contains(body, "cancelled") {
		t.Fatal(body)
	}
	if a.tasks.activeID() != "" {
		t.Fatal("cancel did not free task slot")
	}
}

func TestTeamDocumentNoticeForBuiltin(t *testing.T) {
	for _, kind := range []string{"rule", "role", "command", "skill", "plugin", "mcp"} {
		a, err := New(Config{Dir: t.TempDir(), Kind: schema.Offline, Builtin: &schema.Builtin{
			Role: "user", Extras: []schema.Extra{{Kind: kind, Target: "private preset"}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := a.bootstrap(httptest.NewRequest("GET", "/", nil))
		if err != nil {
			t.Fatal(err)
		}
		b := reply.(Bootstrap)
		if b.HasTeamDocuments != schema.DocumentKind(kind) || len(b.RuleFileNames) < 5 || b.Admin != nil || len(b.Extras) != 0 {
			t.Fatal("wrong disclosure for distributed preset", kind)
		}
	}
}
