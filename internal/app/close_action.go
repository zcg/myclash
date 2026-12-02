package app

import (
	"myclash/internal/platform"
)

// askCloseAction is shown when the user clicks the window's close button and
// the "ask on close" option is on. The default (and the recommended behaviour)
// is to keep running in the tray: a proxy client that exits on close silently
// drops the core and the system proxy, which is what "点了叉就退了" was.
//
// The dialog is the OS one, so it matches what Windows users expect and does
// not depend on the app's own renderer.
func (a *App) askCloseAction() (hide bool) {
	return platform.MessageBox("myclash",
		"要隐藏到托盘继续运行吗？\n\n"+
			"选择「是」：窗口隐藏，代理继续工作。\n"+
			"选择「否」：退出 myclash，并恢复系统代理设置。")
}
