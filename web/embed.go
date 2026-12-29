// Package web holds the shared, self-contained OrcaBox desktop UI.
package web

import "embed"

// FS serves both applications at the root of the loopback server.
//
//go:embed index.html styles js icon.svg
var FS embed.FS
