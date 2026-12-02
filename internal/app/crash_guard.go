package app

import (
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
)

// catchFatalSignals writes a stack trace when the process dies from a signal
// the runtime can start a goroutine for.
//
// This is not a substitute for fixing a crash: it exists because a GUI process
// that disappears with no window, no log line and no panic entry is
// undiagnosable. SIGSEGV/SIGABRT from the native renderer land here (Go turns
// them into a fatal signal), and the trace at least names the goroutine that
// was building the frame.
func (a *App) catchFatalSignals() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGSEGV, syscall.SIGABRT, syscall.SIGBUS, syscall.SIGILL, syscall.SIGFPE)
	go func() {
		sig := <-ch
		if a.dataDir != "" {
			writeStack(a.dataDir, "crash-"+sig.String(), debug.Stack())
		}
		// Let the runtime's default handler run: it still produces the crash
		// dump Windows tools can read.
		signal.Reset(sig)
		reraises(sig)
	}()
}

// writeStack appends a labelled stack to logs/stack.log.
func writeStack(dir, label string, stack []byte) {
	path := dir + string(os.PathSeparator) + "logs" + string(os.PathSeparator) + "stack.log"
	_ = os.MkdirAll(dir+string(os.PathSeparator)+"logs", 0o700)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString("==== " + label + " ====\n")
	_, _ = f.Write(stack)
	_, _ = f.WriteString("\n")
}
