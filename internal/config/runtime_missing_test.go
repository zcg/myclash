package config

import (
	"os"
	"strings"
	"testing"
)

// A selected profile that cannot be read must be an error, never a silent
// fallback.
//
// Current() used to discard the read error. Runtime() then returned a minimal
// config with no proxies and no tun block, the core started successfully, and TUN
// never came up - with no log line explaining it, because mihomo was never asked
// to create an adapter. The user saw a healthy core and an empty TUN page.
func TestRuntimeReportsUnreadableProfile(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.AddLocal("demo", []byte("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Select(p.UID); err != nil {
		t.Fatal(err)
	}
	// Remove the bytes but keep the index entry, which is exactly the state a
	// permission change (or a half-synced disk) leaves behind.
	path := st.pathFor(p.UID)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil { // a directory cannot be read as YAML
		t.Fatal(err)
	}
	_, err = st.Runtime(Options{MixedPort: 7890, Mode: "rule", LogLevel: "info"})
	if err == nil {
		t.Fatal("Runtime silently fell back from an unreadable profile")
	}
	if !strings.Contains(err.Error(), "read profile") {
		t.Fatalf("error does not name the problem: %v", err)
	}
}

// No profile selected is still a legitimate state and keeps the fallback.
func TestRuntimeFallbackWithoutProfile(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out, err := st.Runtime(Options{MixedPort: 7893, Mode: "rule", LogLevel: "info"})
	if err != nil {
		t.Fatalf("fallback failed: %v", err)
	}
	if !strings.Contains(string(out), "mixed-port: 7893") {
		t.Fatalf("fallback missing the mixed port:\n%s", out)
	}
}

// A script runs last and may rebuild the document from scratch. The fields that
// decide which adapter is used must survive it.
//
// The user's override script constructed newConfig['tun'] by hand and omitted
// `device`. mihomo then fell back to its default adapter name, so the app looked
// for "myclash" while the core opened something else - and with no adapter
// created, nothing was logged. The TUN page showed a failing tunnel forever.
func TestScriptCannotDropTunDevice(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.AddLocal("demo", []byte("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Select(p.UID); err != nil {
		t.Fatal(err)
	}
	// A script in the shape of the popular shared overrides: build a new object.
	script := `function main(config) {
  return {
    'mixed-port': config['mixed-port'],
    tun: { enable: true, stack: 'mips', 'auto-route': true, 'dns-hijack': ['any:53'] }
  };
}`
	if err := st.SaveScriptOverride(p.UID, script); err != nil {
		t.Fatal(err)
	}
	out, err := st.Runtime(Options{
		MixedPort: 7890, Mode: "rule", LogLevel: "info",
		TUN: TUNOptions{Enable: true, Stack: "mips", Device: "myclash", MTU: 9000, AutoRoute: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if !strings.Contains(text, "device: myclash") {
		t.Fatalf("script dropped the device name:\n%s", text)
	}
	if !strings.Contains(text, "mtu: 9000") {
		t.Fatalf("script dropped the MTU:\n%s", text)
	}
}

// With TUN disabled the block is left alone: a script that enables it on purpose
// still works.
func TestScriptKeepsTunWhenAppDisabled(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.AddLocal("demo", []byte("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Select(p.UID); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveScriptOverride(p.UID, `function main(c) { c.tun = { enable: true, stack: 'gvisor' }; return c; }`); err != nil {
		t.Fatal(err)
	}
	out, err := st.Runtime(Options{MixedPort: 7890, Mode: "rule", LogLevel: "info"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "stack: gvisor") {
		t.Fatalf("script's own tun block was overwritten:\n%s", out)
	}
}
