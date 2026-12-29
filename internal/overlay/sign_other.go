//go:build !darwin

package overlay

import (
	"os"

	"orcabox/internal/schema"
)

func archiveEnd(_ *os.File, size int64) int64 { return size }
func signedExport(_ *os.File, _ int64, _, _ string, _ schema.Builtin) (string, error) {
	return "", os.ErrInvalid
}
