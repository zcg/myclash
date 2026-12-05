package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/metacubex/mihomo/listener"
)

const testConfig = `
mixed-port: 0
allow-lan: false
mode: rule
log-level: warning
ipv6: false
proxies: []
proxy-groups: []
rules:
  - MATCH,DIRECT
`

// TestEmbeddedLifecycle is the proof that the in-process host is real: it
// starts mihomo, serves the REST API and stops without leaving the port bound.
func TestEmbeddedLifecycle(t *testing.T) {
	// mihomo keeps cache.db open until the process exits; leaving the temp dir
	// avoids a cleanup race that is not part of the lifecycle under test.
	home, err := os.MkdirTemp("", "myclash-core-")
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewEmbedded(home, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := h.Start(ctx, []byte(testConfig)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Stop(context.Background()) })

	c := NewClient(h.Endpoint())
	v, err := c.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v.Version == "" {
		t.Fatal("empty version")
	}
	proxies, err := c.Proxies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) == 0 {
		t.Fatal("no built-in proxies")
	}
	if err := h.SetMode(ctx, "direct"); err != nil {
		t.Fatal(err)
	}
	if err := h.Reload(ctx, []byte(testConfig)); err != nil {
		t.Fatal(err)
	}
	if err := h.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

// Stop must clear mihomo's remembered TUN config.
//
// executor.Shutdown closes the TUN listener, which deletes the adapter, but it
// leaves listener.LastTunConf set. ReCreateTun returns early when the incoming
// config equals LastTunConf, so a stop→start with an unchanged config skipped
// creating the adapter: the core came back running while TUN silently captured
// nothing. Clearing it on Stop is what makes the next start rebuild the adapter.
func TestStopClearsLastTunConf(t *testing.T) {
	home, err := os.MkdirTemp("", "myclash-core-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })

	h, err := NewEmbedded(home, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// TUN on, so mihomo records a TUN config in LastTunConf.
	tunConfig := testConfig + "tun:\n  enable: true\n  stack: mips\n"
	if err := h.Start(ctx, []byte(tunConfig)); err != nil {
		t.Skipf("TUN cannot start in this environment: %v", err)
	}
	if err := h.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if listener.LastTunConf.Enable {
		t.Fatal("LastTunConf still holds an enabled TUN config after Stop; " +
			"a restart with the same config would skip creating the adapter")
	}
}

// The config directory must exist and be writable before mihomo is handed to it.
func TestNewEmbeddedCreatesHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "nested", "core")
	h, err := NewEmbedded(home, 0)
	if err != nil {
		t.Fatal(err)
	}
	if h.Endpoint().Addr == "" {
		t.Fatal("no controller address")
	}
	if _, err := os.Stat(home); err != nil {
		t.Fatalf("home not created: %v", err)
	}
}
