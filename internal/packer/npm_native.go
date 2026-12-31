package packer

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"orcabox/internal/localfs"
)

// Some npm CLIs consist of a small wrapper and a set of platform packages.
// Discover the published variants from metadata, without invoking installation
// scripts or maintaining a list of specific vendors, versions or commands.
var variantName = regexp.MustCompile("^(.+)-(windows|win32|darwin|linux|linuxmusl)-(x64|arm64)(-baseline|-musl|-musl-baseline|-baseline-musl)?$")

type nativeRelease struct {
	spec, command string
}

func variantCommand(pkg npmPackage, requested string) (string, bool) {
	var bins map[string]string
	var file string
	if json.Unmarshal(pkg.Bin, &bins) == nil && len(bins) > 0 {
		if requested != "" && bins[requested] == "" {
			return "", false
		}
		if requested == "" {
			for name, entry := range bins {
				if len(bins) == 1 || name == strings.TrimSuffix(path.Base(entry), ".exe") {
					if requested != "" {
						return "", false
					}
					requested = name
				}
			}
			if requested == "" {
				return "", false
			}
		}
		file = bins[requested]
	} else {
		_ = json.Unmarshal(pkg.Bin, &file)
		if requested == "" {
			requested = path.Base(pkg.Name)
		}
	}
	if !safeID.MatchString(requested) {
		return "", false
	}
	return requested, strings.TrimSuffix(path.Base(file), ".exe") == requested
}

func nativeVariant(pkg npmPackage, requested string, target platform) (nativeRelease, bool) {
	if len(pkg.OptionalDependencies) == 0 {
		return nativeRelease{}, false
	}
	cmd, binaryEntry := variantCommand(pkg, requested)
	if cmd == "" {
		return nativeRelease{}, false
	}
	family := ""
	var choices [2]string
	for name, version := range pkg.OptionalDependencies {
		parts := variantName.FindStringSubmatch(name)
		// A mixed set can contain platform libraries, e.g. a PTY, that are
		// required alongside the JS entry. Keep those in the normal tree.
		if parts == nil || !storePackageName(name) || family != "" && family != parts[1] {
			return nativeRelease{}, false
		}
		family = parts[1]
		if family != pkg.Name && !binaryEntry {
			return nativeRelease{}, false
		}
		osName := parts[2]
		if osName == "win32" {
			osName = "windows"
		}
		if osName != target.os || parts[3] != target.cpu() || strings.Contains(parts[4], "musl") {
			continue
		}
		spec := name + "@" + version
		if alias, ok := strings.CutPrefix(version, "npm:"); ok {
			m := npmSpec.FindStringSubmatch(alias)
			if m == nil || !storePackageName(m[1]) || (m[2] != pkg.Version && m[2] != pkg.Version+strings.TrimPrefix(name, family)) {
				return nativeRelease{}, false
			}
			spec = alias
		} else if version != pkg.Version {
			return nativeRelease{}, false
		}
		rank := 0
		if parts[4] == "-baseline" {
			rank = 1
		}
		if choices[rank] != "" {
			return nativeRelease{}, false
		}
		choices[rank] = spec
	}
	// An offline package may end up on an older CPU than the build host.
	selected := choices[1]
	if selected == "" {
		selected = choices[0]
	}
	return nativeRelease{selected, cmd}, selected != ""
}

// A matching dependency name alone isn't enough to discard the JS wrapper.
// Stage a candidate separately and fall back to the complete dependency tree
// when it contains a library or an incompatible target instead of the CLI.
func (b *builder) nativeNPM(dest string, pkg npmPackage, variant nativeRelease) (executable, error) {
	platformPkg, err := b.npmMetadata(variant.spec)
	if err != nil {
		return executable{}, err
	}
	if !strings.HasSuffix(variant.spec, "@"+platformPkg.Version) {
		return executable{}, fmt.Errorf("平台依赖与声明版本不一致")
	}
	if !(resolvedNPMNode{OS: platformPkg.OS, CPU: platformPkg.CPU, Libc: platformPkg.Libc}).supports(b.target) {
		return executable{}, nil
	}
	dir, err := os.MkdirTemp(b.work, "npm-native-")
	if err != nil {
		return executable{}, err
	}
	defer os.RemoveAll(dir)
	if err = b.untarNPM(platformPkg, dir); err != nil {
		return executable{}, err
	}
	filename := b.target.exe(variant.command)
	entry, err := locate(dir, filename)
	if err != nil {
		src, lookupErr := locate(dir, filename+".br")
		if lookupErr != nil {
			return executable{}, nil
		}
		if err = b.ensureNPM(); err != nil {
			return executable{}, err
		}
		// Use only Node's standard decompressor on the verified archive.
		entry = strings.TrimSuffix(src, ".br")
		const inflate = "const fs=require('node:fs'),z=require('node:zlib'); require('node:stream/promises').pipeline(fs.createReadStream(process.argv[1]),z.createBrotliDecompress(),fs.createWriteStream(process.argv[2],{flags:'wx',mode:0o700})).catch(()=>process.exit(1))"
		if err = b.tool(dir, b.nodeHost, "-e", inflate, src, entry); err != nil {
			return executable{}, err
		}
		if err = os.Remove(filepath.Join(dir, filepath.FromSlash(src))); err != nil {
			return executable{}, err
		}
	}
	// dest is the empty agent or MCP staging directory under b.work.
	if err = os.Remove(dest); err != nil {
		return executable{}, err
	}
	if err = localfs.ReplaceFile(dir, dest); err != nil {
		return executable{}, err
	}
	return executable{version: pkg.Version, entry: entry}, nil
}
