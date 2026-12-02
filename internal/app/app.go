package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"myclash/internal/config"
	"myclash/internal/core"
	"myclash/internal/i18n"
	"myclash/internal/platform"
	"myclash/internal/settings"
	"myclash/internal/ui/acrylic"
	"myclash/internal/ui/format"
)

type connRate struct {
	up, down         int64
	at               time.Time
	upRate, downRate float64
}

type siteResult struct {
	Name string
	OK   bool
	MS   int64
	Err  string
}

// App is the composition root: it owns the window, the core host, the profile
// store and every page's shared state. Pages are methods on *App, so they can
// read state without importing this package.
type App struct {
	dataDir string

	settings *settings.Store
	profiles *config.Store
	state    *core.State
	dark     bool

	host   core.Host
	client *core.Client

	sysproxy      platform.SysProxy
	systemProxy   bool
	proxySnapshot platform.ProxySnapshot
	proxyOwned    bool
	proxyModeIdx  int
	pacServer     *http.Server
	pacURL        string

	win    *mygo.Window
	tray   *mygo.Tray
	router *ui.Router
	side   string
	// activePage mirrors side for background goroutines; side itself is only
	// touched on the UI thread.
	activePage atomic.Value // string

	ctx              context.Context
	cancel           context.CancelFunc
	rootCancel       context.CancelFunc
	streamCancel     context.CancelFunc
	autoUpdateCancel context.CancelFunc

	mu             sync.Mutex
	busy           bool
	phase          corePhase
	coreGen        int
	restartPending bool
	elevating      bool
	instance       *instanceServer
	// pendingRestore is set when the app should re-apply the system proxy
	// after the core becomes ready. Using a flag instead of guessing from
	// timers removes the "请先启动内核" race on launch.
	restoreSystemProxyOnStart bool
	errMsg                    string
	status                    string

	subURL           string
	renameUID        string
	renameText       string
	mixed            string
	controller       string
	modeIdx          int
	logLevelIdx      int
	themeIdx         int
	presetIdx        int
	densityIdx       int
	opacity          float64
	bodySize         float64
	fontFamily       string
	fontChoices      []string
	settingsReloaded error
	zoomApplied      float32
	monochromeIcons  bool
	languageIdx      int
	hotkeyShow       string
	hotkeyProxy      string
	hotkeyTUN        string
	hotkeyMode       string
	hotkeyQuit       string
	settingsSection  string
	bypass           string
	updateBusy       bool
	updateStatus     string
	updateVersion    string
	updateNotes      string
	updateProgress   float64
	autoStart        bool
	notifications    bool
	openAtLogin      bool
	closeTray        bool
	askOnClose       bool
	forceQuit        atomic.Bool
	logFile          *os.File
	logMu            sync.Mutex
	paintMu          sync.Mutex
	lastTrafficPaint time.Time
	lastConnPaint    time.Time

	connState         ui.ListState
	connDetailOpen    bool
	connDetail        core.Connection
	ruleState         ui.ListState
	logState          ui.ListState
	connSearch        string
	ruleSearch        string
	logSearch         string
	logLevelFilter    int
	logRetentionIdx   int
	logMaxMB          int
	logMaxText        string
	webdavURL         string
	webdavUser        string
	webdavPass        string
	testDelayURL      string
	testSpeedURL      string
	siteResults       []siteResult
	siteTesting       bool
	paletteOpen       bool
	paletteQuery      string
	paletteIndex      int
	floating          *mygo.Window
	trafficPath       string
	trafficHistory    []trafficPoint
	trafficView       []trafficPoint // reused read-only snapshot for the traffic page
	lastTrafficSave   time.Time
	lastTrafficFlush  time.Time
	trafficPending    []trafficPoint
	trafficState      ui.ListState
	uwpApps           []platform.UWPApp
	uwpSearch         string
	uwpLoaded         bool
	uwpBusy           bool
	uwpList           ui.ListState
	proxySearch       string
	proxySortIdx      int
	proxyExpanded     map[string]bool
	proxyNameCache    map[string][]string
	proxyCacheGen     int
	proxyColsIdx      int
	proxyLastSearch   string
	proxyGroup        string
	proxyNode         string
	lastProxyNow      map[string]string
	connRates         map[string]connRate
	connSortIdx       int
	scrollProxyGroup  string
	logsPaused        bool
	connPaused        bool
	frozenConns       []core.Connection
	frozenLogs        []core.LogEntry
	override          *editor.State
	overrideUID       string
	overrideMode      int
	overrideScript    *editor.State
	overrideScriptUID string
	baseEdit          *editor.State
	baseUID           string
	dnsName           string
	dnsEnable         bool
	dnsListen         string
	dnsNameservers    string
	dnsFallback       string
	dnsFakeIPRange    string
	dnsModeIdx        int
	unifiedDelay      bool
	tcpConcurrent     bool
	findProcessIdx    int
	fingerprint       string
	iface             string
	routingMark       string
	sniffEnable       bool
	sniffForceDNS     bool
	sniffOverride     bool
	sniffPureIP       bool
	sniffHTTP         string
	sniffTLS          string
	sniffQUIC         string
	sniffSkip         string
	sniffForce        string
	sniffSkipSrc      string
	sniffSkipDst      string
	tunEnable         bool
	tunStackIdx       int
	tunDevice         string
	tunMTU            int
	tunAutoRoute      bool
	tunStrictRoute    bool
	tunDNSHijack      bool
	tunAutoDetect     bool
	tunProxyWasOn     bool
	tunAdapter        tunAdapterInfo
	tunAdapterPresent bool
	tunAdapterGen     int
	lastFailover      time.Time
	delays            map[string]int
	delayErrs         map[string]string
	speeds            map[string]float64
	speedErrs         map[string]string
	proxyProviders    []core.Provider
	ruleProviders     []core.Provider
	proxyProvState    ui.ListState
	ruleProvState     ui.ListState
}

// setPage is called on the UI thread whenever the visible navigation target
// changes. Background pollers read activePage without racing the UI.
func (a *App) setPage(page string) {
	a.side = page
	a.activePage.Store(page)
}

func (a *App) onPage(page string) bool {
	v, _ := a.activePage.Load().(string)
	return v == page
}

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
	a.openAtLogin = mygo.App.OpenAtLogin()

	a.notifications = s.App.Notifications

	acrylic.SetAppearance(s.UI.Theme)
	a.dark = mygo.Theme.IsDark()
	mygo.Theme.OnUpdated(func() {
		a.dark = mygo.Theme.IsDark()
		a.invalidate()
	})

	opts := mygo.WindowOptions{
		Title:          "myclash",
		Width:          1180,
		Height:         760,
		MinWidth:       940,
		MinHeight:      600,
		StateKey:       "main",
		TitleBarStyle:  mygo.TitleBarHiddenInset,
		TitleBarHeight: 42,
		Hidden:         mygo.App.WasOpenedAtLogin(),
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
	traceStartup(a.dataDir, "window-created")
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
		// With "ask on close" enabled the user gets a choice; otherwise the
		// window simply hides and the tray menu has the explicit quit.
		if a.askOnClose {
			if !a.askCloseAction() {
				e.PreventDefault()
				a.quitApp()
				return
			}
		}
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
	a.registerHotkeys()

	// Start the core when the user asked for it, and also whenever the system
	// proxy was on last time: a system proxy that points at a port nobody
	// listens on takes the whole machine offline, which is exactly the
	// "上不了网，还得去任务管理器杀进程" symptom. Restoring the network is not
	// optional.
	// Always bring the selected profile up at launch, the way every mature
	// Clash client does. Gating this on "auto_start_profile" made a fresh
	// launch look broken: no listener, no proxy, no network, and the reason
	// buried in settings.
	shouldStart := a.profiles.Selected() != ""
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
	if s.Proxy.SystemEnabled {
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
// in the state it was before myclash took over. It is safe to call more than
// once: normal quits call it from OnWillQuit, while forced exits call it
// before terminating the process.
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
	a.cleanupTunAdapter("退出")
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

func (a *App) view(c *ui.Context) {
	p := acrylic.For(a.dark)
	// Keep the component library's own text on the same scale as the pages,
	// otherwise buttons and chips stay 12.5px while paragraphs grow and the UI
	// looks like two different type sizes were pasted together.
	acrylic.SetTextScale(a.fontFactor())
	c.SetTheme(a.uiTheme(p))
	s := a.settings.Get()
	if s.UI.Preset == "solid" {
		acrylic.Ground(c, p)
	} else if s.UI.Preset == "glass" && !c.Vibrancy() {
		// Platform without a system material: use the in-app glass shader,
		// otherwise this preset would collapse to a flat transparent window.
		c.Root().Material(glass.Glass{Style: glass.Regular})
	} else {
		c.Root().Background(ui.Transparent)
	}
	// No window zoom. Zooming rebuilt the whole layout before each frame, made
	// the window appear to come apart while the slider moved, and crashed at
	// least once; it is also a control almost no desktop app offers. Text size
	// is handled per element instead (see fs()), which is what people actually
	// want when the UI "looks small".
	if c.Zoom() != 1 {
		c.SetZoom(1)
	}

	bar := c.TitleBar()
	topH := bar.Bottom
	if topH < 38 {
		topH = 38
	}
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Height(topH).Gap(10).AlignItems(ui.Center).
			Padding(0, bar.Right+12, 0, bar.Left+14).DragWindow().
			BorderWidth(0, 0, 1, 0).BorderColor(p.Hairline).Children(func() {
			ui.Text(c, "myclash").FontSize(a.fs(14)).Bold()
			ui.Text(c, "原生代理客户端").FontSize(a.fs(11)).TextColor(p.InkSubtle)
			ui.Spacer(c)
			s := a.state.View()
			if s.Started {
				acrylic.Chip(c, p, "运行中", p.Success)
			} else {
				acrylic.Chip(c, p, "已停止", p.InkSubtle)
			}
			if s.Mode != "" {
				acrylic.Chip(c, p, modeLabel(s.Mode), p.InkSubtle)
			}
			if a.tunEnable {
				acrylic.Chip(c, p, "TUN", p.Accent)
			}
			if platform.IsElevated() {
				acrylic.Chip(c, p, "管理员", p.Success)
			}
		})

		ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
			a.sidebar(c, p)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Scroll(c).Fill().Background(ui.Transparent).Clip().Gap(a.gap()).Padding(a.pagePad()).Children(func() {
					a.router.View(c, func(r *ui.Route) {
						switch {
						case r.Match("/overview"):
							r.Title("概览")
							a.pageOverview(c, p)
						case r.Match("/proxies"):
							r.Title("代理")
							a.pageProxies(c, p)
						case r.Match("/profiles"):
							r.Title("配置")
							a.pageProfiles(c, p)
						case r.Match("/connections"):
							r.Title("连接")
							a.pageConnections(c, p)
						case r.Match("/traffic"):
							r.Title("流量")
							a.pageTraffic(c, p)
						case r.Match("/rules"):
							r.Title("规则")
							a.pageRules(c, p)
						case r.Match("/logs"):
							r.Title("日志")
							a.pageLogs(c, p)
						case r.Match("/override"):
							r.Title("覆写")
							a.pageOverride(c, p)
						case r.Match("/resources"):
							r.Title("资源")
							a.pageResources(c, p)
						case r.Match("/tun"):
							r.Title("TUN")
							a.pageTUN(c, p)
						case r.Match("/dns"):
							r.Title("DNS")
							a.pageDNS(c, p)
						case r.Match("/sniffer"):
							r.Title("嗅探")
							a.pageSniffer(c, p)
						case r.Match("/uwp"):
							r.Title("UWP 回环")
							a.pageUWP(c, p)
						case r.Match("/sysproxy"):
							r.Title("系统代理")
							a.pageSysProxy(c, p)
						case r.Match("/settings"):
							r.Title("设置")
							a.pageSettings(c, p)
						default:
							ui.Text(c, "页面不存在")
						}
					})
				})
				a.statusStrip(c, p)
			})
		})
	})
	a.commandPalette(c, p)
}

func (a *App) statusStrip(c *ui.Context, p acrylic.Palette) {
	s := a.state.View()
	ui.Row(c).Height(30).Background(ui.Transparent).Padding(0, 24).Gap(14).AlignItems(ui.Center).
		BorderWidth(1, 0, 0, 0).BorderColor(p.Hairline).Children(func() {
		ui.Textf(c, "↓ %s", format.Rate(s.Down)).FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Textf(c, "↑ %s", format.Rate(s.Up)).FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Textf(c, "连接 %d", len(s.Connections)).FontSize(a.fs(11)).TextColor(p.InkSubtle)
		// Show the process's real memory (what Task Manager reports), falling
		// back to the core's own counter where the OS figure is unavailable.
		if mem := formatMemory(s.Memory); mem != "" {
			ui.Textf(c, "内存 %s", mem).FontSize(a.fs(11)).TextColor(p.InkSubtle)
		}
		ui.Spacer(c)
		a.mu.Lock()
		status := a.status
		a.mu.Unlock()
		if status != "" {
			ui.Text(c, status).FontSize(a.fs(11)).TextColor(p.InkSubtle)
		}
	})
}

func modeLabel(mode string) string {
	switch mode {
	case "global":
		return "全局"
	case "direct":
		return "直连"
	default:
		return "规则"
	}
}
func (a *App) options() config.Options {
	s := a.settings.Get()
	return config.Options{
		MixedPort:      s.Core.MixedPort,
		ControllerPort: s.Core.ControllerPort,
		Mode:           s.Core.Mode,
		LogLevel:       s.Core.LogLevel,
		AllowLAN:       s.Core.AllowLAN,
		IPv6:           s.Core.IPv6,
		DNS: config.DNSOptions{
			Enable:       s.DNS.Enable,
			Listen:       s.DNS.Listen,
			EnhancedMode: s.DNS.EnhancedMode,
			IPv6:         s.DNS.IPv6,
			Nameserver:   s.DNS.Nameserver,
			Fallback:     s.DNS.Fallback,
			FakeIPRange:  s.DNS.FakeIPRange,
		},
		Advanced: config.AdvancedOptions{
			UnifiedDelay:    a.unifiedDelay,
			TCPConcurrent:   a.tcpConcurrent,
			FindProcessMode: []string{"off", "strict", "always"}[clampIdx(a.findProcessIdx, 3)],
			Fingerprint:     a.fingerprint,
			InterfaceName:   a.iface,
			RoutingMark:     atoiSafe(a.routingMark),
		},
		Sniffer: config.SnifferOptions{
			Enable:              a.sniffEnable,
			ForceDNSMapping:     a.sniffForceDNS,
			OverrideDestination: a.sniffOverride,
			ParsePureIP:         a.sniffPureIP,
			HTTPPorts:           splitList(a.sniffHTTP),
			TLSPorts:            splitList(a.sniffTLS),
			QUICPorts:           splitList(a.sniffQUIC),
			SkipDomain:          splitList(a.sniffSkip),
			ForceDomain:         splitList(a.sniffForce),
			SkipSrc:             splitList(a.sniffSkipSrc),
			SkipDst:             splitList(a.sniffSkipDst),
		},
		TUN: config.TUNOptions{
			Enable:      a.tunActive(),
			Stack:       tunStacks[clampIdx(a.tunStackIdx, len(tunStacks))],
			Device:      a.tunDevice,
			MTU:         a.tunMTU,
			AutoRoute:   a.tunAutoRoute,
			StrictRoute: a.tunStrictRoute,
			DNSHijack:   a.tunDNSHijack,
			AutoDetect:  a.tunAutoDetect,
		},
	}
}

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
		// own device is matched; another Clash/VPN client's Wintun adapter is
		// never touched.
		//
		// This runs on the start worker, before the core starts, so the adapter
		// being removed cannot be one that this process is using.
		if err := platform.RemoveStaleTunAdapters(a.tunDevice); err != nil {
			a.writeLogFile(core.LogEntry{Type: "warning", Payload: err.Error()})
		}
	}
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
	}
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

	go func() {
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
			a.setError(fmt.Errorf("流量流断开: %w", err))
		}
	}()

	go func() {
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
			a.paintConnections()
		})
		if err != nil && ctx.Err() == nil {
			a.setError(fmt.Errorf("连接流断开: %w", err))
		}
	}()

	go func() {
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
			a.setError(fmt.Errorf("日志流断开: %w", err))
		}
	}()

	go func() {
		_ = client.Memory(ctx, func(inuse uint64) {
			a.state.SetMemory(inuse)
		})
	}()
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

func (a *App) stopCore() {
	a.stopCoreAsync()
}

func (a *App) refreshProxies() {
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
		a.mu.Lock()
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
	ms, err := client.Delay(context.Background(), name, testURL, 5000)
	a.updateUI(func() {
		a.mu.Lock()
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

func (a *App) applyMode(idx int) {
	modes := []string{"rule", "global", "direct"}
	if idx < 0 || idx >= len(modes) {
		return
	}
	mode := modes[idx]
	if err := a.settings.Update(func(s *settings.Settings) { s.Core.Mode = mode }); err != nil {
		a.setError(err)
		return
	}
	a.mu.Lock()
	host := a.host
	client := a.client
	gen := a.coreGen
	a.mu.Unlock()
	if host != nil {
		go func() {
			if err := host.SetMode(context.Background(), mode); err != nil {
				a.setError(err)
				return
			}
			// The strategy group's selection is stored in mihomo's cache, but
			// the UI keeps showing the old node unless the snapshot is
			// refreshed.
			if client != nil {
				if proxies, err := client.Proxies(context.Background()); err == nil {
					a.mu.Lock()
					if a.coreGen == gen {
						a.state.SetProxies(proxies)
					}
					a.mu.Unlock()
				}
			}
			a.updateUI(func() {
				a.state.SetMode(mode)
				a.invalidate()
			})
		}()
	}
	a.mu.Lock()
	a.modeIdx = modeIndex(mode)
	a.mu.Unlock()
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

func (a *App) setError(err error) {
	if err == nil {
		return
	}
	a.mu.Lock()
	a.errMsg = err.Error()
	a.busy = false
	a.mu.Unlock()
	a.writeLogFile(core.LogEntry{Type: "error", Payload: err.Error()})
	a.notify("myclash 需要处理", err.Error())
	a.invalidate()
}

func (a *App) setStatus(msg string) {
	a.mu.Lock()
	a.status = msg
	a.mu.Unlock()
	a.invalidate()
}

func (a *App) setBusyError(err error) {
	a.setError(err)
}

func (a *App) invalidate() {
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) updateUI(fn func()) {
	if a.win != nil {
		a.win.Update(fn)
	}
}

func (a *App) errorBar(c *ui.Context, p acrylic.Palette) {
	a.mu.Lock()
	msg := a.errMsg
	status := a.status
	a.mu.Unlock()
	if msg != "" {
		ui.Text(c, msg).TextColor(p.Danger)
	}
	if status != "" {
		ui.Text(c, status).TextColor(p.InkSubtle).FontSize(a.fs(12))
	}
}

func (a *App) header(c *ui.Context, p acrylic.Palette, title, sub string) {
	ui.Text(c, title).FontSize(a.fsHead(22)).Bold()
	if sub != "" {
		ui.Text(c, sub).TextColor(p.InkMuted).FontSize(a.fs(12))
	}
}

func modeIndex(mode string) int {
	switch mode {
	case "global":
		return 1
	case "direct":
		return 2
	default:
		return 0
	}
}

func themeIndex(theme string) int {
	switch theme {
	case "light":
		return 1
	case "dark":
		return 2
	default:
		return 0
	}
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

func presetIndex(v string) int {
	switch v {
	case "clear":
		return 1
	case "solid":
		return 2
	}
	return 0
}

func tunStackIndex(v string) int {
	switch v {
	case "system":
		return 0
	case "gvisor":
		return 1
	case "mixed":
		return 2
	case "mips":
		return 3
	}
	return 3
}

func densityIndex(v string) int {
	if v == "compact" {
		return 1
	}
	return 0
}

var (
	presets   = []string{"glass", "clear", "solid"}
	densities = []string{"comfortable", "compact"}
	tunStacks = []string{"system", "gvisor", "mixed", "mips"}
)

func (a *App) applyAppearance() {
	preset := presets[clampIdx(a.presetIdx, len(presets))]
	density := densities[clampIdx(a.densityIdx, len(densities))]
	blur := effectiveBlur(preset)
	if err := a.settings.Update(func(s *settings.Settings) {
		s.UI.Preset = preset
		s.UI.Blur = blur
		s.UI.Density = density
		s.UI.CardOpacity = a.opacity
		s.UI.FontSize = a.bodySize
		s.UI.FontFamily = a.fontFamily
	}); err != nil {
		a.setError(err)
		return
	}
	if a.win != nil {
		if preset == "glass" {
			a.win.SetVibrancy(mygo.VibrancyGlass)
		} else {
			a.win.SetVibrancy(mygo.VibrancyNone)
		}
		if preset != "solid" {
			_ = a.win.SetBackgroundColor("#00000000")
		}
		a.invalidate()
	}
}

func effectiveBlur(preset string) string {
	if preset == "glass" || preset == "acrylic" {
		return "deep"
	}
	return "none"
}

func (a *App) panel(c *ui.Context, p acrylic.Palette, opacity float64) ui.Element {
	return acrylic.Panel(c, p, opacity)
}

func (a *App) card(c *ui.Context, p acrylic.Palette, opacity float64) ui.Element {
	return acrylic.Card(c, p, opacity)
}

func (a *App) tunActive() bool {
	return a.tunEnable && platform.IsElevated()
}

func (a *App) toggleTUN() {
	a.saveTUN()
	if !a.tunEnable {
		// TUN off: the adapter is our resource and must disappear now, not
		// after the next crash is cleaned up by hand.
		a.cleanupTunAdapter("关闭 TUN")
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

func mihomoVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path == "github.com/metacubex/mihomo" {
			return strings.TrimPrefix(dep.Version, "v")
		}
	}
	return ""
}

func (a *App) cardOpacity() float64 {
	s := a.settings.Get()
	if s.UI.Preset == "solid" {
		return 1
	}
	return s.UI.CardOpacity
}

func clampIdx(i, n int) int {
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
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

func (a *App) toggleConnPaused() {
	if a.connPaused {
		a.connPaused = false
		a.frozenConns = nil
		return
	}
	// View() returns read-only immutable slices; SetConnections replaces the
	// slice on the next poll rather than mutating it, so retaining it is safe
	// and avoids a second full copy while paused.
	a.frozenConns = a.state.View().Connections
	a.connPaused = true
}

func logRetentionIndex(v string) int {
	switch v {
	case "forever":
		return 0
	case "day":
		return 1
	case "month":
		return 3
	default:
		return 2
	}
}

func logRetentionValue(idx int) string {
	values := []string{"forever", "day", "week", "month"}
	if idx < 0 || idx >= len(values) {
		return "week"
	}
	return values[idx]
}

func logLevelIndex(v string) int {
	switch v {
	case "debug":
		return 1
	case "warning":
		return 2
	case "error":
		return 3
	default:
		return 0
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

func findProcessIndex(v string) int {
	switch v {
	case "off":
		return 0
	case "always":
		return 2
	default:
		return 1
	}
}

func atoiSafe(v string) int {
	n, _ := strconv.Atoi(v)
	return n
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

func (a *App) uiTheme(p acrylic.Palette) *ui.Theme {
	th := acrylic.Theme(p)
	s := a.settings.Get()
	// Sizes are calibrated for a 100% display at 125% Windows scaling (the
	// common case) — "comfortable" used to be 13.5px and still read as cramped,
	// which made the density switch feel like "small" vs "smaller".
	//
	// Comfortable is the default and the one that must be readable without
	// touching the zoom slider; compact is for people who want more rows on
	// screen, and stays legible rather than becoming 11px.
	if s.UI.Density == "compact" {
		th.Spacing = 3
		th.FontSize = 13
		th.Radius = 6
	} else {
		th.Spacing = 5
		th.FontSize = 15.5
		th.Radius = 9
	}
	// The theme's FontSize is the base for elements that do not set their own
	// size. Do NOT also multiply it by the user's setting: the pages call fs()
	// for their own sizes, and scaling both compounded to absurd values (a 14px
	// body size produced ~200px headings).
	th.FontSize = 11 * a.fontFactor()
	// Empty keeps MyGo's system font; a name here must exist on the machine or
	// the text renderer falls back to its default.
	if s.UI.FontFamily != "" {
		th.Font = s.UI.FontFamily
	}
	return th
}

func (a *App) pagePad() float32 {
	if a.settings.Get().UI.Density == "compact" {
		return 18
	}
	return 28
}

func (a *App) cardPad() float32 {
	if a.settings.Get().UI.Density == "compact" {
		return 12
	}
	return 18
}

func (a *App) gap() float32 {
	if a.settings.Get().UI.Density == "compact" {
		return 10
	}
	return 16
}

func hasArg(want string) bool {
	for _, arg := range os.Args[1:] {
		if arg == want {
			return true
		}
	}
	return false
}
