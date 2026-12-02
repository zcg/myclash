//go:build linux

package platform

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func IsElevated() bool { return os.Geteuid() == 0 }

// RelaunchElevated uses pkexec (the desktop's policy agent) to start a root
// copy once this process has exited. The old process is never killed: the
// helper waits for its PID to disappear, so the elevated copy starts from a
// clean state and does not race the single-instance lock.
func RelaunchElevated() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	script := fmt.Sprintf("while kill -0 %d 2>/dev/null; do sleep 0.1; done; exec %s", os.Getpid(), shellQuote(exe))
	cmd := exec.Command("pkexec", "/bin/sh", "-c", script)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
