package config

import (
	"strings"
	"testing"
	"time"
)

// TestApplyScriptTopLevelLoopIsInterrupted locks in the fix for a top-level
// infinite loop: RunString must be covered by the interrupt timer, otherwise
// the config pipeline hangs forever on the startup path.
func TestApplyScriptTopLevelLoopIsInterrupted(t *testing.T) {
	base := []byte("mixed-port: 7890\n")
	script := []byte("while (true) {}\nfunction main(c) { return c }\n")

	done := make(chan error, 1)
	go func() {
		_, err := ApplyScript(base, script)
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected a timeout error")
		}
		t.Logf("returned: %v", err)
	case <-time.After(6 * time.Second):
		t.Fatal("HUNG: top-level infinite loop was not interrupted")
	}
}

// TestApplyScriptSyntaxErrorIsReported checks that a malformed script reports a
// syntax error instead of the misleading "define function main".
func TestApplyScriptSyntaxErrorIsReported(t *testing.T) {
	base := []byte("mixed-port: 7890\n")
	script := []byte("function main(c) { return c  // missing brace\n")

	_, err := ApplyScript(base, script)
	if err == nil {
		t.Fatal("expected an error for a malformed script")
	}
	if strings.Contains(err.Error(), "define function main") {
		t.Fatalf("syntax error was masked as a missing main(): %v", err)
	}
	t.Logf("error: %v", err)
}

// TestApplyScriptStillWorks makes sure the timeout plumbing did not break the
// normal path.
func TestApplyScriptStillWorks(t *testing.T) {
	base := []byte("mixed-port: 7890\n")
	script := []byte("function main(c) { c['dns'] = {enable: true}; return c }\n")

	out, err := ApplyScript(base, script)
	if err != nil {
		t.Fatalf("ApplyScript: %v", err)
	}
	if !strings.Contains(string(out), "dns:") {
		t.Fatalf("expected dns in output, got:\n%s", out)
	}
}
