package bridge

import (
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func configBase() (string, error) {
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		return dir, nil
	}
	return os.UserConfigDir()
}

func restrictKey(name string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// Preserve the original spelling, ordering and expandable entries in PATH.
func appendWindowsPath(value, bin string, expand bool) (string, bool) {
	for _, s := range strings.Split(value, ";") {
		if expand && strings.Contains(s, "%") {
			if resolved, err := registry.ExpandString(s); err == nil {
				s = resolved
			}
		}
		if strings.EqualFold(filepath.Clean(strings.Trim(s, ` "`)), bin) {
			return value, false
		}
	}
	if value != "" && !strings.HasSuffix(value, ";") {
		value += ";"
	}
	return value + bin, true
}

// The registry receives only executable directories for the current user.
func addPathDir(bin string) error {
	if strings.Contains(bin, ";") {
		return errors.New("安装目录包含分号，无法自动设置命令路径")
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	value, kind, err := k.GetStringValue("Path")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	value, changed := appendWindowsPath(value, bin, kind == registry.EXPAND_SZ)
	if !changed {
		return nil
	}
	if kind == registry.SZ {
		err = k.SetStringValue("Path", value)
	} else {
		err = k.SetExpandStringValue("Path", value)
	}
	if err != nil {
		return err
	}
	env, _ := windows.UTF16PtrFromString("Environment")
	send := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")
	if send.Find() == nil {
		// HWND_BROADCAST, WM_SETTINGCHANGE, SMTO_ABORTIFHUNG
		send.Call(0xffff, 0x1a, 0, uintptr(unsafe.Pointer(env)), 2, 1500, 0)
	}
	return nil
}

func writeLauncher(dir, root, id string, c command, gateway, key string, profile *launchProfile) error {
	if strings.ContainsAny(c.path+key+gateway+strings.Join(c.args, ""), "\"\x00\r\n") {
		return errors.New("启动路径包含无效字符")
	}
	escape := func(v string) string { return strings.ReplaceAll(v, "%", "%%") }
	// cmd.exe may be using an OEM code page. Let it resolve the installation
	// and profile prefixes as Unicode values instead of embedding their bytes.
	configRoot := "%LOCALAPPDATA%"
	if os.Getenv("LOCALAPPDATA") == "" {
		configRoot = "%APPDATA%"
	}
	key = configRoot + `\OrcaBox\credentials\` + filepath.Base(key)
	var b strings.Builder
	b.WriteString("@echo off\r\nsetlocal DisableDelayedExpansion\r\n")
	legacy := profile == nil
	routes := GatewayURLs(gateway)
	if gateway == "" {
		b.WriteString(`if not exist "` + key + "\" goto run\r\n")
	}
	for _, name := range providerOverrides {
		b.WriteString("set \"" + name + "=\"\r\n")
	}
	if profile == nil {
		profile = &launchProfile{
			settings: []string{"OPENAI_BASE_URL=" + routes.OpenAI, "ANTHROPIC_BASE_URL=" + routes.Anthropic},
			secrets:  []string{"OPENAI_API_KEY", routes.authName()},
		}
	} else {
		b.WriteString("set \"OPENAI_BASE_URL=\"\r\nset \"ANTHROPIC_BASE_URL=\"\r\n")
		for _, name := range modelOverrides {
			b.WriteString("set \"" + name + "=\"\r\n")
		}
	}
	for _, setting := range profile.settings {
		b.WriteString("set \"" + escape(setting) + "\"\r\n")
	}
	if len(profile.secrets) > 0 {
		if profile.readySuffix != "" {
			b.WriteString(`if not exist "` + key + profile.readySuffix + "\" (echo Please refresh models in OrcaBox. 1>&2 & exit /b 1)\r\n")
		}
		b.WriteString(`if not exist "` + key + "\" goto run\r\n")
		// Redirection keeps the key out of command lines and script text.
		for _, name := range profile.secrets {
			b.WriteString(`set /p "` + name + `="<"` + key + "\" || exit /b 1\r\n")
		}
		if legacy && gateway != "" {
			b.WriteString("set \"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST=1\"\r\n")
		}
	}
	b.WriteString(":run\r\n")
	for i, p := range append([]string{c.path}, c.args...) {
		if i > 0 {
			b.WriteByte(' ')
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || !filepath.IsLocal(rel) {
			return errors.New("助手启动路径不在安装目录内")
		}
		b.WriteString(`"%~dp0..\` + escape(rel) + `"`)
	}
	b.WriteString(" %*\r\nexit /b %errorlevel%\r\n")
	return os.WriteFile(filepath.Join(dir, id+".cmd"), []byte(b.String()), 0700)
}

// Windows junctions do not require Developer Mode or administrator rights.
// The mount-point reparse buffer contains two byte-counted UTF-16 names.
func linkDir(target, name string) error {
	sub, err := windows.UTF16FromString(`\??\` + target)
	if err != nil {
		return err
	}
	printName, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	data := make([]byte, 16+2*(len(sub)+len(printName)))
	if len(data) > 16*1024 {
		return errors.New("技能目录的路径过长")
	}
	binary.LittleEndian.PutUint32(data, windows.IO_REPARSE_TAG_MOUNT_POINT)
	binary.LittleEndian.PutUint16(data[4:], uint16(len(data)-8))
	binary.LittleEndian.PutUint16(data[10:], uint16(2*(len(sub)-1)))
	binary.LittleEndian.PutUint16(data[12:], uint16(2*len(sub)))
	binary.LittleEndian.PutUint16(data[14:], uint16(2*(len(printName)-1)))
	for i, c := range append(sub, printName...) {
		binary.LittleEndian.PutUint16(data[16+i*2:], c)
	}
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	if err = os.Mkdir(name, 0700); err != nil {
		return err
	}
	h, err := windows.CreateFile(path, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err == nil {
		var written uint32
		err = windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &written, nil)
		windows.CloseHandle(h)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

// A sibling temporary file often inherits the exact policy of the original.
// Reapplying an inherited DACL can cause Windows to recompute its entries.
// Only reuse it if the access list and inheritance flags already match.
func chatACL(name string) (*windows.SECURITY_DESCRIPTOR, error) {
	sd, err := windows.GetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return nil, err
	}
	if acl, _, err := sd.DACL(); err != nil || acl == nil || sd.String() == "" {
		return nil, errChatPath
	}
	return sd, nil
}

func matchesChatACL(name string, expected *windows.SECURITY_DESCRIPTOR) bool {
	actual, err := chatACL(name)
	return err == nil && actual.String() == expected.String()
}

func prepareChatTemp(src, dst string, existing bool) error {
	if existing {
		if sd, err := chatACL(src); err == nil && matchesChatACL(dst, sd) {
			return nil
		}
	}
	return restrictKey(dst)
}

// Recheck just before publication. Preserve custom access lists as well
// as inherited permissions. A mismatch must leave the original in place.
func preserveChatPermissions(src, dst string, _ os.FileMode) error {
	sd, err := chatACL(src)
	if err != nil {
		return err
	}
	if matchesChatACL(dst, sd) {
		return nil
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	flags := windows.SECURITY_INFORMATION(windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
	if control&windows.SE_DACL_PROTECTED != 0 {
		flags = windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	if err = windows.SetNamedSecurityInfo(dst, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|flags, nil, nil, dacl, nil); err != nil {
		return err
	}
	if !matchesChatACL(dst, sd) {
		return errChatPath
	}
	return nil
}
