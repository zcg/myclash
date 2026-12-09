//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	sid, err := effectiveSIDFor(path)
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
	// Record the current DACL first. Replacing it is not atomic with respect to a
	// failure inside SetNamedSecurityInfo, and an object left with a DACL that
	// grants nobody anything is unrecoverable without taking ownership - exactly
	// the state that made the app unable to read its own profile and logs.
	backup, backupErr := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	var oldDACL *windows.ACL
	if backupErr == nil {
		oldDACL, _, _ = backup.DACL()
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
		// Verify the new DACL is usable before reporting success: a DACL that does
		// not grant this process access would turn every later read into
		// "Access is denied".
		if verifyErr := verifyReadable(path); verifyErr != nil {
			restoreDACL(path, oldDACL)
			return fmt.Errorf("tightened DACL is not readable by this process: %w", verifyErr)
		}
		return nil
	}
	restoreDACL(path, oldDACL)
	return err
}

// verifyReadable checks that this process can still open the object.
func verifyReadable(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return f.Close()
}

// restoreDACL puts the previous DACL back after a failed or unusable change.
func restoreDACL(path string, acl *windows.ACL) {
	if acl == nil {
		return
	}
	_ = windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil,
	)
}

// effectiveSIDFor returns the SID to grant full control on path.
//
// It must be the OBJECT'S OWNER, not the process token user. When an elevated
// process creates a file under %APPDATA% the owner is usually BUILTIN// Administrators, and a DACL that names only the user breaks the case where the
// app later runs unelevated - or, worse, leaves an object nobody can read.
//
// Falling back to the token user keeps the common (unelevated) case unchanged.
func effectiveSIDFor(path string) (string, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err == nil {
		owner, _, err := sd.Owner()
		if err == nil && owner != nil {
			return owner.String(), nil
		}
	}
	return currentUserSID()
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

// ResetDataDirACL restores inherited permissions on dir and everything under it.
//
// It is the repair for the damage an earlier build's DACL rewrite caused: instead
// of computing a new ACL, it lets Windows apply the parent's ACL again, which for
// %APPDATA% means SYSTEM, Administrators and the user. No owner is changed and no
// custom ACE is written, so it cannot make the tree unreadable a second time.
func ResetDataDirACL(dir string) error {
	// UNPROTECTED_DACL_SECURITY_INFORMATION with a nil DACL means "inherit again".
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil // an unreadable entry is exactly what this is fixing
		}
		if err := windows.SetNamedSecurityInfo(
			path,
			windows.SE_FILE_OBJECT,
			windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION,
			nil, nil, nil, nil,
		); err != nil {
			return fmt.Errorf("恢复默认权限 %s: %w", path, err)
		}
		return nil
	})
}

// DataDirACLNeedsRepair reports whether path's DACL is missing or does not
// name the current user.
//
// An elevated process can open a file that the normal user cannot, so "this
// process can read it" is not proof that the tree is healthy. A NULL DACL is
// worse in the other direction: it grants everyone full control. Both are
// states an old elevated build could leave behind, and both are repaired by
// letting Windows inherit the per-user %APPDATA% ACL again.
func DataDirACLNeedsRepair(path string) bool {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return true
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return true
	}
	sid, err := currentUserSID()
	if err != nil {
		return true
	}
	want, err := windows.StringToSid(sid)
	if err != nil {
		return true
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
			return false
		}
	}
	return true
}
