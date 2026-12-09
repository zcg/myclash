//go:build windows

package platform

import "testing"

// Ownership is by name-derived GUID, never by "looks like ours".
//
// The shared fallback name "Meta" is rejected even when it is passed in: every
// sing-tun client derives the same GUID for it, so deleting that device deletes
// a stranger's tunnel.
func TestIsOursRejectsSharedFallbackName(t *testing.T) {
	SetTunDeviceGUID(func(name string) string {
		if name == "myclash" {
			return "{6342D158-B613-F80C-4E13-97C9A1E22F51}"
		}
		return "{00000000-0000-0000-0000-000000000000}"
	})
	t.Cleanup(func() { tunDeviceGUID = func(string) string { return "" } })

	d := wintunDevice{InstanceID: `SWD\WINTUN\{6342D158-B613-F80C-4E13-97C9A1E22F51}`, Name: "Meta Tunnel"}
	if !d.isOurs([]string{"myclash"}) {
		t.Fatal("device with our GUID was not recognised")
	}
	if d.isOurs([]string{"Meta"}) {
		t.Fatal("the shared fallback name must never match")
	}
	if (wintunDevice{InstanceID: `ROOT\WINTUN\0000`, Name: "myclash"}).isOurs([]string{"myclash"}) {
		t.Fatal("a device without a GUID was treated as ours")
	}
}

// A bound device is in use and must never be removed, whoever created it.
func TestBoundDeviceIsActive(t *testing.T) {
	if (wintunDevice{LUID: 0}).active() {
		t.Fatal("unbound device reported active")
	}
	if !(wintunDevice{LUID: 0x1234}).active() {
		t.Fatal("bound device reported inactive")
	}
}
