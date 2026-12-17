// SPDX-License-Identifier: AGPL-3.0-only
package main

import "testing"

// v1.2.0: the installer success box prints Username: admin — that
// bare username must sign in as the super admin, the full admin
// email must keep working, and no other bare username may map.
func TestAdminUsernameLogin(t *testing.T) {
	h := testApp(t)
	if code, out := loginPw(t, h, "admin", DemoPassword); code != 200 {
		t.Fatalf("login as admin: got %d (%v)", code, out)
	}
	if code, out := loginPw(t, h, "ADMIN", DemoPassword); code != 200 {
		t.Fatalf("login as ADMIN: got %d (%v)", code, out)
	}
	if code, out := loginPw(t, h, "admin@lirapanel.local", DemoPassword); code != 200 {
		t.Fatalf("login as admin email: got %d (%v)", code, out)
	}
	if code, _ := loginPw(t, h, "admin", "wrong-password"); code != 401 {
		t.Fatalf("admin wrong password: got %d want 401", code)
	}
	if code, _ := loginPw(t, h, "customer", DemoPassword); code != 401 {
		t.Fatalf("bare customer username must not map: got %d want 401", code)
	}
}

// v1.2.0: LIRA_PANEL_HOSTNAME from the installer is applied once;
// a later in-panel change is not reverted by the stale env value,
// and a new installer hostname applies again.
func TestApplyInstallerPanelHostname(t *testing.T) {
	store := seedStore()
	t.Setenv("LIRA_PANEL_HOSTNAME", "Panel.Example.com")
	t.Setenv("LIRA_PANEL_HTTPS", "")
	applyInstallerPanelHostname(store)
	if got := store.Setting("panel_hostname"); got != "panel.example.com" {
		t.Fatalf("panel_hostname = %q, want panel.example.com", got)
	}
	// Admin changes it in the panel; restart with same env: kept.
	store.SetSetting("panel_hostname", "panel2.example.com")
	applyInstallerPanelHostname(store)
	if got := store.Setting("panel_hostname"); got != "panel2.example.com" {
		t.Fatalf("in-panel change reverted: panel_hostname = %q", got)
	}
	// New installer run with a different hostname + SSL issued.
	t.Setenv("LIRA_PANEL_HOSTNAME", "panel3.example.com")
	t.Setenv("LIRA_PANEL_HTTPS", "1")
	applyInstallerPanelHostname(store)
	if got := store.Setting("panel_hostname"); got != "panel3.example.com" {
		t.Fatalf("new installer hostname not applied: %q", got)
	}
	if got := store.Setting("panel_https"); got != "1" {
		t.Fatalf("panel_https = %q, want 1", got)
	}
	// Invalid env value is ignored, never stored.
	t.Setenv("LIRA_PANEL_HOSTNAME", "bad host!")
	applyInstallerPanelHostname(store)
	if got := store.Setting("panel_hostname"); got != "panel3.example.com" {
		t.Fatalf("invalid env hostname stored: %q", got)
	}
}
