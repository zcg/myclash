package app

import (
	"strings"
	"testing"

	"myclash/internal/config"
	"myclash/internal/core"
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
// that cannot exist, so the GUID derived from it matches nothing; the only way
// it could still report a hit is by falling back to a name match, which is
// exactly the false positive this guards against.
//
// The GUID is the identity: another client may well have an adapter called
// "Meta", and reporting it as ours would make the UI claim TUN works while the
// traffic goes through someone else's tunnel.
func TestProbeTunAdapterNoFalsePositive(t *testing.T) {
	const bogus = "myclash-does-not-exist"
	info := probeTUNAdapter(bogus)
	if !info.Checked {
		t.Fatal("probe did not run")
	}
	if info.Found {
		t.Fatalf("probe matched adapter %q for a device name that cannot exist", info.Name)
	}
}

// probeTUNByName is used when the core reports a device name that is neither the
// configured one nor mihomo's default. It must never invent an adapter: an
// unknown name has to come back as "not found".
func TestProbeTUNByNameRejectsUnknownName(t *testing.T) {
	info := probeTUNByName("myclash-no-such-adapter")
	if !info.Checked {
		t.Fatal("probe did not run")
	}
	if info.Found {
		t.Fatalf("probe invented adapter %q", info.Name)
	}
	// An empty name means the core could not be asked; that is not a match.
	if got := probeTUNByName(""); got.Found {
		t.Fatalf("empty name matched adapter %q", got.Name)
	}
}

// A name that exists but whose GUID is not the one we derive must not be
// accepted. This is the case where another client owns an adapter called "Meta"
// while our configured device is something else.
//
// The machine's real adapter table is not consulted: whether "Meta" happens to
// exist is a property of the developer's machine, not of the probe. The case is
// exercised by checking the GUID derivation itself, which is what the probe uses.
func TestProbeRejectsForeignAdapterWithOurDisplayName(t *testing.T) {
	// "Meta" always derives the same GUID; an adapter with a different GUID can
	// never be matched for that name.
	if strings.EqualFold(tunAdapterGUID(tunDefaultName), tunAdapterGUID("myclash")) {
		t.Fatal("distinct names must derive distinct GUIDs")
	}
	// The cleanup list must drop the shared fallback name: another client's
	// "Meta" device must never be a deletion candidate.
	a := newTestApp(t)
	a.tunDevice = tunDefaultName
	if names := a.tunCleanupNames(); len(names) != 0 {
		t.Fatalf("tunCleanupNames() = %v, want none for the shared fallback name", names)
	}
	a.tunDevice = "myclash"
	if names := a.tunCleanupNames(); len(names) != 1 || names[0] != "myclash" {
		t.Fatalf("tunCleanupNames() = %v, want [myclash]", names)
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

// A failed TUN must quote what mihomo actually said. "没有找到 TUN 网卡" alone
// sent users hunting for permission problems when the real cause was in the log.
func TestExplainTUNFailureQuotesCoreError(t *testing.T) {
	a := newTestApp(t)
	a.state.AppendLog(core.LogEntry{Type: "info", Payload: "[TCP] 127.0.0.1:1 --> example.com:443"})
	a.state.AppendLog(core.LogEntry{Type: "error",
		Payload: "Start TUN listening error: create adapter: Cannot create a file when that file already exists."})

	// The UI path classifies the newest core error; explainTUNFailure alone does
	// not scan logs (it runs on every frame and must stay cheap).
	a.setTUNFailure(a.lastTUNLogError())
	got := a.explainTUNFailure()
	if !strings.Contains(got, "Start TUN listening error") {
		t.Fatalf("explainTUNFailure did not quote the core error: %q", got)
	}
	if !strings.Contains(got, "already exists") {
		t.Fatalf("explainTUNFailure lost the cause: %q", got)
	}
}

// Unrelated log noise must not be presented as the reason TUN failed.
func TestExplainTUNFailureIgnoresUnrelatedLogs(t *testing.T) {
	a := newTestApp(t)
	a.state.AppendLog(core.LogEntry{Type: "error", Payload: "dial tcp 1.1.1.1:443: connectex: unreachable"})
	a.state.AppendLog(core.LogEntry{Type: "warning", Payload: "[TCP] dial 直连 error: timeout"})

	got := a.explainTUNFailure()
	if strings.Contains(got, "connectex") || strings.Contains(got, "timeout") {
		t.Fatalf("explainTUNFailure quoted unrelated noise: %q", got)
	}
}
