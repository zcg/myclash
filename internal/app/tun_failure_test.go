package app

import (
	"strings"
	"testing"
)

func TestPermanentTUNFailuresDoNotRestart(t *testing.T) {
	for _, kind := range []tunFailureKind{
		tunFailureAddress, tunFailureConflict, tunFailureDenied, tunFailureMissing,
	} {
		if !tunFailureIsPermanent(kind) {
			t.Fatalf("%v must be treated as permanent", kind)
		}
	}
	for _, kind := range []tunFailureKind{tunFailureNone, tunFailureRemove, tunFailureOther} {
		if tunFailureIsPermanent(kind) {
			t.Fatalf("%v must not be treated as permanent", kind)
		}
	}
}

func TestClassifyTUNAddressConflictMentionsAnotherClient(t *testing.T) {
	kind, msg := classifyTUNFailure(
		"Start TUN listening error: configure tun interface: set ipv4 address: The object already exists.")
	if kind != tunFailureAddress {
		t.Fatalf("kind = %v, want tunFailureAddress", kind)
	}
	if !strings.Contains(msg, "另一个 TUN 客户端") {
		t.Fatalf("message does not point at the other TUN client: %q", msg)
	}
}
