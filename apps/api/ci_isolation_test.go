// SPDX-License-Identifier: AGPL-3.0-only
package main

// CI isolation (v1.2.4): GitHub runners are non-root with a real
// public interface IP. Without this, tests could (a) try to mkdir
// /var/lib/lirapanel (permission denied), and (b) auto-detect the
// runner's real IP into IP Management, colliding with test IPs
// (409) and changing website-IP validation results (403 vs 400).
// Default every writable path to a temp dir and detection to empty;
// individual tests override rc20DetectIPs / env as needed.

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "lirapanel-test-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	defaults := map[string]string{
		"LIRA_CERT_DIR":          filepath.Join(dir, "certs"),
		"LIRA_APP_ROOT":          filepath.Join(dir, "apps"),
		"LIRA_BACKUP_DIR":        filepath.Join(dir, "backups"),
		"LIRA_DOCKER_STACK_ROOT": filepath.Join(dir, "docker-stacks"),
		"LIRAPANEL_STATE":        filepath.Join(dir, "state.json"),
		"LIRA_PLUGIN_DIR":        filepath.Join(dir, "plugins"),
		"LIRA_WEB_ROOT":          filepath.Join(dir, "www"),
	}
	for k, v := range defaults {
		if os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
	rc20DetectIPs = func() []detectedIP { return nil }
	os.Exit(m.Run())
}
