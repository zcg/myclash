package app

import (
	"testing"
	"time"
)

// Turning TUN off must not block the UI thread.
//
// cleanupTunAdapter shells out to remove the adapter. When it ran directly from a
// click handler the window froze with "myclash.exe 未响应" for as long as the
// helper took (tens of seconds with leftover devices). The async wrapper must
// return immediately and finish the work on a worker.
func TestCleanupTunAdapterAsyncReturnsImmediately(t *testing.T) {
	a := newTestApp(t)
	start := time.Now()
	a.cleanupTunAdapterAsync("测试")
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("cleanupTunAdapterAsync blocked for %v", elapsed)
	}
	// Give the worker a moment to finish so it does not race the test teardown.
	time.Sleep(200 * time.Millisecond)
}

// Removing an adapter that is already gone must not report a failure.
//
// Two paths remove the device: Embedded.Stop does it when the core shuts down,
// and the app does it again when the user turns TUN off. Whichever runs second
// finds nothing, and that is success, not an error to log.
func TestCleanupIsIdempotent(t *testing.T) {
	a := newTestApp(t)
	a.tunDevice = "myclash-no-such-device"
	a.cleanupTunAdapter("测试")
	a.cleanupTunAdapter("测试")
	// No panic and no error state: the only observable effect of a missing
	// device is that nothing was recorded as a failure.
	a.mu.Lock()
	msg := a.errMsg
	a.mu.Unlock()
	if msg != "" {
		t.Fatalf("cleanup of a missing adapter set an error: %s", msg)
	}
}
