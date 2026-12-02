//go:build !windows

package platform

// AdapterGUIDMap is Windows-specific: macOS gives utunN by the kernel and Linux
// names the device directly, so the name is already the identity there.
func AdapterGUIDMap() map[string]string { return nil }
