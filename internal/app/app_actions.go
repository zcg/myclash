package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"myclash/internal/config"
	"myclash/internal/core"
	"myclash/internal/platform"
	"myclash/internal/settings"
	"myclash/internal/ui/acrylic"
)

func (a *App) applyMode(idx int) {
	modes := []string{"rule", "global", "direct"}
	if idx < 0 || idx >= len(modes) {
		return
	}
	mode := modes[idx]
	previous := a.settings.Get().Core.Mode
	if err := a.settings.Update(func(s *settings.Settings) { s.Core.Mode = mode }); err != nil {
		// The widget already moved *a.modeIdx; put the segment back where the
		// core still is, or the UI claims a mode the core never applied.
		a.mu.Lock()
		a.modeIdx = modeIndex(previous)
		a.mu.Unlock()
		a.setError(err)
		a.invalidate()
		return
	}
	a.mu.Lock()
	host := a.host
	client := a.client
	gen := a.coreGen
	a.modeIdx = modeIndex(mode)
	a.mu.Unlock()
	if host == nil {
		// No core yet: the choice is persisted and the next start reads it from
		// settings, so say so instead of leaving the user to guess.
		a.setStatus("模式已保存为" + modeLabel(mode) + "，启动内核后生效")
		a.refreshTrayMenu()
		a.invalidate()
		return
	}
	go func() {
		ctx := context.Background()
		if err := host.SetMode(ctx, mode); err != nil {
			// The core rejected the change (stopped, wedged). Keep the saved
			// intent for the next start, but do not leave the segment showing a
			// mode this core is not in.
			_ = a.settings.Update(func(s *settings.Settings) { s.Core.Mode = previous })
			a.mu.Lock()
			a.modeIdx = modeIndex(previous)
			a.mu.Unlock()
			a.setError(err)
			a.invalidate()
			return
		}
		if client != nil {
			// Existing sessions keep the proxy they were opened with. Switching
			// to direct changes the decision only for connections accepted
			// afterwards, while a browser reuses keep-alive connections for
			// minutes: the user sees "直连" selected and traffic still going
			// through the node. Drop them so every following request is routed
			// by the new mode.
			_ = client.CloseAllConnections(ctx)
			// Verify what the core really reports. The UI state is an intent;
			// the core is the authority, and the two diverging silently is
			// exactly the "切了没用" report.
			if cfg, err := client.Configs(ctx); err == nil && cfg.Mode != "" && cfg.Mode != mode {
				a.writeLogFile(coreEntry("warning",
					fmt.Sprintf("切换模式后内核报告 %s，与请求的 %s 不一致", cfg.Mode, mode)))
			}
			// The strategy group's selection is stored in mihomo's cache, but
			// the UI keeps showing the old node unless the snapshot is
			// refreshed.
			if proxies, err := client.Proxies(ctx); err == nil {
				a.mu.Lock()
				if a.coreGen == gen {
					a.state.SetProxies(proxies)
				}
				a.mu.Unlock()
			}
		}
		if a.noteFailoverSuccess() {
			a.invalidate()
		}
		a.updateUI(func() {
			a.state.SetMode(mode)
			a.invalidate()
		})
		a.setStatus("已切换为" + modeLabel(mode) + "模式，现有连接已断开，新连接按该模式转发")
	}()
	a.refreshTrayMenu()
	a.invalidate()
}

func (a *App) saveSettings() {
	port, err := strconv.Atoi(strings.TrimSpace(a.mixed))
	if err != nil || port < 1 || port > 65535 {
		a.setError(errors.New("混合端口必须是 1–65535"))
		return
	}
	controller, err := strconv.Atoi(strings.TrimSpace(a.controller))
	if err != nil || controller < 1 || controller > 65535 {
		a.setError(errors.New("Controller 端口必须是 1–65535"))
		return
	}
	old := a.settings.Get().Core
	if err := a.settings.Update(func(s *settings.Settings) {
		s.Core.MixedPort = port
		s.Core.ControllerPort = controller
	}); err != nil {
		a.setError(err)
		return
	}
	s := a.settings.Get()
	acrylic.SetAppearance(s.UI.Theme)
	if a.win != nil {
		a.invalidate()
	}
	if (port != old.MixedPort || controller != old.ControllerPort) && a.state.View().Started {
		a.restartCore()
	}
	a.mu.Lock()
	a.status = "设置已保存"
	a.mu.Unlock()
}

func (a *App) addSubscription() {
	url := strings.TrimSpace(a.subURL)
	if url == "" {
		return
	}
	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		return
	}
	a.busy = true
	a.errMsg = ""
	a.mu.Unlock()
	a.invalidate()
	go func() {
		_, err := a.profiles.AddSubscription(context.Background(), "", url)
		a.updateUI(func() {
			a.mu.Lock()
			a.busy = false
			if err != nil {
				a.errMsg = err.Error()
			} else {
				a.subURL = ""
				a.status = "订阅已添加"
			}
			a.mu.Unlock()
		})
		if err == nil && !a.state.View().Started {
			a.startCore()
		}
	}()
}

func (a *App) importProfile() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: a.win,
			Title:  "导入 mihomo YAML",
			Filters: []mygo.FileFilter{{
				Name:       "YAML",
				Extensions: []string{"yaml", "yml"},
			}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		raw, err := os.ReadFile(paths[0])
		if err != nil {
			a.setError(err)
			return
		}
		if _, err := a.profiles.AddLocal(filepath.Base(paths[0]), raw); err != nil {
			a.setError(err)
			return
		}
		a.updateUI(func() {
			a.mu.Lock()
			a.status = "本地配置已导入"
			a.mu.Unlock()
		})
		if !a.state.View().Started {
			a.startCore()
		}
	}()
}

func (a *App) selectProfile(uid string) {
	if err := a.profiles.Select(uid); err != nil {
		a.setError(err)
		return
	}
	a.restartCore()
}

func (a *App) deleteProfile(uid string) {
	if err := a.profiles.Delete(uid); err != nil {
		a.setError(err)
		return
	}
	a.invalidate()
}

func (a *App) syncProfile(uid string) {
	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		return
	}
	a.busy = true
	a.errMsg = ""
	a.mu.Unlock()
	a.invalidate()
	go func() {
		_, err := a.profiles.Sync(context.Background(), uid)
		a.updateUI(func() {
			a.mu.Lock()
			a.busy = false
			if err != nil {
				a.errMsg = err.Error()
			} else {
				a.status = "订阅已同步"
			}
			a.mu.Unlock()
		})
		if err == nil && a.profiles.Selected() == uid && a.state.View().Started {
			a.restartCore()
		}
		a.invalidate()
	}()
}

func (a *App) beginRename(uid, name string) {
	a.renameUID = uid
	a.renameText = name
}

func (a *App) saveRename() {
	if a.renameUID == "" || strings.TrimSpace(a.renameText) == "" {
		return
	}
	if err := a.profiles.Rename(a.renameUID, strings.TrimSpace(a.renameText)); err != nil {
		a.setError(err)
		return
	}
	a.renameUID = ""
	a.renameText = ""
	a.invalidate()
}

func (a *App) duplicateProfile(uid string) {
	if _, err := a.profiles.Duplicate(uid); err != nil {
		a.setError(err)
		return
	}
	a.invalidate()
}

func (a *App) setRuleDisabled(index int, disabled bool) {
	if err := core.SetRuleDisabled(index, disabled); err != nil {
		a.setError(err)
		return
	}
	a.refreshRules()
}

func (a *App) toggleTUN() {
	a.saveTUN()
	if !a.tunEnable {
		a.mu.Lock()
		a.tunGuardRestarts = 0
		a.mu.Unlock()
		// TUN off: the adapter is our resource and must disappear now, not
		// after the next crash is cleaned up by hand.
		a.cleanupTunAdapterAsync("关闭 TUN")
		if a.coreReady() {
			a.restartCore()
		}
		return
	}
	// TUN creates a virtual adapter and rewrites routes, and the core lives in
	// this very process, so it needs the administrator token. The executable
	// asks for it through its manifest, which is the only reliable way on
	// Windows: one UAC confirmation at launch (silent when UAC is at "never
	// notify"), and every run has the token. A runtime relaunch was tried and
	// abandoned: ShellExecute/UAC came back "Access is denied" and left the app
	// in a half state.
	if !platform.IsElevated() {
		a.tunEnable = false
		if err := a.settings.Update(func(s *settings.Settings) { s.TUN.Enable = false }); err != nil {
			a.setError(err)
		}
		a.setError(errors.New("TUN 需要管理员权限：请关闭 myclash，右键以管理员身份运行（或在安装包上确认一次 UAC 授权）"))
		a.invalidate()
		return
	}
	if a.coreReady() {
		a.restartCore()
	} else {
		a.startCore()
	}
}

// isElevated is a seam for tests: CI's Windows runner is elevated, while the
// behaviour under test is "TUN needs the token". Production uses the platform
// check; tests can state the answer instead of inheriting the runner's UAC.
var isElevated = platform.IsElevated

func (a *App) tunActive() bool {
	return a.tunEnable && isElevated()
}

func (a *App) toggleSystemProxy(on bool) {
	if a.sysproxy == nil {
		return
	}
	if on && !a.coreReady() {
		a.systemProxy = false
		// The "先启动内核" message used to appear whenever the core was
		// still starting, which happens on every launch. Distinguish the two
		// states and offer the obvious next step.
		if phase, _ := a.coreStatus(); phase == coreStarting {
			a.setError(errors.New("内核正在启动，请稍候再开启系统代理"))
		} else {
			a.setError(errors.New("内核未运行：先在概览页启动内核，再开启系统代理"))
		}
		return
	}
	s := a.settings.Get()
	if on {
		// Never point the system at a port that does not answer. Setting the
		// proxy first is what turns a dead core into "整台机器断网".
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(s.Core.MixedPort))
		conn, dialErr := net.DialTimeout("tcp", addr, 800*time.Millisecond)
		if dialErr != nil {
			a.systemProxy = false
			a.setError(fmt.Errorf("代理端口 %s 未监听，已取消开启系统代理（避免断网）", addr))
			return
		}
		_ = conn.Close()
		// Keep the ORIGINAL snapshot when we already own the setting. Taking a
		// new one on a re-enable (port change, PAC switch, restart) captured
		// our own 127.0.0.1 setting as "the original", so turning the proxy
		// off left the machine pointed at a dead port.
		if !a.proxyOwned {
			snap, err := a.sysproxy.Snapshot()
			if err != nil {
				a.systemProxy = false
				a.setError(err)
				return
			}
			a.proxySnapshot = snap
		}
		if err := a.saveProxySnapshot(s.Core.MixedPort); err != nil {
			a.setError(err)
		}
		if s.Proxy.Mode == "pac" {
			pac, ok := a.sysproxy.(platform.PACProxy)
			if !ok {
				a.systemProxy = false
				a.setError(platform.ErrUnsupported)
				return
			}
			pacURL, err := a.startPAC()
			if err != nil {
				a.systemProxy = false
				a.setError(err)
				return
			}
			if err := pac.EnablePAC(pacURL); err != nil {
				a.stopPAC()
				a.systemProxy = false
				a.setError(err)
				return
			}
		} else if err := a.sysproxy.Enable("127.0.0.1", s.Core.MixedPort, s.Proxy.Bypass); err != nil {
			a.systemProxy = false
			a.setError(err)
			return
		}
	} else if a.proxyOwned {
		if err := a.sysproxy.Restore(a.proxySnapshot); err != nil {
			a.setError(err)
		}
		a.clearProxySnapshot()
		a.stopPAC()
	} else if err := a.sysproxy.Disable(); err != nil {
		a.systemProxy = true
		a.setError(err)
		return
	} else {
		a.stopPAC()
	}
	a.systemProxy = on
	a.proxyOwned = on
	if err := a.settings.Update(func(s *settings.Settings) { s.Proxy.SystemEnabled = on }); err != nil {
		a.setError(err)
	}
	a.refreshTrayMenu()
	a.invalidate()
}

func (a *App) restoreSystemProxy() {
	if a.sysproxy == nil {
		return
	}
	if err := a.sysproxy.Restore(a.proxySnapshot); err != nil {
		a.setError(err)
		return
	}
	a.clearProxySnapshot()
	a.stopPAC()
	a.systemProxy = false
	a.proxyOwned = false
	_ = a.settings.Update(func(s *settings.Settings) { s.Proxy.SystemEnabled = false })
	a.refreshTrayMenu()
	a.invalidate()
}

func (a *App) saveDNS() {
	nameservers := splitList(a.dnsNameservers)
	fallback := splitList(a.dnsFallback)
	if err := a.settings.Update(func(s *settings.Settings) {
		s.DNS.Enable = a.dnsEnable
		s.DNS.Listen = strings.TrimSpace(a.dnsListen)
		s.DNS.EnhancedMode = []string{"normal", "fake-ip"}[clampIdx(a.dnsModeIdx, 2)]
		s.DNS.Nameserver = nameservers
		s.DNS.Fallback = fallback
		s.DNS.FakeIPRange = strings.TrimSpace(a.dnsFakeIPRange)
	}); err != nil {
		a.setError(err)
		return
	}
	a.mu.Lock()
	a.status = "DNS 设置已保存"
	a.mu.Unlock()
	if a.state.View().Started {
		a.restartCore()
	}
}

func splitList(v string) []string {
	fields := strings.FieldsFunc(v, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ' '
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func (a *App) saveOverride() {
	current, ok := a.profiles.CurrentMeta()
	if !ok || a.override == nil {
		return
	}
	text := a.override.Buffer.String()
	if err := a.profiles.SaveOverride(current.UID, []byte(text)); err != nil {
		a.setError(err)
		return
	}
	// Validate the merge before claiming success. A broken override used to
	// be saved happily and only failed at the next core start, which looked
	// like the save itself had not worked.
	status := "覆写已保存"
	if len(strings.TrimSpace(text)) > 0 {
		if base, err := a.profiles.Raw(current.UID); err == nil {
			if _, err := config.Merge(base, []byte(text)); err != nil {
				a.setError(fmt.Errorf("YAML 覆写语法有误（已保存，但不会生效）: %w", err))
			} else {
				status = "覆写已保存并校验通过"
			}
		}
	}
	a.mu.Lock()
	a.status = status
	a.mu.Unlock()
	if a.profiles.Selected() == current.UID && a.state.View().Started {
		a.restartCore()
	} else {
		a.invalidate()
	}
}

func (a *App) saveScriptOverride() {
	if a.overrideScript == nil {
		return
	}
	if err := a.profiles.SaveScriptGlobal(a.overrideScript.Buffer.String()); err != nil {
		a.setError(err)
		return
	}
	a.mu.Lock()
	a.status = "脚本覆写已保存（对所有订阅生效）"
	a.mu.Unlock()
	if a.state.View().Started {
		a.restartCore()
	} else {
		a.invalidate()
	}
}

func (a *App) saveBypass() {
	parts := splitList(a.bypass)
	if len(parts) == 0 {
		parts = []string{"<local>", "127.*"}
	}
	if err := a.settings.Update(func(s *settings.Settings) { s.Proxy.Bypass = parts }); err != nil {
		a.setError(err)
		return
	}
	a.bypass = strings.Join(parts, ";")
	if a.systemProxy {
		_ = a.sysproxy.Enable("127.0.0.1", a.settings.Get().Core.MixedPort, parts)
	}
	a.invalidate()
}

func (a *App) applyAdvanced() {
	modes := []string{"off", "strict", "always"}
	if err := a.settings.Update(func(s *settings.Settings) {
		s.Advanced.UnifiedDelay = a.unifiedDelay
		s.Advanced.TCPConcurrent = a.tcpConcurrent
		s.Advanced.FindProcessMode = modes[clampIdx(a.findProcessIdx, 3)]
		s.Advanced.Fingerprint = strings.TrimSpace(a.fingerprint)
		s.Advanced.InterfaceName = strings.TrimSpace(a.iface)
		s.Advanced.RoutingMark = atoiSafe(a.routingMark)
	}); err != nil {
		a.setError(err)
		return
	}
	if a.state.View().Started {
		a.restartCore()
	}
}

func (a *App) applyLogLevel(idx int) {
	levels := []string{"info", "debug", "warning", "error"}
	level := levels[clampIdx(idx, len(levels))]
	if err := a.settings.Update(func(s *settings.Settings) { s.Core.LogLevel = level }); err != nil {
		a.setError(err)
		return
	}
	if a.state.View().Started {
		a.restartCore()
	}
}

func (a *App) closeConnection(id string) {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return
	}
	go func() {
		if err := client.CloseConnection(a.ctx, id); err != nil {
			a.setError(err)
		}
	}()
}

func (a *App) toggleConnPaused() {
	if a.connPaused {
		a.connPaused = false
		a.frozenConns = nil
		a.invalidateConnCache()
		return
	}
	// View() returns read-only immutable slices; SetConnections replaces the
	// slice on the next poll rather than mutating it, so retaining it is safe
	// and avoids a second full copy while paused.
	a.frozenConns = a.state.View().Connections
	a.connFrozenVersion++
	a.connPaused = true
	a.invalidateConnCache()
}
