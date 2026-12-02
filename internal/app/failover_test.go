package app

import (
	"testing"

	"myclash/internal/core"
)

// The effective node is nested: GLOBAL → 默认代理 → 手动选择 → 日本04.
// Probing only the first level is what made failover a no-op.
func TestActiveSelectorFollowsNestedChain(t *testing.T) {
	proxies := map[string]core.Proxy{
		"GLOBAL": {Now: "默认代理", All: []string{"默认代理", "手动选择"}},
		"默认代理":   {Now: "手动选择", All: []string{"手动选择", "自动选择"}},
		"手动选择":   {Now: "日本04", All: []string{"日本04", "美国01"}},
		"日本04":   {Type: "Trojan"},
		"自动选择":   {Type: "URLTest"},
	}
	group, node := activeSelector(proxies)
	if group != "手动选择" || node != "日本04" {
		t.Fatalf("activeSelector = (%q,%q), want (手动选择,日本04)", group, node)
	}
}

func TestActiveSelectorHandlesCycle(t *testing.T) {
	proxies := map[string]core.Proxy{
		"GLOBAL": {Now: "A", All: []string{"A"}},
		"A":      {Now: "GLOBAL", All: []string{"GLOBAL"}},
	}
	// Must terminate instead of looping.
	_, _ = activeSelector(proxies)
}

func TestActiveSelectorEmpty(t *testing.T) {
	if g, n := activeSelector(map[string]core.Proxy{}); g != "" || n != "" {
		t.Fatalf("empty map returned (%q,%q)", g, n)
	}
}
