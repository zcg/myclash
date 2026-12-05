//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"golang.org/x/sys/windows"
)

// os.MkdirAll(dir, 0o700) does not restrict access on Windows: the mode only
// maps to the read-only bit, and the new directory inherits the parent's ACL.
// %APPDATA% inherits an ACE for BUILTIN\Users (read) on a default profile, so
// instance.json (core REST secret), profiles.yaml (subscription tokens) and
// settings.yaml (the WebDAV password) were readable by every other local user.
//
// hardenPath replaces the inherited DACL with one that grants the current user,
// SYSTEM and Administrators, and nothing else. Inheritance is removed so a later
// ACL change on the parent cannot re-open it.
func hardenPath(path string) error {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;OW)(A;;FA;;;SY)(A;;FA;;;BA)")
	if err != nil {
		return fmt.Errorf("security descriptor: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("security descriptor DACL: %w", err)
	}
	return windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, // owner
		nil, // group
		dacl,
		nil, // sacl
	)
}

// HardenDataDir restricts the app's data directory and the files that carry
// secrets to the current user.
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

// sensitiveFile matches file names that may contain credentials. Channels:
// instance.json holds the core REST secret, profiles.yaml holds subscription
// URLs with tokens, settings.yaml holds the WebDAV password.
var sensitiveFile = regexp.MustCompile(`(?i)^(instance\.json|profiles\.yaml|settings\.yaml)$`)

// HardenDataDirWithFiles hardens the directory and every sensitive file that
// already exists in it.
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
		if e.IsDir() || !sensitiveFile.MatchString(e.Name()) {
			continue
		}
		if err := HardenFile(dir + string(os.PathSeparator) + e.Name()); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// IsSecurePath reports whether path has a protected DACL. Tests use it; it also
// gives the startup log a way to say "permissions could not be tightened".
func IsSecurePath(path string) bool {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	control, _, err := sd.Control()
	if err != nil {
		return false
	}
	return control&windows.SE_DACL_PROTECTED != 0
}

// describeDACL is used in log messages when hardening fails.
func describeDACL(path string) string {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err.Error()
	}
	return strings.TrimSpace(sd.String())
}
