package app

import (
	"testing"
	"time"
)

// A shutdown that never reports back must not strand the state machine.
//
// stopCoreAndWait used to return silently on timeout and restartCoreNow went on
// to call startCore, which ignores a coreStopping phase. The app then sat on
// "正在停止内核…" forever with every start/stop action swallowed.
//
// The phase is forced here instead of running a real host: the failure mode is
// the state machine, and a real 8s shutdown would make the test slow and
// dependent on mihomo.
func TestStopCoreAndWaitRecoversFromWedgedShutdown(t *testing.T) {
	prevWait := coreStopWait
	coreStopWait = 120 * time.Millisecond
	t.Cleanup(func() { coreStopWait = prevWait })

	a := newTestApp(t)
	a.mu.Lock()
	a.phase = coreStopping
	a.busy = true
	a.mu.Unlock()

	// stopCoreAsync turns coreStopping into a no-op, so this call sees the same
	// wedged phase the real code would face.
	start := time.Now()
	err := a.stopCoreAndWait()
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("stopCoreAndWait returned nil after a shutdown that never completed")
	}
	phase, status := a.coreStatus()
	if phase != coreStopped {
		t.Fatalf("phase = %v, want coreStopped after timeout recovery", phase)
	}
	if status == "" {
		t.Fatal("status was not updated to explain the timeout")
	}
	if a.busy {
		t.Fatal("busy stayed true; every start/stop action would be ignored")
	}
	// The bound is coreStopTimeout+2s (10s); allow scheduling slack.
	if elapsed > 20*time.Second {
		t.Fatalf("took %v, want the bounded wait", elapsed)
	}
}
