package app

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// exitSupervisor.once and forceQuit are process-wide. A test that uses the
// supervisor must own both for its whole duration, including every goroutine the
// supervisor starts; a leftover watchdog firing after the recorder was restored
// would call the real ExitProcess and kill the test binary.
var exitSupervisorTestMu sync.Mutex

// withTestSupervisor runs fn with a fresh supervisor and a recorder in place of
// the process-ending call, then restores both. Every test below uses a short
// budget and waits for its own watchdog to fire before returning, so no watchdog
// outlives the recorder.
func withTestSupervisor(t *testing.T, fn func(a *App, forceQuitCalls *atomic.Int32)) {
	t.Helper()
	exitSupervisorTestMu.Lock()
	defer exitSupervisorTestMu.Unlock()

	calls := &atomic.Int32{}
	prevQuit, prevOnce := forceQuit, exitSupervisor.once
	forceQuit = func() { calls.Add(1) }
	exitSupervisor.once = sync.Once{}
	defer func() {
		forceQuit = prevQuit
		exitSupervisor.once = prevOnce
	}()
	a := newTestApp(t)
	fn(a, calls)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// The watchdog must be armed before the graceful path runs, and must fire even
// when the graceful path never returns. That ordering is the whole fix: a stuck
// MyGo quit used to leave the process in Task Manager forever.
func TestSupervisedQuitArmsWatchdogFirst(t *testing.T) {
	withTestSupervisor(t, func(a *App, forceQuitCalls *atomic.Int32) {
		var gracefulStarted atomic.Bool
		blocked := make(chan struct{})
		defer close(blocked)

		a.beginSupervisedQuit(func() {
			gracefulStarted.Store(true)
			<-blocked // simulate a native loop that never returns
		}, 40*time.Millisecond)

		// beginSupervisedQuit must not run the graceful path on the caller's
		// goroutine; wait for it to start rather than assuming it already has.
		waitFor(t, "graceful path to start", gracefulStarted.Load)
		if !a.forceQuit.Load() {
			t.Fatal("forceQuit not set")
		}
		// The graceful path is blocked, so only the watchdog can end the process.
		waitFor(t, "watchdog to fire", func() bool { return forceQuitCalls.Load() > 0 })
		// Let the cleanup goroutine (budget/2) finish before the recorder goes.
		time.Sleep(60 * time.Millisecond)
	})
}

// The watchdog is a backstop that fires after its budget, and the recorder —
// never the real ExitProcess — is what runs.
func TestSupervisedQuitWatchdogFiresAfterBudget(t *testing.T) {
	withTestSupervisor(t, func(a *App, forceQuitCalls *atomic.Int32) {
		done := make(chan struct{})
		a.beginSupervisedQuit(func() { close(done) }, 40*time.Millisecond)
		waitFor(t, "graceful path", func() bool {
			select {
			case <-done:
				return true
			default:
				return false
			}
		})
		waitFor(t, "exactly one watchdog call", func() bool { return forceQuitCalls.Load() == 1 })
		time.Sleep(60 * time.Millisecond)
		if n := forceQuitCalls.Load(); n != 1 {
			t.Fatalf("watchdog fired %d time(s), want exactly 1", n)
		}
	})
}

// Quitting twice must not panic or start a second supervisor.
func TestSupervisedQuitIsOnce(t *testing.T) {
	withTestSupervisor(t, func(a *App, forceQuitCalls *atomic.Int32) {
		var calls atomic.Int32
		for i := 0; i < 3; i++ {
			a.beginSupervisedQuit(func() { calls.Add(1) }, 40*time.Millisecond)
		}
		waitFor(t, "graceful path to run once", func() bool { return calls.Load() == 1 })
		// Drain this test's watchdog while the recorder is still installed.
		waitFor(t, "watchdog to fire", func() bool { return forceQuitCalls.Load() > 0 })
		time.Sleep(60 * time.Millisecond)
		if got := calls.Load(); got != 1 {
			t.Fatalf("graceful path ran %d times, want 1", got)
		}
	})
}
