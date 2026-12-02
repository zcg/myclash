//go:build windows

package platform

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32e             = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW_ = shell32e.NewProc("ShellExecuteExW")
)

type shellExecuteInfo struct {
	Size       uint32
	Mask       uint32
	Wnd        uintptr
	Verb       *uint16
	File       *uint16
	Parameters *uint16
	Directory  *uint16
	Show       int32
	Class      uintptr
	InstApp    uintptr
	IDList     uintptr
	ClassInvok uintptr
	HKeyClass  uintptr
	HotKey     uint32
	Icon       uintptr
	Process    windows.Handle
}

// shellExecuteRunAs starts exe with the administrator token. This is the
// documented Win32 way to request elevation; there is no need for a helper
// binary or a PowerShell wrapper.
func shellExecuteRunAs(exe, params, dir string) error {
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	var paramsPtr, dirPtr *uint16
	if params != "" {
		if paramsPtr, err = windows.UTF16PtrFromString(params); err != nil {
			return err
		}
	}
	if dir != "" {
		if dirPtr, err = windows.UTF16PtrFromString(dir); err != nil {
			return err
		}
	}
	info := shellExecuteInfo{
		Mask:       0x00000040, // SEE_MASK_NOCLOSEPROCESS
		Verb:       verb,
		File:       file,
		Parameters: paramsPtr,
		Directory:  dirPtr,
		Show:       1, // SW_SHOWNORMAL
	}
	info.Size = uint32(unsafe.Sizeof(info))
	r, _, callErr := procShellExecuteExW_.Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		if callErr != nil && !errors.Is(callErr, windows.ERROR_SUCCESS) {
			return callErr
		}
		return errors.New("请求管理员权限失败（可能被取消）")
	}
	if info.Process != 0 {
		_ = windows.CloseHandle(info.Process)
	}
	return nil
}

var _ = os.Getpid
var _ = strings.TrimSpace
var _ = syscall.Getpid

// quoteParams joins arguments for ShellExecute's lpParameters. The parameter
// string is plain command-line text, not PowerShell, so double quotes are the
// correct quoting.
func quoteParams(args []string) string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\"") {
			out = append(out, `"`+strings.ReplaceAll(a, `"`, `\"`)+`"`)
			continue
		}
		out = append(out, a)
	}
	return strings.Join(out, " ")
}

// StartElevated starts this executable with the administrator token through
// ShellExecuteEx("runas"). It returns only after Windows has created the child
// (or refused the request), so a refused UAC leaves the caller running.
//
// The child is an ordinary instance: it takes the same single-instance lock,
// which is why the caller must exit right after this succeeds.
func StartElevated(exe, wd string, args []string) error {
	return shellExecuteRunAs(exe, quoteParams(args), wd)
}
