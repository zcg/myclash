package app

import "testing"

// The adapter name is the identity: mihomo passes it straight to
// WintunCreateAdapter and derives the GUID from it, so the same name always
// means the same device. Matching must be by name, and must never latch onto a
// different adapter that merely shares a prefix (wlan vs wlan-ac), because that
// would report "TUN running" for a physical NIC.
func TestHasDeviceSuffix(t *testing.T) {
	cases := []struct {
		name   string
		device string
		want   bool
	}{
		{"myclash", "myclash", false},  // exact is pass 1, not a suffix
		{"myclash 2", "myclash", true},
		{"myclash 10", "myclash", true},
		{"myclash#3", "myclash", true},
		{"myclash-4", "myclash", true},
		{"myclash-tun", "myclash", false}, // different name, not a duplicate
		{"wlan-ac", "wlan", false},
		{"wlan2", "wlan", true},
		{"myclashx2", "myclash", false},
		{"myclash ", "myclash", false},
		{"MyClash 2", "myclash", true},
	}
	for _, c := range cases {
		if got := hasDeviceSuffix(c.name, c.device); got != c.want {
			t.Errorf("hasDeviceSuffix(%q, %q) = %v, want %v", c.name, c.device, got, c.want)
		}
	}
}

// An invalid adapter name must be rejected before it reaches the driver, with a
// message the user can act on.
func TestValidateTunDevice(t *testing.T) {
	valid := []string{"myclash", "myclash-tun", "Tun0", "我的网卡"}
	for _, name := range valid {
		if msg := validateTunDevice(name); msg != "" {
			t.Errorf("validateTunDevice(%q) rejected: %s", name, msg)
		}
	}
	invalid := []string{"", " a", "a ", `a\b`, `a/b`, `a:b`, "*", "WLAN", "以太网"}
	for _, name := range invalid {
		if msg := validateTunDevice(name); msg == "" {
			t.Errorf("validateTunDevice(%q) accepted, want rejection", name)
		}
	}
}
