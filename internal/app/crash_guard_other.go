//go:build !windows

package app

import (
	"os"
	"syscall"
)

func reraises(sig os.Signal) {
	s, ok := sig.(syscall.Signal)
	if !ok {
		return
	}
	_ = syscall.Kill(os.Getpid(), s)
}
