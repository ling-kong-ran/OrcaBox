package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

// A recipe feed is opt-in and separate from the public support table.
// It can supply npm coordinates for catalog IDs only, never script text,
// shell arguments, alternate registries or executable download locations.
type feedCache struct {
	Source string
	At     time.Time
	Rules  []schema.Override
}

func feedRules(data []byte) ([]schema.Override, error) {
	var recipes []schema.Recipe
	if err := json.Unmarshal(data, &recipes); err != nil || len(recipes) == 0 || len(recipes) > 512 {
		return nil, errors.New("配方列表格式无效")
	}
	seen := map[string]bool{}
	var rules []schema.Override
	for _, r := range recipes {
		if r.Carrier != "npm_bundle" {
			continue
		}
		o := schema.Override{ID: r.ID, Package: r.Package, Command: r.Command}
		if err := ValidateOverride(o); err != nil || seen[o.ID] || r.URL != "" {
			return nil, errors.New("请检查远端 npm 配方")
		}
		seen[o.ID] = true
		rules = append(rules, o)
	}
	if len(rules) == 0 {
		return nil, errors.New("没有可使用的远端 npm 配方")
	}
	return rules, nil
}

// SetFeed is called during startup, before the first Sync.
func (c *Catalog) SetFeed(addr string) error {
	if addr == "" {
		return nil
	}
	u, err := url.Parse(addr)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return errors.New("请为配方提供不含凭证和查询参数的 HTTPS 地址")
	}
	c.feed.Source = addr
	if b, err := os.ReadFile(c.feedPath()); err == nil {
		var old feedCache
		if json.Unmarshal(b, &old) == nil && old.Source == addr && !old.At.After(time.Now()) {
			c.feed = old
		}
	}
	return nil
}

func (c *Catalog) feedPath() string { return filepath.Join(filepath.Dir(c.path), "recipe-feed.json") }

func (c *Catalog) syncFeed(ctx context.Context, force bool) {
	c.mu.RLock()
	addr, at := c.feed.Source, c.feed.At
	c.mu.RUnlock()
	if addr == "" || (!force && time.Since(at) < ttl) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	u, _ := url.Parse(addr)
	client := http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Host, u.Host) || req.URL.User != nil || len(via) > 3 {
			return errors.New("配方地址重定向无效")
		}
		return nil
	}}
	rules, err := readFeed(ctx, &client, addr)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.feedWarning = "无法更新团队配方，已保留原有配方"
		return
	}
	c.feed = feedCache{Source: addr, At: time.Now().UTC(), Rules: rules}
	c.feedWarning = ""
	if localfs.AtomicJSON(c.feedPath(), c.feed) != nil {
		c.feedWarning = "无法保存团队配方缓存"
	}
}

func readFeed(ctx context.Context, client *http.Client, addr string) ([]schema.Override, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", addr, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("无法读取团队配方")
	}
	const max = 1 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil || len(b) > max {
		return nil, errors.New("配方文件无效或过大")
	}
	return feedRules(b)
}
