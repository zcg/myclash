package config

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// runtimeTun builds a runtime config for one profile, optionally with a global
// script, and returns the tun section the core would receive.
func runtimeTun(t *testing.T, script string, opts Options) map[string]any {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "profiles"), 0o700); err != nil {
		t.Fatal(err)
	}
	profiles := "schema: 1\nselected: p1\nitems:\n  - uid: p1\n    name: demo\n    source: local\n"
	if err := os.WriteFile(filepath.Join(dir, "profiles.yaml"), []byte(profiles), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := "proxies: []\nproxy-groups: []\nrules: []\n"
	if err := os.WriteFile(filepath.Join(dir, "profiles", "p1.yaml"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	if script != "" {
		if err := os.MkdirAll(filepath.Join(dir, "overrides"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "overrides", "global.js"), []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.Runtime(opts)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	tun, _ := doc["tun"].(map[string]any)
	return tun
}

func tunOpts(device string) Options {
	var o Options
	o.TUN.Enable = true
	o.TUN.Device = device
	o.TUN.MTU = 9200
	return o
}

// No script: the adapter name from the UI must reach the core unchanged.
func TestTunDeviceFromSettingsWithoutScript(t *testing.T) {
	tun := runtimeTun(t, "", tunOpts("my-tun"))
	if got, _ := tun["device"].(string); got != "my-tun" {
		t.Fatalf("device = %q, want my-tun", got)
	}
	if got, _ := tun["mtu"].(int); got != 9200 {
		t.Fatalf("mtu = %v, want 9200", got)
	}
}

// A script owns the routing shape of the tunnel, not its identity.
//
// Writing `config.tun = {...}` from a script is an explicit decision and the stack
// must follow it. But the adapter NAME is what lets this app find, inspect and
// remove the device it created; a script that rebuilds the tun block from scratch
// (the common shape in shared overrides) omits `device` without meaning to, and
// then mihomo silently uses a default name. The result was a core that ran with a
// tunnel nobody could see, and a UI that reported "adapter not created" with no
// error to show. The name and MTU are therefore re-asserted after the script.
func TestScriptControlsStackButNotAdapterIdentity(t *testing.T) {
	script := `function main(config) {
  config['tun'] = { enable: true, stack: 'gvisor' };
  return config;
}`
	tun := runtimeTun(t, script, tunOpts("my-tun"))
	if got, _ := tun["stack"].(string); got != "gvisor" {
		t.Fatalf("stack = %q, want gvisor (script should win)", got)
	}
	if got, _ := tun["device"].(string); got != "my-tun" {
		t.Fatalf("device = %q, want my-tun (the app must keep the identity)", got)
	}
	if got, _ := tun["mtu"].(int); got != 9200 {
		t.Fatalf("mtu = %v, want 9200", got)
	}
}
