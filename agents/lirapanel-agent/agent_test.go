// SPDX-License-Identifier: AGPL-3.0-only
package main

import "testing"

func TestCollectMetricsReal(t *testing.T) {
	m := CollectMetrics()
	if m.Hostname == "" || m.CPUCount < 1 || m.OS == "" {
		t.Fatalf("metrics look empty: %+v", m)
	}
}

func TestHeartbeatShape(t *testing.T) {
	h := BuildHeartbeat()
	if h.AgentVersion != version || len(h.Capabilities) == 0 {
		t.Fatalf("heartbeat: %+v", h)
	}
}

func TestRejectsArbitraryShell(t *testing.T) {
	for _, cmd := range []string{"shell.exec", "bash", "rm -rf /", "system.run"} {
		if r := Execute(cmd, nil); r.Status != "rejected" {
			t.Fatalf("command %q should be rejected, got %s", cmd, r.Status)
		}
	}
}

func TestRejectsShellMetacharsInArgs(t *testing.T) {
	r := Execute("website.provision", map[string]string{"domain": "x.com; rm -rf /"})
	if r.Status != "rejected" {
		t.Fatalf("shell metachars should be rejected, got %s", r.Status)
	}
	r = Execute("service.status", map[string]string{"service": "nginx && cat /etc/passwd"})
	if r.Status != "rejected" {
		t.Fatalf("injected service arg should be rejected, got %s", r.Status)
	}
}

func TestServiceAllowlist(t *testing.T) {
	if r := Execute("service.status", map[string]string{"service": "sshd"}); r.Status != "rejected" {
		t.Fatalf("non-allowlisted service should be rejected, got %s", r.Status)
	}
	if r := Execute("service.status", map[string]string{"service": "nginx"}); r.Status != "succeeded" {
		t.Fatalf("allowlisted service status should succeed, got %s", r.Status)
	}
}

func TestWebsiteProvisionValidation(t *testing.T) {
	if r := Execute("website.provision", map[string]string{"domain": "not a domain"}); r.Status != "rejected" {
		t.Fatalf("invalid domain should be rejected, got %s", r.Status)
	}
	if r := Execute("website.provision", map[string]string{"domain": "shop.example.com"}); r.Status != "not_implemented" {
		t.Fatalf("valid domain should be not_implemented in M1, got %s", r.Status)
	}
}

func TestMetricsCommand(t *testing.T) {
	if r := Execute("metrics.collect", nil); r.Status != "succeeded" {
		t.Fatalf("metrics.collect should succeed, got %s", r.Status)
	}
}
