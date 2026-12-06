//go:build !windows

package platform

// WintunDriverState is a no-op outside Windows.
func WintunDriverState() (loaded bool, err error) { return false, nil }

// TunDeviceReport is empty outside Windows.
func TunDeviceReport(...string) string { return "" }

// TunDevice describes one TUN device for diagnostics; unused outside Windows.
type TunDevice struct {
	Name       string
	InstanceID string
	GUID       string
	Bound      bool
	Problem    bool
}

// ListTunDevices returns nothing outside Windows.
func ListTunDevices() ([]TunDevice, error) { return nil, nil }

// RemoveTunDeviceByID is a no-op outside Windows.
func RemoveTunDeviceByID(string) error { return nil }
