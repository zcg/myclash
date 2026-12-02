package app

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"myclash/internal/core"
	"myclash/internal/i18n"
	"myclash/internal/platform"
	"myclash/internal/settings"
	"myclash/internal/ui/acrylic"
	"myclash/internal/ui/format"
	"myclash/internal/ui/icons"
	"myclash/internal/ui/widgets"
)

func (a *App) pageOverview(c *ui.Context, p acrylic.Palette) {
	s := a.state.View()
	opacity := a.cardOpacity()

	if _, ok := a.profiles.CurrentMeta(); !ok {
		a.welcome(c, p, opacity)
		return
	}

	ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, "概览").FontSize(a.fsHead(24)).Bold()
		ui.Text(c, "内核状态、实时流量与当前节点").FontSize(a.fs(12)).TextColor(p.InkSubtle)
	})
	ui.Row(c).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
		label := "启动内核"
		if s.Started {
			label = "停止内核"
		}
		if acrylic.PrimaryButton(c, p, label, a.isBusy()).Clicked() {
			if s.Started {
				a.stopCore()
			} else {
				a.startCore()
			}
		}
		if acrylic.Button(c, p, "重启内核", !s.Started || a.isBusy()).Clicked() {
			a.restartCore()
		}
		if seg := acrylic.SegmentedText(c, p, &a.modeIdx, "规则", "全局", "直连"); seg.Changed() {
			a.applyMode(a.modeIdx)
		}
		if acrylic.Checkbox(c, p, &a.systemProxy, "系统代理").Changed() {
			a.toggleSystemProxy(a.systemProxy)
		}
		if acrylic.Checkbox(c, p, &a.tunEnable, "TUN").Changed() {
			a.toggleTUN()
		}
	})
	a.errorBar(c, p)

	ui.Row(c).Gap(8).Wrap().Children(func() {
		acrylic.Chip(c, p, modeLabel(s.Mode), p.InkSubtle)
		if a.tunEnable {
			if platform.IsElevated() {
				acrylic.Chip(c, p, "TUN 已授权", p.Success)
			} else {
				acrylic.Chip(c, p, "TUN 待管理员授权", p.Danger)
			}
		} else {
			acrylic.Chip(c, p, "TUN 关闭", p.InkSubtle)
		}
		if a.systemProxy {
			acrylic.Chip(c, p, "系统代理开", p.Success)
		} else {
			acrylic.Chip(c, p, "系统代理关", p.InkSubtle)
		}
		if platform.IsElevated() {
			acrylic.Chip(c, p, "管理员运行", p.Success)
		} else {
			acrylic.Chip(c, p, "普通权限", p.InkSubtle)
			// Without this the user had no way back to TUN after starting the
			// app unelevated (for example from a terminal): the only hint was
			// "run as administrator" in a settings page they had no reason to
			// open.
			if acrylic.Button(c, p, "以管理员身份重启", false).Clicked() {
				a.restartElevated()
			}
		}
		if meta, ok := a.profiles.CurrentMeta(); ok {
			acrylic.Chip(c, p, meta.Name, p.InkSubtle)
		}
	})

	ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
		widgets.StatCardFunc(c, p, opacity, "下行", format.Rate(s.Down),
			"累计 "+format.Bytes(s.TotalDown), icons.ArrowDown, p.Accent,
			len(s.History), func(i int) float64 { return float64(s.History[i].Down) })
		widgets.StatCardFunc(c, p, opacity, "上行", format.Rate(s.Up),
			"累计 "+format.Bytes(s.TotalUp), icons.ArrowUp, p.Success,
			len(s.History), func(i int) float64 { return float64(s.History[i].Up) })
	})
	ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
		widgets.StatCard(c, p, opacity, "连接", fmt.Sprint(len(s.Connections)),
			"会话总数", icons.Activity, p.Ink, nil)
		widgets.StatCard(c, p, opacity, i18n.T("内核", "Core"), kernelVersion(s.Version),
			"运行 "+uptime(s.StartedAt), icons.Server, p.Ink, nil)
	})

	ui.Row(c).Gap(12).AlignItems(ui.Stretch).Children(func() {
		profileCard := a.card(c, p, opacity).Padding(a.cardPad()).Grow(2)
		profileCard.Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "当前配置").Bold()
				ui.Spacer(c)
				if acrylic.Button(c, p, "管理", false).Clicked() {
					a.router.Push("/profiles")
				}
			})
			current, ok := a.profiles.CurrentMeta()
			if !ok {
				return
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, current.Name).FontSize(a.fs(18)).Bold().SingleLine()
				acrylic.Chip(c, p, sourceLabel(current.Source), p.InkSubtle)
			})
			ui.Textf(c, "上次更新 %s", current.UpdatedAt.Format("2006-01-02 15:04")).FontSize(a.fs(11)).TextColor(p.InkSubtle)
			if u := current.Userinfo; u != nil && u.Total > 0 {
				used := u.Upload + u.Download
				ui.Progress(c, float64(used)/float64(u.Total)).Height(6).Width(320)
				ui.Textf(c, "已用 %s / %s", format.Bytes(used), format.Bytes(u.Total)).FontSize(a.fs(11)).TextColor(p.InkMuted)
				if u.Expire > 0 {
					ui.Textf(c, "到期 %s", time.Unix(u.Expire, 0).Format("2006-01-02")).FontSize(a.fs(11)).TextColor(p.InkSubtle)
				}
			}
		})

		nodeCard := a.card(c, p, opacity).Padding(a.cardPad()).Grow(1)
		nodeCard.Children(func() {
			group, proxy, ok := a.currentNode(s)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "当前节点").Bold()
				ui.Spacer(c)
				if acrylic.Button(c, p, "代理页", false).Clicked() {
					if ok {
						a.proxyExpanded[group] = true
						a.scrollProxyGroup = group
					}
					a.router.Push("/proxies")
				}
			})
			if !ok {
				ui.Text(c, "内核启动后显示当前节点。").TextColor(p.InkSubtle)
				return
			}
			ui.Text(c, proxy.Now).FontSize(a.fs(17)).Bold().SingleLine()
			ui.Textf(c, "%s · %s", group, proxy.Type).FontSize(a.fs(11)).TextColor(p.InkSubtle)
			ui.Row(c).Gap(8).Children(func() {
				if acrylic.Button(c, p, "测延迟", false).Clicked() {
					a.testDelay(proxy.Now)
				}
			})
		})
	})

	connectivity := a.panel(c, p, opacity).Padding(a.cardPad())
	connectivity.Children(func() {
		results, testing := a.siteSnapshot()
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "连通性").Bold()
			ui.Text(c, "常用站点可达性").FontSize(a.fs(11)).TextColor(p.InkSubtle)
			ui.Spacer(c)
			label := "一键测试"
			if testing {
				label = "测试中…"
			}
			if acrylic.Button(c, p, label, testing).Clicked() {
				a.testSites()
			}
		})
		ui.Text(c, "经过当前 mixed 端口；generate_204 按 204 校验，其余站点仅 200 才算可达。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		if len(results) == 0 {
			ui.Text(c, "尚未测试。点击「一键测试」检查 Google、YouTube、ChatGPT、GitHub 等站点。").TextColor(p.InkMuted)
			return
		}
		ui.Grid(c).Columns(3).Gap(6).Children(func() {
			for _, r := range results {
				r := r
				ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(6, 8).Radius(7).
					Background(p.WashChip).Children(func() {
					ui.Text(c, r.Name).FontSize(a.fs(12)).Bold().SingleLine().Grow(1)
					if testing {
						ui.Text(c, "…").TextColor(p.InkSubtle)
					} else if r.OK {
						ui.Textf(c, "%d ms", r.MS).FontSize(a.fs(11)).Bold().TextColor(p.Success)
					} else {
						msg := siteShortError(r.Err)
						ui.Text(c, msg).FontSize(a.fs(11)).TextColor(p.Danger).SingleLine().Tooltip(r.Err)
					}
				})
			}
		})
	})
}

func (a *App) welcome(c *ui.Context, p acrylic.Palette, opacity float64) {
	ui.Column(c).Height(620).Center().Children(func() {
		card := a.panel(c, p, opacity).Width(560).Padding(32).Gap(14)
		card.Children(func() {
			ui.Icon(c, icons.Layers).FontSize(a.fsHead(44)).TextColor(p.Accent)
			ui.Text(c, "欢迎使用 myclash").FontSize(a.fsHead(26)).Bold()
			ui.Text(c, "一个原生、跨平台的 mihomo 桌面客户端。三步开始：").TextColor(p.InkMuted)
			for i, step := range []string{
				"添加订阅或导入本地 mihomo YAML",
				"选中配置，内核自动启动",
				"到「系统代理」开启，开始使用",
			} {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Textf(c, "%02d", i+1).FontSize(a.fs(12)).Bold().TextColor(p.Accent).Width(24)
					ui.Text(c, step).TextColor(p.InkMuted)
				})
			}
			ui.Row(c).Gap(10).Children(func() {
				if acrylic.PrimaryButton(c, p, "添加订阅", false).Clicked() {
					a.router.Push("/profiles")
				}
				if acrylic.Button(c, p, "导入本地 YAML", false).Clicked() {
					a.importProfile()
				}
			})
			ui.Text(c, "配置、连接、规则、日志与 DNS 工具都在左侧。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		})
	})
}
func (a *App) pageProxiesLegacy(c *ui.Context, p acrylic.Palette) {
	s := a.state.View()
	opacity := a.cardOpacity()
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, "代理").FontSize(a.fsHead(24)).Bold()
			ui.Textf(c, "%d 个代理组 · 点击节点切换", len(s.Groups)).FontSize(a.fs(12)).TextColor(p.InkSubtle)
		})
		ui.Spacer(c)
		acrylic.SearchField(c, p, &a.proxySearch, "搜索组或节点")
		if acrylic.Button(c, p, "刷新", false).Clicked() {
			a.refreshProxies()
		}
	})
	a.errorBar(c, p)

	groups := sortedGroups(s)
	if a.proxySearch != "" {
		q := strings.ToLower(a.proxySearch)
		filtered := groups[:0]
		for _, g := range groups {
			proxy := s.Proxies[g]
			if strings.Contains(strings.ToLower(g), q) || strings.Contains(strings.ToLower(proxy.Now), q) {
				filtered = append(filtered, g)
			}
		}
		groups = filtered
	}
	if len(groups) == 0 {
		ui.Text(c, "没有匹配的代理组。启动内核并载入包含 proxies 的配置后显示。").TextColor(p.InkMuted)
		return
	}

	for _, group := range groups {
		g := s.Proxies[group]
		card := a.panel(c, p, opacity).Padding(a.cardPad())
		card.Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, group).FontSize(a.fs(15)).Bold().SingleLine()
				acrylic.Chip(c, p, g.Type, p.InkSubtle)
				ui.Spacer(c)
				ui.Text(c, "当前 "+g.Now).FontSize(a.fs(11)).TextColor(p.InkMuted)
			})
			limit := len(g.All)
			if limit > 60 {
				limit = 60
			}
			for _, member := range g.All[:limit] {
				member := member
				row := acrylic.Row(c, p, member == g.Now).Cursor(ui.CursorPointer)
				row.Children(func() {
					ui.Text(c, member).SingleLine()
					ui.Spacer(c)
					if member == g.Now {
						acrylic.Chip(c, p, "当前", p.Success)
					}
					if ms, ok := a.delayFor(member); ok {
						ui.Textf(c, "%d ms", ms).FontSize(a.fs(11)).TextColor(p.InkSubtle)
					}
					if mbps, ok := a.speedFor(member); ok {
						ui.Textf(c, "%.1f Mbps", mbps).FontSize(a.fs(11)).TextColor(p.InkSubtle)
					}
					if acrylic.Button(c, p, "延迟", false).Clicked() {
						a.testDelay(member)
					}
					if acrylic.Button(c, p, "测速", false).Clicked() {
						a.testSpeed(group, member)
					}
					if acrylic.Button(c, p, "选择", false).Clicked() {
						a.selectProxy(group, member)
					}
				})
				if row.Clicked() && member != g.Now {
					a.selectProxy(group, member)
				}
			}
			if len(g.All) > limit {
				ui.Textf(c, "另有 %d 个节点未显示", len(g.All)-limit).FontSize(a.fs(11)).TextColor(p.InkSubtle)
			}
		})
	}
}

func sortedGroups(s core.Snapshot) []string {
	groups := append([]string(nil), s.Groups...)
	sort.Strings(groups)
	return groups
}
func (a *App) pageProfiles(c *ui.Context, p acrylic.Palette) {
	if a.baseUID != "" {
		a.pageProfileEditor(c, p)
		return
	}
	opacity := a.cardOpacity()
	ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, "配置").FontSize(a.fsHead(24)).Bold()
		ui.Text(c, "订阅与本地 YAML；启用会原子切换内核配置").FontSize(a.fs(12)).TextColor(p.InkSubtle)
	})
	a.errorBar(c, p)

	form := a.panel(c, p, a.cardOpacity()).Padding(a.cardPad())
	form.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "添加订阅").Bold()
			ui.Spacer(c)
			if acrylic.Button(c, p, "导入本地 YAML", false).Clicked() {
				a.importProfile()
			}
		})
		ui.TextInput(c, &a.subURL).Placeholder("https://example.com/sub").Width(520)
		if acrylic.PrimaryButton(c, p, "添加", a.isBusy()).Clicked() {
			a.addSubscription()
		}
	})

	list := a.profiles.List()
	selected := a.profiles.Selected()
	if len(list) == 0 {
		ui.Text(c, "还没有配置。添加订阅或导入本地 YAML 后，点「启用」开始代理。").TextColor(p.InkMuted)
		return
	}
	for _, prof := range list {
		prof := prof
		current := prof.UID == selected
		card := a.panel(c, p, opacity).Padding(a.cardPad())
		card.Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, prof.Name).FontSize(a.fs(16)).Bold().SingleLine()
				acrylic.Chip(c, p, sourceLabel(prof.Source), p.InkSubtle)
				if current {
					acrylic.Chip(c, p, "已启用", p.Success)
				}
				// Show that overrides exist: losing them used to be invisible
				// until the next subscription switch.
				if prof.HasOverride {
					acrylic.Chip(c, p, "YAML 覆写", p.InkSubtle)
				}
				if prof.HasScript {
					acrylic.Chip(c, p, "脚本", p.InkSubtle)
				}
				ui.Spacer(c)
				if acrylic.Button(c, p, "编辑 YAML", false).Clicked() {
					a.openProfileEditor(prof.UID)
				}
				if prof.Source == "subscription" {
					if acrylic.Button(c, p, "同步", a.isBusy()).Clicked() {
						a.syncProfile(prof.UID)
					}
				}
				if !current {
					if acrylic.Button(c, p, "重命名", false).Clicked() {
						a.beginRename(prof.UID, prof.Name)
					}
					if acrylic.Button(c, p, "复制", false).Clicked() {
						a.duplicateProfile(prof.UID)
					}
					if acrylic.Button(c, p, "启用", false).Clicked() {
						a.selectProfile(prof.UID)
					}
					if acrylic.Button(c, p, "删除", false).Clicked() {
						a.deleteProfile(prof.UID)
					}
				}
			})
			if a.renameUID == prof.UID {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c, &a.renameText).Width(260)
					if acrylic.PrimaryButton(c, p, "保存", false).Clicked() {
						a.saveRename()
					}
					if acrylic.Button(c, p, "取消", false).Clicked() {
						a.renameUID = ""
					}
				})
			}
			ui.Textf(c, "更新于 %s", prof.UpdatedAt.Format("2006-01-02 15:04")).FontSize(a.fs(11)).TextColor(p.InkSubtle)
			if u := prof.Userinfo; u != nil && u.Total > 0 {
				used := u.Upload + u.Download
				ui.Progress(c, float64(used)/float64(u.Total)).Height(6).Width(360)
				ui.Textf(c, "已用 %s / %s", format.Bytes(used), format.Bytes(u.Total)).FontSize(a.fs(11)).TextColor(p.InkMuted)
			}
		})
	}
}
func (a *App) pageSettings(c *ui.Context, p acrylic.Palette) {

	ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, "设置").FontSize(a.fsHead(24)).Bold()
		ui.Text(c, "外观、内核与系统集成").FontSize(a.fs(12)).TextColor(p.InkSubtle)
	})
	a.errorBar(c, p)

	ui.Row(c).Fill().Gap(16).AlignItems(ui.Stretch).Children(func() {
		nav := ui.Column(c).Width(176).Shrink(0).Gap(2)
		nav.Children(func() {
			sections := []struct{ id, label string }{
				{"general", i18n.T("常规", "General")}, {"appearance", i18n.T("外观", "Appearance")}, {"kernel", i18n.T("内核", "Core")},
				{"system", i18n.T("系统", "System")}, {"advanced", i18n.T("高级内核", "Advanced core")}, {"tray", i18n.T("托盘", "Tray")},
				{"hotkeys", i18n.T("热键", "Hotkeys")}, {"update", i18n.T("更新", "Updates")}, {"data", i18n.T("数据", "Data")}, {"about", i18n.T("关于", "About")},
			}
			for _, s := range sections {
				s := s
				row := acrylic.Row(c, p, a.settingsSection == s.id)
				row.Children(func() { ui.Text(c, s.label) })
				if row.Clicked() {
					a.settingsSection = s.id
				}
			}
		})

		form := a.panel(c, p, a.cardOpacity()).Padding(a.cardPad()).Grow(1)
		form.Children(func() { a.settingsForm(c, p) })
	})
}

func (a *App) settingsForm(c *ui.Context, p acrylic.Palette) {
	switch a.settingsSection {
	case "appearance":
		ui.Text(c, i18n.T("外观", "Appearance")).FontSize(a.fs(15)).Bold()
		ui.Text(c, "材质").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		seg := acrylic.SegmentedText(c, p, &a.presetIdx, "液态玻璃", "透明", "实色")
		if seg.Changed() {
			a.applyAppearance()
		}
		ui.Text(c, "液态玻璃模糊窗后内容；透明直接显示桌面；实色关闭透明，适合远程桌面。").
			FontSize(11).TextColor(p.InkSubtle)
		if acrylic.Checkbox(c, p, &a.monochromeIcons, "侧栏图标使用单色").Changed() {
			if err := a.settings.Update(func(s *settings.Settings) { s.UI.MonochromeIcons = a.monochromeIcons }); err != nil {
				a.setError(err)
			}
			a.invalidate()
		}
		if presets[clampIdx(a.presetIdx, len(presets))] != "solid" {
			changed := false
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "面板不透明度").FontSize(a.fs(11)).TextColor(p.InkSubtle).Width(120)
				if ui.Slider(c, &a.opacity, 0, 1).Width(260).Changed() {
					changed = true
				}
				ui.Textf(c, "%.0f%%", a.opacity*100).FontSize(a.fs(11)).TextColor(p.InkMuted).Width(48)
			})
			if changed {
				a.applyAppearance()
			}
		}
		ui.Text(c, "主题").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		theme := acrylic.SegmentedText(c, p, &a.themeIdx, "跟随系统", "浅色", "深色")
		if theme.Changed() {
			a.applyTheme(a.themeIdx)
		}
		ui.Text(c, "密度").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		density := acrylic.SegmentedText(c, p, &a.densityIdx, "舒适", "紧凑")
		if density.Changed() {
			a.applyAppearance()
		}
		ui.Text(c, "舒适：正文 15.5px、行距更松，100% 缩放下就能看清。紧凑：正文 13px、留白更少，一屏能多放几行。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		// Text size and family are separate from the density preset: density
		// changes spacing and the base size, these two change only the glyphs,
		// which is what people actually adjust when 100% display scaling makes
		// the default look small.
		fontChanged := false
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "正文字号").FontSize(a.fs(11)).TextColor(p.InkSubtle).Width(120)
			// Show the resulting body size in pixels: "13 px" is something a
			// person can compare with, "118%" is not.
			if ui.StepSlider(c, &a.bodySize, fontFactorMin, fontFactorMax, 0.05).Width(220).Changed() {
				fontChanged = true
			}
			ui.Text(c, a.bodySizeLabel()).FontSize(a.fs(11)).TextColor(p.InkMuted).Width(60)
			if acrylic.Button(c, p, "默认", false).Clicked() {
				a.bodySize = fontFactorDefault
				fontChanged = true
			}
		})
		ui.Text(c, "整个界面的文字都跟着这个字号走（标题、正文、表格、侧栏）。窗口放不下时拉大窗口即可。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Text(c, "字体").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		a.fontPicker(c, p, func() { fontChanged = true })
		ui.Text(c, "下拉框列出本机全部已安装字体，点选即生效并保存。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		if fontChanged {
			a.applyAppearance()
		}

	case "kernel":
		ui.Text(c, i18n.T("内核", "Core")).FontSize(a.fs(15)).Bold()
		ui.Text(c, "端口、转发模式与日志级别；端口改动会重启内核。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
			acrylic.TextField(c, p, &a.mixed, acrylic.TextFieldOptions{
				Label: "混合端口", Description: "HTTP/SOCKS 客户端连接端口", Width: 180,
			})
			acrylic.TextField(c, p, &a.controller, acrylic.TextFieldOptions{
				Label: "Controller 端口", Description: "仅本机 REST，供界面读取状态", Width: 200,
			})
		})
		ui.Text(c, "修改端口会重启内核；端口被占用时会自动回落到随机本机端口。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Text(c, "转发模式").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		seg := acrylic.SegmentedText(c, p, &a.modeIdx, "规则", "全局", "直连")
		if seg.Changed() {
			a.applyMode(a.modeIdx)
		}
		ui.Text(c, "日志级别").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		if lg := acrylic.SegmentedText(c, p, &a.logLevelIdx, "Info", "Debug", "Warning", "Error"); lg.Changed() {
			a.applyLogLevel(a.logLevelIdx)
		}
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if acrylic.PrimaryButton(c, p, "保存", false).Clicked() {
				a.saveSettings()
			}
			if acrylic.Button(c, p, "重启内核", !a.state.View().Started || a.isBusy()).Clicked() {
				a.restartCore()
			}
		})
		ui.Textf(c, "当前内核：%s · %s", kernelVersion(a.state.View().Version), startedText(a.state.View().Started)).FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if acrylic.PrimaryButton(c, p, "保存", false).Clicked() {
				a.saveSettings()
			}
			ui.Text(c, "修改端口会重启内核。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		})

	case "system":
		ui.Text(c, i18n.T("系统", "System")).FontSize(a.fs(15)).Bold()
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, "系统代理").FontSize(a.fs(14)).Bold()
				ui.Textf(c, "127.0.0.1:%d", a.settings.Get().Core.MixedPort).FontSize(a.fs(11)).TextColor(p.InkSubtle)
			})
			ui.Spacer(c)
			if acrylic.Checkbox(c, p, &a.systemProxy, "启用").Changed() {
				a.toggleSystemProxy(a.systemProxy)
			}
		})
		ui.Text(c, "绕过列表").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		acrylic.TextField(c, p, &a.bypass, acrylic.TextFieldOptions{
			Label: "绕过列表", Description: "分号分隔，例如 <local>;127.*;192.168.*", Width: 520,
		})
		if acrylic.Button(c, p, "保存绕过列表", false).Clicked() {
			a.saveBypass()
		}
		ui.Text(c, "测试 URL").FontSize(a.fs(13)).Bold()
		ui.Text(c, "测延迟走 HEAD/204 小文件；测速下载下面这个真实文件。留空使用默认值。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		acrylic.TextField(c, p, &a.testDelayURL, acrylic.TextFieldOptions{
			Label: "测延迟 URL", Description: "mihomo 向此 URL 发请求并测量往返时间", Width: 560,
		})
		acrylic.TextField(c, p, &a.testSpeedURL, acrylic.TextFieldOptions{
			Label: "测速 URL（直链）", Description: "通过 mixed 端口实际下载该文件计算 Mbps", Width: 560,
		})
		if acrylic.Button(c, p, "保存测试设置", false).Clicked() {
			delayURL := strings.TrimSpace(a.testDelayURL)
			if delayURL == "" {
				delayURL = "https://www.gstatic.com/generate_204"
			}
			speedURL := strings.TrimSpace(a.testSpeedURL)
			if speedURL == "" {
				speedURL = "https://speed.cloudflare.com/__down?bytes=4000000"
			}
			a.testDelayURL, a.testSpeedURL = delayURL, speedURL
			if err := a.settings.Update(func(s *settings.Settings) {
				s.Test.DelayURL = delayURL
				s.Test.SpeedURL = speedURL
			}); err != nil {
				a.setError(err)
			} else {
				a.setStatus("测试 URL 已保存")
			}
		}
		ui.Text(c, "TUN 需要管理员权限；开启后会自动提权重启。").FontSize(a.fs(11)).TextColor(p.InkSubtle)

	case "general":
		ui.Text(c, i18n.T("常规", "General")).FontSize(a.fs(15)).Bold()
		ui.Text(c, "启动、关闭与登录时的应用行为。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Text(c, "语言").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		if seg := acrylic.SegmentedText(c, p, &a.languageIdx, "跟随系统", "简体中文", "English"); seg.Changed() {
			lang := "auto"
			if a.languageIdx == 1 {
				lang = "zh-CN"
			} else if a.languageIdx == 2 {
				lang = "en"
			}
			if err := a.settings.Update(func(st *settings.Settings) { st.App.Language = lang }); err != nil {
				a.setError(err)
			} else {
				i18n.Set(lang)
				a.invalidate()
			}
		}
		changed := false
		if acrylic.Checkbox(c, p, &a.autoStart, "启动时自动启用上次配置").Changed() {
			changed = true
		}
		if acrylic.Checkbox(c, p, &a.closeTray, "关闭窗口时保留在托盘").Changed() {
			changed = true
		}
		if acrylic.Checkbox(c, p, &a.openAtLogin, "登录时启动 myclash（静默驻留托盘）").Changed() {
			if err := mygo.App.SetOpenAtLogin(a.openAtLogin); err != nil {
				a.setError(err)
			} else {
				changed = true
			}
		}
		if acrylic.Checkbox(c, p, &a.notifications, "窗口不在前台时发送系统通知").Changed() {
			changed = true
		}
		if changed {
			_ = a.settings.Update(func(s *settings.Settings) {
				s.App.AutoStartProfile = a.autoStart
				s.App.CloseToTray = a.closeTray
				s.App.OpenAtLogin = a.openAtLogin
				s.App.Notifications = a.notifications
			})
		}
	case "data":
		ui.Text(c, i18n.T("数据", "Data")).FontSize(a.fs(15)).Bold()
		ui.Text(c, "日志会写到数据目录的 logs/core.log；保留策略只影响这个文件。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Text(c, "保留时间").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		acrylic.SegmentedText(c, p, &a.logRetentionIdx, "永久", "1 天", "7 天", "30 天")
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			acrylic.TextField(c, p, &a.logMaxText, acrylic.TextFieldOptions{Label: "单文件上限 MB", Description: "达到上限时清空当前日志文件", Width: 190})
			if acrylic.Button(c, p, "应用日志策略", false).Clicked() {
				mb := atoiSafe(a.logMaxText)
				if mb <= 0 {
					mb = 8
				}
				if mb > 1024 {
					mb = 1024
				}
				if err := a.settings.Update(func(s *settings.Settings) {
					s.Logs.Retention = logRetentionValue(a.logRetentionIdx)
					s.Logs.MaxSizeMB = mb
				}); err != nil {
					a.setError(err)
					return
				}
				a.mu.Lock()
				a.logMaxMB = mb
				a.logMaxText = strconv.Itoa(mb)
				a.mu.Unlock()
				a.cleanupLogs()
				a.setStatus("日志策略已应用")
			}
			if acrylic.Button(c, p, "立即清空日志", false).Clicked() {
				a.clearLogs()
				a.setStatus("日志已清空")
			}
		})
		ui.Text(c, "WebDAV 同步").FontSize(a.fs(13)).Bold()
		ui.Text(c, "备份 zip 会 PUT 到该地址；下载后覆盖并重启。密码保存在 settings.yaml，请使用专用应用密码。").
			FontSize(11).TextColor(p.InkSubtle)
		acrylic.TextField(c, p, &a.webdavURL, acrylic.TextFieldOptions{Label: "WebDAV 地址或文件 URL", Description: "例如 https://dav.example.com/myclash/", Width: 560})
		ui.Row(c).Gap(10).Children(func() {
			acrylic.TextField(c, p, &a.webdavUser, acrylic.TextFieldOptions{Label: "用户名", Width: 240})
			acrylic.TextField(c, p, &a.webdavPass, acrylic.TextFieldOptions{Label: "密码 / 应用密码", Description: "建议使用专用应用密码", Width: 240})
		})
		ui.Row(c).Gap(8).Wrap().Children(func() {
			if acrylic.Button(c, p, "保存 WebDAV", false).Clicked() {
				a.saveWebDAV()
			}
			if acrylic.Button(c, p, "上传备份", false).Clicked() {
				a.uploadWebDAV()
			}
			if acrylic.Button(c, p, "从 WebDAV 恢复", false).Clicked() {
				a.downloadWebDAV()
			}
		})
		ui.Textf(c, "配置目录：%s", a.dataDir).FontSize(a.fs(11)).TextColor(p.InkMuted)
		ui.Text(c, "备份包含设置、订阅、覆写与日志；诊断包不包含订阅原始配置。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Row(c).Gap(8).Wrap().Children(func() {
			if acrylic.Button(c, p, "打开数据目录", false).Clicked() {
				a.openDataDir()
			}
			if acrylic.Button(c, p, "导出备份", false).Clicked() {
				a.backupData()
			}
			if acrylic.Button(c, p, "导入备份", false).Clicked() {
				a.restoreData()
			}
			if acrylic.Button(c, p, "导出诊断", false).Clicked() {
				a.exportDiagnostics()
			}
			if acrylic.Button(c, p, "重置数据", false).Clicked() {
				a.resetData()
			}
		})

	case "about":
		ui.Text(c, i18n.T("关于", "About")).FontSize(a.fs(15)).Bold()
		ui.Textf(c, "myclash %s · mihomo %s", mygo.App.Version(), kernelVersion(a.state.View().Version)).FontSize(a.fs(12)).TextColor(p.InkMuted)
		ui.Text(c, "GPL-3.0 · 源码与问题反馈见仓库").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		if acrylic.Button(c, p, "退出 myclash", false).Clicked() {
			a.quitApp()
		}

	case "advanced":
		ui.Text(c, i18n.T("高级内核", "Advanced core")).FontSize(a.fs(15)).Bold()
		ui.Text(c, "只在明确知道影响时修改；保存会重启内核。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		changed := false
		if acrylic.Checkbox(c, p, &a.unifiedDelay, "unified-delay（统一延迟）").Changed() {
			changed = true
		}
		ui.Text(c, "把延迟测试统一成同一种握手方式，数据更可比。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		if acrylic.Checkbox(c, p, &a.tcpConcurrent, "tcp-concurrent（并发连接）").Changed() {
			changed = true
		}
		ui.Text(c, "对同一域名同时尝试多个 IP，通常更快，但会增加连接数。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Text(c, "find-process-mode（进程归属）").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Text(c, "Off 最省 CPU；Strict 只查询规则需要的连接；Always 每个连接都查询。TUN 开启时会强制 Always，否则进程列无法归属。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		fp := acrylic.SegmentedText(c, p, &a.findProcessIdx, "Off", "Strict", "Always")
		if fp.Changed() {
			changed = true
		}
		ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
			acrylic.TextField(c, p, &a.fingerprint, acrylic.TextFieldOptions{
				Label: "TLS 客户端指纹", Description: "常用 chrome；匹配服务端指纹策略", Width: 200,
			})
			acrylic.TextField(c, p, &a.iface, acrylic.TextFieldOptions{
				Label: "出站网卡（可选）", Description: "留空自动选择；指定时填网卡名", Width: 200,
			})
			acrylic.TextField(c, p, &a.routingMark, acrylic.TextFieldOptions{
				Label: "routing-mark（Linux）", Description: "0 表示关闭；需与策略路由配合", Width: 200,
			})
		})
		ui.Text(c, "保存后重启内核生效。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if acrylic.PrimaryButton(c, p, "保存", false).Clicked() {
				changed = true
			}
			if acrylic.Button(c, p, "恢复默认", false).Clicked() {
				a.unifiedDelay = true
				a.tcpConcurrent = true
				a.findProcessIdx = findProcessIndex("always")
				a.fingerprint = "chrome"
				a.iface = ""
				a.routingMark = "0"
				changed = true
			}
			if changed {
				ui.Text(c, "保存后重启内核生效。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
			}
		})
		if changed {
			a.applyAdvanced()
		}
	case "tray":
		ui.Text(c, i18n.T("托盘", "Tray")).FontSize(a.fs(15)).Bold()
		ui.Text(c, "关闭窗口后是否继续驻留，以及托盘菜单里能直接做什么。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		if acrylic.Checkbox(c, p, &a.closeTray, "关闭窗口时保留在托盘").Changed() {
			if err := a.settings.Update(func(s *settings.Settings) { s.App.CloseToTray = a.closeTray }); err != nil {
				a.setError(err)
			}
		}
		if acrylic.Checkbox(c, p, &a.askOnClose, "关闭窗口时询问（隐藏还是退出）").Changed() {
			if err := a.settings.Update(func(s *settings.Settings) { s.App.AskOnClose = a.askOnClose }); err != nil {
				a.setError(err)
			}
		}
		ui.Text(c, "右键托盘图标：显示窗口、当前配置、规则/全局/直连、TUN、重启内核、系统代理、退出。").FontSize(a.fs(11)).TextColor(p.InkMuted)
		ui.Text(c, "左键托盘图标：显示主窗口。退出会先移除图标并停止内核。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		ui.Row(c).Gap(8).Children(func() {
			if acrylic.Button(c, p, "显示窗口", false).Clicked() && a.win != nil {
				a.win.Show()
				a.win.Focus()
			}
			if acrylic.Button(c, p, "退出 myclash", false).Clicked() {
				a.quitApp()
			}
		})

	case "hotkeys":
		ui.Text(c, i18n.T("热键", "Hotkeys")).FontSize(a.fs(15)).Bold()
		ui.Text(c, "全局热键：窗口不在前台时也会触发。格式如 CmdOrCtrl+Shift+M，留空即禁用。").
			FontSize(11).TextColor(p.InkSubtle)
		type hotkeyEntry struct {
			title string
			desc  string
			value *string
			def   string
		}
		entries := []hotkeyEntry{
			{"显示窗口", "唤醒并聚焦主窗口", &a.hotkeyShow, "CmdOrCtrl+Shift+M"},
			{"切换模式", "规则 → 全局 → 直连 循环", &a.hotkeyMode, "CmdOrCtrl+Shift+R"},
			{"系统代理", "打开或关闭系统代理", &a.hotkeyProxy, "CmdOrCtrl+Shift+P"},
			{"TUN", "打开或关闭 TUN", &a.hotkeyTUN, "CmdOrCtrl+Shift+T"},
			{"退出应用", "立即退出并释放内核", &a.hotkeyQuit, "CmdOrCtrl+Shift+Q"},
		}
		seen := map[string]string{}
		conflict := ""
		for _, e := range entries {
			e := e
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Width(180).Gap(2).Children(func() {
					ui.Text(c, e.title).FontSize(a.fs(13)).Bold()
					ui.Text(c, e.desc).FontSize(a.fs(11)).TextColor(p.InkSubtle).SingleLine()
				})
				ui.TextInput(c, e.value).Width(250)
				if acrylic.Button(c, p, "默认", false).Clicked() {
					*e.value = e.def
				}
				if acrylic.Button(c, p, "清除", false).Clicked() {
					*e.value = ""
				}
			})
			v := strings.ToLower(strings.TrimSpace(*e.value))
			if v == "" {
				continue
			}
			if prev, ok := seen[v]; ok {
				conflict = fmt.Sprintf("%s 与 %s 使用了同一个组合：%s", prev, e.title, *e.value)
			} else {
				seen[v] = e.title
			}
		}
		if conflict != "" {
			ui.Text(c, "冲突："+conflict).FontSize(a.fs(11)).TextColor(p.Danger)
		}
		ui.Text(c, "保存后立即重新注册；如果组合已被系统或其他应用占用，该项不会生效，可换一个组合。").
			FontSize(11).TextColor(p.InkSubtle)
		if acrylic.PrimaryButton(c, p, "保存并注册", false).Clicked() {
			if conflict != "" {
				a.setError(errors.New(conflict))
				return
			}
			if err := a.settings.Update(func(s *settings.Settings) {
				s.Hotkeys.Show = a.hotkeyShow
				s.Hotkeys.SystemProxy = a.hotkeyProxy
				s.Hotkeys.TUN = a.hotkeyTUN
				s.Hotkeys.Mode = a.hotkeyMode
				s.Hotkeys.Quit = a.hotkeyQuit
			}); err != nil {
				a.setError(err)
				return
			}
			a.registerHotkeys()
			a.setStatus("热键已注册")
		}

	case "update":
		ui.Text(c, i18n.T("更新", "Updates")).FontSize(a.fs(15)).Bold()
		ui.Textf(c, "当前版本：%s", mygo.App.Version()).FontSize(a.fs(12)).TextColor(p.InkMuted)
		autoCheck := a.settings.AutoCheckUpdates()
		if acrylic.Checkbox(c, p, &autoCheck, "每天自动检查更新").Changed() {
			if err := a.settings.SetAutoCheckUpdates(autoCheck); err != nil {
				a.setError(err)
			}
		}
		ui.Text(c, "发现新版本时弹出提示；选择“取消”会关闭自动检查。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		if !mygo.Updater.Enabled() {
			ui.Text(c, "开发版、便携版或未配置签名发布的构建不会自动更新；发布版从 GitHub Releases 检查签名更新。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		}
		a.mu.Lock()
		status := a.updateStatus
		version := a.updateVersion
		notes := a.updateNotes
		busy := a.updateBusy
		progress := a.updateProgress
		a.mu.Unlock()
		if status != "" {
			ui.Text(c, status).FontSize(a.fs(11)).TextColor(p.InkMuted)
		}
		if progress > 0 && busy {
			ui.Progress(c, progress).Height(6).Width(360)
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if acrylic.Button(c, p, "检查更新", busy || !mygo.Updater.Enabled()).Clicked() {
				a.checkUpdates()
			}
			if version != "" && acrylic.PrimaryButton(c, p, "安装并重启", busy).Clicked() {
				a.installUpdate()
			}
		})
		if notes != "" {
			ui.Text(c, "更新说明").FontSize(a.fs(11)).TextColor(p.InkSubtle)
			ui.Text(c, notes).FontSize(a.fs(11)).TextColor(p.InkMuted)
		}
	}
}
func (a *App) isBusy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.busy
}

func (a *App) applyTheme(idx int) {
	modes := []string{"system", "light", "dark"}
	if idx < 0 || idx >= len(modes) {
		return
	}
	mode := modes[idx]
	if err := a.settings.Update(func(s *settings.Settings) { s.UI.Theme = mode }); err != nil {
		a.setError(err)
		return
	}
	acrylic.SetAppearance(mode)
	a.dark = mode == "dark" || (mode == "system" && mygo.Theme.IsDark())
	a.invalidate()
}

func (a *App) pageOverride(c *ui.Context, p acrylic.Palette) {
	current, ok := a.profiles.CurrentMeta()
	ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, "覆写").FontSize(a.fsHead(24)).Bold()
		ui.Text(c, "YAML 合并：映射深合并、列表前插/后插、delete 点路径；JavaScript：function main(config) 返回新 config").FontSize(a.fs(12)).TextColor(p.InkSubtle)
	})
	if !ok {
		ui.Text(c, "先添加并启用一个配置。").TextColor(p.InkMuted)
		return
	}
	if a.override == nil || a.overrideUID != current.UID {
		data, _ := a.profiles.Override(current.UID)
		buf := editor.NewBuffer(string(data))
		buf.SetLanguage(editor.LanguageFor("override.yaml"))
		a.override = &editor.State{Buffer: buf}
		a.overrideUID = current.UID
	}
	// The script is a single global document. It used to be keyed by the
	// profile UID, so switching subscriptions silently "lost" it; the global
	// script applies to every profile and survives those switches.
	if a.overrideScript == nil {
		data, _ := a.profiles.ScriptGlobal()
		buf := editor.NewBuffer(string(data))
		buf.SetLanguage(editor.LanguageFor("override.js"))
		a.overrideScript = &editor.State{Buffer: buf}
		a.overrideScriptUID = "global"
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		acrylic.SegmentedText(c, p, &a.overrideMode, "YAML 合并", "JavaScript")
	})
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Textf(c, "当前配置：%s", current.Name).FontSize(a.fs(11)).TextColor(p.InkSubtle)
		if a.overrideMode == 1 {
			ui.Text(c, "脚本对所有订阅生效；每个订阅的独立脚本会在此基础上继续执行").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		} else {
			ui.Text(c, "YAML 覆写只对当前订阅生效").FontSize(a.fs(11)).TextColor(p.InkSubtle)
		}
		ui.Spacer(c)
		if acrylic.PrimaryButton(c, p, "保存并重载", false).Clicked() {
			if a.overrideMode == 1 {
				a.saveScriptOverride()
			} else {
				a.saveOverride()
			}
		}
		if acrylic.Button(c, p, "清空", false).Clicked() {
			if a.overrideMode == 1 {
				a.overrideScript.Buffer.Set("")
				a.saveScriptOverride()
			} else {
				a.override.Buffer.Set("")
				a.saveOverride()
			}
		}
	})
	a.errorBar(c, p)
	ui.Column(c).Height(520).Background(p.Code).Radius(8).Padding(10).Clip().Children(func() {
		view := a.override
		if a.overrideMode == 1 {
			view = a.overrideScript
		}
		editor.View(c, view).Fill()
	})
}

func (a *App) currentNode(s core.Snapshot) (string, core.Proxy, bool) {
	a.mu.Lock()
	group, node := a.proxyGroup, a.proxyNode
	a.mu.Unlock()
	if group != "" {
		if p, ok := s.Proxies[group]; ok {
			if node == "" || node == p.Now {
				if p.Now != "" {
					return group, p, true
				}
			} else {
				for _, member := range p.All {
					if member == node {
						p.Now = node
						return group, p, true
					}
				}
			}
		}
	}
	if p, ok := s.Proxies["GLOBAL"]; ok && realNode(p.Now) {
		return "GLOBAL", p, true
	}
	for _, g := range s.Groups {
		if p, ok := s.Proxies[g]; ok && realNode(p.Now) {
			return g, p, true
		}
	}
	if p, ok := s.Proxies["GLOBAL"]; ok && p.Now != "" {
		return "GLOBAL", p, true
	}
	return "", core.Proxy{}, false
}

func realNode(name string) bool {
	switch name {
	case "", "DIRECT", "REJECT", "REJECT-DROP", "PASS":
		return false
	}
	return true
}
func kernelVersion(core string) string {
	if v := mihomoVersion(); v != "" {
		return v
	}
	return shortVersion(core)
}

func shortVersion(v string) string {
	if v == "" {
		return "未运行"
	}
	if len(v) > 12 {
		return v[:12]
	}
	return v
}

func uptime(start time.Time) string {
	if start.IsZero() {
		return "—"
	}
	return time.Since(start).Round(time.Second).String()
}

func sourceLabel(source string) string {
	if source == "subscription" {
		return "订阅"
	}
	return "本地"
}
