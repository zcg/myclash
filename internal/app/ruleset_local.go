package app

import (
	"os"
	"path/filepath"
	"strings"
)

// pinLocalRuleProviders rewrites `type: http` rule-providers into `type: file`
// providers when the .mrs file is already on disk.
//
// Why not download instead: mihomo schedules a background pull for every http
// provider. On a blocked network each pull fails with
// "[Provider] ... pull error: EOF" every few seconds forever, flooding the log
// and wasting connections. Every mature Clash GUI pins rule sets locally when
// they are available; the file is already there, the URL adds nothing.
//
// Shape handled (both list and map forms):
//
//	rule-providers:
//	  google:
//	    type: http
//	    url: https://…/google.mrs
//
// A `path:` that the subscription script already wrote is kept: only `type`
// changes then, because a second `path` key is invalid YAML and was the reason
// an earlier attempt broke the whole config.
func pinLocalRuleProviders(cfg, rulesetDir string) string {
	lines := strings.Split(cfg, "\n")
	start, end := providerBlock(lines)
	if start < 0 {
		return cfg
	}

	// Split the block into entries: a line ending in ':' starts one, except
	// the "rule-providers:" header itself.
	type entry struct {
		start int
		lines []int
	}
	var entries []entry
	headerIndent := indentation(lines[start])
	cur := entry{start: -1}
	flush := func() {
		if cur.start >= 0 {
			entries = append(entries, cur)
		}
		cur = entry{start: -1}
	}
	for i := start + 1; i < end; i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		ind := indentation(line)
		if ind <= headerIndent {
			continue
		}
		if strings.HasSuffix(trimmed, ":") && !strings.HasPrefix(trimmed, "- ") {
			// A new provider name. Its fields are indented deeper.
			flush()
			cur.start = i
			continue
		}
		if cur.start >= 0 {
			cur.lines = append(cur.lines, i)
		}
	}
	flush()

	for _, e := range entries {
		nameIndent := indentation(lines[e.start])
		var typeLine, pathLine, urlLine = -1, -1, -1
		url := ""
		for _, i := range e.lines {
			if indentation(lines[i]) <= nameIndent {
				continue
			}
			trimmed := strings.TrimSpace(lines[i])
			switch {
			case strings.HasPrefix(trimmed, "type:"):
				if strings.Contains(trimmed, "http") {
					typeLine = i
				}
			case strings.HasPrefix(trimmed, "path:"):
				pathLine = i
			case strings.HasPrefix(trimmed, "url:"):
				urlLine = i
				url = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "url:")), `"'`)
			}
		}
		if typeLine < 0 || url == "" {
			continue
		}
		name := ruleProviderName(url)
		if name == "" {
			continue
		}
		local := localRuleSetPath(rulesetDir, url, name)
		if local == "" {
			continue
		}
		lines[typeLine] = strings.Replace(lines[typeLine], "http", "file", 1)
		if pathLine < 0 {
			// Reuse the url line so the entry keeps exactly one path key.
			indent := strings.Repeat(" ", indentation(lines[urlLine]))
			lines[urlLine] = indent + "path: " + yamlQuote(local)
		}
	}
	return strings.Join(lines, "\n")
}

// providerBlock returns the [start, end) line range of the rule-providers
// mapping, or (-1, -1) when it is absent.
func providerBlock(lines []string) (int, int) {
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "rule-providers:" {
			continue
		}
		base := indentation(line)
		end := len(lines)
		for j := i + 1; j < len(lines); j++ {
			t := strings.TrimSpace(lines[j])
			if t == "" {
				continue
			}
			if indentation(lines[j]) <= base {
				end = j
				break
			}
		}
		return i, end
	}
	return -1, -1
}

func indentation(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' {
			return i
		}
	}
	return len(s)
}

func yamlQuote(s string) string {
	// Windows paths contain backslashes and colons; single quotes are the YAML
	// way to keep them literal.
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// localRuleSetPath returns the on-disk .mrs for a provider URL, if any.
// mihomo names http caches by md5(url); readable <name>.mrs files are also
// accepted for sets seeded by older builds.
func localRuleSetPath(dir, url, name string) string {
	for _, c := range []string{
		filepath.Join(dir, md5StringHex(url)),
		filepath.Join(dir, name+".mrs"),
	} {
		if st, err := os.Stat(c); err == nil && !st.IsDir() && st.Size() > 0 {
			return c
		}
	}
	return ""
}
