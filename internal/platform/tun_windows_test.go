package platform

import "testing"

// Wintun devices are shared by every Clash/VPN client on the machine. Removing
// all of them (which an earlier version did) deletes the user's other tools and
// even myclash's own adapter right after it was created, so ownership is tested
// here explicitly.
func TestWintunDeviceOwnership(t *testing.T) {
	// The GUIDs sing-tun derives from an adapter name, verified against live
	// adapters on this machine.
	const (
		guidMyclash = "{6342D158-B613-F80C-4E13-97C9A1E22F51}"
		guidMeta    = "{0AFD3ED9-02C8-0811-124D-1682118B6574}"
		guidBettbox = "{46FB3174-C354-205D-72DF-C7CFA0D32EAC}"
	)
	SetTunDeviceGUID(func(name string) string {
		switch name {
		case "myclash":
			return guidMyclash
		case "Meta":
			return guidMeta
		}
		return "{00000000-0000-0000-0000-000000000000}"
	})
	t.Cleanup(func() { tunDeviceGUID = func(string) string { return "" } })

	cases := []struct {
		name   string
		id     string
		friend string
		device string
		want   bool
	}{
		// Identity is the GUID: the friendly name is whatever Windows chose.
		{"ours by guid, renamed", `SWD\WINTUN\` + guidMyclash, "本地连接 2", "myclash", true},
		{"ours by guid, tunnel type name", `SWD\WINTUN\` + guidMyclash, "Meta Tunnel", "myclash", true},
		// mihomo's own default name is ours only when we asked for it.
		{"meta is not ours by default", `SWD\WINTUN\` + guidMeta, "Meta Tunnel", "myclash", false},
		{"meta is ours when configured", `SWD\WINTUN\` + guidMeta, "Meta Tunnel", "Meta", true},
		// Another client's adapter must never be removed, whatever it is called.
		{"other client by guid", `SWD\WINTUN\` + guidBettbox, "Meta Tunnel", "myclash", false},
		{"other client by guid, same display name", `SWD\WINTUN\` + guidBettbox, "myclash", "myclash", false},
		// A GUID-bearing device is judged by GUID alone: its name cannot promote it.
		{"foreign guid with our display name", `SWD\WINTUN\` + guidBettbox, "myclash", "myclash", false},
		// Legacy instance IDs carry no GUID, so an exact name is the only evidence.
		{"legacy id, matching name", `ROOT\WINTUN\0000`, "myclash", "myclash", true},
		{"legacy id, other name", `ROOT\WINTUN\0000`, "vEthernet (Default Switch)", "myclash", false},
		// Deletion is not undoable, so the fallback is exact: another client's
		// "Meta Tunnel" must not be taken for our "Meta".
		{"legacy id, prefixed name is not ours", `ROOT\WINTUN\0000`, "Meta Tunnel", "Meta", false},
		{"legacy id, numbered variant is not ours", `ROOT\WINTUN\0000`, "myclash #2", "myclash", false},
		{"empty device defaults to myclash", `SWD\WINTUN\` + guidMyclash, "Meta Tunnel", "", true},
	}
	for _, c := range cases {
		d := wintunDevice{ID: c.id, Name: c.friend, Status: "OK"}
		if got := d.isOurs(c.device); got != c.want {
			t.Errorf("isOurs(%q / %q, device=%q) = %v, want %v", c.id, c.friend, c.device, got, c.want)
		}
	}
}

// The enumeration filter must match the instance IDs Windows actually reports.
// The old `ROOT\WINTUN\*` filter matched nothing, which is why stale adapters
// were never cleaned up.
func TestIsWintunInstance(t *testing.T) {
	cases := []struct {
		id   string
		want bool
	}{
		{`SWD\WINTUN\{0AFD3ED9-02C8-0811-124D-1682118B6574}`, true},
		{`swd\wintun\{0AFD3ED9-02C8-0811-124D-1682118B6574}`, true},
		{`ROOT\WINTUN\0000`, true},
		{`ROOT\VMWARE\0001`, false},
		{`PCI\VEN_10EC&DEV_8125\01000000684CE00000`, false},
		{`BTH\MS_BTHPAN\8&7c92889&0&2`, false},
		{`SWD\MSRRAS\MS_PPTPMINIPORT`, false},
	}
	for _, c := range cases {
		if got := isWintunInstance(c.id); got != c.want {
			t.Errorf("isWintunInstance(%q) = %v, want %v", c.id, got, c.want)
		}
	}
}

func TestGUIDFromInstanceID(t *testing.T) {
	cases := []struct {
		id   string
		want string
	}{
		{`SWD\WINTUN\{0AFD3ED9-02C8-0811-124D-1682118B6574}`, "{0AFD3ED9-02C8-0811-124D-1682118B6574}"},
		{`swd\wintun\{0afd3ed9-02c8-0811-124d-1682118b6574}`, "{0AFD3ED9-02C8-0811-124D-1682118B6574}"},
		{`ROOT\WINTUN\0000`, ""},
		{`ROOT\WINTUN\{unterminated`, ""},
		{``, ""},
	}
	for _, c := range cases {
		if got := guidFromInstanceID(c.id); got != c.want {
			t.Errorf("guidFromInstanceID(%q) = %q, want %q", c.id, got, c.want)
		}
	}
}
