package app

import (
	"myclash/internal/core"
)

// The connections page rebuilds its view on every frame (120ms while visible,
// 3s elsewhere). Filtering and sorting 800 connections per frame measured ~700µs
// and 8000 allocations, which shows up as GC sawtooth and scroll jank. The input
// only changes when the connection stream publishes, so the result is cached on
// a cheap version key instead.
type connListView struct {
	version  int
	inputLen int
	search   string
	sortIdx  int
	rows     []core.Connection
	// rates change continuously while the rate sort is selected; the cache is
	// bypassed for it.
}

// connListVersion changes whenever the connection snapshot is replaced. It is
// bumped by the stream callback, so a cache hit really means "same input".
func (a *App) bumpConnListVersion() {
	a.connListView.version++
}

func (a *App) cachedConnections(in []core.Connection) []core.Connection {
	a.mu.Lock()
	v := a.connListView
	version := a.connListView.version
	paused := a.connPaused
	frozenVersion := a.connFrozenVersion
	search := a.connSearch
	sortIdx := a.connSortIdx
	a.mu.Unlock()

	if sortIdx == 3 {
		// Rate order depends on live byte counters, not on the connection list.
		rows := filterConnections(in, search)
		sortConnections(a, rows, sortIdx)
		return rows
	}
	key := version
	if paused {
		key = frozenVersion
	}
	// A different input slice with an unchanged version (a caller passing fewer
	// rows, a fresh snapshot) must not be served a stale result. Comparing len
	// is enough here: the version is the identity of a published snapshot.
	if v.rows != nil && v.inputLen != len(in) {
		v.rows = nil
	}
	if v.rows != nil && v.version == key && v.inputLen == len(in) && v.search == search && v.sortIdx == sortIdx {
		return v.rows
	}
	rows := filterConnections(in, search)
	sortConnections(a, rows, sortIdx)
	a.mu.Lock()
	a.connListView = connListView{version: key, inputLen: len(in), search: search, sortIdx: sortIdx, rows: rows}
	a.mu.Unlock()
	return rows
}

// invalidateConnCache drops the cached view; used when a setting that affects
// the list (process column, search) changes outside the version bump.
func (a *App) invalidateConnCache() {
	a.mu.Lock()
	a.connListView.rows = nil
	a.mu.Unlock()
}
