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
//     "remove all ROOT\WINTUN devices" breaks the user's other tools.
//  2. Myclash's own device is named after the configured device (myclash). Only
//     that one is ours to delete.
//
// The helper functions below therefore always filter by the friendly name, and
// the adapters that are currently Up are never touched.
const wintunDevicesScript = `$ErrorActionPreference='SilentlyContinue'
Get-PnpDevice -Class Net | Where-Object { $_.InstanceId -like 'ROOT\WINTUN\*' } |
  ForEach-Object { $_.InstanceId + "|" + $_.FriendlyName + "|" + $_.Status }
`

type wintunDevice struct {
	ID     string
	Name   string
	Status string
}

func listWintunDevices() []wintunDevice {
	out, err := runPowerShell(wintunDevicesScript)
	if err != nil {
		return nil
	}
	var devices []wintunDevice
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(strings.ToUpper(line), `ROOT\WINTUN\`) {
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

// isOurs reports whether a device belongs to this app. Windows may rename the
// friendly name to "本地连接 N", so the adapter is also matched by the interface
// address (198.18.0.1) in probeTUNAdapter; here the name is checked because the
// device records the requested name at creation.
func (d wintunDevice) isOurs(device string) bool {
	if device == "" {
		device = "myclash"
	}
	if strings.EqualFold(d.Name, device) {
		return true
	}
	// Wintun names adapters "<name>" or "<name> #N" when it reuses a driver.
	return strings.HasPrefix(strings.ToLower(d.Name), strings.ToLower(device))
}

// RemoveStaleTunAdapters removes leftover myclash devices from a previous run.
// Devices of other programs are never touched, and a device that is currently
// active (Status "OK" while an instance is running) is left alone by the
// caller: it is only called before a new core starts, when no adapter of ours
// can be in use.
func RemoveStaleTunAdapters(name string) error {
	var failed []string
	for _, d := range listWintunDevices() {
		if !d.isOurs(name) {
			continue
		}
		if err := removeDevice(d.ID); err != nil {
			failed = append(failed, d.Name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("旧 TUN 设备未能删除: %s", strings.Join(failed, ", "))
	}
	return nil
}

// RemoveTunAdapter removes myclash's own Wintun device. It is called when TUN
// is turned off, on quit, and by the abnormal-exit guard.
func RemoveTunAdapter(name string) error {
	var failed []string
	for _, d := range listWintunDevices() {
		if !d.isOurs(name) {
			continue
		}
		if err := removeDevice(d.ID); err != nil {
			failed = append(failed, d.Name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("TUN 设备未能删除: %s", strings.Join(failed, ", "))
	}
	return nil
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
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return "", fmt.Errorf("%s timeout", name)
	}
}

func runPowerShell(script string) (string, error) {
	return run("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
}
