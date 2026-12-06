//go:build !windows

package platform

// WintunDriverState is a no-op outside Windows.
func WintunDriverState() (loaded bool, err error) { return false, nil }

// TunDeviceReport is empty outside Windows.
func TunDeviceReport(...string) string { return "" }
