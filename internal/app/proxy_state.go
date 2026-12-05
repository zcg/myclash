package app

import (
	"encoding/json"
	"os"
	"path/filepath"

	"myclash/internal/platform"
	"myclash/internal/settings"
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

// adoptPersistedSnapshot recovers the system proxy after a crash.
//
// A snapshot on disk means the previous run ended abnormally: it wrote the file
// before enabling the proxy and only removes it on a clean exit. The machine may
// still be pointed at a port that no longer listens, so this launch puts the
// user's original settings back and TELLS them, instead of silently adopting
// ownership and re-enabling the proxy on the next start (which is how a crashed
// session turned into "开机后上不了网").
func (a *App) adoptPersistedSnapshot(snap persistedSnapshot) {
	a.proxySnapshot = platform.ProxySnapshot{
		Enable:     snap.Enable,
		Server:     snap.Server,
		Override:   snap.Override,
		AutoConfig: snap.AutoURL,
	}
	a.crashedProxy = true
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

// recoverAfterCrash restores the user's system proxy settings when the previous
// run ended abnormally, and reports it. It runs on a worker because it talks to
// the registry and (in the worst case) probes the network.
func (a *App) recoverAfterCrash() {
	a.mu.Lock()
	crashed := a.crashedProxy
	owned := a.proxyOwned
	a.mu.Unlock()
	if !crashed {
		return
	}
	if owned {
		_ = a.sysproxy.Restore(a.proxySnapshot)
		a.mu.Lock()
		a.proxyOwned = false
		a.systemProxy = false
		a.crashedProxy = false
		a.mu.Unlock()
	}
	a.clearProxySnapshot()
	_ = a.settings.Update(func(s *settings.Settings) { s.Proxy.SystemEnabled = false })
	a.mu.Lock()
	a.status = "检测到上次异常退出，已还原系统代理；如需重新开启请手动打开"
	a.mu.Unlock()
	a.invalidate()
}
