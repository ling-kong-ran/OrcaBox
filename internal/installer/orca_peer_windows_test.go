package installer

import (
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/Microsoft/go-winio"
)

func listenOrcaTestPeer(t *testing.T) (net.Listener, string, string) {
	t.Helper()
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf(`\\.\pipe\orca-%d-%x`, os.Getpid(), id)
	ln, err := winio.ListenPipe(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln, "named-pipe", name
}

func TestLocalOrcaPipe(t *testing.T) {
	const prefix = `\\.\pipe\orca-`
	if !localOrcaPipe(prefix + "1204-Xg_4") {
		t.Fatal("valid name rejected")
	}
	for _, name := range []string{
		prefix, `\\remote\pipe\orca-1`, `\\?\pipe\orca-1`, `\\.\pipe\other`,
		prefix + `a\other`, prefix + `../other`, prefix + "x:other", prefix + "x ", prefix + "x\x00",
		prefix + "x\n", prefix + strings.Repeat("x", 257-len(prefix)),
	} {
		if localOrcaPipe(name) {
			t.Errorf("unsafe pipe name accepted: %q", name)
		}
	}
}
