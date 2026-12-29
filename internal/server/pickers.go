package server

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
	"orcabox/internal/sysui"
)

// Aborting fetch can leave the loopback connection open. Cancel the exact
// outstanding native dialog even if the browser reuses that connection.
type pickerSession struct {
	mu     sync.Mutex
	active string
	cancel context.CancelFunc
	early  map[string]time.Time
}

func (p *pickerSession) begin(parent context.Context, id string) (context.Context, func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ctx, cancel := context.WithCancel(parent)
	if until, ok := p.early[id]; ok && time.Now().Before(until) {
		delete(p.early, id)
		cancel()
		return ctx, func() {}
	}
	if p.cancel != nil {
		p.cancel()
	}
	p.active, p.cancel = id, cancel
	return ctx, func() {
		cancel()
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.active == id {
			p.active, p.cancel = "", nil
		}
	}
}

func (p *pickerSession) stop(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active == id && p.cancel != nil {
		p.cancel()
		return
	}
	// The request and its cancellation may take different connections.
	// Remember an early cancellation only briefly, with a bounded size.
	now := time.Now()
	for key, until := range p.early {
		if !now.Before(until) {
			delete(p.early, key)
		}
	}
	if p.early == nil {
		p.early = map[string]time.Time{}
	}
	if len(p.early) < 64 {
		p.early[id] = now.Add(20 * time.Second)
	}
}

func pickerID(r *http.Request, required bool) (string, error) {
	var v struct {
		ID string `json:"requestId"`
	}
	if r.ContentLength != 0 {
		if err := Decode(r, &v); err != nil {
			return "", err
		}
	}
	if v.ID == "" && !required {
		return localfs.ID(), nil
	}
	if _, err := hex.DecodeString(v.ID); len(v.ID) != 32 || err != nil {
		return "", errors.New("文件选择请求无效")
	}
	return v.ID, nil
}

func (a *App) pickerRoutes() {
	var picker pickerSession
	a.API("POST /api/system/cancel-pick", func(r *http.Request) (any, error) {
		id, err := pickerID(r, true)
		if err == nil {
			picker.stop(id)
		}
		return nil, err
	})
	for _, kind := range []string{"folder", "zip"} {
		if kind == "zip" && a.Kind == schema.Online {
			continue
		}
		a.API("POST /api/system/pick-"+kind, func(r *http.Request) (any, error) {
			id, err := pickerID(r, false)
			if err != nil {
				return nil, err
			}
			ctx, done := picker.begin(r.Context(), id)
			defer done()
			path, err := sysui.Pick(ctx, kind == "folder")
			if ctx.Err() != nil {
				path, err = "", nil
			}
			return map[string]string{"path": path}, err
		})
	}
}
