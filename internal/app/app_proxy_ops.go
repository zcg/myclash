package app

import (
	"context"
	"fmt"
	"sync"

	"myclash/internal/core"
	"myclash/internal/settings"
)

func (a *App) focusProxy(group, name string) {
	if name == "" {
		if p, ok := a.state.View().Proxies[group]; ok {
			name = p.Now
		}
	}
	a.mu.Lock()
	a.proxyGroup, a.proxyNode = group, name
	a.mu.Unlock()
	if name != "" {
		go a.persistProxy(group, name)
	}
	a.invalidate()
}

func (a *App) persistProxy(group, name string) {
	_ = a.settings.Update(func(s *settings.Settings) {
		s.Proxy.LastGroup = group
		s.Proxy.LastNode = name
	})
}

func (a *App) selectProxy(group, name string) {
	a.mu.Lock()
	client := a.client
	oldGroup, oldNode := a.proxyGroup, a.proxyNode
	a.proxyGroup, a.proxyNode = group, name
	a.mu.Unlock()
	if client == nil {
		return
	}
	go a.persistProxy(group, name)
	// Show the choice immediately; the REST call catches up in a moment.
	a.invalidate()
	go func() {
		if err := client.Select(context.Background(), group, name); err != nil {
			a.mu.Lock()
			a.proxyGroup, a.proxyNode = oldGroup, oldNode
			a.mu.Unlock()
			a.setError(err)
			a.invalidate()
			return
		}
		go a.persistProxy(group, name)
		// A manual choice is the strongest evidence that the node works: clear
		// the "no usable node" banner immediately instead of waiting for the
		// next health sweep.
		if a.noteFailoverSuccess() {
			a.invalidate()
		}
		a.refreshProxies()
	}()
}

func (a *App) delayFor(name string) (int, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ms, ok := a.delays[name]
	return ms, ok
}

func (a *App) delayErrFor(name string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	msg, ok := a.delayErrs[name]
	return msg, ok
}

func (a *App) testDelay(name string) {
	a.mu.Lock()
	client := a.client
	testURL := a.testDelayURL
	a.mu.Unlock()
	if client == nil {
		return
	}
	go a.probeDelay(client, name, testURL)
}

func (a *App) probeDelay(client *core.Client, name, testURL string) {
	a.mu.Lock()
	gen := a.coreGen
	a.mu.Unlock()
	ms, err := client.Delay(context.Background(), name, testURL, 5000)
	a.updateUI(func() {
		a.mu.Lock()
		// A restart changes coreGen; a result from the previous core names nodes
		// that may no longer exist and must not overwrite the new view.
		if a.coreGen != gen {
			a.mu.Unlock()
			return
		}
		if err != nil {
			a.delayErrs[name] = "超时"
			delete(a.delays, name)
			a.status = fmt.Sprintf("%s 延迟测试失败", name)
		} else {
			a.delays[name] = ms
			delete(a.delayErrs, name)
			a.status = fmt.Sprintf("%s 延迟 %d ms", name, ms)
		}
		a.mu.Unlock()
	})
}

func (a *App) testGroupDelay(group string) {
	a.mu.Lock()
	client := a.client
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
		members := proxies[group].All
		sem := make(chan struct{}, 8)
		var wg sync.WaitGroup
		for _, member := range members {
			member := member
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				a.probeDelay(client, member, a.testDelayURL)
			}()
		}
		wg.Wait()
		a.updateUI(func() { a.status = group + " 延迟测试完成" })
	}()
}
