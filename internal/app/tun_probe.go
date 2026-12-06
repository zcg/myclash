package app

import (
	"context"
	"crypto/md5"
	"fmt"
	"net"
	"strings"
	"time"

	"myclash/internal/core"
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

func init() {
	// The platform layer must recognise our own Wintun devices by the same
	// GUID derivation, or cleanup would either match nothing or delete another
	// client's adapter.
	platform.SetTunDeviceGUID(tunAdapterGUID)
}

// tunCandidateNames lists every name the adapter may have, in priority order.
//
// The configured name comes first; mihomo's own default follows, because it
// ignores the configured name whenever it decides to calculate one itself.
//
// Probing is read-only, so "Meta" is fine here: if mihomo fell back to it, the
// UI should show the adapter. Cleanup must NOT use this list: "Meta" is the
// default of every sing-tun based client, so deleting it deletes a stranger's
// tunnel. tunCleanupNames is the deletion list.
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
// The GUID is the identity and the only authority: sing-tun derives it from the
// adapter name (md5("wintun"+name)) and hands it to WintunCreateAdapter, so a
// given name always maps to one device and nothing else can produce it. Windows
// renames adapters freely ("Meta Tunnel", "本地连接 2") and another client may
// pick the same display name, so a name match alone can report someone else's
// adapter as ours.
//
// The enumeration now comes from GetAdaptersAddresses (milliseconds, no child
// process), so the "table unreadable" case is a real API failure rather than a
// blocked PowerShell. It still reports "not confirmed" instead of guessing: a
// name is not an identity.
func probeTUNAdapter(device string) tunAdapterInfo {
	info := tunAdapterInfo{Checked: true, CheckedAt: time.Now()}
	if device == "" {
		device = "myclash"
	}
	guids := platform.AdapterGUIDMap()
	if len(guids) > 0 {
		// Candidate names are for the UI only; the observed adapter is the one
		// whose GUID belongs to the configured device. "Meta" is not included:
		// every sing-tun client derives the same GUID for that name, so claiming
		// it would report a stranger's tunnel as ours.
		if name, ok := adapterForDevice(guids, tunDeviceName(device)); ok {
			if iface, err := net.InterfaceByName(name); err == nil {
				addrs, _ := iface.Addrs()
				return fillTUNInfo(info, *iface, addrs)
			}
		}
		return info
	}

	// The GUID table is the only authority. When it cannot be read, matching by
	// name would report another client's "Meta" as ours: anyone running a
	// sing-tun client has an adapter with that name. The probe reports "not
	// confirmed" instead of guessing, so the UI never claims a tunnel that may
	// belong to someone else.
	return info
}

// probeTUNByName looks for the adapter the core says it created.
//
// Same rule as probeTUNAdapter: only the GUID of a name this app asked for can
// match. The name alone is never accepted, because it is not an identity.
func probeTUNByName(name string) tunAdapterInfo {
	info := tunAdapterInfo{Checked: true, CheckedAt: time.Now()}
	if name == "" {
		return info
	}
	if guids := platform.AdapterGUIDMap(); len(guids) > 0 {
		want := tunAdapterGUID(name)
		for adapterName, guid := range guids {
			if !strings.EqualFold(guid, want) {
				continue
			}
			if iface, err := net.InterfaceByName(adapterName); err == nil {
				addrs, _ := iface.Addrs()
				return fillTUNInfo(info, *iface, addrs)
			}
		}
		return info
	}
	// No reliable GUID table: do not fall back to the name, for the same reason
	// as probeTUNAdapter.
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

// tunProbeWindow is how long the adapter is looked for before giving up.
//
// Creating a Wintun adapter and assigning its address is not instantaneous, and
// a cold driver install can take several seconds. Probing once reported "no
// adapter" while the core was still setting it up, which is exactly the
// "有时候有有时候没有" flapping.
const tunProbeWindow = 25 * time.Second

// tunProbeInterval is the pause between probes. Reading the adapter GUID table
// shells out to PowerShell and takes over a second, so this only adds a short
// breather rather than setting the cadence.
const tunProbeInterval = 500 * time.Millisecond

// tunGuardInterval is how often a running tunnel is re-checked.
const tunGuardInterval = 15 * time.Second

// tunGuardMisses is how many consecutive misses are tolerated before the core
// is restarted. A single miss can be a transient enumeration glitch (an adapter
// being re-registered shows up for a moment as absent); acting on it would
// restart a perfectly healthy tunnel.
const tunGuardMisses = 2

// tunGuardMaxRestarts bounds how many times one core generation may be restarted
// to recover a lost adapter. Without a cap, a tunnel that cannot be rebuilt (the
// driver is gone, another client holds the device) turns into a restart loop that
// keeps tearing the user's connections down. After the cap the guard stops and
// says so, leaving the user to fix the cause instead of flapping forever.
const tunGuardMaxRestarts = 3

// guardTUNAdapter keeps a running TUN session alive.
//
// mihomo does not recreate an adapter that disappears underneath it: the listener
// holds a handle, so once the device is gone (a driver reset, another client
// removing the shared device) the core keeps running while no traffic is
// captured. The UI used to notice this and say "未生效", which is accurate but
// useless. Restarting the core rebuilds the adapter, so the tunnel comes back on
// its own instead of requiring the user to toggle TUN by hand.
func (a *App) guardTUNAdapter(gen int, device string) {
	ticker := time.NewTicker(tunGuardInterval)
	defer ticker.Stop()
	misses := 0
	// The counter is on the App, not a local: restartCore bumps coreGen, which
	// ends this goroutine, and a per-goroutine counter therefore restarted from
	// zero every time. The cap never applied and a broken driver turned into an
	// endless 15-second restart loop that tore down the user's connections.
	restarts := func() int { a.mu.Lock(); defer a.mu.Unlock(); return a.tunGuardRestarts }
	for range ticker.C {
		if !a.coreGenIs(gen) {
			return
		}
		if !a.tunActive() {
			return
		}
		if probeTUNAdapter(device).Found {
			misses = 0
			continue
		}
		if name := a.coreTUNDevice(); name != "" && probeTUNByName(name).Found {
			misses = 0
			continue
		}
		misses++
		if misses < tunGuardMisses {
			continue
		}
		if restarts() >= tunGuardMaxRestarts {
			a.writeLogFile(core.LogEntry{Type: "error",
				Payload: fmt.Sprintf("TUN 网卡连续 %d 次重建失败，已停止自动重启；请查看日志中的 TUN 报错", restarts())})
			a.mu.Lock()
			a.errMsg = "TUN 网卡无法重建：" + a.explainTUNFailure()
			a.mu.Unlock()
			a.invalidate()
			return
		}
		a.mu.Lock()
		a.tunGuardRestarts++
		a.mu.Unlock()
		misses = 0
		a.writeLogFile(core.LogEntry{Type: "warning",
			Payload: fmt.Sprintf("TUN 网卡在运行中消失，正在重启内核以重建虚拟网卡（第 %d/%d 次）",
				restarts(), tunGuardMaxRestarts)})
		a.mu.Lock()
		a.tunAdapter = tunAdapterInfo{Checked: true, CheckedAt: time.Now()}
		a.tunAdapterPresent = false
		a.mu.Unlock()
		a.invalidate()
		a.restartCore()
		return
	}
}

// verifyTUNAdapter waits for the adapter to appear after the core starts. It
// only observes: it never changes the system proxy, because a TUN user asked for
// TUN, not for a proxy behind their back.
func (a *App) verifyTUNAdapter(gen int, device string) {
	info := a.waitForTUNAdapter(gen, device)
	if !a.coreGenIs(gen) {
		return
	}
	a.mu.Lock()
	if a.coreGen == gen {
		a.tunAdapter = info
		a.tunAdapterGen = gen
	}
	a.mu.Unlock()
	if info.Found {
		a.tunAdapterPresent = true
		a.rememberTUNAdapterName(info.Name)
		// The adapter exists, so any earlier failure is stale.
		a.clearTUNFailure()
		a.mu.Lock()
		if a.errMsg != "" && (a.tunFailureKind == tunFailureNone) {
			// Do not wipe unrelated errors, only a previous TUN sentence.
		}
		a.mu.Unlock()
		a.invalidate()
		return
	}

	// Classify the core's own message first: it is the only reliable evidence.
	if raw := a.lastTUNLogError(); raw != "" {
		a.setTUNFailure(raw)
	} else if a.tunRequested() && platform.IsElevated() {
		a.setTUNFailure("Start TUN listening error: adapter not created (no error was logged)")
	}
	explanation := a.explainTUNFailure()
	// Record it in the log file too. The user reports a broken TUN days later,
	// when the in-memory log has rolled over; the file is what survives.
	a.writeLogFile(coreEntry("error", "TUN 未生效: "+explanation))
	a.mu.Lock()
	a.errMsg = explanation
	a.mu.Unlock()
	a.setStatus("TUN 未生效：" + explanation)
	a.invalidate()
}

// waitForTUNAdapter polls until the adapter shows up or the attempts run out.
//
// The name the core actually used is read from its live config on every round,
// because an override script can replace the whole tun block and drop `device`:
// mihomo then falls back to "Meta", which no amount of guessing the configured
// name would find.
//
// Each round spawns PowerShell to read the adapter GUID table, which takes a
// second or more, so the loop is bounded by wall-clock time rather than by a
// count of rounds: counting rounds while sleeping a fixed 800ms in between meant
// a 20-attempt wait really lasted over a minute and kept a new PowerShell process
// starting every second.
func (a *App) waitForTUNAdapter(gen int, device string) tunAdapterInfo {
	var info tunAdapterInfo
	deadline := time.Now().Add(tunProbeWindow)
	for time.Now().Before(deadline) {
		info = probeTUNAdapter(device)
		if !info.Found {
			if name := a.coreTUNDevice(); name != "" {
				if byName := probeTUNByName(name); byName.Found {
					info = byName
				}
			}
		}
		if info.Found {
			return info
		}
		if !a.coreGenIs(gen) {
			return info
		}
		time.Sleep(tunProbeInterval)
	}
	return info
}

// coreTUNDevice asks the running core which adapter name it is using. An empty
// string means the core is unreachable or TUN is off there.
func (a *App) coreTUNDevice() string {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if client == nil {
		return ""
	}
	ctx, done := context.WithTimeout(context.Background(), 2*time.Second)
	defer done()
	name, err := client.TUNDevice(ctx)
	if err != nil {
		return ""
	}
	return name
}

// explainTUNFailure turns "no adapter" into something the user can act on.
//
// Order matters: the classified failure recorded when the core reported it is the
// only real evidence. Only when nothing was recorded does it fall back to the
// permission hint and, last, to the generic sentence.
func (a *App) explainTUNFailure() string {
	if _, msg := a.tunFailureSnapshot(); msg != "" {
		return msg
	}
	if !platform.IsElevated() {
		return "当前进程没有管理员权限，TUN 无法创建虚拟网卡。请关闭 myclash 后右键「以管理员身份运行」。"
	}
	return "内核已启动但 TUN 网卡没有出现。请查看日志中的「Start TUN listening error」一行，那里有 mihomo 的原始原因。"
}

// lastTUNLogError returns the newest TUN-related error mihomo logged, if any.
//
// mihomo reports adapter failures through logrus ("Start TUN listening error"),
// which core.CaptureLogs writes into the app log; without this the UI could only
// say "no adapter" and leave the user guessing.
func (a *App) lastTUNLogError() string {
	entries := a.state.RecentLogs(600)
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Type != "error" && e.Type != "warning" {
			continue
		}
		payload := strings.ToLower(e.Payload)
		if !strings.Contains(payload, "tun") && !strings.Contains(payload, "adapter") {
			continue
		}
		if strings.Contains(payload, "start tun listening error") ||
			strings.Contains(payload, "create adapter") ||
			strings.Contains(payload, "open existing adapter") ||
			strings.Contains(payload, "set ipv4 address") ||
			strings.Contains(payload, "configure tun interface") {
			return e.Payload
		}
	}
	return ""
}

func (a *App) tunAdapterSnapshot() tunAdapterInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tunAdapter
}

// tunDeviceName normalises the configured device name.
func tunDeviceName(device string) string {
	if strings.TrimSpace(device) == "" {
		return "myclash"
	}
	return device
}

// adapterForDevice returns the live adapter whose GUID is the one sing-tun
// derives from device. A guid map snapshot is passed in so one enumeration can
// answer several lookups.
func adapterForDevice(guids map[string]string, device string) (string, bool) {
	want := tunAdapterGUID(device)
	for adapterName, guid := range guids {
		if strings.EqualFold(guid, want) {
			return adapterName, true
		}
	}
	return "", false
}
