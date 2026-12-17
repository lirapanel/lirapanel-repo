// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.7.0 tests: branding, API tokens+scopes, sessions, mail logs/
// deliverability helpers, rate limit, webmail config, resource usage,
// integrity/malware/modsecurity honesty, app limits, marketplace recipes
// with fixtures (drupal tar.gz, nextcloud zip, ghost stub docker).

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func doJSON(t *testing.T, h http.Handler, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	raw := ""
	if body != nil {
		b, _ := json.Marshal(body)
		raw = string(b)
	}
	return do(t, h, method, path, token, raw)
}

func TestBrandingGlobalAndReseller(t *testing.T) {
	h, a, _ := testAppV5(t)
	admin := a.sessions.create("usr_admin")
	code, out := doJSON(t, h, "GET", "/api/v1/branding", "", nil)
	if code != 200 || out["data"].(map[string]any)["panel_name"] == "" {
		t.Fatalf("public branding %d %v", code, out)
	}
	code, _ = doJSON(t, h, "PUT", "/api/v1/branding", admin, map[string]any{
		"panel_name": "AcmeHost", "primary_color": "#112233", "login_message": "Welcome"})
	if code != 200 {
		t.Fatalf("put branding %d", code)
	}
	code, out = doJSON(t, h, "GET", "/api/v1/branding/effective", admin, nil)
	if out["data"].(map[string]any)["panel_name"] != "AcmeHost" {
		t.Fatalf("effective branding %v", out)
	}
	code, _ = doJSON(t, h, "PUT", "/api/v1/branding", admin, map[string]any{"primary_color": "red"})
	if code != 400 {
		t.Fatalf("bad color should 400, got %d", code)
	}
	// reseller override
	reseller := a.sessions.create("usr_reseller")
	code, _ = doJSON(t, h, "PUT", "/api/v1/branding/reseller", reseller, map[string]any{"panel_name": "ResellerBrand"})
	if code != 200 {
		t.Fatalf("reseller branding %d", code)
	}
	_, out = doJSON(t, h, "GET", "/api/v1/branding/effective", reseller, nil)
	if out["data"].(map[string]any)["panel_name"] != "ResellerBrand" {
		t.Fatalf("reseller effective %v", out)
	}
}

func TestAPITokensScopes(t *testing.T) {
	h, a, _ := testAppV5(t)
	admin := a.sessions.create("usr_admin")
	code, out := doJSON(t, h, "POST", "/api/v1/api-tokens", admin, map[string]any{
		"name": "cli", "scopes": []string{"read", "websites"}})
	if code != 201 {
		t.Fatalf("create token %d %v", code, out)
	}
	token, _ := out["token"].(string)
	if !strings.HasPrefix(token, "lpat_") {
		t.Fatalf("token format %q", token)
	}
	// list must not leak hash/plain
	_, out = doJSON(t, h, "GET", "/api/v1/api-tokens", admin, nil)
	raw := out["data"].([]any)[0].(map[string]any)
	if _, leaked := raw["fields"].(map[string]any)["token_hash"]; leaked {
		t.Fatal("token_hash leaked in list")
	}
	// read works, website create allowed by scope (demo may 201/503 but not 403 scope)
	code, _ = doJSON(t, h, "GET", "/api/v1/websites", token, nil)
	if code != 200 {
		t.Fatalf("token read websites %d", code)
	}
	code, out = doJSON(t, h, "POST", "/api/v1/backups", token, map[string]any{"website_id": "x"})
	if code != 403 {
		t.Fatalf("token without backups scope should 403, got %d %v", code, out)
	}
	// revoke
	id := raw["id"].(string)
	code, _ = doJSON(t, h, "DELETE", "/api/v1/api-tokens/"+id, admin, nil)
	if code != 200 {
		t.Fatalf("revoke %d", code)
	}
	code, _ = doJSON(t, h, "GET", "/api/v1/websites", token, nil)
	if code != 401 {
		t.Fatalf("revoked token should 401, got %d", code)
	}
	if scopeAllows([]string{"read"}, "POST", "/api/v1/websites") {
		t.Fatal("read scope must not write")
	}
}

func TestSessionsListRevoke(t *testing.T) {
	h, a, _ := testAppV5(t)
	t1 := a.sessions.createWithMeta("usr_admin", "1.2.3.4", "TestBrowser")
	t2 := a.sessions.createWithMeta("usr_admin", "5.6.7.8", "Other")
	code, out := doJSON(t, h, "GET", "/api/v1/auth/sessions", t1, nil)
	if code != 200 || len(out["data"].([]any)) < 2 {
		t.Fatalf("sessions %d %v", code, out)
	}
	code, _ = doJSON(t, h, "POST", "/api/v1/auth/sessions/revoke-others", t1, nil)
	if code != 200 {
		t.Fatalf("revoke others %d", code)
	}
	code, _ = doJSON(t, h, "GET", "/api/v1/auth/me", t2, nil)
	if code != 401 {
		t.Fatalf("other session should be revoked, got %d", code)
	}
	code, _ = doJSON(t, h, "GET", "/api/v1/auth/me", t1, nil)
	if code != 200 {
		t.Fatalf("current session kept, got %d", code)
	}
}

func TestMailLogsRateLimitWebmail(t *testing.T) {
	h, a, _ := testAppV5(t)
	admin := a.sessions.create("usr_admin")
	dir := t.TempDir()
	logPath := filepath.Join(dir, "mail.log")
	_ = os.WriteFile(logPath, []byte("postfix: delivered to a@example.com\npostfix: bounced b@example.com\n"), 0o644)
	t.Setenv("LIRA_MAIL_LOG", logPath)
	code, out := doJSON(t, h, "GET", "/api/v1/mail/logs?q=bounced", admin, nil)
	if code != 200 || len(out["data"].([]any)) != 1 {
		t.Fatalf("mail logs %d %v", code, out)
	}
	code, _ = doJSON(t, h, "PUT", "/api/v1/mail/rate-limit", admin, map[string]any{"messages_per_hour": 50})
	if code != 200 || a.store.Setting("mail.rate_per_hour") != "50" {
		t.Fatalf("rate limit %d", code)
	}
	code, out = doJSON(t, h, "POST", "/api/v1/mail/webmail/config", admin, map[string]any{"domain": "webmail.example.com"})
	if code != 200 {
		t.Fatalf("webmail config %d %v", code, out)
	}
	_, out = doJSON(t, h, "GET", "/api/v1/mail/webmail", admin, nil)
	if out["data"].(map[string]any)["domain"] != "webmail.example.com" {
		t.Fatalf("webmail status %v", out)
	}
	// deliverability validation (no network assertion on results)
	code, _ = doJSON(t, h, "GET", "/api/v1/mail/deliverability?domain=bad", admin, nil)
	if code != 400 {
		t.Fatalf("deliverability bad domain %d", code)
	}
}

func TestSecurityV2HonestyAndUsage(t *testing.T) {
	h, a, _ := testAppV5(t)
	admin := a.sessions.create("usr_admin")
	code, out := doJSON(t, h, "GET", "/api/v1/security/integrity", admin, nil)
	if code != 200 || len(out["data"].([]any)) != 3 {
		t.Fatalf("integrity %d %v", code, out)
	}
	t.Setenv("LIRA_CLAMSCAN_BIN", "lirapanel-no-such-clamscan")
	sites := a.store.Websites()
	if len(sites) > 0 {
		code, out = doJSON(t, h, "POST", "/api/v1/security/malware-scan", admin, map[string]any{"website_id": sites[0].ID})
		if code != 501 {
			t.Fatalf("malware scan without clamav should 501 honest, got %d %v", code, out)
		}
	}
	code, out = doJSON(t, h, "GET", "/api/v1/security/modsecurity", admin, nil)
	if code != 200 {
		t.Fatalf("modsecurity %d %v", code, out)
	}
	code, out = doJSON(t, h, "GET", "/api/v1/resources/usage", admin, nil)
	if code != 200 {
		t.Fatalf("usage %d %v", code, out)
	}
}

func TestAppLimitsUnit(t *testing.T) {
	if _, _, _, err := appLimits(5, 512, 128); err == nil {
		t.Fatal("cpu too low should fail")
	}
	cpu, mem, tasks, err := appLimits(0, 0, 0)
	if err != nil || cpu != 100 || mem != 512 || tasks != 128 {
		t.Fatalf("defaults %d %d %d %v", cpu, mem, tasks, err)
	}
	p := &Provisioner{cfg: ProvConfig{}}
	unit, err := p.appUnit(AppSpec{Slug: "x1", Name: "X", Domain: "x.example.com", Runtime: "node",
		Port: 3000, StartPreset: "node-server", CPUPercent: 50, MemoryMB: 256, TasksMax: 64})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"CPUQuota=50%", "MemoryMax=256M", "TasksMax=64"} {
		if !strings.Contains(unit, want) {
			t.Fatalf("unit missing %s:\n%s", want, unit)
		}
	}
}

func makeTarGz(t *testing.T, files map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pkg.tar.gz")
	f, _ := os.Create(path)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))})
		_, _ = tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	f.Close()
	return path
}
func makeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pkg.zip")
	f, _ := os.Create(path)
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	zw.Close()
	f.Close()
	return path
}

func TestMarketplaceV7RecipesFixtures(t *testing.T) {
	// catalog ready states
	for _, id := range []string{"drupal", "nextcloud", "ghost"} {
		r, ok := recipeByID(id)
		if !ok || r.Status != "ready" {
			t.Fatalf("%s should be ready: %+v", id, r)
		}
	}
	// fixture HTTP servers for drupal/nextcloud downloads
	drupalPkg := makeTarGz(t, map[string]string{
		"drupal-11.0/index.php": "<?php // drupal", "drupal-11.0/sites/default/default.settings.php": "<?php"})
	nextPkg := makeZip(t, map[string]string{
		"nextcloud/index.php": "<?php // nc", "nextcloud/config/.keep": ""})
	serve := func(path string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, path)
		}))
	}
	ds, ns := serve(drupalPkg), serve(nextPkg)
	defer ds.Close()
	defer ns.Close()

	root := t.TempDir()
	prov := &Provisioner{cfg: ProvConfig{WebRoot: filepath.Join(root, "www"),
		NginxAvailable: filepath.Join(root, "sites-available"), NginxEnabled: filepath.Join(root, "sites-enabled"),
		PHPSock: "/run/php/php8.3-fpm.sock", SkipServiceOps: true}}
	for _, tc := range []struct{ id, url, marker string }{
		{"drupal", ds.URL + "/drupal.tar.gz", "sites/default/settings.php"},
		{"nextcloud", ns.URL + "/nextcloud.zip", "config/config.php"},
	} {
		recipe, _ := recipeByID(tc.id)
		recipe.URL = tc.url
		domain := tc.id + ".example.com"
		_ = os.MkdirAll(prov.docRoot(domain), 0o755)
		note, err := prov.InstallAppRecipe(context.Background(), recipe, domain, "db1", "db1_u", "secretpw")
		if err != nil {
			t.Fatalf("%s install: %v", tc.id, err)
		}
		if note == "" {
			t.Fatalf("%s empty note", tc.id)
		}
		data, err := os.ReadFile(filepath.Join(prov.docRoot(domain), tc.marker))
		if err != nil || !strings.Contains(string(data), "db1") {
			t.Fatalf("%s marker %s err=%v data=%s", tc.id, tc.marker, err, data)
		}
		if _, err := os.Stat(filepath.Join(prov.docRoot(domain), "index.php")); err != nil {
			t.Fatalf("%s index missing: %v", tc.id, err)
		}
	}
	// Ghost with stub docker
	binDir := t.TempDir()
	stub := filepath.Join(binDir, "docker")
	_ = os.WriteFile(stub, []byte("#!/bin/sh\nif [ \"$1\" = \"info\" ]; then echo ok; exit 0; fi\necho container-id-123\n"), 0o755)
	t.Setenv("LIRA_DOCKER_BIN", stub)
	recipe, _ := recipeByID("ghost")
	_ = os.MkdirAll(prov.cfg.NginxAvailable, 0o755)
	note, err := prov.InstallAppRecipe(context.Background(), recipe, "blog.example.com", "", "", "")
	if err != nil {
		t.Fatalf("ghost install: %v", err)
	}
	if !strings.Contains(note, "Ghost container") {
		t.Fatalf("ghost note %q", note)
	}
	vhost, _ := os.ReadFile(filepath.Join(prov.cfg.NginxAvailable, "lirapanel-blog.example.com.conf"))
	if !strings.Contains(string(vhost), "proxy_pass http://127.0.0.1:") {
		t.Fatalf("ghost vhost %s", vhost)
	}
}
