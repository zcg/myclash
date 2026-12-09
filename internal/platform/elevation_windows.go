//go:build windows

package platform

import (
	"os"
	"sync"

	"golang.org/x/sys/windows"
)

// Elevation state.
//
// "Is this process an administrator?" has three answers that matter to this app,
// and the UI must not collapse them into two:
//
//   - elevated: the token is elevated (UAC consent given). TUN can work.
//   - admin-not-elevated: the user IS in the Administrators group, but the process
//     runs with the filtered token (launched without "Run as administrator").
//     TUN cannot work, and telling the user "普通用户" is wrong and misleading.
//   - standard: the user is not an administrator at all.
//
// GetCurrentProcessToken().IsElevated() alone cannot tell the middle case from the
// last one, which is why the UI could claim "未授权（普通用户）" on a machine whose
// user is a local administrator.

// ElevationKind classifies the current process.
type ElevationKind int

const (
	// ElevationStandard: not in the Administrators group.
	ElevationStandard ElevationKind = iota
	// ElevationAdminNotElevated: administrator account, filtered token (no UAC consent).
	ElevationAdminNotElevated
	// ElevationElevated: the token is elevated; TUN can create adapters.
	ElevationElevated
)

func (k ElevationKind) String() string {
	switch k {
	case ElevationElevated:
		return "elevated"
	case ElevationAdminNotElevated:
		return "admin-not-elevated"
	}
	return "standard"
}

var (
	elevationOnce sync.Once
	elevationKind ElevationKind
)

// CurrentElevation classifies the current process once and caches the result.
func CurrentElevation() ElevationKind {
	elevationOnce.Do(func() {
		elevationKind = detectElevation()
	})
	return elevationKind
}

// IsElevated reports whether this process holds the administrator token.
func IsElevated() bool { return CurrentElevation() == ElevationElevated }

func detectElevation() ElevationKind {
	token := windows.GetCurrentProcessToken()

	// 1. TokenElevation: is the token actually elevated? This is the only check
	//    that decides whether WintunCreateAdapter will succeed.
	elevated, err := tokenElevation(token)
	if err == nil && elevated {
		return ElevationElevated
	}

	// 2. TokenMembership for the built-in Administrators group. A filtered token
	//    still reports group membership, so this separates "administrator who did
	//    not consent to UAC" from "not an administrator".
	if member, err := tokenInAdministrators(token); err == nil && member {
		return ElevationAdminNotElevated
	}
	return ElevationStandard
}

// tokenElevation reads TokenElevation.
//
// x/sys/windows exposes Token.IsElevated(), which performs exactly this query and
// also covers Windows versions where the token layout differs.
func tokenElevation(token windows.Token) (bool, error) {
	return token.IsElevated(), nil
}

// tokenInAdministrators reports whether the token is a member of BUILTIN\Administrators.
//
// Token.IsMember is not enough: with a UAC-filtered token the Administrators group
// is present but marked SE_GROUP_USE_FOR_DENY_ONLY, and IsMember reports false.
// That made a local administrator look like a standard user. Walking the group
// list and ignoring the deny-only attribute answers the real question: is the user
// an administrator (whether or not this process is elevated)?
func tokenInAdministrators(token windows.Token) (bool, error) {
	adminSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return false, err
	}
	groups, err := token.GetTokenGroups()
	if err != nil {
		return false, err
	}
	for _, g := range groups.AllGroups() {
		if g.Sid.Equals(adminSID) {
			// SE_GROUP_USE_FOR_DENY_ONLY means the group is present but disabled
			// for access checks, which is exactly the filtered-token case.
			return true, nil
		}
	}
	return false, nil
}

// ForceQuit terminates this process immediately. It is the bounded last resort
// when a graceful quit cannot finish (a wedged native loop, a stuck UI thread).
//
// ExitProcess is used rather than TerminateProcess(CurrentProcess()): the
// latter can fail on the calling thread and return an error nobody checks,
// which is precisely how a "quit" leaves a process in Task Manager. ExitProcess
// does not return; os.Exit is a second net for the (impossible) case it does.
func ForceQuit() {
	// TerminateProcess first, not ExitProcess. ExitProcess runs every DLL's
	// DllMain on the way out; a wedged hook (Wintun, the tray shell, an AV
	// driver) leaves the process alive with one thread and no window, which is
	// exactly the "任务管理器里还有僵尸进程" state. TerminateProcess does not run
	// DLL detach and cannot be blocked by one.
	_ = windows.TerminateProcess(windows.CurrentProcess(), 0)
	// Only reached if TerminateProcess itself failed.
	os.Exit(0)
}
