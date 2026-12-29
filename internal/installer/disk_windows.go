package installer

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// DefaultDir prefers the fixed, non-system drive with the most space. A
// removable drive used for cross-network transport is never an install target.
func DefaultDir() string {
	system := os.Getenv("SystemDrive")
	if len(system) != 2 {
		system = "C:"
	}
	best := system + `\`
	mask, err := windows.GetLogicalDrives()
	if err == nil {
		var free uint64
		for i := 0; i < 26; i++ {
			if mask&(1<<i) == 0 {
				continue
			}
			drive := string(rune('A'+i)) + `:\`
			root, _ := windows.UTF16PtrFromString(drive)
			if strings.EqualFold(drive[:2], system) || windows.GetDriveType(root) != windows.DRIVE_FIXED {
				continue
			}
			if n, err := availableBytes(drive); err == nil && n > free {
				best, free = drive, n
			}
		}
	}
	return filepath.Join(best, "OrcaBox")
}

func availableBytes(dir string) (uint64, error) {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var free uint64
	err = windows.GetDiskFreeSpaceEx(path, &free, nil, nil)
	return free, err
}
