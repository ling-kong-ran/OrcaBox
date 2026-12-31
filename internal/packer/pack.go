// Package packer builds self-contained, portable OrcaBox archives.
// It is only linked into the online application. No agent or extension is
// started during packaging, including package-manager lifecycle scripts.
package packer

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"orcabox/internal/schema"
	"orcabox/internal/store"
)

type platform struct {
	os, arch string
}

func (p platform) exe(name string) string {
	if p.os == "windows" {
		return name + ".exe"
	}
	return name
}

func (p platform) cpu() string {
	if p.arch == "amd64" {
		return "x64"
	}
	return p.arch
}

func (p platform) triple() string {
	machine := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[p.arch]
	return machine + "-" + map[string]string{"windows": "pc-windows-msvc", "darwin": "apple-darwin", "linux": "unknown-linux-gnu"}[p.os]
}

var host = platform{runtime.GOOS, runtime.GOARCH}

// All commands, entry paths, and remote package names are validated before
// they reach filesystem operations or any package manager.
var (
	safeID     = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$")
	npmSpec    = regexp.MustCompile("^((?:@[a-zA-Z0-9][a-zA-Z0-9_.-]*/)?[a-zA-Z0-9][a-zA-Z0-9_.-]*)(?:@([a-zA-Z0-9][a-zA-Z0-9_.+-]*))?$")
	pySpec     = regexp.MustCompile("^([a-zA-Z0-9][a-zA-Z0-9_.-]*)(?:==([a-zA-Z0-9][a-zA-Z0-9_.+-]*))?$")
	releaseTag = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.+-]*$")
)

func Supported(r schema.Recipe) bool {
	if !store.ValidID(r.ID) || !store.ValidID(r.Command) || strings.TrimSpace(r.Name) == "" {
		return false
	}
	switch r.Carrier {
	case "npm_bundle":
		return npmSpec.MatchString(r.Package)
	case "github_release", "installer_capture":
		return trustedArtifact(r)
	case "python_wheel":
		return pySpec.MatchString(r.Package)
	default:
		return false
	}
}

func supportsPlatform(platforms []string, target string) bool {
	return len(platforms) == 0 || slices.Contains(platforms, target)
}

func validate(req schema.PackRequest) error {
	if !filepath.IsAbs(req.OutputDir) || !filepath.IsAbs(req.CacheDir) {
		return fmt.Errorf("请指定有效的输出目录和缓存目录")
	}
	switch req.TargetOS + "-" + req.TargetArch {
	case "windows-amd64", "windows-arm64", "darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64":
	default:
		return fmt.Errorf("请选择支持的目标系统和处理器")
	}
	switch req.PackType {
	case "full":
	case "update-agents":
		if len(req.Recipes) == 0 {
			return fmt.Errorf("请选择要更新的助手")
		}
	case "update-ext":
		if len(req.Extras) == 0 {
			return fmt.Errorf("请先添加要打包的扩展")
		}
	default:
		return fmt.Errorf("未知的离线包类型")
	}
	seen := map[string]bool{}
	for _, r := range req.Recipes {
		if !Supported(r) {
			return fmt.Errorf("%s 暂不支持离线打包", r.Name)
		}
		platforms := r.Platforms
		if trustedArtifact(r) {
			platforms = artifacts()[r.ID].Platforms
		}
		if !supportsPlatform(platforms, req.TargetOS) {
			return fmt.Errorf("%s 暂不支持目标系统，请调整选择", r.Name)
		}
		id, cmd := "agent/"+strings.ToLower(r.ID), "cmd/"+strings.ToLower(r.Command)
		if seen[id] || seen[cmd] {
			return fmt.Errorf("助手名称或命令重复：%s", r.Name)
		}
		seen[id], seen[cmd] = true, true
	}
	for i := range req.Extras {
		x := &req.Extras[i]
		if err := store.ValidateExtra(x, true); err != nil {
			return err
		}
		id := x.Kind + "/" + strings.ToLower(x.ID)
		if seen[id] {
			return fmt.Errorf("扩展名称无效或重复：%s", x.Name)
		}
		seen[id] = true
		if x.Source == "local" {
			info, err := os.Lstat(x.Target)
			if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("找不到 %s 的本地文件夹，请重新添加", x.Name)
			}
			for _, dir := range []string{req.OutputDir, req.CacheDir} {
				if rel, err := filepath.Rel(x.Target, dir); err == nil && filepath.IsLocal(rel) {
					return fmt.Errorf("输出目录与缓存目录不能位于扩展 %s 内", x.Name)
				}
			}
		}
	}
	return nil
}

type builder struct {
	inBatch                                           bool // individual assets share the batch's existing concurrency limit
	ctx                                               context.Context
	client                                            *http.Client
	work, cache                                       string
	target                                            platform
	m                                                 schema.Manifest
	progress                                          schema.Progress
	pending                                           *checkpoint
	npmBundles                                        map[string]*npmBundle
	percent                                           int
	itemEnd                                           int
	message                                           string
	sources                                           []source
	nodeVersion, nodeHost, npmCLI, uvHost, pythonHost string
	releases                                          map[string]ghRelease
}

type source struct {
	local, dest string
	executable  string // archive-relative path, for cross-building on Windows
}

func (b *builder) report(percent int, message, detail string) {
	b.percent, b.message = percent, message
	b.progress(percent, message, detail)
}
func (b *builder) log(detail string) {
	b.progress(b.percent, b.message, detail)
}

// Pack publishes the final ZIP only after every requested payload has been
// materialized successfully. A canceled job leaves no partial archive.
func Pack(ctx context.Context, req schema.PackRequest, progress schema.Progress) (string, error) {
	return pack(ctx, req, progress, &http.Client{
		Timeout: 45 * time.Minute,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 8 || r.URL.Scheme != "https" || r.URL.User != nil {
				return fmt.Errorf("下载重定向无效")
			}
			return nil
		},
	})
}

func pack(ctx context.Context, req schema.PackRequest, progress schema.Progress, client *http.Client) (string, error) {
	req.Extras = append([]schema.Extra(nil), req.Extras...)
	if req.PackType == "update-ext" {
		req.Recipes = nil
	}
	if req.PackType == "update-agents" {
		req.Extras = nil
	}
	if err := validate(req); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if progress == nil {
		progress = func(int, string, string) {}
	}
	lock, err := lockCache(req.CacheDir)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := os.MkdirAll(req.CacheDir, 0700); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(req.CacheDir, "job-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	b := &builder{
		ctx: ctx, client: client, work: work, cache: req.CacheDir,
		target: platform{req.TargetOS, req.TargetArch},
		m: schema.Manifest{
			SchemaVersion: schema.SchemaVersion, PackType: req.PackType,
			TargetOS: req.TargetOS, TargetArch: req.TargetArch, CreatedAt: time.Now().UTC(),
			Runtimes: map[string]schema.Payload{}, Agents: []schema.Agent{}, Files: map[string]string{},
		},
		progress: progress, releases: map[string]ghRelease{},
	}
	b.report(2, "正在准备离线包", fmt.Sprintf("%s · %s/%s", req.PackType, req.TargetOS, req.TargetArch))
	if err := os.MkdirAll(req.OutputDir, 0755); err != nil {
		return "", fmt.Errorf("无法创建输出目录：%w", err)
	}
	if err = b.beginCheckpoint(req); err != nil {
		return "", fmt.Errorf("无法保存打包进度：%w", err)
	}
	if req.PackType != "update-ext" {
		b.report(5, "正在获取 Orca 工作台", "")
		if err = b.orca(); err != nil {
			return "", fmt.Errorf("获取 Orca 失败：%w", err)
		}
		if req.PackType == "full" {
			b.report(18, "正在准备离线运行环境", "")
			if err = b.ensureRuntime("node"); err != nil {
				return "", err
			}
		}
	}
	total := len(req.Recipes) + len(req.Extras)
	for i, r := range req.Recipes {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		b.itemEnd = 25 + 48*(i+1)/total
		b.report(25+48*i/total, "正在准备 "+r.Name, "")
		if err = b.agent(r); err != nil {
			return "", fmt.Errorf("准备 %s 失败：%w", r.Name, err)
		}
	}
	for i, x := range req.Extras {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		b.itemEnd = 25 + 48*(i+len(req.Recipes)+1)/total
		b.report(25+48*(i+len(req.Recipes))/total, "正在整理 "+x.Name, "")
		if err = b.extra(x); err != nil {
			return "", fmt.Errorf("准备扩展 %s 失败：%w", x.Name, err)
		}
	}
	output, err := b.archive(req.OutputDir)
	if err == nil {
		if e := removeCheckpoint(req.CacheDir); e != nil {
			b.log("无法清除已完成的打包记录：" + e.Error())
		}
	}
	return output, err
}

type executable struct {
	version, entry, runtime string
}

func (b *builder) agent(r schema.Recipe) error {
	dest := path.Join("agents", r.ID)
	local := filepath.Join(b.work, filepath.FromSlash(dest))
	if err := os.MkdirAll(local, 0700); err != nil {
		return err
	}
	var exe executable
	var err error
	switch r.Carrier {
	case "npm_bundle":
		exe, err = b.npm(local, r.Package, r.Command)
	case "python_wheel":
		exe, err = b.python(local, r.Package, r.Command)
	case "github_release", "installer_capture":
		exe, err = b.capture(local, r.ID)
	}
	if err != nil {
		return err
	}
	if err = b.ensureRuntime(exe.runtime); err != nil {
		return err
	}
	b.sources = append(b.sources, source{local, dest, path.Join(dest, exe.entry)})
	b.m.Agents = append(b.m.Agents, schema.Agent{
		ID: r.ID, Name: r.Name, Version: exe.version, Command: r.Command, Carrier: r.Carrier,
		Runtime: exe.runtime, Path: dest, Entry: exe.entry,
	})
	b.log(r.Name + " · " + exe.version)
	return nil
}

func (b *builder) extra(x schema.Extra) error {
	if x.Source == "http" {
		x.Runtime, x.Entry = "", ""
		b.m.MCPs = append(b.m.MCPs, x)
		return nil
	}
	dest := path.Join(x.Kind+"s", x.ID)
	local := x.Target
	if x.Source != "local" {
		local = filepath.Join(b.work, filepath.FromSlash(dest))
		if err := os.MkdirAll(local, 0700); err != nil {
			return err
		}
		var exe executable
		var err error
		if x.Source == "npm" {
			exe, err = b.npm(local, x.Target, x.Entry)
		} else {
			exe, err = b.python(local, x.Target, x.Entry)
		}
		if err != nil {
			return err
		}
		x.Entry, x.Runtime = exe.entry, exe.runtime
		b.log(x.Name + " · " + exe.version)
	}
	if err := b.ensureRuntime(x.Runtime); err != nil {
		return err
	}
	x.Target = dest
	b.sources = append(b.sources, source{local, dest, path.Join(dest, x.Entry)})
	switch x.Kind {
	case "skill":
		b.m.Skills = append(b.m.Skills, x)
	case "mcp":
		b.m.MCPs = append(b.m.MCPs, x)
	default:
		b.m.Extensions = append(b.m.Extensions, x)
	}
	return nil
}
