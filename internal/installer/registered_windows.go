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

var invalidOrca = errors.New("原有 Orca 的安装记录与程序版本不一致，请先修复工作台")

func findRegisteredDesktop(installDir string) (registeredDesktop, error) {
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			r, err := readRegistration(root, view)
			if err != nil {
				if errors.Is(err, registry.ErrNotExist) {
					return registeredDesktop{}, errors.New("原有 Orca 缺少卸载记录，请先用官方安装程序修复工作台")
				}
				return registeredDesktop{}, errors.New("无法读取原有 Orca 的安装记录，请检查当前账户的读取权限")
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
		return registeredDesktop{}, errors.New("原有 Orca 的安装目录无效，请检查工作台是否仍在本机磁盘上")
	}
	if strings.EqualFold(dir, filepath.Join(installDir, "desktop")) && !existingManagedDesktop(dir, installDir) {
		return registeredDesktop{}, nil
	}
	gui := filepath.Join(dir, "Orca.exe")
	cli := filepath.Join(dir, "resources", "bin", "orca.exe")
	icon := strings.Trim(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(r.icon), ",0")), `"`)
	if r.displayName != "Orca" || !strings.EqualFold(strings.ReplaceAll(r.publisher, " ", ""), "stablyai") ||
		!strings.EqualFold(filepath.Clean(icon), gui) || r.version == "" || len(r.version) > 64 || strings.ContainsAny(r.version, "\r\n\x00") {
		return registeredDesktop{}, invalidOrca
	}
	for _, f := range []struct{ name, description, label string }{{gui, "Orca", "Orca 主程序"}, {cli, "Orca CLI Launcher", "Orca 命令行程序"}} {
		resolved, err := filepath.EvalSymlinks(f.name)
		if errors.Is(err, os.ErrNotExist) {
			return registeredDesktop{}, fmt.Errorf("原安装目录缺少 %s，请用官方安装程序修复工作台", f.label)
		}
		if err != nil || !strings.EqualFold(resolved, f.name) {
			return registeredDesktop{}, fmt.Errorf("无法确认 %s 的实际位置，请检查目录权限和重定向设置", f.label)
		}
		if err := verifyOrcaFile(f.name, f.description, ""); err != nil {
			return registeredDesktop{}, fmt.Errorf("%s%w", f.label, err)
		}
	}
	return registeredDesktop{gui: gui, cli: cli, version: r.version, uninstall: r.uninstall}, nil
}

// Verify Authenticode locally. A registry value or an unrelated executable
// called orca.exe is not sufficient for reuse.
func signedOrcaFile(name, description string) bool {
	return verifyOrcaFile(name, description, "") == nil
}

func verifyOrcaFile(name, description, version string) error {
	if fi, err := os.Lstat(name); err != nil || !fi.Mode().IsRegular() {
		return errors.New("文件无法读取，请检查安装目录和读取权限")
	}
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return errors.New("文件路径无效")
	}
	if err := verifyPublisher(p, verifyTrust(p, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, nil)); err != nil {
		return err
	}
	if !orcaProductInfo(name, description, version) {
		return errors.New("的产品、发布者或版本信息与 Orca 安装记录不符")
	}
	return nil
}

func orcaProductInfo(name, description, version string) bool {
	got, ok := orcaProductVersion(name, description)
	return ok && (version == "" || got == version || description == "Orca" && got == version+".0")
}

// Return an empty version only for a verified legacy launcher. The GUI
// version is never a substitute for a conflicting launcher version.
func orcaProductVersion(name, description string) (string, bool) {
	var zero windows.Handle
	size, err := windows.GetFileVersionInfoSize(name, &zero)
	if err != nil || size == 0 || size > 1<<20 {
		return "", false
	}
	block := make([]byte, size)
	blob := unsafe.Pointer(&block[0])
	if windows.GetFileVersionInfo(name, 0, size, blob) != nil {
		return "", false
	}
	var translation *[2]uint16
	var n uint32
	if windows.VerQueryValue(blob, `\VarFileInfo\Translation`, unsafe.Pointer(&translation), &n) != nil || n < 4 || translation == nil {
		return "", false
	}
	get := func(key string) string {
		sub := fmt.Sprintf(`\StringFileInfo\%04x%04x\%s`, translation[0], translation[1], key)
		var chars *uint16
		if windows.VerQueryValue(blob, sub, unsafe.Pointer(&chars), &n) != nil || chars == nil || n == 0 || n > 4096 {
			return ""
		}
		return windows.UTF16ToString(unsafe.Slice(chars, n))
	}
	product, company, fileVersion := get("ProductName"), get("CompanyName"), get("ProductVersion")
	// Early signed .NET launchers have no assembly attributes. Their
	// original filename identifies the role, but only the signed desktop
	// can attest to the release version. Restrict this metadata fallback
	// to known Orca signing certificates, even on an online machine.
	if description == "Orca CLI Launcher" && product == "" && company == "" &&
		strings.TrimSpace(get("FileDescription")) == "" && (fileVersion == "" || fileVersion == "0.0.0.0") &&
		strings.EqualFold(get("OriginalFilename"), "orca.exe") && strings.EqualFold(get("InternalName"), "orca.exe") {
		p, err := windows.UTF16PtrFromString(name)
		return "", err == nil && offlineOrcaTrust(p, orcaRoots)
	}
	match := product == "Orca" && get("FileDescription") == description && strings.EqualFold(strings.ReplaceAll(company, " ", ""), "stablyai")
	return fileVersion, match && (description != "Orca CLI Launcher" || fileVersion != "")
}
