//go:build !windows

package platform

// RemoveStaleTunAdapters is a no-op outside Windows: utun/tun devices are
// released when the process owning them exits.
func RemoveStaleTunAdapters(...string) error { return nil }

// RemoveTunAdapter is a no-op outside Windows for the same reason.
func RemoveTunAdapter(...string) error { return nil }

// HasTunAdapter reports whether a TUN device is present. The other platforms
// name the device directly, so the name check is enough.
func HasTunAdapter(...string) bool { return false }

// TunAdapterNames lists TUN device names for diagnostics.
func TunAdapterNames(...string) []string { return nil }

// SetTunDeviceGUID is a no-op: only Windows identifies Wintun devices by the
// GUID that sing-tun derives from the name.
func SetTunDeviceGUID(func(string) string) {}
