package app

import (
	"errors"
	"os"
	"strconv"
	"time"

	"myclash/internal/platform"
)

// restartElevated relaunches this executable with the administrator token and
// exits, so the user never has to know that TUN needs elevated rights.
//
// It is the same path the installer takes: ShellExecute("runas") on our own
// path. The new process waits for this PID to disappear before it starts, so
// two instances never overlap — the failure mode that produced a normal and an
// elevated copy fighting over the mixed port.
func (a *App) restartElevated() {
	if platform.IsElevated() {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		a.setError(err)
		return
	}
	dir := a.dataDir
	if dir == "" {
		dir, _ = os.Getwd()
	}
	// Ask Windows for the token first: a refused UAC must leave this process
	// running and untouched.
	if err := platform.StartElevated(exe, dir, []string{"--elevated-handover", strconv.Itoa(os.Getpid())}); err != nil {
		a.setError(err)
		a.writeLogFile(coreEntry("warning", "提权重启失败: "+err.Error()))
		return
	}
	a.writeLogFile(coreEntry("info", "正在以管理员身份重新启动"))
	a.quitApp()
}

// handoverPID parses `<--elevated-handover> <pid>` from the command line.
func handoverPID(args []string) (int, bool) {
	for i := 0; i < len(args); i++ {
		if args[i] == "--elevated-handover" && i+1 < len(args) {
			pid, err := strconv.Atoi(args[i+1])
			if err == nil && pid > 0 {
				return pid, true
			}
		}
	}
	return 0, false
}

// waitForHandover blocks until the previous (unelevated) process is gone.
//
// Starting the elevated copy while the old one still runs is what produced two
// live instances fighting over the mixed port: MyGo hands the new command line
// to the old instance by default, and the elevated copy would exit while the
// old one kept the port. Waiting is the whole fix.
func waitForHandover(pid int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !platform.IsProcessAlive(pid) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !platform.IsProcessAlive(pid) {
		return nil
	}
	return errors.New("上一个 myclash 进程没有退出")
}
