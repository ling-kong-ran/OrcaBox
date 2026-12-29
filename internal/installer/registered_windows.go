package installer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Stable NSIS application ID shared by the user and machine installs.
const orcaAppID = "2b325ec9-0ed1-575f-ad70-e08307aee879"

type registration struct {
	dir, displayName, publisher, version, icon string
	uninstall                                  string
}

func readRegistration(key registry.Key, view uint32) (registration, error) {
	var r registration
	open := func(path string) (registry.Key, error) { return registry.OpenKey(key, path, registry.QUERY_VALUE|view) }
	k, err := open(`Software\` + orcaAppID)
	if errors.Is(err, registry.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	defer k.Close()
	r.dir, _, err = k.GetStringValue("InstallLocation")
	if errors.Is(err, registry.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	uninstall, err := open(`Software\Microsoft\Windows\CurrentVersion\Uninstall\` + orcaAppID)
	if err != nil {
		return r, err
	}
	defer uninstall.Close()
	r.displayName, _, _ = uninstall.GetStringValue("DisplayName")
	r.version, _, _ = uninstall.GetStringValue("DisplayVersion")
	r.publisher, _, _ = uninstall.GetStringValue("Publisher")
	r.icon, _, _ = uninstall.GetStringValue("DisplayIcon")
	r.uninstall, _, _ = uninstall.GetStringValue("UninstallString")
	return r, nil
}

var invalidOrca = errors.New("检测到原有 Orca，但无法在本机核验安装记录和数字签名。请先检查原工作台，已停止自动替换")

func findRegisteredDesktop(installDir string) (registeredDesktop, error) {
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			r, err := readRegistration(root, view)
			if err != nil {
				return registeredDesktop{}, invalidOrca
			}
			if r.dir == "" {
				continue
			}
			got, err := checkRegistration(r, installDir)
			got.machine = root == registry.LOCAL_MACHINE
			return got, err
		}
	}
	return registeredDesktop{}, nil
}

// A previous OrcaBox deployment can own the exact desktop/ child. It must
// still pass the same signed registration checks as an independent install.
func existingManagedDesktop(dir, installDir string) bool {
	if !strings.EqualFold(dir, filepath.Join(installDir, "desktop")) || !desktopReady(installDir) {
		return false
	}
	s, err := readState(installDir, installDir)
	return err == nil && s != nil && !s.Isolated
}

func checkRegistration(r registration, installDir string) (registeredDesktop, error) {
	dir := filepath.Clean(r.dir)
	if len(filepath.VolumeName(dir)) != 2 || !filepath.IsAbs(dir) || filepath.Dir(dir) == dir {
		return registeredDesktop{}, invalidOrca
	}
	if strings.EqualFold(dir, filepath.Join(installDir, "desktop")) && !existingManagedDesktop(dir, installDir) {
		return registeredDesktop{}, nil
	}
	gui := filepath.Join(dir, "Orca.exe")
	cli := filepath.Join(dir, "resources", "bin", "orca.exe")
	icon := strings.Trim(strings.TrimSuffix(r.icon, ",0"), `"`)
	if r.displayName != "Orca" || !strings.EqualFold(strings.ReplaceAll(r.publisher, " ", ""), "stablyai") ||
		!strings.EqualFold(filepath.Clean(icon), gui) || r.version == "" || len(r.version) > 64 || strings.ContainsAny(r.version, "\r\n\x00") {
		return registeredDesktop{}, invalidOrca
	}
	for _, f := range []struct{ name, description string }{{gui, "Orca"}, {cli, "Orca CLI Launcher"}} {
		resolved, err := filepath.EvalSymlinks(f.name)
		if err != nil || !strings.EqualFold(resolved, f.name) || !signedOrcaFile(f.name, f.description) {
			return registeredDesktop{}, invalidOrca
		}
	}
	return registeredDesktop{gui: gui, cli: cli, version: r.version, uninstall: r.uninstall}, nil
}

// Verify Authenticode using only the local trust store. A registry value or
// an unrelated executable called orca.exe is not sufficient for reuse.
func signedOrcaFile(name, description string) bool {
	return checkOrcaSignature(name, description, "")
}

func checkOrcaSignature(name, description, version string) bool {
	if fi, err := os.Lstat(name); err != nil || !fi.Mode().IsRegular() {
		return false
	}
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return false
	}
	file := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: p}
	data := windows.WinTrustData{
		Size: uint32(unsafe.Sizeof(windows.WinTrustData{})), UIChoice: windows.WTD_UI_NONE,
		UnionChoice: windows.WTD_CHOICE_FILE, FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
		StateAction: windows.WTD_STATEACTION_VERIFY, ProvFlags: windows.WTD_CACHE_ONLY_URL_RETRIEVAL | windows.WTD_REVOCATION_CHECK_NONE,
	}
	err = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	if err != nil {
		return false
	}
	var zero windows.Handle
	size, err := windows.GetFileVersionInfoSize(name, &zero)
	if err != nil || size == 0 || size > 1<<20 {
		return false
	}
	block := make([]byte, size)
	blob := unsafe.Pointer(&block[0])
	if windows.GetFileVersionInfo(name, 0, size, blob) != nil {
		return false
	}
	var translation *[2]uint16
	var n uint32
	if windows.VerQueryValue(blob, `\VarFileInfo\Translation`, unsafe.Pointer(&translation), &n) != nil || n < 4 || translation == nil {
		return false
	}
	get := func(key string) string {
		sub := fmt.Sprintf(`\StringFileInfo\%04x%04x\%s`, translation[0], translation[1], key)
		var chars *uint16
		if windows.VerQueryValue(blob, sub, unsafe.Pointer(&chars), &n) != nil || chars == nil || n == 0 || n > 4096 {
			return ""
		}
		return windows.UTF16ToString(unsafe.Slice(chars, n))
	}
	return get("ProductName") == "Orca" && get("FileDescription") == description && strings.EqualFold(strings.ReplaceAll(get("CompanyName"), " ", ""), "stablyai") &&
		(version == "" || get("ProductVersion") == version)
}
