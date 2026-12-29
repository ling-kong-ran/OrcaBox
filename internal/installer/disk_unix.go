//go:build linux || darwin

package installer

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func findRegisteredDesktop(string) (registeredDesktop, error) { return registeredDesktop{}, nil }

func DefaultDir() string {
	dir, err := os.UserHomeDir()
	if err != nil {
		return "/opt/orcabox"
	}
	return filepath.Join(dir, "OrcaBox")
}

func availableBytes(dir string) (uint64, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(dir, &s); err != nil {
		return 0, err
	}
	return uint64(s.Bavail) * uint64(s.Bsize), nil
}
