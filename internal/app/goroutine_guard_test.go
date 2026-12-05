package app

import (
	"strings"
	"testing"
	"time"
)

// A panic in a background stream must not kill the process: it is logged, the
// stream's error is surfaced, and the app keeps running.
func TestGoSafeRecoversBackgroundPanic(t *testing.T) {
	a := newTestApp(t)
	done := make(chan struct{})
	a.goSafe("测试流", func() {
		defer close(done)
		panic("boom")
	})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("background task did not run")
	}
	// recoverBackground runs after close(done), so wait for the error to land.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		msg := a.errMsg
		a.mu.Unlock()
		if strings.Contains(msg, "测试流") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("background panic was not reported")
}

// guardStream is the same boundary, used by functions that already run on their
// own goroutine.
func TestGuardStreamRecovers(t *testing.T) {
	a := newTestApp(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.guardStream("流", func() { panic("x") })
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("guardStream did not return")
	}
}
