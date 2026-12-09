package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"myclash/internal/config"
	"myclash/internal/core"
	"myclash/internal/i18n"
	"myclash/internal/platform"
	"myclash/internal/settings"
	"myclash/internal/ui/acrylic"
)

func writeInstancePID(path string) {
	_ = os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())), 0o600)
}

// Run starts the application.
//
// Startup order matters:
//
//  1. Contact a running instance first. If it answers, it raises its window
//     and this process exits, so a second copy can never fight over the mixed
//     port, the system proxy or the TUN adapter.
//  2. If it is alive but does not answer, it is a zombie that still holds the
//     mixed port, the system proxy and the TUN adapter. Retire it (it is
//     verified to be this exact executable) and record why, so the user is
//     never left with a silent second copy and no network.
//  3. Only then take MyGo's single-instance lock and start.
//
// One instance, always. A newer launch hands its command line to the running
// instance (which raises its window) and exits. There is no code path that
// skips this: two copies mean two cores, two system-proxy writers and the
// "上不了网" state this app spent a long time escaping.
func Run() error {
	// Pin the name before the first Path() call: an unpackaged build otherwise
	// derives the data directory from the executable file name, so
	// `myclash-fx.exe` silently uses `%APPDATA%\myclash-fx` and starts from an
	// empty profile list. Users see "配置全没了" and a second instance can run
	// beside the installed app.
	mygo.App.SetName("myclash")
	// Diagnostic/support override. It also lets a test start the real binary
	// against a throwaway directory without touching the user's profiles or
	// system proxy.
	if override := os.Getenv("MYCLASH_USER_DATA"); override != "" {
		mygo.App.SetPath(mygo.PathUserData, override)
	}
	dir, dirErr := mygo.App.Path(mygo.PathUserData)
	traceStartup(dir, "run-begin")

	// `--elevated-handover <pid>`: this is the elevated copy taking over from
	// an unelevated one. It must wait for that PID to exit, otherwise MyGo
	// forwards its command line back to the dying process and both copies can
	// end up owning the mixed port.
	if pid, ok := handoverPID(os.Args[1:]); ok {
		if err := waitForHandover(pid, 20*time.Second); err != nil {
			platform.MessageBox("myclash", err.Error()+"。请稍后重新打开 myclash。")
			return nil
		}
	}
	// `--repair-data-dir` is the elevated copy that fixes the DACL damage an
	// older build left behind. It waits for the requesting process above, then
	// repairs and continues as a normal (elevated) launch.
	if hasFlag(os.Args[1:], "--repair-data-dir") && dirErr == nil {
		if err := platform.ResetDataDirACL(dir); err != nil {
			platform.InfoBox("myclash 数据目录权限修复失败", err.Error())
			return err
		}
		traceStartup(dir, "acl-repaired")
	}

	traceStartup(dir, "before-instance-check")
	if dirErr == nil {
		switch reply, pid, err := contactInstance(dir); {
		case err == nil && reply == instanceAnswered:
			return nil
		case err == nil && reply == instanceWedged:
			retireWedgedInstance(dir, pid)
		}
	}
	// MyGo's RequestSingleInstanceLock waits indefinitely while another instance
	// holds the lock. That is right for a relaunch, but it makes a wedged
	// instance look like "double-click does nothing". Wait with a bound; if the
	// lock does not free up, ask before replacing the old process.
	lockDone := make(chan bool, 1)
	go func() { lockDone <- mygo.App.RequestSingleInstanceLock() }()
	select {
	case ok := <-lockDone:
		if !ok {
			return nil
		}
	case <-time.After(instanceLockWait):
		// The other instance holds the lock without answering. This runs before
		// MyGo's event loop exists, so the system MessageBox is used instead of
		// mygo.Dialog.
		if !platform.MessageBox("myclash 启动被阻塞",
			"上一个 myclash 进程还在运行，但没有响应单实例锁。这通常是它卡在退出或内核关闭上。选择「是」结束旧进程并继续，选择「否」保持现状。") {
			return nil
		}
		if dirErr == nil {
			if reply, pid, err := contactInstance(dir); err == nil && reply == instanceWedged {
				retireWedgedInstance(dir, pid)
			}
		}
		select {
		case ok := <-lockDone:
			if !ok {
				return nil
			}
		case <-time.After(10 * time.Second):
			return errors.New("上一个 myclash 进程未能释放单实例锁，请到任务管理器结束后重试")
		}
	}
	traceStartup(dir, "lock-acquired")
	rootCtx, rootCancel := context.WithCancel(context.Background())
	a := &App{
		state:      core.NewState(),
		router:     ui.NewRouter("/overview"),
		side:       "overview",
		ctx:        rootCtx,
		rootCancel: rootCancel,
		dataDir:    dir,
	}
	if a.repairDataDirOnStartup() {
		return nil
	}
	a.cancel = func() {}
	a.activePage.Store("overview")
	mygo.App.OnSecondInstance(func([]string, string) {
		a.showMainWindow()
	})
	mygo.App.WhenReady(func() {
		traceStartup(dir, "ready-enter")
		a.ready()
		traceStartup(dir, "ready-done")
	})
	traceStartup(dir, "calling-Run")
	err := mygo.App.Run()
	traceStartup(dir, "Run-returned")
	return err
}

func (a *App) ready() {
	defer func() {
		if r := recover(); r != nil {
			if a.dataDir != "" {
				writeStack(a.dataDir, "ready-panic", debug.Stack())
			}
			panic(r)
		}
	}()
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		a.fatal(err)
		return
	}
	a.dataDir = dir
	a.catchFatalSignals()
	// Open the log before anything that can fail. A settings.yaml that does not
	// parse used to return from ready() here with every error path silent (the
	// log file was opened much later), so the app started, showed no window and
	// recorded nothing. Diagnostics must come first.
	a.openLogFile(dir)
	writeInstancePID(filepath.Join(dir, "instance.pid"))
	if err := a.startInstanceServer(dir); err != nil {
		// The control socket is an optimization for later launches, not a
		// reason to refuse to start.
		a.mu.Lock()
		a.status = "实例控制通道不可用：" + err.Error()
		a.mu.Unlock()
	}
	a.loadTrafficHistory(dir)
	// The data directory's ACL is deliberately left exactly as Windows created it.
	//
	// An earlier version "hardened" it on every start by replacing the DACL with one
	// naming the process token user. Under elevation the file owner is
	// BUILTIN\Administrators, and the result was a DACL that granted nobody
	// anything readable: core.log, the selected profile and the override script all
	// came back with an empty ACL, the app could not read its own subscription, and
	// the core failed to start. %APPDATA% is already a per-user directory, so the
	// default ACL is not a real exposure and must not be rewritten.
	// "修复数据目录权限" on the data page is the only manual repair.
	a.settings, err = settings.NewStore(dir)
	if err != nil {
		msg := "设置文件无法读取，已使用默认设置: " + err.Error()
		a.writeLogFile(core.LogEntry{Type: "error", Payload: msg})
		writeStack(dir, "settings-load", []byte(msg))
		a.fatal(err)
		return
	}
	// NewStore repairs an unparsable file (backs it up and starts from
	// defaults); surface that instead of silently discarding the user's setup.
	if loadErr := a.settings.LoadError(); loadErr != nil {
		a.writeLogFile(core.LogEntry{Type: "warning", Payload: "设置文件已重置: " + loadErr.Error()})
		a.settingsReloaded = loadErr
	}
	a.profiles, err = config.NewStore(dir)
	if err != nil {
		msg := "配置文件无法加载: " + err.Error()
		a.writeLogFile(core.LogEntry{Type: "error", Payload: msg})
		writeStack(dir, "profiles-load", []byte(msg))
		a.fatal(err)
		return
	}
	a.sysproxy = platform.NewSysProxy()
	if on, err := a.sysproxy.Enabled(); err == nil {
		a.systemProxy = on
	}
	// A crash leaves our proxy setting behind with no process to restore it.
	// Adopt the persisted snapshot so this launch can put the user's original
	// settings back when it exits.
	if snap, ok := a.loadProxySnapshot(); ok {
		a.adoptPersistedSnapshot(snap)
	}
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		a.forceQuit.Store(true)
		// Stop the core on a worker and reap it after a bounded wait. The
		// windows must close and the process must exit even when mihomo's
		// shutdown is stuck; keeping this on the UI thread is what left the
		// tray icon orphaned with no event loop behind it.
		a.noteExit("before-quit")
		a.beginShutdown()
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		a.finishShutdown()
	})
	mygo.App.OnQuit(func() {
		a.noteExit("quit")
	})
	s := a.settings.Get()
	// Elevation is handled in startCore, right before the core would need it.
	// Keeping it out of ready() means the window always exists: a refused or
	// failed elevation can never leave a headless process behind.
	a.mixed = strconv.Itoa(s.Core.MixedPort)
	a.controller = strconv.Itoa(s.Core.ControllerPort)
	a.modeIdx = modeIndex(s.Core.Mode)

	a.proxyModeIdx = 0
	if s.Proxy.Mode == "pac" {
		a.proxyModeIdx = 1
	}
	a.logLevelIdx = logLevelIndex(s.Core.LogLevel)
	a.themeIdx = themeIndex(s.UI.Theme)
	a.presetIdx = presetIndex(s.UI.Preset)
	a.densityIdx = densityIndex(s.UI.Density)
	a.opacity = s.UI.CardOpacity
	a.bodySize = s.UI.FontSize
	if a.bodySize <= 0 {
		a.bodySize = fontFactorDefault
	}
	a.fontFamily = s.UI.FontFamily
	a.monochromeIcons = s.UI.MonochromeIcons
	a.languageIdx = 0
	if s.App.Language == "zh-CN" {
		a.languageIdx = 1
	} else if s.App.Language == "en" {
		a.languageIdx = 2
	}
	if a.languageIdx == 2 {
		i18n.Set("en")
	} else {
		i18n.Set("zh-CN")
	}
	a.hotkeyShow = s.Hotkeys.Show
	a.hotkeyProxy = s.Hotkeys.SystemProxy
	a.hotkeyTUN = s.Hotkeys.TUN
	a.hotkeyMode = s.Hotkeys.Mode
	a.hotkeyQuit = s.Hotkeys.Quit
	a.proxyGroup = s.Proxy.LastGroup
	a.proxyNode = s.Proxy.LastNode
	a.delays = map[string]int{}
	a.delayErrs = map[string]string{}
	a.speeds = map[string]float64{}
	a.speedErrs = map[string]string{}
	a.proxyExpanded = map[string]bool{}
	a.proxyNameCache = map[string][]string{}
	a.lastProxyNow = map[string]string{}
	a.connRates = map[string]connRate{}
	// Pages cross-fade instead of snapping; springs keep a quick "push"
	// responsive when the user is switching back and forth.
	a.router.Transition = ui.TransitionNone
	a.router.Animation = nil
	a.proxyColsIdx = 3
	a.proxySortIdx = 1
	a.bypass = strings.Join(s.Proxy.Bypass, ";")
	a.dnsEnable = s.DNS.Enable
	a.dnsListen = s.DNS.Listen
	a.dnsNameservers = strings.Join(s.DNS.Nameserver, ", ")
	a.dnsFallback = strings.Join(s.DNS.Fallback, ", ")
	a.dnsFakeIPRange = s.DNS.FakeIPRange
	a.dnsModeIdx = 1
	if s.DNS.EnhancedMode == "normal" {
		a.dnsModeIdx = 0
	}
	a.settingsSection = "general"
	a.logRetentionIdx = logRetentionIndex(s.Logs.Retention)
	a.logMaxMB = s.Logs.MaxSizeMB
	a.webdavURL = s.WebDAV.URL
	a.webdavUser = s.WebDAV.Username
	a.webdavPass = s.WebDAV.Password
	a.logMaxText = strconv.Itoa(a.logMaxMB)
	a.testDelayURL = s.Test.DelayURL
	a.testSpeedURL = s.Test.SpeedURL
	a.openLogFile(dir)
	go a.logMaintenance()
	// Seed the Geo databases from the bundled copies before the core starts.
	// mihomo otherwise downloads them on first start with no deadline, which
	// looks exactly like "starting the core" hanging forever.
	if err := installGeoData(dir); err != nil {
		a.writeLogFile(core.LogEntry{Type: "warning", Payload: "Geo 数据初始化失败: " + err.Error()})
	}
	// mihomo logs its own failures (notably "Start TUN listening error") through
	// logrus, outside the REST log stream. Without this hook those errors went
	// nowhere, which is why a TUN that never came up looked like a silent
	// success.
	core.CaptureLogs(func(level, payload string) {
		e := core.LogEntry{Type: level, Payload: payload}
		a.state.AppendLog(e)
		a.writeLogFile(e)
		// Keep the newest TUN failure separately. The live log window is capped
		// and a busy connection log rolls it over within seconds; when that
		// happened the TUN page could only say "no adapter" although the reason
		// had been logged.
		if level == "error" || level == "warning" {
			lower := strings.ToLower(payload)
			if strings.Contains(lower, "tun") || strings.Contains(lower, "adapter") {
				a.mu.Lock()
				a.lastTUNError = payload
				a.mu.Unlock()
			}
		}
	})
	a.unifiedDelay = s.Advanced.UnifiedDelay
	a.tcpConcurrent = s.Advanced.TCPConcurrent
	a.findProcessIdx = findProcessIndex(s.Advanced.FindProcessMode)
	a.fingerprint = s.Advanced.Fingerprint
	a.iface = s.Advanced.InterfaceName
	a.routingMark = strconv.Itoa(s.Advanced.RoutingMark)
	a.sniffEnable = s.Sniffer.Enable
	a.sniffForceDNS = s.Sniffer.ForceDNSMapping
	a.sniffOverride = s.Sniffer.OverrideDestination
	a.sniffPureIP = s.Sniffer.ParsePureIP
	a.sniffHTTP = s.Sniffer.HTTPPorts
	a.sniffTLS = s.Sniffer.TLSPorts
	a.sniffQUIC = s.Sniffer.QUICPorts
	a.sniffSkip = s.Sniffer.SkipDomain
	a.sniffForce = s.Sniffer.ForceDomain
	a.sniffSkipSrc = s.Sniffer.SkipSrc
	a.sniffSkipDst = s.Sniffer.SkipDst
	a.tunEnable = s.TUN.Enable
	a.tunStackIdx = tunStackIndex(s.TUN.Stack)
	a.tunDevice = s.TUN.Device
	a.tunMTU = s.TUN.MTU
	a.tunAutoRoute = s.TUN.AutoRoute
	a.tunStrictRoute = s.TUN.StrictRoute
	a.tunDNSHijack = s.TUN.DNSHijack
	a.tunAutoDetect = s.TUN.AutoDetect
	// Do NOT probe the TUN adapter here. probeTUNAdapter shells out to
	// PowerShell to read adapter GUIDs, and doing that synchronously inside
	// ready() before the window exists means a slow or wedged shell keeps the
	// UI from ever appearing. The probe runs later, on the core-start path,
	// where a delay only affects a status label.
	a.tunAdapter = tunAdapterInfo{Checked: false}
	a.autoStart = s.App.AutoStartProfile
	a.closeTray = s.App.CloseToTray
	a.askOnClose = s.App.AskOnClose
	a.loadLoginItem()

	a.notifications = s.App.Notifications

	acrylic.SetAppearance(s.UI.Theme)
	a.dark = mygo.Theme.IsDark()
	mygo.Theme.OnUpdated(func() {
		a.dark = mygo.Theme.IsDark()
		a.invalidate()
	})
	// Notifications the user has already seen should not wait in Notification
	// Center after the app comes to the front.
	mygo.App.OnDidBecomeActive(func() { mygo.ClearNotifications() })

	opts := mygo.WindowOptions{
		Title:          "myclash",
		Width:          1180,
		Height:         760,
		MinWidth:       940,
		MinHeight:      600,
		StateKey:       "main",
		TitleBarStyle:  mygo.TitleBarHiddenInset,
		TitleBarHeight: 42,
		Hidden:         mygo.App.WasOpenedAtLogin() || hasArg("--opened-at-login"),
		Content:        ui.View(a.view),
	}
	acrylic.Window(&opts, a.dark, acrylic.NormalizeBlur(effectiveBlur(s.UI.Preset)))
	if s.UI.Preset == "glass" {
		opts.Vibrancy = mygo.VibrancyGlass
	}
	if s.UI.Preset != "solid" {
		opts.BackgroundColor = "#00000000"
	}
	a.win = mygo.NewWindow(opts)
	// Task Scheduler is slow I/O; reconcile after the window exists so startup
	// never waits for schtasks.
	go a.reconcileLoginItem()
	a.uiHidden.Store(opts.Hidden)
	// A minimized window is not painted, so the view heartbeat stops without
	// anything being wrong. The hang watchdog must know the difference.
	a.win.OnMinimize(func() { a.uiMinimized.Store(true) })
	a.win.OnRestore(func() {
		a.uiMinimized.Store(false)
		a.uiBeat.Store(time.Now().UnixNano())
	})
	traceStartup(a.dataDir, "window-created")
	go a.watchUIHang()
	a.win.OnClose(func(e *mygo.CloseEvent) {
		if a.forceQuit.Load() {
			return
		}
		e.PreventDefault()
		// Closing the window never exits the app: a proxy client keeps running
		// in the tray (Clash Verge, v2rayN, Shadowsocks all behave this way).
		// Quitting here used to kill the core and leave the system proxy
		// pointing at a dead port — the "点了叉就退了" complaint.
		//
		// The window's behaviour follows the two settings the user actually
		// sees. Before this, "关闭窗口时保留在托盘" was saved and never read:
		// the window always hid, and the checkbox could not be turned off.
		if a.askOnClose {
			if !a.askCloseAction() {
				e.PreventDefault()
				a.quitApp()
				return
			}
		}
		if !a.closeTray {
			e.PreventDefault()
			a.quitApp()
			return
		}
		a.uiHidden.Store(true)
		a.win.Hide()
	})
	// A destroyed main window can never be shown again. If the platform
	// destroys it anyway, quit instead of leaving a tray icon with nothing to
	// show: that was the "点左键右键都没反应" state.
	mygo.App.OnWindowAllClosed(func() {
		if !a.forceQuit.Load() {
			a.quitApp()
		}
	})
	a.setupTray()
	a.startTrayStateWatch()
	a.registerHotkeys()

	// Start the core when the user asked for it, and also whenever the system
	// proxy was on last time: a system proxy that points at a port nobody
	// listens on takes the whole machine offline, which is exactly the
	// "上不了网，还得去任务管理器杀进程" symptom. Restoring the network is not
	// optional.
	// "启动时自动启用上次配置" is honoured. It defaults to true, so a fresh
	// install still comes up the way a mature Clash client does; a user who
	// unticks it gets a quiet launch and starts the core by hand. The setting
	// used to be saved and never read, so unticking it changed nothing.
	shouldStart := a.autoStart && a.profiles.Selected() != ""
	if shouldStart {
		a.startCore()
	}

	// Re-applying the system proxy is handled by the core start path: it only
	// happens once the core is genuinely serving AND the node actually reaches
	// the internet, and it is skipped otherwise. Do not schedule a blind timer
	// here — that is what pointed the machine at a dead port.
	//
	// The rule is deliberately conservative: only take over the system proxy at
	// launch when the user had it on last time (s.Proxy.SystemEnabled). Merely
	// having a profile must not change the machine's network settings: that is
	// how a working machine ends up offline after opening a client with an
	// expired subscription.
	// A crashed previous run leaves proxy-snapshot.json behind. Restore the
	// machine's original proxy settings first and say so: re-enabling the
	// proxy from a stale setting is what made an expired subscription look like
	// "开机后上不了网" with no explanation.
	go a.recoverAfterCrash()
	if s.Proxy.SystemEnabled && !a.crashedProxy {
		a.mu.Lock()
		a.restoreSystemProxyOnStart = true
		a.mu.Unlock()
	}
	a.startupHealthCheck()
	a.startAutoUpdateCheck()
}

// applyPendingRestore turns the system proxy back on once the core is ready.
// It is called from the start path, never from a timer that guesses at the
// core's state.
func (a *App) applyPendingRestore() {
	a.mu.Lock()
	pending := a.restoreSystemProxyOnStart && a.phase == coreRunning
	a.restoreSystemProxyOnStart = false
	a.mu.Unlock()
	if !pending {
		return
	}
	// Never point the system at a core that cannot route. Clash clients that
	// set the system proxy in this state are exactly why "启动就断网" happens
	// with an expired subscription or a dead node: the local port answers, so
	// Windows assumes the network is fine while nothing reaches the internet.
	// The probe takes seconds, so it runs on a worker, never the UI thread.
	go func() {
		// Give the node a chance first: switch to a reachable node in the same
		// group before deciding the core cannot route. This is the order every
		// mature Clash client uses, and the reverse order caused "启动就上不了网"
		// for a perfectly healthy subscription whose selected node had expired.
		if !a.coreCanReachInternet() {
			a.failoverOnce("启动自检")
			// failoverOnce is asynchronous about its own probe results; give the
			// selection a moment before the final verdict.
			time.Sleep(3 * time.Second)
		}
		if !a.coreCanReachInternet() {
			a.mu.Lock()
			a.errMsg = "内核已启动，但通过当前节点无法访问外网；为避免断网，未自动开启系统代理。请换节点或更新订阅"
			a.mu.Unlock()
			_ = a.settings.Update(func(s *settings.Settings) { s.Proxy.SystemEnabled = false })
			a.invalidate()
			return
		}
		a.mu.Lock()
		a.systemProxy = false
		a.proxyOwned = false
		a.mu.Unlock()
		a.toggleSystemProxy(true)
	}()
}

// fatal reports a startup failure that happens before the main window exists.
//
// A plain setError() was the "process alive, no window" bug: the message went
// to a state field that no visible UI would ever render, the window was never
// created, and the event loop kept running (tray included) with nothing to
// show. The failure has to be visible and it has to end the process.
func (a *App) fatal(err error) {
	if err == nil {
		return
	}
	a.setError(err)
	a.mu.Lock()
	a.forceQuit.Store(true)
	a.mu.Unlock()
	msg := "myclash 启动失败：\n\n" + err.Error() + "\n\n详细信息见日志目录：" + a.dataDir
	writeStack(a.dataDir, "startup-fatal", []byte(err.Error()))
	if a.dataDir != "" {
		a.writeLogFile(core.LogEntry{Type: "error", Payload: "启动失败: " + err.Error()})
	}
	if a.win != nil {
		mygo.App.Quit()
		return
	}
	// Before the event loop has a window, mygo.Dialog is not usable, and a
	// silent exit is indistinguishable from a crash. Release what ready()
	// already took (instance socket, log file, system proxy) so a failed start
	// cannot leave a control socket or a dead proxy behind, then show the
	// system dialog and end the process.
	a.finishShutdown()
	platform.InfoBox("myclash 启动失败", msg)
	go a.exitSoon()
}

// finishShutdown persists what must survive an exit and puts the machine back
// in the state it was before myclash took over.
//
// It is split in two on purpose. The files and the system proxy must be finished
// before the process ends, but removing the Wintun adapter shells out to
// PowerShell/pnputil and can take seconds. Waiting for that on the UI thread is
// what made the window freeze for ~4s on every quit; leaving it out entirely is
// what left ghost adapters behind. So the adapter removal gets its own worker
// with a budget, and the rest is synchronous but local.
func (a *App) finishShutdown() {
	if a.rootCancel != nil {
		a.rootCancel()
	}
	if a.autoUpdateCancel != nil {
		a.autoUpdateCancel()
		a.autoUpdateCancel = nil
	}
	a.flushTrafficHistory()
	a.closeLogFile()
	a.stopPAC()
	a.stopInstanceServer()
	if a.proxyOwned && a.systemProxy && a.sysproxy != nil {
		_ = a.sysproxy.Restore(a.proxySnapshot)
		a.proxyOwned = false
		a.clearProxySnapshot()
	}
	a.systemProxy = false
	// The core is gone by now; the adapter it created must not outlive it.
	//
	// On the normal quit path this runs on a worker: removal shells out to
	// PowerShell and can take seconds, and finishShutdown also runs from
	// OnWillQuit on the UI thread. superviseAdapterCleanup arms the watchdog
	// first, so a wedged PowerShell cannot keep the process alive either.
	if a.forceQuit.Load() && a.quitting.Load() {
		a.superviseAdapterCleanup()
		return
	}
	a.cleanupTunAdapterAsync("退出")
}

// adapterCleanupBudget bounds the adapter removal on the quit path. A clean
// removal is fast; the budget only exists so a wedged PowerShell cannot keep the
// process alive. The watchdog in beginSupervisedQuit is the final backstop.
const adapterCleanupBudget = 6 * time.Second

// superviseAdapterCleanup removes the adapter on a worker while the quit path
// keeps moving. The countdown is armed BEFORE the worker starts, so a helper
// process that never returns cannot delay the exit; the quit watchdog remains the
// final backstop.
func (a *App) superviseAdapterCleanup() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.cleanupTunAdapter("退出")
	}()
	select {
	case <-done:
	case <-time.After(adapterCleanupBudget):
		a.writeLogFile(coreEntry("warning", fmt.Sprintf("清理 TUN 网卡超时（%s），残留设备将在下次启动时清理", adapterCleanupBudget)))
	}
}

// beginShutdown is the first half of quitting: it takes the core down on a
// worker and, importantly, never blocks. OnBeforeQuit runs on the UI thread,
// so waiting there for mihomo is exactly the bug that left the tray icon
// alive with no window and no event loop.
func (a *App) beginShutdown() {
	if a.rootCancel != nil {
		a.rootCancel()
	}
	if a.autoUpdateCancel != nil {
		a.autoUpdateCancel()
		a.autoUpdateCancel = nil
	}
	a.stopCoreAsync()
	a.flushTrafficHistory()
	a.stopPAC()
}

// prepareRestart releases every resource owned by this process before a new
// instance takes over, without risking an unbounded wait. It is used by the
// update/relaunch path where the process is about to end anyway.
func (a *App) prepareRestart() {
	a.beginShutdown()
	a.finishShutdown()
	a.state.SetStarted(false)
	a.systemProxy = false
}

// exitSoon ends the process shortly after the caller returns. It is a last
// resort for paths where the native loop itself is suspect (tray quit, an
// update that already replaced the binary).
func (a *App) exitSoon() {
	go func() {
		time.Sleep(150 * time.Millisecond)
		platform.ForceQuit()
	}()
}

// noteExit records why the process is about to end. It is cheap (one append)
// and turns "the window just disappeared" into an answerable question.
func (a *App) noteExit(reason string) {
	a.writeLogFile(core.LogEntry{Type: "info", Payload: "退出: " + reason})
}

// hasFlag reports whether name is present in args.
func hasFlag(args []string, name string) bool {
	for _, a := range args {
		if a == name {
			return true
		}
	}
	return false
}
