// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc6 backend tests: panel domain/SSL, WordPress-on-create + retry,
// automatic mail/DNS, Docker catalog owner scope, database tools,
// webmail URLs, marketplace/monitoring/repair/first-login audit fixes.
// All external programs are stub binaries (existing pattern).

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rc6App(t *testing.T) (http.Handler, *app, string) {
	t.Helper()
	prov, root := testProvisioner(t)
	t.Setenv("LIRA_PUBLIC_IP", "203.0.113.10")
	t.Setenv("LIRA_OPENDKIM_DIR", filepath.Join(root, "opendkim"))
	t.Setenv("LIRA_BIND_DIR", filepath.Join(root, "bind"))
	t.Setenv("LIRA_POSTFIX_DIR", filepath.Join(root, "postfix"))
	t.Setenv("LIRA_DOVECOT_DIR", filepath.Join(root, "dovecot"))
	t.Setenv("LIRA_MAIL_ROOT", filepath.Join(root, "mail"))
	t.Setenv("LIRA_ACME_WEBROOT", filepath.Join(root, "acme"))
	t.Setenv("LIRA_LETSENCRYPT_DIR", filepath.Join(root, "letsencrypt"))
	t.Setenv("LIRA_PHPMYADMIN_DIR", filepath.Join(root, "no-phpmyadmin"))
	t.Setenv("LIRA_PHPMYADMIN_URL", "")
	t.Setenv("LIRA_ROUNDCUBE_DIR", filepath.Join(root, "no-roundcube"))
	t.Setenv("LIRA_WEBMAIL_URL", "")
	t.Setenv("LIRA_WEBMAIL_INSTALLED", "")
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), prov: prov}
	return a.routes(), a, root
}

func rc6WPFixture(t *testing.T, root string) {
	t.Helper()
	zipPath := filepath.Join(root, "latest.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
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
}

func stateJSON(t *testing.T, a *app) string {
	t.Helper()
	data, err := json.Marshal(a.store.(*memoryStore).snapshot())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRC6PanelDomainDNSAndSSL(t *testing.T) {
	h, a, root := rc6App(t)
	a.prov.cfg.SkipDNSCheck = false
	oldLookup := panelLookupHost
	defer func() { panelLookupHost = oldLookup }()
	panelLookupHost = func(ctx context.Context, host string) ([]string, error) {
		return []string{"198.51.100.9"}, nil // wrong IP first
	}
	admin := a.sessions.create("usr_admin")
	customer := a.sessions.create("usr_customer")

	code, _ := do(t, h, "POST", "/api/v1/system/panel/hostname", customer,
		`{"hostname":"panel.example.com"}`)
	if code != http.StatusForbidden {
		t.Fatalf("customer panel hostname: %d", code)
	}
	code, out := do(t, h, "POST", "/api/v1/system/panel/hostname", admin,
		`{"hostname":"bad host"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid hostname: %d %v", code, out)
	}
	// DNS mismatch: saved as pending_dns with a clear message, vhost written.
	code, out = do(t, h, "POST", "/api/v1/system/panel/hostname", admin,
		`{"hostname":"panel.example.com"}`)
	if code != http.StatusOK {
		t.Fatalf("save hostname: %d %v", code, out)
	}
	data := out["data"].(map[string]any)
	if data["status"] != "pending_dns" || data["dns_ok"] != false ||
		!strings.Contains(out["message"].(string), "198.51.100.9") {
		t.Fatalf("pending_dns expected: %v", out)
	}
	vhost, err := os.ReadFile(filepath.Join(root, "sites-available/lirapanel-panel-hostname.conf"))
	if err != nil || !strings.Contains(string(vhost), "proxy_pass http://127.0.0.1:8090") ||
		!strings.Contains(string(vhost), "/.well-known/acme-challenge/") {
		t.Fatalf("panel vhost wrong: %v\n%s", err, vhost)
	}
	// SSL refused while DNS points elsewhere, with exact error.
	code, out = do(t, h, "POST", "/api/v1/system/panel/ssl", admin,
		`{"email":"admin@real.example.org"}`)
	if code != http.StatusBadGateway ||
		!strings.Contains(out["error"].(map[string]any)["message"].(string), "not this server") {
		t.Fatalf("ssl dns gate: %d %v", code, out)
	}
	// DNS fixed -> check passes -> SSL via certbot webroot.
	panelLookupHost = func(ctx context.Context, host string) ([]string, error) {
		return []string{"203.0.113.10"}, nil
	}
	code, out = do(t, h, "POST", "/api/v1/system/panel/check", admin, `{}`)
	if code != http.StatusOK || out["data"].(map[string]any)["dns_ok"] != true ||
		out["data"].(map[string]any)["status"] != "http_active" {
		t.Fatalf("panel check: %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/v1/system/panel/ssl", admin,
		`{"domain":"panel.example.com","email":"admin@real.example.org"}`)
	if code != http.StatusOK {
		t.Fatalf("panel ssl: %d %v", code, out)
	}
	args, _ := os.ReadFile(filepath.Join(root, "bin/certbot.args"))
	if !strings.Contains(string(args), "certonly --webroot") ||
		!strings.Contains(string(args), "-d panel.example.com") {
		t.Fatalf("certbot args: %s", args)
	}
	vhost, _ = os.ReadFile(filepath.Join(root, "sites-available/lirapanel-panel-hostname.conf"))
	if !strings.Contains(string(vhost), "listen 443 ssl") ||
		!strings.Contains(string(vhost), "return 301 https://$host$request_uri") {
		t.Fatalf("https vhost wrong:\n%s", vhost)
	}
	code, out = do(t, h, "GET", "/api/v1/system/panel", admin, "")
	data = out["data"].(map[string]any)
	if code != http.StatusOK || data["status"] != "https_active" ||
		data["https_url"] != "https://panel.example.com" ||
		data["fallback_url"] != "https://203.0.113.10:2087" ||
		len(data["checks"].([]any)) == 0 {
		t.Fatalf("panel info: %d %v", code, out)
	}
	// GET hostname alias (rc6 frontend).
	code, _ = do(t, h, "GET", "/api/v1/system/panel/hostname", admin, "")
	if code != http.StatusOK {
		t.Fatalf("GET panel/hostname: %d", code)
	}
}

func TestRC6WebsiteCreateWordPressAndAutoServices(t *testing.T) {
	h, a, root := rc6App(t)
	rc6WPFixture(t, root)
	admin := a.sessions.create("usr_admin")

	code, out := do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"shop.example.com","wordpress":true,"wp_admin_email":"owner@shop.example.com"}`)
	if code != http.StatusCreated {
		t.Fatalf("create website+wp: %d %v", code, out)
	}
	access := out["access"].(map[string]any)
	wp := out["wordpress"].(map[string]any)
	pw, _ := access["wp_password_once"].(string)
	if wp["status"] != "installed" || pw == "" ||
		access["site_url"] != "http://shop.example.com" ||
		access["wp_admin_url"] != "http://shop.example.com/wp-admin" ||
		access["wp_username"] != "admin" || access["php_version"] == "" ||
		access["ssl_status"] != "not_issued" || access["docroot"] == "" {
		t.Fatalf("access/wp wrong: %v %v", access, wp)
	}
	if strings.Contains(stateJSON(t, a), pw) {
		t.Fatal("WP admin password persisted in state")
	}
	if out["data"].(map[string]any)["wordpress"] != true {
		t.Fatalf("website wordpress flag: %v", out["data"])
	}
	// Auto mail domain + DNS defaults visible via list endpoints.
	code, out = do(t, h, "GET", "/api/v1/mail/domains", admin, "")
	found := false
	for _, item := range out["data"].([]any) {
		if item.(map[string]any)["fields"].(map[string]any)["domain"] == "shop.example.com" {
			found = true
		}
	}
	if code != http.StatusOK || !found {
		t.Fatalf("mail domain not auto-created: %v", out)
	}
	code, out = do(t, h, "GET", "/api/v1/dns/zones", admin, "")
	var zoneID string
	for _, item := range out["data"].([]any) {
		f := item.(map[string]any)["fields"].(map[string]any)
		if f["domain"] == "shop.example.com" {
			zoneID = item.(map[string]any)["id"].(string)
		}
	}
	if zoneID == "" {
		t.Fatalf("dns zone not auto-created: %v", out)
	}
	code, out = do(t, h, "GET", "/api/v1/dns/zones/"+zoneID+"/records?limit=100", admin, "")
	kinds := map[string]int{}
	for _, item := range out["data"].([]any) {
		f := item.(map[string]any)["fields"].(map[string]any)
		kinds[f["type"].(string)+":"+f["name"].(string)]++
		if f["type"] == "A" && f["value"] != "203.0.113.10" {
			t.Fatalf("A record value: %v", f)
		}
	}
	for _, want := range []string{"A:@", "A:www", "A:mail", "A:ftp", "A:ns1", "A:ns2", "MX:@",
		"TXT:@", "TXT:_dmarc", "TXT:default._domainkey"} {
		if kinds[want] != 1 {
			t.Fatalf("default record %s count=%d all=%v", want, kinds[want], kinds)
		}
	}
	// Idempotent: repair creates no duplicates.
	site, _ := a.store.Website(out["data"].([]any)[0].(map[string]any)["id"].(string))
	_ = site
	websites := a.store.Websites()
	var shop *Website
	for i := range websites {
		if websites[i].Domain == "shop.example.com" {
			shop = &websites[i]
		}
	}
	code, out = do(t, h, "POST", "/api/v1/websites/"+shop.ID+"/repair", admin, `{}`)
	if code != http.StatusOK {
		t.Fatalf("repair: %d %v", code, out)
	}
	if got := out["repair"].(map[string]any)["services"].(map[string]any)["dns_records_created"]; got != float64(0) {
		t.Fatalf("repair duplicated DNS records: %v", got)
	}
	// Marketplace installed includes the WP website.
	code, out = do(t, h, "GET", "/api/v1/marketplace/installed", admin, "")
	found = false
	for _, item := range out["data"].([]any) {
		f := item.(map[string]any)["fields"].(map[string]any)
		if f["app"] == "wordpress" && f["domain"] == "shop.example.com" {
			found = true
		}
	}
	if code != http.StatusOK || !found {
		t.Fatalf("marketplace installed missing WP: %v", out)
	}
}

func TestRC6WordPressFailureAndRetry(t *testing.T) {
	h, a, root := rc6App(t)
	t.Setenv("LIRA_WP_URL", "file:///nonexistent/latest.zip")
	admin := a.sessions.create("usr_admin")

	code, out := do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"retry.example.com","app":"wordpress"}`)
	if code != http.StatusCreated {
		t.Fatalf("website create should succeed despite WP failure: %d %v", code, out)
	}
	wp := out["wordpress"].(map[string]any)
	if wp["status"] != "failed" || wp["error"] == "" || out["access"] == nil {
		t.Fatalf("honest WP failure expected: %v", out)
	}
	siteID := out["data"].(map[string]any)["id"].(string)

	rc6WPFixture(t, root)
	code, out = do(t, h, "POST", "/api/v1/websites/"+siteID+"/wordpress", admin,
		`{"admin_email":"owner@retry.example.com"}`)
	if code != http.StatusCreated || out["wordpress"].(map[string]any)["status"] != "installed" ||
		out["access"].(map[string]any)["wp_password_once"] == "" {
		t.Fatalf("WP retry: %d %v", code, out)
	}
	// Disallowed download host is refused before any download.
	t.Setenv("LIRA_WP_URL", "https://evil.example.net/latest.zip")
	code, out = do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"evil.example.com","wordpress":true}`)
	if code != http.StatusCreated ||
		out["wordpress"].(map[string]any)["status"] != "failed" ||
		!strings.Contains(out["wordpress"].(map[string]any)["error"].(string), "not allowlisted") {
		t.Fatalf("WP URL allowlist: %d %v", code, out)
	}
}

func TestRC6DomainCreateAutoServicesAndRepairExisting(t *testing.T) {
	h, a, _ := rc6App(t)
	admin := a.sessions.create("usr_admin")
	// Pre-rc6 style existing site: WP flag, no mail/DNS/installed app.
	legacy := a.store.CreateWebsite(Website{OrganizationID: "org_demo",
		OwnerID: "usr_admin", Kind: "primary", ServerID: "srv_fra1",
		Domain: "panel.example.com", PHPVersion: "8.3",
		DocumentRoot: "/var/www/panel.example.com/public_html",
		Status:       "active", WordPress: true})

	code, out := do(t, h, "GET", "/api/v1/marketplace/installed", admin, "")
	found := false
	for _, item := range out["data"].([]any) {
		if item.(map[string]any)["fields"].(map[string]any)["domain"] == "panel.example.com" {
			found = true
		}
	}
	if code != http.StatusOK || !found {
		t.Fatalf("installed backfill for existing WP site: %v", out)
	}
	// Monitoring domains count includes websites (was 0 live).
	code, out = do(t, h, "GET", "/api/v1/monitoring/overview", admin, "")
	data := out["data"].(map[string]any)
	if code != http.StatusOK || data["websites_total"].(float64) < 1 ||
		data["domains_total"].(float64) < data["websites_total"].(float64) {
		t.Fatalf("monitoring counts: %v", data)
	}
	// Repair backfills mail + DNS + WP database record.
	code, out = do(t, h, "POST", "/api/v1/websites/"+legacy.ID+"/repair", admin, `{}`)
	if code != http.StatusOK {
		t.Fatalf("repair legacy: %d %v", code, out)
	}
	access := out["access"].(map[string]any)
	if access["wp_admin_url"] != "http://panel.example.com/wp-admin" ||
		access["ssl_status"] != "not_issued" || access["https_note"] == "" {
		t.Fatalf("repair access: %v", access)
	}
	code, out = do(t, h, "GET", "/api/v1/dns/zones", admin, "")
	found = false
	for _, item := range out["data"].([]any) {
		if item.(map[string]any)["fields"].(map[string]any)["domain"] == "panel.example.com" {
			found = true
		}
	}
	if !found {
		t.Fatalf("repair did not create DNS zone: %v", out)
	}
	// System repair (admin) + startup backfill are idempotent.
	code, out = do(t, h, "POST", "/api/v1/system/repair", admin, `{}`)
	if code != http.StatusOK || out["data"].(map[string]any)["websites_repaired"].(float64) < 1 {
		t.Fatalf("system repair: %d %v", code, out)
	}
	if n := a.backfillOnStartupRC6(context.Background()); n < 1 {
		t.Fatalf("startup backfill repaired %d", n)
	}
	// Addon domain create also gets mail/DNS.
	code, out = do(t, h, "POST", "/api/v1/domains", admin,
		`{"domain":"addon.example.com","kind":"addon"}`)
	if code != http.StatusCreated || out["dns_zone"] == nil || out["mail_domain"] == nil {
		t.Fatalf("addon auto services: %d %v", code, out)
	}
}

func TestRC6DockerCatalogOwnerScope(t *testing.T) {
	h, a, root := rc6App(t)
	stubDockerStacks(t, root)
	customer := a.sessions.create("usr_customer")
	other := a.store.CreateUser(&User{ID: "usr_other6", OrganizationID: "org_acme",
		Email: "other6@example.com", Name: "Other", Role: RoleCustomer, Status: "active"})
	otherTok := a.sessions.create(other.ID)

	// Every catalog compose file passes the panel safety validator.
	// rc19: HTTP apps publish a direct public port (sub-path proxy
	// broke absolute asset paths); TCP apps stay localhost-only.
	for _, app := range dockerCatalog() {
		yaml := app.compose("test-"+app.ID, 23456, app.Username, "Passw0rd!x", "DbPassw0rd!x",
			"http://203.0.113.10:23456/")
		if err := validateComposeYAML(yaml); err != nil {
			t.Fatalf("catalog %s compose invalid: %v\n%s", app.ID, err, yaml)
		}
		for _, bad := range []string{"privileged", "network_mode", "/var/run/docker.sock"} {
			if strings.Contains(yaml, bad) {
				t.Fatalf("catalog %s compose contains %s", app.ID, bad)
			}
		}
		if catalogAccessType(app.ID) == "http" {
			if !strings.Contains(yaml, "\"23456:") || strings.Contains(yaml, "127.0.0.1:23456:") {
				t.Fatalf("catalog %s HTTP app not public-bound:\n%s", app.ID, yaml)
			}
		} else if !strings.Contains(yaml, "127.0.0.1:23456:") {
			t.Fatalf("catalog %s TCP app not localhost-bound:\n%s", app.ID, yaml)
		}
	}
	code, out := do(t, h, "GET", "/api/v1/docker/catalog", customer, "")
	ids := map[string]bool{}
	for _, item := range out["data"].([]any) {
		m := item.(map[string]any)
		ids[m["id"].(string)] = true
		if m["name"] == "" || m["icon"] == "" || m["category"] == "" ||
			m["default_port"].(float64) == 0 || m["resource_warning"] == "" {
			t.Fatalf("catalog entry incomplete: %v", m)
		}
	}
	for _, want := range []string{"wordpress", "mysql", "postgresql", "redis", "nginx",
		"nextcloud", "ghost", "matomo", "phpmyadmin", "uptime-kuma", "n8n", "vaultwarden"} {
		if !ids[want] {
			t.Fatalf("catalog missing %s (%v)", want, ids)
		}
	}
	if code != http.StatusOK {
		t.Fatalf("catalog: %d", code)
	}
	code, out = do(t, h, "POST", "/api/v1/docker/catalog/redis/install", customer,
		`{"name":"my-redis"}`)
	if code != http.StatusCreated {
		t.Fatalf("catalog install: %d %v", code, out)
	}
	access := out["access"].(map[string]any)
	pw := access["password_once"].(string)
	if pw == "" || access["username"] != "default" || access["port"].(float64) < 20000 ||
		!strings.HasPrefix(access["url"].(string), "http://127.0.0.1:") {
		t.Fatalf("catalog access: %v", access)
	}
	if strings.Contains(stateJSON(t, a), pw) {
		t.Fatal("catalog password persisted in state")
	}
	compose, err := os.ReadFile(filepath.Join(root, "stacks/my-redis/docker-compose.yml"))
	if err != nil || !strings.Contains(string(compose), "redis:7-alpine") {
		t.Fatalf("compose file: %v", err)
	}
	// Owner sees + controls it; another customer does not.
	code, out = do(t, h, "GET", "/api/v1/docker/stacks", customer, "")
	found := false
	for _, s := range out["data"].(map[string]any)["stacks"].([]any) {
		if s.(map[string]any)["name"] == "my-redis" {
			found = true
		}
	}
	if code != http.StatusOK || !found {
		t.Fatalf("owner stack list: %v", out)
	}
	code, out = do(t, h, "GET", "/api/v1/docker/stacks", otherTok, "")
	for _, s := range out["data"].(map[string]any)["stacks"].([]any) {
		if s.(map[string]any)["name"] == "my-redis" {
			t.Fatal("stack leaked to another customer")
		}
	}
	code, _ = do(t, h, "POST", "/api/v1/docker/stacks/my-redis/stop", otherTok, `{}`)
	if code != http.StatusNotFound {
		t.Fatalf("other customer stack stop: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/docker/stacks/my-redis/stop", customer, `{}`)
	if code != http.StatusOK {
		t.Fatalf("owner stack stop: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/docker/stacks/my-redis/remove", customer, `{}`)
	if code != http.StatusOK {
		t.Fatalf("owner stack remove: %d", code)
	}
	for _, rec := range a.store.Resources("docker_stacks") {
		if fieldStr(rec, "name") == "my-redis" {
			t.Fatal("stack ownership record not removed")
		}
	}
	code, _ = do(t, h, "POST", "/api/v1/docker/catalog/nope/install", customer, `{}`)
	if code != http.StatusNotFound {
		t.Fatalf("unknown catalog app: %d", code)
	}
}

func TestRC6DatabaseTools(t *testing.T) {
	h, a, root := rc6App(t)
	customer := a.sessions.create("usr_customer")
	other := a.store.CreateUser(&User{ID: "usr_otherdb", OrganizationID: "org_acme",
		Email: "otherdb@example.com", Name: "Other", Role: RoleCustomer, Status: "active"})
	otherTok := a.sessions.create(other.ID)

	code, out := do(t, h, "POST", "/api/v1/databases", customer,
		`{"name":"shop_db","username":"shop_user"}`)
	if code != http.StatusCreated {
		t.Fatalf("create db: %d %v", code, out)
	}
	dbID := out["data"].(map[string]any)["id"].(string)

	// phpMyAdmin not installed -> honest status + token refusal.
	code, out = do(t, h, "GET", "/api/v1/databases/phpmyadmin", customer, "")
	if code != http.StatusOK || out["data"].(map[string]any)["installed"] != false ||
		out["data"].(map[string]any)["instructions"] == "" {
		t.Fatalf("phpmyadmin status: %v", out)
	}
	code, out = do(t, h, "POST", "/api/v1/databases/"+dbID+"/phpmyadmin-token", customer, `{}`)
	if code != http.StatusServiceUnavailable || out["status"] != "not_installed" {
		t.Fatalf("phpmyadmin token not installed: %d %v", code, out)
	}
	// Installed via configured URL -> one-time signed token.
	t.Setenv("LIRA_PHPMYADMIN_URL", "https://panel.example.com/phpmyadmin")
	code, out = do(t, h, "POST", "/api/v1/databases/"+dbID+"/phpmyadmin-token", otherTok, `{}`)
	if code != http.StatusNotFound {
		t.Fatalf("other customer token: %d", code)
	}
	code, out = do(t, h, "POST", "/api/v1/databases/"+dbID+"/phpmyadmin-token", customer, `{}`)
	if code != http.StatusOK || !strings.Contains(out["url"].(string), "lira_token=") {
		t.Fatalf("phpmyadmin token: %d %v", code, out)
	}
	token := out["token"].(string)
	code, out = do(t, h, "POST", "/api/v1/databases/phpmyadmin/verify", "",
		`{"token":"`+token+`"}`)
	if code != http.StatusOK || out["data"].(map[string]any)["database"] != "shop_db" {
		t.Fatalf("token verify: %d %v", code, out)
	}
	code, _ = do(t, h, "POST", "/api/v1/databases/phpmyadmin/verify", "",
		`{"token":"`+token+`"}`)
	if code != http.StatusUnauthorized {
		t.Fatalf("token reuse must fail: %d", code)
	}

	// Password change (generated, shown once, ALTER USER via stub).
	code, out = do(t, h, "POST", "/api/v1/databases/"+dbID+"/password", customer, `{}`)
	pw, _ := out["password_once"].(string)
	if code != http.StatusOK || pw == "" || strings.Contains(stateJSON(t, a), pw) {
		t.Fatalf("db password: %d %v", code, out)
	}
	stdin, _ := os.ReadFile(filepath.Join(root, "bin/mysql.stdin"))
	if !strings.Contains(string(stdin), "ALTER USER 'shop_user'@'localhost'") {
		t.Fatalf("ALTER USER not run: %s", stdin)
	}
	// Privileges allowlist.
	code, out = do(t, h, "PATCH", "/api/v1/databases/"+dbID+"/privileges", customer,
		`{"privileges":["SELECT","INSERT","SUPER"]}`)
	if code != http.StatusBadRequest {
		t.Fatalf("SUPER privilege must be rejected: %d %v", code, out)
	}
	code, out = do(t, h, "PATCH", "/api/v1/databases/"+dbID+"/privileges", customer,
		`{"privileges":["SELECT","INSERT"]}`)
	if code != http.StatusOK || len(out["privileges"].([]any)) != 2 {
		t.Fatalf("privileges: %d %v", code, out)
	}
	stdin, _ = os.ReadFile(filepath.Join(root, "bin/mysql.stdin"))
	if !strings.Contains(string(stdin), "GRANT SELECT, INSERT ON `shop_db`.*") {
		t.Fatalf("GRANT not run: %s", stdin)
	}
	code, _ = do(t, h, "PUT", "/api/v1/databases/"+dbID+"/privileges", customer,
		`{"privileges":"SELECT,DELETE"}`)
	if code != http.StatusOK {
		t.Fatalf("privileges string form: %d", code)
	}

	// Export streams a dump; isolation enforced.
	req := httptest.NewRequest("GET", "/api/v1/databases/"+dbID+"/export", nil)
	req.Header.Set("Authorization", "Bearer "+customer)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "-- dump") ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "shop_db-") {
		t.Fatalf("export: %d %q", rec.Code, rec.Body.String())
	}
	code, _ = do(t, h, "GET", "/api/v1/databases/"+dbID+"/export", otherTok, "")
	if code != http.StatusNotFound {
		t.Fatalf("other customer export: %d", code)
	}

	// Import: multipart ok, dangerous SQL rejected, gzip ok.
	importFile := func(t *testing.T, content []byte) (int, map[string]any) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("file", "dump.sql")
		_, _ = fw.Write(content)
		_ = mw.Close()
		req := httptest.NewRequest("POST", "/api/v1/databases/"+dbID+"/import", &buf)
		req.Header.Set("Authorization", "Bearer "+customer)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, out = importFile(t, []byte("CREATE TABLE t (id INT);\nINSERT INTO t VALUES (1);\n"))
	if code != http.StatusOK {
		t.Fatalf("import: %d %v", code, out)
	}
	code, _ = importFile(t, []byte("GRANT ALL ON *.* TO 'x'@'localhost';\n"))
	if code != http.StatusBadRequest {
		t.Fatalf("dangerous import must be rejected: %d", code)
	}
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	_, _ = gz.Write([]byte("INSERT INTO t VALUES (2);\n"))
	_ = gz.Close()
	code, out = importFile(t, gzBuf.Bytes())
	if code != http.StatusOK {
		t.Fatalf("gzip import: %d %v", code, out)
	}

	// Rename database + user (real dump/import/drop via stubs).
	code, out = do(t, h, "PATCH", "/api/v1/databases/"+dbID, customer,
		`{"name":"shop_db2","username":"shop_user2"}`)
	if code != http.StatusOK {
		t.Fatalf("rename db: %d %v", code, out)
	}
	fields := out["data"].(map[string]any)["fields"].(map[string]any)
	if fields["name"] != "shop_db2" || fields["username"] != "shop_user2" {
		t.Fatalf("renamed fields: %v", fields)
	}
	stdin, _ = os.ReadFile(filepath.Join(root, "bin/mysql.stdin"))
	for _, want := range []string{"CREATE DATABASE `shop_db2`", "DROP DATABASE `shop_db`",
		"RENAME USER 'shop_user'@'localhost' TO 'shop_user2'@'localhost'"} {
		if !strings.Contains(string(stdin), want) {
			t.Fatalf("rename SQL missing %q:\n%s", want, stdin)
		}
	}
	// List enriches privileges + phpmyadmin_url, isolation holds.
	code, out = do(t, h, "GET", "/api/v1/databases", customer, "")
	found := false
	for _, item := range out["data"].([]any) {
		f := item.(map[string]any)["fields"].(map[string]any)
		if f["name"] == "shop_db2" && f["phpmyadmin_url"] != "" && f["privileges"] != nil {
			found = true
		}
	}
	if code != http.StatusOK || !found {
		t.Fatalf("db list enrich: %v", out)
	}
	code, out = do(t, h, "GET", "/api/v1/databases", otherTok, "")
	for _, item := range out["data"].([]any) {
		if item.(map[string]any)["fields"].(map[string]any)["name"] == "shop_db2" {
			t.Fatal("database leaked to another customer")
		}
	}
}

func TestRC6WebmailAndMailboxURL(t *testing.T) {
	h, a, _ := rc6App(t)
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "GET", "/api/v1/mail/webmail", admin, "")
	if code != http.StatusOK || out["installed"] != false || out["url"] != "/webmail" {
		t.Fatalf("webmail not installed: %d %v", code, out)
	}
	t.Setenv("LIRA_WEBMAIL_URL", "https://panel.example.com/webmail")
	code, out = do(t, h, "GET", "/api/v1/mail/webmail", admin, "")
	if code != http.StatusOK || out["installed"] != true ||
		out["url"] != "https://panel.example.com/webmail" {
		t.Fatalf("webmail installed: %v", out)
	}
	code, out = do(t, h, "POST", "/api/v1/mailboxes", admin,
		`{"local_part":"info","domain":"shop.example.com","password":"MailboxPass!1"}`)
	if code != http.StatusCreated {
		t.Fatalf("create mailbox: %d %v", code, out)
	}
	want := "https://panel.example.com/webmail?_user=info%40shop.example.com"
	if out["webmail_url"] != want ||
		out["data"].(map[string]any)["fields"].(map[string]any)["webmail_url"] != want {
		t.Fatalf("mailbox webmail_url: %v", out)
	}
	code, out = do(t, h, "GET", "/api/v1/mailboxes", admin, "")
	found := false
	for _, item := range out["data"].([]any) {
		f := item.(map[string]any)["fields"].(map[string]any)
		if f["email"] == "info@shop.example.com" && f["webmail_url"] == want {
			found = true
		}
	}
	if code != http.StatusOK || !found {
		t.Fatalf("mailbox list webmail_url: %v", out)
	}
}

func TestRC6FirstLoginSecurityFlags(t *testing.T) {
	h, a, _ := rc6App(t)
	// Live rc5 case: installer admin admin@example.com,
	// must_change_password stored false.
	adminUser, _ := a.store.UserByID("usr_admin")
	adminUser.Email = "admin@example.com"
	adminUser.MustChangePassword = false
	adminUser.TOTPEnabled = false
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "GET", "/api/v1/auth/me", admin, "")
	data := out["data"].(map[string]any)
	if code != http.StatusOK || data["must_change_email"] != true ||
		data["must_change_password"] != true || data["must_enable_2fa"] != true ||
		data["first_login_security_prompt"] != true {
		t.Fatalf("security flags: %v", data)
	}
	// Real email + password changed + 2FA on -> no prompt.
	adminUser.Email = "paneluser@real-domain.com"
	adminUser.TOTPEnabled = true
	code, out = do(t, h, "GET", "/api/v1/auth/me", admin, "")
	data = out["data"].(map[string]any)
	if data["first_login_security_prompt"] != false {
		t.Fatalf("security prompt should clear: %v", data)
	}
	// Change-email endpoint (PATCH /accounts ignores email).
	code, out = do(t, h, "POST", "/api/v1/auth/change-email", admin,
		`{"email":"admin@example.com"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("placeholder email must be rejected: %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/v1/auth/change-email", admin,
		`{"email":"owner@real-domain.com"}`)
	if code != http.StatusOK || out["data"].(map[string]any)["email"] != "owner@real-domain.com" ||
		out["data"].(map[string]any)["must_change_email"] != false {
		t.Fatalf("change email: %d %v", code, out)
	}
	adminUser.Email = "admin@example.com" // restore for login check below
	// Login response carries the flags too.
	adminUser.Email = "admin@example.com"
	adminUser.TOTPEnabled = false
	code, out = do(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"admin@example.com","password":"`+DemoPassword+`"}`)
	if code != http.StatusOK || out["must_change_email"] != true ||
		out["must_enable_2fa"] != true {
		t.Fatalf("login flags: %d %v", code, out)
	}
}
