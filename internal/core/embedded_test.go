package core

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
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

// Stop must release every listener, not just the TUN one.
//
// executor.Shutdown only closes the TUN listener. The mixed proxy and the REST
// controller stayed bound after "stop": traffic kept flowing through a core the
// UI reported as stopped, and the next start silently moved the controller to a
// random port because the configured one was still taken.
func TestStopReleasesMixedAndControllerPorts(t *testing.T) {
	home, err := os.MkdirTemp("", "myclash-core-stop-")
	if err != nil {
		t.Fatal(err)
	}
	// mihomo keeps cache.db open until process exit; leaving the temp dir is
	// the same trade-off as TestEmbeddedLifecycle.

	freePort := func() int {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		return ln.Addr().(*net.TCPAddr).Port
	}
	mixed := freePort()
	ctlPort := freePort()
	cfg := []byte("mixed-port: " + strconv.Itoa(mixed) + "\n" +
		"allow-lan: false\nmode: rule\nlog-level: warning\nipv6: false\n" +
		"proxies: []\nproxy-groups: []\nrules:\n  - MATCH,DIRECT\n")

	h, err := NewEmbedded(home, ctlPort)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := h.Start(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	mixedAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(mixed))
	ctlAddr := h.Endpoint().Addr
	if !portOpen(t, mixedAddr) {
		t.Fatalf("mixed port %s is not listening after Start", mixedAddr)
	}
	if !portOpen(t, ctlAddr) {
		t.Fatalf("controller %s is not listening after Start", ctlAddr)
	}

	if err := h.Stop(ctx); err != nil {
		t.Fatal(err)
	}

	// Closing happens in the listener goroutines; give it a moment, but fail
	// rather than sleep forever.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !portOpen(t, mixedAddr) && !portOpen(t, ctlAddr) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if portOpen(t, mixedAddr) {
		t.Errorf("mixed port %s is still listening after Stop", mixedAddr)
	}
	if portOpen(t, ctlAddr) {
		t.Errorf("controller %s is still listening after Stop", ctlAddr)
	}
	// And the configured controller port must be reusable for the next start.
	ln, err := net.Listen("tcp", ctlAddr)
	if err != nil {
		t.Fatalf("controller port was not released: %v", err)
	}
	_ = ln.Close()
}

func portOpen(t *testing.T, addr string) bool {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}
