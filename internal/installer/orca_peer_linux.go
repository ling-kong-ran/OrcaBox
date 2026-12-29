package installer

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

func verifiedOrcaSocket(fd, pid int, desktop string) bool {
	peer, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	return err == nil && int(peer.Pid) == pid && peer.Uid == uint32(os.Getuid()) &&
		ownsDesktopPID(strconv.Itoa(pid), desktop)
}
