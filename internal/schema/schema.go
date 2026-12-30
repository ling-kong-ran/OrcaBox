// Package schema defines the wire format shared by the isolated executables.
package schema

import "time"

const SchemaVersion = "1.0"

type Progress func(percent int, message, logLine string)

// RetryPrompt pauses the current task until the user requests another check.
// It never authorizes closing an application or bypassing a failed check.
type RetryPrompt func(message, logLine string) error

type Recipe struct {
	Platforms []string `json:"platforms,omitempty"`
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Chat      bool     `json:"chat"`
	Featured  bool     `json:"featured,omitempty"`
	Carrier   string   `json:"carrier,omitempty"` // npm_bundle, github_release, python_wheel, installer_capture
	Package   string   `json:"package,omitempty"` // npm/PyPI name or owner/repo
	Command   string   `json:"command,omitempty"`
	URL       string   `json:"url,omitempty"`
	Available bool     `json:"available"`
	Reason    string   `json:"reason,omitempty"`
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
	Kind        string   `json:"kind"` // skill or mcp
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
	Files         map[string]string  `json:"files,omitempty"` // all regular ZIP entries except manifest.json -> SHA-256 hex
}

type State struct {
	ReusedOrcaVersion     string   `json:"reusedOrcaVersion,omitempty"`
	OrcaUpgradedFrom      string   `json:"orcaUpgradedFrom,omitempty"`
	OrcaBackupDir         string   `json:"orcaBackupDir,omitempty"`
	ChatDefaultConfigured bool     `json:"chatDefaultConfigured,omitempty"`
	GatewaySync           string   `json:"gatewaySync,omitempty"`  // pending, synced or failed for the local Orca profile
	CredentialID          string   `json:"credentialId,omitempty"` // opaque reference, scoped to this directory and gateway
	HasAPIKey             bool     `json:"hasApiKey,omitempty"`    // derived only for the installer UI
	HasLauncher           bool     `json:"hasLauncher,omitempty"`
	OrcaRunning           bool     `json:"orcaRunning,omitempty"` // Derived for the current installation only
	Isolated              bool     `json:"isolated,omitempty"`
	Warnings              []string `json:"warnings,omitempty"`
	Manifest
	InstallDir  string    `json:"installDir"`
	InstalledAt time.Time `json:"installedAt"`
	Gateway     string    `json:"gateway,omitempty"`
	CanRollback bool      `json:"canRollback"`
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
	ZipPath          string  `json:"zipPath"`
	InstallDir       string  `json:"installDir"`
	APIKey           string  `json:"apiKey"`
	Gateway          string  `json:"gateway"`
	UpgradeOrca      bool    `json:"upgradeOrca,omitempty"`
	UseInstalledOrca bool    `json:"useInstalledOrca,omitempty"`
	BackupOrcaData   bool    `json:"backupOrcaData,omitempty"`
	CloseOrca        bool    `json:"closeOrca,omitempty"`
	InstallOrcaTools *bool   `json:"installOrcaTools,omitempty"`
	PreferChat       *bool   `json:"preferChat,omitempty"`
	Builtins         []Extra `json:"-"`
	Extras           []Extra `json:"-"`
	Isolated         bool    `json:"-"` // for isolated tests only, skip external integration and execution
}
