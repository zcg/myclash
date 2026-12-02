package config

import (
	"strings"
	"testing"
)

// The script must survive switching subscriptions. It used to be stored per
// profile UID, so selecting another subscription looked like the script had
// been lost.
func TestGlobalScriptSurvivesProfileSwitch(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.AddLocal("first", []byte("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.AddLocal("second", []byte("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Select(first.UID); err != nil {
		t.Fatal(err)
	}
	script := "function main(config) {\n  config.mode = 'global';\n  return config;\n}\n"
	if err := st.SaveScriptGlobal(script); err != nil {
		t.Fatal(err)
	}

	if err := st.Select(second.UID); err != nil {
		t.Fatal(err)
	}
	got, err := st.ScriptGlobal()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != script {
		t.Fatalf("global script lost after switch:\n%s", got)
	}

	scripts, err := st.ScriptFor(second.UID)
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) != 1 || !strings.Contains(string(scripts[0]), "config.mode") {
		t.Fatalf("ScriptFor did not include the global script: %d", len(scripts))
	}

	// The runtime must actually apply it, whichever profile is selected.
	raw, err := st.Runtime(Options{MixedPort: 7890, Mode: "rule", LogLevel: "info"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "mode: global") {
		t.Fatalf("global script not applied to runtime:\n%s", raw)
	}
}

// Clearing the script must delete the file, not leave an empty one that reads
// back as "saved but broken".
func TestSaveScriptGlobalClears(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveScriptGlobal("function main(c) { return c }"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveScriptGlobal("   \n"); err != nil {
		t.Fatal(err)
	}
	data, err := st.ScriptGlobal()
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Fatalf("script not cleared: %q", data)
	}
}

// A profile's own script still applies after the global one, so both can be
// used together.
func TestScriptForChainsGlobalThenProfile(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.AddLocal("demo", []byte("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveScriptGlobal("function main(c) { return c }"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveScriptOverride(p.UID, "function main(c) { return c }"); err != nil {
		t.Fatal(err)
	}
	scripts, err := st.ScriptFor(p.UID)
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) != 2 {
		t.Fatalf("scripts = %d, want global + profile", len(scripts))
	}

	// Clearing only the global script keeps the profile's.
	if err := st.SaveScriptGlobal(""); err != nil {
		t.Fatal(err)
	}
	scripts, err = st.ScriptFor(p.UID)
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) != 1 {
		t.Fatalf("scripts = %d, want only the profile script", len(scripts))
	}
}

// Overrides carry over when a profile is duplicated: the duplicate must be
// usable without retyping the script.
func TestDuplicateKeepsScriptAndOverride(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.AddLocal("demo", []byte("rules:\n  - MATCH,DIRECT\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveScriptOverride(p.UID, "function main(c) { return c }"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveOverride(p.UID, []byte("mode: global\n")); err != nil {
		t.Fatal(err)
	}
	dup, err := st.Duplicate(p.UID)
	if err != nil {
		t.Fatal(err)
	}
	if script, _ := st.ScriptOverride(dup.UID); len(script) == 0 {
		t.Fatal("duplicate lost the script override")
	}
	if ov, _ := st.Override(dup.UID); len(ov) == 0 {
		t.Fatal("duplicate lost the YAML override")
	}
}
