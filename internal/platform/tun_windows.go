//go:build windows

package platform

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Wintun adapters are machine-wide devices. Two rules matter:
//
//  1. Never remove one that another program is using. Wintun devices are
//     shared by every Clash/VPN client on the machine, so a blanket
//     "remove all Wintun devices" breaks the user's other tools.
//  2. Myclash's own device is identified by the GUID that sing-tun derives from
//     the adapter name (md5("wintun"+name)), because Windows may rename the
//     friendly name to anything.
//
// The helper functions below therefore always filter by GUID, and a device that
// currently has a live adapter is never touched.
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
// other tools report `ROOT\WINTUN\0000`, which carries no GUID at all.
func guidFromInstanceID(id string) string {
	open := strings.LastIndexByte(id, '{')
	if open < 0 {
		return ""
	}
	closeIdx := strings.LastIndexByte(id, '}')
	if closeIdx <= open {
		return ""
	}
	return strings.ToUpper(id[open : closeIdx+1])
}

// isWintunInstance reports whether id belongs to a Wintun adapter.
//
// The previous filter was `ROOT\WINTUN\*`, which matches nothing on current
// Windows: the devices are `SWD\WINTUN\{GUID}`. That is why no stale adapter
// was ever cleaned up and three "Meta Tunnel" ghosts accumulated.
func isWintunInstance(id string) bool {
	return strings.Contains(strings.ToUpper(id), `\WINTUN\`)
}

func listWintunDevices() []wintunDevice {
	out, err := runPowerShell(wintunDevicesScript)
	if err != nil {
		return nil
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
	return devices
}

// isOurs reports whether a device belongs to this app.
//
// The GUID is the identity and the only authority: it is what sing-tun hands to
// WintunCreateAdapter, derived from the adapter name, so a given name always maps
// to exactly one device. Windows renames adapters freely ("Meta Tunnel",
// "本地连接 2") and another client may pick the same display name, so a name
// match can identify someone else's adapter as ours — and deletion is not
// undoable.
//
// The name is consulted only for instance IDs that carry no GUID at all (the
// legacy `ROOT\WINTUN\0000` form), and then only as an exact match: a prefix
// match would treat another client's "Meta Tunnel" as our "Meta" and delete it.
func (d wintunDevice) isOurs(device string) bool {
	if device == "" {
		device = "myclash"
	}
	if guid := guidFromInstanceID(d.ID); guid != "" {
		return strings.EqualFold(guid, tunDeviceGUID(device))
	}
	return strings.EqualFold(d.Name, device)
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

// removeStale removes every device of ours that is not currently active.
//
// A device is considered active while it is in use: Windows reports "OK" and an
// adapter exists for it. Removing those would tear down a live tunnel (another
// client, or our own running core).
func removeStale(name string, active func(wintunDevice) bool) ([]string, error) {
	var removed []string
	var failed []string
	for _, d := range listWintunDevices() {
		if !d.isOurs(name) {
			continue
		}
		if active != nil && active(d) {
			continue
		}
		if err := removeDevice(d.ID); err != nil {
			failed = append(failed, d.Name+" ("+d.ID+")")
			continue
		}
		removed = append(removed, d.Name)
	}
	if len(failed) > 0 {
		return removed, fmt.Errorf("旧 TUN 设备未能删除: %s", strings.Join(failed, ", "))
	}
	return removed, nil
}

// RemoveStaleTunAdapters removes leftover myclash devices from a previous run.
// Devices of other programs are never touched, and a device with a live adapter
// is left alone: it is only called before a new core starts, when no adapter of
// ours can be in use.
func RemoveStaleTunAdapters(name string) error {
	_, err := removeStale(name, func(d wintunDevice) bool {
		return d.Status == "OK" && AdapterGUIDExists(guidFromInstanceID(d.ID))
	})
	return err
}

// RemoveTunAdapter removes myclash's own Wintun device. It is called when TUN
// is turned off, on quit, and by the abnormal-exit guard.
func RemoveTunAdapter(name string) error {
	_, err := removeStale(name, nil)
	return err
}

// HasTunAdapter reports whether a myclash Wintun device is present.
func HasTunAdapter(name string) bool {
	for _, d := range listWintunDevices() {
		if d.isOurs(name) {
			return true
		}
	}
	return false
}

// TunAdapterNames lists myclash device names, for diagnostics.
func TunAdapterNames(name string) []string {
	var names []string
	for _, d := range listWintunDevices() {
		if d.isOurs(name) {
			names = append(names, d.Name)
		}
	}
	return names
}

// removeDevice removes a PnP device with pnputil, which ships with Windows.
func removeDevice(id string) error {
	_, err := run("pnputil", "/remove-device", id)
	return err
}

func run(name string, args ...string) (string, error) {
	if isQuiet() {
		return "", nil
	}
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	done := make(chan struct{})
	var out []byte
	var err error
	go func() {
		out, err = cmd.CombinedOutput()
		close(done)
	}()
	select {
	case <-done:
		return string(out), err
	case <-time.After(20 * time.Second):
		// cmd.Process is nil when the executable could not be started at all
		// (a missing powershell.exe, a blocked AppLocker rule). Killing it then
		// panicked on a nil pointer and took the whole app down during quit
		// cleanup — see the stack in logs/crash.log.
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		// Deliberately not waiting for the goroutine: a killed process can leave
		// its pipes open, and CombinedOutput then blocks long past the timeout,
		// which turned a bounded 20s wait into a hang. The result is discarded
		// anyway, and the goroutine ends once the OS reaps the process.
		return "", fmt.Errorf("%s timeout", name)
	}
}

func runPowerShell(script string) (string, error) {
	return run("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
}
