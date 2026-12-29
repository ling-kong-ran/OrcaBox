package packer

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type npmPackage struct {
	Name, Version                                                 string
	Bin                                                           json.RawMessage
	OS, CPU, Libc                                                 npmLabels
	Dependencies, OptionalDependencies, PeerDependencies, Engines map[string]string
	Dist                                                          struct{ Integrity, Tarball string }
}

func (b *builder) npmMetadata(spec string) (npmPackage, error) {
	parts := npmSpec.FindStringSubmatch(spec)
	var pkg npmPackage
	if parts == nil {
		return pkg, fmt.Errorf("npm 包名无效")
	}
	tag := parts[2]
	if tag == "" {
		tag = "latest"
	}
	if err := b.json("https://registry.npmjs.org/"+parts[1]+"/"+tag, &pkg); err != nil {
		return pkg, err
	}
	if pkg.Name != parts[1] || !releaseTag.MatchString(pkg.Version) {
		return pkg, fmt.Errorf("npm 无法解析 %s 的版本", spec)
	}
	return pkg, nil
}

func (b *builder) untarNPM(pkg npmPackage, dir string) error {
	raw := pkg.Dist.Tarball
	if !strings.HasPrefix(raw, "https://registry.npmjs.org/") || !strings.HasSuffix(raw, ".tgz") {
		return fmt.Errorf("%s 下载地址不受支持", pkg.Name)
	}
	if !strings.HasPrefix(pkg.Dist.Integrity, "sha512-") {
		return fmt.Errorf("%s 缺少发布校验码", pkg.Name)
	}
	digest, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(pkg.Dist.Integrity, "sha512-"))
	if err != nil || len(digest) != 64 {
		return fmt.Errorf("%s 的发布校验码无效", pkg.Name)
	}
	file, err := b.download(pkg.Name+" "+pkg.Version, raw, "sha512:"+hex.EncodeToString(digest))
	if err != nil {
		return err
	}
	return b.unpack(file, "package.tgz", dir, func(s string) string {
		if strings.HasPrefix(s, "package/") {
			return strings.TrimPrefix(s, "package/")
		}
		return ""
	})
}

// npm resolves dependencies for the target OS, CPU and libc. Use an empty
// project and private config. Ignoring all scripts also prevents a package's
// install hook from fetching code that would be absent on the offline host.
func (b *builder) installNPM(dir string, pkg npmPackage) error {
	if b.restoreNPM(dir, pkg) {
		b.log(fmt.Sprintf("已校验并复用 %s %s 的离线依赖（%d 个文件）", pkg.Name, pkg.Version, len(b.npmBundles[dir].Files)))
		return nil
	}
	if err := b.ctx.Err(); err != nil {
		return err
	}
	if len(pkg.Dependencies)+len(pkg.OptionalDependencies)+len(pkg.PeerDependencies) == 0 {
		return b.installStandaloneNPM(dir, pkg)
	}
	if err := b.ensureNPM(); err != nil {
		return err
	}
	if ok, err := b.installResolvedNPM(dir, pkg, b.runNPMResolver); ok || err != nil {
		return err
	}
	return b.installNPMDirectory(dir, pkg)
}

// No lookup or npm process is needed for a self-contained package. Use
// the same streaming, verification and cache path as a resolved dependency
// tree when the registry supplies canonical metadata.
func (b *builder) installStandaloneNPM(dir string, pkg npmPackage) error {
	root := "node_modules/" + pkg.Name
	record, err := json.Marshal(map[string]string{
		"version": pkg.Version, "resolved": pkg.Dist.Tarball, "integrity": pkg.Dist.Integrity,
	})
	if err != nil {
		return err
	}
	lock, err := json.Marshal(npmLockFile{LockfileVersion: 3, Requires: true, Packages: map[string]json.RawMessage{root: record}})
	if err != nil {
		return err
	}
	if plan, err := lockedPlan(lock, pkg); err == nil && len(plan) == 1 {
		if ok, err := b.installNPMPlan(dir, pkg, plan, lock); ok || err != nil {
			return err
		}
	}
	return b.untarNPM(pkg, filepath.Join(dir, filepath.FromSlash(root)))
}

// Let npm perform all resolution and platform handling for trees that cannot
// be safely represented by the archive-only path.
func (b *builder) installNPMDirectory(dir string, pkg npmPackage) error {
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte("{\"private\":true}\n"), 0600); err != nil {
		return err
	}
	args := append(b.npmInstallArgs(dir), "--no-save", "--no-package-lock", "--", pkg.Name+"@"+pkg.Version)
	b.log("正在准备 " + pkg.Name + " 的离线依赖")
	if err := b.tool(dir, b.nodeHost, args...); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(dir, "node_modules", filepath.FromSlash(pkg.Name), "package.json"))
	if err != nil {
		return err
	}
	if !sameNPMPackage(data, pkg) {
		return fmt.Errorf("%s 的安装信息与发布版本不一致", pkg.Name)
	}
	if pkg.Dist.Integrity != "" {
		// A stale registry response for the same version must never be
		// cached under a different publisher digest after a fallback.
		if err := verifyNPMInstall(dir, pkg); err != nil {
			return err
		}
	}
	b.saveNPM(dir, pkg)
	return nil
}

// Both the metadata-only resolver and the normal installer use exactly
// the same target platform, network limits and private configuration.
func (b *builder) npmInstallArgs(dir string) []string {
	osID := b.target.os
	if osID == "windows" {
		osID = "win32"
	}
	args := []string{b.npmCLI, "install", "--prefix=" + dir, "--no-audit", "--no-fund", "--no-update-notifier",
		"--ignore-scripts", "--no-bin-links", "--include=optional", "--omit=dev", "--loglevel=error",
		"--registry=https://registry.npmjs.org/", "--os=" + osID, "--cpu=" + b.target.cpu(),
		"--cache=" + filepath.Join(b.cache, "npm"), "--prefer-offline", "--fetch-retries=2",
		"--maxsockets=20", "--fetch-timeout=90000", "--fetch-retry-factor=2",
		"--fetch-retry-mintimeout=1200", "--fetch-retry-maxtimeout=5000",
		"--userconfig=" + filepath.Join(b.work, "user.npmrc"), "--globalconfig=" + filepath.Join(b.work, "global.npmrc"),
		"--git=" + filepath.Join(b.work, "disabled-git"),
	}
	if b.target.os == "linux" {
		args = append(args, "--libc=glibc")
	}
	return args
}

func npmBin(pkg npmPackage, cmd string) (string, error) {
	var single string
	if json.Unmarshal(pkg.Bin, &single) == nil && single != "" {
		return single, nil
	}
	var bins map[string]string
	if json.Unmarshal(pkg.Bin, &bins) != nil || len(bins) == 0 {
		return "", fmt.Errorf("%s 没有可用的启动程序", pkg.Name)
	}
	if bins[cmd] != "" {
		return bins[cmd], nil
	}
	if bins[path.Base(pkg.Name)] != "" {
		return bins[path.Base(pkg.Name)], nil
	}
	if len(bins) == 1 {
		for _, s := range bins {
			return s, nil
		}
	}
	return "", fmt.Errorf("%s 包含多个入口，请在配方中指定命令", pkg.Name)
}

func (b *builder) npm(dir, spec, cmd string) (executable, error) {
	pkg, err := b.npmMetadata(spec)
	if err != nil {
		return executable{}, err
	}
	if variant, ok := nativeVariant(pkg, cmd, b.target); ok {
		exe, err := b.nativeNPM(dir, pkg, variant)
		if err != nil || exe.entry != "" {
			return exe, err
		}
	}
	bin, err := npmBin(pkg, cmd)
	if err != nil {
		return executable{}, err
	}
	bin = strings.TrimPrefix(bin, "./")
	if !safePath(bin) {
		return executable{}, fmt.Errorf("npm 入口路径无效")
	}
	root := path.Join("node_modules", pkg.Name)
	if err = b.installNPM(dir, pkg); err != nil {
		return executable{}, err
	}
	entry := path.Join(root, bin)
	if !b.npmEntry(dir, entry) {
		return executable{}, fmt.Errorf("%s 缺少入口 %s", pkg.Name, bin)
	}
	rt := "node"
	if pkg.Engines["bun"] != "" && pkg.Engines["node"] == "" {
		rt = "bun"
	}
	if strings.HasSuffix(strings.ToLower(entry), ".exe") {
		rt = ""
	}
	return executable{version: pkg.Version, entry: entry, runtime: rt}, nil
}
