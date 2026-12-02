//go:build !windows

package platform

// InstalledFonts is Windows-specific; the other platforms let the UI toolkit
// resolve font families by name, so there is no list to verify against.
func InstalledFonts() []string { return nil }
