package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"myclash/internal/platform"
	"myclash/internal/ui/acrylic"
)

// The diagnostics page lists every Wintun device on the machine and lets the user
// remove one they no longer want.
//
// This is deliberately the only place devices that are not ours can be deleted,
// and it is always a direct action on a specific device the user picked. The
// automatic paths (start, stop, quit) touch only the single name this app wrote
// into its config, so a leftover device from another client can never be removed
// by accident.
//
// All of it is plain Win32 through internal/platform: no PowerShell, no pnputil,
// no helper process, and no UAC prompt beyond the one the app already has.

// tunDevices caches the device list for the diagnostics panel. Enumeration is a
// few milliseconds, but the window redraws at frame rate.
type tunDeviceList struct {
	at         time.Time
	devices    []platform.TunDevice
	err        error
	refreshing bool
}

const tunDeviceListTTL = 1500 * time.Millisecond

// tunDevices returns the cached device list and refreshes it on a worker.
//
// Enumeration goes through SetupAPI. With another TUN client holding the
// Wintun driver that call can block for a long time, and this function is
// called from the page's view, i.e. the UI thread. It must never wait for the
// system: return what is cached (or nothing on the first frame) and let the
// refresh invalidate the window when it finishes.
func (a *App) tunDevices() ([]platform.TunDevice, error) {
	a.mu.Lock()
	cached := a.tunDevicesCache
	if cached != nil && (time.Since(cached.at) < tunDeviceListTTL || cached.refreshing) {
		a.mu.Unlock()
		return cached.devices, cached.err
	}
	if cached == nil {
		a.tunDevicesCache = &tunDeviceList{refreshing: true}
	} else {
		cached.refreshing = true
	}
	a.mu.Unlock()
	go a.refreshTunDevices()
	if cached != nil {
		return cached.devices, cached.err
	}
	return nil, nil
}

func (a *App) refreshTunDevices() {
	defer a.recoverBackground("refreshTunDevices")
	devices, err := platform.ListTunDevices()
	a.mu.Lock()
	a.tunDevicesCache = &tunDeviceList{at: time.Now(), devices: devices, err: err}
	a.mu.Unlock()
	a.invalidate()
}

// invalidateTunDevices forces the next read to hit the system.
func (a *App) invalidateTunDevices() {
	a.mu.Lock()
	a.tunDevicesCache = nil
	a.mu.Unlock()
}

// removeTunDevice deletes one device by instance ID, on a worker.
func (a *App) removeTunDevice(instanceID, name string) {
	go func() {
		defer a.recoverBackground("removeTunDevice")
		if err := platform.RemoveTunDeviceByID(instanceID); err != nil {
			a.setError(err)
			return
		}
		a.invalidateTunDevices()
		a.setStatus("已删除网卡：" + name)
	}()
}

// tunDeviceLabel renders one device for the list.
func tunDeviceLabel(d platform.TunDevice, ourName string) string {
	// "Problem" is not shown as a fault: a Wintun device node reports Unknown
	// whenever its driver is not loaded, which is the normal idle state. Calling
	// that "异常" made healthy leftover devices look broken.
	state := "空闲"
	if d.Bound {
		state = "使用中"
	}
	kind := ""
	if ourName != "" && strings.EqualFold(d.Name, ourName) {
		kind = " · 本应用"
	}
	short := d.GUID
	if len(short) > 9 {
		short = short[:9] + "…}"
	}
	return fmt.Sprintf("%s · %s%s · %s", d.Name, state, kind, short)
}

// tunDeviceSection renders the machine-wide Wintun device list.
//
// It exists because "TUN 创建失败" is not actionable on its own: the user needs to
// see which devices are registered, which one is in use, and which leftovers are
// safe to delete. Everything here is read through SetupAPI in-process.
func (a *App) tunDeviceSection(c *ui.Context, p acrylic.Palette) {
	devices, err := a.tunDevices()
	if err != nil {
		ui.Text(c, "无法枚举虚拟网卡："+err.Error()).FontSize(a.fs(11)).TextColor(p.Danger)
		return
	}
	if len(devices) == 0 {
		return
	}
	ui.Text(c, "系统中的 Wintun 虚拟网卡").FontSize(a.fs(11)).TextColor(p.InkSubtle)
	for _, d := range devices {
		device := d
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tunDeviceLabel(device, a.tunDevice)).FontSize(a.fs(11)).TextColor(p.InkMuted)
			if device.Bound {
				// In use: no delete button at all, rather than a disabled one the
				// user keeps clicking.
				return
			}
			if acrylic.Button(c, p, "删除", false).Clicked() {
				a.removeTunDevice(device.InstanceID, device.Name)
			}
		})
	}
	ui.Text(c, "「空闲」表示没有程序在用，可以删除；「使用中」是被某个程序占用的网卡，不会被删除。关闭 TUN 或退出时只会清理本应用自己创建的网卡。").FontSize(a.fs(11)).TextColor(p.InkSubtle)
}
