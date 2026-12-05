package app

import (
	"testing"

	"myclash/internal/core"
)

// The connections page is rebuilt every frame. The cached view must return the
// same result while the input is unchanged, and recompute when it changes.
func TestCachedConnectionsReusesResult(t *testing.T) {
	a := newTestApp(t)
	in := []core.Connection{
		{ID: "1", Metadata: core.ConnectionMeta{Host: "a.example"}},
		{ID: "2", Metadata: core.ConnectionMeta{Host: "b.example"}},
	}
	a.bumpConnListVersion()
	first := a.cachedConnections(in)
	if len(first) != 2 {
		t.Fatalf("got %d rows", len(first))
	}
	second := a.cachedConnections(in)
	if len(second) != 2 {
		t.Fatalf("cache returned %d rows", len(second))
	}
	// Same backing array: the result was reused rather than recomputed.
	if &first[0] != &second[0] {
		t.Fatal("cache recomputed an unchanged list")
	}

	// A new snapshot must invalidate it.
	a.bumpConnListVersion()
	third := a.cachedConnections(in[:1])
	if len(third) != 1 {
		t.Fatalf("after invalidation got %d rows, want 1", len(third))
	}
}

// A search change must be reflected even without a version bump.
func TestCachedConnectionsHonoursSearch(t *testing.T) {
	a := newTestApp(t)
	in := []core.Connection{
		{ID: "1", Metadata: core.ConnectionMeta{Host: "alpha"}},
		{ID: "2", Metadata: core.ConnectionMeta{Host: "beta"}},
	}
	a.bumpConnListVersion()
	if got := a.cachedConnections(in); len(got) != 2 {
		t.Fatalf("unfiltered got %d", len(got))
	}
	a.mu.Lock()
	a.connSearch = "alpha"
	a.mu.Unlock()
	if got := a.cachedConnections(in); len(got) != 1 || got[0].ID != "1" {
		t.Fatalf("filtered got %v", got)
	}
}
