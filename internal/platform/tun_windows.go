//go:build windows

package platform

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Wintun adapters are machine-wide devices, and every Clash/VPN client shares
// the same name→GUID mapping: sing-tun derives the GUID from the adapter name
// (md5("wintun"+name)), so "Meta" is the same GUID in myclash, Clash Verge and
// any other client using sing-tun's default. A GUID therefore proves *which
// name* a device has, never *who created it*. Deleting by GUID alone tears down
// another client's live tunnel, which is not undoable.
//
// The rules below follow from that:
//
//  1. Only the device names this app actually asked for are considered. "Meta"
//     (mihomo's fallback name) is never one of them: it exists on any machine
//     running a sing-tun based client, so treating it as ours deletes a
//     stranger's adapter.
//  2. A device that currently has a live network adapter is never removed.
//  3. A device is only removed when the pnputil result is checked, and the
//     enumeration itself is trusted only when it produced output.
const wintunDevicesScript = `$ErrorActionPreference='SilentlyContinue'
Get-PnpDevice -Class Net | Where-Object { $_.InstanceId -like '*WINTUN*' } |
  ForEach-Object { $_.InstanceId + "|" + $_.FriendlyName + "|" + $_.Status }
`

type wintunDevice struct {
	ID     string
	Name   string
	Status string
}

// guidFromInstanceID extracts the adapter GUID from a Wintun instance ID.
//
// Wintun registers its adapters as software devices, so the instance ID looks
// like `SWD\WINTUN\{0AFD3ED9-02C8-0811-124D-1682118B6574}`. Older drivers and
// other tools report `ROOT\WINTUN\0000`, which carries no GUID at all (and is
// why a device without a GUID is never considered ours).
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

// isWintunInstance reports whether id belongs to a Wintun adapter.
//
// The previous filter was `ROOT\WINTUN\*`, which matches nothing on current
// Windows: the devices are `SWD\WINTUN\{GUID}`. The match is kept narrow on
// purpose; a bare `*WINTUN*` also matches unrelated vendor devices.
func isWintunInstance(id string) bool {
	u := strings.ToUpper(id)
	return strings.HasPrefix(u, `SWD\WINTUN\{`) || strings.HasPrefix(u, `ROOT\WINTUN\`)
}

// listWintunDevices enumerates Wintun PnP devices. The error matters: callers
// must not treat "PowerShell failed" as "nothing is installed" when the next
// step is a deletion.
func listWintunDevices() ([]wintunDevice, error) {
	out, err := runPowerShell(wintunDevicesScript)
	if err != nil {
		return nil, err
	}
	var devices []wintunDevice
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !isWintunInstance(line) {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 3 {
			continue
		}
		devices = append(devices, wintunDevice{ID: parts[0], Name: parts[1], Status: parts[2]})
	}
	return devices, nil
}

// tunDeviceGUID is set by the app layer, which knows how sing-tun derives the
// GUID from the adapter name. It is a variable rather than a copy of the
// algorithm so the two cannot drift apart.
var tunDeviceGUID = func(name string) string { return "" }

// SetTunDeviceGUID installs the GUID derivation used to recognise this app's
// own Wintun devices. Call it once during startup, before any TUN work.
func SetTunDeviceGUID(fn func(name string) string) {
	if fn != nil {
		tunDeviceGUID = fn
	}
}

// isOurs reports whether a device belongs to this app.
//
// The name is not an identity: two clients can create the same name (and thus
// the same GUID), and Windows renames adapters freely. What makes a device ours
// is that this app asked for that name in the config it just loaded. Callers
// therefore pass only those names, and a device matches when its GUID is the one
// derived from one of them.
func (d wintunDevice) isOurs(names []string) bool {
	guid := guidFromInstanceID(d.ID)
	if guid == "" {
		// A legacy ROOT\WINTUN\NNNN device has no GUID. There is no way to tell
		// whose it is, so it is never deleted automatically.
		return false
	}
	for _, name := range names {
		if name != "" && strings.EqualFold(guid, tunDeviceGUID(name)) {
			return true
		}
	}
	return false
}

// activeAdapter reports whether a network adapter (a live interface, not just a
// PnP entry) currently exists for the device.
//
// An adapter that is present is in use by someone: our own running core, or
// another client that opened the same device. The status field cannot answer
// this: a device can be "Unknown" while still bound, and "OK" while idle.
func activeAdapter(guid string) bool {
	if guid == "" {
		return false
	}
	guids, err := adapterGUIDs()
	if err != nil {
		// Cannot tell: treat it as in use. Wrongly keeping a device is
		// recoverable; wrongly deleting a live tunnel is not.
		return true
	}
	for _, g := range guids {
		if strings.EqualFold(g, guid) {
			return true
		}
	}
	return false
}

// removeStale removes the devices of ours that are not currently active.
func removeStale(names []string, skipActive bool) ([]string, error) {
	devices, err := listWintunDevices()
	if err != nil {
		return nil, fmt.Errorf("枚举 TUN 设备失败: %w", err)
	}
	var removed, failed, keptActive []string
	for _, d := range devices {
		if !d.isOurs(names) {
			continue
		}
		if skipActive && activeAdapter(guidFromInstanceID(d.ID)) {
			keptActive = append(keptActive, d.Name)
			continue
		}
		if err := removeDevice(d.ID); err != nil {
			failed = append(failed, d.Name+" ("+d.ID+"): "+err.Error())
			continue
		}
		removed = append(removed, d.Name)
	}
	_ = keptActive
	if len(failed) > 0 {
		return removed, fmt.Errorf("旧 TUN 设备未能删除: %s", strings.Join(failed, "; "))
	}
	return removed, nil
}

// RemoveStaleTunAdapters removes leftover devices created under one of the
// given names by a previous run.
//
// It is called before a new core starts, so a device of this app cannot be in
// use; anything with a live adapter is left alone regardless. Names that are
// not this app's must not be passed in (see the note at the top of this file).
func RemoveStaleTunAdapters(names ...string) error {
	_, err := removeStale(names, true)
	return err
}

// RemoveTunAdapter removes this app's device when TUN is turned off or the app
// quits. The core is stopped first, so nothing of ours can be using it; a
// device that still has a live adapter belongs to another client and is kept.
func RemoveTunAdapter(names ...string) error {
	_, err := removeStale(names, true)
	return err
}

// HasTunAdapter reports whether a device for one of the names is present.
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

// TunAdapterNames lists the device names found for the given names, for
// diagnostics.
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

// removeDevice removes a PnP device with pnputil, which ships with Windows.
func removeDevice(id string) error {
	out, err := run("pnputil", "/remove-device", id)
	if err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(out))
	}
	return nil
}

// run executes a helper tool with a bounded wait. It uses CommandContext so the
// process is reaped (cmd.Wait returns) even when the pipes stay open; the old
// "return on timeout and abandon the goroutine" leaked both.
func run(name string, args ...string) (string, error) {
	if isQuiet() {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("%s timeout", name)
	}
	return string(out), err
}

// adapterGUIDs returns the interface GUIDs of the live network adapters.
func adapterGUIDs() ([]string, error) {
	adapters, err := adapterGUIDList()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(adapters))
	for _, a := range adapters {
		out = append(out, a.GUID)
	}
	return out, nil
}

type adapterGUID struct {
	Name string
	GUID string
}

// adapterGUIDList is the shared enumeration behind AdapterGUIDMap and
// activeAdapter. It caches for a moment because the probe loop asks repeatedly
// while an adapter is being created.
var (
	adapterGUIDMu     sync.Mutex
	adapterGUIDAt     time.Time
	adapterGUIDCached []adapterGUID
	adapterGUIDErr    error
)

const adapterGUIDTTL = 1500 * time.Millisecond

// resetAdapterGUIDCache forces the next read to hit the system. Tests use it;
// production reads are naturally refreshed by the TTL.
func resetAdapterGUIDCache() {
	adapterGUIDMu.Lock()
	adapterGUIDCached = nil
	adapterGUIDAt = time.Time{}
	adapterGUIDErr = nil
	adapterGUIDMu.Unlock()
}

func adapterGUIDList() ([]adapterGUID, error) {
	adapterGUIDMu.Lock()
	if adapterGUIDCached != nil && time.Since(adapterGUIDAt) < adapterGUIDTTL {
		list, err := adapterGUIDCached, adapterGUIDErr
		adapterGUIDMu.Unlock()
		return list, err
	}
	adapterGUIDMu.Unlock()

	out, err := runHidden("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden",
		"-Command", `Get-NetAdapter | ForEach-Object { $_.Name + "|" + $_.InterfaceGuid }`)
	var list []adapterGUID
	if err != nil {
		if !isQuiet() {
			// A failed enumeration is not "no adapters": the caller must be able
			// to refuse to delete rather than guess.
			adapterGUIDMu.Lock()
			adapterGUIDCached, adapterGUIDAt, adapterGUIDErr = nil, time.Now(), err
			adapterGUIDMu.Unlock()
			return nil, err
		}
	} else {
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "|", 2)
			if len(parts) != 2 {
				continue
			}
			name := strings.TrimSpace(parts[0])
			guid := strings.TrimSpace(parts[1])
			if name != "" && guid != "" {
				list = append(list, adapterGUID{Name: name, GUID: guid})
			}
		}
	}
	adapterGUIDMu.Lock()
	adapterGUIDCached, adapterGUIDAt, adapterGUIDErr = list, time.Now(), nil
	adapterGUIDMu.Unlock()
	return list, nil
}

// runPowerShell runs a non-interactive PowerShell script through run().
func runPowerShell(script string) (string, error) {
	return run("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
}
