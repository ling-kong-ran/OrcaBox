package packer

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"orcabox/internal/bundlezip"
	"orcabox/internal/localfs"
)

const npmParallelism = 16

// The planner consumes concrete registry records after target selection.
// Name differs from the node_modules directory for an npm alias.
type lockedPackage struct {
	Name, Resolved, Version, Integrity string
	OS, CPU, Libc                      []string
	Optional, Dev, InBundle            bool
	Link, DevOptional                  bool
	OptionalDependencies               map[string]string
}

type npmTarball struct {
	name, version, url, key string
	roots                   []string
}

// Preserve nested node_modules paths, but fetch each distinct tarball once.
// This fast path accepts only canonical npm registry URLs with SHA-512 SRI.
func lockedPlan(raw []byte, pkg npmPackage) ([]npmTarball, error) {
	var lock struct {
		LockfileVersion int
		Packages        map[string]lockedPackage
	}
	if err := json.Unmarshal(raw, &lock); err != nil || lock.LockfileVersion != 3 {
		return nil, fmt.Errorf("npm 依赖清单无效")
	}
	root, ok := lock.Packages["node_modules/"+pkg.Name]
	if !ok || root.Name != "" && root.Name != pkg.Name || pkg.Version != root.Version || pkg.Dist.Integrity != root.Integrity {
		return nil, nil
	}
	if len(lock.Packages) > 2048 {
		return nil, fmt.Errorf("npm 依赖清单过大")
	}
	paths := make([]string, 0, len(lock.Packages))
	for p := range lock.Packages {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	var plan []npmTarball
	byKey := make(map[string]int)
	for _, p := range paths {
		item := lock.Packages[p]
		if item.Dev || item.Optional || item.InBundle || item.Link || item.DevOptional || len(item.OS)+len(item.CPU)+len(item.Libc)+len(item.OptionalDependencies) != 0 {
			return nil, nil // Let npm apply platform and optional-dependency rules.
		}
		rest, ok := strings.CutPrefix(p, "node_modules/")
		if !ok || !safePath(p) {
			return nil, fmt.Errorf("npm 依赖目录无效")
		}
		chain := strings.Split(rest, "/node_modules/")
		for _, part := range chain {
			if !storePackageName(part) {
				return nil, fmt.Errorf("npm 依赖名称无效")
			}
		}
		name := chain[len(chain)-1]
		if item.Name != "" {
			if !storePackageName(item.Name) {
				return nil, fmt.Errorf("npm 依赖真实名称无效")
			}
			name = item.Name
		}
		canonical := "https://registry.npmjs.org/" + name + "/-/" + path.Base(name) + "-" + item.Version + ".tgz"
		token, ok := strings.CutPrefix(item.Integrity, "sha512-")
		sum, err := base64.StdEncoding.DecodeString(token)
		if !releaseTag.MatchString(item.Version) || item.Resolved != canonical || !ok || err != nil || len(sum) != sha512.Size {
			return nil, fmt.Errorf("%s 的 npm 依赖校验信息无效", name)
		}
		key := hex.EncodeToString(sum)
		if i, exists := byKey[key]; exists {
			if plan[i].url != item.Resolved {
				return nil, fmt.Errorf("npm 依赖清单包含不一致的资源")
			}
			plan[i].roots = append(plan[i].roots, p)
			continue
		}
		byKey[key] = len(plan)
		plan = append(plan, npmTarball{name, item.Version, item.Resolved, key, []string{p}})
	}
	return plan, nil
}

func (b *builder) installNPMPlan(dir string, pkg npmPackage, plan []npmTarball, lock []byte) (bool, error) {
	base := b.npmCacheBase(pkg, true)
	if base == "" {
		return false, nil
	}
	start := time.Now()
	initial := b.percent
	if err := b.fetchDependencies(pkg.Name, plan); err != nil {
		return true, err
	}
	b.report(initial+max(0, b.itemEnd-initial-1)*4/5, "正在整理 "+pkg.Name+" 的离线依赖", "正在将已校验的依赖直接写入离线包缓存")
	bundle, err := b.packNPMBundle(base, pkg, func(z *zip.Writer, bundle *npmBundle) error {
		return b.writeDependencies(z, bundle, plan, lock)
	})
	if err != nil {
		return true, err
	}
	b.useNPM(dir, bundle)
	b.report(max(b.percent, b.itemEnd-1), pkg.Name+" 离线依赖已就绪",
		fmt.Sprintf("已整理 %d 个文件，用时 %s", len(bundle.Files), time.Since(start).Round(100*time.Millisecond)))
	return true, nil
}

func cacheDirectory(name string) bool {
	fi, err := os.Lstat(name)
	return err == nil && fi.Mode().Type() == os.ModeDir
}

// Older packers ran npm with --cache=<job cache>/npm. Its content-addressed
// store retains complete tarballs even if npm was interrupted before the
// dependency tree was ready. Never use npm configuration or the user's cache.
func legacyNPMTarball(cache, key string) (*os.File, int64) {
	if !filepath.IsAbs(cache) || !cacheDirectory(cache) || len(key) != 2*sha512.Size || !validAssetKey(key) {
		return nil, 0
	}
	dir := cache
	for _, part := range []string{"npm", "_cacache", "content-v2", "sha512", key[:2], key[2:4]} {
		dir = filepath.Join(dir, part)
		if !cacheDirectory(dir) {
			return nil, 0 // Also rejects directory symlinks and Windows junctions.
		}
	}
	f, size, err := openNPMFile(filepath.Join(dir, key[4:]), maxAssetBytes)
	if err != nil {
		return nil, 0
	}
	if !localfs.SingleLink(f) {
		f.Close()
		return nil, 0
	}
	return f, size
}

func (b *builder) fetchLockedTarball(item npmTarball) (bool, error) {
	dst := filepath.Join(b.cache, "assets", item.key)
	if b.validCache(dst, sha512.New(), item.key) {
		return true, nil
	}
	if err := b.ctx.Err(); err != nil {
		return false, err
	}
	if reused, err := b.importLegacyNPM(item.key); reused || err != nil {
		return reused, err
	}
	_, err := b.download(item.name, item.url, "sha512:"+item.key)
	return false, err
}

// Copy and hash in one pass. Only a matching SHA-512 may replace an asset.
// A miss releases its scratch space before falling back to HTTP. Never write
// the old npm store or overwrite a partial transfer while checking it.
func (b *builder) importLegacyNPM(key string) (bool, error) {
	src, size := legacyNPMTarball(b.cache, key)
	if src == nil {
		return false, nil
	}
	defer src.Close()
	assets := filepath.Join(b.cache, "assets")
	tmp, err := os.CreateTemp(assets, ".npm-import-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha512.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), checkedReader{b.ctx, io.LimitReader(src, size+1)})
	if err != nil {
		return false, err
	}
	if n != size || hex.EncodeToString(h.Sum(nil)) != key {
		return false, nil
	}
	if err = b.ctx.Err(); err != nil {
		return false, err
	}
	if err = tmp.Sync(); err != nil {
		return false, err
	}
	if err = tmp.Close(); err != nil {
		return false, err
	}
	if err = localfs.ReplaceFile(tmp.Name(), filepath.Join(assets, key)); err != nil {
		return false, err
	}
	return true, nil
}

// Use independent workers for immutable blobs. The calling goroutine alone
// updates the job's progress and checkpoint, including on cancellation.
func (b *builder) fetchDependencies(name string, plan []npmTarball) error {
	if len(plan) == 0 || b.ctx.Err() != nil {
		return b.ctx.Err()
	}
	assets := filepath.Join(b.cache, "assets")
	if !filepath.IsAbs(b.cache) || !cacheDirectory(b.cache) || os.MkdirAll(assets, 0700) != nil || !cacheDirectory(assets) {
		return fmt.Errorf("npm 下载缓存目录无效")
	}
	keys := make([]string, len(plan))
	queue := make(chan npmTarball, len(plan))
	for i, asset := range plan {
		if len(asset.key) != 2*sha512.Size || !validAssetKey(asset.key) {
			return fmt.Errorf("npm 依赖校验信息无效")
		}
		keys[i] = asset.key
		queue <- asset
	}
	close(queue)
	if err := b.trackBatch(keys); err != nil {
		return fmt.Errorf("无法保存依赖进度：%w", err)
	}
	start := time.Now()
	lo, span := b.percent, max(0, b.itemEnd-b.percent-1)
	done, reused := 0, 0
	show := func() {
		line := fmt.Sprintf("%s · 已就绪 %d / %d 个依赖", name, done, len(plan))
		if reused > 0 {
			line += fmt.Sprintf("，已校验并复用 %d 个", reused)
		}
		msg := fmt.Sprintf("正在准备 %s 的离线依赖（%d/%d）", name, done, len(plan))
		b.report(lo+span*done*4/(len(plan)*5), msg, line)
	}
	show()
	ctx, cancel := context.WithCancel(b.ctx)
	defer cancel()
	var wg sync.WaitGroup
	type result struct {
		reused bool
		err    error
	}
	results := make(chan result, len(plan))
	client, closePool := concurrentClient(b.client, npmParallelism)
	defer closePool()
	for i := 0; i < min(npmParallelism, len(plan)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			worker := builder{ctx: ctx, cache: b.cache, client: client, inBatch: true, progress: func(int, string, string) {}}
			for item := range queue {
				if ctx.Err() != nil {
					return
				}
				reused, err := worker.fetchLockedTarball(item)
				if err != nil {
					results <- result{err: fmt.Errorf("下载依赖 %s 失败：%w", item.name, err)}
					cancel()
					return
				}
				results <- result{reused: reused}
			}
		}()
	}
	go func() { wg.Wait(); close(results) }()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	last := start
	var failure error
	for {
		select {
		case item, ok := <-results:
			if !ok {
				if b.ctx.Err() != nil {
					return b.ctx.Err()
				}
				return failure
			}
			if item.err != nil {
				if failure == nil {
					failure = item.err
				}
			} else {
				done++
				if item.reused {
					reused++
				}
				if done == 1 || done == len(plan) || time.Since(last) > 250*time.Millisecond {
					show()
					last = time.Now()
				}
			}
		case <-ticker.C:
			if time.Since(last) > 2*time.Second {
				show()
			}
		}
	}
}

// Stream the verified tarballs straight into the reusable ZIP. Avoiding
// thousands of temporary files is particularly important on Windows.
func (b *builder) writeDependencies(z *zip.Writer, bundle *npmBundle, plan []npmTarball, lock []byte) error {
	seen := map[string]bool{}
	buf := make([]byte, 64<<10)
	var expanded int64
	add := func(name string, size int64, mode os.FileMode, src io.Reader) error {
		key := strings.ToLower(name)
		if !npmCacheFile(name) || len(seen) >= 250000 || size < 0 || size > 4<<30 || expanded+size > 12<<30 {
			return fmt.Errorf("离线依赖文件无效或过大：%s", name)
		}
		if seen[key] {
			// Some npm archives contain both "./dist/x" and "dist/x".
			// Coalesce only byte-identical duplicates with the same case.
			digest := sha256.New()
			n, err := io.CopyBuffer(digest, checkedReader{b.ctx, io.LimitReader(src, size+1)}, buf)
			if err != nil {
				return err
			}
			if n != size || hex.EncodeToString(digest.Sum(nil)) != bundle.Files[name] {
				return fmt.Errorf("依赖包包含重复且不一致的文件：%s", name)
			}
			return nil
		}
		seen[key] = true
		expanded += size
		h := &zip.FileHeader{Name: name, Method: bundlezip.Method(name, size), Modified: b.m.CreatedAt}
		h.SetMode(0644 | mode&0111)
		dst, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		sum := sha256.New()
		n, err := io.CopyBuffer(io.MultiWriter(dst, sum), checkedReader{b.ctx, io.LimitReader(src, size+1)}, buf)
		if err != nil {
			return err
		}
		if n != size {
			return io.ErrUnexpectedEOF
		}
		bundle.Files[name] = hex.EncodeToString(sum.Sum(nil))
		return nil
	}
	const root = "{\"private\":true}\n"
	if err := add("package.json", int64(len(root)), 0644, strings.NewReader(root)); err != nil {
		return err
	}
	if err := add("node_modules/.package-lock.json", int64(len(lock)), 0644, bytes.NewReader(lock)); err != nil {
		return err
	}
	for _, item := range plan {
		for _, dest := range item.roots {
			if err := b.writeTarball(item, dest, add); err != nil {
				return fmt.Errorf("整理 %s 失败：%w", item.name, err)
			}
		}
	}
	return nil
}

func (b *builder) writeTarball(item npmTarball, dest string, add func(string, int64, os.FileMode, io.Reader) error) error {
	f, _, err := openNPMFile(filepath.Join(b.cache, "assets", item.key), maxAssetBytes)
	if err != nil {
		return err
	}
	defer f.Close()
	hash := sha512.New()
	gz, err := gzip.NewReader(io.TeeReader(checkedReader{b.ctx, f}, hash))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	identity := false
	var prefix string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		// npm strips one common root, e.g. "package/" or "node/" for
		// @types/node. Validate both pieces before removing that prefix.
		root, name, ok := strings.Cut(strings.TrimPrefix(h.Name, "./"), "/")
		name = strings.TrimPrefix(name, "./")
		if !ok || !safePath(root) || !safePath(name) || (prefix != "" && root != prefix) || h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			return fmt.Errorf("不支持的依赖文件 %q", h.Name)
		}
		prefix = root
		var src io.Reader = tr
		if name == "package.json" {
			data, err := io.ReadAll(io.LimitReader(tr, (8<<20)+1))
			if err != nil || !sameNPMPackage(data, npmPackage{Name: item.name, Version: item.version}) {
				return fmt.Errorf("依赖与发布版本不一致")
			}
			identity = true
			src = bytes.NewReader(data)
		}
		if err := add(dest+"/"+name, h.Size, h.FileInfo().Mode(), src); err != nil {
			return err
		}
	}
	if _, err = io.Copy(io.Discard, gz); err != nil {
		return err
	}
	if !identity || hex.EncodeToString(hash.Sum(nil)) != item.key {
		return fmt.Errorf("依赖文件校验失败")
	}
	return nil
}
