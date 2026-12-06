package app

import (
	"errors"
	"os"

	"myclash/internal/platform"
)

// A build from earlier in this series rewrote the data directory's DACL on every
// launch. Under elevation the owner is BUILTIN\Administrators, and the rewritten
// DACL granted nobody anything readable: core.log, the selected profile and the
// override script came back with an empty ACL and the app could not read its own
// subscription.
//
// The automatic rewrite is gone. This file is the manual repair, and it is the
// safest possible operation: it does NOT write a custom DACL, it only asks Windows
// to restore inheritance from %APPDATA%, which is a per-user directory that
// already grants the right people the right access.

// dataDirNeedsRepair reports whether this process cannot read its own data
// directory, or whether some object in it has no usable ACL.
func (a *App) dataDirNeedsRepair() bool {
	if a.dataDir == "" {
		return false
	}
	if _, err := os.ReadDir(a.dataDir); err != nil {
		if errors.Is(err, os.ErrPermission) || os.IsPermission(err) {
			return true
		}
	}
	return !platform.IsSecurePath(a.dataDir)
}

// repairDataDirPermissions restores inherited permissions on the data tree.
func (a *App) repairDataDirPermissions() {
	if a.dataDir == "" {
		return
	}
	if !platform.IsElevated() {
		a.setError(errors.New("修复数据目录权限需要管理员权限：请关闭 myclash，右键「以管理员身份运行」后再点一次"))
		return
	}
	if err := platform.ResetDataDirACL(a.dataDir); err != nil {
		a.setError(err)
		return
	}
	a.setStatus("数据目录权限已恢复为系统默认")
}

// dataDirRepairVisible shows the action only when something is actually wrong.
func (a *App) dataDirRepairVisible() bool {
	return a.dataDir != "" && a.dataDirNeedsRepair()
}
