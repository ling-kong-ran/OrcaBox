package packer

import (
	"context"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"orcabox/internal/localfs"
)

const maxAssetBytes int64 = 4 << 30

func partialPath(cache, want string) string {
	return filepath.Join(cache, "partial", want+".part")
}

// A stable filename lets the next process resume a crashed writer. Never
// append to a link, special file, or replacement of the file we inspected.
func openPartial(path string) (*os.File, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("下载缓存目录无效")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if !os.IsExist(err) {
		return f, err
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, fmt.Errorf("续传文件无效，请清理缓存后重试")
	}
	f, err = os.OpenFile(path, os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) || !localfs.SingleLink(f) {
		f.Close()
		return nil, fmt.Errorf("续传文件被替换或链接，请清理缓存后重试")
	}
	return f, nil
}

type transfer struct {
	name, want  string
	file        *os.File
	hash        hash.Hash
	size        int64
	resumed     bool
	triedRanges bool
}

func (t *transfer) appendBytes(data []byte) error {
	if _, err := t.file.Write(data); err != nil {
		return err
	}
	t.hash.Write(data)
	t.size += int64(len(data))
	return nil
}

func (t *transfer) reset() error {
	if err := t.file.Truncate(0); err != nil {
		return err
	}
	if _, err := t.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	t.hash.Reset()
	t.size, t.resumed = 0, false
	return nil
}

func (t *transfer) complete() bool {
	return t.size > 0 && hex.EncodeToString(t.hash.Sum(nil)) == t.want
}

// Only a digest-verified file can enter assets/. The partial file is keyed
// by the same publisher digest, independent of redirects and URL expiration.
func (b *builder) download(name, raw, expected string) (string, error) {
	h, want, err := digestFor(expected)
	if err != nil {
		return "", err
	}
	blobs := filepath.Join(b.cache, "assets")
	if err = os.MkdirAll(blobs, 0700); err != nil {
		return "", err
	}
	file := filepath.Join(blobs, want)
	if b.validCache(file, h, want) {
		b.log("已校验并复用 " + name)
		return file, nil
	}
	if err = b.ctx.Err(); err != nil {
		return "", err
	}
	if err = b.trackAsset(want); err != nil {
		return "", fmt.Errorf("无法保存下载进度：%w", err)
	}
	part, err := openPartial(partialPath(b.cache, want))
	if err != nil {
		return "", err
	}
	defer func() {
		if st, err := part.Stat(); err == nil && st.Size() == 0 {
			part.Close()
			os.Remove(part.Name())
		} else {
			part.Close()
		}
	}()
	h.Reset()
	t := &transfer{name: name, want: want, file: part, hash: h}
	st, err := part.Stat()
	if err != nil {
		return "", err
	}
	if st.Size() > maxAssetBytes {
		if err := t.reset(); err != nil {
			return "", err
		}
	} else if st.Size() > 0 {
		b.log("正在检查上次下载的 " + name)
		if t.size, err = io.Copy(h, checkedReader{b.ctx, part}); err != nil {
			return "", err
		}
	}
	if t.complete() {
		b.log("已校验上次下载完成的 " + name)
	} else if err = b.receive(t, raw); err != nil {
		return "", err
	}
	if err = b.ctx.Err(); err != nil {
		return "", err
	}
	if err = part.Sync(); err != nil {
		return "", err
	}
	if err = part.Close(); err != nil {
		return "", err
	}
	if err = localfs.ReplaceFile(part.Name(), file); err != nil {
		return "", err
	}
	return file, nil
}

// Retry broken connections in this job, and keep the bytes if retries run
// out. A damaged local prefix gets one clean retry, never an unchecked ZIP.
func (b *builder) receive(t *transfer, raw string) error {
	retries, repaired := 0, false
	for segment := 0; segment < 1024; segment++ {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		if t.size > 0 {
			t.resumed = true
			b.log(fmt.Sprintf("正在从第 %d 字节继续下载 %s", t.size+1, t.name))
			b.transferProgress(t, 0)
		} else {
			b.log("正在下载 " + t.name)
		}
		more, err := b.readAsset(t, raw)
		if e := b.ctx.Err(); e != nil {
			return e
		}
		if err != nil {
			if more && t.complete() {
				return nil // final bytes arrived before a stream reset
			}
			if !more || retries >= 2 {
				return err
			}
			retries++
			b.log("连接中断，正在重试 " + t.name)
			continue
		}
		if t.complete() {
			return nil
		}
		if more {
			continue
		}
		restart := (t.resumed || t.triedRanges) && !repaired
		if err := t.reset(); err != nil {
			return err
		}
		if !restart {
			return fmt.Errorf("%s 的内容与官方校验码不符，已放弃该文件", t.name)
		}
		repaired = true
		b.log("续传文件校验失败，正在从头下载 " + t.name)
	}
	return fmt.Errorf("%s 的分段过多，已保留下载进度", t.name)
}

func (b *builder) transferProgress(t *transfer, total int64) {
	msg := fmt.Sprintf("%s · 已下载 %.1f MB", t.name, float64(t.size)/(1<<20))
	if total > 0 {
		msg += fmt.Sprintf(" / %.1f MB", float64(total)/(1<<20))
	}
	label := "正在下载 "
	if t.resumed {
		label = "正在继续下载 "
	}
	b.progress(b.percent, label+t.name, msg)
}

var contentRange = regexp.MustCompile("^bytes ([0-9]+)-([0-9]+)/([0-9]+|[*])$")

// Return exclusive end and full resource length. Zero length means unknown.
func rangeBounds(resp *http.Response, offset int64) (end, total int64, ok bool) {
	m := contentRange.FindStringSubmatch(resp.Header.Get("Content-Range"))
	if m == nil {
		return
	}
	start, e1 := strconv.ParseInt(m[1], 10, 64)
	last, e2 := strconv.ParseInt(m[2], 10, 64)
	if e1 != nil || e2 != nil || start != offset || last < start || last >= maxAssetBytes {
		return
	}
	end = last + 1
	if resp.ContentLength >= 0 && resp.ContentLength != end-start {
		return
	}
	if m[3] != "*" {
		var err error
		total, err = strconv.ParseInt(m[3], 10, 64)
		if err != nil || total < end || total > maxAssetBytes {
			return 0, 0, false
		}
	}
	return end, total, true
}

// The boolean indicates a retryable read error, or another segment to fetch.
func (b *builder) readAsset(t *transfer, raw string) (more bool, failure error) {
	ctx, cancel := context.WithCancel(b.ctx)
	defer cancel()
	idle := time.AfterFunc(90*time.Second, cancel)
	defer idle.Stop()
	defer func() {
		if failure != nil && ctx.Err() != nil && b.ctx.Err() == nil {
			more, failure = true, fmt.Errorf("%s 的下载等待超时，已保留下载进度", t.name)
		}
	}()
	resp, err := b.requestAt(ctx, raw, t.size)
	if err != nil {
		return ctx.Err() != nil, err
	}
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		resp.Body.Close()
		// A completed local file was already verified above. Try a fresh
		// request, retaining the old prefix until a full response arrives.
		b.log("下载源拒绝了续传请求，正在重新获取 " + t.name)
		resp, err = b.requestAt(ctx, raw, 0)
		if err != nil {
			return ctx.Err() != nil, err
		}
	}
	defer resp.Body.Close()
	if enc := resp.Header.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
		return false, fmt.Errorf("%s 的下载编码不支持续传", t.name)
	}
	end, total := resp.ContentLength, resp.ContentLength
	if resp.StatusCode == http.StatusPartialContent {
		var ok bool
		end, total, ok = rangeBounds(resp, t.size)
		if !ok {
			return false, fmt.Errorf("%s 的续传位置或长度有误", t.name)
		}
		t.resumed = true
	} else {
		if total > maxAssetBytes {
			return false, fmt.Errorf("%s 的下载文件过大", t.name)
		}
		if t.size > 0 {
			b.log("下载源不支持当前断点，正在从头下载 " + t.name)
			if err := t.reset(); err != nil {
				return false, err
			}
		}
	}
	b.transferProgress(t, total)
	start := time.Now()
	began, prefix := start, t.size
	canSplit := !b.inBatch && !t.triedRanges && end == total &&
		(resp.StatusCode == http.StatusPartialContent || strings.EqualFold(resp.Header.Get("Accept-Ranges"), "bytes"))
	buf := make([]byte, 128*1024)
	r := checkedReader{ctx, resp.Body}
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			idle.Reset(90 * time.Second)
			next := t.size + int64(n)
			if next > maxAssetBytes || end >= 0 && next > end {
				return false, fmt.Errorf("%s 的下载文件超过预期长度", t.name)
			}
			if err = t.appendBytes(buf[:n]); err != nil {
				return false, err
			}
		}
		if time.Since(start) > 2*time.Second {
			b.transferProgress(t, total)
			start = time.Now()
			if canSplit && readErr == nil && slowDownload(start.Sub(began), t.size-prefix, total-t.size) {
				canSplit, t.triedRanges = false, true
				if handled, e := b.readRanges(ctx, t, raw, total, resp.Body, idle); handled {
					return e == nil && t.size < total, e
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return true, fmt.Errorf("%s 下载中断：%w", t.name, readErr)
		}
	}
	if t.size == 0 || end >= 0 && end != t.size {
		return true, fmt.Errorf("%s 下载不完整", t.name)
	}
	return resp.StatusCode == http.StatusPartialContent && (total == 0 || end < total), nil
}
