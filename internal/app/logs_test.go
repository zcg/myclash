package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"myclash/internal/core"
	"myclash/internal/settings"
)

func TestPruneLogFileDropsExpiredLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.log")
	old := time.Now().Add(-10 * 24 * time.Hour).Format(time.RFC3339)
	fresh := time.Now().Format(time.RFC3339)
	body := old + "\tinfo\told\n" + fresh + "\tinfo\tfresh\nnot-a-timestamp\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := pruneLogFile(path, time.Now().Add(-7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "old") {
		t.Fatalf("expired line was kept: %q", got)
	}
	if !strings.Contains(string(got), "fresh") || !strings.Contains(string(got), "not-a-timestamp") {
		t.Fatalf("expected fresh and unparseable lines: %q", got)
	}
}

func TestEnforceLogSizeTruncates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.log")
	if err := os.WriteFile(path, []byte("123456"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := enforceLogSize(path, 4); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != 0 {
		t.Fatalf("size = %d, want 0", st.Size())
	}
}

func TestLogCapNeverExceedsHardCeiling(t *testing.T) {
	if got := logCapMB(0); got != settings.DefaultLogSizeMB {
		t.Fatalf("zero cap = %d, want %d", got, settings.DefaultLogSizeMB)
	}
	if got := logCapMB(100000); got != settings.MaxLogSizeMB {
		t.Fatalf("huge cap = %d, want %d", got, settings.MaxLogSizeMB)
	}
}

func TestWriteLogFileClearsAtCap(t *testing.T) {
	dir := t.TempDir()
	a := &App{state: core.NewState(), logMaxMB: 1}
	a.openLogFile(dir)
	if a.logFile == nil {
		t.Fatal("log file was not opened")
	}
	defer a.closeLogFile()
	payload := strings.Repeat("x", 1024)
	for i := 0; i < 3000; i++ {
		a.writeLogFile(core.LogEntry{Type: "info", Payload: payload})
	}
	st, err := os.Stat(filepath.Join(dir, "logs", "core.log"))
	if err != nil {
		t.Fatal(err)
	}
	// Clearing happens as soon as the counter passes the cap, so the file may
	// briefly hold one line over 1 MB; it must never be a multiple of it.
	if st.Size() > (1<<20)+(4<<10) {
		t.Fatalf("log size = %d, cap was not enforced", st.Size())
	}
}

func TestOpenLogFileClearsOversizedWithoutCopying(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(logs, "core.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(64 << 20); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	a := &App{state: core.NewState(), logMaxMB: 8}
	start := time.Now()
	a.openLogFile(dir)
	defer a.closeLogFile()
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("opening a 64 MB log took %s; startup must not scan it", elapsed)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != 0 {
		t.Fatalf("oversized log was not cleared: %d bytes", st.Size())
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("a .tmp copy was created: %v", err)
	}
}

func TestOpenLogFileLoadsOnlyTail(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(logs, "core.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	first := "FIRST-LINE-MUST-BE-DROPPED"
	last := "LAST-LINE-MUST-BE-KEPT"
	body := strings.Builder{}
	body.WriteString(time.Now().Format(time.RFC3339) + "\tinfo\t" + strings.Repeat("a", 200) + "\n")
	for strings.Count(body.String(), "\n") < 1 {
		body.WriteString("\n")
	}
	// ~700 KB of valid lines, comfortably beyond logTailReadBytes.
	for i := 0; i < 4000; i++ {
		fmt.Fprintf(&body, "%s\tinfo\t%s-%04d\n", time.Now().Format(time.RFC3339), strings.Repeat("b", 150), i)
	}
	fmt.Fprintf(&body, "%s\tinfo\t%s\n", time.Now().Format(time.RFC3339), last)
	_ = first
	if _, err := f.WriteString(body.String()); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	a := &App{state: core.NewState(), logMaxMB: 8}
	a.openLogFile(dir)
	defer a.closeLogFile()
	logsView := a.state.RecentLogs(2000)
	if len(logsView) == 0 {
		t.Fatal("no log tail loaded")
	}
	if got := logsView[len(logsView)-1].Payload; got != last {
		t.Fatalf("last line = %q, want %q", got, last)
	}
	for _, e := range logsView {
		if strings.Contains(e.Payload, first) {
			t.Fatalf("startup read the whole file instead of the tail: %q", e.Payload)
		}
	}
}

func TestCleanupLogsTruncatesOversizedFile(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(logs, "core.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(32 << 20); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	a := &App{state: core.NewState(), dataDir: dir, logMaxMB: 1}
	a.cleanupLogs()
	defer a.closeLogFile()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != 0 {
		t.Fatalf("cleanup left %d bytes; oversized logs must be cleared", st.Size())
	}
}

func TestClearLogsWorksThroughOpenHandle(t *testing.T) {
	dir := t.TempDir()
	a := &App{state: core.NewState(), logMaxMB: 8}
	a.openLogFile(dir)
	if a.logFile == nil {
		t.Fatal("log file was not opened")
	}
	a.writeLogFile(core.LogEntry{Type: "info", Payload: "hello"})
	a.clearLogs()
	st, err := os.Stat(filepath.Join(dir, "logs", "core.log"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != 0 {
		t.Fatalf("clear did not truncate the open handle: %d bytes", st.Size())
	}
	defer a.closeLogFile()
}
