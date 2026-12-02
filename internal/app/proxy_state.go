package app

import (
	"encoding/json"
	"os"
	"path/filepath"

	"myclash/internal/platform"
)

// The system proxy snapshot used to live only in memory. A force-killed (or
// crashed) process therefore lost the original settings, while Windows kept
// pointing every application at 127.0.0.1:<mixed port> where nothing listened:
// the machine had no network and no obvious way to recover. Persisting the
// snapshot lets the next launch put the original settings back.
const proxySnapshotFile = "proxy-snapshot.json"

type persistedSnapshot struct {
	Enable   uint32 `json:"enable"`
	Server   string `json:"server"`
	Override string `json:"override"`
	AutoURL  string `json:"auto_config"`
	// MixedPort records which port we pointed the system at, so startup can
	// tell "our leftover" from an unrelated proxy setting.
	MixedPort int `json:"mixed_port"`
}

func snapshotPath(dir string) string { return filepath.Join(dir, proxySnapshotFile) }

func (a *App) saveProxySnapshot(port int) error {
	if a.dataDir == "" {
		return nil
	}
	data, err := json.Marshal(persistedSnapshot{
		Enable:    a.proxySnapshot.Enable,
		Server:    a.proxySnapshot.Server,
		Override:  a.proxySnapshot.Override,
		AutoURL:   a.proxySnapshot.AutoConfig,
		MixedPort: port,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(snapshotPath(a.dataDir), data, 0o600)
}

func (a *App) clearProxySnapshot() {
	if a.dataDir == "" {
		return
	}
	_ = os.Remove(snapshotPath(a.dataDir))
}

// loadProxySnapshot reads a snapshot left by a previous run. A returned ok of
// true means the system proxy may still point at us and the original settings
// must be restored on exit.
func (a *App) loadProxySnapshot() (persistedSnapshot, bool) {
	if a.dataDir == "" {
		return persistedSnapshot{}, false
	}
	data, err := os.ReadFile(snapshotPath(a.dataDir))
	if err != nil {
		return persistedSnapshot{}, false
	}
	var snap persistedSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		// A truncated file is useless; drop it so it cannot block recovery.
		a.clearProxySnapshot()
		return persistedSnapshot{}, false
	}
	return snap, true
}

// adoptPersistedSnapshot re-establishes ownership of the system proxy after a
// crash. Without it, nothing would ever restore the user's original settings.
func (a *App) adoptPersistedSnapshot(snap persistedSnapshot) {
	a.proxySnapshot = platform.ProxySnapshot{
		Enable:     snap.Enable,
		Server:     snap.Server,
		Override:   snap.Override,
		AutoConfig: snap.AutoURL,
	}
	// The stored snapshot is only useful while the system proxy is really on.
	// If the user changed it meanwhile, leave it alone and forget the snapshot.
	if a.sysproxy == nil {
		return
	}
	on, err := a.sysproxy.Enabled()
	if err != nil || !on {
		a.clearProxySnapshot()
		return
	}
	a.proxyOwned = true
	a.systemProxy = true
}
