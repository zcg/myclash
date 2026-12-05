package app

import (
	"fmt"
	"time"
)

// A core can die while the process stays alive: mihomo's listener or the REST
// API can stop responding without a panic, and every stream then disconnects at
// once. The UI used to keep showing "运行中" with the tray menu offering
// "停止内核", so the user believed traffic was still protected while nothing was
// forwarding it. The phase now has an explicit degraded state, which is what the
// UI and the tray show instead of a lie.

// coreDegradedTimeout is how long a degraded core may stay that way before the
// app offers a restart. Streams can reconnect after a hiccup; a restart is only
// warranted once they have all been gone for a while.
const coreDegradedTimeout = 20 * time.Second

// markCoreStreamBroken records that one of the REST streams disconnected. When
// all of them are gone and the core is still nominally running, the phase moves
// to coreDegraded and the user is told what happened.
func (a *App) markCoreStreamBroken(name string, err error) {
	a.mu.Lock()
	if a.phase != coreRunning {
		a.mu.Unlock()
		return
	}
	a.brokenStreams++
	if a.brokenStreams < 3 {
		a.mu.Unlock()
		a.writeLogFile(coreEntry("warning", fmt.Sprintf("%s 断开: %v", name, err)))
		return
	}
	a.phase = coreDegraded
	a.status = "内核无响应：流量已中断"
	a.errMsg = "内核已失联（" + name + " 断开），代理可能已经停止工作。请点「重启内核」。"
	a.busy = false
	a.mu.Unlock()
	a.state.SetStarted(false)
	a.writeLogFile(coreEntry("error", fmt.Sprintf("内核失联：%s 断开，已进入降级状态: %v", name, err)))
	a.invalidate()
}

// clearStreamBreaks resets the counter when the core is (re)adopted.
func (a *App) clearStreamBreaks() {
	a.mu.Lock()
	a.brokenStreams = 0
	a.mu.Unlock()
}

// coreDegraded reports whether the core is in the degraded state. It is used by
// the UI to offer "重启内核" instead of "停止内核".
func (a *App) coreDegraded() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.phase == coreDegraded
}

// coreStatusPhase exposes the phase for tests.
func (a *App) coreStatusPhase() corePhase {
	p, _ := a.coreStatus()
	return p
}
