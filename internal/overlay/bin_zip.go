// Package overlay distributes team presets inside a marked ZIP, either
// appended to the application or stored beside a byte-preserved executable.
package overlay

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
	"orcabox/internal/store"
)

const marker = "OrcaBox/1:"
const sidecar = "builtin.orcabox"

func appName(kind string) string {
	if kind == schema.Offline {
		return "OrcaBox-Installer"
	}
	return "OrcaBox-Packer"
}

func windowsDistributionName(kind string) string {
	return appName(kind) + "-User.exe"
}

func read(r *os.File) (*zip.Reader, int64, error) {
	stat, err := r.Stat()
	if err != nil {
		return nil, 0, err
	}
	size := archiveEnd(r, stat.Size())
	z, err := zip.NewReader(r, size)
	if err != nil || !strings.HasPrefix(z.Comment, marker) {
		return nil, stat.Size(), nil
	}
	base, err := strconv.ParseInt(strings.TrimPrefix(z.Comment, marker), 10, 64)
	if err != nil || base < 0 || base >= size {
		return nil, 0, errors.New("内置配置边界无效")
	}
	// Ensure the recorded length actually points at the embedded ZIP.
	z, err = zip.NewReader(io.NewSectionReader(r, base, size-base), size-base)
	if err != nil {
		return nil, 0, err
	}
	return z, base, nil
}

// CopyLauncher keeps a standalone entry point after the installer or USB
// drive has been removed. An unsigned overlay is stripped. A signed PE is
// copied intact, without its separate team preset.
func CopyLauncher(exe, dst string) error {
	src, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer src.Close()
	app, err := inspectApplication(src)
	if err != nil {
		return err
	}
	n := app.length
	if runtime.GOOS == "darwin" {
		st, err := src.Stat()
		if err != nil {
			return err
		}
		n = st.Size()
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	_, err = io.CopyN(f, io.NewSectionReader(src, 0, n), n)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}

// Load extracts managed files into a private, per-process temporary directory.
// The caller must invoke cleanup when the server has stopped.
func Load(exe, kind string) (*schema.Builtin, func(), error) {
	noop := func() {}
	f, err := os.Open(exe)
	if err != nil {
		return nil, noop, err
	}
	defer f.Close()
	app, err := inspectApplication(f)
	if err != nil {
		return nil, noop, err
	}
	z := app.embedded
	if z == nil {
		// A downloaded release must not silently adopt an unrelated preset.
		// A renamed distribution must not silently switch into admin mode.
		expectedName := windowsDistributionName(kind)
		distribution := strings.EqualFold(filepath.Base(exe), expectedName)
		path := filepath.Join(filepath.Dir(exe), sidecar)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			if app.hasPECertificate && distribution {
				return nil, noop, errors.New("缺少 builtin.orcabox，请先完整解压分发版 ZIP，再启动应用")
			}
			return nil, noop, nil
		}
		if err != nil {
			return nil, noop, err
		}
		if app.hasPECertificate && !distribution {
			return nil, noop, fmt.Errorf("同目录存在 builtin.orcabox。请将分发版完整解压到独立目录并保留 %s 原名，或将原始发布版移至其他目录", expectedName)
		}
		if !info.Mode().IsRegular() {
			return nil, noop, errors.New("内置配置必须是普通文件")
		}
		sc, err := os.Open(path)
		if err != nil {
			return nil, noop, err
		}
		defer sc.Close()
		if opened, err := sc.Stat(); err != nil || !os.SameFile(info, opened) {
			return nil, noop, errors.New("读取时内置配置已变化")
		}
		var base int64
		z, base, err = read(sc)
		if err != nil {
			return nil, noop, err
		}
		if z == nil || base != 0 {
			return nil, noop, errors.New("无法识别内置配置文件")
		}
	}
	dir, err := os.MkdirTemp("", "OrcaBox-builtin-*")
	if err != nil {
		return nil, noop, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	b, err := extract(z, dir, kind)
	if err != nil {
		cleanup()
		return nil, noop, err
	}
	return b, cleanup, nil
}

func extract(z *zip.Reader, dir, kind string) (*schema.Builtin, error) {
	var b schema.Builtin
	var total uint64
	if len(z.File) > 200000 {
		return nil, errors.New("内置文件过多")
	}
	for _, file := range z.File {
		if !localfs.SafePath(file.Name) || !file.Mode().IsRegular() || (file.Name != "builtin.json" && !strings.HasPrefix(file.Name, "assets/")) {
			return nil, fmt.Errorf("无效的内置文件 %q", file.Name)
		}
		if file.UncompressedSize64 > 2<<30 || (file.Name == "builtin.json" && file.UncompressedSize64 > 4<<20) {
			return nil, errors.New("内置文件过大")
		}
		total += file.UncompressedSize64
		if total > 8<<30 {
			return nil, errors.New("内置资产超出限制")
		}
		r, err := file.Open()
		if err != nil {
			return nil, err
		}
		err = localfs.NewFile(filepath.Join(dir, filepath.FromSlash(file.Name)), r, file.Mode(), int64(file.UncompressedSize64))
		r.Close()
		if err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "builtin.json"))
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &b); err != nil {
		return nil, err
	}
	if b.AppKind != kind || b.Role != "user" || !store.ValidGateway(b.Gateway) || !store.ValidAgentDefaults(b.DefaultAgentIDs) {
		return nil, errors.New("内置方案与应用不匹配")
	}
	seen := map[string]bool{}
	for i, x := range b.Extras {
		if seen[x.ID] || !store.ValidID(x.ID) {
			return nil, errors.New("内置扩展标识无效")
		}
		seen[x.ID] = true
		if x.Source == "local" {
			if x.Target != "assets/"+x.ID {
				return nil, errors.New("内置资产路径无效")
			}
			x.Target = filepath.Join(dir, filepath.FromSlash(x.Target))
		}
		if err = store.ValidateExtra(&x, kind == schema.Online); err != nil {
			return nil, err
		}
		b.Extras[i] = x
	}
	return &b, nil
}

func writePack(w io.Writer, base int64, b schema.Builtin) error {
	if !store.ValidAgentDefaults(b.DefaultAgentIDs) {
		return errors.New("默认勾选的助手重复或无效，请重新选择")
	}
	z := zip.NewWriter(w)
	if err := z.SetComment(marker + strconv.FormatInt(base, 10)); err != nil {
		return err
	}
	b.Extras = slices.Clone(b.Extras)
	var size int64
	var count int
	for i, x := range b.Extras {
		if schema.ExtensionEntry(x.Kind) != "" {
			if err := store.ValidateExtra(&x, b.AppKind == schema.Online); err != nil {
				return err
			}
		}
		if x.Source != "local" {
			continue
		}
		if !store.ValidID(x.ID) {
			return errors.New("扩展标识无效")
		}
		root := "assets/" + x.ID
		err := localfs.WalkTree(x.Target, func(rel, src string, info fs.FileInfo) error {
			size += info.Size()
			count++
			if size > 8<<30 || count >= 200000 {
				return errors.New("内置资产超过 8 GB 或 20 万个文件，请拆分方案")
			}
			h, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			h.Name = root + "/" + rel
			h.Method = zip.Deflate
			out, err := z.CreateHeader(h)
			if err != nil {
				return err
			}
			f, err := os.Open(src)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(out, f)
			return err
		})
		if err != nil {
			return err
		}
		b.Extras[i].Target = root
	}
	cfg, err := z.Create("builtin.json")
	if err != nil {
		return err
	}
	if err = json.NewEncoder(cfg).Encode(b); err != nil {
		return err
	}
	return z.Close()
}

func Export(exe, outDir string, b schema.Builtin) (string, error) {
	if !filepath.IsAbs(outDir) {
		return "", errors.New("请选择输出目录")
	}
	if err := os.MkdirAll(outDir, 0700); err != nil {
		return "", err
	}
	src, err := os.Open(exe)
	if err != nil {
		return "", err
	}
	defer src.Close()
	app, err := inspectApplication(src)
	if err != nil {
		return "", err
	}
	name := appName(b.AppKind)
	base := app.length
	ext, companion := "", ""
	if app.hasPECertificate {
		ext, companion = ".zip", windowsDistributionName(b.AppKind)
	} else if runtime.GOOS == "windows" {
		ext = ".exe"
	} else if runtime.GOOS == "darwin" {
		if out, err := signedExport(src, base, outDir, name, b); err == nil {
			return out, nil
		} else if app.embedded != nil {
			// A truncated, previously signed binary is not a valid fallback.
			return "", fmt.Errorf("无法重签分发版，请从原始应用导出：%w", err)
		}
		ext, companion = ".zip", name
	}
	dst := filepath.Join(outDir, name+"-User"+ext)
	if _, err := os.Lstat(dst); err == nil {
		dst = filepath.Join(outDir, name+"-User-"+localfs.ID()[:8]+ext)
	}
	f, err := os.OpenFile(dst, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0755)
	if err != nil {
		return "", err
	}
	if companion != "" {
		err = writeDistribution(f, companion, io.NewSectionReader(src, 0, base), b)
	} else {
		_, err = io.CopyN(f, io.NewSectionReader(src, 0, base), base)
		if err == nil {
			err = writePack(f, base, b)
		}
		if err == nil {
			var z *zip.Reader
			z, _, err = read(f)
			if err == nil && z == nil {
				err = errors.New("无法校验分发文件")
			}
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(dst)
		return "", err
	}
	return dst, nil
}

func writeDistribution(out io.Writer, name string, src *io.SectionReader, b schema.Builtin) error {
	z := zip.NewWriter(out)
	h := &zip.FileHeader{Name: name, Method: zip.Deflate}
	h.SetMode(0755)
	exe, err := z.CreateHeader(h)
	if err != nil {
		return err
	}
	if _, err = io.CopyN(exe, src, src.Size()); err != nil {
		return err
	}
	h = &zip.FileHeader{Name: sidecar, Method: zip.Store}
	h.SetMode(0444)
	cfg, err := z.CreateHeader(h)
	if err != nil {
		return err
	}
	if err = writePack(cfg, 0, b); err != nil {
		return err
	}
	return z.Close()
}
