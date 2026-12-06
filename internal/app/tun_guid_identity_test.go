package app

import "testing"

// The identity of a Wintun adapter is its GUID, and only its GUID.
//
// Measured on a live machine with TUN up:
//
//	Wintun PnP device  name="Meta Tunnel"  instance GUID={6342D158-B613-F80C-4E13-97C9A1E22F51}
//	live adapter       name="myclash"      TCPIP GUID   ={6342D158-B613-F80C-4E13-97C9A1E22F51}
//
// Two facts follow, and both used to be wrong in this code:
//
//   - The device's friendly name is the TunnelType ("Meta Tunnel"), not the
//     adapter name. Matching by name could never find our adapter.
//   - The PnP instance GUID and the TCPIP adapter GUID are the same value, which
//     is what makes one lookup table enough.
//
// The derivation itself must match sing-tun exactly: md5("wintun"+name) laid out
// as a Windows GUID (three little-endian words, then eight bytes verbatim).
func TestTunAdapterGUIDMatchesSingTun(t *testing.T) {
	cases := map[string]string{
		"myclash": "{6342D158-B613-F80C-4E13-97C9A1E22F51}",
		"Meta":    "{0AFD3ED9-02C8-0811-124D-1682118B6574}",
	}
	for name, want := range cases {
		if got := tunAdapterGUID(name); got != want {
			t.Fatalf("GUID(%q) = %s, want %s", name, got, want)
		}
	}
}

// adapterForDevice must find the adapter by GUID, ignoring case, and must not
// fall back to matching a name.
func TestAdapterForDeviceUsesGUIDOnly(t *testing.T) {
	guids := map[string]string{
		"myclash": "{6342d158-b613-f80c-4e13-97c9a1e22f51}", // lower case on purpose
		"Meta":    "{0AFD3ED9-02C8-0811-124D-1682118B6574}", // someone else's tunnel
	}
	name, ok := adapterForDevice(guids, "myclash")
	if !ok || name != "myclash" {
		t.Fatalf("did not find ours by GUID: %q %v", name, ok)
	}
	// A machine where only another client's adapter exists must not report ours.
	only := map[string]string{"Meta": "{0AFD3ED9-02C8-0811-124D-1682118B6574}"}
	if name, ok := adapterForDevice(only, "myclash"); ok {
		t.Fatalf("reported a stranger's adapter as ours: %q", name)
	}
}
