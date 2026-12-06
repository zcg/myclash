package app

import "testing"

// The adapter is identified by the GUID that sing-tun derives from its name:
//
//	md5("wintun" + name), laid out as a little-endian Windows GUID
//
// This must match byte-for-byte what WintunCreateAdapter receives, or the probe
// looks for a GUID that never exists and reports "adapter not found" forever.
func TestTunAdapterGUID(t *testing.T) {
	cases := []struct{ device, want string }{
		{"myclash", "{6342D158-B613-F80C-4E13-97C9A1E22F51}"},
		{"Meta", "{0AFD3ED9-02C8-0811-124D-1682118B6574}"},
	}
	for _, c := range cases {
		if got := tunAdapterGUID(c.device); got != c.want {
			t.Errorf("tunAdapterGUID(%q) = %s, want %s", c.device, got, c.want)
		}
	}
	// Different names must not collide.
	if tunAdapterGUID("myclash") == tunAdapterGUID("myclash2") {
		t.Error("distinct device names produced the same GUID")
	}
}

// The live value this was verified against: a real adapter named "Meta" on this
// machine has GUID {0AFD3ED9-02C8-0811-124D-1682118B6574}.
func TestTunAdapterGUIDMeta(t *testing.T) {
	if got := tunAdapterGUID("Meta"); got != "{0AFD3ED9-02C8-0811-124D-1682118B6574}" {
		t.Fatalf("tunAdapterGUID(Meta) = %s, want {0AFD3ED9-02C8-0811-124D-1682118B6574}", got)
	}
}
