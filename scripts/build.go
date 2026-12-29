// Run from the repository root with go run ./scripts/build.go [--all].
package main

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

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
			cmd := exec.Command("go", "build", "-overlay", overlay, "-buildvcs=false", "-trimpath", "-ldflags", ld, "-o", path, "./cmd/"+app.cmd)
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+t.os, "GOARCH="+t.arch)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("构建 %s 失败：%w", name, err)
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
