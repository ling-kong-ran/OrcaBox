package packer

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"orcabox/internal/localfs"
)

// Reject traversal and ambiguous Windows names even on Unix. ZIP paths use
// slashes on all platforms. No symlink or special file enters the archive.
func safePath(s string) bool {
	if len(s) > 32767 || !localfs.SafePath(s) {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		name, _, _ := strings.Cut(strings.ToLower(part), ".")
		switch name {
		case "con", "prn", "aux", "nul", "conin$", "conout$":
			return false
		}
		if len(name) == 4 && (strings.HasPrefix(name, "com") || strings.HasPrefix(name, "lpt")) && name[3] >= '1' && name[3] <= '9' {
			return false
		}
	}
	return true
}

type checkedReader struct {
	ctx context.Context
	r   io.Reader
}

func (c checkedReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (b *builder) archive(dir string) (string, error) {
	b.report(75, "正在生成离线包", "逐个写入文件并校验")
	tmp, err := os.CreateTemp(dir, ".orcabox-*.part")
	if err != nil {
		return "", fmt.Errorf("无法写入输出目录：%w", err)
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	z := zip.NewWriter(tmp)
	registerFastDeflate(z)
	names := map[string]bool{}
	lastUpdate := time.Now()
	var expanded int64
	for i, src := range b.sources {
		b.report(75+22*i/len(b.sources), "正在生成离线包", src.dest)
		if hit, err := b.writeNPM(z, src, names, &expanded); err != nil {
			return "", fmt.Errorf("写入 %s 失败：%w", src.dest, err)
		} else if hit {
			continue
		}
		err = filepath.WalkDir(src.local, func(f string, d os.DirEntry, err error) error {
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
			if f == tmp.Name() {
				return fmt.Errorf("请选择扩展目录以外的输出位置")
			}
			if !d.Type().IsRegular() {
				return fmt.Errorf("不能打包链接或特殊文件：%s", f)
			}
			rel, err := filepath.Rel(src.local, f)
			if err != nil {
				return err
			}
			name := path.Join(src.dest, filepath.ToSlash(rel))
			key := strings.ToLower(name)
			if !safePath(name) || names[key] {
				return fmt.Errorf("压缩包文件名无效或重复：%s", name)
			}
			if len(names) >= 250000 {
				return fmt.Errorf("离线包文件过多，请分批打包")
			}
			names[key] = true
			if time.Since(lastUpdate) > 3*time.Second {
				b.log(fmt.Sprintf("已写入 %d 个文件", len(names)-1))
				lastUpdate = time.Now()
			}
			return b.addFile(z, f, name, name == src.executable, &expanded)
		})
		if err != nil {
			return "", fmt.Errorf("写入 %s 失败：%w", src.dest, err)
		}
		if src.executable != "" && src.executable != src.dest && b.m.Files[src.executable] == "" {
			return "", fmt.Errorf("未找到入口文件 %s", src.executable)
		}
	}
	if b.m.Orca != nil {
		b.m.Orca.SHA256 = b.m.Files[b.m.Orca.Path]
	}
	if err = b.ctx.Err(); err != nil {
		return "", err
	}
	b.report(98, "正在保存离线包", fmt.Sprintf("已写入 %d 个文件", len(names)))
	manifest, err := json.Marshal(b.m)
	if err != nil {
		return "", err
	}
	// Match the installer's validation limits at the point of publication.
	if len(manifest) > 64<<20 || expanded+int64(len(manifest)) > 128<<30 {
		return "", fmt.Errorf("离线包内容过多，请分批打包")
	}
	w, err := z.Create("manifest.json")
	if err != nil {
		return "", err
	}
	if _, err = w.Write(manifest); err != nil {
		return "", err
	}
	if err = z.Close(); err != nil {
		return "", err
	}
	if err = tmp.Sync(); err != nil {
		return "", err
	}
	if err = tmp.Close(); err != nil {
		return "", err
	}
	if err = b.ctx.Err(); err != nil {
		return "", err
	}
	filename := fmt.Sprintf("OrcaBox-%s-%s-%s-%s.zip", b.target.os, b.target.cpu(), b.m.PackType, time.Now().Format("20060102-150405.000000"))
	out := filepath.Join(dir, filename)
	if err = os.Rename(tmp.Name(), out); err != nil {
		return "", err
	}
	b.report(99, "离线包已生成", filename)
	return out, nil
}

func (b *builder) addFile(z *zip.Writer, f, name string, entry bool, expanded *int64) error {
	info, err := os.Lstat(f)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("不是普通文件：%s", f)
	}
	if info.Size() > 16<<30 || *expanded+info.Size() > 128<<30 {
		return fmt.Errorf("文件过大，请分批打包：%s", name)
	}
	*expanded += info.Size()
	in, err := os.Open(f)
	if err != nil {
		return err
	}
	defer in.Close()
	if opened, err := in.Stat(); err != nil || !os.SameFile(info, opened) {
		return fmt.Errorf("打包时文件发生变化：%s", f)
	}
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: b.m.CreatedAt}
	if strings.HasPrefix(name, "orca/") || info.Size() < 100 {
		h.Method = zip.Store
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".zip", ".gz", ".xz", ".jpg", ".png", ".woff2", ".webp", ".mp4", ".tgz", ".bz2", ".zst":
		h.Method = zip.Store
	}
	mode := os.FileMode(0644)
	// Windows extraction drops Unix execute bits on bundled helpers such
	// as rg and the Cursor node executable.
	if entry || info.Mode()&0111 != 0 || strings.HasPrefix(name, "agents/") && path.Ext(name) == "" {
		mode = 0755
	}
	h.SetMode(mode)
	dst, err := z.CreateHeader(h)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, sum), checkedReader{b.ctx, io.LimitReader(in, info.Size()+1)})
	if err != nil {
		return err
	}
	if n != info.Size() {
		return fmt.Errorf("文件大小发生变化：%s", name)
	}
	b.m.Files[name] = hex.EncodeToString(sum.Sum(nil))
	return nil
}
