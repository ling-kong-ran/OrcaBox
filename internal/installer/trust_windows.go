package installer

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Public CA certificates only, never a machine store or a root from the ZIP.
// The code-signing CA is GlobalSign Code Signing Root R45. The two DigiCert
// anchors cover the current timestamp service and its cross-signed chain.
//
//go:embed orca-roots.crt
var orcaRoots []byte

// The offline policy is scoped to the publisher of the official Windows
// builds. Certificate rotation requires reviewing the new signer; the normal
// Windows policy remains the first choice for all releases.
const orcaSignerSHA256 = "f32ce1e12ad7da5685385a09fc6397ea3a61ac4d5303f3d4fdc22b08cafa4241"

var (
	crypt32           = windows.NewLazySystemDLL("crypt32.dll")
	createChainEngine = crypt32.NewProc("CertCreateCertificateChainEngine")
	freeChainEngine   = crypt32.NewProc("CertFreeCertificateChainEngine")
	// WINTRUST_ACTION_GENERIC_CHAIN_VERIFY, Softpub.h
	genericChain  = windows.GUID{Data1: 0xfc451c16, Data2: 0xac75, Data3: 0x11d1, Data4: [8]byte{0xb4, 0xb8, 0, 0xc0, 0x4f, 0xb6, 0x6e, 0xa0}}
	chainCallback = windows.NewCallback(verifyOrcaChains)
)

// Wincrypt.h CERT_CHAIN_ENGINE_CONFIG and Softpub.h WTD_GENERIC_CHAIN_POLICY_*
// are not exposed in x/sys/windows. All pointers belong to the synchronous
// WinVerifyTrust call and are released before its engine is freed.
type chainEngineConfig struct {
	size                                             uint32
	restrictedRoot, restrictedTrust, restrictedOther windows.Handle
	additionalCount                                  uint32
	additionalStores                                 *windows.Handle
	flags, timeout, maxCached, cycleModulus          uint32
	exclusiveRoot, exclusiveTrustedPeople            windows.Handle
	exclusiveFlags                                   uint32
}

type chainCreateInfo struct {
	size     uint32
	engine   windows.Handle
	params   *windows.CertChainPara
	flags    uint32
	reserved uintptr
}

type chainPolicyData struct {
	size              uint32
	signer, timestamp *chainCreateInfo
	callback          uintptr
	verified          *uint32
}

type chainSigner struct {
	size             uint32
	chain            *windows.CertChainContext
	kind             uint32
	signerInfo       uintptr
	status, counters uint32
	counter          **chainSigner
}

func validSigner(s *chainSigner, policy uintptr) bool {
	if s == nil || uintptr(s.size) < unsafe.Sizeof(*s) || s.status != 0 || s.signerInfo == 0 ||
		s.chain == nil || s.chain.TrustStatus.ErrorStatus != 0 || s.chain.ChainCount != 1 {
		return false
	}
	params := windows.CertChainPolicyPara{Size: uint32(unsafe.Sizeof(windows.CertChainPolicyPara{}))}
	status := windows.CertChainPolicyStatus{Size: uint32(unsafe.Sizeof(windows.CertChainPolicyStatus{}))}
	return windows.CertVerifyCertificateChainPolicy(policy, s.chain, &params, &status) == nil && status.Error == 0
}

// WinTrust must first authenticate the file digest and its signed message.
// The callback applies Windows' Authenticode policies to the resulting
// publisher and timestamp chains, with no ignored policy errors.
func verifyOrcaChains(_ uintptr, stepError, _ uint32, count uint32, signers **chainSigner, verified *uint32) uintptr {
	const reject = uintptr(windows.TRUST_E_SUBJECT_NOT_TRUSTED)
	if stepError != 0 || count != 1 || signers == nil || verified == nil {
		return reject
	}
	s := *signers
	if !validSigner(s, windows.CERT_CHAIN_POLICY_AUTHENTICODE) || s.kind != 0 ||
		s.counters != 1 || s.counter == nil || !validSigner(*s.counter, windows.CERT_CHAIN_POLICY_AUTHENTICODE_TS) ||
		(*s.counter).kind != 0x10 { // SGNR_TYPE_TIMESTAMP
		return reject
	}
	if s.chain.Chains == nil || *s.chain.Chains == nil {
		return reject
	}
	chain := *s.chain.Chains
	if chain.NumElements < 2 || chain.Elements == nil || *chain.Elements == nil {
		return reject
	}
	cert := (*chain.Elements).CertContext
	if cert == nil || cert.EncodedCert == nil || cert.Length == 0 || cert.Length > 1<<20 {
		return reject
	}
	hash := sha256.Sum256(unsafe.Slice(cert.EncodedCert, cert.Length))
	if hex.EncodeToString(hash[:]) != orcaSignerSHA256 {
		return reject
	}
	*verified = 1
	return 0
}

func verifyTrust(path *uint16, action *windows.GUID, policy *chainPolicyData) error {
	file := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: path}
	data := windows.WinTrustData{
		Size: uint32(unsafe.Sizeof(windows.WinTrustData{})), UIChoice: windows.WTD_UI_NONE,
		UnionChoice: windows.WTD_CHOICE_FILE, FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
		StateAction: windows.WTD_STATEACTION_VERIFY,
		ProvFlags:   windows.WTD_CACHE_ONLY_URL_RETRIEVAL | windows.WTD_REVOCATION_CHECK_NONE | windows.WTD_DISABLE_MD2_MD4,
	}
	if policy != nil {
		var pin runtime.Pinner
		pin.Pin(policy)
		defer pin.Unpin()
		data.PolicyCallbackData = uintptr(unsafe.Pointer(policy))
	}
	err := windows.WinVerifyTrustEx(windows.InvalidHWND, action, &data)
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	_ = windows.WinVerifyTrustEx(windows.InvalidHWND, action, &data)
	return err
}

func missingChain(err error) bool {
	return errors.Is(err, windows.Errno(windows.CERT_E_UNTRUSTEDROOT)) || errors.Is(err, windows.Errno(windows.CERT_E_CHAINING))
}

// A missing chain in a disconnected Windows image can be retried with our
// private trust engine. No policy error, tampering, expiry or explicit
// distrust can authorize that retry.
func verifyPublisher(path *uint16, systemErr error) error {
	if systemErr == nil {
		return nil
	}
	var status windows.Errno
	errors.As(systemErr, &status)
	code := fmt.Sprintf("（0x%08X）", uint32(status))
	if missingChain(systemErr) {
		if offlineOrcaTrust(path, orcaRoots) {
			return nil
		}
		return fmt.Errorf("的签名证书链无法在本机验证%s，请管理员检查离线代码签名证书和时间戳证书", code)
	}
	switch windows.Handle(status) {
	case windows.CERT_E_EXPIRED:
		return fmt.Errorf("的签名证书不在有效期内%s，请检查电脑日期和时间", code)
	case windows.TRUST_E_BAD_DIGEST, windows.TRUST_E_NOSIGNATURE:
		return fmt.Errorf("的数字签名缺失或文件已损坏%s，请使用完整的官方程序", code)
	case windows.TRUST_E_EXPLICIT_DISTRUST, windows.CERT_E_REVOKED:
		return fmt.Errorf("的签名证书已被 Windows 拒绝%s，请联系管理员", code)
	}
	return fmt.Errorf("未通过 Windows 数字签名验证%s，请联系管理员", code)
}

func offlineOrcaTrust(path *uint16, roots []byte) bool {
	store, err := windows.CertOpenStore(windows.CERT_STORE_PROV_MEMORY, 0, 0, windows.CERT_STORE_CREATE_NEW_FLAG, 0)
	if err != nil {
		return false
	}
	defer windows.CertCloseStore(store, 0)
	for len(roots) > 0 {
		var block *pem.Block
		block, roots = pem.Decode(roots)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Bytes) == 0 {
			return false
		}
		cert, err := windows.CertCreateCertificateContext(windows.X509_ASN_ENCODING, &block.Bytes[0], uint32(len(block.Bytes)))
		if err != nil {
			return false
		}
		err = windows.CertAddCertificateContextToStore(store, cert, windows.CERT_STORE_ADD_ALWAYS, nil)
		windows.CertFreeCertificateContext(cert)
		if err != nil {
			return false
		}
	}
	const cacheOnly = 0x4 // CERT_CHAIN_CACHE_ONLY_URL_RETRIEVAL
	cfg := chainEngineConfig{size: uint32(unsafe.Sizeof(chainEngineConfig{})), flags: cacheOnly, exclusiveRoot: store}
	var engine windows.Handle
	ok, _, _ := createChainEngine.Call(uintptr(unsafe.Pointer(&cfg)), uintptr(unsafe.Pointer(&engine)))
	if ok == 0 || engine == 0 {
		return false
	}
	defer freeChainEngine.Call(uintptr(engine))
	// Also disable AuthRoot auto-update, AIA retrieval and network revocation
	// retrieval during both chains' construction.
	info := func(usage string) *chainCreateInfo {
		oid, _ := windows.BytePtrFromString(usage)
		params := &windows.CertChainPara{Size: uint32(unsafe.Sizeof(windows.CertChainPara{}))}
		params.RequestedUsage.Usage = windows.CertEnhKeyUsage{Length: 1, UsageIdentifiers: &oid}
		return &chainCreateInfo{size: uint32(unsafe.Sizeof(chainCreateInfo{})), engine: engine, params: params,
			flags: cacheOnly | 0x100 | 0x2000 | 0x80000000}
	}
	var verified uint32
	policy := chainPolicyData{size: uint32(unsafe.Sizeof(chainPolicyData{})), callback: chainCallback, verified: &verified,
		signer: info("1.3.6.1.5.5.7.3.3"), timestamp: info("1.3.6.1.5.5.7.3.8")}
	return verifyTrust(path, &genericChain, &policy) == nil && verified == 1
}
