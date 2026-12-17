// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.8.0 tests: multi-PHP detect/switch, AI (stubbed provider, redaction,
// confirm-gated actions), cloud (stubbed Hetzner/DO/Vultr/Cloudflare),
// RBAC custom roles, OIDC discovery/login skeleton, Apache/OLS templates.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPHPVersionsDetectAndSwitch(t *testing.T) {
	h, a, dir := testAppV5(t)
	admin := a.sessions.create("usr_admin")
	// Fake /etc/php with 8.2 + 8.3 pool dirs and extension inis.
	etc := filepath.Join(dir, "etcphp")
	for _, v := range []string{"8.2", "8.3"} {
		_ = os.MkdirAll(filepath.Join(etc, v, "fpm", "pool.d"), 0o755)
		_ = os.MkdirAll(filepath.Join(etc, v, "fpm", "conf.d"), 0o755)
		_ = os.WriteFile(filepath.Join(etc, v, "fpm", "conf.d", "20-mysqli.ini"), []byte("extension=mysqli\n"), 0o644)
		_ = os.WriteFile(filepath.Join(etc, v, "fpm", "conf.d", "20-curl.ini"), []byte("extension=curl\n"), 0o644)
	}
	a.prov.cfg.PHPEtcRoot = etc
	code, out := doJSON(t, h, "GET", "/api/v1/php/versions", admin, nil)
	if code != 200 {
		t.Fatalf("php versions %d %v", code, out)
	}
	versions := out["data"].(map[string]any)["versions"].([]any)
	installed := map[string]bool{}
	for _, raw := range versions {
		m := raw.(map[string]any)
		installed[m["version"].(string)] = m["installed"].(bool)
		if m["version"] == "8.2" {
			exts := fmt.Sprint(m["extensions"])
			if !strings.Contains(exts, "mysqli") || !strings.Contains(exts, "curl") {
				t.Fatalf("8.2 extensions %v", m["extensions"])
			}
		}
	}
	if !installed["8.2"] || !installed["8.3"] || installed["8.4"] {
		t.Fatalf("installed map %v", installed)
	}
	// Create site (8.3 default pool in test pool dir), switch to 8.2.
	code, out = doJSON(t, h, "POST", "/api/v1/websites", admin,
		map[string]any{"domain": "php-switch.example.com", "php_version": "8.3"})
	if code != 201 && code != 200 {
		t.Fatalf("create website %d %v", code, out)
	}
	siteID := ""
	for _, s := range a.store.Websites() {
		if s.Domain == "php-switch.example.com" {
			siteID = s.ID
		}
	}
	code, out = doJSON(t, h, "POST", "/api/v1/websites/"+siteID+"/php-version", admin,
		map[string]any{"version": "8.2"})
	if code != 200 {
		t.Fatalf("switch php %d %v", code, out)
	}
	pool82 := filepath.Join(etc, "8.2", "fpm", "pool.d", "lirapanel-php-switch.example.com.conf")
	if _, err := os.Stat(pool82); err != nil {
		t.Fatalf("8.2 pool missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(a.prov.cfg.PHPPoolDir, "lirapanel-php-switch.example.com.conf")); !os.IsNotExist(err) {
		t.Fatal("stale default pool not removed after switch")
	}
	site, _ := a.store.Website(siteID)
	if site.PHPVersion != "8.2" {
		t.Fatalf("site php_version %q", site.PHPVersion)
	}
	// Not-installed version -> honest 409.
	code, _ = doJSON(t, h, "POST", "/api/v1/websites/"+siteID+"/php-version", admin,
		map[string]any{"version": "8.4"})
	if code != 409 {
		t.Fatalf("switch to missing php should 409, got %d", code)
	}
}

func TestAISettingsChatAndActions(t *testing.T) {
	h, a, _ := testAppV5(t)
	admin := a.sessions.create("usr_admin")
	// Not configured: honest 503, no fake answer.
	code, out := doJSON(t, h, "POST", "/api/v1/ai/chat", admin, map[string]any{"message": "why slow?"})
	if code != 503 {
		t.Fatalf("unconfigured chat should 503, got %d %v", code, out)
	}
	// Stub OpenAI-compatible provider.
	var gotAuth, gotBody string
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		raw := make([]byte, 8192)
		n, _ := r.Body.Read(raw)
		gotBody = string(raw[:n])
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"Restart nginx.\n`+"```json"+`\n{\"actions\":[{\"action\":\"service.restart\",\"label\":\"Restart nginx\",\"params\":{\"service\":\"nginx\"}},{\"action\":\"shell.exec\",\"label\":\"evil\",\"params\":{}}]}\n`+"```"+`"}}]}`)
	}))
	defer stub.Close()
	code, out = doJSON(t, h, "PUT", "/api/v1/ai/settings", admin, map[string]any{
		"base_url": stub.URL + "/v1", "model": "stub-model", "api_key": "sk-test-secret-key-123", "enabled": true})
	if code != 200 || out["data"].(map[string]any)["configured"] != true {
		t.Fatalf("put ai settings %d %v", code, out)
	}
	if strings.Contains(fmt.Sprint(out), "sk-test-secret") {
		t.Fatal("AI key leaked in settings response")
	}
	if enc := a.store.Setting("ai.api_key_encrypted"); !strings.HasPrefix(enc, "enc:v1:") {
		t.Fatalf("AI key not encrypted at rest: %q", enc)
	}
	code, out = doJSON(t, h, "POST", "/api/v1/ai/chat", admin,
		map[string]any{"message": "server slow, my password=hunter2secret please help"})
	if code != 200 {
		t.Fatalf("chat %d %v", code, out)
	}
	if gotAuth != "Bearer sk-test-secret-key-123" {
		t.Fatalf("provider auth %q", gotAuth)
	}
	if strings.Contains(gotBody, "hunter2secret") {
		t.Fatal("secret in user message was not redacted before provider call")
	}
	actions := out["data"].(map[string]any)["suggested_actions"].([]any)
	if len(actions) != 1 || actions[0].(map[string]any)["action"] != "service.restart" {
		t.Fatalf("allowlist filtering failed: %v", actions)
	}
	// Action without confirm -> 400.
	code, _ = doJSON(t, h, "POST", "/api/v1/ai/actions", admin,
		map[string]any{"action": "service.restart", "params": map[string]any{"service": "nginx"}})
	if code != 400 {
		t.Fatalf("unconfirmed action should 400, got %d", code)
	}
	// Confirmed allowlisted action runs (stub systemctl in testAppV5).
	code, out = doJSON(t, h, "POST", "/api/v1/ai/actions", admin,
		map[string]any{"action": "service.restart", "params": map[string]any{"service": "nginx"}, "confirm": true})
	if code != 200 {
		t.Fatalf("confirmed action %d %v", code, out)
	}
	// Non-allowlisted even with confirm -> 400.
	code, _ = doJSON(t, h, "POST", "/api/v1/ai/actions", admin,
		map[string]any{"action": "shell.exec", "params": map[string]any{"cmd": "id"}, "confirm": true})
	if code != 400 {
		t.Fatalf("shell action should 400, got %d", code)
	}
	if redactContext("token=abc123456789") == "token=abc123456789" {
		t.Fatal("redactContext failed")
	}
}

func TestCloudProvidersStubbed(t *testing.T) {
	h, a, _ := testAppV5(t)
	admin := a.sessions.create("usr_admin")
	// No token: list honest 503; create records only.
	code, _ := doJSON(t, h, "GET", "/api/v1/cloud/hetzner/servers", admin, nil)
	if code != 503 {
		t.Fatalf("list without token should 503, got %d", code)
	}
	code, out := doJSON(t, h, "POST", "/api/v1/cloud/hetzner/servers", admin,
		map[string]any{"name": "web-01", "region": "fsn1", "size": "cx22"})
	if code != 201 || !strings.Contains(fmt.Sprint(out), "recorded_no_token") {
		t.Fatalf("create without token %d %v", code, out)
	}
	// Stub provider handling hetzner/do/vultr/cloudflare shapes.
	var lastAuth string
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/servers") && r.Method == "GET":
			fmt.Fprint(w, `{"servers":[{"id":1,"name":"web-01","status":"running","public_net":{"ipv4":{"ip":"203.0.113.5"}},"datacenter":{"name":"fsn1-dc14"},"server_type":{"name":"cx22"}}]}`)
		case strings.HasSuffix(r.URL.Path, "/servers") && r.Method == "POST":
			w.WriteHeader(201)
			fmt.Fprint(w, `{"server":{"id":2,"name":"web-02","status":"initializing"}}`)
		case strings.HasSuffix(r.URL.Path, "/droplets"):
			fmt.Fprint(w, `{"droplets":[{"id":9,"name":"do-01","status":"active","size_slug":"s-1vcpu-1gb","region":{"slug":"fra1"},"networks":{"v4":[{"ip_address":"203.0.113.6"}]}}]}`)
		case strings.HasSuffix(r.URL.Path, "/instances"):
			fmt.Fprint(w, `{"instances":[{"id":"abc","label":"v-01","name":"v-01","status":"active","main_ip":"203.0.113.7","region":"fra","plan":"vc2-1c-1gb"}]}`)
		case strings.Contains(r.URL.Path, "/dns_records") && r.Method == "GET":
			fmt.Fprint(w, `{"result":[{"id":"cf1","type":"A","name":"demo-shop.example.com","content":"203.0.113.10"}]}`)
		case strings.Contains(r.URL.Path, "/dns_records"):
			fmt.Fprint(w, `{"success":true,"result":{"id":"cf2"}}`)
		default:
			w.WriteHeader(404)
			fmt.Fprint(w, `{"error":"not found"}`)
		}
	}))
	defer stub.Close()
	for _, p := range []string{"hetzner", "digitalocean", "vultr", "cloudflare"} {
		a.store.SetSetting("cloud."+p+".base_url", stub.URL)
		code, out = doJSON(t, h, "PUT", "/api/v1/cloud/providers/"+p, admin,
			map[string]any{"token": "tok-" + p + "-secret-123456"})
		if code != 200 || strings.Contains(fmt.Sprint(out), "secret-123456") {
			t.Fatalf("put token %s %d %v", p, code, out)
		}
	}
	code, out = doJSON(t, h, "GET", "/api/v1/cloud/hetzner/servers", admin, nil)
	if code != 200 || !strings.Contains(fmt.Sprint(out), "203.0.113.5") {
		t.Fatalf("hetzner list %d %v", code, out)
	}
	if lastAuth != "Bearer tok-hetzner-secret-123456" {
		t.Fatalf("cloud auth header %q", lastAuth)
	}
	code, out = doJSON(t, h, "GET", "/api/v1/cloud/digitalocean/servers", admin, nil)
	if code != 200 || !strings.Contains(fmt.Sprint(out), "do-01") {
		t.Fatalf("do list %d %v", code, out)
	}
	code, out = doJSON(t, h, "GET", "/api/v1/cloud/vultr/servers", admin, nil)
	if code != 200 || !strings.Contains(fmt.Sprint(out), "203.0.113.7") {
		t.Fatalf("vultr list %d %v", code, out)
	}
	code, out = doJSON(t, h, "POST", "/api/v1/cloud/hetzner/servers", admin,
		map[string]any{"name": "web-02", "region": "fsn1", "size": "cx22"})
	if code != 201 || !strings.Contains(fmt.Sprint(out), "created") {
		t.Fatalf("hetzner create %d %v", code, out)
	}
	// Cloudflare sync: seed zone_1 has A(@)=203.0.113.10 unchanged,
	// MX + TXT created.
	code, out = doJSON(t, h, "POST", "/api/v1/cloud/cloudflare/dns-sync", admin,
		map[string]any{"zone_id": "zone_1", "cf_zone_id": "cfzone123"})
	if code != 200 {
		t.Fatalf("cf sync %d %v", code, out)
	}
	data := out["data"].(map[string]any)
	if data["unchanged"].(float64) != 1 || data["created"].(float64) != 2 || data["failed"].(float64) != 0 {
		t.Fatalf("cf sync counts %v", data)
	}
}

func TestRBACCustomRoles(t *testing.T) {
	h, a, _ := testAppV5(t)
	admin := a.sessions.create("usr_admin")
	code, out := doJSON(t, h, "POST", "/api/v1/rbac/roles", admin,
		map[string]any{"name": "Viewer", "permissions": []string{"websites.view", "monitoring.view"}})
	if code != 201 {
		t.Fatalf("create role %d %v", code, out)
	}
	roleID := out["data"].(map[string]any)["id"].(string)
	code, _ = doJSON(t, h, "POST", "/api/v1/rbac/roles", admin,
		map[string]any{"name": "Bad", "permissions": []string{"root.everything"}})
	if code != 400 {
		t.Fatalf("unknown permission should 400, got %d", code)
	}
	// Assign to customer; website creation now permission-gated.
	code, out = doJSON(t, h, "POST", "/api/v1/rbac/assign", admin,
		map[string]any{"user_id": "usr_customer", "role_id": roleID})
	if code != 200 {
		t.Fatalf("assign %d %v", code, out)
	}
	customer := a.sessions.create("usr_customer")
	code, out = doJSON(t, h, "POST", "/api/v1/websites", customer,
		map[string]any{"domain": "rbac-blocked.example.com"})
	if code != 403 {
		t.Fatalf("custom role without websites.create should 403, got %d %v", code, out)
	}
	code, out = doJSON(t, h, "GET", "/api/v1/rbac/me", customer, nil)
	if code != 200 || !strings.Contains(fmt.Sprint(out), "websites.view") {
		t.Fatalf("rbac me %d %v", code, out)
	}
	// Legacy reseller (no custom role) unaffected.
	reseller := a.sessions.create("usr_reseller")
	if !a.hasPermission(mustUser(t, a, "usr_reseller"), "websites.create") {
		t.Fatal("legacy user should keep role behaviour")
	}
	_ = reseller
	// Delete role unassigns.
	code, _ = doJSON(t, h, "DELETE", "/api/v1/rbac/roles/"+roleID, admin, nil)
	if code != 200 || mustUser(t, a, "usr_customer").CustomRoleID != "" {
		t.Fatalf("delete role %d custom=%q", code, mustUser(t, a, "usr_customer").CustomRoleID)
	}
	// Audit recorded.
	found := false
	for _, rec := range a.store.Resources("audit_logs") {
		if strings.HasPrefix(fieldStr(rec, "action"), "rbac.") {
			found = true
		}
	}
	if !found {
		t.Fatal("rbac audit missing")
	}
}

func mustUser(t *testing.T, a *app, id string) *User {
	t.Helper()
	u, ok := a.store.UserByID(id)
	if !ok {
		t.Fatalf("user %s missing", id)
	}
	return u
}

func TestOIDCDiscoveryAndLoginSkeleton(t *testing.T) {
	h, a, _ := testAppV5(t)
	admin := a.sessions.create("usr_admin")
	var stub *httptest.Server
	stub = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"userinfo_endpoint":%q,"jwks_uri":%q}`,
				stub.URL, stub.URL+"/authorize", stub.URL+"/token", stub.URL+"/userinfo", stub.URL+"/jwks")
		case "/token":
			fmt.Fprint(w, `{"access_token":"stub-access","token_type":"Bearer"}`)
		case "/userinfo":
			fmt.Fprint(w, `{"email":"admin@lirapanel.local","email_verified":true}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer stub.Close()
	code, out := doJSON(t, h, "PUT", "/api/v1/sso/settings", admin, map[string]any{
		"enabled": true, "issuer": stub.URL, "client_id": "lirapanel",
		"client_secret": "sso-secret-123", "redirect_uri": "http://panel.example.com/api/v1/sso/callback"})
	if code != 200 || strings.Contains(fmt.Sprint(out), "sso-secret") {
		t.Fatalf("put sso %d %v", code, out)
	}
	code, out = doJSON(t, h, "POST", "/api/v1/sso/test", admin, nil)
	if code != 200 || !strings.Contains(fmt.Sprint(out), "/authorize") {
		t.Fatalf("sso test %d %v", code, out)
	}
	// Login redirect carries PKCE + state; capture state for callback.
	req := httptest.NewRequest("GET", "/api/v1/sso/login", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 302 {
		t.Fatalf("sso login should 302, got %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if !strings.Contains(loc, "code_challenge=") || !strings.Contains(loc, "state=") {
		t.Fatalf("authorize URL missing PKCE/state: %s", loc)
	}
	state := ""
	for _, part := range strings.Split(loc, "&") {
		if strings.HasPrefix(part, "state=") {
			state = strings.TrimPrefix(part, "state=")
		}
	}
	// This stub IdP issues no id_token: callback must reject by
	// default (JWKS verification is required, rc1)...
	code, out = doJSON(t, h, "GET", "/api/v1/sso/callback?code=abc&state="+state, "", nil)
	if code != 401 {
		t.Fatalf("sso callback without id_token should 401, got %d %v", code, out)
	}
	// ...until the admin explicitly opts in to userinfo-only mode.
	code, out = doJSON(t, h, "PUT", "/api/v1/sso/settings", admin, map[string]any{
		"allow_userinfo_only": true})
	if code != 200 || out["data"].(map[string]any)["allow_userinfo_only"] != true {
		t.Fatalf("put allow_userinfo_only %d %v", code, out)
	}
	req = httptest.NewRequest("GET", "/api/v1/sso/login", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	state = ""
	for _, part := range strings.Split(rec.Header().Get("Location"), "&") {
		if strings.HasPrefix(part, "state=") {
			state = strings.TrimPrefix(part, "state=")
		}
	}
	code, out = doJSON(t, h, "GET", "/api/v1/sso/callback?code=abc&state="+state, "", nil)
	if code != 200 || out["token"] == "" || out["token"] == nil {
		t.Fatalf("sso callback (userinfo-only opt-in) %d %v", code, out)
	}
	// State is single-use.
	code, _ = doJSON(t, h, "GET", "/api/v1/sso/callback?code=abc&state="+state, "", nil)
	if code != 400 {
		t.Fatalf("reused state should 400, got %d", code)
	}
	_ = json.Marshal
}

func TestWebServerTemplates(t *testing.T) {
	h, a, _ := testAppV5(t)
	admin := a.sessions.create("usr_admin")
	code, out := doJSON(t, h, "GET", "/api/v1/webserver", admin, nil)
	if code != 200 || out["data"].(map[string]any)["current"] != "nginx" {
		t.Fatalf("webserver get %d %v", code, out)
	}
	for _, kind := range []string{"nginx", "apache", "openlitespeed"} {
		code, out = doJSON(t, h, "POST", "/api/v1/webserver/preview", admin,
			map[string]any{"web_server": kind, "domain": "shop.example.com", "php_version": "8.2"})
		if code != 200 {
			t.Fatalf("preview %s %d %v", kind, code, out)
		}
		data := out["data"].(map[string]any)
		if data["valid"] != true || !strings.Contains(data["config"].(string), "shop.example.com") {
			t.Fatalf("preview %s invalid: %v", kind, data)
		}
	}
	if errs := validateWebServerTemplate("apache", "shop.example.com", "<VirtualHost *:80>\nServerName x\n"); len(errs) == 0 {
		t.Fatal("unbalanced apache template should fail validation")
	}
	code, out = doJSON(t, h, "PUT", "/api/v1/webserver", admin, map[string]any{"web_server": "apache"})
	if code != 200 || !strings.Contains(fmt.Sprint(out), "manual") {
		t.Fatalf("put webserver %d %v", code, out)
	}
	code, out = doJSON(t, h, "GET", "/api/v1/webserver", admin, nil)
	if out["data"].(map[string]any)["current"] != "apache" {
		t.Fatalf("choice not recorded %v", out)
	}
}
