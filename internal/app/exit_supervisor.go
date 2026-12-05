package app

import (
	"os"
	"sync"
	"time"

	"myclash/internal/platform"
)

// Quitting must never leave a process behind.
//
// The failure that motivated this file: right-clicking the tray icon and
// choosing "退出" removed the icon and the window, but myclash.exe stayed in
// Task Manager forever — no window, no tray, no way to reach it except
// "结束进程". That is the worst possible state for a proxy client: it can keep
// the mixed port bound and the system proxy pointed at itself while the user
// cannot see it.
//
// The cause is that MyGo's quit sequence runs on the native event loop: it
// closes windows, then stops the loop, then unwinds. If any step stalls (a
// window listener, a backend call), the loop never returns and the process
// lives on. Nothing in that path may be trusted to always finish.
//
// So quitting is supervised from an independent goroutine using only OS
// primitives, which cannot be blocked by a wedged Go scheduler or event loop:
//
//  1. mark the process as quitting,
//  2. ask MyGo for a graceful quit (best effort, bounded),
//  3. TerminateProcess ourselves if it has not happened.
//
// The watchdog is armed *before* the graceful request, so a hang inside that
// request cannot disarm it.

var exitSupervisor struct {
	once sync.Once
}

// forceQuit ends the process. It is a variable so tests can install a recorder
// instead of really terminating the test binary: a test that calls the real one
// kills the whole suite and makes `go test` report "ok" for the tests that never
// ran. That is how every test after this file silently stopped executing.
//
// The fallback os.Exit lives here too, not next to the call site: otherwise a
// recorded ForceQuit would fall straight through into a real exit.
var forceQuit = func() {
	platform.ForceQuit()
	os.Exit(0)
}

// beginSupervisedQuit starts the quit sequence and guarantees the process ends.
//
// graceful is the best-effort path (MyGo's quit). It may block; it runs on its
// own goroutine so the watchdog is already counting.
func (a *App) beginSupervisedQuit(graceful func(), budget time.Duration) {
	a.forceQuit.Store(true)
	exitSupervisor.once.Do(func() {
		go func() {
			// Let cleanup run, but never let it decide whether we exit.
			cleaned := make(chan struct{})
			go func() {
				defer close(cleaned)
				a.cleanupTunAdapter("退出")
				a.disableSystemProxyQuietly("退出，已恢复系统代理")
			}()
			select {
			case <-cleaned:
			case <-time.After(budget / 2):
				a.writeLogFile(coreEntry("warning", "退出清理超时，继续结束进程"))
			}
		}()

		go func() {
			time.Sleep(budget)
			// Still here: the graceful path did not finish. Stop the process
			// with the OS, which cannot be blocked by a stuck event loop.
			a.writeLogFile(coreEntry("warning", "退出超时，强制结束进程"))
			forceQuit()
		}()

		// Run the graceful path on its own goroutine: MyGo's Quit posts to the
		// main loop and can block when that loop is the thing that is stuck.
		// The supervisor must never share that fate.
		if graceful != nil {
			go graceful()
		}
	})
}

// quitBudget bounds the whole quit sequence. A normal quit finishes in well
// under a second; three seconds is enough for a slow core shutdown, and short
// enough that a stuck process does not sit in Task Manager while the user
// stares at it. Past this the supervisor ends the process itself.
const quitBudget = 3 * time.Second
