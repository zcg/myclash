package config

import (
	"strings"
	"testing"
)

// TestMergeDeleteMissingPath documents the behaviour choice: a delete path that
// matches nothing is an error. Silently ignoring it used to ship a config the
// user believed was pruned, usually after a typo or an upstream rename.
func TestMergeDeleteMissingPath(t *testing.T) {
	base := []byte("dns:\n  enable: true\n")
	over := []byte("delete:\n  - dns.fallback\n")

	_, err := Merge(base, over)
	if err == nil {
		t.Fatal("expected an error for a delete path that matches nothing")
	}
	if !strings.Contains(err.Error(), "fallback") {
		t.Fatalf("error should name the missing path, got: %v", err)
	}
}

// TestMergeDeletePresentPathIsFine guards against the strict check breaking the
// normal case.
func TestMergeDeletePresentPathIsFine(t *testing.T) {
	base := []byte("dns:\n  enable: true\n  fallback: [1.1.1.1]\n")
	over := []byte("delete:\n  - dns.fallback\n")

	out, err := Merge(base, over)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if strings.Contains(string(out), "fallback") {
		t.Fatalf("fallback was not removed:\n%s", out)
	}
}

// TestMergeListOpsTargets pins the list-op target mapping. These eight keys are
// the whole contract; keep them exact.
func TestMergeListOpsTargets(t *testing.T) {
	cases := []struct {
		key    string
		target string
	}{
		{"prepend-rules", "rules"},
		{"append-rules", "rules"},
		{"prepend-proxies", "proxies"},
		{"append-proxies", "proxies"},
		{"prepend-proxy-groups", "proxy-groups"},
		{"append-proxy-groups", "proxy-groups"},
		{"prepend-listeners", "listeners"},
		{"append-listeners", "listeners"},
	}
	got := map[string]string{}
	for _, op := range listOps {
		got[op.key] = op.target
	}
	for _, tc := range cases {
		if got[tc.key] != tc.target {
			t.Errorf("%s -> %q, want %q", tc.key, got[tc.key], tc.target)
		}
	}
}

// TestMergeAppendRulesAppends checks the direction of the list ops, since
// prepend/append being swapped would be invisible in a set-based assertion.
func TestMergeAppendRulesAppends(t *testing.T) {
	base := []byte("rules:\n  - MATCH,DIRECT\n")
	over := []byte("append-rules:\n  - DOMAIN,x.example,DIRECT\n")

	out, err := Merge(base, over)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	s := string(out)
	iMatch := strings.Index(s, "MATCH,DIRECT")
	iDom := strings.Index(s, "DOMAIN,x.example,DIRECT")
	if iMatch < 0 || iDom < 0 {
		t.Fatalf("missing entries:\n%s", s)
	}
	if iDom < iMatch {
		t.Fatalf("append-rules put the new rule first:\n%s", s)
	}
}

// TestMergePrependRulesPrepends checks the other direction.
func TestMergePrependRulesPrepends(t *testing.T) {
	base := []byte("rules:\n  - MATCH,DIRECT\n")
	over := []byte("prepend-rules:\n  - DOMAIN,x.example,DIRECT\n")

	out, err := Merge(base, over)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	s := string(out)
	iMatch := strings.Index(s, "MATCH,DIRECT")
	iDom := strings.Index(s, "DOMAIN,x.example,DIRECT")
	if iMatch < 0 || iDom < 0 {
		t.Fatalf("missing entries:\n%s", s)
	}
	if iDom > iMatch {
		t.Fatalf("prepend-rules did not put the new rule first:\n%s", s)
	}
}
