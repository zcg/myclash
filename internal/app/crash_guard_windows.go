//go:build windows

package app

import (
	"os"
	"syscall"
)

// reraises delivers sig to this process again so the runtime's own fatal
// handler runs and Windows records the crash. syscall.Kill does not exist on
// Windows, so this uses the process handle.
func reraises(sig os.Signal) {
	s, ok := sig.(syscall.Signal)
	if !ok {
		return
	}
	p, err := os.FindProcess(os.Getpid())
	if err != nil {
		return
	}
	_ = p.Signal(s)
}
