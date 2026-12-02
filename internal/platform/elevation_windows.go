//go:build windows

package platform

import (
	"os"

	"golang.org/x/sys/windows"
)

// IsElevated reports whether this process runs with the administrator token.
//
// TUN needs it, and there is no second process to hold it: this app embeds the
// core in the GUI. So the answer decides whether TUN can work at all in the
// current run.
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// ForceQuit terminates this process immediately. It is the bounded last resort
// when a graceful quit cannot finish (a wedged native loop, a stuck UI thread).
//
// ExitProcess is used rather than TerminateProcess(CurrentProcess()): the
// latter can fail on the calling thread and return an error nobody checks,
// which is precisely how a "quit" leaves a process in Task Manager. ExitProcess
// does not return; os.Exit is a second net for the (impossible) case it does.
func ForceQuit() {
	if k32 := windows.NewLazySystemDLL("kernel32.dll"); k32.Load() == nil {
		proc := k32.NewProc("ExitProcess")
		if proc.Find() == nil {
			_, _, _ = proc.Call(0)
		}
	}
	_ = windows.TerminateProcess(windows.CurrentProcess(), 0)
	os.Exit(0)
}
