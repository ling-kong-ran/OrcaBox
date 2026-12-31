package installer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"orcabox/internal/extensions"
	"orcabox/internal/schema"
)

type checkedReader struct {
	ctx context.Context
	r   io.Reader
}

func (c checkedReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func writePayload(name string, r io.Reader, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	out, err := createPayload(name, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, r)
	return errors.Join(err, out.Close())
}

func createPayload(name string, mode os.FileMode) (*os.File, error) {
	perm := os.FileMode(0600)
	if mode&0111 != 0 {
		perm = 0700
	}
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
}

func (b *bundle) stagingSize(skipSetup bool) uint64 {
	var size uint64
	for _, f := range b.File {
		if f.Name == "manifest.json" || skipSetup && b.manifest.Orca != nil && f.Name == b.manifest.Orca.Path {
			continue
		}
		size += f.UncompressedSize64
	}
	return size
}

type deployment struct {
	state          schema.State
	stage          string
	changed        map[string]bool
	backupOrcaData bool
	closeOrca      bool
	stopOrcaBefore time.Time    // one-use consent, never read from an archive or saved state
	upgrade        func() error // explicit consent for this install only, never serialized
	setupPin       *os.File     // denies writes and replacement during this Windows update
	verifiedSetup  schema.Payload
}

func (d *deployment) releaseSetup() {
	if d.setupPin != nil {
		d.setupPin.Close()
		d.setupPin = nil
	}
}

// Do not read, replace or take ownership of another assistant's launcher
// during a partial update. File-level moves use the same journal as a
// service-only save. Older whole-bin snapshots remain valid.
func (d *deployment) stageLaunchers() error {
	if err := writeLaunchers(d.stage, &d.state); err != nil {
		return err
	}
	if d.state.CanRollback && len(d.state.ServiceAgents()) < len(d.state.Agents) {
		entries, err := os.ReadDir(filepath.Join(d.stage, "bin"))
		if err != nil {
			return err
		}
		delete(d.changed, "bin")
		for _, entry := range entries {
			d.changed["bin/"+entry.Name()] = true
		}
	}
	return nil
}

func plan(stage string, req schema.InstallRequest, m schema.Manifest, old *schema.State) *deployment {
	next := schema.State{Manifest: m, InstallDir: req.InstallDir, InstalledAt: time.Now().UTC(), Gateway: req.Gateway, CanRollback: old != nil, Isolated: req.Isolated}
	// Per-file hashes belong to the transfer. Do not expose potentially large
	// lists of filenames or the credentials of the current user in the state.
	next.Files = nil
	next.ServiceAgentIDs = agentIDs(m.Agents)
	next.Agents = []schema.Agent{}
	next.Runtimes = map[string]schema.Payload{}
	next.Skills = nil
	next.MCPs = nil
	next.Extensions = nil
	if old != nil {
		next.OrcaBackupDir, next.OrcaUpgradedFrom = old.OrcaBackupDir, old.OrcaUpgradedFrom
		next.ChatDefaultConfigured = old.ChatDefaultConfigured
		next.NativeConfig = old.NativeConfig
		if m.PackType == "update-ext" {
			next.ServiceAgentIDs = slices.Clone(old.ServiceAgentIDs)
		}
		next.OrcaModel = old.OrcaModel
		next.Model = old.Model
		next.Models = slices.Clone(old.Models)
		next.ModelAPIs = old.ModelAPIs
		next.CatalogReady = old.CatalogReady
		if next.Gateway == "" {
			next.Gateway = old.Gateway
		}
		if m.Orca == nil {
			next.Orca = old.Orca
		}
		next.Agents = slices.Clone(old.Agents)
		maps.Copy(next.Runtimes, old.Runtimes)
		next.Skills = slices.Clone(old.Skills)
		next.MCPs = slices.Clone(old.MCPs)
		next.Extensions = slices.Clone(old.Extensions)
		next.ExtensionFiles = maps.Clone(old.ExtensionFiles)
		next.Plugins = slices.Clone(old.Plugins)
	}
	if req.Model != nil {
		next.Model = *req.Model
	}
	if req.Models != nil || req.CatalogReady {
		next.Models = slices.Clone(req.Models)
		next.ModelAPIs = req.ModelAPIs
		next.CatalogReady = req.CatalogReady
	}
	d := &deployment{state: next, stage: stage, backupOrcaData: req.BackupOrcaData, changed: map[string]bool{stateName: true, "bin": true, "orca-mcp-plugin": true}}
	s := &d.state
	if m.Orca != nil {
		d.changed["orca"] = true
	}
	for k, r := range m.Runtimes {
		s.Runtimes[k] = r
		d.changed[r.Path] = true
	}
	for _, a := range m.Agents {
		i := slices.IndexFunc(s.Agents, func(prev schema.Agent) bool { return strings.EqualFold(prev.ID, a.ID) })
		if i < 0 {
			s.Agents = append(s.Agents, a)
		} else {
			s.Agents[i] = a
		}
		d.changed[a.Path] = true
	}
	resetAgentReport(s)
	for _, set := range [][]schema.Extra{m.Skills, m.MCPs, m.Extensions} {
		for _, x := range set {
			x.User = false // a transfer cannot claim a protected local namespace
			if x.Source != "http" {
				x.Target = extraPath(x)
			}
			d.putExtra(x)
		}
	}
	return d
}

// A full bundle, like a delta, updates components by ID and does not delete
// personal additions or components that were omitted from the transfer.
func (d *deployment) putExtra(x schema.Extra) bool {
	dst := &d.state.MCPs
	switch x.Kind {
	case "skill":
		dst = &d.state.Skills
	case "mcp":
	default:
		dst = &d.state.Extensions
	}
	i := slices.IndexFunc(*dst, func(old schema.Extra) bool { return old.Kind == x.Kind && strings.EqualFold(old.ID, x.ID) })
	if i < 0 {
		*dst = append(*dst, x)
	} else {
		old := (*dst)[i]
		// Skills and MCPs can be edited directly in the installed tree.
		// Only an explicit personal document/plugin edit may refresh its copy.
		if old.User && (!x.User || schema.ExtensionEntry(x.Kind) == "") {
			return false
		}
		if old.Source != "http" {
			delete(d.changed, old.Target)
		}
		(*dst)[i] = x
	}
	if x.Source != "http" {
		d.changed[x.Target] = true
	}
	return true
}

func localMCPRuntime(x schema.Extra) string {
	if x.Runtime != "" || x.Kind != "mcp" || x.Source != "local" {
		return x.Runtime
	}
	switch strings.ToLower(path.Ext(x.Entry)) {
	case ".js", ".cjs", ".mjs":
		return "node"
	case ".py":
		return "python"
	}
	return ""
}

func (d *deployment) addLocal(ctx context.Context, items []schema.Extra, personal bool) error {
	for _, x := range items {
		if !validID(x.ID) || (x.Kind != "skill" && x.Kind != "mcp" && schema.ExtensionEntry(x.Kind) == "") {
			return errors.New("本机扩展的标识无效，请重新添加")
		}
		x.User = personal
		if x.Source == "http" {
			d.putExtra(x)
			continue
		}
		if x.Source != "local" {
			return fmt.Errorf("%s 需要先在外网打包，或选择已备好的本地目录", x.Name)
		}
		src := x.Target
		x.Target = extraPath(x)
		dest := filepath.Join(d.stage, filepath.FromSlash(x.Target))
		x.Runtime = localMCPRuntime(x)
		if !d.putExtra(x) {
			continue
		}
		if !filepath.IsAbs(src) {
			return errors.New("本地扩展需要完整的文件夹路径")
		}
		if err := os.RemoveAll(dest); err != nil {
			return err
		} // only replaces our own staged copy
		if err := copyExtra(ctx, src, dest); err != nil {
			return fmt.Errorf("导入 %s 失败：%w", x.Name, err)
		}
		if x.Kind == "mcp" && x.Entry == "" {
			for _, name := range []string{"index.js", "main.js", "server.js", "main.py", "server.py"} {
				info, err := os.Lstat(filepath.Join(dest, name))
				if err == nil && info.Mode().IsRegular() {
					x.Entry = name
					x.Runtime = localMCPRuntime(x)
					i := slices.IndexFunc(d.state.MCPs, func(item schema.Extra) bool { return item.ID == x.ID })
					d.state.MCPs[i] = x
					break
				}
			}
		}
	}
	return nil
}

func copyExtra(ctx context.Context, src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("扩展源目录不存在或是链接")
	}
	root, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	// Do not descend into our own staging area when the source is a parent.
	if rel, err := filepath.Rel(root, dst); err == nil && filepath.IsLocal(rel) {
		return errors.New("扩展源目录不能包含安装目录")
	}
	return filepath.WalkDir(root, func(name string, de os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if de.IsDir() {
			return os.MkdirAll(out, 0700)
		}
		info, err := de.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("扩展目录中不能有链接或特殊文件")
		}
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
			return errors.New("导入过程中源文件发生变化")
		}
		return writePayload(out, checkedReader{ctx, f}, info.Mode())
	})
}

func (d *deployment) checkFiles() error {
	if err := validateManifest(&d.state.Manifest, true, d.state.ReusedOrcaVersion != ""); err != nil {
		return err
	}
	// Check reused dependencies, but do not let a missing CLI from an older
	// package block an unrelated update.
	check := func(root, entry string, exec bool) error {
		base := d.state.InstallDir
		if d.changed[root] {
			base = d.stage
		}
		name, err := localPath(base, root+"/"+entry)
		if err != nil {
			return err
		}
		info, err := os.Lstat(name)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("缺少 %s/%s，请使用完整离线包修复", root, entry)
		}
		if d.changed[root] && exec && info.Mode()&0100 == 0 {
			return os.Chmod(name, 0700)
		}
		return nil
	}
	required := make(map[string]bool)
	for _, a := range d.state.Agents {
		if d.changed[a.Path] {
			required[a.Runtime] = true
		}
	}
	for _, x := range d.state.MCPs {
		required[x.Runtime] = true
	}
	for id, r := range d.state.Runtimes {
		if !d.changed[r.Path] && !required[id] {
			continue
		}
		if err := check(r.Path, r.Entry, true); err != nil {
			return err
		}
	}
	for _, a := range d.state.Agents {
		if !d.changed[a.Path] {
			continue
		}
		if err := check(a.Path, a.Entry, a.Runtime == ""); err != nil {
			return err
		}
	}
	for _, x := range d.state.Extensions {
		if err := check(x.Target, schema.ExtensionEntry(x.Kind), false); err != nil {
			return err
		}
		base := d.state.InstallDir
		if d.changed[x.Target] {
			base = d.stage
		}
		where, err := localPath(base, x.Target)
		if err != nil {
			return err
		}
		if err := extensions.ValidateLocal(x, where); err != nil {
			return fmt.Errorf("扩展「%s」校验失败，%w", x.Name, err)
		}
	}
	for _, x := range d.state.Skills {
		if err := check(x.Target, "SKILL.md", false); err != nil {
			return err
		}
	}
	for _, x := range d.state.MCPs {
		if x.Source == "http" {
			continue
		}
		if err := check(x.Target, x.Entry, x.Runtime == ""); err != nil {
			return err
		}
	}
	return nil
}
