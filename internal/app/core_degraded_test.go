package app

import (
	"errors"
	"testing"
)

// Three dead streams in a row mean the core is not serving anything any more.
// The phase must say so, because the UI and the tray show "运行中" from it.
func TestBrokenStreamsDegradeTheCore(t *testing.T) {
	a := newTestApp(t)
	a.mu.Lock()
	a.phase = coreRunning
	a.busy = true
	a.mu.Unlock()
	a.state.SetStarted(true)

	a.markCoreStreamBroken("流量流", errors.New("eof"))
	if a.coreDegraded() {
		t.Fatal("one broken stream must not degrade the core")
	}
	a.markCoreStreamBroken("连接流", errors.New("eof"))
	if a.coreDegraded() {
		t.Fatal("two broken streams must not degrade the core")
	}
	a.markCoreStreamBroken("日志流", errors.New("eof"))
	if !a.coreDegraded() {
		t.Fatal("all three streams gone: the core must be degraded")
	}
	if a.state.View().Started {
		t.Fatal("degraded core still reports Started")
	}
	if a.busy {
		t.Fatal("degraded core left the UI busy")
	}
	if a.errMsg == "" || a.status == "" {
		t.Fatal("degraded state must explain itself in the UI")
	}
}

// A stream failing after the user stopped the core is not a degradation.
func TestBrokenStreamIgnoresStoppedCore(t *testing.T) {
	a := newTestApp(t)
	a.mu.Lock()
	a.phase = coreStopping
	a.mu.Unlock()
	a.markCoreStreamBroken("流量流", errors.New("eof"))
	if a.coreDegraded() {
		t.Fatal("a stream ending during shutdown must not degrade")
	}
	if a.coreStatusPhase() != coreStopping {
		t.Fatal("phase changed during shutdown")
	}
}

// TUN is only "on" when it can actually work: the preference alone is a lie on
// a non-elevated process, and the UI/tray now bind to this.
func TestTunActiveRequiresWantedAndElevated(t *testing.T) {
	a := newTestApp(t)
	a.tunEnable = false
	if a.tunActive() {
		t.Fatal("TUN active without the preference")
	}
	a.tunEnable = true
	// State the elevation answer instead of assuming the test process is not
	// elevated: GitHub's Windows runner is, and the test then failed there
	// while passing on a developer machine launched without UAC.
	oldElevated := isElevated
	isElevated = func() bool { return false }
	t.Cleanup(func() { isElevated = oldElevated })
	if a.tunActive() {
		t.Fatal("TUN active on a non-elevated process")
	}
}
