package app

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func writeZipFile(t *testing.T, dir, name string, entries map[string]string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for n, body := range entries {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

// A backup is untrusted input. Restoring must not be able to drop an executable
// next to the app or write outside the data directory.
func TestUnzipRejectsUnsafeEntries(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name   string
		entry  string
		reject bool
	}{
		{"settings", "settings.yaml", false},
		{"profiles", "profiles/p1.yaml", false},
		{"override yaml", "overrides/global.yaml", false},
		{"override script", "overrides/global.js", false}, // allowed, but confirmed first
		{"executable", "myclash.exe", true},
		{"dll", "profiles/evil.dll", true},
		{"bat", "overrides/run.bat", true},
		{"logs", "logs/core.log", true},
		{"unknown", "startup/whatever.txt", true},
		{"traversal", "../escape.txt", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := writeZipFile(t, dir, c.name+".zip", map[string]string{c.entry: "x"})
			dst := t.TempDir()
			err := unzipInto(src, dst)
			if c.reject && err == nil {
				t.Fatalf("entry %q was restored", c.entry)
			}
			if !c.reject && err != nil {
				t.Fatalf("entry %q was rejected: %v", c.entry, err)
			}
		})
	}
}

// A backup carrying a JS override must be recognised so the UI can ask first.
func TestBackupHasScripts(t *testing.T) {
	dir := t.TempDir()
	with := writeZipFile(t, dir, "with.zip", map[string]string{
		"settings.yaml":       "x",
		"overrides/global.js": "function main(c){return c}",
	})
	if ok, err := backupHasScripts(with); err != nil || !ok {
		t.Fatalf("backupHasScripts(with) = %v, %v; want true", ok, err)
	}
	without := writeZipFile(t, dir, "without.zip", map[string]string{"settings.yaml": "x"})
	if ok, err := backupHasScripts(without); err != nil || ok {
		t.Fatalf("backupHasScripts(without) = %v, %v; want false", ok, err)
	}
}
