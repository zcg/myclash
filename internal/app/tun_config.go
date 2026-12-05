package app

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// tunDeviceNamesFromConfig returns the adapter names the core may use for this
// config, in the order cleanup should try them.
//
// It matters because the app cannot assume its own setting survives: an override
// script runs after the app injects its fields and may replace the whole tun
// block. When that drops `device`, mihomo falls back to its own default name
// ("Meta"), so cleaning up only the configured name left the real adapter in
// place and the next start failed on it.
//
// The configured name is always included: if the config is unreadable, cleaning
// it is still better than cleaning nothing.
func tunDeviceNamesFromConfig(raw []byte, configured string) []string {
	names := make([]string, 0, 3)
	add := func(n string) {
		n = strings.TrimSpace(n)
		if n == "" {
			return
		}
		for _, existing := range names {
			if strings.EqualFold(existing, n) {
				return
			}
		}
		names = append(names, n)
	}

	var doc struct {
		TUN struct {
			Enable bool   `yaml:"enable"`
			Device string `yaml:"device"`
		} `yaml:"tun"`
	}
	if err := yaml.Unmarshal(raw, &doc); err == nil && doc.TUN.Enable {
		// An empty device means mihomo calculates a name itself, and on Windows
		// that is "Meta". It is deliberately not added: "Meta" belongs to every
		// sing-tun client, so it can be observed but never deleted. A script that
		// names it explicitly is dropped for the same reason.
		if device := strings.TrimSpace(doc.TUN.Device); device != tunDefaultName {
			add(device)
		}
	}
	add(configured)
	return names
}
