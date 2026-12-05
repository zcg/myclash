package config

import (
	"strings"
	"testing"
	"time"
)

func TestApplyScript(t *testing.T) {
	out, err := ApplyScript([]byte("mixed-port: 7890\nmode: rule\n"), []byte(`
function main(config) {
  config.mode = "global";
  config["allow-lan"] = true;
  return config;
}
`))
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if !strings.Contains(text, "mode: global") || !strings.Contains(text, "allow-lan: true") {
		t.Fatalf("unexpected script output:\n%s", text)
	}
}

func TestApplyScriptRequiresMain(t *testing.T) {
	if _, err := ApplyScript([]byte("mode: rule\n"), []byte("var x = 1")); err == nil {
		t.Fatal("expected missing main error")
	}
}

// A script that returns a cyclic object must be rejected, not crash the process.
//
// The old path called value.Export() and yaml.Marshal. Export leaves nested
// *goja.Object values in the map, so a self-reference reached yaml.Marshal as a
// real cycle and recursed until "fatal error: stack overflow", which recover
// cannot catch. Because the script is on disk, every later start crashed too and
// the user could not open the app to delete it.
func TestApplyScriptRejectsCyclicResult(t *testing.T) {
	base := []byte("proxies: []\nrules:\n  - MATCH,DIRECT\n")
	script := []byte(`function main(c) { var a = {}; a.self = a; return a; }`)
	done := make(chan error, 1)
	go func() {
		_, err := ApplyScript(base, script)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cyclic result was accepted")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cyclic result hung instead of failing")
	}
}

// Deep but acyclic nesting beyond the document limit is rejected as well; it is
// the other way to exhaust the encoder's stack.
func TestApplyScriptRejectsExcessiveDepth(t *testing.T) {
	base := []byte("proxies: []\nrules:\n  - MATCH,DIRECT\n")
	script := []byte(`function main(c) { var root = {}; var n = root; for (var i = 0; i < 500; i++) { n.x = {}; n = n.x; } return root; }`)
	if _, err := ApplyScript(base, script); err == nil {
		t.Fatal("500-level nesting was accepted")
	}
}
