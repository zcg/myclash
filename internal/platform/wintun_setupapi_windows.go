//go:build windows

package platform

// Wintun device enumeration and removal through the Windows SetupAPI.
//
// Why not a helper process: the previous implementation ran
// `Get-PnpDevice | ...` through PowerShell and removed devices with pnputil.
// Each call took seconds, held the UI thread while it ran, popped antivirus
// prompts and failed outright where PowerShell modules are restricted. SetupAPI
// exposes the same information and the same removal as plain Win32 calls.

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	setupapi = windows.NewLazySystemDLL("setupapi.dll")
	cfgapi   = windows.NewLazySystemDLL("cfgmgr32.dll")

	procSetupDiGetClassDevs              = setupapi.NewProc("SetupDiGetClassDevsW")
	procSetupDiEnumDeviceInfo            = setupapi.NewProc("SetupDiEnumDeviceInfo")
	procSetupDiGetDeviceRegistryProperty = setupapi.NewProc("SetupDiGetDeviceRegistryPropertyW")
	procSetupDiSetClassInstallParams     = setupapi.NewProc("SetupDiSetClassInstallParamsW")
	procSetupDiCallClassInstaller        = setupapi.NewProc("SetupDiCallClassInstaller")
	procSetupDiDestroyDeviceInfoList     = setupapi.NewProc("SetupDiDestroyDeviceInfoList")
	procCMGetDeviceStatus                = cfgapi.NewProc("CM_Get_DevNode_Status")
	procCMGetDeviceID                    = cfgapi.NewProc("CM_Get_Device_IDW")
)

// GUID_DEVCLASS_NET: {4d36e972-e325-11ce-bfc1-08002be10318}
var guidDevClassNet = windows.GUID{
	Data1: 0x4d36e972, Data2: 0xe325, Data3: 0x11ce,
	Data4: [8]byte{0xbf, 0xc1, 0x08, 0x00, 0x2b, 0xe1, 0x03, 0x18},
}

const (
	digcfPresent       = 0x00000002
	digcfAllClasses    = 0x00000004
	spdrpDeviceDesc    = 0x00000000
	spdrpFriendlyName  = 0x0000000C
	dnHasProblem       = 0x00000400
	spdidRemove        = 0x00000005 // DIF_REMOVE
	crSuccess          = 0x00000000
	setupDiNoMoreItems = 259
	maxDeviceIDLength  = 512
	invalidHandleValue = ^uintptr(0)
	spRemovalScopeAll  = 0x00000001
)

// spDevinfoData mirrors SP_DEVINFO_DATA.
type spDevinfoData struct {
	cbSize    uint32
	ClassGuid windows.GUID
	DevInst   uint32
	Reserved  uintptr
}

// spClassInstallHeader mirrors SP_CLASSINSTALL_HEADER.
type spClassInstallHeader struct {
	cbSize          uint32
	InstallFunction uint32
}

// spRemoveDeviceParams mirrors SP_REMOVEDEVICE_PARAMS. The class install header
// must be first: SetupDiSetClassInstallParams casts the buffer to that type.
type spRemoveDeviceParams struct {
	ClassInstallHeader spClassInstallHeader
	Scope              uint32
	HwProfile          uint32
}

// enumerateWintunDevices lists NET class devices whose instance ID belongs to
// Wintun. It changes nothing.
//
// DIGCF_PRESENT is deliberately NOT used: a Wintun device whose driver is not
// loaded reports as "Unknown" in Device Manager and is excluded by that flag, so
// the app would see zero devices on exactly the machines that have leftovers.
func enumerateWintunDevices() ([]wintunDevice, error) {
	h, err := openNetClassDevices()
	if err != nil {
		return nil, err
	}
	defer procSetupDiDestroyDeviceInfoList.Call(h)

	adapters, _ := adapterGUIDList()
	byName := make(map[string]uint64, len(adapters))
	for _, a := range adapters {
		byName[strings.ToLower(a.Name)] = a.LUID
	}

	var devices []wintunDevice
	for index := uint32(0); ; index++ {
		var info spDevinfoData
		info.cbSize = uint32(unsafe.Sizeof(info))
		r, _, e := procSetupDiEnumDeviceInfo.Call(h, uintptr(index), uintptr(unsafe.Pointer(&info)))
		if r == 0 {
			// ERROR_NO_MORE_ITEMS ends the enumeration; anything else is an
			// error worth reporting.
			if errno, ok := e.(windows.Errno); ok && uint32(errno) == setupDiNoMoreItems {
				break
			}
			return devices, nil
		}
		instanceID := deviceInstanceID(info.DevInst)
		if !isWintunInstance(instanceID) {
			continue
		}
		name := devicePropertyString(h, &info, spdrpFriendlyName)
		if name == "" {
			name = devicePropertyString(h, &info, spdrpDeviceDesc)
		}
		devices = append(devices, wintunDevice{
			InstanceID: instanceID,
			Name:       name,
			Problem:    deviceHasProblem(info.DevInst),
			LUID:       byName[strings.ToLower(name)],
		})
	}
	return devices, nil
}

// openNetClassDevices opens the device information set for the NET class.
func openNetClassDevices() (uintptr, error) {
	h, _, err := procSetupDiGetClassDevs.Call(
		uintptr(unsafe.Pointer(&guidDevClassNet)),
		0, // enumerator
		0, // hwndParent
		digcfAllClasses,
	)
	if h == invalidHandleValue || h == 0 {
		return 0, fmt.Errorf("SetupDiGetClassDevsW: %w", err)
	}
	return h, nil
}

// deviceInstanceID reads the PnP instance ID for a device node.
//
// SetupDiGetDeviceRegistryProperty has no "instance ID" property; the ID comes
// from CfgMgr via CM_Get_Device_ID. Reading property 0x16 (SPDRP_INSTANCE_ID)
// returns nothing, which silently produced an empty device list.
func deviceInstanceID(devInst uint32) string {
	var buf [maxDeviceIDLength]uint16
	r, _, _ := procCMGetDeviceID.Call(
		uintptr(devInst),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		0,
	)
	if r != crSuccess {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}

// devicePropertyString reads a REG_SZ device property.
func devicePropertyString(h uintptr, info *spDevinfoData, property uint32) string {
	var buf [maxDeviceIDLength]uint16
	var regType, needed uint32
	r, _, _ := procSetupDiGetDeviceRegistryProperty.Call(
		h,
		uintptr(unsafe.Pointer(info)),
		uintptr(property),
		uintptr(unsafe.Pointer(&regType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Sizeof(buf)),
		uintptr(unsafe.Pointer(&needed)),
	)
	if r == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}

// deviceHasProblem reports whether the device node has a problem code.
func deviceHasProblem(devInst uint32) bool {
	var status, problem uint32
	r, _, _ := procCMGetDeviceStatus.Call(
		uintptr(unsafe.Pointer(&status)),
		uintptr(unsafe.Pointer(&problem)),
		uintptr(devInst),
		0,
	)
	if r != crSuccess {
		return true // cannot tell: treat as broken rather than claim it is fine
	}
	return status&dnHasProblem != 0 || problem != 0
}

// removeWintunDevice removes ONE device through DIF_REMOVE.
//
// The class install parameters are mandatory: without SetupDiSetClassInstallParams
// the class installer sees a zeroed SP_REMOVEDEVICE_PARAMS and the call fails.
func removeWintunDevice(instanceID string) error {
	h, err := openNetClassDevices()
	if err != nil {
		return err
	}
	defer procSetupDiDestroyDeviceInfoList.Call(h)

	for index := uint32(0); ; index++ {
		var info spDevinfoData
		info.cbSize = uint32(unsafe.Sizeof(info))
		r, _, e := procSetupDiEnumDeviceInfo.Call(h, uintptr(index), uintptr(unsafe.Pointer(&info)))
		if r == 0 {
			if errno, ok := e.(windows.Errno); ok && uint32(errno) == setupDiNoMoreItems {
				break
			}
			break
		}
		if !strings.EqualFold(deviceInstanceID(info.DevInst), instanceID) {
			continue
		}
		params := spRemoveDeviceParams{
			ClassInstallHeader: spClassInstallHeader{
				cbSize:          uint32(unsafe.Sizeof(spClassInstallHeader{})),
				InstallFunction: spdidRemove,
			},
			Scope: spRemovalScopeAll,
		}
		if r, _, err := procSetupDiSetClassInstallParams.Call(
			h,
			uintptr(unsafe.Pointer(&info)),
			uintptr(unsafe.Pointer(&params)),
			unsafe.Sizeof(params),
		); r == 0 {
			return fmt.Errorf("设置卸载参数失败 %s: %w", instanceID, err)
		}
		if r, _, err := procSetupDiCallClassInstaller.Call(
			spdidRemove,
			h,
			uintptr(unsafe.Pointer(&info)),
		); r == 0 {
			return fmt.Errorf("卸载 %s 失败: %w", instanceID, err)
		}
		return nil
	}
	return fmt.Errorf("设备 %s 未找到", instanceID)
}

// wintunInstanceIDs lists the instance IDs of Wintun devices, for diagnostics.
func wintunInstanceIDs() ([]string, error) {
	devices, err := enumerateWintunDevices()
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(devices))
	for _, d := range devices {
		ids = append(ids, d.InstanceID)
	}
	return ids, nil
}
