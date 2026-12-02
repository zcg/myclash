//go:build !windows && !darwin && !linux

package platform

import "os"

func IsProcessAlive(int) bool            { return false }
func IsProcessOfThisExecutable(int) bool { return false }
func ForceKillPID(int)                   {}
func ForceQuit()                         { os.Exit(0) }
