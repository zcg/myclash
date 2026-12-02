//go:build darwin

package platform

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func IsElevated() bool { return os.Geteuid() == 0 }

// RelaunchElevated asks macOS for administrator rights and starts this
// executable as root once the current process has exited. If the user cancels
// the authorization sheet, nothing is killed: the caller keeps running and can
// report that TUN needs authorization.
func RelaunchElevated() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	pid := os.Getpid()
	script := fmt.Sprintf(
		"while kill -0 %d 2>/dev/null; do sleep 0.1; done; nohup %s >/dev/null 2>&1 &",
		pid, shellQuote(exe))
	cmd := exec.Command("osascript", "-e", fmt.Sprintf("do shell script %s with administrator privileges", appleString(script)))
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func appleString(s string) string {
	return strconv.Quote(s)
}
