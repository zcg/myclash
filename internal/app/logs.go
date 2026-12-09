package app

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"myclash/internal/core"
	"myclash/internal/settings"
)

const (
	// logTailReadBytes is how much of an existing log is loaded into the live
	// view at startup. It is a fixed budget: the startup cost must not depend on
	// how large yesterday's file grew.
	logTailReadBytes = 512 << 10
	// logPendingMax bounds the lines buffered before the file is open. Startup
	// failures can be logged before settings.yaml has been read; those lines
	// are flushed once the file handle exists.
	logPendingMax = 512
)

// logCapMB turns the stored value into a usable cap. A missing/zero value (an
// old settings file, or a settings file that could not be read yet) means the
// default, and nothing may exceed the hard ceiling. The cap is a promise: it
// must hold even when the user asks for "unlimited" by typing a huge number.
func logCapMB(mb int) int {
	if mb <= 0 {
		return settings.DefaultLogSizeMB
	}
	if mb > settings.MaxLogSizeMB {
		return settings.MaxLogSizeMB
	}
	return mb
}

func logCapBytes(mb int) int64 { return int64(logCapMB(mb)) << 20 }

// openLogFile prepares <userData>/logs/core.log for appending.
//
// Cost is O(1) in the size of the existing file:
//   - an oversized log is truncated by path (a metadata operation, no scan);
//   - only the last logTailReadBytes are read for the live log view;
//   - retention pruning never runs here; it is a background maintenance task.
//
// An older build pruned by copying the whole file to core.log.tmp before the
// window was created. With a 12.8 GB log that turned every launch into tens of
// GB of disk I/O and the window never appeared. Nothing on the startup path may
// ever stream the log again.
func (a *App) openLogFile(userData string) {
	dir := filepath.Join(userData, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	path := filepath.Join(dir, "core.log")

	a.mu.Lock()
	mb := a.logMaxMB
	a.mu.Unlock()
	capBytes := logCapBytes(mb)

	a.logMu.Lock()
	alreadyOpen := a.logFile != nil
	a.logMu.Unlock()
	if alreadyOpen {
		// The second call happens after settings.yaml is loaded and carries the
		// user's real policy. It only needs to enforce it, not reopen the file
		// (reopening also used to leak the first handle).
		a.applyLogCap(capBytes)
		return
	}

	// Leftover from the old prune implementation. It can be gigabytes and is
	// never useful.
	_ = os.Remove(path + ".tmp")
	_ = os.Remove(path + ".1")

	if st, err := os.Stat(path); err == nil && st.Size() > capBytes {
		// Truncate by path, never through an O_APPEND handle: on Windows an
		// append-only handle lacks FILE_WRITE_DATA, so File.Truncate returns
		// "Access is denied". That error used to be ignored, which is exactly
		// why the cap never held and core.log reached 12.8 GB.
		_ = os.Truncate(path, 0)
	}

	a.loadLogTail(path)

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		// A log file left unreadable by an old elevated run must not take the
		// app down with it. The parent directory usually still allows deleting
		// the entry; recreate it and let the ACL repair handle the rest.
		if os.Remove(path) == nil {
			f, err = os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		}
	}
	if err != nil {
		a.logMu.Lock()
		a.logWriteErr = err
		a.logMu.Unlock()
		return
	}
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		_ = f.Close()
		a.logMu.Lock()
		a.logWriteErr = err
		a.logMu.Unlock()
		return
	}
	var size int64
	if st, statErr := f.Stat(); statErr == nil {
		size = st.Size()
	}

	a.logMu.Lock()
	a.logFile = f
	a.logPath = path
	a.logBytes = size
	a.logCapBytes = capBytes
	pending := a.logPending
	a.logPending = nil
	a.logMu.Unlock()

	// Early startup lines (e.g. a broken settings file) were buffered before
	// the handle existed. Flush them through the same capped path.
	for _, e := range pending {
		a.writeLogFile(e)
	}
}

// loadLogTail reads at most the last logTailReadBytes into the live view. The
// first line may be partial when the read starts mid-file; it is dropped.
func (a *App) loadLogTail(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return
	}
	start := st.Size() - logTailReadBytes
	if start < 0 {
		start = 0
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return
		}
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	first := start > 0
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		parts := strings.SplitN(sc.Text(), "\t", 3)
		if len(parts) == 3 {
			a.state.AppendLog(core.LogEntry{Type: parts[1], Payload: parts[2]})
		}
	}
}

// applyLogCap updates the cap after settings.yaml is read and enforces it
// immediately (in O(1)).
func (a *App) applyLogCap(capBytes int64) {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	a.logCapBytes = capBytes
	a.enforceLogCapLocked()
}

// writeLogFile appends one event. Disk writes are best effort: the live view
// must keep working even when the file cannot be opened or the disk is full.
func (a *App) writeLogFile(e core.LogEntry) {
	line := fmt.Sprintf("%s\t%s\t%s\n", time.Now().Format(time.RFC3339), e.Type, e.Payload)

	a.logMu.Lock()
	defer a.logMu.Unlock()
	if a.logFile == nil {
		if len(a.logPending) < logPendingMax {
			a.logPending = append(a.logPending, e)
		}
		return
	}
	if _, err := a.logFile.WriteString(line); err != nil {
		// Stop retrying on every log line: a permission error or a full disk
		// would otherwise turn the hot path into a syscall storm. The in-memory
		// log still shows what happened.
		a.logWriteErr = err
		_ = a.logFile.Close()
		a.logFile = nil
		return
	}
	a.logBytes += int64(len(line))
	a.enforceLogCapLocked()
}

// enforceLogCapLocked clears the file the moment the cap is reached. The caller
// holds logMu.
func (a *App) enforceLogCapLocked() {
	if a.logFile == nil || a.logCapBytes <= 0 || a.logBytes <= a.logCapBytes {
		return
	}
	a.clearLogLocked(fmt.Sprintf("日志已达上限（%d MB），已自动清空", a.logCapBytes>>20))
}

// clearLogLocked truncates the open file to zero. The file must be opened
// O_RDWR (not O_APPEND) for Truncate to work on Windows; the by-path fallback
// keeps the promise even if a handle was opened elsewhere.
func (a *App) clearLogLocked(marker string) {
	if a.logFile == nil {
		return
	}
	if err := a.logFile.Truncate(0); err != nil {
		path := a.logPath
		_ = a.logFile.Close()
		a.logFile = nil
		if path == "" {
			a.logWriteErr = err
			return
		}
		if err := os.Truncate(path, 0); err != nil {
			a.logWriteErr = err
			return
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			a.logWriteErr = err
			return
		}
		a.logFile = f
	}
	// Truncate does not move the file pointer. Without this seek the next write
	// lands at the old offset and the file becomes a hole padded with zeros.
	a.logBytes = 0
	if _, err := a.logFile.Seek(0, io.SeekStart); err != nil {
		// A file whose position cannot be reset must not keep receiving writes
		// at the old offset; disable disk logging rather than grow a hole.
		a.logWriteErr = err
		_ = a.logFile.Close()
		a.logFile = nil
		return
	}
	if marker == "" {
		return
	}
	line := fmt.Sprintf("%s\t%s\t%s\n", time.Now().Format(time.RFC3339), "warning", marker)
	if _, err := a.logFile.WriteString(line); err == nil {
		a.logBytes = int64(len(line))
	}
}

func (a *App) clearLogs() {
	a.logWorkMu.Lock()
	defer a.logWorkMu.Unlock()
	a.state.ClearLogs()
	a.logMu.Lock()
	a.clearLogLocked("")
	a.logPending = nil
	a.logMu.Unlock()
	if a.dataDir != "" {
		// A core.log.1 can survive from the older rotation scheme; removing it
		// keeps "clear logs" honest instead of leaving a stale file the user
		// can never see in the UI.
		_ = os.Remove(filepath.Join(a.dataDir, "logs", "core.log.1"))
	}
}

func (a *App) closeLogFile() {
	a.logMu.Lock()
	if a.logFile != nil {
		_ = a.logFile.Close()
		a.logFile = nil
	}
	a.logMu.Unlock()
}

// cleanupLogs applies the current retention and size limits. It runs on a
// worker, never on the path that creates the window. The size cap is applied
// first and in O(1); only a file that is already under the cap is eligible for
// the (bounded) retention rewrite.
func (a *App) cleanupLogs() {
	if a.dataDir == "" {
		return
	}
	a.mu.Lock()
	retention := logRetentionValue(a.logRetentionIdx)
	mb := a.logMaxMB
	a.mu.Unlock()
	path := filepath.Join(a.dataDir, "logs", "core.log")
	cutoff := logCutoff(retention)
	capBytes := logCapBytes(mb)

	// Serialise maintenance with "clear logs". The write lock is only held to
	// close/reopen the handle: a retention rewrite of up to 200 MB must not
	// stall the kernel's logging path. Lines written meanwhile are buffered.
	a.logWorkMu.Lock()
	defer a.logWorkMu.Unlock()

	a.logMu.Lock()
	if a.logFile != nil {
		_ = a.logFile.Close()
		a.logFile = nil
	}
	a.logMu.Unlock()

	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		if st.Size() > capBytes {
			// Never copy an oversized file. Clearing is the documented policy
			// ("达到上限时清空"), and it is one metadata operation.
			_ = os.Truncate(path, 0)
		} else if !cutoff.IsZero() {
			_ = pruneLogFile(path, cutoff)
		}
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		a.invalidate()
		return
	}
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		_ = f.Close()
		a.invalidate()
		return
	}
	var size int64
	if st, statErr := f.Stat(); statErr == nil {
		size = st.Size()
	}
	a.logMu.Lock()
	a.logFile = f
	a.logPath = path
	a.logBytes = size
	a.logCapBytes = capBytes
	pending := a.logPending
	a.logPending = nil
	a.logMu.Unlock()
	for _, e := range pending {
		a.writeLogFile(e)
	}
	a.invalidate()
}

// logMaintenance applies the policy once at startup (on this worker, after the
// window exists) and then hourly.
func (a *App) logMaintenance() {
	a.cleanupLogs()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-ticker.C:
			a.cleanupLogs()
		}
	}
}

func logCutoff(retention string) time.Time {
	switch retention {
	case "day":
		return time.Now().Add(-24 * time.Hour)
	case "week":
		return time.Now().Add(-7 * 24 * time.Hour)
	case "month":
		return time.Now().Add(-30 * 24 * time.Hour)
	default:
		return time.Time{}
	}
}

// pruneLogFile rewrites path without lines whose RFC3339 timestamp is older
// than cutoff. Unparseable lines are kept rather than silently losing data.
//
// Callers must only pass a file whose size is already bounded by the size cap;
// this function is not allowed to become a startup cost again.
func pruneLogFile(path string, cutoff time.Time) error {
	if cutoff.IsZero() {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	tmp := path + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) == 2 {
			if t, err := time.Parse(time.RFC3339, parts[0]); err == nil && t.Before(cutoff) {
				continue
			}
		}
		if _, err := out.WriteString(line + "\n"); err != nil {
			out.Close()
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := sc.Err(); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	_ = f.Close()
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func enforceLogSize(path string, maxBytes int64) error {
	if maxBytes <= 0 {
		return nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() <= maxBytes {
		return nil
	}
	return os.Truncate(path, 0)
}
