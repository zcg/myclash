package app

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"myclash/internal/platform"
)

// A build from earlier in this series could replace the data directory DACL with
// one that named "the object's owner" instead of the user. When such a build ran
// elevated, the objects ended up owned by Administrators and granted nothing to
// the account: logs/, profiles/ and the files inside became unreadable to a normal
// (unelevated) run of the app.
//
// The fix is a one-time, explicit repair: it needs the administrator token (the
// DACLs cannot be rewritten otherwise), and it only runs when the user asks for it.

// dataDirNeedsRepair reports whether the current process cannot read its own data
// directory. That is the only symptom that matters.
func (a *App) dataDirNeedsRepair() bool {
	if a.dataDir == "" {
		return false
	}
	_, err := os.ReadDir(a.dataDir)
	return errors.Is(err, os.ErrPermission) || (err != nil && os.IsPermission(err))
}

// repairDataDirPermissions rewrites the ACLs of the data directory tree so the
// current user can read and write it again.
func (a *App) repairDataDirPermissions() {
	if a.dataDir == "" {
		return
	}
	if !platform.IsElevated() {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:  a.win,
			Type:    mygo.MessageWarning,
			Title:   "需要管理员权限",
			Message: "修复数据目录权限需要管理员权限。",
			Detail:  "请关闭 myclash，右键「以管理员身份运行」后再点一次这个按钮。",
			Buttons: []string{"知道了"},
		})
		_ = res
		_ = err
		return
	}
	if err := platform.HardenDataDirWithFiles(a.dataDir); err != nil {
		a.setError(err)
		return
	}
	// Older builds also hardened individual files (logs/core.log, profiles/*.yaml);
	// a directory ACL alone does not fix those.
	err := filepath.WalkDir(a.dataDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil // an unreadable entry is exactly what this is fixing
		}
		if d.IsDir() {
			return nil
		}
		_ = platform.HardenFile(path)
		return nil
	})
	if err != nil {
		a.setError(err)
		return
	}
	a.setStatus("数据目录权限已修复")
}

// dataDirRepairVisible is true when the button should be shown at all.
func (a *App) dataDirRepairVisible() bool {
	if a.dataDir == "" {
		return false
	}
	// Showing it unconditionally is noise; show it when a read fails or when the
	// directory exists but its ACL does not include this user.
	return a.dataDirNeedsRepair() || !platform.IsSecurePath(a.dataDir)
}
