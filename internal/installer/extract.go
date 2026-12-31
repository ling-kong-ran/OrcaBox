package installer

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"orcabox/internal/schema"
)

// Each worker owns its buffers and a single exclusive output handle. ZIP
// members are independent ReaderAt sections in the same verified open file.
type extractor struct {
	stage   string
	lastDir string
	buf     []byte
	sum     hash.Hash
}

func (x *extractor) unpack(ctx context.Context, f *zip.File, digest string, discard bool) error {
	src, err := f.Open()
	if err != nil {
		return fmt.Errorf("无法解压 %q，请重新复制离线包", f.Name)
	}
	x.sum.Reset()
	r := checkedReader{ctx, src}
	if discard {
		// An unused installer remains a checked part of the transfer.
		_, err = io.CopyBuffer(x.sum, r, x.buf)
	} else {
		err = x.write(f, r)
	}
	err = errors.Join(err, src.Close())
	if err != nil {
		return fmt.Errorf("展开 %q 失败：%w", f.Name, err)
	}
	if !strings.EqualFold(hex.EncodeToString(x.sum.Sum(nil)), digest) {
		return fmt.Errorf("%q 校验失败，离线包可能已损坏。请重新复制后再试", f.Name)
	}
	return nil
}

func (x *extractor) write(f *zip.File, r io.Reader) error {
	dest := f.Name
	if kind, sub, ok := strings.Cut(dest, "/"); ok && schema.ExtensionDirectory(kind) {
		dest = kind + "/builtin/" + sub
	}
	name := filepath.Join(x.stage, filepath.FromSlash(dest))
	dir := filepath.Dir(name)
	if dir != x.lastDir {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		x.lastDir = dir
	}
	out, err := createPayload(name, f.Mode())
	if err != nil {
		return err
	}
	_, err = io.CopyBuffer(io.MultiWriter(out, x.sum), r, x.buf)
	return errors.Join(err, out.Close())
}

// No live component can be changed until all workers (including those
// closing handles after a cancellation) have exited. Report verified
// bytes serially; a failed file never contributes to the progress bar.
func (b *bundle) extract(ctx context.Context, stage string, skipSetup bool, progress schema.Progress) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	index := 0
	var wg sync.WaitGroup
	var mu sync.Mutex
	var done uint64
	last := 0
	// Consecutive small entries usually share a directory. Assign a few
	// at a time to a worker, leaving large binaries independent.
	next := func() []*zip.File {
		mu.Lock()
		defer mu.Unlock()
		start := index
		var size uint64
		for index < len(b.File) && index-start < 32 {
			size += b.File[index].UncompressedSize64
			if size > 512<<10 && index != start {
				break
			}
			index++
		}
		return b.File[start:index]
	}
	count := min(len(b.File), 8, max(2, runtime.GOMAXPROCS(0)))
	wg.Add(count)
	for range count {
		go func() {
			defer wg.Done()
			x := extractor{stage: stage, buf: make([]byte, 128<<10), sum: sha256.New()}
			for ctx.Err() == nil {
				files := next()
				if len(files) == 0 {
					return
				}
				for _, f := range files {
					if ctx.Err() != nil {
						return
					}
					if f.Mode().IsDir() || f.Name == "manifest.json" {
						continue
					}
					discard := skipSetup && b.manifest.Orca != nil && f.Name == b.manifest.Orca.Path
					if err := x.unpack(ctx, f, b.manifest.Files[f.Name], discard); err != nil {
						cancel(err)
						return
					}
					mu.Lock()
					done += f.UncompressedSize64
					percent := 6 + int(49*done/b.expanded)
					if percent > last && ctx.Err() == nil {
						progress(percent, "正在检查并展开离线包", fmt.Sprintf("离线包已校验 %.1f MiB", float64(done)/(1<<20)))
						last = percent
					}
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	return context.Cause(ctx)
}
