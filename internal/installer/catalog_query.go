package installer

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"orcabox/internal/bridge"
	"orcabox/internal/schema"
)

const (
	maxCatalogPages   = 16
	maxCatalogEntries = 8192 // includes duplicates and non-chat endpoints
)

type catalogCursor struct{ param, value string }

// Never expose the URL, proxy address, certificate subject or response
// body in the UI. Different failures have different fixes on an intranet.
func catalogConnectionError(err error) error {
	var cert *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	var dns *net.DNSError
	var network net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return errors.New("已取消获取模型列表")
	case errors.As(err, &host):
		return errors.New("网关证书与服务地址不匹配，请核对内网域名")
	case errors.As(err, &authority):
		return errors.New("本机不信任网关的 HTTPS 证书，请联系管理员检查内网证书链")
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return errors.New("网关证书不在有效期内，请检查电脑时间或联系管理员")
	case errors.As(err, &cert):
		return errors.New("网关 HTTPS 证书验证失败，请联系管理员检查证书")
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout():
		return errors.New("连接网关超时，请检查内网连接和代理设置")
	case errors.As(err, &dns):
		return errors.New("无法解析网关域名，请检查内网 DNS 和服务地址")
	}
	return errors.New("无法连接网关，请检查服务地址、端口和内网代理")
}

type catalogQuery struct {
	apis                                        schema.ModelAPIs
	models                                      []string
	seen                                        map[string]bool
	unsafeIDs                                   bool
	remaining, entries, expected, expectedPages int
}

func queryCatalog(ctx context.Context, endpoint, key string) ([]string, error) {
	return queryCatalogWithAPIs(ctx, endpoint, key, nil)
}

func queryCatalogWithAPIs(ctx context.Context, endpoint, key string, apis schema.ModelAPIs) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	q := catalogQuery{apis: apis, seen: make(map[string]bool), remaining: maxCatalogSize}
	cursor := catalogCursor{}
	requested := make(map[catalogCursor]bool)
	for page := 1; page <= maxCatalogPages; page++ {
		// Always rebuild from the saved endpoint. Even a valid-looking next
		// URL in the response is never a destination for this credential.
		if requested[cursor] {
			return nil, errCatalogIncomplete
		}
		requested[cursor] = true
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, errors.New("模型服务地址无效")
		}
		if cursor.param != "" {
			req.URL.RawQuery = url.Values{cursor.param: {cursor.value}}.Encode()
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return nil, catalogConnectionError(err)
		}
		next, err := q.consume(resp, key)
		if err != nil {
			return nil, err
		}
		if next.param == "" {
			if q.expected > q.entries || q.expectedPages > page {
				return nil, errCatalogIncomplete
			}
			if len(q.models) == 0 && q.unsafeIDs {
				return nil, errCatalogInvalid
			}
			return q.models, nil
		}
		cursor = next
	}
	return nil, errCatalogIncomplete
}

func (q *catalogQuery) consume(resp *http.Response, key string) (catalogCursor, error) {
	defer resp.Body.Close()
	var end catalogCursor
	code := resp.StatusCode
	switch {
	case code == 401 || code == 403:
		return end, fmt.Errorf("网关拒绝了密钥（HTTP %d），请检查密钥和访问权限", code)
	case code == 404 || code == 405:
		return end, fmt.Errorf("网关未提供模型列表（HTTP %d），请检查服务地址和接口前缀", code)
	case code >= 300 && code < 400:
		return end, errors.New("网关返回了重定向，已停止发送密钥，请填写最终服务地址")
	case code < 200 || code >= 300:
		return end, fmt.Errorf("请求模型列表失败（HTTP %d），请检查网关状态", code)
	case code != http.StatusOK || resp.Header.Get("Content-Range") != "":
		return end, errCatalogIncomplete
	}
	if resp.ContentLength > int64(q.remaining) {
		return end, errCatalogLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(q.remaining)+1))
	if err != nil {
		return end, errCatalogIncomplete
	}
	q.remaining -= len(data)
	if q.remaining < 0 {
		return end, errCatalogLarge
	}
	var fields map[string]json.RawMessage
	if !utf8.Valid(data) || json.Unmarshal(data, &fields) != nil {
		return end, errCatalogInvalid
	}
	if string(fields["success"]) == "false" {
		return end, errCatalogInvalid
	}
	switch string(fields["error"]) {
	case "", "null", "false", "0", `""`:
	default:
		return end, errCatalogInvalid
	}
	next, err := q.nextPage(resp.Header, fields, key)
	if err != nil {
		return end, err
	}
	// Decode the array one row at a time. A small body may still contain
	// millions of empty JSON elements that must never be retained.
	rows := json.NewDecoder(bytes.NewReader(fields["data"]))
	if tok, err := rows.Token(); err != nil || tok != json.Delim('[') {
		return end, errCatalogInvalid
	}
	start, previouslySeen, previousModels := q.entries, len(q.seen), len(q.models)
	for rows.More() {
		q.entries++
		if q.entries > maxCatalogEntries {
			return end, errCatalogLarge
		}
		var entry map[string]json.RawMessage
		var id string
		if rows.Decode(&entry) != nil || json.Unmarshal(entry["id"], &id) != nil {
			return end, errCatalogInvalid
		}
		if id == "" || ValidateModel(id) != nil || strings.Contains(id, key) {
			q.unsafeIDs = true
			continue
		}
		if q.seen[id] {
			continue
		}
		if !chatCapable(entry) {
			// Remember non-chat IDs for progress detection only. A later
			// entry with explicit chat capability can still include the ID.
			q.seen[id] = false
			continue
		}
		if len(q.models) == maxCatalogModels {
			return end, errCatalogLarge
		}
		if q.apis != nil {
			bridge.RecordModelAPIs(q.apis, len(q.models), entry)
		}
		q.models = append(q.models, id)
		q.seen[id] = true
	}
	if start == q.entries && (start != 0 || next.param != "") {
		return end, errCatalogIncomplete
	}
	// Reject endpoints that ignore the supplied cursor and return an
	// already-consumed page, even if the server minted a fresh token.
	if start > 0 && len(q.seen) == previouslySeen && len(q.models) == previousModels {
		return end, errCatalogIncomplete
	}
	return next, nil
}

// Only known cursor protocols can continue. Reject incomplete responses
// with unsupported pagination, missing cursors or contradictory metadata.
func (q *catalogQuery) nextPage(header http.Header, fields map[string]json.RawMessage, key string) (catalogCursor, error) {
	var end catalogCursor
	cursor := header.Get("X-Next-Cursor")
	more, done, other := false, false, header.Get("X-Next-Page") != ""
	lastID := ""
	if count, err := strconv.Atoi(header.Get("X-Total-Count")); err == nil {
		q.expected = max(q.expected, count)
	}
	for _, link := range header.Values("Link") {
		lower := strings.ToLower(strings.ReplaceAll(link, " ", ""))
		other = other || strings.Contains(lower, `rel="next`) || strings.Contains(lower, "rel=next")
	}
	var visit func(map[string]json.RawMessage, int) error
	visit = func(meta map[string]json.RawMessage, depth int) error {
		for k, v := range meta {
			switch strings.ReplaceAll(strings.ToLower(k), "_", "") {
			case "hasmore", "hasnext", "hasnextpage":
				switch string(v) {
				case "true", "1", `"true"`, `"1"`:
					more = true
				case "false", "0", `"false"`, `"0"`:
					done = true
				case "null":
				default:
					return errCatalogIncomplete
				}
			case "lastid", "nextcursor":
				var token string
				if json.Unmarshal(v, &token) != nil {
					return errCatalogIncomplete
				}
				if token == "" {
					continue
				}
				dest := &cursor
				if strings.EqualFold(strings.ReplaceAll(k, "_", ""), "lastid") {
					dest = &lastID
				}
				if *dest != "" && *dest != token {
					return errCatalogIncomplete
				}
				*dest = token
			case "next", "nextpage", "nexturl", "nextpagetoken", "nextpageurl", "continuationtoken", "istruncated", "truncated":
				switch string(v) {
				case "null", "false", "0", `""`, `"false"`, `"0"`:
				default:
					if strings.HasSuffix(strings.ToLower(k), "truncated") {
						return errCatalogIncomplete
					}
					other = true
				}
			case "total", "totalcount", "totalitems", "totalmodels", "totalpages", "pagecount":
				if n, err := strconv.Atoi(strings.Trim(string(v), `"`)); err == nil {
					if strings.Contains(strings.ToLower(k), "page") {
						q.expectedPages = max(q.expectedPages, n)
					} else {
						q.expected = max(q.expected, n)
					}
				}
			case "pagination", "meta", "links", "pageinfo":
				if depth < 2 {
					var sub map[string]json.RawMessage
					if json.Unmarshal(v, &sub) == nil {
						if err := visit(sub, depth+1); err != nil {
							return err
						}
					}
				}
			}
		}
		return nil
	}
	if err := visit(fields, 0); err != nil {
		return end, err
	}
	if !more && cursor == "" && !other {
		return end, nil
	}
	if done {
		return end, errCatalogIncomplete
	}
	next := catalogCursor{param: "cursor", value: cursor}
	if cursor == "" && more {
		next = catalogCursor{param: "after", value: lastID}
	}
	token := next.value
	if token == "" || len(token) > 2048 || strings.Contains(token, "://") || strings.HasPrefix(token, "//") ||
		strings.Contains(token, key) || strings.ContainsRune(token, utf8.RuneError) || strings.IndexFunc(token, unicode.IsControl) >= 0 {
		return end, errCatalogIncomplete
	}
	return next, nil
}
