package installer

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// Watch recursively without reopening thousands of extracted files. Changes
// to the stage itself (e.g. a directory swap) require a separate identity check.
func waitWithStageGuard(stage string, wait func() error) error {
	dir, err := os.Open(stage)
	if err != nil {
		return errRetryChanged
	}
	defer dir.Close()
	before, err := dir.Stat()
	if err != nil || !before.IsDir() {
		return errRetryChanged
	}
	const changes = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_ATTRIBUTES | windows.FILE_NOTIFY_CHANGE_SIZE |
		windows.FILE_NOTIFY_CHANGE_LAST_WRITE | windows.FILE_NOTIFY_CHANGE_CREATION | windows.FILE_NOTIFY_CHANGE_SECURITY
	h, err := windows.FindFirstChangeNotification(stage, true, changes)
	if err != nil {
		return errors.New("无法监测已展开的文件，请退出 Orca 后重新安装")
	}
	defer windows.FindCloseChangeNotification(h)
	if err := wait(); err != nil {
		return err
	}
	after, err := os.Lstat(stage)
	if err != nil || !os.SameFile(before, after) || !after.IsDir() || after.Mode()&os.ModeSymlink != 0 {
		return errRetryChanged
	}
	if status, err := windows.WaitForSingleObject(h, 0); err != nil || status != uint32(windows.WAIT_TIMEOUT) {
		return errRetryChanged
	}
	return nil
}
