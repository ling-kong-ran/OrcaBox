package installer

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"orcabox/internal/schema"
)

var (
	shellExecuteEx    = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	errSetupCancelled = errors.New("已取消管理员授权，未启动 Orca 安装程序。可以重新开始安装。")
)

// Keep the UI, credential store and user configuration in the original
// account. Only an all-users update or a UAC-required CreateProcess failure
// can request elevation, and only for the authenticated Orca installer.
func launchSetup(machine, elevated bool, ordinary, request func() error) error {
	if !machine || elevated {
		err := ordinary()
		if !errors.Is(err, windows.ERROR_ELEVATION_REQUIRED) {
			return err
		}
		if elevated {
			return errSetupFailed
		}
	}
	return request()
}

type shellExecuteInfo struct {
	size, mask                        uint32
	window                            windows.Handle
	verb, file, parameters, directory *uint16
	show                              int32
	instance                          windows.Handle
	idList                            uintptr
	class                             *uint16
	classKey                          windows.Handle
	hotKey                            uint32
	icon, process                     windows.Handle
}

// ShellExecuteExW, not a shell command. There is no key, model ID, command
// interpreter or user-supplied argument in the elevation request.
func shellRunAs(exe, args string) (windows.Handle, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil && err != syscall.Errno(1) {
		return 0, err
	}
	defer windows.CoUninitialize()
	const noCloseProcess, noAsync, noUI = 0x40, 0x100, 0x400
	info := shellExecuteInfo{mask: noCloseProcess | noAsync | noUI, show: windows.SW_HIDE}
	info.size = uint32(unsafe.Sizeof(info))
	info.verb, _ = windows.UTF16PtrFromString("runas")
	var err error
	if info.file, err = windows.UTF16PtrFromString(exe); err != nil {
		return 0, err
	}
	if info.parameters, err = windows.UTF16PtrFromString(args); err != nil {
		return 0, err
	}
	info.directory, _ = windows.UTF16PtrFromString(filepath.Dir(exe))
	ok, _, callErr := shellExecuteEx.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0, callErr
	}
	if info.process == 0 {
		return 0, errSetupFailed
	}
	return info.process, nil
}

func runElevatedSetup(setup, dest, command string, percent int, progress schema.Progress, start func(string, string) (windows.Handle, error)) error {
	params, ok := strings.CutPrefix(command, syscall.EscapeArg(setup)+" ")
	if !ok || !filepath.IsAbs(setup) || !filepath.IsAbs(dest) || filepath.Clean(dest) != dest ||
		filepath.Dir(dest) == dest || strings.ContainsAny(dest, "\"\x00\r\n") ||
		(params != "/S /D="+dest && params != "--updated /S /allusers /D="+dest && params != "--updated /S /currentuser /D="+dest) {
		return errSetupFailed
	}
	var guard deployment
	defer guard.releaseSetup()
	if err := guard.pinSetup(setup, schema.Payload{}, func() error {
		if err := verifyOrcaFile(setup, setupDescription, ""); err != nil {
			return fmt.Errorf("Orca 安装程序%w", err)
		}
		p, err := windows.UTF16PtrFromString(setup)
		if err != nil || !offlineOrcaTrust(p, orcaRoots) {
			return errors.New("无法核实 Orca 安装程序的发布者，未申请管理员权限")
		}
		return nil
	}); err != nil {
		return err
	}
	progress = reporter(progress)
	progress(percent, "正在请求管理员权限", "请在 Windows 授权窗口中确认更新 Orca")
	handle, err := start(setup, params)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return errSetupCancelled
	}
	if err != nil || handle == 0 {
		return errors.New("Windows 未能以管理员权限启动 Orca 安装程序，请检查系统权限")
	}
	defer windows.CloseHandle(handle)
	for {
		progress(percent, "正在安装 Orca", "")
		event, err := windows.WaitForSingleObject(handle, 6000)
		if err != nil {
			return errSetupFailed
		}
		if event == uint32(windows.WAIT_TIMEOUT) {
			continue
		}
		var code uint32
		if event != windows.WAIT_OBJECT_0 || windows.GetExitCodeProcess(handle, &code) != nil || code != 0 {
			return errSetupFailed
		}
		return nil
	}
}
