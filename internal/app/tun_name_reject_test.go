package app

import "testing"

// "Meta" is the default adapter name of every sing-tun client, and the GUID is
// derived from the name, so using it shares ONE Wintun device with Clash Verge,
// FlClash and everything else on the machine. The app also refuses to delete that
// name (it cannot tell whose tunnel it is), so a device created under it could
// never be cleaned up. It must be rejected at the source.
func TestValidateTunDeviceRejectsSharedName(t *testing.T) {
	for _, name := range []string{"Meta", "meta", "META", " Meta "} {
		if msg := validateTunDevice(name); msg == "" {
			t.Fatalf("%q was accepted; it is the shared sing-tun default", name)
		}
	}
	if msg := validateTunDevice("myclash"); msg != "" {
		t.Fatalf("myclash rejected: %s", msg)
	}
}

// One place decides the fallback name.
func TestNormalizeTunDevice(t *testing.T) {
	if got := normalizeTunDevice(""); got != defaultTunDeviceName {
		t.Fatalf("empty = %q", got)
	}
	if got := normalizeTunDevice("   "); got != defaultTunDeviceName {
		t.Fatalf("blank = %q", got)
	}
	if got := normalizeTunDevice("my-tun"); got != "my-tun" {
		t.Fatalf("custom = %q", got)
	}
}
