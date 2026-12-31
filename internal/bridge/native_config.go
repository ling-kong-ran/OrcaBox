package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"orcabox/internal/localfs"
	"orcabox/internal/schema"
	"orcabox/recipes"
)

type nativeFile struct {
	LaunchSelection            bool
	Alternate                  string
	Alternates                 []string
	Exclusive                  bool
	WindowsPath                string
	XDG                        bool
	Defaults                   map[string]any
	RootList                   bool
	RootMap                    bool
	JSON5                      bool
	ScalarSelection            []string
	Preserve                   bool
	Path, HomeEnv              string
	Settings, Selection, Reset map[string]any
	Catalog                    []catalogField
	Conflicts                  [][]string
	PairedReset                bool
}

type nativeRule struct {
	API               *modelAPI
	LaunchCatalogFlag string
	CatalogOnly       bool
	// A credential reference is resolved in Orca's private launch environment.
	LaunchKey, RequiresAccount        bool
	ModelDelimiters                   string
	SecureRemote                      bool
	ModelLimit, BaseLimit, LabelLimit int
	Lock                              string
	KeyPrefix                         string
	UseAlias                          bool
	RejectEnv                         []string
	Model                             string
	NeedsModel                        bool
	// Only declarative files and environment names compiled into the
	// installer may receive credentials. A catalog never supplies these.
	Environment map[string]string
	Partial     bool
	Files       []nativeFile
}

type catalogAgent struct {
	ID, Command, Name, OrcaID string
	Skills                    string
	RetiredSkills             []string
	Documents                 map[string]documentTarget
}

var nativeRules = sync.OnceValue(func() map[string]nativeRule {
	var rules map[string]nativeRule
	if json.Unmarshal(recipes.Gateways, &rules) != nil {
		return nil
	}
	for _, r := range rules {
		for i, f := range r.Files {
			if runtime.GOOS == "windows" && f.WindowsPath != "" {
				r.Files[i].Path = f.WindowsPath
			}
		}
	}
	return rules
})

// Native configuration follows the workbench catalog. Some CLIs have a
// supported local profile long before OrcaBox has a downloadable artifact.
type workbenchEntry struct {
	GatewayLimit                                string
	ID, Name, Command, Profile, Inherit, Skills string
	RetiredSkills                               []string
	Documents                                   map[string]documentTarget
}

var launchEntries = sync.OnceValue(func() []workbenchEntry {
	var entries []workbenchEntry
	if json.Unmarshal(recipes.OrcaAgents, &entries) != nil {
		return nil
	}
	return entries
})

var catalogAgents = sync.OnceValue(func() map[string]catalogAgent {
	var entries []catalogAgent
	if json.Unmarshal(recipes.Agents, &entries) != nil {
		return nil
	}
	out := make(map[string]catalogAgent, len(entries))
	for _, a := range entries {
		if a.OrcaID == "" {
			a.OrcaID = a.ID
		}
		out[a.ID] = a
	}
	for _, entry := range launchEntries() {
		if entry.Profile == "" && entry.Name != "" && entry.Command != "" {
			if _, exists := out[entry.ID]; exists {
				return nil
			}
			out[entry.ID] = catalogAgent{ID: entry.ID, Name: entry.Name, Command: entry.Command, OrcaID: entry.ID}
		}
	}
	return out
})

func knownAgent(a schema.Agent) (catalogAgent, bool) {
	item, ok := catalogAgents()[a.ID]
	return item, ok && item.Command == a.Command
}

// Orca bounds a launch option at 512 UTF-16 units. Leave room for the
// local provider qualifier where the assistant separates provider and ID.
const (
	nativeProviderPrefix = "orcabox/"
	MaxModelUnits        = 512 - len(nativeProviderPrefix)
)

func (r nativeRule) plan(home string, values nativeValues, prior schema.NativeSelection, next *schema.NativeSelection) ([]nativeChange, error) {
	var changes []nativeChange
	for _, variable := range r.RejectEnv {
		if os.Getenv(variable) != "" {
			return nil, errNativeLocation
		}
	}
	values = values.forRule(r)
	values.home = home
	values.reference = make(map[string]any)
	for _, file := range r.Files {
		targets, err := file.targets(home)
		if err != nil {
			return nil, err
		}
		for _, target := range targets {
			name, err := nativeTarget(home, target)
			if err != nil {
				return nil, err
			}
			original, err := readNativeFile(name)
			if err != nil {
				return nil, err
			}
			data, err := target.render(original.data, values, prior, next)
			rebuilt := false
			if errors.Is(err, errNativeConfig) && values.replace && original.info != nil && !target.RootList && filepath.Ext(target.Path) != ".env" && !target.Preserve {
				// A malformed profile cannot be merged. Generate only the
				// affected file. Never replace an inspection-only file with
				// an empty document, or proceed without the original backup.
				data, err = target.render(nil, values, prior, next)
				if err == nil && len(data) == 0 {
					return nil, errNativeConfig
				}
				rebuilt = true
			}
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(data, original.data) {
				changes = append(changes, nativeChange{name: name, relative: filepath.FromSlash(target.Path), before: original, after: data, rebuilt: rebuilt})
			}
		}
	}
	return changes, nil
}

// Use the existing configuration filename(s). A new installation creates
// only the primary file. When both exist their precedence varies by CLI:
// prepare, back up and publish both in the same transaction.
func (file nativeFile) targets(home string) ([]nativeFile, error) {
	paths := []string{file.Path}
	if file.Alternate != "" {
		paths = append(paths, file.Alternate)
	}
	paths = append(paths, file.Alternates...)
	var existing []nativeFile
	for i, path := range paths {
		resolved, err := file.resolvePath(home, path)
		if err != nil {
			return nil, err
		}
		target := file
		target.Path = resolved
		if i == 0 {
			file = target
		}
		if len(paths) == 1 {
			return []nativeFile{file}, nil
		}
		name, err := nativeTarget(home, target)
		if err != nil {
			return nil, err
		}
		if _, err := os.Lstat(name); err == nil {
			existing = append(existing, target)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	if len(existing) == 0 {
		return []nativeFile{file}, nil
	}
	if file.Exclusive && len(existing) != 1 {
		return nil, errNativeLocation
	}
	return existing, nil
}

func (r nativeRule) needsHTTPS(v nativeValues) bool {
	if r.SecureRemote {
		u, err := url.Parse(v.tokens["$openai"])
		if err != nil || u.Scheme != "https" && (u.Scheme != "http" ||
			!slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, strings.ToLower(u.Hostname()))) {
			return true
		}
	}
	return false
}

func (r nativeRule) compatible(v nativeValues) bool {
	if r.BaseLimit > 0 && textUnits(v.tokens["$openai"]) > r.BaseLimit {
		return false
	}
	for _, id := range v.models {
		if r.ModelDelimiters != "" && strings.ContainsAny(id, r.ModelDelimiters) ||
			r.ModelLimit > 0 && textUnits(id) > r.ModelLimit {
			return false
		}
	}
	return true
}

func (file nativeFile) render(data []byte, values nativeValues, prior schema.NativeSelection, next *schema.NativeSelection) ([]byte, error) {
	if !utf8.Valid(data) {
		return nil, errNativeConfig
	}
	edit := patchNativeJSON
	switch filepath.Ext(file.Path) {
	case ".yaml", ".yml":
		edit = patchNativeYAML
	case ".env":
		edit = patchNativeDotenv
	case ".toml":
		edit = patchNativeTOML
	case ".json", ".jsonc":
	default:
		return nil, errNativeConfig
	}
	if file.RootList {
		edit = file.patchList
	} else if file.RootMap {
		edit = patchNativeMap
	}
	if len(data) == 0 {
		data = nil
	}
	original := data
	if file.JSON5 && len(data) > 0 {
		normalized, err := normalizeNativeJSON5(data)
		if err != nil {
			return nil, err
		}
		data = normalized
	}
	base := data
	selection, err := file.selectionPatch(data, values, prior)
	if err != nil {
		return nil, err
	}
	catalog, err := file.catalogPatch(data, values, prior, next)
	if err != nil {
		return nil, err
	}
	var defaults map[string]any
	if len(file.Defaults) > 0 {
		doc, err := nativeDocument(file, data)
		if err != nil {
			return nil, err
		}
		defaults = missingNativeFields(doc, values.expand(file.Defaults).(map[string]any))
	}
	patches := []map[string]any{defaults, values.expand(file.Settings).(map[string]any), selection, catalog}
	for _, patch := range patches {
		if len(patch) == 0 {
			continue
		}
		updated, err := edit(data, patch)
		if err != nil {
			return nil, err
		}
		if len(updated) > maxNativeSettings {
			return nil, errNativeConfig
		}
		data = updated
	}
	if bytes.Equal(base, data) {
		return original, nil
	}
	return data, nil
}

// ApplyNativeConfig only handles an explicit, complete local gateway. Never
// infer destinations from ZIP metadata. One damaged assistant configuration
// must not prevent other selected assistants from being configured.
func ApplyNativeConfig(s *schema.State, key string) *schema.NativeConfig {
	return applyNativeConfig(s, key, false)
}

// InstallNativeConfig is for user-initiated setup and catalog refreshes.
// Back up and replace conflicting gateway settings only when a usable
// catalog is available. A reset never takes ownership of user content.
func InstallNativeConfig(s *schema.State, key string) *schema.NativeConfig {
	return applyNativeConfig(s, key, len(s.Models) > 0)
}

func configBackupDir(base string) string {
	return filepath.Join(base, "OrcaBox", "config-backups", time.Now().UTC().Format("20060102-150405")+"-"+localfs.ID()[:8])
}

// Hold a tool's optional native lock across reading, planning, backing
// up, committing the reference and any necessary recovery.
func (r nativeRule) apply(home, backup string, values nativeValues, prior schema.NativeSelection, next *schema.NativeSelection) ([]nativeChange, bool, error) {
	if r.Lock != "" {
		for _, name := range r.RejectEnv {
			if os.Getenv(name) != "" {
				return nil, false, errNativeLocation
			}
		}
		release, err := acquireNativeLock(home, r.Lock)
		if err != nil {
			return nil, false, err
		}
		defer release()
	}
	changes, err := r.plan(home, values, prior, next)
	if err != nil {
		return nil, false, err
	}
	saved, err := commitNative(changes, backup)
	return changes, saved, err
}

func applyNativeConfig(s *schema.State, key string, replace bool) *schema.NativeConfig {
	if s.Isolated || key == "" || s.Gateway == "" {
		return nil
	}
	agents := s.ServiceAgents()
	if s.AllAgentSettings {
		// A profile can back multiple launch entries. Use the same trusted
		// registry for initial setup, updates and retiring a model catalog.
		profiles := make(map[string]catalogAgent)
		for _, a := range workbenchAgents() {
			if _, ok := nativeRules()[a.ID]; ok {
				profiles[a.ID] = a
			}
		}
		agents = nil
		for _, id := range slices.Sorted(maps.Keys(profiles)) {
			agents = append(agents, schema.Agent{ID: id, Command: profiles[id].Command})
		}
	}
	// Retain ownership receipts for a later update of an omitted agent, but
	// never carry forward an old success or failure as this operation's result.
	result := &schema.NativeConfig{Managed: map[string]schema.NativeSelection{}}
	if s.NativeConfig != nil {
		maps.Copy(result.Managed, s.NativeConfig.Managed)
	}
	if len(agents) == 0 {
		if len(result.Managed) > 0 {
			return result
		}
		return nil
	}
	home, homeErr := os.UserHomeDir()
	base, baseErr := configBase()
	backup := configBackupDir(base)
	values := serviceTokens(s, key)
	values.replace = replace
	for _, agent := range agents {
		a, ok := knownAgent(agent)
		if !ok {
			result.Skipped = append(result.Skipped, "未识别的助手")
			continue
		}
		rule, ok := nativeRules()[a.ID]
		prior := result.Managed[a.ID]
		if !ok {
			result.Skipped = append(result.Skipped, a.Name)
			if len(s.Models) > 0 {
				result.CatalogLimited = append(result.CatalogLimited, a.Name)
			}
			continue
		}
		scoped, supported := rule.forEndpoint(s, values)
		if !supported {
			result.ProtocolLimited = append(result.ProtocolLimited, a.Name)
			if len(prior.CatalogHashes) == 0 && prior.Model == "" {
				continue
			}
		}
		// On older installations do not create a provider from a model
		// alone. Still remove a retired catalog after an account change.
		if rule.CatalogOnly && len(s.Models) == 0 && len(prior.CatalogHashes) == 0 {
			result.Skipped = append(result.Skipped, a.Name)
			continue
		}
		if rule.NeedsModel && s.Model == "" && len(s.Models) == 0 && prior.Model == "" && len(prior.CatalogHashes) == 0 {
			result.NeedsModel = append(result.NeedsModel, a.Name)
			continue
		}
		if rule.needsHTTPS(scoped) {
			result.RequiresHTTPS = append(result.RequiresHTTPS, a.Name)
			continue
		}
		if !rule.compatible(scoped) {
			result.Incompatible = append(result.Incompatible, a.Name)
			continue
		}
		if homeErr != nil || baseErr != nil || !filepath.IsAbs(home) || !filepath.IsAbs(base) || ValidateKey(key) != nil {
			result.Failed = append(result.Failed, a.Name)
			continue
		}
		next := schema.NativeSelection{Model: scoped.model}
		changes, saved, err := rule.apply(home, backup, scoped, prior, &next)
		result.BackedUp = result.BackedUp || saved
		switch {
		case err != nil:
			result.Failed = append(result.Failed, a.Name)
			if errors.Is(err, errNativeBackup) {
				result.BackupFailed = append(result.BackupFailed, a.Name)
			}
			if errors.Is(err, errNativeRecovery) {
				result.Recovery = append(result.Recovery, a.Name)
			}
			if errors.Is(err, errNativeLocation) {
				result.CustomLocation = append(result.CustomLocation, a.Name)
			}
		default:
			for _, c := range changes {
				if c.rebuilt {
					result.Rebuilt = append(result.Rebuilt, a.Name)
					break
				}
			}
			if next.Model != "" || len(next.CatalogHashes) > 0 {
				result.Managed[a.ID] = next
			} else {
				delete(result.Managed, a.ID)
			}
			if !supported {
				continue
			}
			if len(s.Models) > 0 {
				if len(next.CatalogHashes) > 0 {
					result.CatalogApplied = append(result.CatalogApplied, a.Name)
				}
				if rule.Partial || len(next.CatalogHashes) == 0 {
					result.CatalogLimited = append(result.CatalogLimited, a.Name)
				}
			}
			if rule.NeedsModel && s.Model == "" {
				result.NeedsModel = append(result.NeedsModel, a.Name)
			} else {
				result.Applied = append(result.Applied, a.Name)
				if rule.RequiresAccount {
					result.RequiresAccount = append(result.RequiresAccount, a.Name)
				}
				if rule.LaunchKey {
					result.LaunchKey = append(result.LaunchKey, a.Name)
				}
			}
		}
	}
	publishLauncherReadiness(s, result)
	return result
}
