package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// installGeoData seeds the core home with the GeoIP and GeoSite databases
// bundled next to the executable. Without them mihomo downloads the files on
// first start; that download has no deadline and can leave "starting the
// core" hanging on a blocked or slow network.
func installGeoData(userData string) error {
	coreDir := filepath.Join(userData, "core")
	if err := os.MkdirAll(coreDir, 0o700); err != nil {
		return err
	}
	for _, name := range []string{"geoip.metadb", "GeoSite.dat"} {
		dest := filepath.Join(coreDir, name)
		if st, err := os.Stat(dest); err == nil && st.Size() > 0 {
			continue
		}
		src := findBundled(userData, name)
		if src == "" {
			continue
		}
		if err := copyFile(src, dest); err != nil {
			return fmt.Errorf("install %s: %w", name, err)
		}
	}
	return nil
}

// findBundled looks for a file shipped with the app: next to the executable,
// in the platform resource directory, in the project's resources directory
// (development builds run from the repository), and in the user data dir.
func findBundled(userData, name string) string {
	exe, _ := os.Executable()
	exeDir := ""
	if exe != "" {
		exeDir = filepath.Dir(exe)
	}
	dirs := []string{
		exeDir,
		filepath.Join(exeDir, "resources"),
		"resources",
		filepath.Join(userData, "resources"),
		filepath.Join(userData, "geo"),
		".",
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, name)
		if st, err := os.Stat(candidate); err == nil && st.Size() > 0 {
			return candidate
		}
	}
	return ""
}

func copyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".rich-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, dest)
}
