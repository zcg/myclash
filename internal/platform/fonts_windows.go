//go:build windows

package platform

import (
	"sort"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	fontOnce  sync.Once
	fontCache []string
)

// InstalledFonts lists the font family names installed on this machine.
//
// It reads the registry's font list plus the per-user fonts key, which is what
// Windows itself uses; it does not enumerate every face, so a family appears
// once. Failures return an empty list rather than an error: the caller treats
// "unknown" the same as "not verifiable".
func InstalledFonts() []string {
	fontOnce.Do(func() {
		seen := make(map[string]struct{})
		for _, root := range []struct {
			key  registry.Key
			path string
		}{
			{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Fonts`},
			{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Fonts`},
		} {
			k, err := registry.OpenKey(root.key, root.path, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			names, err := k.ReadValueNames(0)
			if err == nil {
				for _, n := range names {
					// Values look like "Microsoft YaHei & Microsoft YaHei UI (TrueType)".
					family := fontFamilyFromValueName(n)
					if family == "" {
						continue
					}
					seen[family] = struct{}{}
				}
			}
			k.Close()
		}
		fontCache = make([]string, 0, len(seen))
		for name := range seen {
			fontCache = append(fontCache, name)
		}
		sort.Strings(fontCache)
	})
	return fontCache
}

// fontFamilyFromValueName turns a Fonts registry value name into a family name.
//
// The key lists every installed face, so raw names carry script variants and
// style suffixes: "Arial Baltic,186", "Arabic Transparent Bold,0",
// "Microsoft YaHei UI (TrueType)". A font picker must offer families, not faces.
func fontFamilyFromValueName(v string) string {
	if v == "" {
		return ""
	}
	for _, suffix := range []string{" (TrueType)", " (OpenType)", " (All res)", " (PostScript)"} {
		v = strings.TrimSuffix(v, suffix)
	}
	// "A & B" lists two families sharing one file; the first is the family.
	if i := strings.Index(v, " & "); i > 0 {
		v = v[:i]
	}
	// A trailing ",<number>" is a code page marker, not part of the family.
	if i := strings.LastIndex(v, ","); i > 0 {
		if _, err := strconv.Atoi(strings.TrimSpace(v[i+1:])); err == nil {
			v = v[:i]
		}
	}
	// Style words are listed as separate faces; the picker offers the family.
	for _, style := range []string{
		" ExtraLight", " ExtraBold", " ExtraBlack", " SemiBold", " SemiLight",
		" DemiBold", " UltraLight", " UltraBold", " Black", " Heavy",
		" Bold Italic", " Bold", " Italic", " Light", " Medium", " Regular",
		" Oblique", " Thin", " Book", " Retina",
	} {
		v = strings.TrimSuffix(v, style)
	}
	if i := strings.LastIndex(v, ","); i > 0 {
		if _, err := strconv.Atoi(strings.TrimSpace(v[i+1:])); err == nil {
			v = v[:i]
		}
	}
	v = strings.TrimSpace(v)
	if v == "" || strings.HasPrefix(v, "@") {
		return ""
	}
	// Bitmap fonts list their pixel sizes in the name ("MS Sans Serif
	// 8,10,12,14"); they cannot be used as a UI font and only add noise.
	if strings.ContainsAny(v, ",") || strings.Contains(v, " (") {
		return ""
	}
	return v
}

var _ = windows.GetCurrentProcessToken
