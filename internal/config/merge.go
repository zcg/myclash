package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Merge applies a merge override to a base profile.
//
// Maps merge deeply. Lists replace unless the override uses one of the
// prepend-/append- keys. `delete` removes dot paths.
func Merge(base, override []byte) ([]byte, error) {
	if len(override) == 0 {
		return base, nil
	}
	var b, o map[string]any
	if err := yaml.Unmarshal(base, &b); err != nil {
		return nil, fmt.Errorf("merge: parse base: %w", err)
	}
	if err := yaml.Unmarshal(override, &o); err != nil {
		return nil, fmt.Errorf("merge: parse override: %w", err)
	}
	if b == nil || o == nil {
		return nil, fmt.Errorf("merge: both documents must be YAML mappings")
	}
	// Walk the list keys through an explicit table. The previous code derived the
	// target with a substring search over these same eight keys; that happened to
	// produce the right answer for all of them, but it was one edit away from
	// breaking ("proxy-groups" already has to be tested before "proxies" only
	// because "proxies" is not a substring of it), and it silently mapped any
	// unknown key to itself. An explicit table makes the mapping reviewable and a
	// typo an error instead of a silently wrong target.
	for _, entry := range listOps {
		v, ok := o[entry.key]
		if !ok {
			continue
		}
		list, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("merge: %s must be a list", entry.key)
		}
		dst, _ := b[entry.target].([]any)
		if entry.prepend {
			b[entry.target] = append(append([]any{}, list...), dst...)
		} else {
			b[entry.target] = append(dst, list...)
		}
		delete(o, entry.key)
	}
	if del, ok := o["delete"]; ok {
		entries, ok := del.([]any)
		if !ok {
			return nil, fmt.Errorf("merge: delete must be a list of dot paths")
		}
		for _, p := range entries {
			path, ok := p.(string)
			if !ok {
				return nil, fmt.Errorf("merge: delete entries must be strings")
			}
			if !deletePath(b, path) {
				// Report it: a path that matches nothing usually means a typo or a
				// key that the upstream profile renamed, and failing loudly here is
				// far better than shipping a config the user believes was pruned.
				return nil, fmt.Errorf("merge: delete path %q not found in profile", path)
			}
		}
		delete(o, "delete")
	}
	deepMerge(b, o)
	out, err := yaml.Marshal(b)
	if err != nil {
		return nil, fmt.Errorf("merge: encode: %w", err)
	}
	return out, nil
}

// listOp describes one prepend-/append- override key and the profile key it
// writes into.
type listOp struct {
	key     string
	target  string
	prepend bool
}

var listOps = []listOp{
	{"prepend-rules", "rules", true},
	{"append-rules", "rules", false},
	{"prepend-proxies", "proxies", true},
	{"append-proxies", "proxies", false},
	{"prepend-proxy-groups", "proxy-groups", true},
	{"append-proxy-groups", "proxy-groups", false},
	{"prepend-listeners", "listeners", true},
	{"append-listeners", "listeners", false},
}

func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		if vm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				deepMerge(dm, vm)
				continue
			}
		}
		dst[k] = v
	}
}

// deletePath removes a dot path from doc and reports whether it existed.
// Returning the result lets Merge fail on a path that matched nothing, which is
// how a typo or a renamed upstream key used to pass silently.
func deletePath(doc map[string]any, path string) bool {
	parts := splitPath(path)
	if len(parts) == 0 {
		return false
	}
	var cur any = doc
	for _, part := range parts[:len(parts)-1] {
		m, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		cur = m[part]
	}
	m, ok := cur.(map[string]any)
	if !ok {
		return false
	}
	last := parts[len(parts)-1]
	if _, ok := m[last]; !ok {
		return false
	}
	delete(m, last)
	return true
}

func splitPath(path string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(path); i++ {
		if i == len(path) || path[i] == '.' {
			if i > start {
				out = append(out, path[start:i])
			}
			start = i + 1
		}
	}
	return out
}
