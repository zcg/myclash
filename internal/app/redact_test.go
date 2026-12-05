package app

import (
	"strings"
	"testing"
)

// Log files are what users paste into issues: subscription tokens and passwords
// must not survive in them.
func TestRedactLog(t *testing.T) {
	cases := map[string]string{
		`GET https://airport.example/sub?token=abc123&flag=clash`:       "abc123",
		`proxy-provider "xx" fetched https://u:p4ss@example.com/x.yaml`: "p4ss",
		`password=hunter2 host=x`:                                       "hunter2",
		`api-key=KEYVALUE`:                                              "KEYVALUE",
	}
	for in, needle := range cases {
		got := redactLog(in)
		if strings.Contains(got, needle) {
			t.Errorf("redactLog(%q) = %q, still contains %q", in, got, needle)
		}
	}
	// Non-secret text must pass through unchanged.
	plain := "TUN adapter myclash ready on 198.18.0.1"
	if redactLog(plain) != plain {
		t.Errorf("redactLog mangled a plain line: %q", redactLog(plain))
	}
}
