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
