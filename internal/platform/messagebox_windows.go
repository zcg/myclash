//go:build windows

package platform

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	procMessageBoxW = user32.NewProc("MessageBoxW")
)

const (
	mbOK              = 0x00000000
	mbYesNo           = 0x00000004
	mbIconWarning     = 0x00000030
	mbIconInformation = 0x00000040
	mbSetForeground   = 0x00010000
	idYes             = 6
)

// MessageBox asks the user a question with the system's own dialog. It is used
// only before the app's event loop exists (for example when a previous instance
// holds the single-instance lock), where mygo.Dialog is not available yet.
func MessageBox(title, text string) bool {
	if isQuiet() {
		return false
	}
	t, _ := windows.UTF16PtrFromString(title)
	b, _ := windows.UTF16PtrFromString(text)
	r, _, _ := procMessageBoxW.Call(0,
		uintptr(unsafe.Pointer(b)),
		uintptr(unsafe.Pointer(t)),
		uintptr(mbYesNo|mbIconWarning|mbSetForeground))
	return int(r) == idYes
}

// InfoBox shows a one-button message; used for startup failures.
func InfoBox(title, text string) {
	if isQuiet() {
		return
	}
	t, _ := windows.UTF16PtrFromString(title)
	b, _ := windows.UTF16PtrFromString(text)
	_, _, _ = procMessageBoxW.Call(0,
		uintptr(unsafe.Pointer(b)),
		uintptr(unsafe.Pointer(t)),
		uintptr(mbOK|mbIconWarning|mbSetForeground))
}
