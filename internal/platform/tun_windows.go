//go:build windows

package platform

// TUN device handling, pure Go.
//
// Everything here goes through Win32 APIs (SetupAPI for PnP devices, IP Helper
// for adapters). No PowerShell, no pnputil, no external process: those took
// seconds, held the UI thread, tripped antivirus heuristics and failed on
// machines with restricted PowerShell.
//
// Ownership rules, learned the hard way:
//
//   - A Wintun device is machine-wide. The GUID sing-tun derives is
//     md5("wintun"+name), so the GUID identifies the *name*, not the creator;
//     "Meta" is the same GUID in every sing-tun client.
//   - This app therefore only ever manages the single device name it wrote into
//     the config it loaded. It never enumerates and cleans up "other" devices,
//     and it never deletes devices it cannot prove it created this run.
//   - A device with a live interface (non-zero LUID) is in use and is never
//     touched, whoever created it.
//   - The shared fallback name "Meta" is never deleted.

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// wintunDevice is one Wintun PnP device.
type wintunDevice struct {
	// InstanceID is the PnP device instance ID, e.g.
	// `SWD\WINTUN\{0AFD3ED9-...}` or `ROOT\WINTUN\0000`.
	InstanceID string
	// Name is the friendly name Windows shows ("Meta Tunnel", "myclash").
	Name string
	// Problem is true when the device is registered but not working.
	Problem bool
	// LUID is the interface LUID of the live adapter bound to it, or 0 when the
	// device is not bound to an interface.
	LUID uint64
}

// guidFromInstanceID extracts the adapter GUID from a Wintun instance ID.
func guidFromInstanceID(id string) string {
	open := strings.LastIndexByte(id, '{')
	if open < 0 {
		return ""
	}
	closeIdx := strings.LastIndexByte(id, '}')
	if closeIdx <= open {
		return ""
	}
	guid := strings.ToUpper(id[open : closeIdx+1])
	if !looksLikeGUID(guid) {
		return ""
	}
	return guid
}

// looksLikeGUID accepts the canonical 8-4-4-4-12 form, so stray braces in an
// instance ID cannot be mistaken for an identity.
func looksLikeGUID(s string) bool {
	if len(s) != 38 || s[0] != '{' || s[len(s)-1] != '}' {
		return false
	}
	for i, c := range s {
		if i == 0 || i == 37 {
			continue
		}
		if c == '-' {
			if i != 9 && i != 14 && i != 19 && i != 24 {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// isWintunInstance reports whether the instance ID belongs to a Wintun device.
func isWintunInstance(id string) bool {
	u := strings.ToUpper(id)
	return strings.HasPrefix(u, `SWD\WINTUN\`) || strings.HasPrefix(u, `ROOT\WINTUN\`)
}

// tunDeviceGUID is installed by the app layer, which knows how sing-tun derives
// the GUID from the adapter name.
var tunDeviceGUID = func(name string) string { return "" }

// SetTunDeviceGUID installs the GUID derivation used to recognise this app's
// own Wintun devices. Call it once during startup, before any TUN work.
func SetTunDeviceGUID(fn func(name string) string) {
	if fn != nil {
		tunDeviceGUID = fn
	}
}

// isOurs reports whether the device was created for one of the given names.
//
// A GUID match alone means "a device created for this name by ANY sing-tun
// client", because the GUID is md5("wintun"+name). That was the old rule, and it
// would delete a device another program created with the same name - the exact
// situation this app refuses to get into by rejecting "Meta" and by using its own
// name.
//
// Callers therefore pass only names this process knows it created (the config it
// loaded and the adapter it observed). The GUID check stays as the mechanism, and
// active() - now that it actually works - is the last guard.
func (d wintunDevice) isOurs(names []string) bool {
	guid := guidFromInstanceID(d.InstanceID)
	if guid == "" {
		// A legacy ROOT\WINTUN\NNNN device carries no identity. Never guess.
		return false
	}
	for _, name := range names {
		if name == "" || name == "Meta" {
			continue
		}
		if strings.EqualFold(guid, tunDeviceGUID(name)) {
			return true
		}
	}
	return false
}

// active reports whether the device is bound to a live interface.
func (d wintunDevice) active() bool { return d.LUID != 0 }

// deviceCache keeps one enumeration for a short window. The TUN page polls state
// while an adapter is being created, and a SetupAPI enumeration per frame would
// be wasteful.
var (
	deviceMu    sync.Mutex
	deviceAt    int64 // unix nanos
	deviceCache []wintunDevice
	deviceErr   error
)

const deviceCacheTTL = 1_000_000_000 // 1s in nanoseconds

// listWintunDevices enumerates Wintun network devices, cached for a second.
func listWintunDevices() ([]wintunDevice, error) {
	deviceMu.Lock()
	if deviceCache != nil && nowNanos()-deviceAt < deviceCacheTTL {
		list, err := deviceCache, deviceErr
		deviceMu.Unlock()
		return list, err
	}
	deviceMu.Unlock()

	list, err := enumerateWintunDevices()
	deviceMu.Lock()
	deviceCache, deviceAt, deviceErr = list, nowNanos(), err
	deviceMu.Unlock()
	return list, err
}

// refreshWintunDevices drops the cache so the next read hits the system.
func refreshWintunDevices() {
	deviceMu.Lock()
	deviceCache = nil
	deviceAt = 0
	deviceErr = nil
	deviceMu.Unlock()
}

// RemoveStaleTunAdapters removes leftover devices created under one of the given
// names by a previous run of this app.
//
// Only unbound devices are removed: anything with a live interface is in use by
// some running client and is left alone. Names must be this app's own; "Meta" is
// rejected by isOurs.
func RemoveStaleTunAdapters(names ...string) error {
	return removeOwnDevices(names, "旧")
}

// RemoveTunAdapter removes this app's device when TUN is turned off or the app
// quits.
func RemoveTunAdapter(names ...string) error {
	return removeOwnDevices(names, "")
}

func removeOwnDevices(names []string, label string) error {
	// Always enumerate fresh, on both sides. The device list is cached for a second
	// and the adapter list for longer. This runs immediately after the core closed
	// the adapter, so a stale device snapshot still reports the device as unbound
	// (silent no-op) and a stale adapter snapshot reports a closed adapter as
	// still bound (device skipped).
	//
	// Both failure modes were observed here: Stop() reported success while the
	// adapter was still registered, and the same device could be skipped as "in
	// use" right after it was closed.
	refreshWintunDevices()
	resetAdapterGUIDCache()
	devices, err := enumerateWintunDevices()
	if err != nil {
		// Never treat "cannot enumerate" as "nothing is there": that is how a
		// live adapter gets deleted on a machine with a broken API.
		return fmt.Errorf("枚举 TUN 设备失败: %w", err)
	}
	var failed []string
	removed := 0
	for _, d := range devices {
		if !d.isOurs(names) || d.active() {
			continue
		}
		if err := removeWintunDevice(d.InstanceID); err != nil {
			failed = append(failed, d.Name+" ("+d.InstanceID+"): "+err.Error())
			continue
		}
		removed++
	}
	refreshWintunDevices()
	resetAdapterGUIDCache()
	if len(failed) > 0 {
		prefix := "TUN 设备未能删除"
		if label != "" {
			prefix = label + " " + prefix
		}
		return fmt.Errorf("%s: %s", prefix, strings.Join(failed, "; "))
	}
	if removed == 0 {
		return nil
	}

	// PnP removal is asynchronous: DIF_REMOVE returns before the device node is
	// gone. Report what is actually true, because the caller logs success and the
	// next start fails with "cannot create a file when that file already exists".
	return confirmRemoved(names)
}

// confirmRemoved waits for the devices it removed to disappear from the system,
// retrying once. It returns an error describing what is still present.
func confirmRemoved(names []string) error {
	// 400ms is roughly one driver teardown; two rounds cover a busy one.
	for attempt := 0; attempt < 2; attempt++ {
		time.Sleep(200 * time.Millisecond)
		refreshWintunDevices()
		devices, err := enumerateWintunDevices()
		if err != nil {
			return nil // cannot verify; do not manufacture a failure
		}
		var still []string
		for _, d := range devices {
			if d.isOurs(names) {
				still = append(still, d.InstanceID)
			}
		}
		if len(still) == 0 {
			return nil
		}
	}
	return fmt.Errorf("TUN 设备仍在系统中（系统尚未卸载完成）")
}

// HasTunAdapter reports whether a device for one of the names is registered.
func HasTunAdapter(names ...string) bool {
	devices, err := listWintunDevices()
	if err != nil {
		return false
	}
	for _, d := range devices {
		if d.isOurs(names) {
			return true
		}
	}
	return false
}

// TunAdapterNames lists the device names found for the given names.
func TunAdapterNames(names ...string) []string {
	devices, err := listWintunDevices()
	if err != nil {
		return nil
	}
	var found []string
	for _, d := range devices {
		if d.isOurs(names) {
			found = append(found, d.Name)
		}
	}
	return found
}

// TunDeviceReport describes the Wintun devices registered for one of the given
// names, for the diagnostics table. Read-only.
func TunDeviceReport(names ...string) string {
	devices, err := listWintunDevices()
	if err != nil {
		return ""
	}
	var found []string
	for _, d := range devices {
		if !d.isOurs(names) {
			continue
		}
		// Do NOT call a device "broken" for having a problem code. A Wintun
		// device node is Unknown in Device Manager whenever the driver is not
		// loaded, which is the normal resting state: the driver starts on demand
		// when an adapter is created. TUN has been observed working on this
		// machine with every device reporting problem=true and the wintun service
		// stopped. Only "is it bound right now" is meaningful here.
		state := "未绑定接口"
		if d.active() {
			state = "已绑定接口"
		}
		found = append(found, d.Name+"（"+state+"）")
	}
	if len(found) == 0 {
		return ""
	}
	return "系统中登记的同名 Wintun 设备：" + strings.Join(found, "、")
}

// WintunDriverState reports whether the Wintun kernel driver is running.
//
// Read-only. It separates "TUN did not start because this process lacks rights"
// from "the driver on this machine is not running".
func WintunDriverState() (loaded bool, err error) {
	return wintunDriverRunning()
}

// nowNanos is time.Now().UnixNano, kept in one place so this file does not need
// the time package for a single call.
func nowNanos() int64 { return timeNowUnixNano() }

// TunDevice describes one Wintun device for the diagnostics page.
type TunDevice struct {
	// Name is the friendly name Windows shows.
	Name string
	// InstanceID is the PnP instance ID; it is the only stable handle.
	InstanceID string
	// GUID is the adapter GUID derived by the driver, without braces' casing.
	GUID string
	// Bound is true when a live interface uses the device right now.
	Bound bool
	// Problem is true when the device is registered but not working.
	Problem bool
}

// ListTunDevices returns every Wintun device on the machine, read-only.
//
// Used by the diagnostics page so the user can see what is actually installed
// instead of guessing from a failing TUN switch.
func ListTunDevices() ([]TunDevice, error) {
	devices, err := listWintunDevices()
	if err != nil {
		return nil, err
	}
	out := make([]TunDevice, 0, len(devices))
	for _, d := range devices {
		out = append(out, TunDevice{
			Name:       d.Name,
			InstanceID: d.InstanceID,
			GUID:       guidFromInstanceID(d.InstanceID),
			Bound:      d.active(),
			Problem:    d.Problem,
		})
	}
	return out, nil
}

// RemoveTunDeviceByID removes one device by its instance ID, after checking that
// it is safe: never a bound device.
//
// This is the explicit, user-initiated path for leftovers ("删除旧设备"). The
// automatic paths stay narrow on purpose; this one takes the exact device the user
// pointed at, so there is no guessing by name.
func RemoveTunDeviceByID(instanceID string) error {
	devices, err := listWintunDevices()
	if err != nil {
		return fmt.Errorf("枚举 TUN 设备失败: %w", err)
	}
	for _, d := range devices {
		if !strings.EqualFold(d.InstanceID, instanceID) {
			continue
		}
		if d.active() {
			return fmt.Errorf("设备 %s 正在使用，不能删除", d.Name)
		}
		if err := removeWintunDevice(d.InstanceID); err != nil {
			return err
		}
		refreshWintunDevices()
		return nil
	}
	return fmt.Errorf("设备 %s 不存在", instanceID)
}
