package sysui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func browsers() []string {
	var result []string
	for _, root := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		if dir := os.Getenv(root); dir != "" {
			result = append(result, filepath.Join(dir, "Microsoft", "Edge", "Application", "msedge.exe"), filepath.Join(dir, "Google", "Chrome", "Application", "chrome.exe"))
		}
	}
	return result
}

func open(path string) error {
	return start(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"), path)
}

func ConfirmRestart() bool {
	const msg = "请先保存工作。确认后会请求 Orca 正常退出，再重新打开。\n\n如果窗口已关闭，但本次 Orca 的后台进程仍未退出，安装器会结束这些进程。未保存的工作可能丢失。"
	answer, _ := windows.MessageBox(0, wide(msg), wide("确认重启 Orca？"), windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	const idYes = 6
	return answer == idYes
}

func ShowError(msg string) {
	windows.MessageBox(0, wide(msg), wide("OrcaBox"), windows.MB_ICONERROR|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
}

func wide(text string) *uint16 {
	p, _ := windows.UTF16PtrFromString(strings.ReplaceAll(text, "\x00", ""))
	return p
}

const (
	hrCanceled         = 0x800704c7 // HRESULT_FROM_WIN32(ERROR_CANCELLED)
	fosNoChangeDir     = 0x8
	fosPickFolders     = 0x20
	fosForceFileSystem = 0x40
	fosPathMustExist   = 0x800
	fosFileMustExist   = 0x1000
	fosDontAddToRecent = 0x02000000
	sigdnFileSysPath   = 0x80058000
)

var (
	coCreateInstance  = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	fileOpenClass     = windows.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	fileOpenInterface = windows.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
)

// The prefix of IFileOpenDialog's COM vtable, through IFileDialog::Close.
// All COM calls, including cancellation, run on the same apartment thread.
type fileDialog struct {
	vt *struct {
		queryInterface, addRef, release, show                                               uintptr
		setFileTypes, setFileTypeIndex, getFileTypeIndex, advise, unadvise                  uintptr
		setOptions, getOptions, setDefaultFolder, setFolder, getFolder, getCurrentSelection uintptr
		setFileName, getFileName, setTitle, setOKButtonLabel, setFileNameLabel              uintptr
		getResult, addPlace, setDefaultExtension, close                                     uintptr
	}
}

type shellItem struct {
	vt *struct{ queryInterface, addRef, release, bindToHandler, getParent, getDisplayName uintptr }
}

func checkHR(hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("Windows 文件选择器错误 0x%08x", uint32(hr))
	}
	return nil
}

func newFileDialog() (*fileDialog, error) {
	var d *fileDialog
	hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&fileOpenClass)), 0, 1, uintptr(unsafe.Pointer(&fileOpenInterface)), uintptr(unsafe.Pointer(&d)))
	return d, checkHR(hr)
}

func (d *fileDialog) configure(folder bool) error {
	self := uintptr(unsafe.Pointer(d))
	var options uint32
	hr, _, _ := syscall.SyscallN(d.vt.getOptions, self, uintptr(unsafe.Pointer(&options)))
	if err := checkHR(hr); err != nil {
		return err
	}
	options |= fosNoChangeDir | fosForceFileSystem | fosPathMustExist | fosDontAddToRecent
	title := "OrcaBox · 选择离线包"
	if folder {
		options |= fosPickFolders
		title = "OrcaBox · 选择文件夹"
	} else {
		options |= fosFileMustExist
		filter := struct{ name, spec *uint16 }{wide("OrcaBox 离线包 (*.zip)"), wide("*.zip")}
		hr, _, _ = syscall.SyscallN(d.vt.setFileTypes, self, 1, uintptr(unsafe.Pointer(&filter)))
		if err := checkHR(hr); err != nil {
			return err
		}
	}
	hr, _, _ = syscall.SyscallN(d.vt.setOptions, self, uintptr(options))
	if err := checkHR(hr); err != nil {
		return err
	}
	hr, _, _ = syscall.SyscallN(d.vt.setTitle, self, uintptr(unsafe.Pointer(wide(title))))
	return checkHR(hr)
}

func (d *fileDialog) result() ([]byte, error) {
	var item *shellItem
	hr, _, _ := syscall.SyscallN(d.vt.getResult, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&item)))
	if err := checkHR(hr); err != nil {
		return nil, err
	}
	defer syscall.SyscallN(item.vt.release, uintptr(unsafe.Pointer(item)))
	// IShellItem allocates the complete UTF-16 path, without a MAX_PATH buffer.
	var path *uint16
	hr, _, _ = syscall.SyscallN(item.vt.getDisplayName, uintptr(unsafe.Pointer(item)), sigdnFileSysPath, uintptr(unsafe.Pointer(&path)))
	if err := checkHR(hr); err != nil {
		return nil, err
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(path))
	return []byte(windows.UTF16PtrToString(path)), nil
}

func dialog(ctx context.Context, folder bool) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	if err != nil && err != syscall.Errno(1) {
		return nil, err
	} // S_FALSE also requires CoUninitialize.
	defer windows.CoUninitialize()
	d, err := newFileDialog()
	if err != nil {
		return nil, err
	}
	defer syscall.SyscallN(d.vt.release, uintptr(unsafe.Pointer(d)))
	if err = d.configure(folder); err != nil {
		return nil, err
	}
	return d.show(ctx)
}
