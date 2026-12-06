//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// os.MkdirAll(dir, 0o700) does not restrict access on Windows: the mode only maps
// to the read-only bit, and the new directory inherits the parent's ACL.
// %APPDATA% inherits an ACE for BUILTIN\Users, so instance.json (core REST
// secret), profiles.yaml (subscription tokens) and settings.yaml (the WebDAV
// password) were readable by every other local user.
//
// The DACL below grants SYSTEM and Administrators plus one explicit user SID.
// The user SID is the *process token's* user, resolved at call time, not the
// SDDL alias OW: OW means "the object's owner", and when the app runs elevated the
// owner of a newly created object is BUILTIN\Administrators. Using OW therefore
// left the normal user locked out of their own data directory (and out of logs/),
// which is what happened when the app was launched from an elevated shell.
const dataDirDACLTemplate = "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;%s)"

func hardenPath(path string) error {
	sid, err := currentUserSID()
	if err != nil {
		return err
	}
	sddl := fmt.Sprintf(dataDirDACLTemplate, sid)
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("security descriptor: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("security descriptor DACL: %w", err)
	}
	err = windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, // owner
		nil, // group
		dacl,
		nil, // sacl
	)
	if err == nil {
		return nil
	}
	// The DACL of a path this process may not even read cannot be replaced by a
	// normal user. A machine that ran an earlier build has exactly that state:
	// the directory is owned by Administrators and grants nothing to the user.
	// Taking ownership is permitted for the owner (Administrators) or with
	// SeTakeOwnership, so try it, then re-apply the DACL.
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION, currentUserSIDPointer(), nil, nil, nil); err != nil {
		return fmt.Errorf("set DACL: %w (take ownership: %v)", err, err)
	}
	if err := windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil,
	); err != nil {
		return fmt.Errorf("set DACL after taking ownership: %w", err)
	}
	return nil
}

// currentUserSIDPointer returns the token user SID as a *windows.SID.
func currentUserSIDPointer() *windows.SID {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return nil
	}
	return user.User.Sid
}

// currentUserSID returns the SID of the user this process runs as (the token
// user, which stays the same when the process is elevated).
func currentUserSID() (string, error) {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("token user: %w", err)
	}
	return user.User.Sid.String(), nil
}

// HardenDataDir restricts the app's data directory to the current user.
//
// It is best-effort: on a filesystem that does not support ACLs the call fails
// and the app keeps working, only with the previous (inherited) permissions.
// Callers log the error instead of failing startup.
func HardenDataDir(dir string) error {
	if err := hardenPath(dir); err != nil {
		return fmt.Errorf("secure data directory: %w", err)
	}
	return nil
}

// HardenFile restricts one file. Use it for files that exist outside the data
// directory or were created before the directory was hardened.
func HardenFile(path string) error {
	if err := hardenPath(path); err != nil {
		return fmt.Errorf("secure %s: %w", path, err)
	}
	return nil
}

// sensitiveFile matches file names that may contain credentials: instance.json
// holds the core REST secret, profiles.yaml subscription URLs with tokens,
// settings.yaml the WebDAV password.
var sensitiveFile = regexp.MustCompile(`(?i)^(instance\.json|profiles\.yaml|settings\.yaml)$`)

// HardenDataDirWithFiles hardens the directory tree and every sensitive file
// already in it.
//
// Subdirectories matter as much as the top level: logs/, profiles/ and
// overrides/ were created before the ACL was tightened and keep their own
// inherited DACL, so hardening only the parent would leave the logs readable.
func HardenDataDirWithFiles(dir string) error {
	var errs []error
	if err := HardenDataDir(dir); err != nil {
		errs = append(errs, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	for _, e := range entries {
		path := dir + string(os.PathSeparator) + e.Name()
		if e.IsDir() {
			if err := hardenPath(path); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if sensitiveFile.MatchString(e.Name()) {
			if err := HardenFile(path); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// IsSecurePath reports whether path has a protected DACL that includes the
// current user. Tests use it; it also lets startup log "permissions could not be
// tightened" only when that is really the case.
func IsSecurePath(path string) bool {
	sid, err := currentUserSID()
	if err != nil {
		return false
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return false
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return false
	}
	want, err := windows.StringToSid(sid)
	if err != nil {
		return false
	}
	for i := uint16(0); i < dacl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			continue
		}
		aceSID := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if aceSID.Equals(want) {
			return true
		}
	}
	return false
}

// describeDACL is used in log messages when hardening fails.
func describeDACL(path string) string {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err.Error()
	}
	return strings.TrimSpace(sd.String())
}
