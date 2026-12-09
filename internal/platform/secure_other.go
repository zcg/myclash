//go:build !windows

package platform

import "os"

// HardenDataDir is a no-op outside Windows: the data directory is created with
// mode 0700, which POSIX honours.
func HardenDataDir(string) error { return nil }

// HardenFile is a no-op outside Windows for the same reason.
func HardenFile(string) error { return nil }

// HardenDataDirWithFiles is a no-op outside Windows for the same reason.
func HardenDataDirWithFiles(string) error { return nil }

// IsSecurePath reports the POSIX group/other write bits.
func IsSecurePath(path string) bool {
	st, err := os.Stat(path)
	if err != nil {
		return false
	}
	return st.Mode().Perm()&0o077 == 0
}

// ResetDataDirACL is a no-op outside Windows.
func ResetDataDirACL(string) error { return nil }

// DataDirACLNeedsRepair is Windows-only; other platforms have no DACLs.
func DataDirACLNeedsRepair(string) bool { return false }
