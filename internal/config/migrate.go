package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// migrateLegacyScripts promotes an old per-profile override script to the
// global script when no global one exists yet.
//
// History: scripts used to be stored as overrides/<profileUID>.js, so switching
// subscriptions made the editor look empty — the script was still on disk but
// attached to the previous subscription, which is exactly the "覆写脚本一换机场
// 就丢了" complaint. The global script is the supported place now; migrating
// once means existing users keep their rules instead of having to paste them
// again, and the original file is left untouched so nothing is lost.
func (s *Store) migrateLegacyScripts() {
	globalPath := filepath.Join(s.dir, "overrides", "global.js")
	if _, err := os.Stat(globalPath); err == nil {
		return // the user already has a global script; never overwrite it
	}
	dir := filepath.Join(s.dir, "overrides")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	// Prefer the selected profile's script, then the most recently written one.
	selected := s.Selected()
	var best string
	var bestTime int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		uid := strings.TrimSuffix(name, ".js")
		if uid == name || uid == "global" {
			continue
		}
		if uid == selected && selected != "" {
			best = filepath.Join(dir, name)
			break
		}
		if info, err := e.Info(); err == nil && info.ModTime().UnixNano() > bestTime {
			best, bestTime = filepath.Join(dir, name), info.ModTime().UnixNano()
		}
	}
	if best == "" {
		return
	}
	data, err := os.ReadFile(best)
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		return
	}
	if err := os.WriteFile(globalPath, data, 0o600); err != nil {
		return
	}
	// Keep the per-profile copy too: it still applies after the global one, and
	// deleting a user file to "clean up" is not worth the risk.
	_ = errors.Is(err, os.ErrNotExist)
}
