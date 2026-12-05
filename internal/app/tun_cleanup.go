package app

import (
	"strings"

	"myclash/internal/platform"
)

// The Wintun adapter is a machine-wide resource. Leaving it behind breaks the
// next start ("The object already exists"), can collide with other VPN tools,
// and shows up as a ghost NIC in the network list. So it is removed on every
// path that ends the TUN session:
//
//   - turning TUN off in the UI,
//   - stopping or restarting the core,
//   - quitting the app (normal path),
//   - an abnormal exit (panic / forced quit), via the deferred cleanup.
//
// The name to clean up is NOT the one in settings. An override script may
// replace the whole tun block and drop `device`, after which mihomo falls back to
// its own default name ("Meta"). Cleaning up the configured name then matched
// nothing, left the real adapter behind, and the next start failed on the
// leftover device. So the live adapter name is remembered when it is observed,
// and the configured name is only a fallback.

// rememberTUNAdapterName records the adapter name this run actually created, so
// cleanup can target it even when it differs from the configured name.
func (a *App) rememberTUNAdapterName(name string) {
	if name == "" {
		return
	}
	a.mu.Lock()
	a.tunLiveDevice = name
	a.mu.Unlock()
}

// tunCleanupNames lists the names cleanup should look for, most specific first.
//
// The live name comes first because that is the device that really exists. The
// configured name follows so a device created under the settings name is still
// removed when it was never observed (for example the core died before the
// probe ran).
func (a *App) tunCleanupNames() []string {
	a.mu.Lock()
	live := a.tunLiveDevice
	a.mu.Unlock()

	names := make([]string, 0, 3)
	add := func(n string) {
		if n == "" {
			return
		}
		for _, existing := range names {
			if strings.EqualFold(existing, n) {
				return
			}
		}
		names = append(names, n)
	}
	add(live)
	add(a.tunDevice)
	return names
}

// cleanupTunAdapter removes the adapter if this run created one.
func (a *App) cleanupTunAdapter(reason string) {
	if !a.tunWantedByUser() && !a.tunAdapterPresent {
		return
	}
	names := a.tunCleanupNames()
	if len(names) == 0 {
		return
	}
	var lastErr error
	for _, name := range names {
		if err := platform.RemoveTunAdapter(name); err != nil {
			lastErr = err
		}
	}
	a.tunAdapterPresent = false
	a.mu.Lock()
	a.tunLiveDevice = ""
	a.mu.Unlock()
	if lastErr != nil {
		a.writeLogFile(coreEntry("warning", "清理 TUN 网卡失败（"+reason+"）: "+lastErr.Error()))
		return
	}
	a.writeLogFile(coreEntry("info", "已删除 TUN 网卡（"+reason+"）: "+strings.Join(names, " / ")))
}

// tunWantedByUser reads the setting rather than the live flag, so a cleanup
// still runs when the flag was flipped off just before the removal.
func (a *App) tunWantedByUser() bool {
	if a.settings == nil {
		return false
	}
	return a.settings.Get().TUN.Enable
}
