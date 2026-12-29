package installer

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

var errOrcaPeer = errors.New("无法核验 Orca 本机连接的身份")

func localOrcaPipe(endpoint string) bool {
	suffix, ok := strings.CutPrefix(endpoint, `\\.\pipe\orca-`)
	if !ok || suffix == "" || len(endpoint) > 256 {
		return false
	}
	for _, c := range suffix {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// No protocol bytes may leave the installer until we have checked the server
// of this exact pipe instance. Neither the metadata nor the pipe name proves
// who is on the other side.
func dialOrcaPeer(ctx context.Context, kind, endpoint string, pid int, desktop string) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if kind != "named-pipe" || !localOrcaPipe(endpoint) || pid <= 0 ||
		!filepath.IsAbs(desktop) || len(filepath.VolumeName(desktop)) != 2 || filepath.Clean(desktop) != desktop {
		return nil, errOrcaPeer
	}
	conn, err := winio.DialPipeContext(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	fd, ok := conn.(interface{ Fd() uintptr })
	if !ok || !verifiedOrcaPipe(windows.Handle(fd.Fd()), pid, desktop) {
		conn.Close()
		return nil, errOrcaPeer
	}
	if err := ctx.Err(); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func verifiedOrcaPipe(pipe windows.Handle, pid int, desktop string) bool {
	var server uint32
	if windows.GetNamedPipeServerProcessId(pipe, &server) != nil || int(server) != pid {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, server)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var ours, theirs uint32
	if windows.ProcessIdToSessionId(uint32(os.Getpid()), &ours) != nil ||
		windows.ProcessIdToSessionId(server, &theirs) != nil || theirs != ours {
		return false
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !sameDesktopUser(h, user.User.Sid) {
		return false
	}
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil ||
		!strings.EqualFold(windows.UTF16ToString(buf[:n]), desktop) {
		return false
	}
	status, err := windows.WaitForSingleObject(h, 0)
	return err == nil && status == uint32(windows.WAIT_TIMEOUT)
}
