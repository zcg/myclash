package app

import (
	"crypto/md5"
	"fmt"
	"net"
	"time"

	"myclash/internal/platform"
)

// tunAdapterInfo is the observed state of the virtual adapter, not the
// configured intent.
type tunAdapterInfo struct {
	Checked   bool
	Found     bool
	Name      string
	Addr      string
	MTU       int
	Up        bool
	CheckedAt time.Time
}

func (i tunAdapterInfo) summary(device string) string {
	if !i.Checked {
		return "尚未检测"
	}
	if !i.Found {
		if device == "" {
			device = "myclash"
		}
		return fmt.Sprintf("未找到（应叫 %s 或 %s）", device, tunDefaultName)
	}
	state := "已关闭"
	if i.Up {
		state = "运行中"
	}
	out := fmt.Sprintf("%s · %s", i.Name, state)
	if i.MTU > 0 {
		out += fmt.Sprintf(" · MTU %d", i.MTU)
	}
	if i.Addr != "" {
		out += " · " + i.Addr
	}
	return out
}

// tunDefaultName is the adapter name mihomo actually uses.
//
// mihomo's sing_tun listener has `var InterfaceName = "Meta"` and calls
// CalculateInterfaceName("Meta") when the configured device is empty or
// rejected, so on Windows the adapter is usually called "Meta" (or "Meta 2"…)
// even when the profile asks for something else. Probing only the configured
// name therefore reported "no adapter" while TUN was working perfectly — the
// traffic in the log proved it (TCP from 198.18.0.1).
const tunDefaultName = "Meta"

// tunAdapterGUID reproduces the GUID that sing-tun derives from the adapter
// name, so the adapter can be found without guessing:
//
//	md5("wintun" + name) as a little-endian Windows GUID
//
// Verified against a live adapter: "Meta" → {0AFD3ED9-02C8-0811-124D-1682118B6574}.
func tunAdapterGUID(device string) string {
	sum := md5.Sum([]byte("wintun" + device))
	b := sum[:]
	return fmt.Sprintf("{%08X-%04X-%04X-%02X%02X-%02X%02X%02X%02X%02X%02X}",
		uint32(b[0])|uint32(b[1])<<8|uint32(b[2])<<16|uint32(b[3])<<24,
		uint32(b[4])|uint32(b[5])<<8,
		uint32(b[6])|uint32(b[7])<<8,
		b[8], b[9], b[10], b[11], b[12], b[13], b[14], b[15])
}

// tunCandidateNames lists every name the adapter may have, in priority order.
// The configured name comes first; mihomo's own default follows, because it
// ignores the configured name whenever it decides to calculate one itself.
func tunCandidateNames(device string) []string {
	names := make([]string, 0, 3)
	add := func(n string) {
		if n == "" {
			return
		}
		for _, existing := range names {
			if existing == n {
				return
			}
		}
		names = append(names, n)
	}
	add(device)
	add(tunDefaultName)
	return names
}

// probeTUNAdapter finds the adapter mihomo created.
//
// Two identities are checked, in order:
//
//  1. GUID — md5("wintun"+name), the identity Wintun itself uses when creating
//     the device. Immune to renaming and to another client's adapter.
//  2. name — the configured one, then mihomo's "Meta", then numbered variants.
func probeTUNAdapter(device string) tunAdapterInfo {
	info := tunAdapterInfo{Checked: true, CheckedAt: time.Now()}
	if device == "" {
		device = "myclash"
	}
	candidates := tunCandidateNames(device)

	// Pass 1: by GUID.
	if guids := platform.AdapterGUIDMap(); len(guids) > 0 {
		for _, name := range candidates {
			want := tunAdapterGUID(name)
			for adapterName, guid := range guids {
				if guid != want {
					continue
				}
				if iface, err := net.InterfaceByName(adapterName); err == nil {
					addrs, _ := iface.Addrs()
					return fillTUNInfo(info, *iface, addrs)
				}
			}
		}
	}

	// Pass 2: by exact name.
	ifaces, err := net.Interfaces()
	if err != nil {
		return info
	}
	for _, name := range candidates {
		for _, iface := range ifaces {
			if iface.Name == name {
				addrs, _ := iface.Addrs()
				return fillTUNInfo(info, iface, addrs)
			}
		}
	}
	// Pass 3: numbered variants ("Meta 2", "myclash 2").
	for _, name := range candidates {
		for _, iface := range ifaces {
			if hasDeviceSuffix(iface.Name, name) {
				addrs, _ := iface.Addrs()
				return fillTUNInfo(info, iface, addrs)
			}
		}
	}
	return info
}

func fillTUNInfo(info tunAdapterInfo, iface net.Interface, addrs []net.Addr) tunAdapterInfo {
	info.Found = true
	info.Name = iface.Name
	info.Up = iface.Flags&net.FlagUp != 0
	info.MTU = iface.MTU
	if len(addrs) > 0 {
		info.Addr = addrs[0].String()
	}
	return info
}

// hasDeviceSuffix reports whether name is device followed by a separator and a
// number, which is how Windows disambiguates duplicate adapter names.
func hasDeviceSuffix(name, device string) bool {
	if len(name) <= len(device) {
		return false
	}
	if !equalFoldASCII(name[:len(device)], device) {
		return false
	}
	rest := trimLeftSet(name[len(device):], " -_#")
	if rest == "" {
		return false
	}
	for _, r := range rest {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func trimLeftSet(s, cutset string) string {
	for len(s) > 0 && indexByte(cutset, s[0]) >= 0 {
		s = s[1:]
	}
	return s
}

func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// verifyTUNAdapter waits briefly for the adapter to appear after the core
// starts. It only observes: it never changes the system proxy, because a TUN
// user asked for TUN, not for a proxy behind their back.
func (a *App) verifyTUNAdapter(gen int, device string) {
	deadline := time.Now().Add(10 * time.Second)
	var info tunAdapterInfo
	for time.Now().Before(deadline) {
		info = probeTUNAdapter(device)
		if info.Found {
			break
		}
		if !a.coreGenIs(gen) {
			return
		}
		time.Sleep(400 * time.Millisecond)
	}
	a.mu.Lock()
	if a.coreGen == gen {
		a.tunAdapter = info
		a.tunAdapterGen = gen
	}
	a.mu.Unlock()
	if info.Found {
		a.tunAdapterPresent = true
		a.invalidate()
		return
	}

	a.mu.Lock()
	a.errMsg = "没有找到 TUN 网卡：请确认进程以管理员身份运行，并检查日志中的 TUN 报错"
	a.mu.Unlock()
	a.setStatus("TUN 可能未生效，请查看诊断")
	a.invalidate()
}

func (a *App) tunAdapterSnapshot() tunAdapterInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tunAdapter
}
