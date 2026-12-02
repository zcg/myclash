package app

import (
	"os"
	"path/filepath"
	"time"
)

// traceStartup appends a single line to logs/startup.log. It exists because a
// GUI process that dies before the event loop leaves nothing behind: no window,
// no log line, no exit code. With this, "点了没反应/闪退" is at least traceable.
func traceStartup(dir, stage string) {
	if dir == "" {
		return
	}
	path := filepath.Join(dir, "logs", "startup.log")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(time.Now().Format(time.RFC3339) + " " + stage + "\n")
}
