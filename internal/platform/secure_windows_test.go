package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// The DACL must grant the process token's user, not "the object's owner".
//
// OW resolves to whoever owns the object, and an object created by an elevated
// process is owned by BUILTIN\Administrators. Using OW locked the normal user out
// of their own data directory (and out of logs/): the app could read it only while
// elevated, and icacls showed "OWNER RIGHTS" instead of the user.
func TestHardenDataDirGrantsCurrentUser(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := HardenDataDirWithFiles(dir); err != nil {
		t.Skipf("cannot harden on this filesystem: %v", err)
	}
	if !IsSecurePath(dir) {
		t.Fatal("data directory DACL does not grant the current user")
	}
	if !IsSecurePath(logs) {
		t.Fatal("logs/ was not hardened (it is a subdirectory, not the top level)")
	}
	if !IsSecurePath(filepath.Join(dir, "instance.json")) {
		t.Fatal("instance.json was not hardened")
	}
	// And the user can still use the files afterwards.
	if _, err := os.ReadDir(dir); err != nil {
		t.Fatalf("current user cannot read the hardened directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "probe.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("current user cannot write to the hardened directory: %v", err)
	}
}
