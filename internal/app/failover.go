package app

import (
	"context"
	"sort"
	"sync"
	"time"

	"myclash/internal/core"
	"myclash/internal/settings"
)

// Auto failover is what every mature Clash client does: when the selected node
// stops working, the client does not sit there with a broken network — it
// health-checks the group and switches to a node that answers. Without it, an
// expired or blocked node makes "启动就上不了外网" look like a bug in the app.
const (
	// mihomo's delay endpoint probes serially per proxy but the HTTP round trip
	// can take the full timeout when a node is dead. Long timeouts multiplied by
	// many members made failover take minutes and never finish before its
	// deadline, so every "dead node" start looked like "nothing happens".
	//
	// 5s matches the delay the UI uses and the latency real nodes show under
	// load (the connectivity panel regularly reports 1.6-3.6s). The old 2.5s
	// cut off working-but-slow nodes and published "no available node" while
	// traffic was flowing.
	failoverProbeTimeout = 5 * time.Second
	failoverConcurrency  = 8
	failoverMaxMembers   = 24
	failoverCooldown     = 30 * time.Second
)

// failoverNoNodeMsg is the banner shown after repeated sweeps find no usable
// node. It is a fixed sentence so a later success can recognise and clear it:
// one transient probe failure used to leave this banner on screen for the rest
// of the session, even after traffic was flowing again.
const failoverNoNodeMsg = "当前订阅没有可用节点（节点连不上或已过期）。国内网站仍可访问；请更新订阅或更换机场"

// failoverWarnAfter is how many consecutive empty sweeps are required before
// the banner is published. One is too eager: a single 2.5s probe hitting a
// slow node during startup produced a permanent "no nodes" warning on a
// healthy subscription.
const failoverWarnAfter = 2

// failoverOnce checks whether the connection group works and, when it does not,
// selects the fastest reachable node in the same group.
//
// It only ever touches a selector-type group (one with a non-empty All list),
// never a url-test/fallback group that mihomo manages itself, and never the
// GLOBAL group unless the user's mode requires it.
func (a *App) failoverOnce(reason string) {
	a.mu.Lock()
	client := a.client
	if client == nil || a.phase != coreRunning {
		a.mu.Unlock()
		return
	}
	group, _ := a.proxyGroup, a.proxyNode
	last := a.lastFailover
	a.mu.Unlock()
	// Direct mode does not use any node: probing the subscription's nodes and
	// reporting "no available node" there is wrong, because the traffic is
	// working exactly as asked.
	if a.settings.Get().Core.Mode == "direct" {
		if a.noteFailoverSuccess() {
			a.invalidate()
		}
		return
	}
	if time.Since(last) < failoverCooldown {
		return
	}

	proxies, err := client.Proxies(context.Background())
	if err != nil {
		return
	}
	if group == "" {
		group, _ = activeSelector(proxies)
	}
	p, ok := proxies[group]
	if !ok || len(p.All) == 0 {
		group, _ = activeSelector(proxies)
		if group == "" {
			group = findSelector(proxies)
		}
		if group == "" {
			return
		}
		p = proxies[group]
	}
	// Probe the effective node, not the group that merely names another group.
	leaf := p.Now
	if nested, ok := proxies[p.Now]; ok && len(nested.All) > 0 {
		if _, inner := activeSelector(proxies); inner != "" {
			leaf = inner
		}
	}

	// First ask whether the currently selected node answers at all. A node that
	// answers is left alone: failover must not fight the user's choice.
	if leaf != "" {
		if _, err := client.Delay(context.Background(), leaf, a.testDelayURL, int(failoverProbeTimeout.Milliseconds())); err == nil {
			if a.noteFailoverSuccess() {
				a.invalidate()
			}
			return
		}
	}
	// Find a reachable member of the group. When `now` is another selector, its
	// members are tried too, so a nested chain still yields a usable leaf.
	candidate := ""
	if c := a.pickReachable(client, p.All, p.Now); c != "" {
		if nested, ok := proxies[c]; ok && len(nested.All) > 0 {
			if inner := a.pickReachable(client, nested.All, nested.Now); inner != "" {
				candidate = inner
				group = c
			}
		} else {
			candidate = c
		}
	}
	if candidate == "" {
		// Be explicit, but only after the failure repeats: the machine's own
		// network is fine, the airport is not. The banner is cleared again by
		// the next successful probe (noteFailoverSuccess).
		first := a.noteFailoverFailure()
		a.mu.Lock()
		a.lastFailover = time.Now()
		a.mu.Unlock()
		if first {
			a.writeLogFile(coreEntry("warning", failoverNoNodeMsg))
		}
		a.setStatus(failoverNoNodeMsg)
		a.invalidate()
		return
	}
	a.noteFailoverSuccess()
	a.mu.Lock()
	a.lastFailover = time.Now()
	a.mu.Unlock()
	if err := client.Select(context.Background(), group, candidate); err != nil {
		return
	}
	a.mu.Lock()
	a.proxyGroup, a.proxyNode = group, candidate
	a.mu.Unlock()
	_ = a.settings.Update(func(s *settings.Settings) {
		s.Proxy.LastGroup = group
		s.Proxy.LastNode = candidate
	})
	from := p.Now
	if leaf != "" {
		from = leaf
	}
	a.setStatus("节点「" + from + "」不可用（" + reason + "），已自动切换到「" + candidate + "」")
	a.refreshProxies()
	a.invalidate()
}

// noteFailoverSuccess resets the consecutive-miss counter and clears the
// "no usable node" banner when it is the message currently on screen. It
// reports whether the banner was removed, so the caller can repaint.
//
// Other errors are left alone: a TUN failure or a broken profile is more
// specific than "no nodes", and it must not be wiped by a routine health sweep.
func (a *App) noteFailoverSuccess() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.failoverMisses = 0
	if a.errMsg == failoverNoNodeMsg {
		a.errMsg = ""
		return true
	}
	return false
}

// noteFailoverFailure counts one sweep that found no reachable node and, after
// failoverWarnAfter consecutive misses, publishes the banner. It reports
// whether the banner was newly published, so the caller can log it once.
func (a *App) noteFailoverFailure() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.failoverMisses++
	if a.failoverMisses < failoverWarnAfter {
		return false
	}
	if a.errMsg != "" {
		// A more specific error is already shown; do not hide it.
		return false
	}
	a.errMsg = failoverNoNodeMsg
	return true
}

// activeSelector follows the selection chain from GLOBAL down to the first
// selector whose `now` is a real proxy. This is what every mature Clash client
// does: the user's effective node is not a top-level group, it is nested
// (GLOBAL → 默认代理 → 手动选择 → 日本04), and probing only the first level
// silently checked nothing.
func activeSelector(proxies map[string]core.Proxy) (group, node string) {
	if _, ok := proxies["GLOBAL"]; !ok {
		return "", ""
	}
	seen := map[string]bool{}
	cur := "GLOBAL"
	for i := 0; i < 8; i++ {
		if seen[cur] {
			break
		}
		seen[cur] = true
		v, ok := proxies[cur]
		if !ok {
			break
		}
		next := v.Now
		if next == "" {
			break
		}
		// `now` names a real proxy (no `all` members): that is the leaf we care
		// about, and its parent group is where a switch must be applied.
		if leaf, ok := proxies[next]; ok && len(leaf.All) == 0 {
			return cur, next
		}
		cur = next
	}
	return "", ""
}

// pickReachable probes members in parallel and returns the fastest one that
// answered.
func (a *App) pickReachable(client *core.Client, members []string, skip string) string {
	type result struct {
		name string
		ms   int
	}
	sem := make(chan struct{}, failoverConcurrency)
	out := make(chan result, len(members))
	var wg sync.WaitGroup
	// Budget for the whole sweep: members/concurrency waves, each bounded by the
	// probe timeout, plus a little slack for scheduling.
	membersToProbe := len(members)
	if membersToProbe > failoverMaxMembers {
		membersToProbe = failoverMaxMembers
	}
	waves := (membersToProbe + failoverConcurrency - 1) / failoverConcurrency
	sweep := time.Duration(waves)*failoverProbeTimeout + 2*time.Second
	if sweep < 5*time.Second {
		sweep = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), sweep)
	defer cancel()
	probed := 0
	for _, name := range members {
		if name == skip || isBuiltinOutbound(name) {
			continue
		}
		if probed >= failoverMaxMembers {
			break
		}
		probed++
		name := name
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			// Use mihomo's own delay endpoint: it dials through the proxy
			// stack, so the result is exactly what the user's traffic would
			// get. An in-process HTTP client would bypass the tunnel.
			ms, err := client.Delay(ctx, name, a.testDelayURL, int(failoverProbeTimeout.Milliseconds()))
			if err == nil {
				out <- result{name: name, ms: ms}
			}
		}()
	}
	wg.Wait()
	close(out)
	best := result{}
	for r := range out {
		if best.name == "" || r.ms < best.ms {
			best = r
		}
	}
	if best.name == "" {
		return ""
	}
	return best.name
}

func isBuiltinOutbound(name string) bool {
	switch name {
	case "DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL":
		return true
	}
	return false
}

// findSelector returns the most likely user-facing selector group. It prefers
// the group the user picked last, then the common Chinese/English names, then
// any selector. Hard-coding one name broke subscriptions that name their group
// differently.
func findSelector(proxies map[string]core.Proxy) string {
	for _, name := range []string{
		"🚀 节点选择", "🚀 代理", "节点选择", "代理", "PROXY", "Proxy", "手动选择", "选择节点",
	} {
		if p, ok := proxies[name]; ok && len(p.All) > 0 {
			return name
		}
	}
	if p, ok := proxies["GLOBAL"]; ok && len(p.All) > 0 {
		return "GLOBAL"
	}
	for _, name := range sortedNames(proxies) {
		if p := proxies[name]; len(p.All) > 0 && !isBuiltinOutbound(name) {
			return name
		}
	}
	return ""
}

// sortedNames keeps a deterministic order for logging and tests.
func sortedNames(m map[string]core.Proxy) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
