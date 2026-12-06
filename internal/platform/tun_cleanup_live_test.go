//go:build windows && tunlive

package platform

import "testing"

// Live check: every Wintun device on this machine is enumerated and the idle ones
// can be removed by instance ID. Guarded by the `tunlive` build tag because it
// changes system state; run with:
//
//	go test -tags tunlive ./internal/platform -run TestLiveCleanupIdleDevices -v
func TestLiveCleanupIdleDevices(t *testing.T) {
	devices, err := enumerateWintunDevices()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("found %d Wintun devices", len(devices))
	for _, d := range devices {
		t.Logf("  %s %s bound=%v", d.Name, d.InstanceID, d.active())
		if d.active() {
			continue
		}
		if err := removeWintunDevice(d.InstanceID); err != nil {
			t.Errorf("remove %s: %v", d.InstanceID, err)
		}
	}
	refreshWintunDevices()
	after, _ := enumerateWintunDevices()
	if len(after) != 0 {
		t.Errorf("%d devices remain", len(after))
	}
}
