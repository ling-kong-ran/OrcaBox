package packer

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Bound independent transfers, including the connection pool. Retain
// any caller-supplied transport (e.g. a test mirror or an enterprise proxy).
func concurrentClient(client *http.Client, limit int) (*http.Client, func()) {
	base, ok := http.DefaultTransport.(*http.Transport)
	if client.Transport != nil || !ok {
		return client, func() {}
	}
	t := base.Clone()
	t.ForceAttemptHTTP2 = false
	t.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	if t.TLSClientConfig != nil {
		t.TLSClientConfig.NextProtos = []string{"http/1.1"}
	}
	t.MaxIdleConnsPerHost = limit
	t.MaxConnsPerHost = limit
	t.ResponseHeaderTimeout = 20 * time.Second
	c := *client
	c.Transport = t
	return &c, t.CloseIdleConnections
}

const (
	rangeWorkers       = 4
	rangeBytes   int64 = 2 << 20
)

// Opening more connections only pays off for a substantial remaining wait.
// Measure the active response, excluding the prefix from earlier attempts.
func slowDownload(elapsed time.Duration, received, remaining int64) bool {
	return elapsed >= 4*time.Second && remaining >= rangeWorkers*rangeBytes &&
		float64(received)/elapsed.Seconds() < float64(remaining)/45
}

// A server or proxy may ignore a bounded Range, or supply a different
// representation. Accept only the precise requested slice of the known file.
func openRange(ctx context.Context, client *http.Client, raw string, start, end, total int64) io.ReadCloser {
	req, err := assetRequest(ctx, raw, start)
	if err != nil {
		return nil
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end-1))
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	enc := resp.Header.Get("Content-Encoding")
	bound, length, ok := rangeBounds(resp, start)
	if resp.StatusCode != http.StatusPartialContent || !ok || bound != end || length != total ||
		(enc != "" && !strings.EqualFold(enc, "identity")) {
		resp.Body.Close()
		return nil
	}
	return resp.Body
}

// Keep the original connection usable until the first partial response
// passes validation. Then prefetch a bounded window in memory. Only the
// caller writes the next contiguous block, so even a crash leaves an ordinary
// resumable prefix. A rejected or short range falls back to one connection.
func (b *builder) readRanges(ctx context.Context, t *transfer, raw string, total int64, primary io.Closer, idle *time.Timer) (handled bool, err error) {
	pool, closePool := concurrentClient(b.client, rangeWorkers)
	defer closePool()
	client := *pool
	if client.Timeout == 0 || client.Timeout > 45*time.Second {
		client.Timeout = 45 * time.Second
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	next := t.size
	first := openRange(ctx, &client, raw, next, min(total, next+rangeBytes), total)
	if first == nil {
		return false, nil
	}
	primary.Close()
	b.log(fmt.Sprintf("%s 传输较慢，正在并行下载剩余部分（最多 %d 段）", t.name, rangeWorkers))
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var queue []<-chan []byte
	for t.size < total {
		for len(queue) < rangeWorkers && next < total {
			start, end := next, min(total, next+rangeBytes)
			next = end
			result := make(chan []byte, 1)
			queue = append(queue, result)
			wg.Add(1)
			go func(body io.ReadCloser) {
				defer wg.Done()
				defer close(result)
				if body == nil {
					body = openRange(ctx, &client, raw, start, end, total)
				}
				if body == nil {
					return
				}
				defer body.Close()
				data := make([]byte, end-start)
				if _, err := io.ReadFull(body, data); err != nil {
					return
				}
				var extra [1]byte
				if n, err := body.Read(extra[:]); n == 0 && err == io.EOF {
					result <- data
				}
			}(first)
			first = nil
		}
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case <-tick.C:
			b.transferProgress(t, total)
		case data := <-queue[0]:
			if len(data) == 0 {
				b.log("分段下载未完成，将从已保存的位置继续下载 " + t.name)
				return true, nil
			}
			if err := ctx.Err(); err != nil {
				return true, err
			}
			if err := t.appendBytes(data); err != nil {
				return true, err
			}
			idle.Reset(90 * time.Second)
			queue = queue[1:]
			b.transferProgress(t, total)
		}
	}
	return true, nil
}
