// SPDX-License-Identifier: AGPL-3.0-only
package main

import "testing"

// v1.2.4: cpu_percent is one shared cached sample — consecutive
// callers inside the sample window must see the identical value, so
// dashboard widgets and the health score cannot disagree.
func TestV122CPUPercentSharedSample(t *testing.T) {
	first := cpuPercent()
	for i := 0; i < 5; i++ {
		if got := cpuPercent(); got != first {
			t.Fatalf("cpuPercent call %d = %v, want shared sample %v", i, got, first)
		}
	}
	if first < 0 || first > 100 {
		t.Fatalf("cpuPercent out of range: %v", first)
	}
	m := collectMetrics()
	if m.CPUSampleWindowSeconds != int(cpuSampleWindow.Seconds()) {
		t.Fatalf("cpu_sample_window_seconds = %d, want %d",
			m.CPUSampleWindowSeconds, int(cpuSampleWindow.Seconds()))
	}
}

// v1.2.4: the public branding endpoint reports the same panel
// version constant as /system/versions, so login, sidebar, footer
// and Versions & Updates all display one version.
func TestV122BrandingReportsPanelVersion(t *testing.T) {
	h := testApp(t)
	code, out := do(t, h, "GET", "/api/v1/branding", "", "")
	if code != 200 {
		t.Fatalf("branding: code %d", code)
	}
	data, _ := out["data"].(map[string]any)
	if data["panel_version"] != version {
		t.Fatalf("branding panel_version = %v, want %q", data["panel_version"], version)
	}
	if version != "1.2.7" {
		t.Fatalf("version = %q, want 1.2.7", version)
	}
}
