package core

import (
	"sync/atomic"

	"github.com/metacubex/mihomo/log"
)

// problemSink receives failures the core cannot return to its caller.
//
// Removal happens after the core has shut down, so its error has nowhere to go:
// Stop has already succeeded from the app's point of view. println went to stderr,
// which a GUI process started from Explorer usually does not have, so the reason a
// device survived was invisible. The app installs a sink that writes core.log.
var problemSink atomic.Value // func(string)

// SetProblemSink installs the log destination. Passing nil disables reporting.
func SetProblemSink(fn func(string)) { problemSink.Store(fn) }

// reportCoreProblem forwards to the installed sink, and to the mihomo logger as a
// fallback so the message is never lost entirely.
func reportCoreProblem(msg string) {
	if fn, ok := problemSink.Load().(func(string)); ok && fn != nil {
		fn(msg)
		return
	}
	log.Warnln("%s", msg)
}
