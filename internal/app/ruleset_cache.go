package app

import (
	"crypto/md5"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// mihomo stores every http rule-provider under <home>/ruleset/<md5(url)>. A
// provider whose cache file is missing is downloaded synchronously while the
// core starts. On a blocked network that download stalls (the log fills with
// "[Provider] ... pull error: EOF"), the core never becomes ready, and the
// window looks frozen.
//
// Older versions of this app, and the subscription's own override script,
// downloaded the same rule sets to readable names like <home>/ruleset/google.mrs.
// Those files are already on disk. Renaming/copying them to the hash names
// mihomo expects turns "pull over the internet" into "read a local file".
func seedRuleProviderCache(home, runtimeConfig string) int {
	dir := filepath.Join(home, "ruleset")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	// Build a name → path index of the readable files once.
	names := make(map[string]string, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".mrs") {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), ".mrs")
		names[stem] = filepath.Join(dir, e.Name())
	}
	seeded := 0
	for _, url := range ruleProviderURLs(runtimeConfig) {
		name := ruleProviderName(url)
		if name == "" {
			continue
		}
		dst := filepath.Join(dir, md5StringHex(url))
		if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
			continue
		}
		src, ok := names[name]
		if !ok {
			continue
		}
		if seedCopyFile(src, dst) == nil {
			seeded++
		}
	}
	return seeded
}

// ruleProviderURLs extracts http(s) rule-provider URLs from the generated
// runtime YAML without a full YAML round-trip: the config can be large and this
// runs on every start.
func ruleProviderURLs(cfg string) []string {
	var urls []string
	for _, line := range strings.Split(cfg, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "url:") {
			continue
		}
		u := strings.TrimSpace(strings.TrimPrefix(line, "url:"))
		u = strings.Trim(u, `"'`)
		if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			urls = append(urls, u)
		}
	}
	return urls
}

// ruleProviderName maps a jsdelivr/bett-rules URL to the readable file name
// used in the ruleset directory: .../geo/geosite/google.mrs → google.
// apple@cn.mrs stays apple@cn so region variants keep their own cache.
func ruleProviderName(url string) string {
	url = strings.TrimSuffix(url, "/")
	i := strings.LastIndexByte(url, '/')
	if i < 0 || i == len(url)-1 {
		return ""
	}
	base := url[i+1:]
	if !strings.HasSuffix(base, ".mrs") {
		return ""
	}
	return strings.TrimSuffix(base, ".mrs")
}

func md5StringHex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func seedCopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".seed-*")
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
	return os.Rename(name, dst)
}
