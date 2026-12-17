// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loginPw(t *testing.T, h http.Handler, email, pw string) (int, map[string]any) {
	t.Helper()
	return do(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"`+email+`","password":"`+pw+`"}`)
}

func TestAccountsPlansQuotaAndIsolation(t *testing.T) {
	h := testApp(t)
	admin := login(t, h, "admin@lirapanel.local")
	// Starter plan allows 1 website.
	code, out := do(t, h, "POST", "/api/v1/accounts", admin,
		`{"name":"Cust One","email":"one@example.com","password":"Customer!123","role":"customer","plan_id":"plan_starter"}`)
	if code != 201 {
		t.Fatalf("create customer: %d %v", code, out)
	}
	cust1 := out["data"].(map[string]any)["id"].(string)
	code, out = do(t, h, "POST", "/api/v1/accounts", admin,
		`{"name":"Cust Two","email":"two@example.com","password":"Customer!234","role":"customer","plan_id":"plan_growth"}`)
	if code != 201 {
		t.Fatalf("create customer2: %d %v", code, out)
	}
	// Assign website to cust1, second exceeds quota.
	code, out = do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"one.example.com","owner_id":"`+cust1+`"}`)
	if code != 201 {
		t.Fatalf("website for cust1: %d %v", code, out)
	}
	siteID := out["data"].(map[string]any)["id"].(string)
	code, out = do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"one2.example.com","owner_id":"`+cust1+`"}`)
	if code != http.StatusForbidden {
		t.Fatalf("quota should block 2nd website, got %d %v", code, out)
	}
	// Isolation: cust2 cannot see cust1 site; cust1 can.
	_, l2 := loginPw(t, h, "two@example.com", "Customer!234")
	tok2 := l2["token"].(string)
	code, _ = do(t, h, "GET", "/api/v1/websites/"+siteID, tok2, "")
	if code != 404 {
		t.Fatalf("cust2 seeing cust1 site: got %d want 404", code)
	}
	code, out = do(t, h, "GET", "/api/v1/websites", tok2, "")
	if code != 200 || out["total"].(float64) != 0 {
		t.Fatalf("cust2 website list should be empty: %d %v", code, out)
	}
	_, l1 := loginPw(t, h, "one@example.com", "Customer!123")
	code, _ = do(t, h, "GET", "/api/v1/websites/"+siteID, l1["token"].(string), "")
	if code != 200 {
		t.Fatalf("cust1 own site: %d", code)
	}
	// Database quota (starter = 2) + ownership.
	for _, n := range []string{"one_db1", "one_db2"} {
		code, out = do(t, h, "POST", "/api/v1/databases", admin,
			`{"name":"`+n+`","username":"`+n+`_u","owner_id":"`+cust1+`"}`)
		if code != 201 {
			t.Fatalf("db %s: %d %v", n, code, out)
		}
	}
	code, _ = do(t, h, "POST", "/api/v1/databases", admin,
		`{"name":"one_db3","username":"one_db3_u","owner_id":"`+cust1+`"}`)
	if code != http.StatusForbidden {
		t.Fatalf("db quota: got %d want 403", code)
	}
	// Suspend customer: login blocked, site suspended.
	code, _ = do(t, h, "POST", "/api/v1/accounts/"+cust1+"/suspend", admin, "")
	if code != 200 {
		t.Fatalf("suspend: %d", code)
	}
	code, _ = loginPw(t, h, "one@example.com", "Customer!123")
	if code != http.StatusForbidden {
		t.Fatalf("suspended login: got %d want 403", code)
	}
	code, out = do(t, h, "GET", "/api/v1/websites/"+siteID, admin, "")
	if out["data"].(map[string]any)["status"] != "suspended" {
		t.Fatalf("site should be suspended: %v", out)
	}
	code, _ = do(t, h, "POST", "/api/v1/accounts/"+cust1+"/activate", admin, "")
	if code != 200 {
		t.Fatalf("activate: %d", code)
	}
	code, _ = loginPw(t, h, "one@example.com", "Customer!123")
	if code != 200 {
		t.Fatalf("login after activate: %d", code)
	}
}

func TestResellerCreatesOnlyOwnCustomers(t *testing.T) {
	h := testApp(t)
	reseller := login(t, h, "reseller@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/accounts", reseller,
		`{"name":"Sub Cust","email":"sub@example.com","password":"Customer!999","role":"customer"}`)
	if code != 201 {
		t.Fatalf("reseller create customer: %d %v", code, out)
	}
	if out["data"].(map[string]any)["parent_id"] != "usr_reseller" {
		t.Fatalf("parent_id wrong: %v", out)
	}
	code, _ = do(t, h, "POST", "/api/v1/accounts", reseller,
		`{"name":"Bad","email":"bad@example.com","password":"Customer!999","role":"reseller"}`)
	if code != http.StatusForbidden {
		t.Fatalf("reseller creating reseller: got %d want 403", code)
	}
	code, out = do(t, h, "GET", "/api/v1/accounts", reseller, "")
	// self + own customer only (not admin/demo customer)
	if out["total"].(float64) != 2 {
		t.Fatalf("reseller accounts total=%v want 2 (%v)", out["total"], out)
	}
}

func TestPasswordChangeAndForcedFlag(t *testing.T) {
	h := testApp(t)
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/accounts", admin,
		`{"name":"Gen","email":"gen@example.com","role":"customer"}`)
	if code != 201 || out["generated_password"] == nil {
		t.Fatalf("generated pw account: %d %v", code, out)
	}
	gen := out["generated_password"].(string)
	code, l := loginPw(t, h, "gen@example.com", gen)
	if code != 200 || l["must_change_password"] != true {
		t.Fatalf("must_change flag: %d %v", code, l)
	}
	tok := l["token"].(string)
	code, _ = do(t, h, "POST", "/api/v1/auth/change-password", tok,
		`{"current_password":"wrong","new_password":"NewPass!1234"}`)
	if code != 401 {
		t.Fatalf("wrong current: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/auth/change-password", tok,
		`{"current_password":"`+gen+`","new_password":"NewPass!1234"}`)
	if code != 200 {
		t.Fatalf("change pw: %d", code)
	}
	code, l = loginPw(t, h, "gen@example.com", "NewPass!1234")
	if code != 200 || l["must_change_password"] == true {
		t.Fatalf("login new pw: %d %v", code, l)
	}
}

func TestDomainsSubdomainAliasRedirect(t *testing.T) {
	p, root := testProvisioner(t)
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), prov: p}
	h := a.routes()
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/websites", admin, `{"domain":"main.example.com"}`)
	if code != 201 {
		t.Fatalf("create main: %d %v", code, out)
	}
	id := out["data"].(map[string]any)["id"].(string)
	code, out = do(t, h, "POST", "/api/v1/websites/"+id+"/subdomains", admin, `{"subdomain":"blog"}`)
	if code != 201 || out["data"].(map[string]any)["domain"] != "blog.main.example.com" {
		t.Fatalf("subdomain: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "www/blog.main.example.com/public_html/index.php")); err != nil {
		t.Fatal("subdomain docroot missing")
	}
	code, out = do(t, h, "POST", "/api/v1/domains", admin,
		`{"domain":"alias.example.com","kind":"alias","website_id":"`+id+`"}`)
	if code != 201 {
		t.Fatalf("alias: %d %v", code, out)
	}
	vhost, _ := os.ReadFile(filepath.Join(root, "sites-available/lirapanel-main.example.com.conf"))
	if !strings.Contains(string(vhost), "alias.example.com") {
		t.Fatalf("alias not in vhost:\n%s", vhost)
	}
	code, out = do(t, h, "POST", "/api/v1/domains", admin,
		`{"domain":"old.example.com","kind":"redirect","redirect_to":"https://main.example.com","redirect_code":302}`)
	if code != 201 {
		t.Fatalf("redirect: %d %v", code, out)
	}
	vhost, _ = os.ReadFile(filepath.Join(root, "sites-available/lirapanel-old.example.com.conf"))
	if !strings.Contains(string(vhost), "return 302 https://main.example.com$request_uri") {
		t.Fatalf("redirect vhost wrong:\n%s", vhost)
	}
	code, out = do(t, h, "POST", "/api/v1/domains", admin, `{"domain":"addon.example.com","kind":"addon"}`)
	if code != 201 {
		t.Fatalf("addon: %d %v", code, out)
	}
	// PHP settings + phpinfo + logs + usage
	code, out = do(t, h, "POST", "/api/v1/websites/"+id+"/php-settings", admin,
		`{"memory_mb":512,"upload_mb":128,"max_execution_seconds":300,"phpinfo":true}`)
	if code != 200 {
		t.Fatalf("php settings: %d %v", code, out)
	}
	pool, _ := os.ReadFile(filepath.Join(root, "pool.d/lirapanel-main.example.com.conf"))
	for _, want := range []string{"memory_limit] = 512M", "upload_max_filesize] = 128M", "max_execution_time] = 300"} {
		if !strings.Contains(string(pool), want) {
			t.Fatalf("pool missing %q:\n%s", want, pool)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "www/main.example.com/public_html/lira-phpinfo.php")); err != nil {
		t.Fatal("phpinfo file missing")
	}
	_ = os.MkdirAll(filepath.Join(root, "www/main.example.com/logs"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "www/main.example.com/logs/access.log"),
		[]byte("1.2.3.4 - - [15/Dec/2026:00:00:00 +0000] \"GET / HTTP/1.1\" 200 1048576 \"-\" \"test\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "www/main.example.com/logs/error.log"), []byte("test error line\n"), 0o644)
	code, out = do(t, h, "GET", "/api/v1/websites/"+id+"/logs?type=error", admin, "")
	if code != 200 || !strings.Contains(out["data"].(map[string]any)["lines"].(string), "test error") {
		t.Fatalf("logs: %d %v", code, out)
	}
	code, out = do(t, h, "GET", "/api/v1/websites/"+id+"/usage", admin, "")
	if code != 200 || out["data"].(map[string]any)["bandwidth_mb"].(float64) < 0.99 {
		t.Fatalf("usage: %d %v", code, out)
	}
}

func TestWordPressConfigAndInstallStubbed(t *testing.T) {
	cfg := wpConfig("wp_db", "wp_user", "s3cret'pw", "wp_")
	for _, want := range []string{"DB_NAME', 'wp_db'", "AUTH_KEY", "table_prefix = 'wp_'", `s3cret\'pw`} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("wp-config missing %q", want)
		}
	}
	p, root := testProvisioner(t)
	// Fixture wordpress zip.
	zipPath := filepath.Join(root, "latest.zip")
	f, _ := os.Create(zipPath)
	zw := zip.NewWriter(f)
	for name, content := range map[string]string{
		"wordpress/index.php":        "<?php // wp",
		"wordpress/wp-settings.php":  "<?php",
		"wordpress/wp-admin/x.php":   "<?php",
		"wordpress/wp-content/.keep": "",
	} {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(content))
	}
	_ = zw.Close()
	_ = f.Close()
	t.Setenv("LIRA_WP_URL", "file://"+zipPath)
	wpcli := stubBin(t, filepath.Join(root, "bin"), "wp", "echo 'Success: WordPress installed'")
	t.Setenv("LIRA_WPCLI_BIN", wpcli)
	ctx := context.Background()
	if err := p.ApplySite(ctx, "wp.example.com", SiteOpts{IncludeWWW: true}); err != nil {
		t.Fatal(err)
	}
	out, err := p.InstallWordPress(ctx, WPInstallOpts{
		Domain: "wp.example.com", Title: "My Site", AdminUser: "admin",
		AdminEmail: "a@example.com", AdminPassword: "AdminPass!1",
		DBName: "wp_wp_example_com", DBUser: "wp_u", DBPassword: "dbpw",
	})
	if err != nil {
		t.Fatalf("wp install: %v (%s)", err, out)
	}
	for _, rel := range []string{"wp-config.php", "index.php", "wp-admin/x.php"} {
		if _, err := os.Stat(filepath.Join(root, "www/wp.example.com/public_html", rel)); err != nil {
			t.Fatalf("missing %s", rel)
		}
	}
	args, _ := os.ReadFile(filepath.Join(root, "bin/wp.args"))
	if !strings.Contains(string(args), "core install") || !strings.Contains(string(args), "--admin_user=admin") {
		t.Fatalf("wp-cli args: %s", args)
	}
	// Second install refused.
	if _, err := p.InstallWordPress(ctx, WPInstallOpts{Domain: "wp.example.com"}); err == nil {
		t.Fatal("reinstall should be refused")
	}
	// Download failure is honest.
	t.Setenv("LIRA_WP_URL", "file:///nonexistent/latest.zip")
	_ = p.ApplySite(ctx, "wp2.example.com", SiteOpts{})
	if _, err := p.InstallWordPress(ctx, WPInstallOpts{Domain: "wp2.example.com"}); err == nil ||
		!strings.Contains(err.Error(), "download failed") {
		t.Fatalf("download failure error: %v", err)
	}
}

func TestUpgradePreservesV020State(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	// Minimal v0.2.0 state (version 2, no plans/settings/new user fields).
	hash, salt := hashPassword("AdminPass!1")
	v2 := map[string]any{
		"version": 2,
		"users": []map[string]any{{"id": "usr_admin", "organization_id": "org_main",
			"email": "admin@example.com", "name": "Administrator", "role": "super_admin",
			"password_hash": hash, "salt": salt}},
		"organizations": []map[string]any{{"id": "org_main", "name": "My Hosting", "status": "active"}},
		"servers":       []map[string]any{{"id": "srv_local", "organization_id": "org_main", "name": "vps", "status": "online"}},
		"websites": []map[string]any{{"id": "web_1", "organization_id": "org_main",
			"server_id": "srv_local", "domain": "keep.example.com", "status": "active"}},
		"jobs": []any{}, "resources": map[string]any{},
	}
	data, _ := json.Marshal(v2)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	store, demo, err := openStore(path)
	if err != nil || demo {
		t.Fatalf("open v2 state: demo=%v err=%v", demo, err)
	}
	if len(store.Plans()) != 4 {
		t.Fatalf("default plans seeded: %d", len(store.Plans()))
	}
	u, ok := store.UserByEmail("admin@example.com")
	if !ok || !verifyPassword("AdminPass!1", u.PasswordHash, u.Salt) {
		t.Fatal("admin password not preserved")
	}
	if len(store.Websites()) != 1 || store.Websites()[0].Domain != "keep.example.com" {
		t.Fatal("website not preserved")
	}
	// Mutate -> persists as v5 and reloads.
	store.SetSetting("panel_hostname", "panel.example.com")
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"version": 5`) || !strings.Contains(string(raw), "panel.example.com") {
		t.Fatalf("state not upgraded to v5:\n%s", raw[:400])
	}
}

func TestPanelHostnameAndSSLStubbed(t *testing.T) {
	p, root := testProvisioner(t)
	ctx := context.Background()
	if err := p.SetPanelHostname(ctx, "panel.example.com"); err != nil {
		t.Fatal(err)
	}
	vhost, _ := os.ReadFile(filepath.Join(root, "sites-available/lirapanel-panel-hostname.conf"))
	if !strings.Contains(string(vhost), "server_name panel.example.com") ||
		!strings.Contains(string(vhost), "proxy_pass http://127.0.0.1:8090") {
		t.Fatalf("panel vhost:\n%s", vhost)
	}
	if _, err := p.IssuePanelSSL(ctx, "panel.example.com", "a@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := p.SetPanelHostname(ctx, "bad host"); err == nil {
		t.Fatal("bad hostname accepted")
	}
}
