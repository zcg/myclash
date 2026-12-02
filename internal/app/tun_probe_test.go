package app

import (
	"strings"
	"testing"

	"myclash/internal/config"
)

// TUN must describe the outcome, not the user's intent. The old UI showed
// "已启用 TUN" whenever the setting was on, even when no adapter existed.
func TestTunAdapterSummary(t *testing.T) {
	var info tunAdapterInfo
	if got := info.summary("myclash"); got != "尚未检测" {
		t.Fatalf("unchecked summary = %q", got)
	}
	info.Checked = true
	if got := info.summary("myclash"); !strings.Contains(got, "myclash") || !strings.Contains(got, "未找到") {
		t.Fatalf("missing adapter summary = %q", got)
	}
	info.Found = true
	info.Name = "myclash"
	info.Up = true
	info.MTU = 9000
	info.Addr = "198.18.0.1/30"
	got := info.summary("myclash")
	for _, want := range []string{"运行中", "9000", "198.18.0.1/30"} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary %q missing %q", got, want)
		}
	}
}

// probeTUNAdapter must not report an adapter by accident. It is given a name
// that cannot exist, and the machine has no adapter with it; the only way it
// could still report a hit is by matching something unrelated (an address, a
// prefix), which is exactly the false positive this guards against.
//
// Note: the candidate list also contains mihomo's own default name ("Meta"), so
// this cannot assert "not found" while a real TUN adapter is up on the machine.
// It asserts the reported name is plausible instead.
func TestProbeTunAdapterNoFalsePositive(t *testing.T) {
	const bogus = "myclash-does-not-exist"
	info := probeTUNAdapter(bogus)
	if !info.Checked {
		t.Fatal("probe did not run")
	}
	if info.Found && info.Name != tunDefaultName && !hasDeviceSuffix(info.Name, tunDefaultName) {
		t.Fatalf("probe matched an unrelated adapter %q", info.Name)
	}
}

// Name matching must not latch onto a longer, different name.
func TestHasDeviceSuffixRejectsDifferentNames(t *testing.T) {
	if hasDeviceSuffix("myclash-tun", "myclash") {
		t.Error("myclash-tun must not count as a numbered variant of myclash")
	}
	if !hasDeviceSuffix("myclash 2", "myclash") {
		t.Error("myclash 2 should count as a numbered variant")
	}
	if hasDeviceSuffix("Meta", "myclash") {
		t.Error("Meta is a different name, not a variant of myclash")
	}
}

// The TUN runtime block must be explicit: every field is written so omitted
// values cannot silently inherit mihomo defaults.
func TestTunRuntimeIsExplicit(t *testing.T) {
	st, err := config.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddLocal("demo", []byte("rules:\n  - MATCH,DIRECT\n")); err != nil {
		t.Fatal(err)
	}
	raw, err := st.Runtime(config.Options{
		MixedPort: 7890, Mode: "rule", LogLevel: "info",
		TUN: config.TUNOptions{
			Enable: true, Stack: "mips", Device: "myclash-test", MTU: 1500,
			AutoRoute: true, StrictRoute: true, DNSHijack: true,
		},
		DNS: config.DNSOptions{FakeIPRange: "198.18.0.1/16"},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		"device: myclash-test", "mtu: 1500", "auto-route: true", "strict-route: true",
		"dns-hijack:", "dns-mode: hijack", "gso: false", "fake-ip-range: 198.18.0.1/16",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("TUN runtime missing %q:\n%s", want, text)
		}
	}
}

// Unchecking DNS hijack must change the config: the key used to be omitted,
// which kept mihomo's non-empty default and made the checkbox a no-op.
func TestTunRuntimeRespectsDNSHijackOff(t *testing.T) {
	st, err := config.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddLocal("demo", []byte("rules:\n  - MATCH,DIRECT\n")); err != nil {
		t.Fatal(err)
	}
	raw, err := st.Runtime(config.Options{
		MixedPort: 7890, Mode: "rule", LogLevel: "info",
		TUN: config.TUNOptions{Enable: true, Stack: "mips", Device: "myclash", MTU: 9000, DNSHijack: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "any:53") {
		t.Fatalf("dns-hijack still set with the option off:\n%s", text)
	}
	if !strings.Contains(text, "dns-mode: native") {
		t.Fatalf("dns-mode not pinned to native:\n%s", text)
	}
}
