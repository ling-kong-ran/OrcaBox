package packer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"orcabox/internal/localfs"
)

// Give an active dependency graph time to finish. Restarting a progressing
// lookup as a full npm install is especially expensive on slower networks.
const npmResolveLimit = 3 * time.Minute

type npmLockFile struct {
	LockfileVersion int                        `json:"lockfileVersion"`
	Requires        bool                       `json:"requires"`
	Packages        map[string]json.RawMessage `json:"packages"`
}

var errNPMMetadata = errors.New("npm 依赖记录与发布信息不一致")

// An exact registry request goes into an empty, private project. The only
// state shared between attempts is npm's own content-addressed metadata cache.
func createNPMProject(dir string, pkg npmPackage) error {
	return localfs.AtomicJSON(filepath.Join(dir, "package.json"), map[string]any{
		"name": "orcabox-resolver", "private": true, "dependencies": map[string]string{pkg.Name: pkg.Version},
	})
}

func readNPMLock(name string) (npmLockFile, error) {
	var lock npmLockFile
	f, size, err := openNPMFile(name, 16<<20)
	if err != nil {
		return lock, err
	}
	defer f.Close()
	if !localfs.SingleLink(f) {
		return lock, errNPMMetadata
	}
	body, err := io.ReadAll(io.LimitReader(f, size+1))
	if err != nil || int64(len(body)) != size || json.Unmarshal(body, &lock) != nil || lock.LockfileVersion != 3 || len(lock.Packages) == 0 {
		return lock, errNPMMetadata
	}
	return lock, nil
}

// npm writes this hidden lock even when --no-package-lock suppresses the
// project's visible lock. It records the integrity of the installed tarball.
func verifyNPMInstall(dir string, pkg npmPackage) error {
	lock, err := readNPMLock(filepath.Join(dir, "node_modules", ".package-lock.json"))
	if err != nil {
		return err
	}
	var root struct{ Version, Integrity string }
	if json.Unmarshal(lock.Packages["node_modules/"+pkg.Name], &root) != nil ||
		root.Version != pkg.Version || root.Integrity != pkg.Dist.Integrity {
		return errNPMMetadata
	}
	return nil
}

// npm accepts platform predicates as either a single label or a list of
// allowed and excluded labels. A negation takes precedence over inclusions.
type npmLabels []string

func (values *npmLabels) UnmarshalJSON(raw []byte) error {
	if len(raw) > 0 && raw[0] == '"' {
		var label string
		if err := json.Unmarshal(raw, &label); err != nil {
			return err
		}
		*values = npmLabels{label}
		return nil
	}
	return json.Unmarshal(raw, (*[]string)(values))
}

func (values npmLabels) includes(target string) bool {
	if len(values) == 0 {
		return true
	}
	if target == "" {
		return false
	}
	if len(values) == 1 && values[0] == "any" {
		return true
	}
	positive, match := false, false
	for _, label := range values {
		if excluded, ok := strings.CutPrefix(label, "!"); ok {
			if target == excluded {
				return false
			}
		} else {
			positive = true
			match = match || label == target
		}
	}
	return !positive || match
}

type resolvedNPMNode struct {
	lockedPackage
	OS, CPU, Libc                  npmLabels
	Dependencies, PeerDependencies map[string]string
	PeerDependenciesMeta           map[string]struct{ Optional bool }
}

func (node resolvedNPMNode) supports(target platform) bool {
	osID, libc := target.os, ""
	if osID == "windows" {
		osID = "win32"
	}
	if osID == "linux" {
		libc = "glibc"
	}
	return node.OS.includes(osID) && node.CPU.includes(target.cpu()) && node.Libc.includes(libc)
}

// Search nested dependencies first, then each enclosing node_modules scope.
// npm has already resolved the ranges. Do not flatten or select versions here.
func (lock *npmLockFile) lookup(parent, name string) string {
	for {
		candidate := parent + "/node_modules/" + name
		if lock.Packages[candidate] != nil {
			return candidate
		}
		last := strings.LastIndex(parent, "/node_modules/")
		if last < 0 {
			return "node_modules/" + name
		}
		parent = parent[:last]
	}
}

func requiredNPMDeps(deps, optional map[string]string) map[string]string {
	d := maps.Clone(deps)
	for name := range optional {
		delete(d, name)
	}
	return d
}

// Only omit unsupported optional branches. If a required package would be
// lost or an optional branch has an ambiguous layout, let npm materialize it.
// Keep the original per-package metadata in the target's hidden lock, and pass
// just the concrete, validated selection to the registry / SHA-512 checks.
func (lock *npmLockFile) targetPlan(pkg npmPackage, target platform) ([]npmTarball, error) {
	if len(lock.Packages) > 2049 {
		return nil, errNPMMetadata
	}
	var project struct{ Dependencies map[string]string }
	if json.Unmarshal(lock.Packages[""], &project) != nil || len(project.Dependencies) != 1 || project.Dependencies[pkg.Name] != pkg.Version {
		return nil, errNPMMetadata
	}
	delete(lock.Packages, "")
	nodes := make(map[string]resolvedNPMNode, len(lock.Packages))
	for p, record := range lock.Packages {
		var node resolvedNPMNode
		if json.Unmarshal(record, &node) != nil || node.Dev || node.InBundle || node.Link || node.DevOptional || !safePath(p) {
			return nil, errNPMMetadata
		}
		nodes[p] = node
	}
	head := "node_modules/" + pkg.Name
	root, ok := nodes[head]
	if !ok || root.Optional || !root.supports(target) || (pkg.Dist.Tarball != "" && root.Resolved != pkg.Dist.Tarball) ||
		!maps.Equal(root.OptionalDependencies, pkg.OptionalDependencies) ||
		!maps.Equal(requiredNPMDeps(root.Dependencies, root.OptionalDependencies), requiredNPMDeps(pkg.Dependencies, pkg.OptionalDependencies)) {
		return nil, errNPMMetadata
	}
	selected := make(map[string]lockedPackage)
	queue := []string{head}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if _, ok := selected[p]; ok {
			continue
		}
		node := nodes[p]
		selected[p] = lockedPackage{Name: node.Name, Version: node.Version, Resolved: node.Resolved, Integrity: node.Integrity}
		follow := func(name, spec string, optional, optionalPeer bool) bool {
			if !storePackageName(name) {
				return false
			}
			loc := lock.lookup(p, name)
			child, ok := nodes[loc]
			if !ok {
				return optionalPeer
			}
			// npm installs aliases under the requested name but the archive
			// and package.json carry the published identity. Require agreement
			// with the declaring edge before using that identity for the URL.
			if alias, ok := strings.CutPrefix(spec, "npm:"); ok {
				published := child.Name
				if published == "" {
					published = name
				}
				if alias != published && !strings.HasPrefix(alias, published+"@") {
					return false
				}
			} else if child.Name != "" && child.Name != name {
				return false
			}
			if !child.supports(target) {
				return optional && child.Optional
			}
			if !node.Optional && !optional && child.Optional {
				return false
			}
			if _, seen := selected[loc]; !seen {
				queue = append(queue, loc)
			}
			return true
		}
		for name, spec := range node.Dependencies {
			if _, optional := node.OptionalDependencies[name]; !optional && !follow(name, spec, false, false) {
				return nil, errNPMMetadata
			}
		}
		for name, spec := range node.OptionalDependencies {
			if !follow(name, spec, true, false) {
				return nil, errNPMMetadata
			}
		}
		for name, spec := range node.PeerDependencies {
			optional := node.PeerDependenciesMeta[name].Optional
			if !follow(name, spec, optional, optional) {
				return nil, errNPMMetadata
			}
		}
	}
	for p, node := range nodes {
		if _, ok := selected[p]; !ok {
			if !node.Optional {
				return nil, errNPMMetadata
			}
			delete(lock.Packages, p)
		}
	}
	raw, err := json.Marshal(struct {
		LockfileVersion int
		Packages        map[string]lockedPackage
	}{lock.LockfileVersion, selected})
	if err != nil {
		return nil, err
	}
	return lockedPlan(raw, pkg)
}

type npmResolver func(context.Context, string, []string) error

func (b *builder) resolveNPMLock(pkg npmPackage, run npmResolver) ([]byte, []npmTarball, error) {
	dir, err := os.MkdirTemp(b.work, "resolve-npm-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(dir)
	if err = createNPMProject(dir, pkg); err != nil {
		return nil, nil, err
	}
	args := append(b.npmInstallArgs(dir), "--package-lock-only", "--lockfile-version=3",
		"--allow-git=none", "--allow-remote=none", "--allow-file=none", "--allow-directory=none")
	ctx, cancel := context.WithTimeout(b.ctx, npmResolveLimit)
	defer cancel()
	if err = run(ctx, dir, args); err != nil {
		return nil, nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	lock, err := readNPMLock(filepath.Join(dir, "package-lock.json"))
	if err != nil {
		return nil, nil, err
	}
	plan, err := lock.targetPlan(pkg, b.target)
	if err != nil || len(plan) == 0 {
		return nil, nil, err
	}
	body, err := json.Marshal(lock)
	return body, plan, err
}

func (b *builder) runNPMResolver(ctx context.Context, dir string, args []string) error {
	return b.runTool(ctx, dir, b.nodeHost, append(args, "--loglevel=http"), &npmActivity{})
}

func (b *builder) installResolvedNPM(dir string, pkg npmPackage, run npmResolver) (bool, error) {
	if b.npmCacheKey(pkg) == "" {
		return false, nil
	}
	if err := b.ctx.Err(); err != nil {
		return false, err
	}
	b.report(b.percent, "正在解析 "+pkg.Name+" "+pkg.Version+" 的离线依赖", "正在核对可复用的 npm 依赖版本")
	raw, plan, err := b.resolveNPMLock(pkg, run)
	if b.ctx.Err() != nil {
		return false, b.ctx.Err()
	}
	if err != nil || len(plan) == 0 {
		b.report(b.percent, "正在使用 npm 安装 "+pkg.Name+" 的离线依赖", "")
		return false, nil
	}
	return b.installNPMPlan(dir, pkg, plan, raw)
}
