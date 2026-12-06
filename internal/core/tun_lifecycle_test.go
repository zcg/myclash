package core

import (
	"testing"

	mihomoconfig "github.com/metacubex/mihomo/config"
)

// Stop must remove the device, not just close its handle.
//
// sing-tun's NativeTun.Close ends the session and closes the Wintun adapter
// handle; the PnP device stays registered. Measured before this was fixed: after
// Stop the adapter was still listed by GetAdaptersAddresses under our GUID, so
// every TUN session left a device behind and the promise "关闭 TUN 会删除虚拟网卡"
// was false.
//
// The removal is driven by the device name the config asked for, and only that
// name: the GUID derived from it is the sole match.
func TestTunDeviceFromConfig(t *testing.T) {
	tunOn := &mihomoconfig.Config{General: &mihomoconfig.General{}}
	tunOn.General.Tun.Enable = true
	tunOn.General.Tun.Device = "myclash"
	if got := tunDeviceFromConfig(tunOn); got != "myclash" {
		t.Fatalf("device = %q, want myclash", got)
	}

	tunOff := &mihomoconfig.Config{General: &mihomoconfig.General{}}
	tunOff.General.Tun.Enable = false
	tunOff.General.Tun.Device = "myclash"
	if got := tunDeviceFromConfig(tunOff); got != "" {
		t.Fatalf("disabled TUN must not name a device to remove, got %q", got)
	}

	if got := tunDeviceFromConfig(nil); got != "" {
		t.Fatalf("nil config = %q", got)
	}
}
