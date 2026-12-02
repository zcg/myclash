package app

import (
	"os"
	"path/filepath"
	"testing"

	"myclash/internal/platform"
)

// A crash leaves the system proxy pointing at us. The next launch must adopt
// the persisted snapshot, otherwise nobody ever restores the user's original
// settings and the machine stays offline.
func TestProxySnapshotSurvivesRestart(t *testing.T) {
	a := newTestApp(t)
	a.proxySnapshot = platform.ProxySnapshot{Enable: 1, Server: "corp:8080", Override: "<local>"}
	if err := a.saveProxySnapshot(7890); err != nil {
		t.Fatal(err)
	}

	// Simulate a fresh process with the same data directory.
	b := newTestApp(t)
	b.dataDir = a.dataDir
	snap, ok := b.loadProxySnapshot()
	if !ok {
		t.Fatal("snapshot not loaded")
	}
	if snap.Server != "corp:8080" || snap.MixedPort != 7890 {
		t.Fatalf("snapshot = %+v", snap)
	}

	sp := &fakeSysProxy{enabled: true}
	b.sysproxy = sp
	b.adoptPersistedSnapshot(snap)
	if !b.proxyOwned || !b.systemProxy {
		t.Fatalf("ownership not adopted: owned=%v on=%v", b.proxyOwned, b.systemProxy)
	}
	if b.proxySnapshot.Server != "corp:8080" {
		t.Fatalf("snapshot not restored: %+v", b.proxySnapshot)
	}
}

// If the user turned the system proxy off while we were not running, the stale
// snapshot must be discarded instead of being re-applied later.
func TestProxySnapshotDiscardedWhenProxyOff(t *testing.T) {
	a := newTestApp(t)
	if err := a.saveProxySnapshot(7890); err != nil {
		t.Fatal(err)
	}
	b := newTestApp(t)
	b.dataDir = a.dataDir
	b.sysproxy = &fakeSysProxy{enabled: false}
	snap, ok := b.loadProxySnapshot()
	if !ok {
		t.Fatal("snapshot not loaded")
	}
	b.adoptPersistedSnapshot(snap)
	if b.proxyOwned {
		t.Fatal("adopted ownership of a proxy that is off")
	}
	if _, ok := b.loadProxySnapshot(); ok {
		t.Fatal("stale snapshot was not cleared")
	}
}

// A truncated snapshot file must not crash or block recovery.
func TestProxySnapshotCorruptFile(t *testing.T) {
	a := newTestApp(t)
	if err := writeFileForTest(a.dataDir, proxySnapshotFile, "{broken"); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.loadProxySnapshot(); ok {
		t.Fatal("corrupt snapshot reported as valid")
	}
	if _, ok := a.loadProxySnapshot(); ok {
		t.Fatal("corrupt snapshot was not removed")
	}
}

func writeFileForTest(dir, name, content string) error {
	return os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600)
}
