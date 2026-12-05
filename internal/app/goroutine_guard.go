package app

// 44 goroutines start from this package and only ready() had a recover. A panic
// in a stream callback (parsing a log line, formatting a connection, a nil map
// after a restart) therefore killed the whole GUI process while the system proxy
// may still have pointed at it. These helpers give background work an explicit
// panic boundary: the panic is logged with a stack, the app keeps running, and
// the error surfaces in the UI instead of vanishing with the process.

import (
	"runtime/debug"

	"myclash/internal/core"
)

// goSafe starts fn on its own goroutine with a panic boundary.
func (a *App) goSafe(name string, fn func()) {
	go func() {
		defer a.recoverBackground(name)
		fn()
	}()
}

// recoverBackground logs a background panic instead of letting it terminate the
// process. It is used with defer.
func (a *App) recoverBackground(name string) {
	r := recover()
	if r == nil {
		return
	}
	a.writeCrash(name, r, debug.Stack())
	a.setError(newBackgroundPanic(name, r))
}

// guardStream wraps one long-lived stream goroutine.
func (a *App) guardStream(name string, fn func()) {
	defer a.recoverBackground(name)
	fn()
}

// newBackgroundPanic builds the user-visible message without importing fmt in
// every call site.
func newBackgroundPanic(name string, r any) error {
	return &backgroundPanic{name: name, value: r}
}

type backgroundPanic struct {
	name  string
	value any
}

func (e *backgroundPanic) Error() string {
	return e.name + " 后台任务异常（已记录日志）: " + toText(e.value)
}

func toText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if err, ok := v.(error); ok {
		return err.Error()
	}
	return "panic"
}

// writeCrash records a recovered background panic next to the other crash logs,
// so a failed stream leaves evidence even though the process survives.
func (a *App) writeCrash(name string, r any, stack []byte) {
	if a.dataDir == "" {
		return
	}
	msg := "background panic in " + name + ": " + toText(r) + "\n\n" + string(stack)
	a.writeLogFile(coreLogEntry("error", "后台任务 panic（"+name+"）: "+toText(r)))
	writeStack(a.dataDir, "background-"+name, []byte(msg))
}

func coreLogEntry(kind, payload string) core.LogEntry { return coreEntry(kind, payload) }
