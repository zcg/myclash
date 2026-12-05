package app

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// processMemory reads this process's resident and private memory from the OS,
// in bytes.
//
// The status bar used to show only mihomo's own in-use counter from
// /memory, which is the Go heap the core sees — not what Task Manager reports
// for the whole process. Users compare the two numbers and conclude the app is
// lying or hiding memory. Reading the process itself makes both agree.
func processMemory() (workingSet, private uint64, ok bool) {
	data, err := os.ReadFile("/proc/self/statm")
	if err == nil {
		// Linux: fields are in pages.
		fields := strings.Fields(string(data))
		if len(fields) >= 2 {
			page := uint64(os.Getpagesize())
			resident, err1 := strconv.ParseUint(fields[1], 10, 64)
			if err1 == nil {
				return resident * page, resident * page, true
			}
		}
	}
	return processMemoryPlatform()
}

// formatMemory renders both numbers so the user can see the same value Task
// Manager shows next to the core's own accounting.
func formatMemory(heap uint64) string {
	ws, priv, ok := cachedProcessMemory()
	if !ok {
		if heap == 0 {
			return ""
		}
		return fmt.Sprintf("%.1f MB", float64(heap)/(1024*1024))
	}
	// Working set is what Task Manager's "内存" column shows; private is what it
	// counts against the process when memory is tight.
	return fmt.Sprintf("%.0f MB（私有 %.0f MB）", float64(ws)/(1024*1024), float64(priv)/(1024*1024))
}
