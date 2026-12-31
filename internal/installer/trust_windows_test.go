package installer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestOnlyMissingChainUsesOfflineTrust(t *testing.T) {
	for _, code := range []windows.Handle{windows.CERT_E_CHAINING, windows.CERT_E_UNTRUSTEDROOT} {
		if !missingChain(windows.Errno(code)) {
			t.Errorf("missing chain rejected: %x", code)
		}
	}
	for _, code := range []windows.Handle{windows.TRUST_E_BAD_DIGEST, windows.TRUST_E_NOSIGNATURE, windows.CERT_E_EXPIRED,
		windows.CERT_E_REVOKED, windows.TRUST_E_EXPLICIT_DISTRUST, windows.CERT_E_WRONG_USAGE, windows.TRUST_E_SUBJECT_NOT_TRUSTED} {
		if missingChain(windows.Errno(code)) {
			t.Errorf("policy error retried: %x", code)
		}
	}
	if missingChain(nil) || missingChain(errors.New("local error")) {
		t.Fatal("unexpected fallback")
	}
}

func TestOfflineOrcaTrustRejectsUnrelatedFiles(t *testing.T) {
	exe, err := os.Executable()
	must(t, err)
	for _, name := range []string{exe, filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")} {
		p, err := windows.UTF16PtrFromString(name)
		must(t, err)
		if offlineOrcaTrust(p, orcaRoots) {
			t.Fatal("unexpected signer")
		}
	}
}

func TestLocalOfflineOrcaTrust(t *testing.T) {
	cli := os.Getenv("ORCABOX_TEST_ORCA")
	if cli == "" {
		t.Skip("set ORCABOX_TEST_ORCA for read-only checks with a real signed Orca CLI")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(cli)))
	for _, name := range []string{cli, filepath.Join(root, "Orca.exe"), filepath.Join(root, "Uninstall Orca.exe")} {
		p, err := windows.UTF16PtrFromString(name)
		must(t, err)
		if !offlineOrcaTrust(p, orcaRoots) {
			t.Fatalf("expected a valid offline chain for %s", filepath.Base(name))
		}
		must(t, verifyPublisher(p, windows.Errno(windows.CERT_E_CHAINING)))
		if verifyPublisher(p, windows.Errno(windows.TRUST_E_EXPLICIT_DISTRUST)) == nil {
			t.Fatal("replaced an explicit system policy decision")
		}
		if offlineOrcaTrust(p, nil) {
			t.Fatal("trusted without the dedicated root store")
		}
	}
	data, err := os.ReadFile(cli)
	must(t, err)
	if len(data) < 8192 {
		t.Fatal("missing CLI image")
	}
	data[4096] ^= 1
	name := filepath.Join(t.TempDir(), "changed.exe")
	must(t, os.WriteFile(name, data, 0600))
	p, err := windows.UTF16PtrFromString(name)
	must(t, err)
	if offlineOrcaTrust(p, orcaRoots) {
		t.Fatal("accepted modified file with original embedded signer")
	}
	if verifyPublisher(p, windows.Errno(windows.CERT_E_UNTRUSTEDROOT)) == nil {
		t.Fatal("accepted a modified file when system root missing")
	}
}
