package app

import (
	"testing"

	"myclash/internal/core"
	"myclash/internal/settings"
)

// One failed sweep during startup must not leave a permanent banner: the
// message is only published after two consecutive misses, and the next
// successful probe clears it.
func TestFailoverWarningClearsAfterSuccess(t *testing.T) {
	a := newTestApp(t)
	a.failoverMisses = 3
	a.errMsg = failoverNoNodeMsg
	if !a.noteFailoverSuccess() {
		t.Fatal("success did not report the banner as cleared")
	}
	if a.errMsg != "" {
		t.Fatalf("banner survived a successful probe: %q", a.errMsg)
	}
	if a.failoverMisses != 0 {
		t.Fatalf("miss counter = %d, want 0", a.failoverMisses)
	}
}

func TestFailoverWarningNeedsTwoMisses(t *testing.T) {
	a := newTestApp(t)
	if a.noteFailoverFailure() {
		t.Fatal("published the banner after a single miss")
	}
	if a.errMsg != "" {
		t.Fatalf("errMsg changed after one miss: %q", a.errMsg)
	}
	if !a.noteFailoverFailure() {
		t.Fatal("did not publish the banner after two misses")
	}
	if a.errMsg != failoverNoNodeMsg {
		t.Fatalf("errMsg = %q", a.errMsg)
	}
}

func TestFailoverWarningKeepsMoreSpecificError(t *testing.T) {
	a := newTestApp(t)
	const other = "TUN 未生效：网卡没有创建"
	a.errMsg = other
	a.noteFailoverFailure()
	a.noteFailoverFailure()
	if a.errMsg != other {
		t.Fatalf("node warning replaced a specific error: %q", a.errMsg)
	}
}

// In direct mode nodes are irrelevant: a health sweep must not probe them and
// must clear any node warning left from an earlier mode.
func TestFailoverIsSkippedInDirectMode(t *testing.T) {
	a := newTestApp(t)
	a.client = core.NewClient(core.Endpoint{Addr: "127.0.0.1:1", Secret: "x"})
	a.phase = coreRunning
	a.errMsg = failoverNoNodeMsg
	_ = a.settings.Update(func(s *settings.Settings) { s.Core.Mode = "direct" })
	a.failoverOnce("test")
	if a.errMsg != "" {
		t.Fatalf("direct mode kept a node warning: %q", a.errMsg)
	}
}
