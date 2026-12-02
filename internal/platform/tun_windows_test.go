package platform

import "testing"

// Wintun devices are shared by every Clash/VPN client on the machine. Removing
// all of them (which an earlier version did) deletes the user's other tools and
// even myclash's own adapter right after it was created, so ownership is tested
// here explicitly.
func TestWintunDeviceOwnership(t *testing.T) {
	cases := []struct {
		name   string
		device string
		want   bool
	}{
		{"myclash", "myclash", true},
		{"myclash #2", "myclash", true},
		{"本地连接 2", "myclash", false},
		{"Wintun Userspace Tunnel", "myclash", false},
		{"vEthernet (Default Switch)", "myclash", false},
		{"MyClash", "myclash", true},
		{"myclash", "", true},
	}
	for _, c := range cases {
		d := wintunDevice{ID: `ROOT\WINTUN\0000`, Name: c.name, Status: "OK"}
		if got := d.isOurs(c.device); got != c.want {
			t.Errorf("isOurs(%q, device=%q) = %v, want %v", c.name, c.device, got, c.want)
		}
	}
}
