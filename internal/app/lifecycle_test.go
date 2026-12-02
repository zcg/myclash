package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A launch that finds a running instance must hand over and exit, never start
// a second core. This is the regression test for "两个 myclash 抢 7890".
func TestContactInstanceAnswersAndShows(t *testing.T) {
	dir := t.TempDir()
	a := newTestApp(t)
	a.dataDir = dir
	if err := a.startInstanceServer(dir); err != nil {
		t.Fatal(err)
	}
	defer a.stopInstanceServer()

	reply, pid, err := contactInstance(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reply != instanceAnswered {
		t.Fatalf("reply = %v, want answered", reply)
	}
	if pid != os.Getpid() {
		t.Fatalf("pid = %d, want %d", pid, os.Getpid())
	}
}

// A stale instance.json (crashed launch) must be ignored instead of blocking
// every future launch forever.
func TestContactInstanceIgnoresStaleFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, instanceFile)
	if err := os.WriteFile(path, []byte(`{"pid":999999,"addr":"127.0.0.1:1","token":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	reply, _, err := contactInstance(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reply != instanceNone {
		t.Fatalf("reply = %v, want none for a dead pid", reply)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	reply, _, err = contactInstance(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reply != instanceNone {
		t.Fatalf("reply = %v, want none for a corrupt file", reply)
	}
}

// An instance that holds the port but never answers is reported as wedged, so
// the UI can ask the user before terminating anything.
func TestContactInstanceDetectsWedged(t *testing.T) {
	dir := t.TempDir()
	a := newTestApp(t)
	a.dataDir = dir
	if err := a.startInstanceServer(dir); err != nil {
		t.Fatal(err)
	}
	// Stop the server (closing its listener) but keep the file: the PID is
	// still alive, so the launch must not treat it as a clean exit.
	a.mu.Lock()
	s := a.instance
	a.instance = nil
	a.mu.Unlock()
	_ = s.ln.Close()

	reply, pid, err := contactInstance(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reply != instanceWedged {
		t.Fatalf("reply = %v, want wedged", reply)
	}
	if pid != os.Getpid() {
		t.Fatalf("pid = %d, want %d", pid, os.Getpid())
	}
	s.Close()
}

// beginShutdown must return promptly even when the core's shutdown blocks. The
// old OnBeforeQuit ran host.Stop on the UI thread, which is what produced a
// dead tray icon with no window.
func TestBeginShutdownDoesNotBlock(t *testing.T) {
	a := newTestApp(t)
	a.sysproxy = &fakeSysProxy{}
	a.proxyOwned = true
	a.systemProxy = true

	done := make(chan struct{})
	go func() {
		a.beginShutdown()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("beginShutdown blocked")
	}

	// OnWillQuit is the second half; it must restore the proxy and be safe to
	// call more than once.
	a.finishShutdown()
	a.finishShutdown()
	if a.systemProxy {
		t.Fatal("system proxy flag not cleared")
	}
}

// A restart requested twice must coalesce instead of starting two cores.
func TestRestartCoreCoalesces(t *testing.T) {
	a := newTestApp(t)
	if _, err := a.profiles.AddLocal("demo", []byte("proxies: []\nrules:\n  - MATCH,DIRECT\n")); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.restartPending = true
	a.mu.Unlock()
	// The guard returns immediately; no host is created and nothing blocks.
	a.restartCore()
	a.mu.Lock()
	pending := a.restartPending
	a.mu.Unlock()
	if !pending {
		t.Fatal("second restart cleared the pending flag")
	}
}

func TestCorePhaseTransitionsAreObservable(t *testing.T) {
	a := newTestApp(t)
	if a.coreIsRunning() {
		t.Fatal("new app must not report a running core")
	}
	a.setCorePhase(coreStarting, "正在启动内核…")
	if _, status := a.coreStatus(); status != "正在启动内核…" {
		t.Fatalf("status = %q", status)
	}
	a.setCorePhase(coreRunning, "")
	if !a.coreIsRunning() {
		t.Fatal("phase not stored")
	}
	a.setCorePhase(coreStopped, "")
	if a.coreReady() {
		t.Fatal("stopped core must not be ready")
	}
}
