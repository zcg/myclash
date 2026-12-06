//go:build !windows

package platform

import "os"

// ElevationKind classifies the current process on platforms where "root" is the
// only distinction that matters.
type ElevationKind int

const (
	ElevationStandard ElevationKind = iota
	ElevationAdminNotElevated
	ElevationElevated
)

func (k ElevationKind) String() string {
	if k == ElevationElevated {
		return "root"
	}
	return "user"
}

// CurrentElevation reports whether this process runs as root.
func CurrentElevation() ElevationKind {
	if os.Geteuid() == 0 {
		return ElevationElevated
	}
	return ElevationStandard
}
