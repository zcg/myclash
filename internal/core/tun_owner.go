package core

import "sync"

// Adapter ownership across core generations.
//
// A restart creates a second Embedded before the first has finished shutting down.
// Both use the same device name, so both derive the same adapter GUID, and the old
// instance's Stop would delete the adapter the new instance just created. The
// symptom is "内核启动成功，但 TUN 立刻失效" with nothing in the log, because the
// deletion is a plain success.
//
// The fix is a single owner token: a successfully started core claims it, and only
// the claim holder may remove the device. A newer Start takes the claim from the
// old instance, which then leaves the device alone - correctly, because that
// device now belongs to the new generation.

var (
	tunOwnerMu    sync.Mutex
	tunOwnerSeq   uint64
	tunOwnerToken uint64 // 0 = unowned
)

// acquireTunOwner makes the caller the sole owner of the TUN adapter.
func acquireTunOwner() uint64 {
	tunOwnerMu.Lock()
	defer tunOwnerMu.Unlock()
	tunOwnerSeq++
	tunOwnerToken = tunOwnerSeq
	return tunOwnerToken
}

// tunOwnerIsCurrent reports whether the token still holds the claim.
func tunOwnerIsCurrent(token uint64) bool {
	tunOwnerMu.Lock()
	defer tunOwnerMu.Unlock()
	return token != 0 && token == tunOwnerToken
}

// releaseTunOwner gives up the claim, so a later stop of this instance cannot
// remove a device that now belongs to someone else.
func releaseTunOwner(token uint64) {
	tunOwnerMu.Lock()
	defer tunOwnerMu.Unlock()
	if tunOwnerToken == token {
		tunOwnerToken = 0
	}
}
