package packer

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"orcabox/internal/localfs"
)

// Capture the vendor's immutable artifacts from its published release
// metadata. Do not run or source a remote installer on the packer's host.
func (b *builder) capture(dir, id string) (executable, error) {
	switch id {
	case "antigravity":
		return b.antigravity(dir)
	case "kiro":
		return b.kiro(dir)
	case "cursor-cli":
		return b.cursor(dir)
	case "muse-code":
		return b.muse(dir)
	}
	return executable{}, fmt.Errorf("没有可用的官方离线文件")
}

func (b *builder) muse(dir string) (executable, error) {
	const root = "https://lookaside.facebook.com/lookaside/muse/download/?"
	var channel struct {
		Version, State string
		ManifestURL    string `json:"manifest_url"`
	}
	if err := b.json("https://api.meta.ai/muse-code/channels/muse-stable", &channel); err != nil {
		return executable{}, err
	}
	if !releaseTag.MatchString(channel.Version) || channel.State != "public" || !strings.HasPrefix(channel.ManifestURL, root) {
		return executable{}, fmt.Errorf("Muse 暂无公开的离线版本")
	}
	var manifest struct {
		Version           string
		ChecksumAlgorithm string `json:"checksum_algorithm"`
		Artifacts         map[string]struct{ URL, Checksum string }
	}
	if err := b.json(channel.ManifestURL, &manifest); err != nil {
		return executable{}, err
	}
	arch := map[string]string{"amd64": "x86", "arm64": "aarch64"}[b.target.arch]
	osID := b.target.os
	if osID == "darwin" {
		osID = "macos"
	}
	asset := manifest.Artifacts[arch+"_"+osID]
	if manifest.Version != channel.Version || manifest.ChecksumAlgorithm != "sha256" || !strings.HasPrefix(asset.URL, root) {
		return executable{}, fmt.Errorf("Muse 版本或平台信息不匹配")
	}
	file, err := b.download("Muse "+channel.Version, asset.URL, asset.Checksum)
	if err != nil {
		return executable{}, err
	}
	name := b.target.exe("muse")
	err = b.copyBinary(file, filepath.Join(dir, name))
	return executable{version: channel.Version, entry: name}, err
}

func (b *builder) copyBinary(source, dest string) error {
	f, err := os.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	return localfs.NewFile(dest, checkedReader{b.ctx, f}, 0700, 4<<30)
}

func (b *builder) antigravity(dir string) (executable, error) {
	const manifest = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/"
	var data struct{ Version, URL, SHA512 string }
	err := b.json(manifest+b.target.os+"_"+b.target.arch+".json", &data)
	if err != nil {
		return executable{}, err
	}
	if !releaseTag.MatchString(data.Version) || !strings.HasPrefix(data.URL, "https://storage.googleapis.com/antigravity-public/antigravity-cli/") {
		return executable{}, fmt.Errorf("Antigravity 版本清单无效")
	}
	file, err := b.download("Antigravity "+data.Version, data.URL, "sha512:"+data.SHA512)
	if err != nil {
		return executable{}, err
	}
	name := b.target.exe("agy")
	if strings.HasSuffix(data.URL, ".tar.gz") {
		err = b.unpack(file, path.Base(data.URL), dir, func(s string) string {
			if s == "antigravity" || s == "agy" {
				return name
			}
			return ""
		})
	} else {
		err = b.copyBinary(file, filepath.Join(dir, name))
	}
	return executable{version: data.Version, entry: name}, err
}

func (b *builder) kiro(dir string) (executable, error) {
	const root = "https://prod.download.cli.kiro.dev/stable/"
	var release struct {
		Version  string
		Packages []struct{ TargetTriple, FileType, Download, SHA256 string }
	}
	if err := b.json(root+"latest/manifest.json", &release); err != nil {
		return executable{}, err
	}
	triple := b.target.triple()
	if b.target.os == "darwin" {
		triple = "universal-apple-darwin"
	}
	for _, a := range release.Packages {
		if a.TargetTriple != triple || a.FileType != "zip" {
			continue
		}
		if !releaseTag.MatchString(release.Version) || !safePath(a.Download) || !strings.HasPrefix(a.Download, release.Version+"/") {
			return executable{}, fmt.Errorf("Kiro 版本清单无效")
		}
		file, err := b.download("Kiro "+release.Version, root+a.Download, a.SHA256)
		if err != nil {
			return executable{}, err
		}
		if err = b.unpack(file, a.Download, dir, keepAll); err != nil {
			return executable{}, err
		}
		entry, err := locate(dir, "kiro-cli")
		return executable{entry: entry, version: release.Version}, err
	}
	return executable{}, fmt.Errorf("Kiro 暂无适配该平台的离线包")
}

var cursorVersion = regexp.MustCompile("https://downloads[.]cursor[.]com/lab/([0-9A-Za-z_.-]+)/")

func (b *builder) cursor(dir string) (executable, error) {
	data, err := b.metadata("https://cursor.com/install")
	if err != nil {
		return executable{}, err
	}
	match := cursorVersion.FindStringSubmatch(string(data))
	if match == nil || !releaseTag.MatchString(match[1]) {
		return executable{}, fmt.Errorf("未找到 Cursor 版本")
	}
	url := match[0] + b.target.os + "/" + b.target.cpu() + "/agent-cli-package.tar.gz"
	digest, err := b.metadata(url + ".sha256")
	if err != nil {
		return executable{}, err
	}
	fields := strings.Fields(string(digest))
	if len(fields) == 0 {
		return executable{}, fmt.Errorf("无法确认 Cursor 的校验信息")
	}
	file, err := b.download("Cursor "+match[1], url, fields[0])
	if err != nil {
		return executable{}, err
	}
	if err = b.unpack(file, path.Base(url), dir, keepAll); err != nil {
		return executable{}, err
	}
	entry, err := locate(dir, "cursor-agent")
	return executable{entry: entry, version: match[1]}, err
}
