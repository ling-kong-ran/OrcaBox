//go:build linux || darwin

package installer

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func listenOrcaTestPeer(t *testing.T) (net.Listener, string, string) {
	t.Helper()
	return listenOrcaUnixTestPeer(t, "orcabox-peer-")
}

func listenOrcaUnixTestPeer(t *testing.T, prefix string) (net.Listener, string, string) {
	t.Helper()
	// Keep sockaddr_un short even on Darwin, whose default TMPDIR can be long.
	root, err := os.MkdirTemp("/tmp", prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	dir := filepath.Join(root, "private")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	addr := filepath.Join(dir, "test.sock")
	ln, err := net.Listen("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	if err := os.Chmod(addr, 0600); err != nil {
		t.Fatal(err)
	}
	return ln, "unix", addr
}

func TestOrcaPeerRejectsWrongFallbackDirectory(t *testing.T) {
	// An otherwise private fallback directory must still carry the current
	// user's numeric ID. Never touch an actual daemon's directory in tests.
	_, _, addr := listenOrcaUnixTestPeer(t, ".orca-daemon-test-")
	if trustedOrcaSocket(addr) != nil {
		t.Fatal("accepted unexpected daemon directory")
	}
}

func TestOrcaPeerRejectsInsecureSocket(t *testing.T) {
	_, _, addr := listenOrcaTestPeer(t)
	dir := filepath.Dir(addr)
	root := filepath.Dir(dir)
	if trustedOrcaSocket(addr) == nil {
		t.Fatal("private socket rejected")
	}
	if err := os.Symlink(dir, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(addr, addr+".link"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(addr+".file", nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{filepath.Join(root, "alias", filepath.Base(addr)), addr + ".link", addr + ".file"} {
		if trustedOrcaSocket(bad) != nil {
			t.Errorf("accepted socket alias or ordinary file: %s", bad)
		}
	}
	for _, tc := range []struct {
		name    string
		mode    os.FileMode
		restore os.FileMode
	}{
		{addr, 0666, 0600},
		{dir, 0777, 0700},
		{root, 0770, 0700},
	} {
		if err := os.Chmod(tc.name, tc.mode); err != nil {
			t.Fatal(err)
		}
		if trustedOrcaSocket(addr) != nil {
			t.Errorf("unsafe permissions %o on %s accepted", tc.mode, tc.name)
		}
		if err := os.Chmod(tc.name, tc.restore); err != nil {
			t.Fatal(err)
		}
	}
}
