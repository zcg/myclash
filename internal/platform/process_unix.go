//go:build darwin || linux

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// processExePath returns the real executable path of pid. /proc/pid/exe is a
// kernel-provided symlink on Linux; on macOS lsof reports the same path.
func processExePath(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	if path, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe"); err == nil {
		return path, true
	}
	out, err := exec.Command("lsof", "-p", strconv.Itoa(pid), "-Fn").Output()
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "n/") {
			return strings.TrimPrefix(line, "n"), true
		}
	}
	return "", false
}

// IsProcessAlive reports whether pid is a running process we may signal.
func IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc.Signal(syscall.Signal(0)) == nil
}

// IsProcessOfThisExecutable reports whether pid runs this exact executable
// file, verified by the kernel-reported path.
func IsProcessOfThisExecutable(pid int) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	if p, err := filepath.EvalSymlinks(self); err == nil {
		self = p
	}
	path, ok := processExePath(pid)
	if !ok || path == "" {
		return false
	}
	if p, err := filepath.EvalSymlinks(path); err == nil {
		path = p
	}
	return filepath.Clean(path) == filepath.Clean(self)
}

// ForceKillPID terminates pid. It is called only after the user confirmed
// ending an unresponsive instance.
func ForceKillPID(pid int) {
	if pid <= 0 || pid == os.Getpid() {
		return
	}
	if proc, err := os.FindProcess(pid); err == nil {
		_ = proc.Signal(syscall.SIGKILL)
	}
}

// ForceQuit terminates this process immediately.
func ForceQuit() { os.Exit(0) }
