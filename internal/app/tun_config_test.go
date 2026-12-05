package app

import (
	"strings"
	"testing"
)

// The name to clean up comes from the config the core will actually load, not
// from settings. An override script that replaces the tun block and drops
// `device` makes mihomo create its own default name; cleaning only the
// configured name left that adapter behind and the next start failed on it.
func TestTunDeviceNamesFromConfig(t *testing.T) {
	cases := []struct {
		name       string
		raw        string
		configured string
		want       []string
	}{
		{
			name:       "script dropped device: mihomo's default is not deletable",
			raw:        "tun:\n  enable: true\n  stack: mips\n",
			configured: "myclash",
			want:       []string{"myclash"},
		},
		{
			// A script may name the shared default, but that name belongs to
			// every sing-tun client, so it is never a deletion candidate.
			name:       "script set the shared default",
			raw:        "tun:\n  enable: true\n  device: Meta\n",
			configured: "myclash",
			want:       []string{"myclash"},
		},
		{
			name:       "app device survives: no duplicate Meta",
			raw:        "tun:\n  enable: true\n  device: myclash\n",
			configured: "myclash",
			want:       []string{"myclash"},
		},
		{
			name:       "tun disabled: only the configured name",
			raw:        "tun:\n  enable: false\n",
			configured: "myclash",
			want:       []string{"myclash"},
		},
		{
			name:       "no tun block at all",
			raw:        "rules:\n  - MATCH,DIRECT\n",
			configured: "myclash",
			want:       []string{"myclash"},
		},
		{
			name:       "unparseable config still cleans the configured name",
			raw:        "\tnot: [valid",
			configured: "myclash",
			want:       []string{"myclash"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := tunDeviceNamesFromConfig([]byte(c.raw), c.configured)
			if len(got) != len(c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			for i := range c.want {
				if got[i] != c.want[i] {
					t.Fatalf("got %v, want %v", got, c.want)
				}
			}
		})
	}
}

// The live adapter name must be cleaned up even when it differs from the
// configured one, and must never be duplicated.
func TestTunCleanupNamesPrefersLiveAdapter(t *testing.T) {
	a := newTestApp(t)
	a.tunDevice = "myclash"

	if got := a.tunCleanupNames(); len(got) != 1 || got[0] != "myclash" {
		t.Fatalf("before any observation: %v, want [myclash]", got)
	}

	a.rememberTUNAdapterName("Meta")
	got := a.tunCleanupNames()
	if len(got) != 1 || got[0] != "myclash" {
		t.Fatalf("after observing Meta: %v, want [myclash] (Meta is never deletable)", got)
	}

	// Observing the configured name must not produce a duplicate entry.
	a.rememberTUNAdapterName("myclash")
	got = a.tunCleanupNames()
	if len(got) != 1 || got[0] != "myclash" {
		t.Fatalf("after observing myclash: %v, want [myclash]", got)
	}

	// An empty observation is ignored rather than wiping the list.
	a.rememberTUNAdapterName("")
	if got := a.tunCleanupNames(); len(got) != 1 || got[0] != "myclash" {
		t.Fatalf("after empty observation: %v, want [myclash]", got)
	}
}

// A case-insensitive duplicate must not be cleaned twice.
func TestTunCleanupNamesDedupesCaseInsensitively(t *testing.T) {
	a := newTestApp(t)
	a.tunDevice = "myclash"
	a.rememberTUNAdapterName("MYCLASH")
	got := a.tunCleanupNames()
	if len(got) != 1 {
		t.Fatalf("got %v, want one entry", got)
	}
	if !strings.EqualFold(got[0], "myclash") {
		t.Fatalf("got %q, want myclash", got[0])
	}
}
