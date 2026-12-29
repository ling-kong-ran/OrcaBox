package packer

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type ghAsset struct {
	Name   string
	URL    string `json:"browser_download_url"`
	Digest string
}

type ghRelease struct {
	Tag    string `json:"tag_name"`
	Assets []ghAsset
}

func (b *builder) request(ctx context.Context, raw string) (*http.Response, error) {
	return b.requestAt(ctx, raw, -1)
}

func assetRequest(ctx context.Context, raw string, offset int64) (*http.Request, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return nil, fmt.Errorf("资源下载地址无效")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "OrcaBox/1.0")
	// Byte offsets must use the same representation on every attempt.
	if offset >= 0 {
		req.Header.Set("Accept-Encoding", "identity")
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	return req, nil
}

func (b *builder) requestAt(ctx context.Context, raw string, offset int64) (*http.Response, error) {
	req, err := assetRequest(ctx, raw, offset)
	if err != nil {
		return nil, err
	}
	u := req.URL
	var problem error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 450 * time.Millisecond):
			}
		}
		resp, err := b.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Redirect URLs may contain signed query strings. Never log them.
			if e, ok := err.(*url.Error); ok {
				err = e.Err
			}
			problem = fmt.Errorf("访问 %s 失败：%w", u.Hostname(), err)
			continue
		}
		if resp.StatusCode == http.StatusOK || (offset > 0 && (resp.StatusCode == http.StatusPartialContent || resp.StatusCode == http.StatusRequestedRangeNotSatisfiable)) {
			return resp, nil
		}
		resp.Body.Close()
		problem = fmt.Errorf("%s 返回 %s", u.Hostname(), resp.Status)
		if resp.StatusCode < 500 && resp.StatusCode != 429 {
			break
		}
	}
	return nil, problem
}

func (b *builder) metadata(raw string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(b.ctx, 40*time.Second)
	defer cancel()
	resp, err := b.request(ctx, raw)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	const max = 16 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if len(data) > max {
		return nil, fmt.Errorf("下载的版本清单过大")
	}
	return data, nil
}

func (b *builder) json(raw string, v any) error {
	data, err := b.metadata(raw)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("版本清单格式无效：%w", err)
	}
	return nil
}

func (b *builder) release(repo string) (ghRelease, error) {
	if r, ok := b.releases[repo]; ok {
		return r, nil
	}
	var rel ghRelease
	if err := b.json("https://api.github.com/repos/"+repo+"/releases/latest", &rel); err != nil {
		return rel, err
	}
	if !releaseTag.MatchString(rel.Tag) {
		return rel, fmt.Errorf("%s 的版本号无效", repo)
	}
	b.releases[repo] = rel
	return rel, nil
}

func (b *builder) github(repo string, match func(string) bool) (ghAsset, string, error) {
	rel, err := b.release(repo)
	if err != nil {
		return ghAsset{}, "", err
	}
	for _, a := range rel.Assets {
		if !match(a.Name) {
			continue
		}
		if !strings.HasPrefix(a.URL, "https://github.com/"+repo+"/releases/download/"+rel.Tag+"/") || !strings.HasPrefix(a.Digest, "sha256:") {
			return ghAsset{}, "", fmt.Errorf("%s 缺少有效的官方校验信息", a.Name)
		}
		return a, strings.TrimPrefix(rel.Tag, "v"), nil
	}
	return ghAsset{}, "", fmt.Errorf("%s 尚未提供该平台的离线文件", repo)
}

func exact(name string) func(string) bool {
	return func(s string) bool { return s == name }
}

func digestFor(expected string) (hash.Hash, string, error) {
	s := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(expected)), "sha256:")
	var h hash.Hash
	switch {
	case len(s) == 64:
		h = sha256.New()
	case strings.HasPrefix(s, "sha512:") && len(s) == 135:
		h = sha512.New()
		s = strings.TrimPrefix(s, "sha512:")
	default:
		return nil, "", fmt.Errorf("官方文件校验码无效")
	}
	if _, err := hex.DecodeString(s); err != nil {
		return nil, "", fmt.Errorf("官方文件校验码无效")
	}
	return h, s, nil
}

func (b *builder) validCache(f string, h hash.Hash, want string) bool {
	stat, err := os.Lstat(f)
	if err != nil || !stat.Mode().IsRegular() {
		return false
	}
	r, err := os.Open(f)
	if err != nil {
		return false
	}
	defer r.Close()
	_, err = io.Copy(h, checkedReader{b.ctx, r})
	return err == nil && hex.EncodeToString(h.Sum(nil)) == want
}
