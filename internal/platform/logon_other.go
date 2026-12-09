//go:build !windows

package platform

import "errors"

// SetLogonTask is Windows-specific: other platforms use the desktop's own
// login item service through mygo.App.SetOpenAtLogin.
func SetLogonTask(bool, string) error { return errors.New("platform: logon task is Windows only") }

// LogonTaskEnabled is always false outside Windows.
func LogonTaskEnabled() bool { return false }
