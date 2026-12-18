// SPDX-License-Identifier: AGPL-3.0-only
package main

import "testing"

// rc2 rename: LIRA_* primary, VELO_* fallback; legacy unit names map
// to the lirapanel-* units; version is 1.2.8.
func TestRC2AgentEnvFallbackAndVersion(t *testing.T) {
	t.Setenv("VELO_PANEL_URL", "https://old.example.com")
	t.Setenv("LIRA_PANEL_URL", "")
	if got := getenv("LIRA_PANEL_URL"); got != "https://old.example.com" {
		t.Fatalf("legacy fallback: %q", got)
	}
	t.Setenv("LIRA_PANEL_URL", "https://new.example.com")
	if got := getenv("LIRA_PANEL_URL"); got != "https://new.example.com" {
		t.Fatalf("primary must win: %q", got)
	}
	if version != "1.2.8" {
		t.Fatalf("version = %q", version)
	}
	if legacyServiceUnit("velopanel-api") != "lirapanel-api" ||
		legacyServiceUnit("velopanel-agent") != "lirapanel-agent" ||
		legacyServiceUnit("nginx") != "nginx" {
		t.Fatal("legacy unit mapping wrong")
	}
	if r := Execute("service.status", map[string]string{"service": "velopanel-api"}); r.Status != "succeeded" {
		t.Fatalf("legacy service name should be accepted+mapped, got %s", r.Status)
	}
}
