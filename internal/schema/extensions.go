package schema

// ExtensionEntry is fixed by the program. Packaged data cannot specify
// where to write instructions, or redirect a plugin's root manifest.
func ExtensionEntry(kind string) string {
	switch kind {
	case "rule":
		return "AGENTS.md"
	case "command":
		return "command.md"
	case "role":
		return "agent.md"
	case "plugin":
		return "orca-plugin.json"
	}
	return ""
}

func DocumentTitle(kind string) string {
	switch kind {
	case "rule":
		return "团队规则"
	case "role":
		return "自定义智能体"
	case "command":
		return "快捷指令"
	}
	return ""
}

func DocumentKind(kind string) bool {
	return DocumentTitle(kind) != ""
}

func ExtensionDirectory(dir string) bool {
	return dir == "skills" || dir == "mcps" || dir == "rules" || dir == "plugins" || dir == "roles" || dir == "commands"
}

func (m *Manifest) ExtraCount() int {
	return len(m.Skills) + len(m.MCPs) + len(m.Extensions)
}

// ExtensionReceipt records a complete published file. A replacement
// can restore the exact previous bytes from this user's private backup.
// No file contents or absolute backup paths are stored in the state.
type ExtensionReceipt struct {
	Hash          string `json:"hash"`
	CreatedFolder bool   `json:"createdFolder,omitempty"`
	Created       bool   `json:"created,omitempty"`
	BackupID      string `json:"backupId,omitempty"`
	BackupHash    string `json:"backupHash,omitempty"`
}

type DocumentSync struct {
	SkillNames map[string]string `json:"skillNames,omitempty"`
	Fallbacks  int               `json:"fallbacks,omitempty"`
	Files      int               `json:"files"`
	Backups    int               `json:"backups"`
	Failed     int               `json:"failed"`
}

type PluginStatus struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Key         string   `json:"key"`
	Version     string   `json:"version"`
	State       string   `json:"state"`
	Note        string   `json:"note,omitempty"`
	Access      []string `json:"access,omitempty"`
	ContentHash string   `json:"contentHash,omitempty"`
	Approval    string   `json:"approval,omitempty"`
}
