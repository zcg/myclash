//go:build windows

package platform

import (
	"os"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// processExePath returns the executable image path of pid, resolved from the
// OS process handle rather than a command line that can be forged.
func processExePath(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_PATH+1)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil || size == 0 {
		return "", false
	}
	return string(utf16.Decode(buf[:size])), true
}

// IsProcessAlive reports whether pid names a running process.
func IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}

// IsProcessOfThisExecutable reports whether pid runs this exact executable
// file. The image path comes from the kernel, so a different program named
// myclash.exe never matches and is never terminated.
func IsProcessOfThisExecutable(pid int) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	path, ok := processExePath(pid)
	if !ok || path == "" {
		return false
	}
	return strings.EqualFold(path, self)
}

// ForceKillPID terminates pid. It is called only after the user confirmed
// ending an unresponsive instance.
func ForceKillPID(pid int) {
	if pid <= 0 || pid == os.Getpid() {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	_ = windows.TerminateProcess(h, 1)
}
