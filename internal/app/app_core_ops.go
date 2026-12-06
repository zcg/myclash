package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"myclash/internal/core"
	"myclash/internal/platform"
	"myclash/internal/settings"
)

func (a *App) startCore() {
	if a.profiles.Selected() == "" {
		a.setError(errors.New("先添加并启用一个配置"))
		return
	}
	a.mu.Lock()
	if a.phase == coreStarting || a.phase == coreStopping {
		a.mu.Unlock()
		return
	}
	a.phase = coreStarting
	a.busy = true
	a.errMsg = ""
	a.status = "正在启动内核…"
	a.coreGen++
	gen := a.coreGen
	a.mu.Unlock()
	a.invalidate()

	// Everything below that touches the disk or a child process runs on a
	// worker. Rendering a profile used to run here, on the UI thread: reading
	// the profile, merging the override and running the JavaScript sandbox
	// could take seconds, which is what made the window show "未响应".
	a.mu.Lock()
	if a.tunActive() {
		a.tunAdapterCreated = true
	}
	a.mu.Unlock()
	go a.startCoreWorker(gen)
}

func (a *App) startCoreWorker(gen int) {
	raw, err := a.profiles.Runtime(a.options())
	if err != nil {
		a.coreStartFailed(gen, nil, nil, err)
		return
	}
	// Point rule-providers at cache files that are already on disk. Without
	// this, a missing cache entry makes mihomo download during startup, which
	// stalls on a blocked network and floods the log with pull errors.
	if n := seedRuleProviderCache(core.Home(a.dataDir), string(raw)); n > 0 {
		a.writeLogFile(core.LogEntry{Type: "info", Payload: fmt.Sprintf("已用本地规则缓存预置 %d 个规则包", n)})
	}
	raw = []byte(pinLocalRuleProviders(string(raw), filepath.Join(core.Home(a.dataDir), "ruleset")))
	if n := strings.Count(string(raw), "type: file"); n > 0 {
		a.writeLogFile(core.LogEntry{Type: "info", Payload: fmt.Sprintf("规则集本地化：%d 个 provider 使用本地文件", n)})
	} else {
		a.writeLogFile(core.LogEntry{Type: "warning", Payload: "规则集本地化：没有匹配到本地文件，仍会尝试联网"})
	}
	var host core.Host
	ctx, done := context.WithTimeout(context.Background(), coreStartTimeout)
	defer done()

	// Single process, by design: the core is embedded here. TUN therefore needs
	// this whole process to hold the administrator token. That is a deliberate
	// trade-off (memory over a split GUI/core), so: if TUN is enabled but the
	// process is not elevated, do not try to relaunch or elevate at runtime.
	// Start with TUN off, and tell the user to reopen the app as administrator.
	tunWanted := a.tunActive()
	if a.tunEnable && !tunWanted {
		a.writeLogFile(core.LogEntry{Type: "warning",
			Payload: "TUN 已开启，但当前进程不是管理员权限；本次以内核 + 系统代理方式运行"})
	}
	if tunWanted {
		// Remove leftovers from a previous (possibly killed) run so mihomo does
		// not fail with "set ipv4 address: The object already exists". Only our
		// own device is matched — by the GUID sing-tun derives from its name —
		// so another Clash/VPN client's Wintun adapter is never touched.
		//
		// The name to clear is read from the config the core is about to load,
		// not from settings: an override script may replace the whole tun block
		// and drop `device`, after which mihomo creates its own default name.
		// Cleaning the configured name then removed nothing, the real adapter
		// stayed, and the next start failed on the leftover device.
		//
		// This runs on the start worker, before the core starts, so the adapter
		// being removed cannot be one that this process is using. Only names this
		// app wrote into the config are candidates; mihomo's shared fallback name
		// ("Meta") is never deleted.
		if err := platform.RemoveStaleTunAdapters(tunDeviceNamesFromConfig(raw, a.tunDevice)...); err != nil {
			a.writeLogFile(core.LogEntry{Type: "warning", Payload: err.Error()})
		}
	}
	// Removal happens after Stop has already succeeded, so its failure has no
	// return path. Route it into core.log instead of stderr.
	core.SetProblemSink(func(msg string) {
		a.writeLogFile(core.LogEntry{Type: "warning", Payload: msg})
	})
	embedded, err := core.NewEmbedded(core.Home(a.dataDir), a.settings.Get().Core.ControllerPort)
	if err != nil {
		a.coreStartFailed(gen, nil, nil, err)
		return
	}
	if err := embedded.Start(ctx, raw); err != nil {
		a.coreStartFailed(gen, embedded, nil, err)
		return
	}
	host = embedded
	client := core.NewClient(host.Endpoint())
	version, err := client.Version(ctx)
	if err != nil {
		a.coreStartFailed(gen, host, client, err)
		return
	}
	proxies, err := client.Proxies(ctx)
	if err != nil {
		a.coreStartFailed(gen, host, client, err)
		return
	}
	rules, _ := client.Rules(ctx)
	proxyProviders, _ := client.ProxyProviders(ctx)
	ruleProviders, _ := client.RuleProviders(ctx)
	a.state.SetVersion(version, a.settings.Get().Core.Mode)
	a.state.SetProxies(proxies)
	a.state.SetRules(rules)
	a.mu.Lock()
	a.proxyProviders = proxyProviders
	a.ruleProviders = ruleProviders
	a.mu.Unlock()
	if !a.adoptCore(gen, host, client) {
		return
	}
	a.restoreProxySelection(client, proxies)
	a.applyPendingRestore()
	if a.tunActive() {
		go a.verifyTUNAdapter(gen, a.tunDevice)
		go a.guardTUNAdapter(gen, a.tunDevice)
	}
}

func (a *App) stopCore() {
	a.stopCoreAsync()
}

func (a *App) refreshProxies() {
	a.mu.Lock()
	client := a.client
	gen := a.coreGen
	a.mu.Unlock()
	if client == nil {
		return
	}
	go func() {
		proxies, err := client.Proxies(context.Background())
		if err != nil {
			a.setError(err)
			return
		}
		a.mu.Lock()
		if a.coreGen != gen {
			// The core was restarted while the request was in flight; this
			// response describes the previous core's node table.
			a.mu.Unlock()
			return
		}
		a.proxyCacheGen++
		a.proxyNameCache = map[string][]string{}
		valid := make(map[string]bool, len(proxies))
		for name := range proxies {
			valid[name] = true
		}
		for name := range a.delays {
			if !valid[name] {
				delete(a.delays, name)
			}
		}
		for name := range a.delayErrs {
			if !valid[name] {
				delete(a.delayErrs, name)
			}
		}
		for name := range a.speeds {
			if !valid[name] {
				delete(a.speeds, name)
			}
		}
		for name := range a.speedErrs {
			if !valid[name] {
				delete(a.speedErrs, name)
			}
		}
		for name := range a.lastProxyNow {
			if !valid[name] {
				delete(a.lastProxyNow, name)
			}
		}
		for group := range a.proxyExpanded {
			if !valid[group] {
				delete(a.proxyExpanded, group)
			}
		}
		for group, p := range proxies {
			if p.Now == "" {
				continue
			}
			if old, seen := a.lastProxyNow[group]; seen && old != p.Now {
				a.proxyGroup, a.proxyNode = group, p.Now
			}
			a.lastProxyNow[group] = p.Now
		}
		a.mu.Unlock()
		a.updateUI(func() { a.state.SetProxies(proxies) })
	}()
}

func (a *App) restoreProxySelection(client *core.Client, proxies map[string]core.Proxy) {
	a.mu.Lock()
	group, node := a.proxyGroup, a.proxyNode
	a.mu.Unlock()
	p, ok := proxies[group]
	if !ok || node == "" {
		// The saved group belongs to a previous subscription. Drop it instead
		// of keeping a stale reference that makes the overview show the wrong
		// node and the next selection restore fight the user.
		if group != "" && !ok {
			a.mu.Lock()
			a.proxyGroup, a.proxyNode = "", ""
			a.mu.Unlock()
			_ = a.settings.Update(func(s *settings.Settings) {
				s.Proxy.LastGroup = ""
				s.Proxy.LastNode = ""
			})
		}
		return
	}
	known := node == p.Now
	for _, member := range p.All {
		if member == node {
			known = true
			break
		}
	}
	if !known {
		a.mu.Lock()
		a.proxyGroup, a.proxyNode = "", ""
		a.mu.Unlock()
		_ = a.settings.Update(func(s *settings.Settings) {
			s.Proxy.LastGroup = ""
			s.Proxy.LastNode = ""
		})
		return
	}
	if p.Now == node {
		return
	}
	go func() {
		if err := client.Select(context.Background(), group, node); err == nil {
			a.refreshProxies()
		}
	}()
}

func (a *App) startStreams(client *core.Client) {
	// Each core generation gets its own context. Tracking it in a dedicated
	// field (rather than reusing a.cancel, which also serves as the “stop the
	// last core” callback) prevents a new generation from cancelling itself
	// when an older cancel func runs late.
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	old := a.streamCancel
	a.streamCancel = cancel
	level := a.settings.Get().Core.LogLevel
	a.mu.Unlock()
	if old != nil {
		old()
	}

	a.goSafe("流量流", func() {
		last := time.Now()
		err := client.Traffic(ctx, func(up, down int64) {
			now := time.Now()
			dt := now.Sub(last)
			last = now
			a.state.SetTraffic(up, down, dt)
			a.recordTraffic(up, down)
			a.paintTraffic()
		})
		if err != nil && ctx.Err() == nil {
			a.markCoreStreamBroken("流量流", err)
		}
	})

	a.goSafe("连接流", func() {
		var lastHidden time.Time
		err := client.Connections(ctx, func(v core.Connections) {
			// The connections page only needs fast updates while it is on
			// screen. When another page is visible, fall back to a slow
			// refresh: the snapshot stays current for the overview counts
			// and the tray without allocating at the old 800ms cadence.
			if !a.onPage("connections") {
				if time.Since(lastHidden) < 3*time.Second {
					return
				}
				lastHidden = time.Now()
			}
			a.trackConnRates(v.Connections)
			a.state.SetConnections(v)
			a.bumpConnListVersion()
			a.paintConnections()
		})
		if err != nil && ctx.Err() == nil {
			a.markCoreStreamBroken("连接流", err)
		}
	})

	a.goSafe("日志流", func() {
		last := time.Time{}
		err := client.Logs(ctx, level, func(e core.LogEntry) {
			a.state.AppendLog(e)
			a.writeLogFile(e)
			if time.Since(last) > 150*time.Millisecond {
				last = time.Now()
				a.invalidate()
			}
		})
		if err != nil && ctx.Err() == nil {
			a.markCoreStreamBroken("日志流", err)
		}
	})

	a.goSafe("内存流", func() {
		_ = client.Memory(ctx, func(inuse uint64) {
			a.state.SetMemory(inuse)
		})
	})
	go func() {
		// Rules are large on some subscriptions. Poll quickly only while the
		// rules page is visible; elsewhere a slow tick still picks up changes
		// made from outside the app.
		interval := 30 * time.Second
		if a.onPage("rules") {
			interval = 2 * time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		lastInterval := interval
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				want := 30 * time.Second
				if a.onPage("rules") {
					want = 2 * time.Second
				}
				if want != lastInterval {
					ticker.Reset(want)
					lastInterval = want
					continue
				}
				rules, err := client.Rules(ctx)
				if err != nil {
					continue
				}
				a.updateUI(func() {
					a.state.SetRules(rules)
					a.invalidate()
				})
			}
		}
	}()

	// Auto failover: probe the selected node, and if it does not answer, switch
	// to the fastest working node in the same group. Mature Clash clients do
	// this; without it an expired node silently takes the whole machine offline.
	go func() {
		// Give the core a moment to settle, then check once and keep watching.
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
		a.failoverOnce("启动自检")
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				a.failoverOnce("节点检测")
			}
		}
	}()
}

// Traffic and connection streams are event driven; repainting each event
// burns frames without making the UI smoother. Coalesce them to a stable
// frame budget while still keeping every sample in the state.
func (a *App) paintTraffic() {
	a.paintMu.Lock()
	if time.Since(a.lastTrafficPaint) < 50*time.Millisecond {
		a.paintMu.Unlock()
		return
	}
	a.lastTrafficPaint = time.Now()
	a.paintMu.Unlock()
	a.invalidateWindows()
}

func (a *App) paintConnections() {
	a.paintMu.Lock()
	if time.Since(a.lastConnPaint) < 120*time.Millisecond {
		a.paintMu.Unlock()
		return
	}
	a.lastConnPaint = time.Now()
	a.paintMu.Unlock()
	a.invalidateWindows()
}

func (a *App) invalidateWindows() {
	a.invalidate()
	if a.floating != nil {
		a.floating.Invalidate()
	}
}

func (a *App) trackConnRates(conns []core.Connection) {
	now := time.Now()
	a.mu.Lock()
	if a.connRates == nil {
		a.connRates = make(map[string]connRate, len(conns))
	}
	seen := make(map[string]struct{}, len(conns))
	for _, c := range conns {
		seen[c.ID] = struct{}{}
		r := connRate{up: c.Upload, down: c.Download, at: now}
		if prev, ok := a.connRates[c.ID]; ok {
			if dt := now.Sub(prev.at).Seconds(); dt > 0 {
				if c.Upload >= prev.up {
					r.upRate = float64(c.Upload-prev.up) / dt
				}
				if c.Download >= prev.down {
					r.downRate = float64(c.Download-prev.down) / dt
				}
			}
		}
		a.connRates[c.ID] = r
	}
	// Drop rates for connections that have closed instead of replacing the
	// whole map every poll.
	for id := range a.connRates {
		if _, ok := seen[id]; !ok {
			delete(a.connRates, id)
		}
	}
	a.mu.Unlock()
}

func (a *App) connRateFor(id string) (float64, float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, ok := a.connRates[id]
	if !ok {
		return 0, 0
	}
	return r.upRate, r.downRate
}

type connRate struct {
	up, down         int64
	at               time.Time
	upRate, downRate float64
}
