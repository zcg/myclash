package app

import (
	"sync/atomic"
	"time"
)

// processMemory is a syscall pair (psapi on Windows). The status bar renders
// every frame, so calling it per frame adds two system calls to every repaint for
// a number a user cannot read that fast. One-second granularity is enough.
type memorySnapshot struct {
	at         int64 // unix nanos
	workingSet uint64
	private    uint64
	ok         bool
}

var memoryCache atomic.Pointer[memorySnapshot]

func cachedProcessMemory() (workingSet, private uint64, ok bool) {
	if v := memoryCache.Load(); v != nil && time.Since(time.Unix(0, v.at)) < time.Second {
		return v.workingSet, v.private, v.ok
	}
	ws, priv, ok := processMemory()
	memoryCache.Store(&memorySnapshot{at: time.Now().UnixNano(), workingSet: ws, private: priv, ok: ok})
	return ws, priv, ok
}
