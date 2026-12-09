package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/egoist/mygo"

	"myclash/internal/core"
	"myclash/internal/settings"
)

// coreCanReachInternet checks the path the system proxy would take: the local
// mixed port, then a real request through it. It is deliberately short (a few
// seconds) and runs on a worker; callers use it before pointing the whole
// machine at the core.
func (a *App) coreCanReachInternet() bool {
	port := a.settings.Get().Core.MixedPort
	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()

	proxyURL := &url.URL{Scheme: "http", Host: addr}
	tr := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	// Two probes: generate_204 catches a dead node, and it is what every Clash
	// client uses for the same decision.
	for _, target := range []string{
		"https://www.gstatic.com/generate_204",
		"http://www.gstatic.com/generate_204",
	} {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
			return true
		}
	}
	return false
}

// noteProxyRecovery tells the user what happened instead of silently changing
// their network settings.
func (a *App) noteProxyRecovery(msg string) {
	a.mu.Lock()
	a.errMsg = msg
	a.mu.Unlock()
	a.writeLogFile(core.LogEntry{Type: "warning", Payload: msg})
	a.invalidate()
}

// disableSystemProxyQuietly puts the machine's original proxy settings back
// without fighting the UI. Used when the core is stopped or unreachable: the
// only safe state is "not pointing at a dead local port".
func (a *App) disableSystemProxyQuietly(reason string) {
	a.mu.Lock()
	owned := a.proxyOwned
	on := a.systemProxy
	a.mu.Unlock()
	if !owned || !on || a.sysproxy == nil {
		return
	}
	_ = a.sysproxy.Restore(a.proxySnapshot)
	a.clearProxySnapshot()
	a.stopPAC()
	a.mu.Lock()
	a.systemProxy = false
	a.proxyOwned = false
	a.mu.Unlock()
	_ = a.settings.Update(func(s *settings.Settings) { s.Proxy.SystemEnabled = false })
	if reason != "" {
		a.noteProxyRecovery(reason)
	}
	a.refreshTrayMenu()
	a.invalidate()
}

// startupHealthCheck verifies that the fresh instance owns its listener and
// can actually reach the internet through the embedded core. It used to sleep
// for a fixed 3 seconds and give up if the core had not started, which made a
// slow first start look like a broken network.
func (a *App) startupHealthCheck() {
	go func() {
		// Wait for the core to be published instead of guessing: the start
		// path already knows when it is ready.
		deadline := time.Now().Add(60 * time.Second)
		for time.Now().Before(deadline) {
			if a.coreReady() {
				break
			}
			if phase, _ := a.coreStatus(); phase == coreStopped {
				// A stopped core is a normal state, not a broken network.
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
		if !a.coreReady() {
			return
		}

		if !a.coreCanReachInternet() {
			a.alertNetworkProblem("网络自检失败",
				"通过本地代理无法访问外网：当前节点或订阅可能已失效。myclash 已保留直连，不会强行接管系统代理。")
		}
	}()
}

func (a *App) alertNetworkProblem(title, body string) {
	if !mygo.NotificationsSupported() {
		return
	}
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:     "myclash:network-check",
		Title:  title,
		Body:   body,
		Silent: false,
	})
	n.OnClick(func() {
		a.showMainWindow()
		n.Close()
	})
	_ = n.Show()
	a.updateUI(func() {
		a.mu.Lock()
		a.errMsg = body
		a.mu.Unlock()
		a.invalidate()
	})
}
