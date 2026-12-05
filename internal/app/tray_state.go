package app

import (
	"time"

	"myclash/internal/platform"
	"myclash/internal/settings"
)

// The tray menu and tooltip show state, but they were built once and never
// reconciled with reality: if another program changed the WinINet proxy, or the
// user edited the registry, the tray kept showing "系统代理 ☑" while nothing was
// proxied. A periodic reconcile keeps the displayed state honest; external
// changes are adopted, because the system is the source of truth for a setting
// that lives in the registry.

// reconcileSystemProxy compares the displayed state with the registry and
// adopts the registry's value. It is cheap (one registry read).
func (a *App) reconcileSystemProxy() {
	if a.sysproxy == nil {
		return
	}
	on, err := a.sysproxy.Enabled()
	if err != nil {
		return
	}
	a.mu.Lock()
	changed := a.systemProxy != on
	a.systemProxy = on
	a.mu.Unlock()
	if !changed {
		return
	}
	// Persist so the next launch starts from the same state the user sees.
	_ = a.settings.Update(func(s *settings.Settings) { s.Proxy.SystemEnabled = on })
	a.writeLogFile(coreEntry("info", "检测到系统代理被外部修改，已同步界面状态"))
	a.invalidate()
	a.refreshTrayMenu()
}

// startTrayStateWatch keeps the tray and the status strip in sync with the
// registry. Ten seconds is fast enough for a manual change and free otherwise.
func (a *App) startTrayStateWatch() {
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-ticker.C:
				a.reconcileSystemProxy()
				a.updateTrayTooltip()
			}
		}
	}()
}

// updateTrayTooltip puts the state into the hover text, which is the only place a
// user looks before opening the menu.
func (a *App) updateTrayTooltip() {
	if a.tray == nil {
		return
	}
	mode := "规则"
	if i := a.modeIdx; i >= 0 && i < len(modeNames) {
		mode = modeNames[i]
	}
	state := "已停止"
	if a.coreReady() {
		state = "运行中"
	} else if a.coreDegraded() {
		state = "内核失联"
	}
	a.tray.SetToolTip("myclash · " + mode + " · " + state)
}

var modeNames = []string{"规则", "全局", "直连"}

// adoptExternalProxyState is the one-shot version used right after startup.
func (a *App) adoptExternalProxyState() {
	if on, err := platform.NewSysProxy().Enabled(); err == nil {
		a.mu.Lock()
		a.systemProxy = on
		a.mu.Unlock()
	}
}
