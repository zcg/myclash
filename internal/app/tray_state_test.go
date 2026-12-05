package app

import "testing"

// When the system proxy is changed outside the app (another client, the Windows
// settings page, a policy), the tray must follow the registry instead of showing
// a stale checkbox.
func TestReconcileSystemProxyAdoptsExternalChange(t *testing.T) {
	a := newTestApp(t)
	a.sysproxy = &fakeSysProxy{enabled: false}
	// The app believed the proxy was on; the system says off. That is exactly
	// the stale state the tray used to show.
	a.mu.Lock()
	a.systemProxy = true
	a.mu.Unlock()
	a.reconcileSystemProxy()
	a.mu.Lock()
	got := a.systemProxy
	a.mu.Unlock()
	if got {
		t.Fatal("tray still claims the system proxy is on after it was turned off outside the app")
	}
}
