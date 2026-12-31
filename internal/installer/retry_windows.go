package installer

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"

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
		windows.FILE_NOTIFY_CHANGE_CREATION | windows.FILE_NOTIFY_CHANGE_SECURITY
	h, err := windows.FindFirstChangeNotification(stage, true, changes)
	if err != nil {
		return errors.New("无法监测已展开的文件，请退出 Orca 后重新安装")
	}
	defer windows.FindCloseChangeNotification(h)
	if err := guardStageWrites(stage, wait); err != nil {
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

// NTFS can finish reporting a directory's write time after extraction
// has returned. Watch content writes separately so those notifications
// don't force the user to re-extract a large package. File writes, even
// if their size and timestamp are restored, always invalidate the stage.
// The outer watcher continues to guard names, permissions and attributes.
func guardStageWrites(stage string, wait func() error) error {
	path, err := windows.UTF16PtrFromString(stage)
	if err != nil {
		return errRetryChanged
	}
	dir, err := windows.CreateFile(path, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return errRetryChanged
	}
	defer windows.CloseHandle(dir)
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return errRetryChanged
	}
	defer windows.CloseHandle(event)
	buf := make([]byte, 64<<10)
	// The directory handle queues subsequent changes even after a read
	// completes. Drain every queued batch before accepting the stage.
	for batch := 0; batch < 64; batch++ {
		if windows.ResetEvent(event) != nil {
			return errRetryChanged
		}
		op := &windows.Overlapped{HEvent: event}
		if err := windows.ReadDirectoryChanges(dir, &buf[0], uint32(len(buf)), true, windows.FILE_NOTIFY_CHANGE_LAST_WRITE, nil, op, 0); err != nil {
			return errRetryChanged
		}
		var count uint32
		var result, cancel error
		func() {
			// Cancellation is asynchronous. Always observe completion before
			// reusing the buffer or releasing the handles, even if the UI exits.
			defer func() {
				cancel = windows.CancelIoEx(dir, op)
				result = windows.GetOverlappedResult(dir, op, &count, true)
			}()
			if batch == 0 {
				err = wait()
			}
		}()
		if err != nil {
			return err
		}
		if cancel == nil && errors.Is(result, windows.ERROR_OPERATION_ABORTED) {
			return nil
		}
		if result != nil || count > uint32(len(buf)) || !onlyDirectoryDates(stage, buf[:count]) {
			return errRetryChanged
		}
	}
	return errRetryChanged
}

// FILE_NOTIFY_INFORMATION is a chain of variable-length UTF-16 names.
// An overflow (zero bytes), unknown action or inaccessible target cannot
// establish that only directory metadata changed.
func onlyDirectoryDates(stage string, buf []byte) bool {
	for len(buf) >= 12 {
		next := binary.LittleEndian.Uint32(buf)
		action := binary.LittleEndian.Uint32(buf[4:])
		size := binary.LittleEndian.Uint32(buf[8:])
		if action != windows.FILE_ACTION_MODIFIED || size == 0 || size%2 != 0 || size > uint32(len(buf)-12) {
			return false
		}
		units := make([]uint16, size/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(buf[12+2*i:])
			if units[i] == 0 {
				return false
			}
		}
		rel := windows.UTF16ToString(units)
		if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || rel == "." {
			return false
		}
		info, err := os.Lstat(filepath.Join(stage, rel))
		if err != nil || !info.IsDir() || isOrcaReparse(info) {
			return false
		}
		if next == 0 {
			return true
		}
		if next < 12+size || next%4 != 0 || next >= uint32(len(buf)) {
			return false
		}
		buf = buf[next:]
	}
	return false
}
