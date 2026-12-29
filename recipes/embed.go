// Package recipes contains the offline catalog shipped with the packer.
package recipes

import _ "embed"

//go:embed agents.json
var Agents []byte
