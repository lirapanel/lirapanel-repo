// SPDX-License-Identifier: AGPL-3.0-only
package main

import "testing"

// A2Z regression: agent cpu_percent was load1/cpu_count*100 (load is
// a queue length, not utilisation) and disk_percent was computed
// from truncated whole-GB fields. Metrics now carry real sampled
// percents, and the heartbeat payload reports those same figures.
func TestA2ZMetricsPercents(t *testing.T) {
	m := CollectMetrics()
	if m.CPUPercent < 0 || m.CPUPercent > 100 {
		t.Fatalf("cpu_percent out of range: %v", m.CPUPercent)
	}
	if m.MemoryPercent < 0 || m.MemoryPercent > 100 {
		t.Fatalf("memory_percent out of range: %v", m.MemoryPercent)
	}
	if m.DiskPercent < 0 || m.DiskPercent > 100 {
		t.Fatalf("disk_percent out of range: %v", m.DiskPercent)
	}
	p := heartbeatPayload()
	for _, k := range []string{"cpu_percent", "memory_percent", "disk_percent"} {
		v, ok := p[k].(float64)
		if !ok || v < 0 || v > 100 {
			t.Fatalf("heartbeat %s = %v, want percent in [0,100]", k, p[k])
		}
	}
	if p["agent_version"] != version {
		t.Fatalf("heartbeat agent_version = %v, want %q", p["agent_version"], version)
	}
}
