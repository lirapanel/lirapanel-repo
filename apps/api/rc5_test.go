// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc5 user-dashboard tests: dashboard isolation/usage, announcements,
// impersonation rules + audit, admin-only read restrictions, owner-scoped
// cron, customer plan scoping.

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func rc5App(t *testing.T) (http.Handler, *app) {
	t.Helper()
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), demo: true}
	return a.routes(), a
}

func rc5Data(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	data, ok := out["data"].(map[string]any)
	if !ok {
		t.Fatalf("response has no data object: %v", out)
	}
	return data
}

func rc5Dashboard(t *testing.T, h http.Handler, token string) map[string]any {
	t.Helper()
	code, out := do(t, h, "GET", "/api/v1/me/dashboard", token, "")
	if code != http.StatusOK {
		t.Fatalf("dashboard: %d %v", code, out)
	}
	return rc5Data(t, out)
}

func rc5AddUser(a *app, id, org, email string, role Role, parentID, planID string) *User {
	return a.store.CreateUser(&User{ID: id, OrganizationID: org, Email: email,
		Name: email, Role: role, ParentID: parentID, PlanID: planID, Status: "active"})
}

func TestRC5CustomerDashboardIsolation(t *testing.T) {
	h, a := rc5App(t)
	// Another customer in the SAME org: isolation must be by owner, not org.
	rc5AddUser(a, "usr_other", "org_acme", "other@example.com", RoleCustomer, "", "plan_starter")
	a.store.CreateWebsite(Website{OrganizationID: "org_acme", OwnerID: "usr_other",
		Domain: "other.example.com", ServerID: "srv_sgp1", Status: "active", DiskMB: 9999})
	a.store.CreateResource("databases", Resource{OrganizationID: "org_acme", OwnerID: "usr_other",
		Fields: map[string]any{"name": "other_db", "size_mb": 777}})
	a.store.CreateResource("invoices", Resource{OrganizationID: "org_acme", OwnerID: "usr_other",
		Fields: map[string]any{"number": "INV-OTHER", "amount": 500.0, "status": "unpaid", "due_date": "2026-01-01"}})
	a.store.CreateResource("tickets", Resource{OrganizationID: "org_acme", OwnerID: "usr_other",
		Fields: map[string]any{"subject": "other ticket", "status": "open"}})
	// Own invoices: overdue + unpaid due, paid excluded; sorted due asc.
	a.store.CreateResource("invoices", Resource{OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"number": "INV-LATE", "amount": 20.0, "status": "unpaid", "due_date": "2027-02-01"}})
	a.store.CreateResource("invoices", Resource{OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"number": "INV-EARLY", "amount": 9.99, "status": "overdue", "due_date": "2026-01-15"}})
	a.store.CreateResource("invoices", Resource{OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"number": "INV-PAID", "amount": 100.0, "status": "paid", "due_date": "2025-01-01"}})
	a.store.CreateResource("tickets", Resource{OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"subject": "my open ticket", "status": "open"}})
	a.store.CreateResource("tickets", Resource{OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"subject": "my closed ticket", "status": "closed"}})
	// Legacy no-owner record in the customer's org must never count.
	a.store.CreateResource("databases", Resource{OrganizationID: "org_acme",
		Fields: map[string]any{"name": "legacy_db", "size_mb": 555}})

	dash := rc5Dashboard(t, h, a.sessions.create("usr_customer"))

	if dash["user"].(map[string]any)["email"] != "customer@lirapanel.local" {
		t.Fatalf("dashboard user: %v", dash["user"])
	}
	if dash["plan"].(map[string]any)["name"] != "Growth" {
		t.Fatalf("dashboard plan: %v", dash["plan"])
	}
	sites := dash["websites"].([]any)
	if len(sites) != 1 || sites[0].(map[string]any)["domain"] != "acme-portfolio.example.com" {
		t.Fatalf("customer websites leaked or missing: %v", sites)
	}
	due := dash["invoices_due"].([]any)
	if len(due) != 2 ||
		due[0].(map[string]any)["fields"].(map[string]any)["number"] != "INV-EARLY" ||
		due[1].(map[string]any)["fields"].(map[string]any)["number"] != "INV-LATE" {
		t.Fatalf("invoices_due wrong: %v", due)
	}
	if dash["invoices_due_total"].(float64) != 29.99 || dash["currency"] != "USD" {
		t.Fatalf("invoices_due_total/currency: %v %v", dash["invoices_due_total"], dash["currency"])
	}
	if dash["tickets_open_count"].(float64) != 1 ||
		dash["tickets_open"].([]any)[0].(map[string]any)["fields"].(map[string]any)["subject"] != "my open ticket" {
		t.Fatalf("tickets_open wrong: %v", dash["tickets_open"])
	}
	usage := dash["usage"].(map[string]any)
	// disk = website 410 + own db 42 + own mailbox 501 (seed, owner-scoped)
	if usage["disk_mb"].(float64) != 953 {
		t.Fatalf("disk_mb=%v want 953", usage["disk_mb"])
	}
	if usage["disk_limit_mb"].(float64) != 25600 || usage["bandwidth_limit_mb"].(float64) != 256000 ||
		usage["websites_limit"].(float64) != 10 || usage["databases_limit"].(float64) != 20 ||
		usage["email_limit"].(float64) != 50 {
		t.Fatalf("plan quotas wrong: %v", usage)
	}
	if usage["bandwidth_mb"] != nil || usage["bandwidth_reported"] != false {
		t.Fatalf("bandwidth must be null/unreported: %v", usage)
	}
	if usage["websites"].(float64) != 1 || usage["databases"].(float64) != 1 ||
		usage["email_accounts"].(float64) != 1 || usage["backups"].(float64) != 1 ||
		usage["domains"].(float64) != 1 || usage["ftp_accounts"].(float64) != 0 ||
		usage["cron_jobs"].(float64) != 0 {
		t.Fatalf("usage counts wrong: %v", usage)
	}
	if len(dash["customers"].([]any)) != 0 {
		t.Fatalf("customer must not get a customers list: %v", dash["customers"])
	}
	if len(dash["announcements"].([]any)) == 0 {
		t.Fatal("dashboard should include announcements")
	}
	imp := dash["impersonation"].(map[string]any)
	if imp["active"] != false || imp["actor_email"] != "" {
		t.Fatalf("impersonation should be inactive: %v", imp)
	}
}

func TestRC5ResellerDashboardCustomersAndTotals(t *testing.T) {
	h, a := rc5App(t)
	rc5AddUser(a, "usr_sub", "org_demo", "sub@example.com", RoleCustomer, "usr_reseller", "plan_starter")
	a.store.CreateWebsite(Website{OrganizationID: "org_demo", OwnerID: "usr_sub",
		Domain: "sub.example.com", ServerID: "srv_fra1", Status: "active", DiskMB: 100})
	a.store.CreateResource("databases", Resource{OrganizationID: "org_demo", OwnerID: "usr_sub",
		Fields: map[string]any{"name": "sub_db", "size_mb": 10}})
	a.store.CreateResource("mailboxes", Resource{OrganizationID: "org_demo", OwnerID: "usr_sub",
		Fields: map[string]any{"address": "hi@sub.example.com", "used_mb": 5}})
	a.store.CreateResource("invoices", Resource{OrganizationID: "org_demo", OwnerID: "usr_sub",
		Fields: map[string]any{"number": "INV-SUB", "amount": 15.0, "status": "unpaid", "due_date": "2027-03-01"}})
	// A customer of nobody / another org must not appear for the reseller.
	dash := rc5Dashboard(t, h, a.sessions.create("usr_reseller"))
	customers := dash["customers"].([]any)
	if len(customers) != 1 {
		t.Fatalf("reseller customers=%v want 1", customers)
	}
	c := customers[0].(map[string]any)
	if c["id"] != "usr_sub" || c["websites_count"].(float64) != 1 ||
		c["databases_count"].(float64) != 1 || c["email_count"].(float64) != 1 ||
		c["disk_mb"].(float64) != 115 || c["plan_name"] != "Starter" {
		t.Fatalf("customer summary wrong: %v", c)
	}
	usage := dash["usage"].(map[string]any)
	// Reseller totals = self + own customers. Seed reseller disk:
	// websites 1240+860+2310, dbs 184+96, mailboxes 312+88 = 5090; +115.
	if usage["disk_mb"].(float64) != 5205 || usage["websites"].(float64) != 4 ||
		usage["databases"].(float64) != 3 || usage["email_accounts"].(float64) != 3 {
		t.Fatalf("reseller usage wrong: %v", usage)
	}
	if len(dash["invoices_due"].([]any)) != 1 || dash["invoices_due_total"].(float64) != 15 {
		t.Fatalf("reseller invoices_due wrong: %v", dash["invoices_due"])
	}
	// Admin sees every customer account.
	adminDash := rc5Dashboard(t, h, a.sessions.create("usr_admin"))
	if len(adminDash["customers"].([]any)) != 2 { // usr_customer + usr_sub
		t.Fatalf("admin customers=%v want 2", adminDash["customers"])
	}
}

func TestRC5ImpersonationAdminFlow(t *testing.T) {
	h, a := rc5App(t)
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/accounts/usr_customer/impersonate", admin, "")
	if code != http.StatusOK {
		t.Fatalf("impersonate: %d %v", code, out)
	}
	data := rc5Data(t, out)
	token, _ := data["token"].(string)
	if token == "" || data["user"].(map[string]any)["email"] != "customer@lirapanel.local" ||
		data["impersonator"].(map[string]any)["email"] != "admin@lirapanel.local" {
		t.Fatalf("impersonate payload wrong: %v", data)
	}
	// /auth/me and dashboard expose the impersonation.
	code, out = do(t, h, "GET", "/api/v1/auth/me", token, "")
	me := rc5Data(t, out)
	imp := me["impersonation"].(map[string]any)
	if code != 200 || me["role"] != "customer" || imp["active"] != true ||
		imp["actor_email"] != "admin@lirapanel.local" {
		t.Fatalf("me while impersonating: %d %v", code, me)
	}
	dash := rc5Dashboard(t, h, token)
	if dash["impersonation"].(map[string]any)["active"] != true {
		t.Fatalf("dashboard impersonation: %v", dash["impersonation"])
	}
	// Account-takeover actions are blocked while impersonating.
	if code, _ := do(t, h, "POST", "/api/v1/auth/change-password", token,
		`{"current_password":"x","new_password":"NewPass!123"}`); code != http.StatusForbidden {
		t.Fatalf("change-password while impersonating: got %d want 403", code)
	}
	if code, _ := do(t, h, "POST", "/api/v1/accounts/usr_reseller/impersonate", token, ""); code != http.StatusForbidden {
		t.Fatalf("chained impersonation: got %d want 403", code)
	}
	// Audit recorded with target + actor.
	found := false
	for _, rec := range a.store.Resources("audit_logs") {
		if fieldStr(rec, "action") == "account.impersonate.start" &&
			fieldStr(rec, "target") == "customer@lirapanel.local" &&
			strings.Contains(fieldStr(rec, "detail"), "admin@lirapanel.local") {
			found = true
		}
	}
	if !found {
		t.Fatal("account.impersonate.start audit record missing")
	}
	// Stop: session deleted, further use is 401.
	code, out = do(t, h, "POST", "/api/v1/auth/stop-impersonation", token, "")
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("stop-impersonation: %d %v", code, out)
	}
	if code, _ := do(t, h, "GET", "/api/v1/auth/me", token, ""); code != http.StatusUnauthorized {
		t.Fatalf("stopped impersonation token should be dead: got %d", code)
	}
	found = false
	for _, rec := range a.store.Resources("audit_logs") {
		if fieldStr(rec, "action") == "account.impersonate.stop" {
			found = true
		}
	}
	if !found {
		t.Fatal("account.impersonate.stop audit record missing")
	}
	// Stopping a normal session is a 400.
	if code, _ := do(t, h, "POST", "/api/v1/auth/stop-impersonation", admin, ""); code != http.StatusBadRequest {
		t.Fatalf("stop non-impersonated: got %d want 400", code)
	}
}

func TestRC5ImpersonationForbiddenCases(t *testing.T) {
	h, a := rc5App(t)
	customer := a.sessions.create("usr_customer")
	reseller := a.sessions.create("usr_reseller")
	admin := a.sessions.create("usr_admin")
	rc5AddUser(a, "usr_sub", "org_demo", "sub@example.com", RoleCustomer, "usr_reseller", "plan_starter")
	rc5AddUser(a, "usr_admin2", "org_demo", "admin2@example.com", RoleSuperAdmin, "", "")
	suspended := rc5AddUser(a, "usr_susp", "org_demo", "susp@example.com", RoleCustomer, "", "")
	suspended.Status = "suspended"

	cases := []struct {
		name, token, target string
		want                int
	}{
		{"customer cannot impersonate", customer, "usr_reseller", http.StatusForbidden},
		{"reseller cannot impersonate non-own customer", reseller, "usr_customer", http.StatusForbidden},
		{"reseller cannot impersonate admin", reseller, "usr_admin", http.StatusForbidden},
		{"admin cannot impersonate super_admin", admin, "usr_admin2", http.StatusForbidden},
		{"admin cannot impersonate self", admin, "usr_admin", http.StatusBadRequest},
		{"admin cannot impersonate suspended", admin, "usr_susp", http.StatusBadRequest},
		{"unknown target", admin, "usr_nope", http.StatusNotFound},
	}
	for _, tc := range cases {
		if code, out := do(t, h, "POST", "/api/v1/accounts/"+tc.target+"/impersonate", tc.token, ""); code != tc.want {
			t.Fatalf("%s: got %d want %d (%v)", tc.name, code, tc.want, out)
		}
	}
	// Reseller CAN impersonate own customer.
	code, out := do(t, h, "POST", "/api/v1/accounts/usr_sub/impersonate", reseller, "")
	if code != http.StatusOK || rc5Data(t, out)["user"].(map[string]any)["id"] != "usr_sub" {
		t.Fatalf("reseller impersonate own customer: %d %v", code, out)
	}
}

func TestRC5Announcements(t *testing.T) {
	h, a := rc5App(t)
	admin := a.sessions.create("usr_admin")
	customer := a.sessions.create("usr_customer")
	reseller := a.sessions.create("usr_reseller")

	code, out := do(t, h, "POST", "/api/v1/announcements", admin,
		`{"title":"Maintenance Sunday","body":"Panel offline 02:00-03:00 UTC","level":"maintenance"}`)
	if code != http.StatusCreated {
		t.Fatalf("create announcement: %d %v", code, out)
	}
	created := rc5Data(t, out)
	id := created["id"].(string)
	if created["fields"].(map[string]any)["level"] != "maintenance" {
		t.Fatalf("announcement fields: %v", created)
	}
	// Customer (different org) reads it, newest first.
	code, out = do(t, h, "GET", "/api/v1/announcements", customer, "")
	list := out["data"].([]any)
	if code != 200 || len(list) < 2 || list[0].(map[string]any)["id"] != id {
		t.Fatalf("customer announcements: %d %v", code, out)
	}
	// Only admin creates/deletes; invalid level rejected.
	if code, _ := do(t, h, "POST", "/api/v1/announcements", customer,
		`{"title":"x","body":"y"}`); code != http.StatusForbidden {
		t.Fatalf("customer create announcement: got %d want 403", code)
	}
	if code, _ := do(t, h, "POST", "/api/v1/announcements", reseller,
		`{"title":"x","body":"y"}`); code != http.StatusForbidden {
		t.Fatalf("reseller create announcement: got %d want 403", code)
	}
	if code, _ := do(t, h, "POST", "/api/v1/announcements", admin,
		`{"title":"x","body":"y","level":"urgent"}`); code != http.StatusBadRequest {
		t.Fatalf("invalid level: got %d want 400", code)
	}
	if code, _ := do(t, h, "DELETE", "/api/v1/announcements/"+id, customer, ""); code != http.StatusForbidden {
		t.Fatalf("customer delete announcement: got %d want 403", code)
	}
	if code, _ := do(t, h, "DELETE", "/api/v1/announcements/"+id, admin, ""); code != http.StatusOK {
		t.Fatalf("admin delete announcement: got %d", code)
	}
	if code, _ := do(t, h, "DELETE", "/api/v1/announcements/"+id, admin, ""); code != http.StatusNotFound {
		t.Fatalf("delete missing announcement: got %d want 404", code)
	}
}

func TestRC5CustomerForbiddenAdminReads(t *testing.T) {
	h, a := rc5App(t)
	customer := a.sessions.create("usr_customer")
	reseller := a.sessions.create("usr_reseller")
	paths := []string{
		"/api/v1/servers", "/api/v1/servers/srv_sgp1",
		"/api/v1/servers/srv_sgp1/metrics", "/api/v1/servers/srv_sgp1/services",
		"/api/v1/system/metrics", "/api/v1/system/services", "/api/v1/system/firewall",
		"/api/v1/docker", "/api/v1/containers",
		"/api/v1/docker/containers/x/logs",
		"/api/v1/monitoring/overview", "/api/v1/monitoring/history",
		"/api/v1/monitoring/alert-rules", "/api/v1/monitoring/alert-events",
		"/api/v1/monitoring/uptime",
		"/api/v1/jobs", "/api/v1/jobs/job_demo3", "/api/v1/jobs/job_demo3/logs",
	}
	for _, p := range paths {
		if code, out := do(t, h, "GET", p, customer, ""); code != http.StatusForbidden {
			t.Fatalf("customer GET %s: got %d want 403 (%v)", p, code, out)
		}
	}
	// rc6: customers may list/control only their own Docker stacks
	// (catalog installs); the list is owner-scoped, never all stacks.
	if code, out := do(t, h, "GET", "/api/v1/docker/stacks", customer, ""); code != http.StatusOK {
		t.Fatalf("customer own stacks: got %d want 200 (%v)", code, out)
	}
	// Reseller/admin keep access (admin overview depends on these).
	for _, p := range []string{"/api/v1/servers", "/api/v1/monitoring/overview", "/api/v1/docker/stacks"} {
		if code, out := do(t, h, "GET", p, reseller, ""); code != http.StatusOK {
			t.Fatalf("reseller GET %s: got %d want 200 (%v)", p, code, out)
		}
	}
	// Plans: customer sees only own plan; reseller sees all.
	code, out := do(t, h, "GET", "/api/v1/plans", customer, "")
	plans := out["data"].([]any)
	if code != 200 || len(plans) != 1 || plans[0].(map[string]any)["id"] != "plan_growth" {
		t.Fatalf("customer plans: %d %v", code, out)
	}
	code, out = do(t, h, "GET", "/api/v1/plans", reseller, "")
	if code != 200 || len(out["data"].([]any)) < 2 {
		t.Fatalf("reseller plans: %d %v", code, out)
	}
}

func TestRC5CustomerCronOwnerScoped(t *testing.T) {
	h, a := rc5App(t)
	customer := a.sessions.create("usr_customer")
	rc5AddUser(a, "usr_other", "org_acme", "other@example.com", RoleCustomer, "", "plan_starter")
	other := a.sessions.create("usr_other")
	admin := a.sessions.create("usr_admin")

	code, out := do(t, h, "POST", "/api/v1/cron", customer,
		`{"schedule":"0 3 * * *","command":"/usr/bin/php /var/www/acme-portfolio.example.com/cron.php"}`)
	if code != http.StatusCreated {
		t.Fatalf("customer create cron: %d %v", code, out)
	}
	entry := rc5Data(t, out)
	if entry["owner_id"] != "usr_customer" || entry["schedule"] != "0 3 * * *" {
		t.Fatalf("cron entry wrong: %v", entry)
	}
	id := entry["id"].(string)

	code, out = do(t, h, "GET", "/api/v1/cron", customer, "")
	if code != 200 || len(out["data"].([]any)) != 1 {
		t.Fatalf("customer cron list: %d %v", code, out)
	}
	// Dashboard counts it.
	if dash := rc5Dashboard(t, h, customer); dash["usage"].(map[string]any)["cron_jobs"].(float64) != 1 {
		t.Fatalf("dashboard cron_jobs: %v", dash["usage"])
	}
	// Other customer: empty list, cannot delete.
	code, out = do(t, h, "GET", "/api/v1/cron", other, "")
	if code != 200 || len(out["data"].([]any)) != 0 {
		t.Fatalf("other customer cron list: %d %v", code, out)
	}
	if code, _ := do(t, h, "DELETE", "/api/v1/cron/"+id, other, ""); code != http.StatusNotFound {
		t.Fatalf("other customer delete cron: got %d want 404", code)
	}
	// Admin sees it; invalid schedule rejected.
	code, out = do(t, h, "GET", "/api/v1/system/cron", admin, "")
	if code != 200 || len(out["data"].([]any)) != 1 {
		t.Fatalf("admin cron list: %d %v", code, out)
	}
	if code, _ := do(t, h, "POST", "/api/v1/cron", customer,
		`{"schedule":"not a schedule","command":"/bin/true"}`); code != http.StatusBadRequest {
		t.Fatalf("invalid cron schedule: got %d want 400", code)
	}
	// Owner deletes own job.
	if code, _ := do(t, h, "DELETE", "/api/v1/cron/"+id, customer, ""); code != http.StatusOK {
		t.Fatalf("customer delete own cron: got %d", code)
	}
	code, out = do(t, h, "GET", "/api/v1/cron", customer, "")
	if code != 200 || len(out["data"].([]any)) != 0 {
		t.Fatalf("cron list after delete: %d %v", code, out)
	}
}
