package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	mihomoconfig "github.com/metacubex/mihomo/config"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/hub"
	"github.com/metacubex/mihomo/hub/executor"
	"github.com/metacubex/mihomo/hub/route"
	"github.com/metacubex/mihomo/listener"
	LC "github.com/metacubex/mihomo/listener/config"
	"github.com/metacubex/mihomo/tunnel"

	"myclash/internal/platform"
)

// Embedded hosts mihomo in the current process. Only one Embedded may run per
// process at a time: mihomo keeps process-wide state.
type Embedded struct {
	mu       sync.Mutex
	home     string
	endpoint Endpoint
	started  bool
	// general is the last applied config's general section. Stop needs the real
	// port numbers to close the listeners that executor.Shutdown leaves open;
	// reading them back from the config is exact, while reusing the YAML would
	// miss defaults and script overrides.
	general *mihomoconfig.General
	// tunDevice is the adapter name this configuration asks for. Stop removes the
	// Wintun device it created: sing-tun's Close only closes the handle and
	// leaves the PnP device registered.
	tunDevice string
	// ownerToken identifies the ONE live core instance that may own the adapter.
	//
	// Several Embedded values exist over a session (a restart creates a new one),
	// and all of them use the same device name, hence the same GUID. A stale
	// Stop must not delete the adapter that a newer instance just created, so
	// removal is only performed by the owner that currently holds the token.
	ownerToken uint64

	// removalMu serialises adapter removal against the next Start.
	//
	// Removal cannot be cancelled: it is a PnP ioctl. Starting a new core on the
	// same device name while a removal is still in flight is how a fresh adapter
	// gets deleted a moment after it is created - the driver reports "started"
	// and TUN is dead with nothing in the log. Start therefore waits for any
	// removal to finish before it asks mihomo for a tunnel.
	removalMu sync.Mutex
}

func NewEmbedded(home string, controllerPort int) (*Embedded, error) {
	if home == "" {
		return nil, errors.New("core: empty home directory")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, fmt.Errorf("core: create home %s: %w", home, err)
	}
	addr, err := controllerAddr(controllerPort)
	if err != nil {
		return nil, err
	}
	secret, err := randomSecret()
	if err != nil {
		return nil, err
	}
	return &Embedded{
		home:     home,
		endpoint: Endpoint{Addr: addr, Secret: secret},
	}, nil
}

func (e *Embedded) Start(ctx context.Context, cfg []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.started {
		return e.reloadLocked(cfg)
	}
	C.SetHomeDir(e.home)
	if err := mihomoconfig.Init(e.home); err != nil {
		return fmt.Errorf("core: init home %s: %w", e.home, err)
	}
	// Disable /restart, /upgrade and config writes: an app embedding mihomo
	// must not let a local page replace its binary or restart the GUI.
	route.SetEmbedMode(true)
	// Do not create a tunnel while the previous one is still being removed.
	e.removalMu.Lock()
	defer e.removalMu.Unlock()
	parsed, err := executor.ParseWithBytes(cfg)
	if err != nil {
		return fmt.Errorf("core: parse config: %w", err)
	}
	if err := hub.Parse(cfg,
		hub.WithExternalController(e.endpoint.Addr),
		hub.WithSecret(e.endpoint.Secret),
		// Belt and braces. inject() already deletes these keys from the
		// generated config, but the core must not depend on that: mihomo serves
		// the unix/pipe controller with an empty secret, so any path that skips
		// inject() would expose an unauthenticated REST API to local processes.
		hub.WithExternalControllerUnix(""),
		hub.WithExternalControllerPipe(""),
		hub.WithExternalControllerTLS(""),
	); err != nil {
		return fmt.Errorf("core: start: %w", err)
	}
	e.general = parsed.General
	e.tunDevice = tunDeviceFromConfig(parsed)
	if e.tunDevice != "" {
		e.ownerToken = acquireTunOwner()
	}
	e.started = true
	return nil
}

func (e *Embedded) Reload(ctx context.Context, cfg []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.started {
		return errors.New("core: not started")
	}
	return e.reloadLocked(cfg)
}

// tunDeviceFromConfig returns the adapter name the config asks for, or "" when
// TUN is off.
func tunDeviceFromConfig(parsed *mihomoconfig.Config) string {
	if parsed == nil || parsed.General == nil {
		return ""
	}
	tun := parsed.General.Tun
	if !tun.Enable {
		return ""
	}
	return tun.Device
}

func (e *Embedded) reloadLocked(cfg []byte) error {
	parsed, err := executor.ParseWithBytes(cfg)
	if err != nil {
		return fmt.Errorf("core: parse config: %w", err)
	}
	previous := e.tunDevice
	next := tunDeviceFromConfig(parsed)
	executor.ApplyConfig(parsed, false)
	e.general = parsed.General
	e.tunDevice = next

	// A reload can rename the adapter. mihomo builds the new one but never deletes
	// the old device, and the start-time cleanup only looks for the CURRENT name,
	// so a renamed device would stay on the machine forever.
	if previous != "" && !strings.EqualFold(previous, next) {
		e.removalMu.Lock()
		err := platform.RemoveTunAdapter(previous)
		e.removalMu.Unlock()
		if err != nil {
			reportCoreProblem("删除改名前的 TUN 网卡失败: " + err.Error())
		}
	}
	return nil
}

func (e *Embedded) SetMode(ctx context.Context, mode string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.started {
		return errors.New("core: not started")
	}
	m, ok := tunnel.ModeMapping[mode]
	if !ok {
		return fmt.Errorf("core: unknown mode %q", mode)
	}
	tunnel.SetMode(m)
	return nil
}

func (e *Embedded) Stop(ctx context.Context) error {
	e.mu.Lock()
	if !e.started {
		// A stopped core can still own a device: the previous run may have been
		// killed before it could remove it, and this process's own Stop may have
		// been asked twice. Use the name from the last config this instance saw.
		//
		// Without this the only cleanup left was the next start with TUN enabled,
		// so a user who never restarted the core kept a virtual NIC that nothing
		// owned.
		device := e.tunDevice
		e.mu.Unlock()
		if device != "" {
			e.removalMu.Lock()
			err := platform.RemoveTunAdapter(device)
			e.removalMu.Unlock()
			if err == nil {
				e.mu.Lock()
				if e.tunDevice == device && !e.started {
					e.tunDevice = ""
				}
				e.mu.Unlock()
			}
		}
		return nil
	}
	var general *mihomoconfig.General
	if e.general != nil {
		general = e.general
	} else {
		general = &mihomoconfig.General{}
	}
	// executor.Shutdown only closes the TUN listener, saves the fake-ip pool and
	// cleans iptables. It leaves the mixed/socks/http/redirect listeners and the
	// REST controller bound, so "stop" used to leave 127.0.0.1:7890 forwarding
	// traffic and 9090 reachable, and the next start silently moved to a random
	// port because the configured one was still taken.
	//
	// Close them explicitly. Port 0 makes each ReCreate* close its listener and
	// not open a new one (genAddr(0) is rejected by portIsZero).
	shutdownListeners(general)
	route.ReCreateServer(&route.Config{})
	executor.Shutdown()
	// executor.Shutdown closes the TUN listener, which deletes the adapter, but
	// leaves listener.LastTunConf set. ReCreateTun returns early when the config
	// is unchanged ("tunConf.Equal(LastTunConf)"), so a stop→start with the same
	// config skipped creating the adapter entirely: the core came back with no
	// virtual NIC and TUN silently stopped working. Clearing it makes the next
	// start build the adapter again.
	listener.LastTunConf = LC.Tun{}

	// Removing the adapter is the caller's job, not sing-tun's.
	//
	// NativeTun.Close only ends the session and closes the adapter HANDLE; the
	// Wintun PnP device stays registered. Measured: after Stop the adapter was
	// still listed by GetAdaptersAddresses with our GUID, so Windows kept a
	// virtual NIC that nothing owned, and "关闭 TUN 会删除虚拟网卡" was false.
	device := e.tunDevice
	e.general = nil
	e.tunDevice = ""
	e.started = false
	e.mu.Unlock()

	// Outside e.mu: removal is a PnP ioctl that can take a while, and holding the
	// core lock across it blocked every Start/Reload/Stop behind it. removalMu
	// keeps it exclusive with Start instead, which is the only ordering that
	// matters: a device must not be created while its predecessor is being
	// removed.
	if device != "" {
		e.removalMu.Lock()
		owned := e.ownerToken != 0 && tunOwnerIsCurrent(e.ownerToken)
		var err error
		if owned {
			releaseTunOwner(e.ownerToken)
			err = platform.RemoveTunAdapter(device)
		}
		e.removalMu.Unlock()
		if owned && err != nil {
			// The next start's cleanup retries. Never fail Stop for this: the core
			// is already down and the user's traffic is already restored.
			reportCoreProblem("删除 TUN 网卡失败: " + err.Error())
		}
	}
	e.mu.Lock()
	e.mu.Unlock()
	return nil
}

// shutdownListeners closes every inbound listener that executor.Shutdown leaves
// open. Port 0 means "close, do not reopen": ReCreate* compares the new address
// with the live one, closes the old listener when they differ, and returns early
// on a zero port. The inbound listeners (the `listeners:` block) are dropped
// with dropOld=true.
func shutdownListeners(general *mihomoconfig.General) {
	listener.PatchInboundListeners(nil, tunnel.Tunnel, true)
	listener.SetAllowLan(general.AllowLan)
	listener.SetBindAddress(general.BindAddress)
	listener.ReCreateHTTP(0, tunnel.Tunnel)
	listener.ReCreateSocks(0, tunnel.Tunnel)
	listener.ReCreateRedir(0, tunnel.Tunnel)
	listener.ReCreateTProxy(0, tunnel.Tunnel)
	listener.ReCreateMixed(0, tunnel.Tunnel)
	listener.ReCreateShadowSocks("", tunnel.Tunnel)
	listener.ReCreateVmess("", tunnel.Tunnel)
	listener.ReCreateTuic(LC.TuicServer{}, tunnel.Tunnel)
}

func (e *Embedded) Endpoint() Endpoint { return e.endpoint }

func (e *Embedded) Kind() Kind { return KindEmbedded }

func controllerAddr(port int) (string, error) {
	if port <= 0 || port > 65535 {
		port = 0
	}
	// A stopped host releases its listener a moment after Stop returns. Wait
	// briefly so a restart keeps the configured port instead of silently
	// moving the controller to a random one.
	for attempt := 0; attempt < 40; attempt++ {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			addr := ln.Addr().String()
			_ = ln.Close()
			return addr, nil
		}
		if port == 0 {
			return "", fmt.Errorf("core: pick controller port: %w", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("core: controller port %d is busy: %w", port, err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr, nil
}
func randomSecret() (string, error) {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("core: secret: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// Home is the directory mihomo uses for cache.db, geo data and providers.
func Home(userData string) string { return filepath.Join(userData, "core") }
