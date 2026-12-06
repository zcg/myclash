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
//
// The fallback name is rejected: recording "Meta" is what made cleanup delete
// another client's adapter, and "Meta" is not an identity (every sing-tun client
// uses it).
func (a *App) rememberTUNAdapterName(name string) {
	if name == "" || name == tunDefaultName {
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
		// "Meta" is every sing-tun client's default name, so a device with that
		// name is at least as likely to be someone else's. It is observable but
		// never deletable.
		if n == "" || n == tunDefaultName {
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

// cleanupTunAdapterAsync removes the adapter on a worker and returns at once.
//
// Every UI callback must use this. Removal is a SetupAPI call that can take a
// while when the driver is tearing down, and the synchronous version was once
// invoked from a click handler: the window froze ("myclash.exe 未响应") while the
// system proxy still pointed at the core.
func (a *App) cleanupTunAdapterAsync(reason string) {
	go a.cleanupTunAdapter(reason)
}

// cleanupTunAdapter removes the adapter if this run created one. It blocks while
// the removal runs, so only call it from a worker (or the quit path).
//
// It is idempotent and safe to race with the core's own removal in
// Embedded.Stop: removing a device that is already gone is a no-op, not an error,
// so the two paths cannot produce a false "清理失败" line.
func (a *App) cleanupTunAdapter(reason string) {
	// Decide from what this run actually did, not from the setting.
	//
	// The old guard was `!tunWantedByUser() && !tunAdapterPresent`. Turning TUN off
	// saves Enable=false first, so the setting was already false, and
	// tunAdapterPresent only becomes true when the probe happened to observe the
	// adapter - it is false when the core died early, and the TUN guard resets it.
	// The two together skipped the removal while a device was on the machine,
	// leaving it until the next launch.
	created := a.tunDeviceCreated()
	if !created {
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
	a.mu.Lock()
	a.tunAdapterPresent = false
	a.tunLiveDevice = ""
	a.tunAdapterCreated = false
	a.mu.Unlock()
	if lastErr != nil {
		a.writeLogFile(coreEntry("warning", "清理 TUN 网卡失败（"+reason+"）: "+lastErr.Error()))
		return
	}
	// The diagnostics list is cached for 1.5s; without this it kept offering a
	// delete button for a device that was just removed, and clicking it reported
	// "设备不存在".
	a.invalidateTunDevices()
	a.writeLogFile(coreEntry("info", "已删除 TUN 网卡（"+reason+"）: "+strings.Join(names, " / ")))
}

// tunDeviceCreated reports whether this run has a reason to delete a device.
//
// True when a core was started with TUN on, when the probe ever saw the adapter,
// or when the setting is still on (a device may exist from an earlier run). It is
// deliberately independent of the current setting value, which is flipped to
// false just before cleanup is requested.
func (a *App) tunDeviceCreated() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tunAdapterCreated || a.tunAdapterPresent || a.tunLiveDevice != "" {
		return true
	}
	return a.settings != nil && a.settings.Get().TUN.Enable
}
