package packer

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Unpack into a fresh private job directory only. A selector may strip a
// known prefix or omit unused files. Never create a link from archive data.
type selector func(string) string

func keepAll(s string) string { return s }
func keepFile(name string) selector {
	return func(s string) string {
		if path.Base(s) == name {
			return name
		}
		return ""
	}
}

func (b *builder) unpack(file, filename, out string, selectName selector) error {
	if err := os.MkdirAll(out, 0700); err != nil {
		return err
	}
	var count int
	var total int64
	write := func(raw string, mode os.FileMode, size int64, src io.Reader) error {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		raw = strings.TrimPrefix(raw, "./")
		if !safePath(raw) {
			return fmt.Errorf("压缩文件包含不安全的路径 %q", raw)
		}
		name := selectName(raw)
		if name == "" {
			return nil
		}
		if !safePath(name) {
			return fmt.Errorf("无法安全解压 %q", name)
		}
		count++
		if count > 250000 || size < 0 || size > 4<<30 || total+size > 12<<30 {
			return fmt.Errorf("压缩文件超过解压上限")
		}
		total += size
		f := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
			return err
		}
		perm := os.FileMode(0600)
		if mode&0111 != 0 {
			perm = 0700
		}
		dst, err := os.OpenFile(f, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
		if err != nil {
			return err
		}
		n, err := io.Copy(dst, checkedReader{b.ctx, io.LimitReader(src, size+1)})
		closeErr := dst.Close()
		if err != nil {
			return err
		}
		if n != size {
			return fmt.Errorf("%s 解压不完整", name)
		}
		return closeErr
	}
	switch {
	case strings.HasSuffix(filename, ".zip"):
		archive, err := zip.OpenReader(file)
		if err != nil {
			return err
		}
		defer archive.Close()
		for _, entry := range archive.File {
			if !entry.Mode().IsRegular() {
				continue
			}
			r, err := entry.Open()
			if err != nil {
				return err
			}
			err = write(entry.Name, entry.Mode(), int64(entry.UncompressedSize64), r)
			r.Close()
			if err != nil {
				return err
			}
		}
	case strings.HasSuffix(filename, ".tar.gz"), strings.HasSuffix(filename, ".tgz"):
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		gz, err := gzip.NewReader(checkedReader{b.ctx, f})
		if err != nil {
			return err
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
				continue
			}
			if err = write(hdr.Name, hdr.FileInfo().Mode(), hdr.Size, tr); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("不支持的资源文件 %s", filename)
	}
	if count == 0 {
		return fmt.Errorf("在 %s 中找不到所需文件", filename)
	}
	return nil
}

func regular(dir, rel string) bool {
	if !safePath(rel) {
		return false
	}
	info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil && info.Mode().IsRegular()
}

func locate(dir string, names ...string) (string, error) {
	var found string
	err := filepath.WalkDir(dir, func(f string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		for _, name := range names {
			if d.Name() == name {
				rel, err := filepath.Rel(dir, f)
				if err != nil {
					return err
				}
				if found == "" || len(rel) < len(found) {
					found = filepath.ToSlash(rel)
				}
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("下载的文件中没有可用入口 %s", strings.Join(names, " / "))
	}
	return found, nil
}
