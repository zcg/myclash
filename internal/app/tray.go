package app

import (
	_ "embed"
	"fmt"
	"runtime"
	"time"

	"github.com/egoist/mygo"
)

//go:embed tray.png
var trayIcon []byte

func (a *App) setupTray() {
	opts := mygo.TrayOptions{
		ID:      "main",
		Icon:    trayIcon,
		ToolTip: "myclash",
	}
	// AppIndicator on Linux can only show a menu. Windows and macOS support
	// "primary click shows the window, secondary click opens the menu"; a
	// TrayOptions.Menu would make the primary click open that menu instead and
	// OnClick would never run, which is the opposite of what README promises.
	if runtime.GOOS == "linux" {
		opts.Menu = a.trayMenu()
	}
	tray, err := mygo.NewTray(opts)
	if err != nil {
		a.setError(fmt.Errorf("托盘初始化失败: %w", err))
		return
	}
	a.tray = tray
	a.tray.OnClick(a.showMainWindow)
	if runtime.GOOS != "linux" {
		a.tray.OnRightClick(a.popupTrayMenu)
	}
}

// popupTrayMenu builds the menu at the moment it is opened, so every entry
// reflects the current core and proxy state, then removes it again so the next
// primary click shows the window rather than the menu.
func (a *App) popupTrayMenu() {
	if a.tray == nil {
		return
	}
	a.tray.SetMenu(a.trayMenu())
	a.tray.PopUpMenu()
	a.tray.SetMenu(nil)
}

func (a *App) showMainWindow() {
	a.uiHidden.Store(false)
	a.uiMinimized.Store(false)
	a.uiBeat.Store(time.Now().UnixNano())
	if a.win == nil {
		return
	}
	a.win.Show()
	a.win.Restore()
	a.win.Focus()
}

func (a *App) refreshTrayMenu() {
	// Windows and macOS build the menu in popupTrayMenu; only AppIndicator keeps
	// one installed. Build it on the main thread: the menu reads UI state that
	// background workers also change (the system-proxy watcher, for one).
	if a.tray == nil || runtime.GOOS != "linux" {
		return
	}
	mygo.RunOnMain(func() {
		if a.tray == nil {
			return
		}
		a.tray.SetMenu(a.trayMenu())
	})
}

func (a *App) trayMenu() *mygo.Menu {
	mode := a.settings.Get().Core.Mode
	a.mu.Lock()
	systemProxy := a.systemProxy
	tunWanted := a.tunEnable
	a.mu.Unlock()
	tunOn := tunWanted && isElevated()
	radio := func(label, value string) *mygo.MenuItem {
		return &mygo.MenuItem{
			Label:   label,
			Type:    mygo.MenuItemRadio,
			Checked: mode == value,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.modeIdx = modeIndex(value)
				a.applyMode(a.modeIdx)
				a.refreshTrayMenu()
			},
		}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: "显示窗口", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.showMainWindow()
		}},
		{Label: "悬浮窗", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.toggleFloating()
		}},
		{Type: mygo.MenuItemSeparator},
		{Label: a.profileName(), Disabled: true},
		{Type: mygo.MenuItemSeparator},
		radio("规则模式", "rule"),
		radio("全局模式", "global"),
		radio("直连模式", "direct"),
		{Type: mygo.MenuItemSeparator},
		{Label: tunMenuLabel(tunOn, tunWanted), Type: mygo.MenuItemCheckbox, Checked: tunOn, Click: func(*mygo.MenuItem, *mygo.Window) {
			a.tunEnable = !tunOn
			a.toggleTUN()
			a.refreshTrayMenu()
		}},
		{Label: coreMenuLabel(a.coreDegraded()), Click: func(*mygo.MenuItem, *mygo.Window) {
			a.restartCore()
		}},
		{Label: "系统代理", Type: mygo.MenuItemCheckbox, Checked: systemProxy, Click: func(*mygo.MenuItem, *mygo.Window) {
			a.systemProxy = !systemProxy
			a.toggleSystemProxy(a.systemProxy)
			a.refreshTrayMenu()
		}},
		{Type: mygo.MenuItemSeparator},
		{Label: "退出 myclash", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.quitApp()
		}},
	})
}

func (a *App) profileName() string {
	if meta, ok := a.profiles.CurrentMeta(); ok && meta.Name != "" {
		return "配置：" + meta.Name
	}
	return "未启用配置"
}

func (a *App) registerHotkeys() {
	mygo.GlobalShortcut.UnregisterAll()
	if a.win == nil {
		return
	}
	var failed []string
	register := func(acc string, fn func()) {
		if acc == "" {
			return
		}
		// A shortcut another program owns fails silently otherwise: the user
		// presses the key, nothing happens, and the settings page still shows it
		// as configured.
		if err := mygo.GlobalShortcut.Register(acc, fn); err != nil {
			failed = append(failed, acc)
		}
	}
	register(a.hotkeyShow, func() {
		a.uiHidden.Store(false)
		a.uiBeat.Store(time.Now().UnixNano())
		a.win.Show()
		a.win.Restore()
		a.win.Focus()
	})
	register(a.hotkeyProxy, func() {
		a.systemProxy = !a.systemProxy
		a.toggleSystemProxy(a.systemProxy)
		a.refreshTrayMenu()
	})
	register(a.hotkeyTUN, func() {
		a.tunEnable = !a.tunEnable
		a.toggleTUN()
		a.refreshTrayMenu()
	})
	register(a.hotkeyMode, func() {
		a.modeIdx = (a.modeIdx + 1) % 3
		a.applyMode(a.modeIdx)
		a.refreshTrayMenu()
	})
	register(a.hotkeyQuit, a.quitApp)
	// Quitting must not depend on a profile that may have cleared its hotkeys.
	register("CmdOrCtrl+Shift+Q", a.quitApp)
	register("CmdOrCtrl+K", func() {
		a.paletteOpen = !a.paletteOpen
		a.paletteQuery = ""
		a.paletteIndex = 0
		if a.win != nil {
			a.uiHidden.Store(false)
			a.uiBeat.Store(time.Now().UnixNano())
			a.win.Show()
			a.win.Focus()
		}
		a.invalidate()
	})
	a.mu.Lock()
	a.hotkeyFailures = failed
	a.mu.Unlock()
	if len(failed) > 0 {
		a.writeLogFile(coreEntry("warning", "以下全局快捷键注册失败（可能被其它程序占用）: "+joinNames(failed)))
		a.setError(fmt.Errorf("全局快捷键未生效（可能被其它程序占用）：%s。可在设置 → 热键 里改绑或留空", joinNames(failed)))
	}
}

func (a *App) quitApp() {
	// Arm the supervisor before touching the tray. Destroy marshals to the UI
	// thread, which is the very thread the tray menu callback runs on: if the
	// shell is wedged there, arming the watchdog afterwards would never happen.
	a.beginSupervisedQuit(func() { mygo.App.Quit() }, quitBudget)
	// The icon is cosmetic; it must not be able to keep the process alive.
	if a.tray != nil {
		a.tray.Destroy()
		a.tray = nil
	}
}

// requestRelaunch restarts the process after an update replaced the binary on
// disk, or after a restored profile needs a fresh process. MyGo's Relaunch
// runs the full quit sequence and starts the executable again afterwards; the
// new instance takes the single-instance lock, so a still-closing old process
// can no longer race it.
func (a *App) requestRelaunch() {
	// Same order as quitApp: arm the watchdog before anything that can block.
	a.beginSupervisedQuit(func() { mygo.App.Relaunch() }, 15*time.Second)
	if a.tray != nil {
		a.tray.Destroy()
		a.tray = nil
	}
}

// tunMenuLabel and coreMenuLabel keep the tray text honest: the checkbox is only
// checked when TUN is actually in effect (the preference alone is not enough),
// and a core that has stopped serving says so instead of looking healthy.
func tunMenuLabel(active, wanted bool) string {
	if active {
		return "TUN 模式"
	}
	if wanted {
		return "TUN 模式（需要管理员权限）"
	}
	return "TUN 模式"
}

func coreMenuLabel(degraded bool) string {
	if degraded {
		return "重启内核（内核已失联）"
	}
	return "重启内核"
}
