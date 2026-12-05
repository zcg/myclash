package app

import (
	"testing"

	"myclash/internal/core"
)

// filterConnections must return a slice the caller owns. The empty-query path
// used to return the input, and sortConnections sorted it in place: every frame
// rewrote the snapshot slice that State.View() shares with the connection
// stream.
func TestFilterConnectionsDoesNotAliasInput(t *testing.T) {
	in := []core.Connection{{ID: "b"}, {ID: "a"}}
	got := filterConnections(in, "")
	if len(got) != len(in) {
		t.Fatalf("len = %d, want %d", len(got), len(in))
	}
	got[0], got[1] = got[1], got[0]
	if in[0].ID != "b" {
		t.Fatal("filterConnections returned a slice aliasing its input")
	}
}
