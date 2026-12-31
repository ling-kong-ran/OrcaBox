// Package schema defines the wire format shared by the isolated executables.
package schema

import "time"

const SchemaVersion = "1.0"

type Progress func(percent int, message, logLine string)

// RetryPrompt returns true only for an explicit background-stop action on
// a prompt that offered it. A plain retry never grants that permission.
type RetryPrompt func(message, logLine string, canStopOrca bool) (stopOrcaBackground bool, err error)

type AgentCard struct {
	Mark        string `json:"mark"`
	Tone        string `json:"tone"`
	Description string `json:"description"`
}

type Recipe struct {
	Card        *AgentCard `json:"card,omitempty"`
	Platforms   []string   `json:"platforms,omitempty"`
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Chat        bool       `json:"chat"`
	Featured    bool       `json:"featured,omitempty"`
	Recommended bool       `json:"recommended,omitempty"` // preselected in an unconfigured packer
	Carrier     string     `json:"carrier,omitempty"`     // npm_bundle, github_release, python_wheel, installer_capture
	Package     string     `json:"package,omitempty"`     // npm/PyPI name or owner/repo
	Command     string     `json:"command,omitempty"`
	URL         string     `json:"url,omitempty"`
	Available   bool       `json:"available"`
	Reason      string     `json:"reason,omitempty"`
}

// Source is local, http, npm or uvx. Target is an absolute managed
// directory on the source host for local items. In a manifest it is
// instead the archive-relative directory (never the source machine path).
// Entry, if present, is always relative to that directory.
type Extra struct {
	User        bool     `json:"user,omitempty"`
	Runtime     string   `json:"runtime,omitempty"`
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`            // skill, mcp, rule, plugin, role or command
	Alias       string   `json:"alias,omitempty"` // portable name used by roles and commands
	Source      string   `json:"source"`
	Target      string   `json:"target"`
	Description string   `json:"description,omitempty"`
	Entry       string   `json:"entry,omitempty"`
	Args        []string `json:"args,omitempty"`
}

type Payload struct {
	Version string `json:"version"`
	Path    string `json:"path"` // archive-relative file, or extracted runtime directory
	SHA256  string `json:"sha256,omitempty"`
	Entry   string `json:"entry,omitempty"` // relative to Path for a directory
}

type Agent struct {
	Runtime string `json:"runtime,omitempty"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Command string `json:"command"`
	Carrier string `json:"carrier"`
	Path    string `json:"path"`
	Entry   string `json:"entry"` // relative to Path
}

type Manifest struct {
	SchemaVersion string             `json:"schemaVersion"`
	PackType      string             `json:"packType"` // full, update-agents, update-ext
	TargetOS      string             `json:"targetOS"`
	TargetArch    string             `json:"targetArch"`
	CreatedAt     time.Time          `json:"createdAt"`
	Orca          *Payload           `json:"orca,omitempty"`
	Runtimes      map[string]Payload `json:"runtimes,omitempty"`
	Agents        []Agent            `json:"agents"`
	Skills        []Extra            `json:"skills,omitempty"`
	MCPs          []Extra            `json:"mcps,omitempty"`
	Extensions    []Extra            `json:"extensions,omitempty"`
	Files         map[string]string  `json:"files,omitempty"` // all regular ZIP entries except manifest.json -> SHA-256 hex
}

// NativeConfig reports only known catalog names, never paths, request
// bodies, config values or credentials read from an assistant's files.
type NativeConfig struct {
	RequiresAccount []string                   `json:"requiresAccount,omitempty"`
	ProtocolLimited []string                   `json:"protocolLimited,omitempty"`
	RequiresHTTPS   []string                   `json:"requiresHTTPS,omitempty"`
	Incompatible    []string                   `json:"incompatible,omitempty"`
	LaunchKey       []string                   `json:"launchKey,omitempty"`
	BackupFailed    []string                   `json:"backupFailed,omitempty"`
	Rebuilt         []string                   `json:"rebuilt,omitempty"`
	CatalogApplied  []string                   `json:"catalogApplied,omitempty"`
	CatalogLimited  []string                   `json:"catalogLimited,omitempty"`
	Recovery        []string                   `json:"recovery,omitempty"`
	CustomLocation  []string                   `json:"customLocation,omitempty"`
	Applied         []string                   `json:"applied,omitempty"`
	Skipped         []string                   `json:"skipped,omitempty"`
	NeedsModel      []string                   `json:"needsModel,omitempty"`
	Failed          []string                   `json:"failed,omitempty"`
	BackedUp        bool                       `json:"backedUp,omitempty"`
	Managed         map[string]NativeSelection `json:"managed,omitempty"` // local bookkeeping, withheld from the UI
}

type NativeSelection struct {
	Model         string            `json:"model,omitempty"`
	ProviderHash  string            `json:"providerHash,omitempty"`
	CatalogHashes map[string]string `json:"catalogHashes,omitempty"`
}

type State struct {
	DocumentSync          map[string]*DocumentSync    `json:"documentSync,omitempty"`
	ExtensionFiles        map[string]ExtensionReceipt `json:"extensionFiles,omitempty"`
	Plugins               []PluginStatus              `json:"plugins,omitempty"`
	ReusedOrcaVersion     string                      `json:"reusedOrcaVersion,omitempty"`
	OrcaUpgradedFrom      string                      `json:"orcaUpgradedFrom,omitempty"`
	OrcaBackupDir         string                      `json:"orcaBackupDir,omitempty"`
	ChatDefaultConfigured bool                        `json:"chatDefaultConfigured,omitempty"`
	GatewaySync           string                      `json:"gatewaySync,omitempty"`  // pending, synced or failed for the local Orca profile
	OrcaModel             string                      `json:"orcaModel,omitempty"`    // previous managed choice, for an explicit reset
	CredentialID          string                      `json:"credentialId,omitempty"` // opaque reference, scoped to this directory and gateway
	HasAPIKey             bool                        `json:"hasApiKey,omitempty"`    // derived only for the installer UI
	HasLauncher           bool                        `json:"hasLauncher,omitempty"`
	OrcaRunning           bool                        `json:"orcaRunning,omitempty"` // Derived for the current installation only
	Isolated              bool                        `json:"isolated,omitempty"`
	Warnings              []string                    `json:"warnings,omitempty"`
	Manifest
	InstallDir   string    `json:"installDir"`
	InstalledAt  time.Time `json:"installedAt"`
	Gateway      string    `json:"gateway,omitempty"`
	Model        string    `json:"model,omitempty"`
	Models       []string  `json:"models,omitempty"` // verified for this local gateway and account only
	ModelAPIs    ModelAPIs `json:"modelAPIs,omitempty"`
	CatalogReady bool      `json:"catalogReady,omitempty"` // a complete response can legitimately contain no chat models
	// Track the program inventory and the last bundle separately from the
	// scope of an explicitly configured workbench gateway.
	AllAgentSettings bool          `json:"allAgentSettings,omitempty"`
	ServiceAgentIDs  []string      `json:"serviceAgentIds"`
	NativeConfig     *NativeConfig `json:"nativeConfig,omitempty"`
	CanRollback      bool          `json:"canRollback"`
}

// LauncherAgents never includes a program that was not installed. With
// a shared workbench gateway, refresh all previous OrcaBox wrappers too.
func (s *State) LauncherAgents() []Agent {
	if s.AllAgentSettings && !s.Isolated {
		return s.Agents
	}
	return s.ServiceAgents()
}

func (s *State) HasServiceTargets() bool {
	return s.AllAgentSettings || len(s.ServiceAgents()) > 0
}

// ServiceAgents never takes commands, names or paths from a request. Resolve
// the selection against the validated, locally installed inventory.
func (s *State) ServiceAgents() []Agent {
	if s.ServiceAgentIDs == nil {
		return s.Agents
	}
	selected := make(map[string]bool, len(s.ServiceAgentIDs))
	for _, id := range s.ServiceAgentIDs {
		selected[id] = true
	}
	agents := make([]Agent, 0, min(len(s.Agents), len(s.ServiceAgentIDs)))
	for _, a := range s.Agents {
		if selected[a.ID] {
			agents = append(agents, a)
		}
	}
	return agents
}

type RegisteredOrca struct {
	Version          string `json:"version"`
	UpgradeAvailable bool   `json:"upgradeAvailable"`
	Running          bool   `json:"running"`
}

type PackRequest struct {
	PackType   string   `json:"packType"`
	TargetOS   string   `json:"targetOS"`
	TargetArch string   `json:"targetArch"`
	OutputDir  string   `json:"outputDir"`
	AgentIDs   []string `json:"agentIds"`
	Recipes    []Recipe `json:"-"` // selected, resolved by server
	Extras     []Extra  `json:"-"`
	CacheDir   string   `json:"-"`
}

// PendingPack is the last interrupted selection. Extensions and recipe
// details are always resolved again by the server, never sent back by the UI.
type PendingPack struct {
	PackRequest
	AgentNames      []string `json:"agentNames"`
	DownloadedBytes int64    `json:"downloadedBytes"`
}

type InstallRequest struct {
	ZipPath            string    `json:"zipPath"`
	InstallDir         string    `json:"installDir"`
	APIKey             string    `json:"apiKey"`
	Gateway            string    `json:"gateway"`
	Model              *string   `json:"model,omitempty"` // nil keeps a saved choice, "" clears it
	Models             []string  `json:"-"`               // resolved from the local service record, never browser or package data
	ModelAPIs          ModelAPIs `json:"-"`
	CatalogReady       bool      `json:"-"`
	UpgradeOrca        bool      `json:"upgradeOrca,omitempty"`
	UseInstalledOrca   bool      `json:"useInstalledOrca,omitempty"`
	BackupOrcaData     bool      `json:"backupOrcaData,omitempty"`
	CloseOrca          bool      `json:"closeOrca,omitempty"`
	StopOrcaBackground bool      `json:"stopOrcaBackground,omitempty"`
	InstallOrcaTools   *bool     `json:"installOrcaTools,omitempty"`
	PreferChat         *bool     `json:"preferChat,omitempty"`
	Builtins           []Extra   `json:"-"`
	Extras             []Extra   `json:"-"`
	Isolated           bool      `json:"-"` // for isolated tests only, skip external integration and execution
}
