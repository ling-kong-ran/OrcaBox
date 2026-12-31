// Package recipes contains the offline catalog shipped with the packer.
package recipes

import _ "embed"

//go:embed agents.json
var Agents []byte

// OrcaAgents enumerates the workbench launch targets independently of
// which agent binaries can be packaged. Variants may share the same
// user-level documents, overrides and skill roots. Launch IDs come from
// src/shared/agent-launch/catalog/tui-agent.ts (v1.4.327).
//
//go:embed orca-agents.json
var OrcaAgents []byte

// Native configuration targets are trusted installer data, never fields
// supplied by an offline archive or a gateway.
//
//go:embed gateways.json
var Gateways []byte

// ExtensionTargets describes portable document formats and skill fallbacks.
// An imported file cannot provide its own output path.
//
//go:embed extensions.json
var ExtensionTargets []byte
