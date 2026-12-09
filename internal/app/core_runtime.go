package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"myclash/internal/core"
	"myclash/internal/platform"
)

// Core status is a small state machine shared by the UI, the tray and the
// startup path. It exists because the old code inferred "is the core
// running?" from the REST client alone: a core that was still starting, one
// that failed and one that was stopped all looked the same, so the UI told
// the user to start the core and the startup restore toggled the system
// proxy at the wrong moment.
type corePhase int

const (
	coreStopped corePhase = iota
	coreStarting
	coreRunning
	coreStopping
	// coreDegraded means the process still owns a started host, but every REST
	// stream has disconnected: the core is no longer doing its job. The UI must
	// say so instead of showing "运行中".
	coreDegraded
)

func (p corePhase) String() string {
	switch p {
	case coreStarting:
		return "starting"
	case coreRunning:
		return "running"
	case coreStopping:
		return "stopping"
	case coreDegraded:
		return "degraded"
	default:
		return "stopped"
	}
}

// coreOpDeadline bounds every core start/stop. mihomo's shutdown is local but
// not instantaneous, and a stuck listener must not keep the UI thread (or the
// quit path) waiting forever: that is what produced the "window gone, tray
// dead, kill it in Task Manager" state.
const (
	coreStartTimeout = 45 * time.Second
	coreStopTimeout  = 8 * time.Second
)

var (
	errCoreStarting = errors.New("内核正在启动，请稍候")
	errCoreStopping = errors.New("内核正在停止，请稍候")
)

// coreGeneration increments on every start and stop. Background work carries
// the generation it began with, so a slow Proxies() result from the previous
// core can never overwrite the state of the new one.
func (a *App) nextCoreGen() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.coreGen++
	return a.coreGen
}

func (a *App) coreGenIs(gen int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.coreGen == gen
}

func (a *App) coreStatus() (corePhase, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.phase, a.status
}

func (a *App) setCorePhase(p corePhase, status string) {
	a.mu.Lock()
	a.phase = p
	if status != "" {
		a.status = status
	}
	if p != coreStarting && p != coreStopping {
		a.busy = false
	}
	a.mu.Unlock()
	a.invalidate()
}

func (a *App) coreIsRunning() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.phase == coreRunning
}

// coreReady reports whether the REST client is usable right now. Callers that
// must not race a restart use this instead of reading a.client directly.
func (a *App) coreReady() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.phase == coreRunning && a.client != nil
}

// stopCoreAsync stops the embedded core without blocking the caller. Every
// UI action and every quit path uses it: the UI thread must stay responsive
// even when mihomo's shutdown hangs.
func (a *App) stopCoreAsync() {
	a.mu.Lock()
	switch a.phase {
	case coreStopping:
		a.mu.Unlock()
		return
	case coreStopped:
		a.mu.Unlock()
		a.state.SetStarted(false)
		return
	}
	host := a.host
	client := a.client
	stream := a.streamCancel
	a.host = nil
	a.client = nil
	a.phase = coreStopping
	a.streamCancel = nil
	a.busy = true
	a.status = "正在停止内核…"
	a.coreGen++
	gen := a.coreGen
	a.mu.Unlock()

	if stream != nil {
		stream()
	}
	client.Close()
	a.state.SetStarted(false)
	a.invalidate()

	go func() {
		if host != nil {
			ctx, done := context.WithTimeout(context.Background(), coreStopTimeout)
			_ = host.Stop(ctx)
			done()
		}
		a.mu.Lock()
		current := a.coreGen == gen
		if current {
			a.phase = coreStopped
			a.busy = false
			a.status = "内核已停止"
		}
		a.mu.Unlock()
		// A stopped core means the local port is about to close. Leaving the
		// system proxy pointed at it is the "关掉内核后上不了网" bug, so restore
		// the original settings instead of waiting for a clean exit.
		//
		// Only when this stop is still current: on a restart, a new generation
		// may already have adopted a core and re-enabled the proxy, and the old
		// stop goroutine waking up late must not switch it off again.
		if current {
			a.disableSystemProxyQuietly("内核已停止，已恢复原始系统代理设置")
		}
		a.invalidate()
	}()
}

// restartCore serializes a restart: it requests a stop, then starts the core
// as soon as the previous generation has really stopped. The start runs on a
// worker goroutine; this function never waits.
func (a *App) restartCore() {
	if a.profiles.Selected() == "" {
		a.setError(errors.New("先添加并启用一个配置"))
		return
	}
	a.mu.Lock()
	if a.restartPending {
		a.mu.Unlock()
		return
	}
	a.restartPending = true
	a.mu.Unlock()
	go a.restartCoreNow()
}

func (a *App) restartCoreNow() {
	if err := a.stopCoreAndWait(); err != nil {
		a.mu.Lock()
		a.restartPending = false
		a.mu.Unlock()
		a.setError(err)
		return
	}
	a.mu.Lock()
	a.restartPending = false
	a.mu.Unlock()
	a.startCore()
}

// stopCoreAndWait stops the core and waits for the shutdown goroutine.
//
// It returns an error when the previous generation never reported "stopped".
// Callers must not start a new core in that case: startCore silently ignores a
// coreStopping phase, so the app used to sit on "正在停止内核…" forever with every
// start/stop button dead, after a single slow shutdown.
// coreStopWait bounds how long a restart waits for the previous generation to
// report "stopped". It is a variable so tests can shrink it.
var coreStopWait = coreStopTimeout + 2*time.Second

func (a *App) stopCoreAndWait() error {
	a.stopCoreAsync()
	deadline := time.Now().Add(coreStopWait)
	for time.Now().Before(deadline) {
		if phase, _ := a.coreStatus(); phase == coreStopped {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	a.mu.Lock()
	if a.phase == coreStopping {
		// The shutdown worker never reported back (a wedged host.Stop). Recover
		// the state machine so the user can try again instead of being stuck.
		a.phase = coreStopped
		a.busy = false
		a.status = "内核停止超时，已重置状态"
	}
	a.mu.Unlock()
	a.invalidate()
	return errors.New("内核停止超时：后台未能确认关闭，已重置状态，请重新启动内核")
}

// adoptCore publishes a successfully started core. It returns false when a
// newer generation has superseded this start, in which case the host is
// stopped again instead of leaking a second listener and adapter.
func (a *App) adoptCore(gen int, host core.Host, client *core.Client) bool {
	a.mu.Lock()
	if a.coreGen != gen {
		a.mu.Unlock()
		client.Close()
		ctx, done := context.WithTimeout(context.Background(), coreStopTimeout)
		_ = host.Stop(ctx)
		done()
		return false
	}
	a.host = host
	a.client = client
	a.phase = coreRunning
	a.brokenStreams = 0
	a.busy = false
	a.status = "内核已启动"
	a.errMsg = ""
	a.failoverMisses = 0
	a.mu.Unlock()
	// Keep the instance control file in sync with the core's actual secret.
	// The file is what the App's own diagnostics (and any local tooling) read;
	// a stale token made `curl` against 9090 return 401 for no reason.
	a.updateInstanceCore(host.Endpoint())
	a.state.SetStarted(true)
	a.invalidate()
	a.startStreams(client)
	return true
}

func (a *App) coreStartFailed(gen int, host core.Host, client *core.Client, err error) {
	if client != nil {
		client.Close()
	}
	if host != nil {
		ctx, done := context.WithTimeout(context.Background(), coreStopTimeout)
		_ = host.Stop(ctx)
		done()
	}
	a.mu.Lock()
	if a.coreGen != gen {
		a.mu.Unlock()
		return
	}
	a.host = nil
	a.client = nil
	a.phase = coreStopped
	a.coreGen++
	a.mu.Unlock()
	a.state.SetStarted(false)
	// Keep the raw error in the log. The UI shows the classified sentence, which is
	// what the user can act on; the log keeps the original because the sentence can
	// never carry every detail, and the next report needs the original text.
	a.writeLogFile(core.LogEntry{Type: "error", Payload: "内核启动失败（原始错误）: " + err.Error()})
	a.setError(fmt.Errorf("内核启动失败: %s", explainCoreStartError(err, a.settings.Get().Core.MixedPort)))
	// Never leave the machine pointed at a port that never opened.
	a.disableSystemProxyQuietly("")
}

// explainCoreStartError turns the two failures users actually hit into an
// actionable message instead of a raw system error.
func explainCoreStartError(err error, port int) string {
	msg := err.Error()
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "only one usage of each socket address") ||
		strings.Contains(lower, "address already in use") ||
		strings.Contains(lower, "bind") {
		return fmt.Sprintf("端口 %d 已被其它程序占用（多半是另一个 mihomo/Clash）。"+
			"关闭它，或在设置里把混合端口改成别的值后再启动", port)
	}
	if strings.Contains(lower, "set ipv4 address") || strings.Contains(lower, "the object already exists") {
		return "TUN 网卡残留导致启动失败。已尝试清理；如仍失败，请以管理员身份重启，或关闭 TUN 改用系统代理"
	}
	// "Access is denied" is NOT proof of missing elevation. It is also what a
	// profile file, a log file or the data directory returns when its ACL is
	// wrong, and that used to be reported as "内核没有管理员权限" - sending the
	// user to right-click "run as administrator" while the real cause was an
	// unreadable file. Only claim the elevation problem when this process really
	// lacks the token, and name the file when the error carries a path.
	if strings.Contains(lower, "access is denied") || strings.Contains(lower, "permission denied") {
		if !platform.IsElevated() {
			return "内核没有管理员权限，TUN 无法接管流量。请以管理员身份重启 myclash"
		}
		return "读取配置或写入数据目录被系统拒绝（Access is denied），但当前进程已是管理员。" +
			"这通常是数据目录或配置文件的权限被改坏了，可在「数据」页点「修复数据目录权限」；原始错误：" + msg
	}
	if strings.Contains(lower, "administrator") {
		return "内核没有管理员权限，TUN 无法接管流量。请以管理员身份重启 myclash"
	}
	return msg
}

// updateCoreStatus is used by long operations that own a started core (for
// example applying a runtime mode) to keep the status line current.
func (a *App) updateCoreStatus(msg string) {
	a.mu.Lock()
	if !a.busy {
		a.status = msg
	}
	a.mu.Unlock()
	a.invalidate()
}
