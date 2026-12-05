package app

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"myclash/internal/core"
	"myclash/internal/platform"

	"github.com/egoist/mygo"
)

// The single-instance story used to be "kill whatever holds the lock".
//
// That is why a wedged process was invisible: the next launch terminated it
// silently, the network died with it, and nothing told the user what happened.
// This file replaces that with an explicit, observable protocol:
//
//  1. A second launch connects to the first instance's control socket and asks
//     it to show the window. The first instance answers, so the launch ends
//     immediately and the user sees the window.
//  2. If the socket does not answer, the first instance is wedged. The new
//     launch does NOT silently kill it: it reports the PID and the reason, and
//     only terminates it after the user confirms.
//
// The control socket is loopback-only, lives in the user data directory with
// 0600 permissions, and requires the token written beside it.
const (
	instanceFile = "instance.json"
	instanceWait = 1500 * time.Millisecond
)

type instanceInfo struct {
	PID     int    `json:"pid"`
	Addr    string `json:"addr"`
	Token   string `json:"token"`
	Version string `json:"version"`
	// CoreAddr/CoreSecret describe the embedded core's controller, so
	// diagnostics and local tooling can reach it without guessing. They change
	// on every core start.
	CoreAddr   string `json:"core_addr,omitempty"`
	CoreSecret string `json:"core_secret,omitempty"`
}

type instanceServer struct {
	ln    net.Listener
	mu    sync.Mutex
	info  instanceInfo
	path  string
	close sync.Once
}

// startInstanceServer begins accepting control connections. The caller owns
// the returned server and closes it on shutdown.
func (a *App) startInstanceServer(dir string) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	token, err := randomToken()
	if err != nil {
		ln.Close()
		return err
	}
	info := instanceInfo{
		PID:     os.Getpid(),
		Addr:    ln.Addr().String(),
		Token:   token,
		Version: mygo.App.Version(),
	}
	data, err := json.Marshal(info)
	if err != nil {
		ln.Close()
		return err
	}
	path := filepath.Join(dir, instanceFile)
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		ln.Close()
		return err
	}
	s := &instanceServer{ln: ln, info: info, path: path}
	a.mu.Lock()
	a.instance = s
	a.mu.Unlock()
	go s.serve(a)
	return nil
}

func (s *instanceServer) serve(a *App) {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
			line, err := bufio.NewReader(conn).ReadString('\n')
			if err != nil {
				return
			}
			fields := strings.Fields(strings.TrimSpace(line))
			if len(fields) != 2 || !tokenEqual(fields[1], s.info.Token) {
				_, _ = conn.Write([]byte("denied\n"))
				return
			}
			switch fields[0] {
			case "ping":
				_, _ = conn.Write([]byte("pong\n"))
			case "show":
				_, _ = conn.Write([]byte("ok\n"))
				a.showMainWindow()
			case "quit":
				_, _ = conn.Write([]byte("ok\n"))
				a.quitApp()
			}
		}()
	}
}

func (s *instanceServer) Close() {
	if s == nil {
		return
	}
	s.close.Do(func() {
		_ = os.Remove(s.path)
		_ = s.ln.Close()
	})
}

func (a *App) stopInstanceServer() {
	a.mu.Lock()
	s := a.instance
	a.instance = nil
	a.mu.Unlock()
	s.Close()
}

func randomToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// tokenEqual compares two tokens without leaking their contents through timing.
// A plain != returns on the first differing byte, which lets a local attacker
// recover the token one byte at a time from connection latency.
func tokenEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// writeFileAtomic replaces path with data via a temp file in the same directory
// and a rename. A plain os.WriteFile truncates first, so a crash or a concurrent
// launch could leave a half-written instance.json behind and the next start
// would read garbage instead of falling back to "no instance running".
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op once the rename succeeds
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	// Chmod only clears the read-only bit on Windows; the inherited ACL of
	// %APPDATA% still lets other local users read the token and the core secret.
	_ = platform.HardenFile(path)
	return nil
}

// instanceReply is what a later launch learns about the running instance.
type instanceReply int

const (
	instanceNone instanceReply = iota
	instanceAnswered
	instanceWedged
)

// contactInstance asks a possibly running instance to show its window. A
// refused connection means there is no instance to talk to; timeout or a
// protocol error means one is alive but unresponsive.
func contactInstance(dir string) (instanceReply, int, error) {
	data, err := os.ReadFile(filepath.Join(dir, instanceFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return instanceNone, 0, nil
		}
		return instanceNone, 0, err
	}
	var info instanceInfo
	if err := json.Unmarshal(data, &info); err != nil {
		// A half-written file from a crashed launch: the next instance takes
		// over instead of failing forever on it.
		return instanceNone, 0, nil
	}
	if info.PID <= 0 || info.Addr == "" {
		return instanceNone, 0, nil
	}
	if !platform.IsProcessAlive(info.PID) {
		return instanceNone, 0, nil
	}
	// A PID file survives crashes, and PIDs get reused. Only a process that
	// actually runs this executable may be reported as our wedged instance.
	if !platform.IsProcessOfThisExecutable(info.PID) {
		return instanceNone, 0, nil
	}
	conn, err := net.DialTimeout("tcp", info.Addr, instanceWait)
	if err != nil {
		return instanceWedged, info.PID, nil
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(instanceWait))
	if _, err := fmt.Fprintf(conn, "show %s\n", info.Token); err != nil {
		return instanceWedged, info.PID, nil
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "ok" {
		return instanceWedged, info.PID, nil
	}
	return instanceAnswered, info.PID, nil
}

// forceStopInstance retires an unresponsive instance. The caller has already
// verified that the PID belongs to this exact executable.
func forceStopInstance(pid int) error {
	if pid <= 0 || pid == os.Getpid() {
		return nil
	}
	if !platform.IsProcessAlive(pid) {
		return nil
	}
	if !platform.IsProcessOfThisExecutable(pid) {
		return fmt.Errorf("PID %d 不是 myclash，已忽略", pid)
	}
	platform.ForceKillPID(pid)
	for i := 0; i < 50; i++ {
		if !platform.IsProcessAlive(pid) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("旧进程没有退出：PID " + strconv.Itoa(pid))
}

// retireWedgedInstance ends an unresponsive previous instance and records the
// fact in the app log. The process is verified to be this exact executable, so
// a recycled PID or a different program named myclash is never touched.
//
// This is the deliberate, auditable version of the old blind `taskkill`: the
// user's network is about to recover, and a line in the log explains why a
// process disappeared instead of leaving them guessing in Task Manager.
func retireWedgedInstance(dir string, pid int) {
	if err := forceStopInstance(pid); err != nil {
		appendInstanceNote(dir, "旧进程（PID "+strconv.Itoa(pid)+"）无法结束: "+err.Error())
		return
	}
	appendInstanceNote(dir, "已结束无响应的旧进程（PID "+strconv.Itoa(pid)+"）并重新启动")
}

// appendInstanceNote writes one line to a small recovery log, so the reason a
// process was replaced is visible after the fact.
func appendInstanceNote(dir, msg string) {
	if dir == "" {
		return
	}
	path := filepath.Join(dir, "recovery.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(time.Now().Format(time.RFC3339) + "\t" + msg + "\n")
}

// updateInstanceCore records the running core's controller endpoint and secret
// in instance.json, next to the app's own control token. Diagnostics and
// external tooling read that file; without this they kept using the secret of a
// previous core and got 401.
func (a *App) updateInstanceCore(ep core.Endpoint) {
	a.mu.Lock()
	s := a.instance
	a.mu.Unlock()
	if s == nil {
		return
	}
	s.mu.Lock()
	s.info.CoreAddr = ep.Addr
	s.info.CoreSecret = ep.Secret
	data, err := json.Marshal(s.info)
	s.mu.Unlock()
	if err != nil {
		return
	}
	// Atomic like the startup write: a crash mid-write used to leave a
	// half-written instance.json, which the next launch read as "no instance"
	// and started a second core on the same ports.
	if err := writeFileAtomic(s.path, data, 0o600); err != nil {
		a.writeLogFile(coreEntry("warning", "写入 instance.json 失败: "+err.Error()))
		return
	}
	if err := platform.HardenFile(s.path); err != nil {
		a.writeLogFile(coreEntry("warning", err.Error()))
	}
}
