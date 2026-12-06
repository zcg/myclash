package core

import "testing"

// A restart creates a new Embedded before the old one has finished stopping.
// Both use the same device name and therefore the same adapter GUID. Without an
// owner token the old instance's Stop deletes the adapter the new one just made:
// "内核启动成功，但 TUN 立刻失效", with nothing in the log because the deletion
// itself succeeds.
func TestTunOwnerPreventsStaleRemoval(t *testing.T) {
	old := acquireTunOwner()
	if !tunOwnerIsCurrent(old) {
		t.Fatal("a fresh claim must be current")
	}

	newer := acquireTunOwner()
	if tunOwnerIsCurrent(old) {
		t.Fatal("a newer claim must supersede the old one")
	}
	if !tunOwnerIsCurrent(newer) {
		t.Fatal("the newer claim must be current")
	}

	// The stale instance stops: it must not consider itself the owner.
	if tunOwnerIsCurrent(old) {
		t.Fatal("stale instance still believed it owned the adapter")
	}

	// The current owner releases and nobody owns it any more.
	releaseTunOwner(newer)
	if tunOwnerIsCurrent(newer) {
		t.Fatal("released claim still current")
	}
	// Releasing a stale token must not clear a newer claim.
	a := acquireTunOwner()
	b := acquireTunOwner()
	releaseTunOwner(a)
	if !tunOwnerIsCurrent(b) {
		t.Fatal("releasing a stale token cleared the current claim")
	}
	releaseTunOwner(b)
}
