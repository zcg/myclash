package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const (
	// A visible window that has not built a frame for this long is hung, not
	// slow: every MyGo repaint runs the view in the pre-1.0 model.
	uiHangThreshold = 8 * time.Second
	// One dump per freeze is enough; a permanent deadlock must not fill the
	// disk with the same 100 goroutine stacks.
	uiHangDumpEvery = 60 * time.Second
)

// watchUIHang writes every goroutine stack to logs/hang.log when the view
// stops being built. A deadlocked GUI process leaves no crash and no ordinary
// log line; this file is the only evidence in a bug report.
//
// It is diagnostic only: it never restarts or kills the app. It deliberately
// avoids every Window method (they marshal to the main thread, which is exactly
// the thread that may be stuck).
func (a *App) watchUIHang() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var lastDump time.Time
	for {
		select {
		case <-a.ctx.Done():
			return
		case now := <-ticker.C:
			if a.uiHidden.Load() || a.uiMinimized.Load() || a.quitting.Load() {
				continue
			}
			beat := a.uiBeat.Load()
			if beat == 0 {
				continue
			}
			hung := now.Sub(time.Unix(0, beat))
			if hung < uiHangThreshold || now.Sub(lastDump) < uiHangDumpEvery {
				continue
			}
			lastDump = now
			a.dumpGoroutines(hung)
		}
	}
}

func (a *App) dumpGoroutines(hung time.Duration) {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		if len(buf) >= 64<<20 {
			break
		}
		buf = make([]byte, len(buf)*2)
	}
	dir := filepath.Join(a.dataDir, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "hang.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "==== %s UI did not paint for %s ====\n%s\n",
		time.Now().Format(time.RFC3339), hung.Round(time.Second), buf)
}
