// Package localfs contains file operations shared by the two executables.
package localfs

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func ID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(id[:])
}

// AtomicJSON writes next to the destination, so replacement stays on one volume.
func AtomicJSON(path string, data any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".save-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return ReplaceFile(f.Name(), path)
}

func SafePath(name string) bool {
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00") || !filepath.IsLocal(filepath.FromSlash(name)) {
		return false
	}
	for _, p := range strings.Split(name, "/") {
		if strings.HasSuffix(p, ".") || strings.HasSuffix(p, " ") || strings.ContainsAny(p, "<>\"|?*\r\n") {
			return false
		}
	}
	return true
}

// WalkTree intentionally does not dereference links. Exporting a directory
// must never silently include files outside the directory selected by the user.
func WalkTree(root string, visit func(rel, src string, info fs.FileInfo) error) error {
	var size int64
	count := 0
	return filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("请移除扩展中的链接文件：%s", file)
		}
		if d.IsDir() {
			if file != root && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if file == root {
			return errors.New("请选择一个目录")
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !info.Mode().IsRegular() || !SafePath(rel) || !utf8.ValidString(rel) {
			return fmt.Errorf("扩展中存在非常规文件或不兼容的文件名：%s", rel)
		}
		count++
		size += info.Size()
		if size > 2<<30 || count > 100000 {
			return errors.New("单项扩展不能超过 2 GB 或 10 万个文件")
		}
		return visit(rel, file, info)
	})
}

func NewFile(path string, r io.Reader, mode fs.FileMode, limit int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600|mode&0111)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, limit+1))
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil && n > limit {
		return fmt.Errorf("文件超出大小限制：%s", filepath.Base(path))
	}
	return err
}
