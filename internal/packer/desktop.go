package packer

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"

	"orcabox/internal/schema"
)

func (p platform) desktop() (name, manifest string) {
	suffix := ""
	if p.arch == "arm64" {
		suffix = "-arm64"
	}
	switch p.os {
	case "windows":
		return "orca-windows-setup" + suffix + ".exe", "latest" + suffix + ".yml"
	case "darwin":
		return "orca-macos-" + p.cpu() + ".dmg", "latest-mac.yml"
	default:
		return "orca-linux" + suffix + ".AppImage", "latest-linux" + suffix + ".yml"
	}
}

// Read the exact file and checksum from electron-builder's update feed.
// The versioned URL avoids racing a release between lookup and download.
func desktopInfo(data []byte, name string) (version, digest string) {
	selected := false
	for _, line := range strings.Split(string(data), "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		val = strings.Trim(strings.TrimSpace(val), "'\"")
		switch key {
		case "version":
			version = val
		case "- url":
			selected = val == name
		case "sha512":
			if !selected {
				continue
			}
			if raw, err := base64.StdEncoding.DecodeString(val); err == nil && len(raw) == 64 {
				digest = "sha512:" + hex.EncodeToString(raw)
			}
			selected = false
		}
	}
	if !releaseTag.MatchString(version) {
		return "", ""
	}
	return version, digest
}

func (b *builder) orca() error {
	const root = "https://github.com/stablyai/orca/releases/"
	name, manifest := b.target.desktop()
	data, err := b.metadata(root + "latest/download/" + manifest)
	version, digest := desktopInfo(data, name)
	raw := root + "download/v" + version + "/" + name
	if err != nil || digest == "" {
		// API is a fallback for upstream feed format changes; the normal path
		// does not consume a user's anonymous GitHub API quota.
		asset, v, lookupErr := b.github("stablyai/orca", exact(name))
		if lookupErr != nil {
			return fmt.Errorf("无法定位 %s：%w", name, lookupErr)
		}
		version, raw, digest = v, asset.URL, asset.Digest
	}
	file, err := b.download("Orca "+version, raw, digest)
	if err != nil {
		return err
	}
	dest := "orca/" + name
	b.m.Orca = &schema.Payload{Path: dest, Version: version}
	b.sources = append(b.sources, source{file, dest, dest})
	return nil
}

func (b *builder) goose(dir string) (executable, error) {
	ext := ".tar.gz"
	if b.target.os == "windows" {
		ext = ".zip"
	}
	name := "goose-" + b.target.triple() + ext
	a, v, err := b.github("aaif-goose/goose", exact(name))
	if err != nil {
		return executable{}, err
	}
	file, err := b.download(a.Name, a.URL, a.Digest)
	if err != nil {
		return executable{}, err
	}
	if err = b.unpack(file, a.Name, dir, keepAll); err != nil {
		return executable{}, err
	}
	entry, err := locate(dir, b.target.exe("goose"))
	return executable{version: v, entry: entry}, err
}
