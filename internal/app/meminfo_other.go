//go:build !windows

package app

// processMemoryPlatform is only needed on Windows; /proc/self/statm covers
// Linux and the other platforms fall back to the core's own counter.
func processMemoryPlatform() (workingSet, private uint64, ok bool) { return 0, 0, false }
