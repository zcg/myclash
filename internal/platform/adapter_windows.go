//go:build windows

package platform

import (
	"crypto/md5"
	"fmt"
	"net"
	"sort"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// adapterGUID is one live network adapter.
type adapterGUID struct {
	Name    string
	GUID    string
	IfIndex uint32
	LUID    uint64
}

// adapterGUIDList enumerates the live adapters with GetAdaptersAddresses.
//
// The previous implementation spawned PowerShell Get-NetAdapter for this, which
// measured 3-12s per call and 75-143MB of working set per process. The TUN probe
// loop calls it repeatedly while an adapter is being created, so spawning a
// process per iteration was both the main startup stall and the memory spike the
// user noticed. The IP Helper API answers in milliseconds and needs no child
// process.
func adapterGUIDList() ([]adapterGUID, error) {
	return adapterGUIDListCached(false)
}

var (
	adapterMu     sync.Mutex
	adapterAt     time.Time
	adapterCached []adapterGUID
	adapterErr    error
)

const adapterTTL = 1500 * time.Millisecond

func adapterGUIDListCached(fresh bool) ([]adapterGUID, error) {
	adapterMu.Lock()
	if !fresh && adapterCached != nil && time.Since(adapterAt) < adapterTTL {
		list, err := adapterCached, adapterErr
		adapterMu.Unlock()
		return list, err
	}
	adapterMu.Unlock()

	list, err := enumerateAdapters()
	adapterMu.Lock()
	adapterCached, adapterAt, adapterErr = list, time.Now(), err
	adapterMu.Unlock()
	return list, err
}

// resetAdapterGUIDCache forces the next read to hit the system.
func resetAdapterGUIDCache() {
	adapterMu.Lock()
	adapterCached = nil
	adapterAt = time.Time{}
	adapterErr = nil
	adapterMu.Unlock()
}

func enumerateAdapters() ([]adapterGUID, error) {
	var buf []byte
	l := uint32(15000)
	for attempt := 0; attempt < 3; attempt++ {
		buf = make([]byte, l)
		err := windows.GetAdaptersAddresses(syscall.AF_UNSPEC, windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &l)
		if err == nil {
			break
		}
		if err != syscall.ERROR_BUFFER_OVERFLOW {
			return nil, fmt.Errorf("GetAdaptersAddresses: %w", err)
		}
		if attempt == 2 {
			return nil, fmt.Errorf("GetAdaptersAddresses: buffer still too small")
		}
	}
	var out []adapterGUID
	for aa := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); aa != nil; aa = aa.Next {
		name := windows.UTF16PtrToString(aa.FriendlyName)
		index := aa.IfIndex
		if index == 0 {
			index = aa.Ipv6IfIndex
		}
		// The adapter name (AdapterName) is the GUID in the form
		// \DEVICE\TCPIP_{...}; the last component is what Wintun uses.
		guid := guidFromAdapterName(aa.AdapterName)
		out = append(out, adapterGUID{
			Name:    name,
			GUID:    guid,
			IfIndex: index,
			LUID:    aa.Luid,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// guidFromAdapterName turns \DEVICE\TCPIP_{GUID} into {GUID}.
func guidFromAdapterName(p *byte) string {
	if p == nil {
		return ""
	}
	name := windows.BytePtrToString(p)
	return guidFromInstanceID(name)
}

// AdapterGUIDMap returns network adapter name → interface GUID.
func AdapterGUIDMap() map[string]string {
	list, err := adapterGUIDListCached(false)
	if err != nil {
		return nil
	}
	m := make(map[string]string, len(list))
	for _, a := range list {
		m[a.Name] = a.GUID
	}
	return m
}

// AdapterGUIDExists reports whether a network adapter with this GUID currently
// exists. It reads the live list, bypassing the cache, so a stale device cannot
// be mistaken for a running adapter.
func AdapterGUIDExists(guid string) bool {
	if guid == "" {
		return false
	}
	list, err := adapterGUIDListCached(true)
	if err != nil {
		return false
	}
	for _, a := range list {
		if equalFoldASCII(a.GUID, guid) {
			return true
		}
	}
	return false
}

// InterfaceLUID returns the LUID of the adapter with this GUID, which is what
// the IP Helper API uses to identify an interface in route and DNS changes.
func InterfaceLUID(guid string) (uint64, bool) {
	list, err := adapterGUIDListCached(false)
	if err != nil {
		return 0, false
	}
	for _, a := range list {
		if equalFoldASCII(a.GUID, guid) {
			return a.LUID, true
		}
	}
	return 0, false
}

// wintunGUID is exported for tests: the GUID sing-tun derives from a device name.
func wintunGUID(name string) string {
	sum := md5.Sum([]byte("wintun" + name))
	return fmt.Sprintf("{%08X-%04X-%04X-%02X%02X-%02X%02X%02X%02X%02X%02X}",
		uint32(sum[0])|uint32(sum[1])<<8|uint32(sum[2])<<16|uint32(sum[3])<<24,
		uint32(sum[4])|uint32(sum[5])<<8,
		uint32(sum[6])|uint32(sum[7])<<8,
		sum[8], sum[9], sum[10], sum[11], sum[12], sum[13], sum[14], sum[15])
}

// interfaceNameForGUID maps a GUID back to the live adapter name, for logs and
// for net.InterfaceByName lookups.
func interfaceNameForGUID(guid string) (string, bool) {
	list, err := adapterGUIDListCached(false)
	if err != nil {
		return "", false
	}
	for _, a := range list {
		if equalFoldASCII(a.GUID, guid) {
			return a.Name, true
		}
	}
	return "", false
}

// interfaceByIndex is a small helper for callers that only have an IfIndex.
func interfaceByIndex(index uint32) (*net.Interface, error) {
	return net.InterfaceByIndex(int(index))
}

// equalFoldASCII compares two ASCII strings case-insensitively.
func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'a' <= x && x <= 'z' {
			x -= 'a' - 'A'
		}
		if 'a' <= y && y <= 'z' {
			y -= 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
