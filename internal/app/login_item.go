package app

import (
	"fmt"
	"os"
	"runtime"

	"github.com/egoist/mygo"

	"myclash/internal/platform"
	"myclash/internal/settings"
)

// loadLoginItem sets the fast, saved value before the window exists. The
// Task Scheduler query (schtasks) is slow I/O and runs later in
// reconcileLoginItem, after the window is up.
func (a *App) loadLoginItem() {
	if runtime.GOOS == "windows" {
		a.openAtLogin = a.settings.Get().App.OpenAtLogin
		return
	}
	a.openAtLogin = mygo.App.OpenAtLogin()
}

// reconcileLoginItem migrates a legacy Run entry to the logon task and brings
// the checkbox in line with what the system actually has.
//
// Windows needs a logon task rather than a Run entry: this executable's
// manifest requires administrator rights, and a Run entry starts it with the
// filtered token, so Windows would show UAC at every login and TUN would be
// unavailable. Older builds used mygo.App.SetOpenAtLogin (a Run entry); it is
// migrated once and removed, so only one launch happens.
func (a *App) reconcileLoginItem() {
	if runtime.GOOS != "windows" {
		return
	}
	want := a.settings.Get().App.OpenAtLogin
	task := platform.LogonTaskEnabled()
	legacy := mygo.App.OpenAtLogin()
	result := task

	switch {
	case !want:
		if task {
			if err := platform.SetLogonTask(false, ""); err != nil {
				a.writeLogFile(coreEntry("warning", "关闭登录启动失败: "+err.Error()))
			}
		}
		if legacy {
			_ = mygo.App.SetOpenAtLogin(false)
		}
		result = platform.LogonTaskEnabled()
	case !task && legacy:
		exe, err := os.Executable()
		if err != nil {
			a.writeLogFile(coreEntry("warning", "迁移登录启动失败: "+err.Error()))
			result = legacy
			break
		}
		if err := platform.SetLogonTask(true, exe); err != nil {
			// Keep the old Run entry working rather than silently switching
			// the feature off; the next launch retries the migration.
			a.writeLogFile(coreEntry("warning", "迁移登录启动失败: "+err.Error()))
			result = legacy
			break
		}
		_ = mygo.App.SetOpenAtLogin(false)
		result = true
	case task && legacy:
		_ = mygo.App.SetOpenAtLogin(false)
	}

	a.updateUI(func() {
		// The user may have changed the setting while schtasks was running.
		if a.settings.Get().App.OpenAtLogin != want {
			return
		}
		a.openAtLogin = result
		if result != want {
			_ = a.settings.Update(func(s *settings.Settings) { s.App.OpenAtLogin = result })
		}
		a.invalidate()
	})
}

// setOpenAtLogin applies the user's choice through the platform's correct
// mechanism.
func (a *App) setOpenAtLogin(on bool) error {
	if runtime.GOOS != "windows" {
		return mygo.App.SetOpenAtLogin(on)
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("定位程序路径失败: %w", err)
	}
	if err := platform.SetLogonTask(on, exe); err != nil {
		return err
	}
	// A Run entry from an older build would start a second, unelevated copy.
	_ = mygo.App.SetOpenAtLogin(false)
	return nil
}
