package bridge

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"orcabox/internal/extensions"
	"orcabox/internal/localfs"
	"orcabox/internal/schema"
)

type documentFile struct {
	kind             string
	alias, skillName string
	fallback         bool
	override         string
	body             []byte
}

type documentPlan struct {
	files              map[string]documentFile
	names              map[string]bool
	targets            map[string][]documentTarget
	occupied, commands map[string]bool
	namesOnly          bool
}

func (p *documentPlan) add(e schema.Extra, body []byte) error {
	targets, ok := p.targets[e.Kind]
	if !ok {
		var err error
		targets, err = documentTargets(e.Kind, workbenchAgents())
		if err != nil {
			return err
		}
		p.targets[e.Kind] = targets
	}
	type representation struct{ format, prefix string }
	rendered := map[representation][]byte{}
	for _, t := range targets {
		alias := t.Prefix + e.Alias
		if t.fallback && (p.occupied[alias] || e.Kind == "role" && p.commands[alias]) {
			continue
		}
		rel := strings.ReplaceAll(t.Path, "{name}", e.Alias)
		if !localfs.SafePath(rel) {
			return errNativeConfig
		}
		key := strings.ToLower(rel)
		if p.names[key] {
			return errors.New("团队扩展的目标名称重复，请修改调用名")
		}
		p.names[key] = true
		f := documentFile{kind: e.Kind, fallback: t.fallback, override: t.Override, alias: e.Alias}
		if t.fallback {
			f.skillName = alias
		}
		if !p.namesOnly {
			id := representation{t.Format, t.Prefix}
			var exists bool
			f.body, exists = rendered[id]
			if !exists {
				var err error
				f.body, err = t.render(e, string(body))
				if err != nil {
					return err
				}
				rendered[id] = f.body
			}
		}
		p.files[rel] = f
	}
	return nil
}

// A previous manifest is only used to enumerate known destinations. Its
// files can already have moved to the transaction's backup directory.
func planDocuments(s *schema.State, namesOnly bool) (map[string]documentFile, error) {
	out := map[string]documentFile{}
	if s == nil {
		return out, nil
	}
	// A packaged skill keeps its name. Commands take priority when the
	// shared shortcut for a role would use the same folder.
	p := documentPlan{files: out, names: map[string]bool{}, targets: map[string][]documentTarget{}, occupied: map[string]bool{}, namesOnly: namesOnly}
	for _, x := range s.Skills {
		p.occupied[strings.ToLower(x.ID)] = true
	}
	var rules []byte
	hasRules := false
	commands := map[string]bool{}
	for _, x := range s.Extensions {
		if x.Kind == "command" {
			commands[x.Alias] = true
		}
	}
	p.commands = commands
	for _, e := range s.Extensions {
		if !schema.DocumentKind(e.Kind) {
			continue
		}
		if err := extensions.CheckExtra(e); err != nil {
			return nil, err
		}
		var content []byte
		if !namesOnly {
			root := filepath.Join(s.InstallDir, filepath.FromSlash(e.Target))
			if !localfs.SafePath(e.Target) || chatFolder(root, false) != nil {
				return nil, errNativeConfig
			}
			var err error
			content, err = extensions.ReadFile(root, schema.ExtensionEntry(e.Kind), extensions.MaxDocument)
			if err != nil || extensions.ValidateText(string(content)) != nil {
				return nil, errNativeConfig
			}
		}
		if e.Kind == "rule" {
			// Compose the payload once, in preset order. With a single
			// document the native files match the imported text exactly.
			hasRules = true
			if !namesOnly {
				if len(rules) > 0 {
					rules = append(bytes.TrimRight(rules, "\r\n"), '\n', '\n')
				}
				if len(content) > maxNativeSettings-len(rules) {
					return nil, errNativeConfig
				}
				rules = append(rules, content...)
			}
			continue
		}
		if err := p.add(e, content); err != nil {
			return nil, err
		}
	}
	if hasRules {
		if err := p.add(schema.Extra{Kind: "rule"}, rules); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Preserve empty originals and protect against changes during removal.
func retireDocument(name, backup, rel string, before chatFile, remove bool) error {
	nativeCommitMu.Lock()
	defer nativeCommitMu.Unlock()
	if _, err := publishPrivate(filepath.Join(backup, filepath.FromSlash(rel)), chatFile{}, before.data); err != nil {
		return errNativeBackup
	}
	if !unchangedNative(name, before) {
		return errChatChanged
	}
	if remove {
		return os.Remove(name)
	}
	_, err := publishPrivate(name, before, nil)
	return err
}

func syncDocument(home, backup, rel string, prev schema.ExtensionReceipt, next documentFile) (schema.ExtensionReceipt, error) {
	name, err := nativeTarget(home, nativeFile{Path: rel})
	if err != nil {
		return prev, err
	}
	before, err := readNativeFile(name)
	if err != nil {
		return prev, err
	}
	if len(next.body) == 0 {
		err := restoreDocument(name, backup, rel, before, prev)
		if err == nil && next.fallback && prev.Created && prev.CreatedFolder {
			// Never prune a user-created directory, a linked parent, or
			// folders that acquired any other content.
			dir := filepath.Dir(name)
			if chatFolder(dir, false) == nil {
				if files, readErr := os.ReadDir(dir); readErr == nil && len(files) == 0 {
					_ = os.Remove(dir)
				}
			}
		}
		return schema.ExtensionReceipt{}, err
	}
	receipt := schema.ExtensionReceipt{Hash: extensions.Digest(next.body), Created: before.info == nil}
	if next.fallback && receipt.Created {
		_, err := os.Lstat(filepath.Dir(name))
		receipt.CreatedFolder = os.IsNotExist(err)
	}
	if bytes.Equal(before.data, next.body) {
		if prev.Hash == receipt.Hash {
			return prev, nil
		}
		// An identical pre-existing file must not be deleted on rollback.
		return receipt, nil
	}
	saved, err := commitNative([]nativeChange{{name: name, relative: rel, before: before, after: next.body}}, backup)
	if err != nil {
		return prev, err
	}
	if saved {
		receipt.BackupID = filepath.Base(backup)
		receipt.BackupHash = extensions.Digest(before.data)
	}
	return receipt, nil
}

func SyncDocuments(home string, s, old *schema.State) []string {
	return syncDocuments(home, s, old, false)
}

// RestoreDocuments restores the previous snapshot's receipts as well as the
// original document files so consecutive rollbacks can follow the backup chain.
func RestoreDocuments(home string, restored, current *schema.State) []string {
	return syncDocuments(home, restored, current, true)
}

func syncDocuments(home string, s, old *schema.State, rollback bool) []string {
	if s.Isolated {
		return nil
	}
	prior, err := planDocuments(old, true)
	desired, err2 := planDocuments(s, false)
	if err != nil || err2 != nil {
		return []string{"扩展内容或调用名有冲突，已保留本机规则、智能体和快捷指令"}
	}
	for rel, f := range prior {
		if _, keep := desired[rel]; !keep {
			desired[rel] = f
		}
	}
	if len(desired) == 0 {
		s.DocumentSync = nil
		return nil
	}
	base, err := configBase()
	if err != nil || !filepath.IsAbs(base) {
		return []string{"无法确定备份位置，已保留本机扩展配置"}
	}
	backup := configBackupDir(base)
	receipts := map[string]schema.ExtensionReceipt{}
	var warnings []string
	reports := map[string]*schema.DocumentSync{}
	for _, key := range slices.Sorted(maps.Keys(desired)) {
		f := desired[key]
		undo := rollback || len(f.body) == 0
		rel, problem := activeDocument(home, key, f, old, undo)
		var prev schema.ExtensionReceipt
		if old != nil {
			prev = old.ExtensionFiles[rel]
		}
		receipt, receiptPath := prev, rel
		if undo {
			receipt = schema.ExtensionReceipt{}
			if rollback {
				// A user may have added or removed an override between
				// installations. Preserve the previous snapshot's exact path.
				receiptPath = recordedDocument(key, f, s)
				receipt = s.ExtensionFiles[receiptPath]
			}
			// A no-op install inherited the original receipt. Undoing it
			// must not also undo the installation that preceded it.
			if _, existed := prior[key]; rollback && !existed && problem == nil && f.fallback && receipt.Hash != "" {
				// The newer snapshot had a packaged skill with this name.
				// Republish only the known, unchanged generated definition.
				problem = resumeFallback(home, backup, receiptPath, receipt, f)
			} else if problem == nil && (receiptPath != rel || receipt != prev) {
				_, problem = syncDocument(home, backup, rel, prev, documentFile{fallback: f.fallback})
			}
		} else if problem == nil {
			receipt, problem = syncDocument(home, backup, rel, prev, f)
		}
		if problem != nil {
			note := "无法安全更新，已保留本机文件"
			switch {
			case errors.Is(problem, errChatChanged):
				note = "检测到个人文件或手动修改，已保留"
			case errors.Is(problem, errNativeBackup):
				note = "无法保存或核对备份，已保留本机文件"
			case errors.Is(problem, errNativeRecovery):
				note = errNativeRecovery.Error()
			}
			warnings = append(warnings, note+" · "+rel)
		}
		if receipt.Hash != "" {
			receipts[receiptPath] = receipt
		}
		if len(f.body) != 0 {
			report := reports[f.kind]
			if report == nil {
				report = &schema.DocumentSync{}
				reports[f.kind] = report
			}
			if problem != nil || receipt.Hash == "" {
				report.Failed++
			} else {
				report.Files++
				if f.fallback {
					report.Fallbacks++
					if report.SkillNames == nil {
						report.SkillNames = map[string]string{}
					}
					report.SkillNames[f.alias] = f.skillName
				}
				if receipt.BackupID == filepath.Base(backup) {
					report.Backups++
				}
			}
		}
	}
	s.ExtensionFiles = receipts
	s.DocumentSync = reports
	return warnings
}
