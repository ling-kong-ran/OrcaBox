package schema

type Preset struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Gateway  string   `json:"gateway"`
	ExtraIDs []string `json:"extraIds"`
	// Packer only. An unspecified preset uses the catalog recommendations.
	DefaultAgentIDs []string `json:"defaultAgentIds,omitempty"`
}

type Admin struct {
	ActiveID string   `json:"activeId"`
	Presets  []Preset `json:"presets"`
	Builtins []Extra  `json:"builtins"`
}

type Override struct {
	ID      string `json:"id"`
	Package string `json:"package"`
	Command string `json:"command"`
}

// Builtin is the only configuration exported into a distributed executable.
// No installation state, user extras or credentials belong here.
type Builtin struct {
	Role            string     `json:"role"`
	AppKind         string     `json:"appKind"`
	Gateway         string     `json:"gateway"`
	DefaultAgentIDs []string   `json:"defaultAgentIds,omitempty"`
	Extras          []Extra    `json:"extras"`
	Recipes         []Override `json:"recipes,omitempty"`
}

const (
	Online  = "online-packer"
	Offline = "offline-installer"
)
