package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

type DNSOptions struct {
	Enable       bool
	Listen       string
	EnhancedMode string
	IPv6         bool
	Nameserver   []string
	Fallback     []string
	FakeIPRange  string
}

type AdvancedOptions struct {
	UnifiedDelay    bool
	TCPConcurrent   bool
	FindProcessMode string
	Fingerprint     string
	InterfaceName   string
	RoutingMark     int
}

type TUNOptions struct {
	Enable      bool
	Stack       string
	Device      string
	MTU         int
	AutoRoute   bool
	StrictRoute bool
	DNSHijack   bool
	AutoDetect  bool
}

type SnifferOptions struct {
	Enable              bool
	ForceDNSMapping     bool
	OverrideDestination bool
	ParsePureIP         bool
	HTTPPorts           []string
	TLSPorts            []string
	QUICPorts           []string
	SkipDomain          []string
	ForceDomain         []string
	SkipSrc             []string
	SkipDst             []string
}

type Options struct {
	MixedPort      int
	ControllerPort int
	Mode           string
	LogLevel       string
	AllowLAN       bool
	IPv6           bool
	DNS            DNSOptions
	Advanced       AdvancedOptions
	Sniffer        SnifferOptions
	TUN            TUNOptions
}

// DefaultTunDevice is the adapter name used when the setting is empty.
const DefaultTunDevice = "myclash"

func (o Options) normalized() Options {
	if o.MixedPort <= 0 || o.MixedPort > 65535 {
		o.MixedPort = 7890
	}
	if o.Mode != "global" && o.Mode != "direct" {
		o.Mode = "rule"
	}
	if o.LogLevel == "" {
		o.LogLevel = "info"
	}
	if o.TUN.MTU == 0 {
		o.TUN.MTU = 9000
	}
	// One name, decided here.
	//
	// An empty device used to pass straight through, so mihomo fell back to its
	// own default ("Meta") while the probe looked for "myclash" and cleanup
	// refused to touch "Meta" - a device that existed, was ours, and could never
	// be found or removed. Normalising once keeps all three in agreement.
	if o.TUN.Enable && strings.TrimSpace(o.TUN.Device) == "" {
		o.TUN.Device = DefaultTunDevice
	}
	return o
}

// Runtime builds the config the core actually reads. It applies the full
// profile chain in order: base profile bytes → merge override → app-injected
// fields → script overrides, yielding the final YAML text.
func (s *Store) Runtime(opts Options) ([]byte, error) {
	opts = opts.normalized()
	p, err := s.Current()
	if errors.Is(err, ErrNoProfile) {
		// Nothing selected is a legitimate state (fresh install); the minimal
		// fallback keeps the core usable with direct connections.
		return fallback(opts), nil
	}
	if err != nil {
		// A selected profile that cannot be read is NOT "no config": falling back
		// silently started a core with no subscription and no TUN, which looked
		// like a TUN bug. Report it so the user sees the real cause.
		return nil, err
	}
	if len(p.Raw) == 0 {
		return nil, fmt.Errorf("config: profile %q is empty", p.Name)
	}
	raw := p.Raw
	if ov, err := os.ReadFile(s.overridePath(p.UID)); err == nil && len(ov) > 0 {
		merged, err := Merge(raw, ov)
		if err != nil {
			return nil, err
		}
		raw = merged
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", p.Name, err)
	}
	if doc == nil {
		return nil, errors.New("config: profile is not a YAML mapping")
	}
	inject(doc, opts)
	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("config: encode runtime: %w", err)
	}
	scripts, err := s.ScriptFor(p.UID)
	if err != nil {
		return nil, err
	}
	for _, script := range scripts {
		out, err = ApplyScript(out, script)
		if err != nil {
			// A broken script must not silently drop the profile's whole
			// runtime config; report which file failed and keep the last
			// good text so the caller can still start the core if it wants.
			return nil, fmt.Errorf("脚本覆写失败: %w", err)
		}
	}

	// Scripts run last, so they can replace the whole document. The app owns a
	// few fields that decide whether the tunnel is reachable at all, and a script
	// that rebuilds the config from scratch (a popular pattern in shared override
	// scripts) drops them without knowing: `device` disappears, mihomo falls back
	// to its default name, and the adapter it tries to open is not the one this
	// app manages. Re-assert the ownership fields after the scripts.
	out, err = enforceTunOwnership(out, opts)
	if err != nil {
		return nil, fmt.Errorf("配置收尾失败: %w", err)
	}
	return out, nil
}

// enforceTunOwnership re-applies the TUN fields the app owns after scripts have
// run.
//
// Only the fields that decide WHICH adapter is used and WHETHER one is created are
// forced; the stack, the hijack list and the routing flags stay whatever the
// profile or the script chose. When TUN is off the block is left untouched, so a
// script that enables it deliberately still works.
func enforceTunOwnership(out []byte, opts Options) ([]byte, error) {
	if !opts.TUN.Enable {
		return out, nil
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		return nil, err
	}
	tun, ok := doc["tun"].(map[string]any)
	if !ok {
		tun = map[string]any{}
		doc["tun"] = tun
	}
	tun["enable"] = true
	tun["device"] = opts.TUN.Device
	if opts.TUN.MTU > 0 {
		tun["mtu"] = opts.TUN.MTU
	}
	// auto-redirect is NOT "auto-route". On Windows it maps to a WFP/WinFw
	// redirection that needs its own service and privileges, and the UI checkbox
	// labelled 自动路由 must not silently enable it: when it failed, the core
	// logged nothing the app could surface. Leave whatever the profile or script
	// chose; the app only guarantees the adapter identity above.
	return yaml.Marshal(doc)
}

func inject(doc map[string]any, opts Options) {
	doc["mixed-port"] = opts.MixedPort
	doc["mode"] = opts.Mode
	doc["log-level"] = opts.LogLevel
	doc["allow-lan"] = opts.AllowLAN
	doc["ipv6"] = opts.IPv6
	// The controller endpoint and its secret belong to the app: they are passed
	// through hub.WithExternalController/WithSecret, never through the profile.
	//
	// Everything else that opens a listener or an authentication path must be
	// removed, because a subscription is untrusted input:
	//   - external-controller-unix/-pipe are served by mihomo with an EMPTY
	//     secret (route/server.go passes "" to router), so a profile could open a
	//     fully unauthenticated REST API for any local process;
	//   - listeners: entries bind the address in `listen` directly and bypass
	//     allow-lan, so a profile could expose the proxy to the LAN;
	//   - port/socks-port/redir-port/tproxy-port open listeners the UI never
	//     shows or controls.
	for _, key := range []string{
		"external-controller", "external-controller-tls",
		"external-controller-unix", "external-controller-pipe",
		"external-controller-cors", "external-doh-server",
		"secret", "authentication", "skip-auth-prefixes", "bind-address",
		"listeners",
		"port", "socks-port", "redir-port", "tproxy-port",
	} {
		delete(doc, key)
	}
	doc["unified-delay"] = opts.Advanced.UnifiedDelay
	doc["tcp-concurrent"] = opts.Advanced.TCPConcurrent
	doc["find-process-mode"] = opts.Advanced.FindProcessMode
	if opts.TUN.Enable {
		// TUN/utun flows cannot be attributed without an explicit process lookup.
		doc["find-process-mode"] = "always"
	}
	if opts.Advanced.Fingerprint != "" {
		doc["global-client-fingerprint"] = opts.Advanced.Fingerprint
	}
	if opts.Advanced.InterfaceName != "" {
		doc["interface-name"] = opts.Advanced.InterfaceName
	}
	if opts.Advanced.RoutingMark > 0 {
		doc["routing-mark"] = opts.Advanced.RoutingMark
	}
	doc["profile"] = map[string]any{
		"store-selected": true,
		"store-fake-ip":  true,
	}
	if _, ok := doc["rules"]; !ok {
		doc["rules"] = []any{"MATCH,DIRECT"}
	}
	if opts.TUN.Enable {
		if opts.TUN.Stack == "" {
			opts.TUN.Stack = "mips"
		}
		// Write every field explicitly. Omitting one inherits a mihomo default
		// that can differ from what the UI shows (notably dns-hijack, whose
		// default is non-empty, so leaving the key out made the checkbox do
		// nothing).
		tun := map[string]any{
			"enable":                true,
			"stack":                 opts.TUN.Stack,
			"device":                opts.TUN.Device,
			"auto-route":            opts.TUN.AutoRoute,
			"strict-route":          opts.TUN.StrictRoute,
			"auto-detect-interface": opts.TUN.AutoDetect,
			"mtu":                   opts.TUN.MTU,
			"gso":                   false,
			"gso-max-size":          65536,
		}
		if opts.TUN.DNSHijack {
			tun["dns-hijack"] = []string{"any:53"}
			tun["dns-mode"] = "hijack"
		} else {
			tun["dns-hijack"] = []any{}
			tun["dns-mode"] = "native"
		}
		doc["tun"] = tun
		dns, _ := doc["dns"].(map[string]any)
		if dns == nil {
			dns = map[string]any{}
			doc["dns"] = dns
		}
		dns["enable"] = true
		// The adapter's own address is derived from this range (/30 inside
		// it), so TUN must not depend on a profile happening to define it.
		if opts.DNS.FakeIPRange != "" {
			dns["fake-ip-range"] = opts.DNS.FakeIPRange
		}
		if _, ok := dns["nameserver"]; !ok {
			dns["nameserver"] = []string{"https://223.5.5.5/dns-query"}
		}
	}
	if opts.Sniffer.Enable {
		doc["sniffer"] = map[string]any{
			"enable":               true,
			"force-dns-mapping":    opts.Sniffer.ForceDNSMapping,
			"override-destination": opts.Sniffer.OverrideDestination,
			"parse-pure-ip":        opts.Sniffer.ParsePureIP,
			"sniff": map[string]any{
				"HTTP": map[string]any{"ports": opts.Sniffer.HTTPPorts},
				"TLS":  map[string]any{"ports": opts.Sniffer.TLSPorts},
				"QUIC": map[string]any{"ports": opts.Sniffer.QUICPorts},
			},
			"skip-domain":      opts.Sniffer.SkipDomain,
			"force-domain":     opts.Sniffer.ForceDomain,
			"skip-src-address": opts.Sniffer.SkipSrc,
			"skip-dst-address": opts.Sniffer.SkipDst,
		}
	}
	if opts.DNS.Enable {
		dns, _ := doc["dns"].(map[string]any)
		if dns == nil {
			dns = map[string]any{}
			doc["dns"] = dns
		}
		dns["enable"] = true
		// Bound the DNS cache to a sane default (mihomo's is 4096). Users who
		// explicitly set cache-max-size keep their value. 1024 covers normal
		// browsing while avoiding several large LRU maps on long sessions.
		if _, ok := dns["cache-max-size"]; !ok {
			dns["cache-max-size"] = 1024
		}
		if opts.DNS.Listen != "" {
			dns["listen"] = opts.DNS.Listen
		}
		dns["enhanced-mode"] = opts.DNS.EnhancedMode
		dns["ipv6"] = opts.DNS.IPv6
		if len(opts.DNS.Nameserver) > 0 {
			dns["nameserver"] = opts.DNS.Nameserver
		}
		if len(opts.DNS.Fallback) > 0 {
			dns["fallback"] = opts.DNS.Fallback
		}
		if opts.DNS.FakeIPRange != "" {
			dns["fake-ip-range"] = opts.DNS.FakeIPRange
		}
	}
}

func fallback(opts Options) []byte {
	return []byte(fmt.Sprintf(`mixed-port: %d
allow-lan: false
mode: %s
log-level: %s
ipv6: false
profile:
  store-selected: true
  store-fake-ip: true
rules:
  - MATCH,DIRECT
`, opts.MixedPort, opts.Mode, opts.LogLevel))
}
