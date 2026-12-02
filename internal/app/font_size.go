package app

import (
	"math"
	"strconv"
)

// Text sizing, the simple way.
//
// The pages author every size in pixels, calibrated for this UI: 11 is body
// text, 24 a page title. Those numbers are the design. The font size setting
// therefore stores a plain multiplier around that design — default 1, range
// 0.85–1.35 — and fs() does exactly one multiplication:
//
//	fs(11) at 1.00 -> 11px      (unchanged: this is the design)
//	fs(11) at 1.20 -> 13.2px    (larger body text)
//	fs(24) at 1.20 -> 28.8px    (title grows by the same 20%)
//
// There is no second scale, no theme multiplication, no zoom: earlier versions
// compounded two of those and produced 200px headings.
const (
	// Default is 14px body text (14/11 of the design), because the design's
	// 11px reads small at 100% display scaling — the same reason this setting
	// exists at all.
	fontFactorDefault = 14.0 / 11.0
	// 11–18px body text.
	fontFactorMin = 11.0 / 11.0
	fontFactorMax = 18.0 / 11.0
)

// fs scales a design pixel size by the user's font factor.
func (a *App) fs(size float32) float32 {
	return size * a.fontFactor()
}

// fontFactor returns the user's multiplier, clamped.
func (a *App) fontFactor() float32 {
	a.mu.Lock()
	f := a.bodySize
	a.mu.Unlock()
	if f <= 0 {
		return fontFactorDefault
	}
	// Settings files from the pixel-era store 11–16; treat those as sizes and
	// convert once (13px ≈ 1.18 of the 11px design).
	if f >= 8 {
		f = f / 11
	}
	if f < fontFactorMin {
		f = fontFactorMin
	}
	if f > fontFactorMax {
		f = fontFactorMax
	}
	return float32(f)
}

// bodySizeLabel formats the multiplier as the body text size a user recognizes,
// so the settings page can say "正文 13px" instead of "118%".
func (a *App) bodySizeLabel() string {
	return strconv.FormatFloat(float64(11*a.fontFactor()), 'f', 0, 32) + " px"
}

// fsHead scales a heading size. Headings grow more slowly than body text
// (square root of the factor) so that enlarging the body does not make the
// page title twice as tall as the content: at 1.45 the body goes 11→16 while
// the 24px title goes 24→29 instead of 24→35.
func (a *App) fsHead(size float32) float32 {
	f := a.fontFactor()
	if f <= 0 {
		return size
	}
	return size * float32(math.Sqrt(float64(f)))
}
