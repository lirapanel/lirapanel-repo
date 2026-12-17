// SPDX-License-Identifier: AGPL-3.0-only
package main

import "strings"

// v1.2.0: installer panel hostname + "admin" username sign-in.
//
// The installer records the chosen panel hostname in the env file
// (LIRA_PANEL_HOSTNAME, from --hostname / the interactive prompt /
// the existing setting) and LIRA_PANEL_HTTPS=1 when a Let's Encrypt
// cert for it exists or was just issued. applyInstallerPanelHostname
// runs once at API start and applies a *changed* env hostname to the
// panel_hostname setting. The applied value is remembered in
// panel_hostname_env_applied, so a hostname the admin later changes
// inside the panel is never reverted by a restart with the old env
// value still present — only a new installer run with a different
// --hostname (a different env value) applies again.
func applyInstallerPanelHostname(store Store) {
	host := strings.ToLower(strings.TrimSpace(getenv("LIRA_PANEL_HOSTNAME")))
	if !validDomain(host) {
		return
	}
	if store.Setting("panel_hostname_env_applied") != host {
		store.SetSetting("panel_hostname", host)
		store.SetSetting("panel_hostname_env_applied", host)
		if getenv("LIRA_PANEL_HTTPS") != "1" {
			// New hostname without an installer-issued cert: any
			// previous hostname's HTTPS state must not carry over.
			store.SetSetting("panel_https", "")
			store.SetSetting("panel_status", "pending_dns")
		}
	}
	if getenv("LIRA_PANEL_HTTPS") == "1" && store.Setting("panel_hostname") == host {
		store.SetSetting("panel_https", "1")
		store.SetSetting("panel_status", "https_active")
	}
}

// resolveLoginUser maps a sign-in identifier to a user. The full
// login email always works; since v1.2.0 the bare username "admin"
// (what the installer success box prints) also works and maps to the
// super-admin account — the LIRAPANEL_ADMIN_EMAIL account when it
// exists, else the first super_admin. No other bare username is
// mapped, so customer/reseller local-parts can never collide.
func resolveLoginUser(store Store, ident string) (*User, bool) {
	if user, ok := store.UserByEmail(ident); ok {
		return user, true
	}
	if ident != "admin" {
		return nil, false
	}
	if email := strings.ToLower(strings.TrimSpace(getenv("LIRAPANEL_ADMIN_EMAIL"))); email != "" {
		if user, ok := store.UserByEmail(email); ok && user.Role == RoleSuperAdmin {
			return user, true
		}
	}
	for _, user := range store.Users() {
		if user.Role == RoleSuperAdmin {
			return user, true
		}
	}
	return nil, false
}
