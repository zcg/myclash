//go:build windows

package platform

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// wintunDriverRunning queries the Wintun kernel service with the SCM API, not
// with "sc query": no child process, no console, no antivirus prompt.
func wintunDriverRunning() (bool, error) {
	mgr, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, err
	}
	defer windows.CloseServiceHandle(mgr)

	name, err := windows.UTF16PtrFromString("wintun")
	if err != nil {
		return false, err
	}
	svc, err := windows.OpenService(mgr, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		// ERROR_SERVICE_DOES_NOT_EXIST: the driver was never installed.
		if err == windows.ERROR_SERVICE_DOES_NOT_EXIST {
			return false, nil
		}
		return false, err
	}
	defer windows.CloseServiceHandle(svc)

	var status windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(svc, &status); err != nil {
		return false, err
	}
	return status.CurrentState == windows.SERVICE_RUNNING, nil
}

func timeNowUnixNano() int64 { return time.Now().UnixNano() }

// keep unsafe imported for the shared SetupAPI file's helper signatures.
var _ = unsafe.Pointer(nil)
