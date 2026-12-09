//go:build windows

package platform

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
)

// logonTaskName is the Task Scheduler task that starts myclash at login.
const logonTaskName = "myclash"

// SetLogonTask registers or removes a logon task that runs the app with the
// highest available run level.
//
// A Run entry (mygo.App.SetOpenAtLogin) starts the app with the user's filtered
// token. This executable's manifest demands administrator rights, so Windows
// would show a UAC prompt at every login and TUN/system proxy would be
// unusable until the user consented. A Task Scheduler logon task with
// /RL HIGHEST starts it elevated without a prompt.
func SetLogonTask(enabled bool, exe string) error {
	if enabled {
		if strings.TrimSpace(exe) == "" {
			return fmt.Errorf("logon task: empty executable path")
		}
		cmd := exec.Command("schtasks.exe",
			"/Create", "/F", "/SC", "ONLOGON", "/RL", "HIGHEST",
			"/TN", logonTaskName,
			"/TR", fmt.Sprintf("\"%s\" --opened-at-login", exe),
		)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("创建登录任务失败: %w: %s", err, strings.TrimSpace(string(out)))
		}
		if !LogonTaskEnabled() {
			return fmt.Errorf("创建登录任务后系统仍未登记该任务")
		}
		return nil
	}
	cmd := exec.Command("schtasks.exe", "/Delete", "/F", "/TN", logonTaskName)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_, _ = cmd.CombinedOutput()
	if LogonTaskEnabled() {
		return fmt.Errorf("删除登录任务失败，请到任务计划程序中检查 %q", logonTaskName)
	}
	return nil
}

// LogonTaskEnabled reports whether the logon task is registered. A task that
// cannot be queried (permissions) reports false rather than a guessed true.
func LogonTaskEnabled() bool {
	cmd := exec.Command("schtasks.exe", "/Query", "/TN", logonTaskName)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run() == nil
}
