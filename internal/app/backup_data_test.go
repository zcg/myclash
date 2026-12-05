package app

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func writeBackupTestVolume(t *testing.T) (string, string) {
	t.Helper()
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "settings.yaml"), []byte("proxy:\n  password: SECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "profiles.yaml"), []byte("items: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "backup.zip")
	return src, dest
}

// 导出诊断包 is not a backup: it is meant to be sent to the author. It must not
// carry settings.yaml, because that file holds the WebDAV password.
func TestDiagnosticZipOmitsCredentials(t *testing.T) {
	src, dest := writeBackupTestVolume(t)
	if err := writeZip(dest, src, false); err != nil {
		t.Fatal(err)
	}
	r, err := zip.OpenReader(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name == "settings.yaml" {
			t.Fatal("diagnostic zip contains settings.yaml (WebDAV password)")
		}
	}
}

// A backup must still be restorable: it contains settings.yaml.
func TestBackupZipKeepsSettings(t *testing.T) {
	src, dest := writeBackupTestVolume(t)
	if err := writeZip(dest, src, true); err != nil {
		t.Fatal(err)
	}
	r, err := zip.OpenReader(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	found := false
	for _, f := range r.File {
		if f.Name == "settings.yaml" {
			found = true
		}
	}
	if !found {
		t.Fatal("backup zip lost settings.yaml")
	}
}
