//go:build !windows

package platform

import "errors"

// StartElevated is Windows-specific; the other platforms use pkexec/osascript.
func StartElevated(string, string, []string) error {
	return errors.New("platform: StartElevated unsupported")
}
