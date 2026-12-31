// Package catalog merges Orca's public support table with local recipes.
// Cached data contains presentation metadata only. Executable sources come
// from the embedded recipes, explicit overrides, or a validated npm name.
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
	"orcabox/internal/store"
	"orcabox/recipes"
)

const ttl = 24 * time.Hour
const baseURL = "https://orca.dev/docs/agents/"

type Snapshot struct {
	Agents   []schema.Recipe `json:"agents"`
	SyncedAt string          `json:"syncedAt"`
	Warning  string          `json:"warning"`
}

type item struct {
	ID   string
	Name string
	Chat bool
	NPM  string
}
type cache struct {
	At    time.Time
	Items []item
}
type Catalog struct {
	path        string
	base        string
	builtins    []schema.Recipe
	supported   func(schema.Recipe) bool
	syncMu      sync.Mutex
	mu          sync.RWMutex
	cache       cache
	warning     string
	feed        feedCache
	feedWarning string
}

func New(dir string, supported func(schema.Recipe) bool) (*Catalog, error) {
	c := &Catalog{path: filepath.Join(dir, "catalog.json"), base: baseURL, supported: supported}
	if err := json.Unmarshal(recipes.Agents, &c.builtins); err != nil {
		return nil, err
	}
	if data, err := os.ReadFile(c.path); err == nil {
		var old cache
		if json.Unmarshal(data, &old) == nil && len(old.Items) > 0 && !old.At.After(time.Now()) {
			c.cache = old
		}
	}
	return c, nil
}

func (c *Catalog) Sync(ctx context.Context, force bool) {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	feedDone := make(chan struct{})
	go func() { defer close(feedDone); c.syncFeed(ctx, force) }()
	defer func() { <-feedDone }()
	c.mu.RLock()
	fresh := time.Since(c.cache.At) < ttl
	c.mu.RUnlock()
	if !force && fresh {
		return
	}
	lookup, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	type response struct {
		text string
		err  error
	}
	fetch := func(page string) <-chan response {
		ch := make(chan response, 1)
		go func() { body, err := get(lookup, c.base+page); ch <- response{body, err} }()
		return ch
	}
	a, b := fetch("supported.md"), fetch("native-chat.md")
	agents, chat := <-a, <-b
	items := parse(agents.text, chat.text)
	c.mu.Lock()
	defer c.mu.Unlock()
	if agents.err != nil || len(items) < 6 {
		c.warning = "暂时无法同步官网，正在使用本地助手目录"
		return
	}
	next := cache{At: time.Now().UTC(), Items: items}
	c.warning = ""
	if chat.err != nil {
		c.warning = "已同步助手目录，部分对话能力标记来自本地配方"
	}
	if err := localfs.AtomicJSON(c.path, next); err != nil {
		c.warning = "已同步目录，但无法保存本地缓存"
	}
	c.cache = next
}

func get(ctx context.Context, addr string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "text/markdown")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	return string(b), err
}

var (
	slug    = regexp.MustCompile("[^a-z0-9]+")
	npm     = regexp.MustCompile("(?i)\\bnpm\\s+(?:install|i)\\s+(?:-g|--global)\\s+((?:@[a-z0-9._-]+/)?[a-z0-9._-]+)")
	bold    = regexp.MustCompile("\\*\\*([^*]+)\\*\\*")
	retired = regexp.MustCompile(`(?i)\b(deprecated|discontinued|end[- ]of[- ]life|no longer (maintained|supported))\b`)
)

func slugID(name string) string {
	return strings.Trim(slug.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// Resolve both the display names and launch identifiers from the embedded
// catalog. A remote table cannot change which built-in recipe is selected.
var aliases = sync.OnceValue(func() map[string]string {
	var entries []struct {
		ID, Name, OrcaID string
		Aliases          []string
	}
	if json.Unmarshal(recipes.Agents, &entries) != nil {
		return nil
	}
	names := map[string]string{}
	for _, e := range entries {
		for _, name := range append([]string{e.ID, e.Name, e.OrcaID}, e.Aliases...) {
			if id := slugID(name); id != "" {
				names[id] = e.ID
			}
		}
	}
	return names
})

func normalize(name string) string {
	id := slugID(name)
	if a, ok := aliases()[id]; ok {
		return a
	}
	return id
}

func parse(md, native string) []item {
	chats := map[string]bool{}
	for _, line := range strings.Split(native, "\n") {
		if !strings.Contains(strings.ToLower(line), "structured chat covers") {
			continue
		}
		for _, v := range bold.FindAllStringSubmatch(line, -1) {
			chats[normalize(v[1])] = true
		}
	}
	var out []item
	seen := map[string]bool{}
	inTable := false
	for _, line := range strings.Split(md, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			inTable = false
			continue
		}
		cols := strings.Split(strings.Trim(line, "|"), "|")
		if len(cols) < 2 {
			continue
		}
		name := strings.Trim(strings.TrimSpace(cols[0]), "*` ")
		if strings.EqualFold(name, "agent") {
			inTable = true
			continue
		}
		if !inTable {
			continue
		}
		if strings.HasPrefix(name, "[") {
			if j := strings.Index(name, "]"); j > 1 {
				name = name[1:j]
			}
		}
		id := normalize(name)
		if seen[id] || !store.ValidID(id) || len(name) > 128 || retired.MatchString(cols[1]) {
			continue
		}
		seen[id] = true
		notes := strings.ToLower(cols[1])
		row := item{ID: id, Name: name, Chat: chats[id] || strings.Contains(notes, "structured chat") || strings.Contains(notes, "chat ui")}
		if v := npm.FindStringSubmatch(notes); len(v) > 1 && store.ValidNPM(v[1]) {
			row.NPM = v[1]
		}
		out = append(out, row)
	}
	return out
}

func ValidateOverride(o schema.Override) error {
	if !store.ValidID(o.ID) || !store.ValidNPM(o.Package) || !store.ValidID(o.Command) {
		return errors.New("请检查助手标识、npm 包名和启动命令，命令中不能包含参数")
	}
	return nil
}

func (c *Catalog) Snapshot(overrides []schema.Override) Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	snap := Snapshot{Warning: strings.TrimSpace(c.warning + " " + c.feedWarning), Agents: slices.Clone(c.builtins)}
	overrides = slices.Concat(c.feed.Rules, overrides)
	if !c.cache.At.IsZero() {
		snap.SyncedAt = c.cache.At.Format(time.RFC3339)
	}
	for _, x := range c.cache.Items {
		if !store.ValidID(x.ID) {
			continue
		}
		idx := slices.IndexFunc(snap.Agents, func(a schema.Recipe) bool { return a.ID == x.ID })
		if idx >= 0 {
			snap.Agents[idx].Chat = snap.Agents[idx].Chat || x.Chat
			continue
		}
		r := schema.Recipe{ID: x.ID, Name: x.Name, Chat: x.Chat}
		if store.ValidNPM(x.NPM) {
			r.Carrier = "npm_bundle"
			r.Package = x.NPM
			r.Command = x.ID
		}
		snap.Agents = append(snap.Agents, r)
	}
	for i, r := range snap.Agents {
		for _, o := range overrides {
			if o.ID == r.ID && ValidateOverride(o) == nil {
				r.Carrier = "npm_bundle"
				r.Package = o.Package
				r.Command = o.Command
				r.URL = ""
				r.Platforms = nil
			}
		}
		r.Available = c.supported(r)
		if !r.Available {
			r.Reason = "暂缺离线配方"
		}
		snap.Agents[i] = r
	}
	return snap
}
