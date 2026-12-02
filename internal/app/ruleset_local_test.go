package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// pinLocalRuleProviders must never produce duplicate keys. That was the bug
// that made the core fail to parse its config after pinning rule sets.
func TestPinLocalRuleProvidersNoDuplicateKeys(t *testing.T) {
	dir := t.TempDir()
	// The file the provider will be pinned to must exist.
	local := filepath.Join(dir, md5StringHex("https://example.com/geo/google.mrs"))
	if err := os.WriteFile(local, []byte("fake"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := `mode: rule
rule-providers:
  google:
    type: http
    behavior: domain
    format: mrs
    interval: 86400
    url: https://example.com/geo/google.mrs
    path: ./ruleset/google.mrs
`
	out := pinLocalRuleProviders(cfg, dir)
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("pinned config is not valid YAML: %v\n%s", err, out)
	}
	if strings.Contains(out, "type: http") {
		t.Fatalf("provider still downloads:\n%s", out)
	}
	if strings.Count(out, "path:") != 1 {
		t.Fatalf("expected exactly one path key:\n%s", out)
	}
}

func TestPinLocalRuleProvidersSkipsMissingFiles(t *testing.T) {
	dir := t.TempDir()
	cfg := "rule-providers:\n  x:\n    type: http\n    url: https://example.com/missing.mrs\n"
	if got := pinLocalRuleProviders(cfg, dir); got != cfg {
		t.Fatalf("config changed without a local file:\n%s", got)
	}
}

// The real subscription script writes url/type/path in its own order; the
// rewrite must still yield a single path key and a file provider.
func TestPinLocalRuleProvidersRealOrder(t *testing.T) {
	dir := t.TempDir()
	url := "https://fastly.jsdelivr.net/gh/appshubcc/bett-rules@meta/geo/geosite/google.mrs"
	if err := os.WriteFile(filepath.Join(dir, md5StringHex(url)), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := `rule-providers:
  google:
    behavior: domain
    format: mrs
    interval: 86400
    type: http
    url: ` + url + `
  apple:
    type: http
    url: https://example.com/apple.mrs
`
	out := pinLocalRuleProviders(cfg, dir)
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("invalid YAML: %v\n%s", err, out)
	}
	providers := doc["rule-providers"].(map[string]any)
	g := providers["google"].(map[string]any)
	if g["type"] != "file" {
		t.Fatalf("google type = %v\n%s", g["type"], out)
	}
	if _, ok := g["path"]; !ok {
		t.Fatalf("google has no path:\n%s", out)
	}
	// The provider without a local file must be untouched.
	if providers["apple"].(map[string]any)["type"] != "http" {
		t.Fatalf("apple was changed without a local file:\n%s", out)
	}
}
