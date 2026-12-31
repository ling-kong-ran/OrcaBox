// Package server hosts the embedded desktop client on a private loopback
// port. An application links exactly one backend, exposing only its routes.
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"orcabox/internal/extensions"
	"orcabox/internal/localfs"
	"orcabox/internal/overlay"
	"orcabox/internal/schema"
	"orcabox/internal/store"
	"orcabox/internal/sysui"
	"orcabox/recipes"
)

type Bootstrap struct {
	HasTeamDocuments  bool                   `json:"hasTeamDocuments,omitempty"`
	RuleFileNames     []string               `json:"ruleFileNames"`
	GuideDismissed    bool                   `json:"guideDismissed,omitempty"`
	DesktopIssue      string                 `json:"desktopIssue,omitempty"`
	Kind              string                 `json:"appKind"`
	Version           string                 `json:"version"`
	Role              string                 `json:"role"`
	OS                string                 `json:"targetOS"`
	Arch              string                 `json:"targetArch"`
	InstallDir        string                 `json:"defaultInstallDir"`
	OutputDir         string                 `json:"defaultOutputDir"`
	ZipPath           string                 `json:"zipPath"`
	Detected          *schema.State          `json:"detectedState"`
	Registered        *schema.RegisteredOrca `json:"registeredOrca,omitempty"`
	Gateway           string                 `json:"gateway"`
	DefaultAgentIDs   []string               `json:"defaultAgentIds,omitempty"`
	Model             string                 `json:"model,omitempty"`
	Models            []string               `json:"models,omitempty"`
	CatalogReady      bool                   `json:"catalogReady,omitempty"`
	Extras            []schema.Extra         `json:"extras"`
	Admin             *schema.Admin          `json:"admin"`
	TaskID            string                 `json:"taskId"`
	CacheBytes        int64                  `json:"cacheBytes"`
	HasPendingService bool                   `json:"hasPendingService,omitempty"`
	PendingPack       *schema.PendingPack    `json:"pendingPack,omitempty"`
	Warning           string                 `json:"warning"`
}

type Config struct {
	Kind, Version, Dir, Exe string
	Builtin                 *schema.Builtin
}

type App struct {
	Config
	Store                  *store.Store
	Fill                   func(*Bootstrap, store.Settings)
	mux                    *http.ServeMux
	tasks                  tasks
	token, session, cookie string
	windows                windowLifetime
}

func New(c Config) (*App, error) {
	s, err := store.Open(c.Dir, c.Kind == schema.Online)
	if err != nil {
		return nil, err
	}
	a := &App{Config: c, Store: s, mux: http.NewServeMux(), token: localfs.ID() + localfs.ID(), session: localfs.ID() + localfs.ID(), cookie: "orcabox_" + localfs.ID()[:10]}
	a.windows.awaitWindow(time.Now().Add(2 * time.Minute))
	a.routes()
	return a, nil
}

func (a *App) Admin() bool { return a.Builtin == nil }

func (a *App) Options(cfg store.Settings) schema.Builtin {
	if a.Builtin != nil {
		return *a.Builtin
	}
	return a.Store.Selected(cfg, a.Kind)
}

func (a *App) bootstrap(r *http.Request) (any, error) {
	cfg, err := a.Store.Read()
	if err != nil {
		return nil, err
	}
	options := a.Options(cfg)
	b := Bootstrap{Kind: a.Kind, Role: "user", Version: a.Version, OS: runtime.GOOS, Arch: runtime.GOARCH, OutputDir: cfg.OutputDir, Gateway: options.Gateway, Extras: cfg.Extras, TaskID: a.tasks.activeID()}
	b.RuleFileNames = recipes.InstructionNames()
	if a.Kind == schema.Online {
		b.DefaultAgentIDs = options.DefaultAgentIDs
	} else {
		// Reveal the overwrite policy without exposing a private preset.
		hasDocument := func(e schema.Extra) bool { return schema.DocumentKind(e.Kind) }
		b.HasTeamDocuments = slices.ContainsFunc(options.Extras, hasDocument) || slices.ContainsFunc(cfg.Extras, hasDocument)
	}
	b.GuideDismissed = cfg.GuideDismissed
	if a.Admin() {
		b.Role = "admin"
		b.Admin = &cfg.Admin
	}
	if b.OutputDir == "" {
		home, _ := os.UserHomeDir()
		b.OutputDir = filepath.Join(home, "Downloads", "OrcaBox")
	}
	if a.Fill != nil {
		a.Fill(&b, cfg)
	}
	return b, nil
}

type Handle func(*http.Request) (any, error)

func (a *App) API(pattern string, handle Handle) {
	a.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		data, err := handle(r)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, errBusy) || errors.Is(err, errRetryExpired) || errors.Is(err, errCommitting) {
				code = http.StatusConflict
			}
			fail(w, code, err.Error())
			return
		}
		if data == nil {
			data = struct{}{}
		}
		respond(w, 200, data)
	})
}

func (a *App) Write(pattern string, handle Handle) {
	a.API(pattern, func(r *http.Request) (any, error) {
		if !a.tasks.writer.TryLock() {
			return nil, errBusy
		}
		defer a.tasks.writer.Unlock()
		return handle(r)
	})
}

func (a *App) Start(kind string, fn func(context.Context, schema.Progress) (string, error)) (any, error) {
	return a.tasks.start(kind, func(ctx context.Context, p schema.Progress, _ schema.RetryPrompt) (string, error) {
		return fn(ctx, p)
	})
}

func (a *App) StartWithRetry(kind string, fn func(context.Context, schema.Progress, schema.RetryPrompt) (string, error)) (any, error) {
	return a.tasks.start(kind, fn)
}

func Decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return decodeOne(dec, dst)
}

// DecodeKnownFields reads one JSON value and ignores fields not declared by dst.
func DecodeKnownFields(r *http.Request, dst any) error {
	return decodeOne(json.NewDecoder(r.Body), dst)
}

func decodeOne(dec *json.Decoder, dst any) error {
	if err := dec.Decode(dst); err != nil {
		return errors.New("请求内容不正确，请检查输入后重试")
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("请求包含多余内容")
	}
	return nil
}
func respond(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(data)
}
func fail(w http.ResponseWriter, code int, msg string) {
	respond(w, code, map[string]string{"error": msg})
}

func (a *App) Handler(host string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if r.Host != host {
			fail(w, 403, "仅允许本机访问")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			origin := r.Header.Get("Origin")
			site := r.Header.Get("Sec-Fetch-Site")
			if (origin != "" && origin != "http://"+host) || (site != "" && site != "same-origin" && site != "none") {
				fail(w, 403, "拒绝跨站请求")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			if r.URL.Path == "/api/session" && r.Method == http.MethodPost {
				var login struct {
					Token string `json:"token"`
				}
				if Decode(r, &login) != nil || subtle.ConstantTimeCompare([]byte(login.Token), []byte(a.token)) != 1 {
					fail(w, 403, "启动链接已失效，请重新打开应用")
					return
				}
				http.SetCookie(w, &http.Cookie{Name: a.cookie, Value: a.session, Path: "/api/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				a.windows.awaitWindow(time.Now().Add(reconnectDelay))
				respond(w, 200, struct{}{})
				return
			}
			c, err := r.Cookie(a.cookie)
			if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(a.session)) != 1 {
				fail(w, 401, "请从本机应用打开此页面")
				return
			}
			if !a.Admin() && (r.URL.Path == "/api/builtins" || r.URL.Path == "/api/presets" || r.URL.Path == "/api/distribute" || r.URL.Path == "/api/catalog/recipe") {
				fail(w, 403, "分发版无法修改团队方案")
				return
			}
		}
		a.mux.ServeHTTP(w, r)
	})
}

func (a *App) routes() {
	for _, path := range []string{"/{$}", "/styles/", "/js/", "/icon.svg"} {
		a.mux.HandleFunc("GET "+path, serveAsset)
	}
	a.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "此应用不支持该操作") })
	a.API("GET /api/bootstrap", a.bootstrap)
	// A local preference only. It never becomes part of an admin preset.
	a.API("POST /api/guide/dismiss", func(r *http.Request) (any, error) {
		if err := Decode(r, &struct{}{}); err != nil {
			return nil, err
		}
		return nil, a.Store.Update(func(cfg *store.Settings) error {
			cfg.GuideDismissed = true
			return nil
		})
	})
	a.windowRoutes()
	a.mux.HandleFunc("GET /api/tasks/{id}/events", a.tasks.events)
	a.API("POST /api/tasks/{id}/retry", func(r *http.Request) (any, error) {
		var req struct {
			RetryID            string `json:"retryId"`
			StopOrcaBackground bool   `json:"stopOrcaBackground,omitempty"`
		}
		if err := Decode(r, &req); err != nil {
			return nil, err
		}
		t := a.tasks.find(r.PathValue("id"))
		if t == nil {
			return nil, errors.New("找不到该任务")
		}
		return nil, t.resume(req.RetryID, req.StopOrcaBackground)
	})
	a.API("POST /api/tasks/{id}/cancel", func(r *http.Request) (any, error) {
		t := a.tasks.find(r.PathValue("id"))
		if t == nil {
			return nil, errors.New("找不到该任务")
		}
		return nil, t.requestCancel()
	})
	a.pickerRoutes()
	a.API("POST /api/system/open-folder", func(r *http.Request) (any, error) {
		var req struct {
			Path string `json:"path"`
		}
		if err := Decode(r, &req); err != nil {
			return nil, err
		}
		return nil, sysui.OpenFolder(req.Path)
	})
	a.API("POST /api/extension-document", func(r *http.Request) (any, error) {
		var input struct{ Kind, Filename, Content string }
		if err := Decode(r, &input); err != nil {
			return nil, err
		}
		return extensions.ImportDocument(input.Kind, input.Filename, input.Content)
	})
	a.extensions("user-extras", false)
	if !a.Admin() {
		return
	}
	a.extensions("builtins", true)
	a.API("GET /api/presets", func(r *http.Request) (any, error) { x, err := a.Store.Read(); return x.Admin, err })
	a.Write("PUT /api/presets", func(r *http.Request) (any, error) {
		var body struct {
			ActiveID string          `json:"activeId"`
			Presets  []schema.Preset `json:"presets"`
		}
		if err := Decode(r, &body); err != nil {
			return nil, err
		}
		var admin schema.Admin
		err := a.Store.Update(func(c *store.Settings) error {
			c.Admin.ActiveID = body.ActiveID
			c.Admin.Presets = body.Presets
			admin = c.Admin
			return nil
		})
		return admin, err
	})
	a.Write("POST /api/distribute", func(r *http.Request) (any, error) {
		var req struct {
			OutputDir string `json:"outputDir"`
		}
		if err := Decode(r, &req); err != nil {
			return nil, err
		}
		cfg, err := a.Store.Read()
		if err != nil {
			return nil, err
		}
		out, err := overlay.Export(a.Exe, req.OutputDir, a.Options(cfg))
		if err != nil {
			return nil, fmt.Errorf("生成分发版失败：%w", err)
		}
		return map[string]string{"outputPath": out}, nil
	})
}

func (a *App) extensions(path string, builtin bool) {
	a.API("GET /api/"+path, func(r *http.Request) (any, error) {
		text, err := a.Store.Document(r.URL.Query().Get("id"), builtin)
		if err != nil {
			return nil, err
		}
		return map[string]string{"content": text}, nil
	})
	save := func(r *http.Request) (any, error) {
		var x struct {
			schema.Extra
			Content string `json:"content"`
		}
		if err := Decode(r, &x); err != nil {
			return nil, err
		}
		if err := a.Store.SaveExtra(x.Extra, builtin, x.Content, r.Method == http.MethodPut); err != nil {
			return nil, err
		}
		return a.bootstrap(r)
	}
	a.Write("POST /api/"+path, save)
	a.Write("PUT /api/"+path, save)
	a.Write("DELETE /api/"+path, func(r *http.Request) (any, error) {
		var x struct {
			ID string `json:"id"`
		}
		if err := Decode(r, &x); err != nil {
			return nil, err
		}
		if err := a.Store.Delete(x.ID, builtin); err != nil {
			return nil, err
		}
		return a.bootstrap(r)
	})
}
