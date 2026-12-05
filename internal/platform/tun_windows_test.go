package platform

import "testing"

// Wintun devices are shared by every Clash/VPN client on the machine, and the
// GUID is derived from the adapter name, not from the creating process. Deleting
// the wrong one tears down a live tunnel, so ownership is tested explicitly.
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
		names  []string
		want   bool
	}{
		// The device is matched by the GUID of a name this app asked for; the
		// friendly name is whatever Windows chose.
		{"ours by guid, renamed", `SWD\WINTUN\` + guidMyclash, "本地连接 2", []string{"myclash"}, true},
		{"ours by guid, tunnel type name", `SWD\WINTUN\` + guidMyclash, "Meta Tunnel", []string{"myclash"}, true},
		// "Meta" is never passed as a deletable name, so a Meta device is foreign
		// even when its friendly name matches what we display.
		{"meta device is foreign", `SWD\WINTUN\` + guidMeta, "Meta Tunnel", []string{"myclash"}, false},
		// Another client's adapter must never be matched, whatever it is called.
		{"other client by guid", `SWD\WINTUN\` + guidBettbox, "Meta Tunnel", []string{"myclash"}, false},
		{"other client by guid, same display name", `SWD\WINTUN\` + guidBettbox, "myclash", []string{"myclash"}, false},
		// A legacy instance ID carries no GUID, so there is no identity at all.
		// It is never ours: guessing by name is how a foreign device got deleted.
		{"legacy id, matching name", `ROOT\WINTUN\0000`, "myclash", []string{"myclash"}, false},
		{"legacy id, other name", `ROOT\WINTUN\0000`, "vEthernet (Default Switch)", []string{"myclash"}, false},
		{"empty name list", `SWD\WINTUN\` + guidMyclash, "Meta Tunnel", nil, false},
		{"multiple names, match on second", `SWD\WINTUN\` + guidMyclash, "x", []string{"other", "myclash"}, true},
	}
	for _, c := range cases {
		d := wintunDevice{ID: c.id, Name: c.friend, Status: "OK"}
		if got := d.isOurs(c.names); got != c.want {
			t.Errorf("isOurs(%q / %q, names=%v) = %v, want %v", c.id, c.friend, c.names, got, c.want)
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
		// A vendor device that merely mentions WINTUN in the middle is not one.
		{`PCI\VEN_1234&WINTUN_HELPER\0000`, false},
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
		// Braces alone are not an identity: the content must be GUID-shaped.
		{`SWD\WINTUN\{not-a-guid}`, ""},
		{`SWD\WINTUN\{1234}`, ""},
	}
	for _, c := range cases {
		if got := guidFromInstanceID(c.id); got != c.want {
			t.Errorf("guidFromInstanceID(%q) = %q, want %q", c.id, got, c.want)
		}
	}
}
