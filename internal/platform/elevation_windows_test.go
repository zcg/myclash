package platform

import "testing"

// An administrator who launched without UAC consent has a filtered token:
// Token.IsElevated() is false, and Token.IsMember(Administrators) is also false
// because the group is SE_GROUP_USE_FOR_DENY_ONLY. Reporting that user as
// "普通用户" hides the one action that fixes TUN, so the detection walks the token
// groups instead. This test pins the distinction the UI depends on.
func TestCurrentElevationIsOneOfThreeStates(t *testing.T) {
	kind := CurrentElevation()
	switch kind {
	case ElevationElevated, ElevationAdminNotElevated, ElevationStandard:
	default:
		t.Fatalf("unexpected elevation kind %d", kind)
	}
	// The cache must agree with a direct call.
	if IsElevated() != (kind == ElevationElevated) {
		t.Fatal("IsElevated disagrees with CurrentElevation")
	}
	t.Logf("elevation: %v", kind)

	// On a machine whose user is an administrator but the test runs unelevated,
	// the kind must be the middle state, not "standard".
	if kind == ElevationStandard {
		if member, err := tokenInAdministrators(windowsCurrentToken()); err == nil && member {
			t.Fatal("administrator group present but CurrentElevation reported standard")
		}
	}
}
