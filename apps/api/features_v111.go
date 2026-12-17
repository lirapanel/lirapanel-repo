// SPDX-License-Identifier: AGPL-3.0-only
package main

// v1.1.1 installer core-feature flags for the two built-in panel
// features that have no packages: File Manager and Backups. The
// installer records LIRA_FEATURE_FILEMANAGER / LIRA_FEATURE_BACKUPS
// (1/0) in /etc/lirapanel/lirapanel.env; when a value is "0" the API
// refuses that feature's endpoints with a clear error instead of
// pretending the feature exists. Unset (older installs, demo) means
// enabled, so upgrades keep working exactly as before.

import "net/http"

// featureEnabled reports whether a built-in feature is on. Only an
// explicit "0" disables it.
func featureEnabled(envKey string) bool {
	return getenv(envKey) != "0"
}

func fileManagerEnabled() bool { return featureEnabled("LIRA_FEATURE_FILEMANAGER") }
func backupsEnabled() bool     { return featureEnabled("LIRA_FEATURE_BACKUPS") }

// requireFeature wraps a handler so a feature disabled at install
// time (--without-filemanager / --without-backups) is refused
// honestly, with the flag named, rather than silently working.
func requireFeature(envKey, label, flag string) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !featureEnabled(envKey) {
				writeError(w, r, http.StatusForbidden, "feature_disabled",
					label+" is disabled on this server (installed with "+flag+"). "+
						"Re-run the installer with --with-"+flag[len("--without-"):]+" to enable it.")
				return
			}
			next(w, r)
		}
	}
}
