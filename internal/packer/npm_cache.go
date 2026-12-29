package packer

import (
	"archive/zip"
	"compress/flate"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"orcabox/internal/localfs"
)

// Cache the prepared tree as one ZIP, not thousands of small files. The
// online packer already holds lockCache for the lifetime of this builder.
// The JSON index is published last, so interrupted writes are cache misses.
type npmBundle struct {
	Key, SHA256 string
	Files       map[string]string
	archive     string
}

// Change when the dependency policy (including runtime major) changes.
const npmPolicy = "v1/node24/glibc/omit-dev/optional/no-bin-links/no-scripts"

func (b *builder) npmCacheKey(pkg npmPackage) string {
	if !storePackageName(pkg.Name) || !releaseTag.MatchString(pkg.Version) {
		return ""
	}
	token, ok := strings.CutPrefix(pkg.Dist.Integrity, "sha512-")
	digest, err := base64.StdEncoding.DecodeString(token)
	if !ok || err != nil || len(digest) != 64 {
		return ""
	}
	fields := [...]string{npmPolicy, pkg.Name, pkg.Version, pkg.Dist.Integrity, b.target.os, b.target.arch}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(fields[:], "\x00"))))
}

func storePackageName(name string) bool {
	parts := npmSpec.FindStringSubmatch(name)
	return parts != nil && parts[1] == name && safePath(name)
}

func npmCacheFile(name string) bool {
	return (name == "package.json" || strings.HasPrefix(name, "node_modules/")) && safePath(name)
}

func (b *builder) npmCacheBase(pkg npmPackage, create bool) string {
	key := b.npmCacheKey(pkg)
	if key == "" || !filepath.IsAbs(b.cache) || b.ctx.Err() != nil {
		return ""
	}
	root := filepath.Join(b.cache, "npm-bundles")
	if create && os.MkdirAll(root, 0700) != nil {
		return ""
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ""
	}
	return filepath.Join(root, key)
}

func openNPMFile(name string, limit int64) (*os.File, int64, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, 0, os.ErrInvalid
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, 0, err
	}
	if current, e := f.Stat(); e != nil || !os.SameFile(info, current) || current.Size() != info.Size() {
		f.Close()
		return nil, 0, os.ErrInvalid
	}
	return f, info.Size(), nil
}

func (b *builder) useNPM(dir string, bundle *npmBundle) {
	if b.npmBundles == nil {
		b.npmBundles = make(map[string]*npmBundle)
	}
	b.npmBundles[dir] = bundle
}

func (b *builder) npmEntry(dir, entry string) bool {
	if bundle := b.npmBundles[dir]; bundle != nil {
		return safePath(entry) && bundle.Files[entry] != ""
	}
	return regular(dir, entry)
}

func (b *builder) restoreNPM(dir string, pkg npmPackage) bool {
	delete(b.npmBundles, dir)
	base := b.npmCacheBase(pkg, false)
	if base == "" {
		return false
	}
	idx, _, err := openNPMFile(base+".json", 64<<20)
	if err != nil {
		return false
	}
	defer idx.Close()
	var bundle npmBundle
	data, err := io.ReadAll(checkedReader{b.ctx, io.LimitReader(idx, (64<<20)+1)})
	if err != nil || len(data) > 64<<20 || json.Unmarshal(data, &bundle) != nil || bundle.Key != filepath.Base(base) {
		return false
	}
	bundle.archive = base + ".zip"
	f, z, err := b.openBundleZIP(&bundle)
	if err != nil {
		return false
	}
	defer f.Close()
	if err = b.verifyNPM(z, &bundle, pkg); err != nil {
		return false
	}
	b.useNPM(dir, &bundle)
	return true
}

// ZIP reads a local header, payload, and descriptor for each module. On
// Windows these tiny ReadAt calls dominate warm builds. Keep a bounded
// read-ahead window; consume archives sequentially in their stored order.
type npmReadAhead struct {
	mu     sync.Mutex
	file   io.ReaderAt
	offset int64
	buf    []byte
}

func (r *npmReadAhead) ReadAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if off < 0 || len(p) > cap(r.buf) {
		return r.file.ReadAt(p, off)
	}
	if delta := off - r.offset; delta >= 0 && delta <= int64(len(r.buf)-len(p)) {
		return copy(p, r.buf[delta:]), nil
	}
	n, err := r.file.ReadAt(r.buf[:cap(r.buf)], off)
	r.offset, r.buf = off, r.buf[:n]
	if n >= len(p) {
		err = nil
	}
	return copy(p, r.buf), err
}

// Check the complete compressed file before passing any bytes to CreateRaw.
// This is also repeated immediately before publishing, so damage between a
// cache hit and final assembly cannot silently change the output.
func (b *builder) openBundleZIP(bundle *npmBundle) (*os.File, *zip.Reader, error) {
	f, size, err := openNPMFile(bundle.archive, 130<<30)
	if err != nil {
		return nil, nil, err
	}
	h := sha256.New()
	n, err := io.Copy(h, checkedReader{b.ctx, io.LimitReader(f, size+1)})
	if err != nil || n != size || hex.EncodeToString(h.Sum(nil)) != bundle.SHA256 {
		f.Close()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, errors.New("依赖缓存校验失败")
	}
	z, err := zip.NewReader(&npmReadAhead{file: f, buf: make([]byte, 0, min(size, 256<<10))}, size)
	if err != nil || len(z.File) > 250000 || len(z.File) != len(bundle.Files) {
		f.Close()
		return nil, nil, errors.New("依赖缓存清单不完整")
	}
	return f, z, nil
}

func (b *builder) verifyNPM(z *zip.Reader, bundle *npmBundle, pkg npmPackage) error {
	metadata := path.Join("node_modules", pkg.Name, "package.json")
	if !bundle.hasNPMEntry(pkg) {
		return os.ErrInvalid
	}
	var total uint64
	seen := make(map[string]bool, len(z.File))
	buf := make([]byte, 128<<10)
	h := sha256.New()
	for _, entry := range z.File {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		key := strings.ToLower(entry.Name)
		if seen[key] || !validNPMHeader(entry) ||
			total+entry.UncompressedSize64 > 128<<30 {
			return os.ErrInvalid
		}
		total += entry.UncompressedSize64
		seen[key] = true
		r, err := entry.Open()
		if err != nil {
			return err
		}
		h.Reset()
		src := checkedReader{b.ctx, io.LimitReader(r, int64(entry.UncompressedSize64)+1)}
		var size int64
		if entry.Name == metadata {
			var content []byte
			content, err = io.ReadAll(io.LimitReader(src, (8<<20)+1))
			if err == nil && !sameNPMPackage(content, pkg) {
				err = os.ErrInvalid
			}
			size = int64(len(content))
			h.Write(content)
		} else {
			size, err = io.CopyBuffer(h, src, buf)
		}
		r.Close()
		if err != nil || uint64(size) != entry.UncompressedSize64 || hex.EncodeToString(h.Sum(nil)) != bundle.Files[entry.Name] {
			return os.ErrInvalid
		}
	}
	return nil
}

func validNPMHeader(entry *zip.File) bool {
	return npmCacheFile(entry.Name) && entry.Mode().IsRegular() && entry.Flags&1 == 0 &&
		(entry.Method == zip.Store || entry.Method == zip.Deflate) && entry.UncompressedSize64 <= 16<<30
}

func sameNPMPackage(data []byte, pkg npmPackage) bool {
	var identity struct{ Name, Version string }
	return len(data) <= 8<<20 && json.Unmarshal(data, &identity) == nil && identity.Name == pkg.Name && identity.Version == pkg.Version
}

// A cache write is an optimization. An unwritable cache must not prevent
// packaging a valid freshly installed tree using the normal directory path.
func (b *builder) saveNPM(dir string, pkg npmPackage) {
	delete(b.npmBundles, dir)
	base := b.npmCacheBase(pkg, true)
	if base == "" {
		return
	}
	bundle, err := b.buildNPMBundle(dir, base, pkg)
	if err != nil {
		if b.ctx.Err() == nil && b.progress != nil {
			b.log("本次未缓存 " + pkg.Name + "，将直接使用已整理的文件")
		}
		return
	}
	b.useNPM(dir, bundle)
}

func (b *builder) buildNPMBundle(dir, base string, pkg npmPackage) (*npmBundle, error) {
	return b.packNPMBundle(base, pkg, func(z *zip.Writer, bundle *npmBundle) error {
		staging := *b
		staging.m.Files = bundle.Files
		if staging.m.CreatedAt.IsZero() {
			staging.m.CreatedAt = time.Now().UTC()
		}
		seen := map[string]bool{}
		var expanded int64
		last := time.Now()
		err := filepath.WalkDir(dir, func(f string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err = b.ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return os.ErrInvalid
			}
			rel, err := filepath.Rel(dir, f)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			key := strings.ToLower(rel)
			if !npmCacheFile(rel) || seen[key] || len(seen) >= 250000 {
				return os.ErrInvalid
			}
			seen[key] = true
			if time.Since(last) > 3*time.Second && b.progress != nil {
				b.log(fmt.Sprintf("正在缓存 %s，已整理 %d 个文件", pkg.Name, len(seen)))
				last = time.Now()
			}
			return staging.addFile(z, f, rel, false, &expanded)
		})
		if err != nil {
			return err
		}

		metadata := path.Join("node_modules", pkg.Name, "package.json")
		f, _, err := openNPMFile(filepath.Join(dir, filepath.FromSlash(metadata)), 8<<20)
		if err != nil {
			return err
		}
		defer f.Close()
		data, err := io.ReadAll(checkedReader{b.ctx, io.LimitReader(f, (8<<20)+1)})
		if err != nil || !sameNPMPackage(data, pkg) || fmt.Sprintf("%x", sha256.Sum256(data)) != bundle.Files[metadata] {
			return os.ErrInvalid
		}
		return nil
	})
}

func registerFastDeflate(z *zip.Writer) {
	// One reusable compressor for the entire tree. Raw final assembly
	// is deliberately separate, with no second compression pass.
	var compressor *flate.Writer
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		if compressor == nil {
			var e error
			compressor, e = flate.NewWriter(w, flate.BestSpeed)
			return compressor, e
		}
		compressor.Reset(w)
		return compressor, nil
	})
}

func (bundle *npmBundle) hasNPMEntry(pkg npmPackage) bool {
	root := path.Join("node_modules", pkg.Name)
	if bundle.Files["package.json"] == "" || bundle.Files[root+"/package.json"] == "" {
		return false
	}
	// The caller must still check the selected entry, including when no
	// executable metadata was available at dependency preparation time.
	if len(pkg.Bin) == 0 {
		return true
	}
	var single string
	var bins map[string]string
	if json.Unmarshal(pkg.Bin, &single) == nil && single != "" {
		bins = map[string]string{"": single}
	} else if json.Unmarshal(pkg.Bin, &bins) != nil {
		return false
	}
	for _, bin := range bins {
		name := strings.TrimPrefix(bin, "./")
		if safePath(name) && bundle.Files[root+"/"+name] != "" {
			return true
		}
	}
	return false
}

// Both a checked dependency tree and a verified stream of registry
// tarballs can feed the same cache, without expanding every file on disk.
func (b *builder) packNPMBundle(base string, pkg npmPackage, write func(*zip.Writer, *npmBundle) error) (*npmBundle, error) {
	if err := b.ctx.Err(); err != nil {
		return nil, err
	}
	if base == "" || base != b.npmCacheBase(pkg, false) {
		return nil, os.ErrInvalid
	}
	tmp, err := os.CreateTemp(filepath.Dir(base), ".npm-*.part")
	if err != nil {
		return nil, err
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	sum := sha256.New()
	z := zip.NewWriter(io.MultiWriter(tmp, sum))

	registerFastDeflate(z)
	bundle := &npmBundle{Key: filepath.Base(base), Files: map[string]string{}, archive: base + ".zip"}

	if err = write(z, bundle); err != nil {
		return nil, err
	}
	if !bundle.hasNPMEntry(pkg) {
		return nil, fmt.Errorf("%s 的离线依赖缺少入口或安装记录", pkg.Name)
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	if err = tmp.Close(); err != nil {
		return nil, err
	}
	if err = b.ctx.Err(); err != nil {
		return nil, err
	}
	bundle.SHA256 = hex.EncodeToString(sum.Sum(nil))
	if err = os.Rename(tmp.Name(), bundle.archive); err != nil {
		return nil, err
	}
	if err = localfs.AtomicJSON(base+".json", bundle); err != nil {
		return nil, err
	}
	return bundle, nil
}

// Validated files are copied in their existing compressed representation
// under the requested agent or MCP path. No temporary node_modules copy,
// hard links or symlinks are needed on a cache hit.
func (b *builder) writeNPM(z *zip.Writer, src source, names map[string]bool, expanded *int64) (bool, error) {
	bundle := b.npmBundles[src.local]
	if bundle == nil {
		return false, nil
	}
	f, cache, err := b.openBundleZIP(bundle)
	if err != nil {
		return true, err
	}
	defer f.Close()
	if !safePath(src.dest) || !strings.HasPrefix(src.executable, src.dest+"/") || bundle.Files[strings.TrimPrefix(src.executable, src.dest+"/")] == "" {
		return true, fmt.Errorf("未找到入口文件 %s", src.executable)
	}
	buf := make([]byte, 128<<10)
	for _, entry := range cache.File {
		if err = b.ctx.Err(); err != nil {
			return true, err
		}
		name := src.dest + "/" + entry.Name
		key := strings.ToLower(name)
		if !validNPMHeader(entry) || !safePath(name) || names[key] || bundle.Files[entry.Name] == "" {
			return true, fmt.Errorf("压缩包文件名无效或重复：%s", name)
		}
		if len(names) >= 250000 || *expanded+int64(entry.UncompressedSize64) > 128<<30 {
			return true, errors.New("离线包内容过多，请分批打包")
		}
		names[key] = true
		*expanded += int64(entry.UncompressedSize64)
		h := entry.FileHeader
		h.Name = name
		// Never replay cached comments, alternative names or extra fields.
		h.Extra, h.Comment = nil, ""
		h.Flags &= 0x808
		h.SetModTime(b.m.CreatedAt)
		mode := os.FileMode(0644)
		if src.executable == name || entry.Mode()&0111 != 0 || strings.HasPrefix(name, "agents/") && path.Ext(name) == "" {
			mode = 0755
		}
		h.SetMode(mode)
		r, err := entry.OpenRaw()
		if err != nil {
			return true, err
		}
		w, err := z.CreateRaw(&h)
		if err != nil {
			return true, err
		}
		n, err := io.CopyBuffer(w, checkedReader{b.ctx, r}, buf)
		if err != nil {
			return true, err
		}
		if uint64(n) != entry.CompressedSize64 {
			return true, io.ErrUnexpectedEOF
		}
		b.m.Files[name] = bundle.Files[entry.Name]
	}
	if b.m.Files[src.executable] == "" {
		return true, fmt.Errorf("未找到入口文件 %s", src.executable)
	}
	return true, nil
}
