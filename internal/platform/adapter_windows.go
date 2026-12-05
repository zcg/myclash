//go:build windows

package platform

import (
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// adapterGUIDCache keeps the last result briefly: the probe runs in a loop while
// a TUN adapter is being created, and spawning PowerShell every 400ms is both
// slow and noisy on the machine.
var (
	adapterGUIDMu     sync.Mutex
	adapterGUIDAt     time.Time
	adapterGUIDCached map[string]string
)

const adapterGUIDTTL = 1500 * time.Millisecond

// AdapterGUIDMap returns network adapter name → interface GUID as Windows
// reports it.
//
// It exists so the TUN adapter can be found by the GUID that sing-tun derives
// from its name (md5("wintun"+name)), instead of by display name: Windows may
// rename the adapter, and a name alone can collide with another client's
// adapter. The GUID is the identity Wintun itself uses when creating it.
func AdapterGUIDMap() map[string]string {
	adapterGUIDMu.Lock()
	if adapterGUIDCached != nil && time.Since(adapterGUIDAt) < adapterGUIDTTL {
		cached := adapterGUIDCached
		adapterGUIDMu.Unlock()
		return cached
	}
	adapterGUIDMu.Unlock()

	out, err := runHidden("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden",
		"-Command", `Get-NetAdapter | ForEach-Object { $_.Name + "|" + $_.InterfaceGuid }`)
	if err != nil {
		return nil
	}
	m := make(map[string]string)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 2)
		if len(parts) != 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		guid := strings.TrimSpace(parts[1])
		if name != "" && guid != "" {
			m[name] = guid
		}
	}
	adapterGUIDMu.Lock()
	adapterGUIDCached = m
	adapterGUIDAt = time.Now()
	adapterGUIDMu.Unlock()
	return m
}

// AdapterGUIDExists reports whether a network adapter with this GUID currently
// exists. It reads the live list, bypassing the cache, so a stale device cannot
// be mistaken for a running adapter.
func AdapterGUIDExists(guid string) bool {
	if guid == "" {
		return false
	}
	out, err := runHidden("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden",
		"-Command", `Get-NetAdapter | ForEach-Object { $_.InterfaceGuid }`)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.EqualFold(strings.TrimSpace(line), guid) {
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
