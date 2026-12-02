package app

import "myclash/internal/core"

// coreEntry builds the log entry shape the core log file uses, so app messages
// and mihomo messages share one timeline in logs/core.log.
func coreEntry(kind, msg string) core.LogEntry {
	return core.LogEntry{Type: kind, Payload: msg}
}
