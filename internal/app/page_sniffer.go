package app

import (
	"github.com/egoist/mygo/ui"

	"myclash/internal/settings"
	"myclash/internal/ui/acrylic"
)

func (a *App) pageSniffer(c *ui.Context, p acrylic.Palette) {
	ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, "嗅探").FontSize(a.fsHead(24)).Bold()
		ui.Text(c, "从连接中恢复域名；保存后重启内核").FontSize(a.fs(12)).TextColor(p.InkSubtle)
	})
	a.errorBar(c, p)

	panel := a.panel(c, p, a.cardOpacity()).Padding(a.cardPad())
	panel.Children(func() {
		acrylic.Checkbox(c, p, &a.sniffEnable, "启用域名嗅探")
		ui.Row(c).Gap(16).Wrap().Children(func() {
			acrylic.Checkbox(c, p, &a.sniffForceDNS, "强制 DNS 映射")
			acrylic.Checkbox(c, p, &a.sniffOverride, "覆盖连接地址")
			acrylic.Checkbox(c, p, &a.sniffPureIP, "纯 IP 嗅探")
		})
		ui.Row(c).Gap(12).Wrap().Children(func() {
			acrylic.TextField(c, p, &a.sniffHTTP, acrylic.TextFieldOptions{Label: "HTTP 端口", Width: 160})
			acrylic.TextField(c, p, &a.sniffTLS, acrylic.TextFieldOptions{Label: "TLS 端口", Width: 160})
			acrylic.TextField(c, p, &a.sniffQUIC, acrylic.TextFieldOptions{Label: "QUIC 端口", Width: 160})
		})
		ui.Row(c).Gap(12).Wrap().Children(func() {
			acrylic.TextField(c, p, &a.sniffSkip, acrylic.TextFieldOptions{Label: "跳过域名", Width: 260})
			acrylic.TextField(c, p, &a.sniffForce, acrylic.TextFieldOptions{Label: "强制域名", Width: 260})
		})
		ui.Row(c).Gap(12).Wrap().Children(func() {
			acrylic.TextField(c, p, &a.sniffSkipSrc, acrylic.TextFieldOptions{Label: "跳过源地址", Width: 260})
			acrylic.TextField(c, p, &a.sniffSkipDst, acrylic.TextFieldOptions{Label: "跳过目标地址", Width: 260})
		})
		if acrylic.PrimaryButton(c, p, "保存并重载", false).Clicked() {
			a.saveSniffer()
		}
	})
}

func (a *App) saveSniffer() {
	if err := a.settings.Update(func(s *settings.Settings) {
		s.Sniffer.Enable = a.sniffEnable
		s.Sniffer.ForceDNSMapping = a.sniffForceDNS
		s.Sniffer.OverrideDestination = a.sniffOverride
		s.Sniffer.ParsePureIP = a.sniffPureIP
		s.Sniffer.HTTPPorts = a.sniffHTTP
		s.Sniffer.TLSPorts = a.sniffTLS
		s.Sniffer.QUICPorts = a.sniffQUIC
		s.Sniffer.SkipDomain = a.sniffSkip
		s.Sniffer.ForceDomain = a.sniffForce
		s.Sniffer.SkipSrc = a.sniffSkipSrc
		s.Sniffer.SkipDst = a.sniffSkipDst
	}); err != nil {
		a.setError(err)
		return
	}
	if a.state.View().Started {
		a.restartCore()
	}
}
