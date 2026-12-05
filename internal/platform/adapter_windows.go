//go:build windows

package platform

import (
	"os/exec"
	"strings"
	"syscall"
)

// AdapterGUIDMap returns network adapter name → interface GUID as Windows
// reports it.
//
// It exists so the TUN adapter can be found by the GUID that sing-tun derives
// from its name (md5("wintun"+name)), instead of by display name: Windows may
// rename the adapter, and a name alone can collide with another client's
// adapter. The GUID is the identity Wintun itself uses when creating it.
func AdapterGUIDMap() map[string]string {
	list, err := adapterGUIDList()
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
	list, err := adapterGUIDList()
	if err != nil {
		return false
	}
	for _, a := range list {
		if strings.EqualFold(a.GUID, guid) {
			return true
		}
	}
	return false
}

func runHidden(name string, args ...string) (string, error) {
	if isQuiet() {
		return "", nil
	}
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	return string(out), err
}
