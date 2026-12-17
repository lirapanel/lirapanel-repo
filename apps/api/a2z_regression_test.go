// SPDX-License-Identifier: AGPL-3.0-only
package main

// A2Z backend regression tests (v1.2.3 local simulated run): bugs
// found by driving the real API process with stubbed system binaries.
//
//  1. Website creation ignored the selected PHP version (pool/service
//     always default) and accepted any php_version string, including
//     "9.9" and "../../etc" (stored, later joined into pool paths).
//  2. ApplySite rollback DELETED an existing site's vhost+pool when
//     e.g. a PHP switch hit a broken nginx config.
//  3. DNS zone/record creation left half-created store records (and
//     a rejected zone file) when named-checkzone failed; retry then
//     conflicted/duplicated.
//  4. Docker image validation lowercased before checking, so
//     NGINX:ALPINE passed and Docker rejected it later; registry
//     host:port images were refused.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setupPHP82 makes PHP 8.2 "installed" in the test provisioner's etc
// root (8.3 stays the default via PHPPoolDir/PHPService).
func setupPHP82(t *testing.T, a *app, root string) {
	t.Helper()
	etc := filepath.Join(root, "php")
	a.prov.cfg.PHPEtcRoot = etc
	for _, v := range []string{"8.2", "8.3"} {
		if err := os.MkdirAll(filepath.Join(etc, v, "fpm", "pool.d"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestA2ZCreateWebsiteHonoursPHPVersion(t *testing.T) {
	h, a, root := rc6App(t)
	setupPHP82(t, a, root)
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"php82.example.com","php_version":"8.2"}`)
	if code != http.StatusCreated {
		t.Fatalf("create php82 site: got %d, want 201: %v", code, out)
	}
	pool82 := filepath.Join(root, "php/8.2/fpm/pool.d/lirapanel-php82.example.com.conf")
	poolDefault := filepath.Join(root, "pool.d/lirapanel-php82.example.com.conf")
	if _, err := os.Stat(pool82); err != nil {
		t.Fatalf("pool must be in the 8.2 pool.d: %v", err)
	}
	if _, err := os.Stat(poolDefault); !os.IsNotExist(err) {
		t.Fatalf("pool must not be in the default pool.d (stat err=%v)", err)
	}
	if got := out["data"].(map[string]any)["php_version"]; got != "8.2" {
		t.Fatalf("record php_version = %v, want 8.2", got)
	}
}

func TestA2ZCreateWebsiteRejectsBadPHPVersion(t *testing.T) {
	h, a, root := rc6App(t)
	setupPHP82(t, a, root)
	admin := a.sessions.create("usr_admin")
	for _, tc := range []struct {
		domain, version string
		want            int
	}{
		{"php99.example.com", "9.9", http.StatusBadRequest},
		{"phpgarbage.example.com", "../../etc", http.StatusBadRequest},
		{"php85.example.com", "8.5", http.StatusConflict}, // valid format, not installed
	} {
		code, out := do(t, h, "POST", "/api/v1/websites", admin,
			`{"domain":"`+tc.domain+`","php_version":"`+tc.version+`"}`)
		if code != tc.want {
			t.Fatalf("create %s php %q: got %d, want %d: %v", tc.domain, tc.version, code, tc.want, out)
		}
		for _, s := range a.store.Websites() {
			if s.Domain == tc.domain {
				t.Fatalf("website record created for rejected php_version %q", tc.version)
			}
		}
		if _, err := os.Stat(filepath.Join(root,
			"sites-available/lirapanel-"+tc.domain+".conf")); !os.IsNotExist(err) {
			t.Fatalf("vhost created for rejected php_version %q", tc.version)
		}
	}
}

func TestA2ZFailedApplySitePreservesExistingVhostAndPool(t *testing.T) {
	h, a, root := rc6App(t)
	setupPHP82(t, a, root)
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"keep.example.com","php_version":"8.3"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	siteID := out["data"].(map[string]any)["id"].(string)
	vhostPath := filepath.Join(root, "sites-available/lirapanel-keep.example.com.conf")
	enabledPath := filepath.Join(root, "sites-enabled/lirapanel-keep.example.com.conf")
	poolPath := filepath.Join(root, "pool.d/lirapanel-keep.example.com.conf")
	vhostBefore, err := os.ReadFile(vhostPath)
	if err != nil {
		t.Fatal(err)
	}
	// Break nginx -t, then try to switch PHP version.
	bin := filepath.Join(root, "bin")
	nginxStub := filepath.Join(bin, "nginx-a2z-fail")
	if err := os.WriteFile(nginxStub, []byte(
		"#!/bin/sh\ncat >/dev/null\necho 'nginx: [emerg] unknown directive' >&2\nexit 1\n"),
		0o755); err != nil {
		t.Fatal(err)
	}
	a.prov.cfg.NginxBin = nginxStub
	code, out = do(t, h, "POST", "/api/v1/websites/"+siteID+"/php-version", admin,
		`{"version":"8.2"}`)
	if code < 400 {
		t.Fatalf("php switch with broken nginx: got %d, want error: %v", code, out)
	}
	vhostAfter, err := os.ReadFile(vhostPath)
	if err != nil {
		t.Fatalf("existing vhost deleted by failed apply: %v", err)
	}
	if string(vhostAfter) != string(vhostBefore) {
		t.Fatalf("existing vhost changed by failed apply:\nbefore:\n%s\nafter:\n%s", vhostBefore, vhostAfter)
	}
	if _, err := os.Lstat(enabledPath); err != nil {
		t.Fatalf("enabled link deleted by failed apply: %v", err)
	}
	if _, err := os.Stat(poolPath); err != nil {
		t.Fatalf("existing pool deleted by failed apply: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root,
		"php/8.2/fpm/pool.d/lirapanel-keep.example.com.conf")); !os.IsNotExist(err) {
		t.Fatalf("new-version pool left behind by failed apply (stat err=%v)", err)
	}
	site, _ := a.store.Website(siteID)
	if site.PHPVersion != "8.3" {
		t.Fatalf("record php_version = %q after failed switch, want 8.3", site.PHPVersion)
	}
}

func TestA2ZDNSCreateRollbackOnCheckzoneFailure(t *testing.T) {
	h, a, root := rc6App(t)
	a.prov.cfg.SkipServiceOps = false
	bin := filepath.Join(root, "bin")
	_ = os.MkdirAll(bin, 0o755)
	fail := filepath.Join(bin, "named-checkzone-fail")
	if err := os.WriteFile(fail, []byte("#!/bin/sh\ncat >/dev/null\necho rejected >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	okBin := stubBin(t, bin, "named-checkzone-ok", "echo OK")
	t.Setenv("LIRA_RNDC_BIN", stubBin(t, bin, "rndc", ""))
	admin := a.sessions.create("usr_admin")

	// Zone create with checkzone failing: error, no half zone, retry works.
	t.Setenv("LIRA_NAMED_CHECKZONE_BIN", fail)
	code, out := do(t, h, "POST", "/api/v1/dns/zones", admin, `{"domain":"failzone.example.com"}`)
	if code < 400 {
		t.Fatalf("zone create with failing checkzone: got %d: %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "bind/db.failzone.example.com")); !os.IsNotExist(err) {
		t.Fatalf("rejected zone file left on disk (stat err=%v)", err)
	}
	t.Setenv("LIRA_NAMED_CHECKZONE_BIN", okBin)
	code, out = do(t, h, "POST", "/api/v1/dns/zones", admin, `{"domain":"failzone.example.com"}`)
	if code != http.StatusCreated {
		t.Fatalf("zone retry after fix: got %d, want 201 (not 409): %v", code, out)
	}
	zoneID := out["data"].(map[string]any)["id"].(string)

	// Record create with checkzone failing: no record left, zone file
	// unchanged, retry creates exactly one.
	t.Setenv("LIRA_NAMED_CHECKZONE_BIN", fail)
	code, out = do(t, h, "POST", "/api/v1/dns/zones/"+zoneID+"/records", admin,
		`{"name":"willfail","type":"A","value":"203.0.113.12"}`)
	if code < 400 {
		t.Fatalf("record create with failing checkzone: got %d: %v", code, out)
	}
	zoneFile, _ := os.ReadFile(filepath.Join(root, "bind/db.failzone.example.com"))
	if strings.Contains(string(zoneFile), "willfail") {
		t.Fatalf("rejected record left in zone file:\n%s", zoneFile)
	}
	t.Setenv("LIRA_NAMED_CHECKZONE_BIN", okBin)
	code, out = do(t, h, "POST", "/api/v1/dns/zones/"+zoneID+"/records", admin,
		`{"name":"willfail","type":"A","value":"203.0.113.12"}`)
	if code != http.StatusCreated {
		t.Fatalf("record retry after fix: got %d: %v", code, out)
	}
	code, out = do(t, h, "GET", "/api/v1/dns/zones/"+zoneID+"/records?limit=100", admin, "")
	count := 0
	for _, item := range out["data"].([]any) {
		if item.(map[string]any)["fields"].(map[string]any)["name"] == "willfail" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("willfail records = %d, want exactly 1: %v", count, out)
	}
}

func TestA2ZDockerImageValidation(t *testing.T) {
	for _, good := range []string{
		"nginx", "nginx:alpine", "nginx:Latest", "ghcr.io/owner/image:1.2",
		"localhost:5000/myimage:latest", "myregistry.example.com:443/a/b:c",
		"wordpress:latest",
	} {
		if err := validateContainerSpec("ok", good, "", nil, nil); err != nil {
			t.Fatalf("valid image %q rejected: %v", good, err)
		}
	}
	for _, bad := range []string{
		"NGINX:ALPINE", "Nginx", "UPPER/repo:tag", "--privileged",
		"localhost:99999/myimage", "image:tag:extra", "image name",
	} {
		if err := validateContainerSpec("ok", bad, "", nil, nil); err == nil {
			t.Fatalf("invalid image %q accepted", bad)
		}
	}
}
