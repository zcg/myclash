package app

import (
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"myclash/internal/platform"
	"myclash/internal/ui/acrylic"
)

// fontPickerWidth keeps the closed picker from resizing as the name changes.
const fontPickerWidth = 260

// fontPicker renders a real drop-down for the UI font.
//
// It is MyGo's native menu (ui.Menu), which is the same mechanism the tray and
// context menus use, so the list can hold every font installed on the machine —
// hundreds of entries — and scrolls natively. The previous version offered a
// handful of hard-coded chips, which is not what a font picker is.
func (a *App) fontPicker(c *ui.Context, p acrylic.Palette, onChange func()) {
	if a.fontChoices == nil {
		a.loadFontChoices()
	}

	label := a.systemFontLabel()
	button := ui.Row(c).Gap(8).AlignItems(ui.Center).Height(32).Padding(0, 10).
		Radius(acrylic.RadiusMD).Width(fontPickerWidth).
		Background(p.Wash(acrylic.Filled, false, false)).Border(1, p.Hairline)
	button.Cursor(ui.CursorPointer)
	button.Children(func() {
		ui.Text(c, label).FontSize(a.fs(12)).TextColor(p.Ink).SingleLine().Grow(1)
		// A caret so it reads as a drop-down rather than a button.
		ui.Text(c, "▾").FontSize(a.fs(11)).TextColor(p.InkMuted)
	})
	button.Menu(func(m *ui.Menu) {
		// "System default" first, then every installed family.
		if m.Item("系统默认（跟随 Windows）").Chosen() && a.fontFamily != "" {
			a.fontFamily = ""
			onChange()
			return
		}
		m.Separator()
		for _, family := range a.fontChoices {
			family := family
			item := m.Item(family)
			if strings.EqualFold(family, a.fontFamily) {
				item.Checked(true)
			}
			if item.Chosen() {
				a.fontFamily = family
				onChange()
				return
			}
		}
	})
}

// loadFontChoices reads the installed font families once.
//
// The list is cached for the process: installing a font while myclash runs is
// rare, and re-reading the registry on every frame is not free.
func (a *App) loadFontChoices() {
	families := platform.InstalledFonts()
	if len(families) == 0 {
		// Enumeration failed (a stripped Windows, or a non-Windows build with no
		// list): fall back to names that are safe to offer everywhere.
		families = []string{"Microsoft YaHei UI", "Microsoft YaHei", "Segoe UI", "Noto Sans SC", "Source Han Sans SC"}
	}
	out := make([]string, 0, len(families))
	for _, f := range families {
		f = strings.TrimSpace(f)
		if f == "" || strings.HasPrefix(f, "@") {
			continue
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i]) < strings.ToLower(out[j])
	})
	a.fontChoices = out
}

// systemFontLabel is the display name of the configured font family.
func (a *App) systemFontLabel() string {
	if a.fontFamily == "" {
		return "系统默认"
	}
	return a.fontFamily
}
