//go:build !windows

package platform

// MessageBox / InfoBox are the pre-event-loop dialogs used on the Windows
// startup path. The other platforms always have a window by the time they
// matter, so these are silent no-ops that report "no" (do not continue).
func MessageBox(string, string) bool { return false }
func InfoBox(string, string)         {}
