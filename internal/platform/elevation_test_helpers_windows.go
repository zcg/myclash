//go:build windows

package platform

import "golang.org/x/sys/windows"

func windowsCurrentToken() windows.Token { return windows.GetCurrentProcessToken() }
