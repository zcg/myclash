package app

import (
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"myclash/internal/config"
	"myclash/internal/core"
	"myclash/internal/settings"
	"myclash/internal/ui/acrylic"
)

// setPage is called on the UI thread whenever the visible navigation target
// changes. Background pollers read activePage without racing the UI.
func (a *App) setPage(page string) {
	a.side = page
	a.activePage.Store(page)
}

func (a *App) onPage(page string) bool {
	v, _ := a.activePage.Load().(string)
	return v == page
}

func modeLabel(mode string) string {
	switch mode {
	case "global":
		return "全局"
	case "direct":
		return "直连"
	default:
		return "规则"
	}
}

func (a *App) options() config.Options {
	s := a.settings.Get()
	return config.Options{
		MixedPort:      s.Core.MixedPort,
		ControllerPort: s.Core.ControllerPort,
		Mode:           s.Core.Mode,
		LogLevel:       s.Core.LogLevel,
		AllowLAN:       s.Core.AllowLAN,
		IPv6:           s.Core.IPv6,
		DNS: config.DNSOptions{
			Enable:       s.DNS.Enable,
			Listen:       s.DNS.Listen,
			EnhancedMode: s.DNS.EnhancedMode,
			IPv6:         s.DNS.IPv6,
			Nameserver:   s.DNS.Nameserver,
			Fallback:     s.DNS.Fallback,
			FakeIPRange:  s.DNS.FakeIPRange,
		},
		Advanced: config.AdvancedOptions{
			UnifiedDelay:    a.unifiedDelay,
			TCPConcurrent:   a.tcpConcurrent,
			FindProcessMode: []string{"off", "strict", "always"}[clampIdx(a.findProcessIdx, 3)],
			Fingerprint:     a.fingerprint,
			InterfaceName:   a.iface,
			RoutingMark:     atoiSafe(a.routingMark),
		},
		Sniffer: config.SnifferOptions{
			Enable:              a.sniffEnable,
			ForceDNSMapping:     a.sniffForceDNS,
			OverrideDestination: a.sniffOverride,
			ParsePureIP:         a.sniffPureIP,
			HTTPPorts:           splitList(a.sniffHTTP),
			TLSPorts:            splitList(a.sniffTLS),
			QUICPorts:           splitList(a.sniffQUIC),
			SkipDomain:          splitList(a.sniffSkip),
			ForceDomain:         splitList(a.sniffForce),
			SkipSrc:             splitList(a.sniffSkipSrc),
			SkipDst:             splitList(a.sniffSkipDst),
		},
		TUN: config.TUNOptions{
			Enable:      a.tunActive(),
			Stack:       tunStacks[clampIdx(a.tunStackIdx, len(tunStacks))],
			Device:      a.tunDevice,
			MTU:         a.tunMTU,
			AutoRoute:   a.tunAutoRoute,
			StrictRoute: a.tunStrictRoute,
			DNSHijack:   a.tunDNSHijack,
			AutoDetect:  a.tunAutoDetect,
		},
	}
}

func (a *App) setError(err error) {
	if err == nil {
		return
	}
	// The log keeps the raw error (and its URL); the UI gets a classified
	// message with a next step.
	a.mu.Lock()
	a.errMsg = errorText(err, a.settings.Get().Core.MixedPort)
	msg := a.errMsg
	a.busy = false
	a.mu.Unlock()
	a.writeLogFile(core.LogEntry{Type: "error", Payload: err.Error()})
	a.notify("myclash 需要处理", msg)
	a.invalidate()
}

func (a *App) setStatus(msg string) {
	a.mu.Lock()
	a.status = msg
	a.mu.Unlock()
	a.invalidate()
}

func (a *App) setBusyError(err error) {
	a.setError(err)
}

func (a *App) invalidate() {
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) updateUI(fn func()) {
	if a.win != nil {
		a.win.Update(fn)
	}
}

func (a *App) errorBar(c *ui.Context, p acrylic.Palette) {
	a.mu.Lock()
	msg := a.errMsg
	status := a.status
	a.mu.Unlock()
	if msg != "" {
		ui.Text(c, msg).TextColor(p.Danger)
	}
	if status != "" {
		ui.Text(c, status).TextColor(p.InkSubtle).FontSize(a.fs(12))
	}
}

func (a *App) header(c *ui.Context, p acrylic.Palette, title, sub string) {
	ui.Text(c, title).FontSize(a.fsHead(22)).Bold()
	if sub != "" {
		ui.Text(c, sub).TextColor(p.InkMuted).FontSize(a.fs(12))
	}
}

func modeIndex(mode string) int {
	switch mode {
	case "global":
		return 1
	case "direct":
		return 2
	default:
		return 0
	}
}

func themeIndex(theme string) int {
	switch theme {
	case "light":
		return 1
	case "dark":
		return 2
	default:
		return 0
	}
}

func presetIndex(v string) int {
	switch v {
	case "clear":
		return 1
	case "solid":
		return 2
	}
	return 0
}

func tunStackIndex(v string) int {
	switch v {
	case "system":
		return 0
	case "gvisor":
		return 1
	case "mixed":
		return 2
	case "mips":
		return 3
	}
	return 3
}

func densityIndex(v string) int {
	if v == "compact" {
		return 1
	}
	return 0
}

var (
	presets   = []string{"glass", "clear", "solid"}
	densities = []string{"comfortable", "compact"}
	tunStacks = []string{"system", "gvisor", "mixed", "mips"}
)

func (a *App) applyAppearance() {
	preset := presets[clampIdx(a.presetIdx, len(presets))]
	density := densities[clampIdx(a.densityIdx, len(densities))]
	blur := effectiveBlur(preset)
	if err := a.settings.Update(func(s *settings.Settings) {
		s.UI.Preset = preset
		s.UI.Blur = blur
		s.UI.Density = density
		s.UI.CardOpacity = a.opacity
		s.UI.FontSize = a.bodySize
		s.UI.FontFamily = a.fontFamily
	}); err != nil {
		a.setError(err)
		return
	}
	if a.win != nil {
		if preset == "glass" {
			a.win.SetVibrancy(mygo.VibrancyGlass)
		} else {
			a.win.SetVibrancy(mygo.VibrancyNone)
		}
		if preset != "solid" {
			_ = a.win.SetBackgroundColor("#00000000")
		}
		a.invalidate()
	}
}

func effectiveBlur(preset string) string {
	if preset == "glass" || preset == "acrylic" {
		return "deep"
	}
	return "none"
}

func (a *App) panel(c *ui.Context, p acrylic.Palette, opacity float64) ui.Element {
	return acrylic.Panel(c, p, opacity)
}

func (a *App) card(c *ui.Context, p acrylic.Palette, opacity float64) ui.Element {
	return acrylic.Card(c, p, opacity)
}

func mihomoVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path == "github.com/metacubex/mihomo" {
			return strings.TrimPrefix(dep.Version, "v")
		}
	}
	return ""
}

func (a *App) cardOpacity() float64 {
	s := a.settings.Get()
	if s.UI.Preset == "solid" {
		return 1
	}
	return s.UI.CardOpacity
}

func clampIdx(i, n int) int {
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

func logRetentionIndex(v string) int {
	switch v {
	case "forever":
		return 0
	case "day":
		return 1
	case "month":
		return 3
	default:
		return 2
	}
}

func logRetentionValue(idx int) string {
	values := []string{"forever", "day", "week", "month"}
	if idx < 0 || idx >= len(values) {
		return "week"
	}
	return values[idx]
}

func logLevelIndex(v string) int {
	switch v {
	case "debug":
		return 1
	case "warning":
		return 2
	case "error":
		return 3
	default:
		return 0
	}
}

func findProcessIndex(v string) int {
	switch v {
	case "off":
		return 0
	case "always":
		return 2
	default:
		return 1
	}
}

func atoiSafe(v string) int {
	n, _ := strconv.Atoi(v)
	return n
}

func (a *App) uiTheme(p acrylic.Palette) *ui.Theme {
	th := acrylic.Theme(p)
	s := a.settings.Get()
	// Sizes are calibrated for a 100% display at 125% Windows scaling (the
	// common case) — "comfortable" used to be 13.5px and still read as cramped,
	// which made the density switch feel like "small" vs "smaller".
	//
	// Comfortable is the default and the one that must be readable without
	// touching the zoom slider; compact is for people who want more rows on
	// screen, and stays legible rather than becoming 11px.
	if s.UI.Density == "compact" {
		th.Spacing = 3
		th.FontSize = 13
		th.Radius = 6
	} else {
		th.Spacing = 5
		th.FontSize = 15.5
		th.Radius = 9
	}
	// The theme's FontSize is the base for elements that do not set their own
	// size. Do NOT also multiply it by the user's setting: the pages call fs()
	// for their own sizes, and scaling both compounded to absurd values (a 14px
	// body size produced ~200px headings).
	th.FontSize = 11 * a.fontFactor()
	// Empty keeps MyGo's system font; a name here must exist on the machine or
	// the text renderer falls back to its default.
	if s.UI.FontFamily != "" {
		th.Font = s.UI.FontFamily
	}
	return th
}

func (a *App) pagePad() float32 {
	if a.settings.Get().UI.Density == "compact" {
		return 18
	}
	return 28
}

func (a *App) cardPad() float32 {
	if a.settings.Get().UI.Density == "compact" {
		return 12
	}
	return 18
}

func (a *App) gap() float32 {
	if a.settings.Get().UI.Density == "compact" {
		return 10
	}
	return 16
}

func hasArg(want string) bool {
	for _, arg := range os.Args[1:] {
		if arg == want {
			return true
		}
	}
	return false
}
