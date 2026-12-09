package app

import (
	"strings"

	"myclash/internal/platform"
)

// TUN failure classification.
//
// mihomo reports an adapter failure only through its log: listener.ReCreateTun
// logs "Start TUN listening error: <cause>" and sets tunConf.Enable = false, so
// hub.Parse still returns success and the app sees a healthy core with no
// adapter. The UI could only say "内核在运行，但没有找到 TUN 网卡", which tells the
// user nothing and looks like a bug even when the cause is a plain permission
// problem.

type tunFailureKind int

const (
	// tunFailureNone: no TUN error has been observed.
	tunFailureNone tunFailureKind = iota
	// tunFailureDenied: the process lacks the rights to create/configure the
	// adapter (not elevated, or an adapter owned by another process).
	tunFailureDenied
	// tunFailureMissing: the Wintun driver or DLL could not be loaded.
	tunFailureMissing
	// tunFailureAddress: the adapter exists but assigning the address failed
	// ("set ipv4 address: The object already exists"), usually a leftover.
	tunFailureAddress
	// tunFailureConflict: another client holds the same device.
	tunFailureConflict
	// tunFailureRemove: the device exists but Windows refused to uninstall it.
	tunFailureRemove
	// tunFailureOther: an unclassified TUN error.
	tunFailureOther
)

// tunFailureIsPermanent reports whether rebuilding the core can possibly fix
// this failure. A missing driver, a refused right, an address/subnet conflict
// or another client holding the device all survive a restart; retrying them
// only tears down the user's connections and delays the real message.
func tunFailureIsPermanent(kind tunFailureKind) bool {
	switch kind {
	case tunFailureAddress, tunFailureConflict, tunFailureDenied, tunFailureMissing:
		return true
	}
	return false
}

// classifyTUNFailure maps the raw mihomo message to a kind plus a user-facing
// sentence with an action.
func classifyTUNFailure(raw string) (tunFailureKind, string) {
	msg := strings.ToLower(raw)
	switch {
	case strings.Contains(msg, "access is denied") || strings.Contains(msg, "requested operation requires elevation"):
		return tunFailureDenied, "创建虚拟网卡被系统拒绝（Access is denied）。这通常意味着当前进程没有管理员权限，" +
			"或同名网卡正被另一个代理客户端占用。请确认以管理员身份运行，并关闭其它 Clash/VPN 客户端后重试。"
	case strings.Contains(msg, "wintun") && (strings.Contains(msg, "unable to load") || strings.Contains(msg, "not found") ||
		strings.Contains(msg, "specified module could not be found")):
		return tunFailureMissing, "Wintun 驱动加载失败。安装包可能不完整，或系统禁止加载该驱动；请重新安装 myclash，并检查杀毒软件是否拦截了驱动加载。"
	case strings.Contains(msg, "set ipv4 address") || strings.Contains(msg, "the object already exists") ||
		strings.Contains(msg, "already exists"):
		return tunFailureAddress, "虚拟网卡地址设置失败：同一网段（默认 198.18.0.0/16）可能已被另一个 TUN 客户端占用，或上一次运行留下了同名网卡。请先退出其它 Clash/VPN 客户端（只保留一个 TUN 客户端）再重启 myclash；若仍失败，请重启电脑清除残留网卡。"
	case strings.Contains(msg, "卸载") || strings.Contains(msg, "未能删除") ||
		strings.Contains(msg, "系统尚未卸载完成"):
		return tunFailureRemove, "虚拟网卡卸载失败。通常是驱动仍在收尾，或另一个程序正占用它。" +
			"关闭其它 Clash/VPN 客户端后重试；若仍失败，重启电脑即可清除。"
	case strings.Contains(msg, "open existing adapter"):
		return tunFailureConflict, "同名虚拟网卡正被其它程序占用（多为另一个 Clash/VPN 客户端）。请关闭它，或在 TUN 页把网卡名改成别的名字。"
	}
	return tunFailureOther, "TUN 创建失败：" + raw
}

// tunRequested reports whether this run actually asked the core for a TUN.
func (a *App) tunRequested() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tunEnable && a.phase != coreStopped
}

// setTUNFailure records a classified TUN failure for the UI and the log.
//
// The user-facing sentence is the classification, but the raw mihomo text is
// appended in parentheses: it is what the log says, and it is what a bug report
// needs. Losing it sent people hunting for a cause that had already been logged.
func (a *App) setTUNFailure(raw string) {
	kind, text := classifyTUNFailure(raw)
	// When the process is elevated, "Access is denied" cannot be a rights
	// problem: say what else is known (the driver state, registered devices)
	// instead of sending the user to check a permission they already have.
	if kind == tunFailureDenied && platform.IsElevated() {
		if loaded, _ := platform.WintunDriverState(); !loaded {
			text += "（Wintun 驱动当前未运行，可能被安全软件拦截。）"
		}
		if report := platform.TunDeviceReport(a.tunCleanupNames()...); report != "" {
			text += report + "。"
		}
	}
	if kind != tunFailureOther {
		text += "（原始报错：" + raw + "）"
	}
	a.mu.Lock()
	a.tunFailure = text
	a.tunFailureKind = kind
	a.mu.Unlock()
	// The error bar and the TUN page both read this; keep the raw text in the log
	// so the exact mihomo message is not lost.
	a.writeLogFile(coreEntry("error", "TUN 创建失败: "+raw))
}

// clearTUNFailure forgets a previous failure once an adapter really exists.
func (a *App) clearTUNFailure() {
	a.mu.Lock()
	a.tunFailure = ""
	a.tunFailureKind = tunFailureNone
	a.mu.Unlock()
}

// tunFailureSnapshot returns the stored failure for the UI.
func (a *App) tunFailureSnapshot() (tunFailureKind, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tunFailureKind, a.tunFailure
}

// tunFailureShort is the one-line form used in the diagnostics table.
func tunFailureShort(kind tunFailureKind) string {
	switch kind {
	case tunFailureDenied:
		return "权限被拒绝"
	case tunFailureMissing:
		return "驱动加载失败"
	case tunFailureAddress:
		return "地址设置失败"
	case tunFailureConflict:
		return "网卡被占用"
	case tunFailureRemove:
		return "网卡卸载失败"
	case tunFailureOther:
		return "见日志"
	}
	return "未知原因"
}
