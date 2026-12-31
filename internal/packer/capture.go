package packer

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
	"orcabox/recipes"
)

// Binary sources are resolved only from the compiled catalog. Neither the
// remote agent table nor a saved request can choose a URL or a parser.
type artifactRecipe struct {
	schema.Recipe
	Artifact struct {
		Format, Metadata, Root, Archive string
		Entries                         []string
		Arches, Systems, Triples        map[string]string
	}
}

var artifacts = sync.OnceValue(func() map[string]artifactRecipe {
	var entries []artifactRecipe
	if json.Unmarshal(recipes.Agents, &entries) != nil {
		return nil
	}
	result := map[string]artifactRecipe{}
	for _, e := range entries {
		spec := e.Artifact
		switch spec.Format {
		case "release-archive":
			if e.Carrier != "github_release" || e.Package == "" || spec.Archive == "" {
				continue
			}
		case "channel-manifest", "platform-manifest", "package-list", "versioned-archive":
			if e.Carrier != "installer_capture" || !strings.HasPrefix(spec.Root, "https://") {
				continue
			}
		default:
			continue
		}
		result[e.ID] = e
	}
	return result
})

func trustedArtifact(r schema.Recipe) bool {
	e, ok := artifacts()[r.ID]
	return ok && e.Carrier == r.Carrier && e.Command == r.Command && e.Package == r.Package && e.URL == r.URL
}

func (r artifactRecipe) expand(p platform, value string) string {
	ext := ".tar.gz"
	if p.os == "windows" {
		ext = ".zip"
	}
	return strings.NewReplacer("{command}", r.Command, "{ext}", ext, "{triple}", p.triple(),
		"{os}", p.os, "{arch}", p.arch, "{cpu}", p.cpu()).Replace(value)
}

type artifact struct {
	version, url, digest, archive string
}

// These are release metadata formats, independent of launch identifiers.
// Only read installer text for a pinned version. Never execute it.
func (b *builder) resolveArtifact(r artifactRecipe) (artifact, error) {
	spec := r.Artifact
	errInvalid := fmt.Errorf("%s 版本或平台信息不匹配", r.Name)
	switch spec.Format {
	case "release-archive":
		name := r.expand(b.target, spec.Archive)
		a, version, err := b.github(r.Package, exact(name))
		return artifact{version, a.URL, a.Digest, name}, err
	case "platform-manifest":
		var data struct{ Version, URL, SHA512 string }
		if err := b.json(r.expand(b.target, spec.Metadata), &data); err != nil {
			return artifact{}, err
		}
		out := artifact{version: data.Version, url: data.URL, digest: "sha512:" + data.SHA512}
		if strings.HasSuffix(data.URL, ".tar.gz") {
			out.archive = path.Base(data.URL)
		}
		return out, nil
	case "channel-manifest":
		var channel struct {
			Version, State string
			ManifestURL    string `json:"manifest_url"`
		}
		if err := b.json(spec.Metadata, &channel); err != nil {
			return artifact{}, err
		}
		if !releaseTag.MatchString(channel.Version) || channel.State != "public" || !strings.HasPrefix(channel.ManifestURL, spec.Root) {
			return artifact{}, errInvalid
		}
		var manifest struct {
			Version           string
			ChecksumAlgorithm string `json:"checksum_algorithm"`
			Artifacts         map[string]struct{ URL, Checksum string }
		}
		if err := b.json(channel.ManifestURL, &manifest); err != nil {
			return artifact{}, err
		}
		if manifest.Version != channel.Version || manifest.ChecksumAlgorithm != "sha256" {
			return artifact{}, errInvalid
		}
		arch, system := b.target.arch, b.target.os
		if alt := spec.Arches[arch]; alt != "" {
			arch = alt
		}
		if alt := spec.Systems[system]; alt != "" {
			system = alt
		}
		a := manifest.Artifacts[arch+"_"+system]
		return artifact{version: channel.Version, url: a.URL, digest: a.Checksum}, nil
	case "package-list":
		var release struct {
			Version  string
			Packages []struct{ TargetTriple, FileType, Download, SHA256 string }
		}
		if err := b.json(spec.Root+spec.Metadata, &release); err != nil {
			return artifact{}, err
		}
		triple := b.target.triple()
		if alt := spec.Triples[b.target.os]; alt != "" {
			triple = alt
		}
		for _, a := range release.Packages {
			if a.TargetTriple != triple || a.FileType != "zip" {
				continue
			}
			if !safePath(a.Download) || !strings.HasPrefix(a.Download, release.Version+"/") {
				return artifact{}, errInvalid
			}
			return artifact{release.Version, spec.Root + a.Download, a.SHA256, a.Download}, nil
		}
		return artifact{}, fmt.Errorf("%s 暂无适配该平台的离线包", r.Name)
	case "versioned-archive":
		data, err := b.metadata(r.URL)
		if err != nil {
			return artifact{}, err
		}
		version := regexp.MustCompile(regexp.QuoteMeta(spec.Root) + `([0-9A-Za-z_.-]+)/`)
		match := version.FindStringSubmatch(string(data))
		if match == nil || !releaseTag.MatchString(match[1]) {
			return artifact{}, errInvalid
		}
		name := r.expand(b.target, spec.Archive)
		url := match[0] + name
		digest, err := b.metadata(url + ".sha256")
		if err != nil {
			return artifact{}, err
		}
		fields := strings.Fields(string(digest))
		if len(fields) == 0 {
			return artifact{}, errInvalid
		}
		return artifact{match[1], url, fields[0], name}, nil
	}
	return artifact{}, errInvalid
}

func (b *builder) capture(dir, id string) (executable, error) {
	r, ok := artifacts()[id]
	if !ok || !supportsPlatform(r.Platforms, b.target.os) {
		return executable{}, fmt.Errorf("没有适用于目标系统的官方离线文件")
	}
	a, err := b.resolveArtifact(r)
	if err != nil {
		return executable{}, err
	}
	// GitHub assets are already bound to the exact repository, release
	// tag and digest by github(). Other manifests use a pinned CDN prefix.
	if !releaseTag.MatchString(a.version) || !strings.HasPrefix(a.url, r.Artifact.Root) {
		return executable{}, fmt.Errorf("%s 版本或下载地址无效", r.Name)
	}
	file, err := b.download(r.Name+" "+a.version, a.url, a.digest)
	if err != nil {
		return executable{}, err
	}
	name := b.target.exe(r.Command)
	if a.archive == "" {
		f, err := os.Open(file)
		if err != nil {
			return executable{}, err
		}
		defer f.Close()
		err = localfs.NewFile(filepath.Join(dir, name), checkedReader{b.ctx, f}, 0700, 4<<30)
		return executable{version: a.version, entry: name}, err
	}
	filter := keepAll
	if len(r.Artifact.Entries) > 0 {
		filter = func(p string) string {
			if slices.Contains(r.Artifact.Entries, p) {
				return name
			}
			return ""
		}
	}
	if err = b.unpack(file, a.archive, dir, filter); err != nil {
		return executable{}, err
	}
	entry, err := locate(dir, name)
	return executable{version: a.version, entry: entry}, err
}
