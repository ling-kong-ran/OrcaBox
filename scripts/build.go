// Run from the repository root with go run ./scripts/build.go [--all].
package main

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/tc-hib/winres"
	winversion "github.com/tc-hib/winres/version"

	"orcabox/web"
)

type target struct{ os, arch string }

var matrix = []target{{"windows", "amd64"}, {"darwin", "arm64"}, {"darwin", "amd64"}, {"linux", "amd64"}, {"linux", "arm64"}}
var apps = []struct{ name, cmd string }{{"OrcaBox-Packer", "online-packer"}, {"OrcaBox-Installer", "offline-installer"}}

func main() {
	all := flag.Bool("all", false, "构建全部发布平台")
	version := flag.String("version", "dev", "版本号")
	out := flag.String("out", "dist", "构建输出目录")
	flag.Parse()
	if err := build(*all, *version, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func build(all bool, version, out string) error {
	if !regexp.MustCompile("^[a-zA-Z0-9_.+-]+$").MatchString(version) {
		return fmt.Errorf("无效的版本号 %q", version)
	}
	targets := []target{{runtime.GOOS, runtime.GOARCH}}
	if all {
		targets = matrix
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "orcabox-ui-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	overlay, err := compressUI(work)
	if err != nil {
		return err
	}
	var sums strings.Builder
	for _, t := range targets {
		for _, app := range apps {
			name := app.name + "-" + t.os + "-" + t.arch
			ld := "-s -w -X main.Version=" + version
			if t.os == "windows" {
				ld += " -H=windowsgui"
				name += ".exe"
			}
			path := filepath.Join(out, name)
			raw := path
			if t.os == "windows" {
				raw = filepath.Join(work, name)
			}
			cmd := exec.Command("go", "build", "-overlay", overlay, "-buildvcs=false", "-trimpath", "-ldflags", ld, "-o", raw, "./cmd/"+app.cmd)
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+t.os, "GOARCH="+t.arch)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("构建 %s 失败：%w", name, err)
			}
			if t.os == "windows" {
				if err := writeWindowsApp(raw, path, app.name, version); err != nil {
					return fmt.Errorf("写入 %s 版本信息失败：%w", name, err)
				}
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			hash := sha256.New()
			size, err := io.Copy(hash, f)
			f.Close()
			if err != nil {
				return err
			}
			fmt.Fprintf(&sums, "%x  %s\n", hash.Sum(nil), name)
			fmt.Printf("%-42s %5.2f MiB\n", name, float64(size)/(1<<20))
		}
	}
	return os.WriteFile(filepath.Join(out, "SHA256SUMS.txt"), []byte(sums.String()), 0644)
}

// The PE version is numeric even for preview builds. The full tag remains
// available through --version and in the file description.
func windowsVersion(tag string) (string, error) {
	parts := regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(?:[.+-].+)?$`).FindStringSubmatch(tag)
	if parts == nil {
		return "0.0.0.0", nil // local builds with non-release labels
	}
	var out [4]uint16
	for i, part := range parts[1:] {
		n, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			return "", fmt.Errorf("Windows 版本分量必须在 0 到 65535 之间：%s", tag)
		}
		out[i] = uint16(n)
	}
	return fmt.Sprintf("%d.%d.%d.%d", out[0], out[1], out[2], out[3]), nil
}

// Add VERSIONINFO to newly linked PE files before computing any digests.
// Resources are generated on the build host, without modifying the source
// tree or requiring a Windows SDK for cross-compilation.
func writeWindowsApp(raw, dst, app, tag string) error {
	version, err := windowsVersion(tag)
	if err != nil {
		return err
	}
	var info winversion.Info
	for key, value := range map[string]string{
		winversion.ProductName: "OrcaBox", winversion.InternalName: app,
		winversion.FileDescription: app + " " + tag, winversion.OriginalFilename: filepath.Base(dst),
		winversion.CompanyName: "ling-kong-ran", winversion.LegalCopyright: "Copyright (c) 2026 ling-kong-ran",
	} {
		if err := info.Set(winversion.LangDefault, key, value); err != nil {
			return err
		}
	}
	info.SetProductVersion(version)
	info.SetFileVersion(version)
	src, err := os.Open(raw)
	if err != nil {
		return err
	}
	defer src.Close()
	rs, err := winres.LoadFromEXE(src)
	if err != nil && !errors.Is(err, winres.ErrNoResources) {
		return err
	}
	rs.SetVersionInfo(info)
	out, err := os.CreateTemp(filepath.Dir(dst), ".orcabox-pe-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	if err = rs.WriteToEXE(out, src); err == nil {
		err = out.Chmod(0755)
	}
	if err := errors.Join(err, out.Close()); err != nil {
		return err
	}
	return os.Rename(out.Name(), dst)
}

// Keep source files editable during development. The Go compiler can embed
// compressed copies on release builds without writing into the source tree.
func compressUI(work string) (string, error) {
	files := map[string]string{}
	var total int64
	err := fs.WalkDir(web.FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		original, err := filepath.Abs(filepath.Join("web", filepath.FromSlash(path)))
		if err != nil {
			return err
		}
		data, err := web.FS.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := os.CreateTemp(work, "asset-")
		if err != nil {
			return err
		}
		defer f.Close()
		zw, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
		if _, err = zw.Write(data); err != nil {
			return err
		}
		if err = zw.Close(); err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil {
			return err
		}
		total += info.Size()
		files[original] = f.Name()
		return nil
	})
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(map[string]any{"Replace": files})
	if err != nil {
		return "", err
	}
	name := filepath.Join(work, "overlay.json")
	fmt.Printf("Embedded UI: %d files, %.1f KiB\n", len(files), float64(total)/1024)
	return name, os.WriteFile(name, data, 0600)
}
