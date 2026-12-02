//go:build !windows && !darwin && !linux

package platform

import "os"

func ForceQuit() { os.Exit(0) }
