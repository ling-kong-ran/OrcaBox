package installer

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func verifiedOrcaSocket(fd, pid int, desktop string) bool {
	server, err := unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	if err != nil || server != pid {
		return false
	}
	cred, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil || cred.Version != 0 || cred.Uid != uint32(os.Getuid()) {
		return false
	}
	// libproc's proc_pidpath uses this XNU proc_info call. It looks up
	// the executable vnode without reading argv or the process environment.
	const (
		procInfoCallPIDInfo = 2
		procPIDPathInfo     = 11
	)
	var path [4 * unix.PathMax]byte // PROC_PIDPATHINFO_MAXSIZE
	_, _, errno := syscall.Syscall6(unix.SYS_PROC_INFO, procInfoCallPIDInfo, uintptr(pid), procPIDPathInfo,
		0, uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	n := bytes.IndexByte(path[:], 0)
	return errno == 0 && n > 0 && string(path[:n]) == desktop
}
