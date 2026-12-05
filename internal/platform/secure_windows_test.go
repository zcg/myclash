package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// The data directory carries the core's REST secret, subscription tokens and the
// WebDAV password. os.MkdirAll(0700) does not restrict access on Windows, so
// hardening has to replace the inherited DACL and must actually verify.
func TestHardenDataDirProtectsFiles(t *testing.T) {
	dir := t.TempDir()
	if err := HardenDataDirWithFiles(dir); err != nil {
		t.Skipf("cannot harden on this filesystem: %v", err)
	}
	if !IsSecurePath(dir) {
		t.Fatal("directory DACL is not protected after hardening")
	}
	for _, name := range []string{"instance.json", "profiles.yaml", "settings.yaml", "core.log"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := HardenDataDirWithFiles(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"instance.json", "profiles.yaml", "settings.yaml"} {
		if !IsSecurePath(filepath.Join(dir, name)) {
			t.Errorf("%s is still readable via an inherited ACE", name)
		}
	}
	// A non-sensitive file is allowed to keep its ACL (the log is useful to
	// share); only the credential-bearing names are forced.
	if IsSecurePath(filepath.Join(dir, "core.log")) {
		t.Log("core.log was hardened too; harmless")
	}
}
