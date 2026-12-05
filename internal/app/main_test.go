package app_test

import (
	"os"
	"testing"

	"myclash/internal/platform"
)

// TestMain silences every side effect that makes a test run look like a real
// session: UAC prompts, message boxes, PowerShell/CheckNetIsolation spawns,
// Wintun enumeration and system-proxy writes.
//
// The app tests exercise real startup and quit paths. Before this they popped
// dialogs and triggered antivirus prompts on the developer's machine, which is
// not acceptable for a test suite. Behaviour under test is unaffected: the
// platform layer only reports "nothing found" / "nothing to do".
func TestMain(m *testing.M) {
	prev := platform.SetQuiet(true)
	code := m.Run()
	platform.SetQuiet(prev)
	os.Exit(code)
}
