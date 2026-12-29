//go:build linux || darwin

package installer

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

var errOrcaPeer = errors.New("无法核验 Orca 本机连接的身份")

func dialOrcaPeer(ctx context.Context, kind, endpoint string, pid int, desktop string) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if kind != "unix" || pid <= 0 || !filepath.IsAbs(desktop) || filepath.Clean(desktop) != desktop ||
		!filepath.IsAbs(endpoint) || filepath.Clean(endpoint) != endpoint || strings.ContainsAny(endpoint, "\x00\r\n") {
		return nil, errOrcaPeer
	}
	before := trustedOrcaSocket(endpoint)
	if before == nil {
		return nil, errOrcaPeer
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", endpoint)
	if err != nil {
		return nil, err
	}
	// Authenticate the connected descriptor, not just the on-disk socket.
	// Do not return a writable connection if the endpoint changed mid-dial.
	verified := false
	if c, ok := conn.(*net.UnixConn); ok {
		if raw, e := c.SyscallConn(); e == nil {
			err = raw.Control(func(fd uintptr) {
				verified = verifiedOrcaSocket(int(fd), pid, desktop)
			})
		}
	}
	if err != nil || !verified || !os.SameFile(before, trustedOrcaSocket(endpoint)) {
		conn.Close()
		return nil, errOrcaPeer
	}
	if err := ctx.Err(); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func trustedOrcaSocket(endpoint string) os.FileInfo {
	uid := uint32(os.Getuid())
	socket, err := os.Lstat(endpoint)
	if err != nil || socket.Mode()&os.ModeSocket == 0 || socket.Mode().Perm()&0077 != 0 {
		return nil
	}
	owner, ok := socket.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uid {
		return nil
	}
	parent := filepath.Dir(endpoint)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return nil
	}
	// Darwin aliases /tmp and /var to their counterparts under /private.
	if resolved != parent && !(runtime.GOOS == "darwin" && resolved == "/private"+parent &&
		(strings.HasPrefix(parent+"/", "/tmp/") || strings.HasPrefix(parent+"/", "/var/"))) {
		return nil
	}
	// Orca relocates long socket names into two private folders under /tmp.
	tmp := "/tmp"
	if runtime.GOOS == "darwin" {
		tmp = "/private/tmp"
	}
	short := strings.HasPrefix(resolved, tmp+"/.orca-daemon-")
	if short && filepath.Dir(resolved) != tmp+"/.orca-daemon-"+strconv.Itoa(int(uid)) {
		return nil
	}
	for dir := resolved; ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return nil
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uid && (dir == resolved || stat.Uid != 0) {
			return nil
		}
		if short && (dir == resolved || dir == filepath.Dir(resolved)) && (stat.Uid != uid || info.Mode().Perm()&0077 != 0) {
			return nil
		}
		// A root-owned sticky /tmp is allowed only above a user directory.
		if info.Mode().Perm()&0022 != 0 && (dir == resolved || stat.Uid != 0 || info.Mode()&os.ModeSticky == 0) {
			return nil
		}
		if filepath.Dir(dir) == dir {
			return socket
		}
	}
}
