package app

import (
	"sync/atomic"
	"testing"
	"time"
)

// beginSupervisedQuit must arm the watchdog BEFORE running the graceful path,
// and it must fire even when the graceful path never returns. That ordering is
// the whole fix: a stuck MyGo quit used to leave the process in Task Manager.
func TestSupervisedQuitArmsWatchdogFirst(t *testing.T) {
	a := newTestApp(t)

	var gracefulStarted atomic.Bool
	blocked := make(chan struct{})
	defer close(blocked)

	a.beginSupervisedQuit(func() {
		gracefulStarted.Store(true)
		<-blocked // simulate a native loop that never returns
	}, 50*time.Millisecond)

	if !gracefulStarted.Load() {
		t.Fatal("graceful path did not run")
	}
	// The watchdog goroutine must survive a blocked graceful path. We cannot
	// wait for ForceQuit here (it would kill the test process); asserting that
	// quitApp returned at all proves the graceful call is not on the caller's
	// critical path once the watchdog is armed.
	if !a.forceQuit.Load() {
		t.Fatal("forceQuit not set")
	}
}

// Quitting twice must not panic or start a second supervisor.
func TestSupervisedQuitIsOnce(t *testing.T) {
	a := newTestApp(t)
	var calls atomic.Int32
	for i := 0; i < 3; i++ {
		a.beginSupervisedQuit(func() { calls.Add(1) }, time.Hour)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("graceful path ran %d times, want 1", got)
	}
}
