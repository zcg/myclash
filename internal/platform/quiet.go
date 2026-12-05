package platform

import "sync/atomic"

// Quiet disables the platform side effects that make tests indistinguishable
// from a real user session: UAC/shell prompts, message boxes, external process
// spawns (PowerShell, pnputil, CheckNetIsolation) and system proxy writes.
//
// The app's tests exercise real startup and quit paths. Without this a `go test`
// run pops dialogs, triggers antivirus prompts and can change the machine's
// network settings - which is exactly what happened. Tests install Quiet from
// TestMain and restore it afterwards.
var quiet atomic.Bool

// SetQuiet switches the side effects on (false) or off (true) and returns the
// previous value so callers can defer a restore.
func SetQuiet(v bool) bool { return quiet.Swap(v) }

// isQuiet reports whether side effects are suppressed.
func isQuiet() bool { return quiet.Load() }
