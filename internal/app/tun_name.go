package app

import (
	"fmt"
	"strings"
	"unicode"
)

// validateTunDevice checks a user-supplied adapter name before it reaches
// Wintun. Returning an empty string means it is usable.
//
// The name matters: sing-tun passes it to WintunCreateAdapter and derives the
// adapter GUID from it, so the same name always maps to the same device. An
// invalid name fails deep inside the driver ("The parameter is incorrect") or
// silently produces a differently named adapter, which is exactly the kind of
// "为什么名字不对" confusion this check removes.
func validateTunDevice(name string) string {
	if name == "" {
		return "网卡名不能为空"
	}
	if len([]rune(name)) > 32 {
		return fmt.Sprintf("网卡名太长（%d 个字符），Windows 网卡名最多 32 个字符", len([]rune(name)))
	}
	// Characters Windows rejects in an adapter name.
	if strings.ContainsAny(name, `\/:*?"<>|`) {
		return `网卡名不能包含 \ / : * ? " < > |`
	}
	if strings.TrimSpace(name) != name {
		return "网卡名首尾不能有空格"
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "网卡名不能包含控制字符"
		}
	}
	// "Meta" is the default device name of every sing-tun based client. Using it
	// would mean sharing ONE Wintun device - the GUID is derived from the name -
	// with Clash Verge, FlClash and anything else on the machine. This app also
	// refuses to delete that name (it cannot tell whose tunnel it is), so a device
	// created under it could never be cleaned up. Reject it here instead.
	if strings.EqualFold(strings.TrimSpace(name), tunDefaultName) {
		return "「Meta」是所有 sing-tun 客户端的默认网卡名，会和其他客户端共用同一块虚拟网卡，请换一个（例如 myclash）"
	}
	// A name that Windows already uses for a physical adapter would make the
	// two indistinguishable in the network UI.
	lower := strings.ToLower(name)
	for _, reserved := range []string{"wlan", "ethernet", "以太网", "蓝牙网络连接", "loopback"} {
		if lower == strings.ToLower(reserved) {
			return fmt.Sprintf("「%s」通常是系统已有网卡的名字，请换一个（例如 %s-tun）", name, name)
		}
	}
	return ""
}

// scriptOverridesTun reports whether an override script sets the tun section.
//
// Scripts run after the app injects its settings, so `config.tun = {...}` in a
// script wins — by design (the user wrote it explicitly). The UI must say so,
// otherwise changing the adapter name here looks broken.
func (a *App) scriptOverridesTun() bool {
	if a.profiles == nil {
		return false
	}
	cur, ok := a.profiles.CurrentMeta()
	if !ok {
		return false
	}
	if cur.HasScript {
		return true
	}
	scripts, err := a.profiles.ScriptFor(cur.UID)
	if err != nil {
		return false
	}
	for _, b := range scripts {
		text := string(b)
		if strings.Contains(text, "'tun'") || strings.Contains(text, `"tun"`) {
			return true
		}
	}
	return false
}

// normalizeTunDevice returns the name the app will actually use.
//
// Empty means "not configured", and the single place that decides the fallback is
// config.Options.normalized. Probe, cleanup and runtime all read the result, so
// there is exactly one answer to "what is this adapter called".
func normalizeTunDevice(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return defaultTunDeviceName
	}
	return name
}

// defaultTunDeviceName mirrors config.DefaultTunDevice; kept here so the app layer
// does not import the config package for one constant in the hot path.
const defaultTunDeviceName = "myclash"
