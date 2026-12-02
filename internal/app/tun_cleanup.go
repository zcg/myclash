package app

import (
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

// cleanupTunAdapter removes the adapter if this run created one.
func (a *App) cleanupTunAdapter(reason string) {
	if !a.tunWantedByUser() && !a.tunAdapterPresent {
		return
	}
	if err := platform.RemoveTunAdapter(a.tunDevice); err != nil {
		a.writeLogFile(coreEntry("warning", "清理 TUN 网卡失败（"+reason+"）: "+err.Error()))
		return
	}
	a.tunAdapterPresent = false
	a.writeLogFile(coreEntry("info", "已删除 TUN 网卡（"+reason+"）"))
}

// tunWantedByUser reads the setting rather than the live flag, so a cleanup
// still runs when the flag was flipped off just before the removal.
func (a *App) tunWantedByUser() bool {
	if a.settings == nil {
		return false
	}
	return a.settings.Get().TUN.Enable
}
