// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc14: search isolation, notifications read state, onboarding,
// security/server/website health, clone validation/conflict,
// audit export scoping, cron presets, optimize/cache
// demo honesty, account 360 scoping.

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func rc14App(t *testing.T) (http.Handler, *memoryStore, map[string]string) {
	t.Helper()
	store := seedStore()
	a := &app{store: store, sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), demo: true}
	tokens := map[string]string{
		"admin":    a.sessions.create("usr_admin"),
		"reseller": a.sessions.create("usr_reseller"),
		"customer": a.sessions.create("usr_customer"),
	}
	return a.routes(), store, tokens
}

func rc14Raw(t *testing.T, h http.Handler, method, path, token string) (int, string, http.Header) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String(), rec.Header()
}

func rc14Data(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	data, ok := out["data"].(map[string]any)
	if !ok {
		t.Fatalf("missing data object: %v", out)
	}
	return data
}

func TestRC14SearchIsolation(t *testing.T) {
	h, store, tok := rc14App(t)
	store.CreateResource("docker_stacks", Resource{
		OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"name": "acme-stack", "status": "running"}})

	code, out := do(t, h, "GET", "/api/v1/search?q=example.com", tok["customer"], "")
	if code != 200 {
		t.Fatalf("customer search: %d %v", code, out)
	}
	results := rc14Data(t, out)["results"].([]any)
	for _, r := range results {
		title := r.(map[string]any)["title"].(string)
		if strings.Contains(title, "demo-") {
			t.Fatalf("customer search leaked another account's record: %v", r)
		}
	}
	if len(results) == 0 {
		t.Fatal("customer should find their own acme records")
	}
	// Accounts are not searchable by customers; docker stack is own-only.
	_, out = do(t, h, "GET", "/api/v1/search?q=reseller@lirapanel.local", tok["customer"], "")
	if n := len(rc14Data(t, out)["results"].([]any)); n != 0 {
		t.Fatalf("customer account search leaked %d results", n)
	}
	_, out = do(t, h, "GET", "/api/v1/search?q=acme-stack", tok["customer"], "")
	if n := len(rc14Data(t, out)["results"].([]any)); n != 1 {
		t.Fatalf("customer docker search: %d results, want 1", n)
	}
	_, out = do(t, h, "GET", "/api/v1/search?q=acme-stack", tok["reseller"], "")
	if n := len(rc14Data(t, out)["results"].([]any)); n != 0 {
		t.Fatalf("reseller docker search leaked %d results", n)
	}
	_, out = do(t, h, "GET", "/api/v1/search?q=example.com", tok["admin"], "")
	if n := len(rc14Data(t, out)["results"].([]any)); n < 4 {
		t.Fatalf("admin search should span accounts, got %d", n)
	}
	if code, _ := do(t, h, "GET", "/api/v1/search?q=x", "", ""); code != 401 {
		t.Fatalf("unauthenticated search: %d, want 401", code)
	}
}

func TestRC14NotificationsRead(t *testing.T) {
	h, store, tok := rc14App(t)
	store.CreateResource("invoices", Resource{
		OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"number": "INV-TEST-1", "description": "Hosting",
			"amount": 49.0, "currency": "USD", "status": "overdue", "due_date": "2020-01-01"}})
	store.CreateResource("tickets", Resource{
		OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"subject": "Site down", "status": "open", "priority": "high"}})

	code, out := do(t, h, "GET", "/api/v1/notifications", tok["customer"], "")
	if code != 200 {
		t.Fatalf("notifications: %d %v", code, out)
	}
	data := rc14Data(t, out)
	items := data["items"].([]any)
	unread := int(data["unread_count"].(float64))
	if unread != len(items) || unread == 0 {
		t.Fatalf("unread %d vs items %d", unread, len(items))
	}
	kinds := map[string]bool{}
	var announcementID string
	for _, it := range items {
		m := it.(map[string]any)
		kinds[m["kind"].(string)] = true
		if m["kind"] == "announcement" {
			announcementID = m["id"].(string)
		}
	}
	if kinds["invoice"] {
		t.Fatal("invoices must not surface in notifications (the project owner rc14 correction)")
	}
	for _, want := range []string{"announcement", "ticket", "website_suspended", "security"} {
		if !kinds[want] {
			t.Fatalf("missing %s notification in %v", want, kinds)
		}
	}
	// Admin reading the shared announcement must not mark it read for
	// the customer (read state is owner-scoped).
	if code, _ := do(t, h, "POST", "/api/v1/notifications/read", tok["admin"],
		`{"ids":["`+announcementID+`"]}`); code != 200 {
		t.Fatalf("admin read: %d", code)
	}
	_, out = do(t, h, "GET", "/api/v1/notifications", tok["customer"], "")
	if got := int(rc14Data(t, out)["unread_count"].(float64)); got != unread {
		t.Fatalf("customer unread changed by admin read: %d != %d", got, unread)
	}
	code, out = do(t, h, "POST", "/api/v1/notifications/read", tok["customer"],
		`{"ids":["`+announcementID+`","security:2fa:usr_customer"]}`)
	if code != 200 {
		t.Fatalf("customer read: %d %v", code, out)
	}
	if got := int(rc14Data(t, out)["unread_count"].(float64)); got != unread-2 {
		t.Fatalf("unread after read: %d, want %d", got, unread-2)
	}
	_, out = do(t, h, "GET", "/api/v1/notifications", tok["customer"], "")
	for _, it := range rc14Data(t, out)["items"].([]any) {
		m := it.(map[string]any)
		if m["id"] == announcementID && m["read"] != true {
			t.Fatal("announcement should now be read for customer")
		}
	}
}

func TestRC14OnboardingAndScores(t *testing.T) {
	h, _, tok := rc14App(t)
	code, out := do(t, h, "GET", "/api/v1/onboarding", tok["customer"], "")
	if code != 200 {
		t.Fatalf("onboarding: %d %v", code, out)
	}
	data := rc14Data(t, out)
	items := data["items"].([]any)
	done := 0
	byID := map[string]bool{}
	for _, it := range items {
		m := it.(map[string]any)
		byID[m["id"].(string)] = m["done"].(bool)
		if m["done"].(bool) {
			done++
		}
	}
	if !byID["website"] || byID["2fa"] {
		t.Fatalf("onboarding states wrong: %v", byID)
	}
	if int(data["percent"].(float64)) != done*100/len(items) {
		t.Fatalf("percent %v inconsistent with %d/%d", data["percent"], done, len(items))
	}

	code, out = do(t, h, "GET", "/api/v1/security/score", tok["customer"], "")
	if code != 200 {
		t.Fatalf("security score: %d %v", code, out)
	}
	data = rc14Data(t, out)
	if data["demo"] != true || data["grade"] == "" {
		t.Fatalf("security score demo/grade: %v", data)
	}
	statusByID := map[string]string{}
	for _, c := range data["checks"].([]any) {
		m := c.(map[string]any)
		statusByID[m["id"].(string)] = m["status"].(string)
	}
	if statusByID["2fa"] != "fail" || statusByID["firewall"] != "warn" ||
		statusByID["fail2ban"] != "warn" || statusByID["modsecurity"] != "warn" {
		t.Fatalf("security checks wrong (demo must be honest warn): %v", statusByID)
	}
	if len(data["recommendations"].([]any)) == 0 {
		t.Fatal("expected recommendations")
	}

	if code, _ := do(t, h, "GET", "/api/v1/server/health-score", tok["customer"], ""); code != 403 {
		t.Fatalf("customer server health: %d, want 403", code)
	}
	code, out = do(t, h, "GET", "/api/v1/server/health-score", tok["admin"], "")
	if code != 200 {
		t.Fatalf("server health: %d %v", code, out)
	}
	data = rc14Data(t, out)
	if data["demo"] != true || data["metrics"] == nil || len(data["services"].([]any)) == 0 {
		t.Fatalf("server health payload: %v", data)
	}
}

func TestRC14WebsiteHealth(t *testing.T) {
	h, _, tok := rc14App(t)
	// web_4 is the customer's suspended, no-SSL site.
	code, out := do(t, h, "GET", "/api/v1/websites/web_4/health", tok["customer"], "")
	if code != 200 {
		t.Fatalf("website health: %d %v", code, out)
	}
	data := rc14Data(t, out)
	statusByID := map[string]string{}
	for _, c := range data["checks"].([]any) {
		m := c.(map[string]any)
		statusByID[m["id"].(string)] = m["status"].(string)
	}
	if statusByID["status"] != "fail" || statusByID["ssl"] != "fail" {
		t.Fatalf("health checks wrong: %v", statusByID)
	}
	if code, _ := do(t, h, "GET", "/api/v1/websites/web_4/health", tok["reseller"], ""); code != 404 {
		t.Fatalf("reseller health of customer site: %d, want 404", code)
	}
	code, out = do(t, h, "GET", "/api/v1/websites/web_1/health", tok["admin"], "")
	if code != 200 || rc14Data(t, out)["domain"] != "demo-shop.example.com" {
		t.Fatalf("admin website health: %d %v", code, out)
	}
}

func TestRC14CloneValidationAndConflict(t *testing.T) {
	h, store, tok := rc14App(t)
	if code, _ := do(t, h, "POST", "/api/v1/websites/web_1/clone", tok["admin"],
		`{"domain":"not a domain"}`); code != 400 {
		t.Fatalf("invalid clone domain: %d, want 400", code)
	}
	if code, _ := do(t, h, "POST", "/api/v1/websites/web_1/clone", tok["admin"],
		`{"domain":"demo-shop.example.com"}`); code != 400 {
		t.Fatalf("same-domain clone: %d, want 400", code)
	}
	if code, _ := do(t, h, "POST", "/api/v1/websites/web_1/clone", tok["admin"],
		`{"domain":"demo-blog.example.com"}`); code != 409 {
		t.Fatalf("conflicting clone domain: %d, want 409", code)
	}
	if code, _ := do(t, h, "POST", "/api/v1/websites/web_1/clone", tok["customer"],
		`{"domain":"stolen.example.com"}`); code != 404 {
		t.Fatalf("customer cloning another account's site: %d, want 404", code)
	}
	code, out := do(t, h, "POST", "/api/v1/websites/web_1/clone", tok["admin"],
		`{"domain":"staging-shop.example.com"}`)
	if code != 201 {
		t.Fatalf("clone: %d %v", code, out)
	}
	created := rc14Data(t, out)
	if created["kind"] != "staging" || created["owner_id"] != "usr_reseller" ||
		created["php_version"] != "8.3" {
		t.Fatalf("clone record wrong: %v", created)
	}
	access := out["access"].(map[string]any)
	if access["site_url"] != "http://staging-shop.example.com" {
		t.Fatalf("clone access card: %v", access)
	}
	if out["files_copied"].(float64) != 0 || out["demo"] != true {
		t.Fatalf("demo clone must not claim copied files: %v", out)
	}
	zoneFound, mailFound := false, false
	for _, z := range store.Resources("dns_zones") {
		if fieldStr(z, "domain") == "staging-shop.example.com" {
			zoneFound = true
		}
	}
	for _, m := range store.Resources("mail_domains") {
		if fieldStr(m, "domain") == "staging-shop.example.com" {
			mailFound = true
		}
	}
	if !zoneFound || !mailFound {
		t.Fatalf("clone services missing: zone=%v mail=%v", zoneFound, mailFound)
	}
}

func TestRC14AuditExportAndActivity(t *testing.T) {
	h, store, tok := rc14App(t)
	store.CreateResource("audit_logs", Resource{
		OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"action": "website.create", "target": "acme.example.com",
			"detail": "ok", "email": "customer@lirapanel.local", "ip": "192.0.2.1"}})
	store.CreateResource("audit_logs", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_reseller",
		Fields: map[string]any{"action": "=formula-injection", "target": "demo.example.com",
			"detail": "ok", "email": "reseller@lirapanel.local", "ip": "192.0.2.2"}})
	store.CreateResource("login_history", Resource{
		OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"email": "customer@lirapanel.local", "ip": "192.0.2.1",
			"success": true, "detail": "ok"}})

	code, body, header := rc14Raw(t, h, "GET", "/api/v1/security/audit/export", tok["customer"])
	if code != 200 || !strings.Contains(header.Get("Content-Type"), "text/csv") {
		t.Fatalf("audit export: %d %v", code, header.Get("Content-Type"))
	}
	if !strings.Contains(body, "website.create") || strings.Contains(body, "reseller@") {
		t.Fatalf("customer audit export scope wrong:\n%s", body)
	}
	_, body, _ = rc14Raw(t, h, "GET", "/api/v1/security/audit/export", tok["admin"])
	if !strings.Contains(body, "website.create") || !strings.Contains(body, "'=formula-injection") {
		t.Fatalf("admin audit export / CSV injection guard:\n%s", body)
	}

	code, out := do(t, h, "GET", "/api/v1/activity", tok["customer"], "")
	if code != 200 {
		t.Fatalf("activity: %d %v", code, out)
	}
	items := rc14Data(t, out)["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("customer activity: %d items, want audit+login", len(items))
	}
	_, out = do(t, h, "GET", "/api/v1/activity?limit=1", tok["customer"], "")
	if n := len(rc14Data(t, out)["items"].([]any)); n != 1 {
		t.Fatalf("activity limit: %d, want 1", n)
	}
	_, out = do(t, h, "GET", "/api/v1/activity", tok["reseller"], "")
	for _, it := range rc14Data(t, out)["items"].([]any) {
		if it.(map[string]any)["email"] == "customer@lirapanel.local" {
			t.Fatal("reseller activity leaked unrelated customer rows")
		}
	}
}

func TestRC14CronPresetsOptimizeCacheAnd360(t *testing.T) {
	h, store, tok := rc14App(t)
	if code, _ := do(t, h, "GET", "/api/v1/cron/presets", "", ""); code != 401 {
		t.Fatalf("unauthenticated presets: %d, want 401", code)
	}
	code, out := do(t, h, "GET", "/api/v1/cron/presets", tok["customer"], "")
	if code != 200 {
		t.Fatalf("cron presets: %d %v", code, out)
	}
	presets := out["data"].([]any)
	if len(presets) < 10 {
		t.Fatalf("only %d cron presets", len(presets))
	}
	for _, p := range presets {
		m := p.(map[string]any)
		if len(strings.Fields(m["schedule"].(string))) != 5 || m["label"] == "" {
			t.Fatalf("bad preset: %v", m)
		}
	}

	// Demo optimize/cache: honest not_run, owner-scoped.
	code, out = do(t, h, "POST", "/api/v1/databases/db_3/optimize", tok["customer"], "")
	if code != 200 || rc14Data(t, out)["status"] != "not_run" {
		t.Fatalf("demo optimize: %d %v", code, out)
	}
	if code, _ := do(t, h, "POST", "/api/v1/databases/db_1/optimize", tok["customer"], ""); code != 404 {
		t.Fatalf("customer optimizing another account's db: %d, want 404", code)
	}
	code, out = do(t, h, "POST", "/api/v1/websites/web_4/cache/purge", tok["customer"], "")
	if code != 200 || rc14Data(t, out)["status"] != "not_run" {
		t.Fatalf("demo cache purge: %d %v", code, out)
	}
	if code, _ := do(t, h, "POST", "/api/v1/websites/web_1/cache/purge", tok["customer"], ""); code != 404 {
		t.Fatalf("customer purging another account's site: %d, want 404", code)
	}

	// Account 360 scoping.
	if code, _ := do(t, h, "GET", "/api/v1/accounts/usr_customer/360", tok["customer"], ""); code != 403 {
		t.Fatalf("customer 360: %d, want 403", code)
	}
	if code, _ := do(t, h, "GET", "/api/v1/accounts/usr_customer/360", tok["reseller"], ""); code != 404 {
		t.Fatalf("reseller 360 of non-own customer: %d, want 404", code)
	}
	code, out = do(t, h, "GET", "/api/v1/accounts/usr_customer/360", tok["admin"], "")
	if code != 200 {
		t.Fatalf("admin 360: %d %v", code, out)
	}
	data := rc14Data(t, out)
	if _, present := data["invoices"]; present {
		t.Fatal("360 must not surface invoices (the project owner rc14 correction)")
	}
	if data["user"].(map[string]any)["email"] != "customer@lirapanel.local" ||
		int(data["usage"].(map[string]any)["websites"].(float64)) != 1 {
		t.Fatalf("360 payload wrong: %v", data)
	}
	cust, _ := store.UserByID("usr_customer")
	cust.ParentID = "usr_reseller"
	if code, _ := do(t, h, "GET", "/api/v1/accounts/usr_customer/360", tok["reseller"], ""); code != 200 {
		t.Fatalf("reseller 360 of own customer: %d, want 200", code)
	}
}
