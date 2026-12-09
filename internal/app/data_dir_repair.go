package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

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

// dataDirAccessError probes the files startup actually needs, not just the
// directory. An earlier build hardened the DACL under elevation; the directory
// itself may have been reset since, while settings.yaml, profiles.yaml and the
// log still deny the normal user. Reading the directory alone therefore misses
// exactly the state that makes the app start with no window.
func dataDirAccessError(dir string) error {
	if dir == "" {
		return nil
	}
	if _, err := os.ReadDir(dir); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, name := range []string{"settings.yaml", "profiles.yaml", "instance.json"} {
		f, err := os.Open(filepath.Join(dir, name))
		if err == nil {
			_ = f.Close()
			continue
		}
		if os.IsNotExist(err) {
			continue
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	logsDir := filepath.Join(dir, "logs")
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("logs: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		path := filepath.Join(logsDir, e.Name())
		f, err := os.Open(path)
		if err == nil {
			_ = f.Close()
			continue
		}
		if os.IsNotExist(err) {
			continue
		}
		return fmt.Errorf("logs/%s: %w", e.Name(), err)
	}
	return nil
}

// repairDataDirOnStartup runs after the single-instance lock is held. If the
// previous elevated run left files the current user cannot read, ask once for
// the administrator token and hand off to a copy that resets the ACL. The
// elevated copy continues startup normally; the user sees one UAC prompt
// instead of a process that never shows a window.
func (a *App) repairDataDirOnStartup() bool {
	if a.dataDir == "" {
		return false
	}
	needs := dataDirAccessError(a.dataDir) != nil
	for _, name := range []string{"", "settings.yaml", "profiles.yaml", "instance.json", "logs"} {
		path := a.dataDir
		if name != "" {
			path = filepath.Join(a.dataDir, name)
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if platform.DataDirACLNeedsRepair(path) {
			needs = true
			break
		}
	}
	if !needs {
		return false
	}
	traceStartup(a.dataDir, "data-dir-access-problem")
	if platform.IsElevated() {
		if err := platform.ResetDataDirACL(a.dataDir); err != nil {
			platform.InfoBox("myclash 数据目录权限修复失败",
				"无法恢复数据目录权限：\n\n"+err.Error()+"\n\n日志和数据仍在 "+a.dataDir)
		} else {
			traceStartup(a.dataDir, "acl-repaired")
		}
		return false
	}
	if !platform.MessageBox("myclash 需要修复数据目录权限",
		"检测到 myclash 的数据文件被上一次以管理员身份运行的旧版本锁住，当前用户无法读取设置、订阅和日志。\n\n"+
			"这需要一次管理员权限来恢复文件继承权限（不会删除或改写任何设置）。\n\n现在修复吗？") {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		platform.InfoBox("myclash 无法修复权限", err.Error())
		return false
	}
	if err := platform.StartElevated(exe, a.dataDir, []string{
		"--repair-data-dir",
		"--elevated-handover", fmt.Sprint(os.Getpid()),
	}); err != nil {
		platform.InfoBox("myclash 无法请求管理员权限", err.Error())
		return false
	}
	return true
}
