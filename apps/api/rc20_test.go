// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc20 backend tests: IP management (detect, CRUD, dedicated/shared
// assignment, non-admin visibility, website ip validation), the full
// PHP extension catalogue + auth rules, and CMS async install jobs.

import (
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func rc20App(t *testing.T) (*app, http.Handler) {
	t.Helper()
	old := rc20DetectIPs
	rc20DetectIPs = func() []detectedIP {
		return []detectedIP{
			{Address: "93.184.216.80", Interface: "eth0"},
			{Address: "2606:4700:4700::10", Interface: "eth0"},
		}
	}
	t.Cleanup(func() { rc20DetectIPs = old })
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return a, a.routes()
}

func rc20IPs(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	data, _ := out["data"].(map[string]any)
	raw, _ := data["ips"].([]any)
	ips := []map[string]any{}
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			ips = append(ips, m)
		}
	}
	return ips
}

func rc20FindIP(ips []map[string]any, addr string) map[string]any {
	for _, ip := range ips {
		if ip["address"] == addr {
			return ip
		}
	}
	return nil
}

func TestRC20IPDetectCRUDAndAssign(t *testing.T) {
	a, h := rc20App(t)
	admin := login(t, h, "admin@lirapanel.local")
	customer := login(t, h, "customer@lirapanel.local")
	reseller := login(t, h, "reseller@lirapanel.local")

	// Auto-detect: admin sees both interface IPs, summary + note.
	code, out := do(t, h, "GET", "/api/v1/ips", admin, "")
	if code != 200 {
		t.Fatalf("GET ips: %d %v", code, out)
	}
	ips := rc20IPs(t, out)
	det := rc20FindIP(ips, "93.184.216.80")
	if det == nil || det["detected"] != true || det["configured"] != true ||
		det["interface"] != "eth0" || det["family"] != "ipv4" {
		t.Fatalf("detected ip wrong: %v", det)
	}
	if v6 := rc20FindIP(ips, "2606:4700:4700::10"); v6 == nil || v6["family"] != "ipv6" {
		t.Fatalf("detected ipv6 wrong: %v", v6)
	}
	data := out["data"].(map[string]any)
	if data["summary"].(map[string]any)["total"] != float64(2) || data["note"] == "" {
		t.Fatalf("summary/note wrong: %v", data)
	}
	// Non-admin sees nothing unassigned.
	if code, out := do(t, h, "GET", "/api/v1/ips", customer, ""); code != 200 ||
		len(rc20IPs(t, out)) != 0 {
		t.Fatalf("customer must see no unassigned IPs: %d %v", code, out)
	}
	// Non-admin cannot create.
	if code, _ := do(t, h, "POST", "/api/v1/ips", customer,
		`{"address":"93.184.217.20"}`); code != 403 {
		t.Fatalf("customer create ip: want 403 got %d", code)
	}
	// Validation: loopback + garbage + bad mode.
	for _, body := range []string{
		`{"address":"127.0.0.1"}`, `{"address":"not-an-ip"}`,
		`{"address":"93.184.217.20","mode":"mine"}`,
		`{"address":"0.0.0.0"}`, `{"address":"224.0.0.1"}`,
	} {
		if code, _ := do(t, h, "POST", "/api/v1/ips", admin, body); code != 400 {
			t.Fatalf("create %s: want 400 got %d", body, code)
		}
	}
	// Create dedicated record (not on interface => configured:false + note).
	code, out = do(t, h, "POST", "/api/v1/ips", admin,
		`{"address":"93.184.217.20","label":"Shop IP","mode":"dedicated","rdns":"shop.example.com"}`)
	if code != 201 {
		t.Fatalf("create ip: %d %v", code, out)
	}
	ip := out["data"].(map[string]any)
	if ip["configured"] != false || ip["detected"] != false ||
		!strings.Contains(out["note"].(string), "does not configure") {
		t.Fatalf("honest configured note missing: %v", out)
	}
	ipID := ip["id"].(string)
	// Duplicate (incl. detected) => 409.
	if code, _ := do(t, h, "POST", "/api/v1/ips", admin,
		`{"address":"93.184.217.20"}`); code != 409 {
		t.Fatalf("duplicate: want 409 got %d", code)
	}
	if code, _ := do(t, h, "POST", "/api/v1/ips", admin,
		`{"address":"93.184.216.80"}`); code != 409 {
		t.Fatalf("duplicate detected: want 409 got %d", code)
	}
	// PATCH label/rdns.
	code, out = do(t, h, "PATCH", "/api/v1/ips/"+ipID, admin,
		`{"label":"Main shop","rdns":"host.example.com"}`)
	if code != 200 || out["data"].(map[string]any)["label"] != "Main shop" {
		t.Fatalf("patch ip: %d %v", code, out)
	}
	// Assign dedicated to customer; second user conflicts.
	code, out = do(t, h, "POST", "/api/v1/ips/"+ipID+"/assign", admin,
		`{"user_id":"usr_customer","mode":"dedicated"}`)
	if code != 200 {
		t.Fatalf("assign dedicated: %d %v", code, out)
	}
	assigned := out["data"].(map[string]any)["assigned"].([]any)
	if len(assigned) != 1 ||
		assigned[0].(map[string]any)["email"] != "customer@lirapanel.local" {
		t.Fatalf("assigned wrong: %v", assigned)
	}
	if code, _ := do(t, h, "POST", "/api/v1/ips/"+ipID+"/assign", admin,
		`{"user_id":"usr_reseller","mode":"shared"}`); code != 409 {
		t.Fatalf("dedicated second user: want 409 got %d", code)
	}
	if code, _ := do(t, h, "POST", "/api/v1/ips/"+ipID+"/assign", admin,
		`{"user_id":"usr_nope","mode":"shared"}`); code != 400 {
		t.Fatalf("assign unknown user: want 400 got %d", code)
	}
	// Customer now sees exactly this IP; reseller (not parent) does not.
	code, out = do(t, h, "GET", "/api/v1/ips", customer, "")
	if code != 200 || len(rc20IPs(t, out)) != 1 ||
		rc20FindIP(rc20IPs(t, out), "93.184.217.20") == nil {
		t.Fatalf("customer visibility: %d %v", code, out)
	}
	if code, out := do(t, h, "GET", "/api/v1/ips", reseller, ""); code != 200 ||
		rc20FindIP(rc20IPs(t, out), "93.184.217.20") != nil {
		t.Fatalf("reseller must not see customer's dedicated IP: %v", out)
	}
	// Once the customer belongs to the reseller, the reseller sees it.
	a.store.UpdateUser("usr_customer", map[string]any{"parent_id": "usr_reseller"})
	if code, out := do(t, h, "GET", "/api/v1/ips", reseller, ""); code != 200 ||
		rc20FindIP(rc20IPs(t, out), "93.184.217.20") == nil {
		t.Fatalf("reseller must see own customer's IP: %v", out)
	}
	// Shared IP: multiple users OK, reassign same user updates mode.
	code, out = do(t, h, "POST", "/api/v1/ips", admin,
		`{"address":"93.184.217.21","mode":"shared"}`)
	if code != 201 {
		t.Fatalf("create shared: %d %v", code, out)
	}
	sharedID := out["data"].(map[string]any)["id"].(string)
	for _, uid := range []string{"usr_customer", "usr_reseller"} {
		if code, out := do(t, h, "POST", "/api/v1/ips/"+sharedID+"/assign", admin,
			`{"user_id":"`+uid+`","mode":"shared"}`); code != 200 {
			t.Fatalf("shared assign %s: %d %v", uid, code, out)
		}
	}
	code, out = do(t, h, "GET", "/api/v1/ips", admin, "")
	shared := rc20FindIP(rc20IPs(t, out), "93.184.217.21")
	if shared == nil || len(shared["assigned_user_ids"].([]any)) != 2 {
		t.Fatalf("shared assignments: %v", shared)
	}
	summary := out["data"].(map[string]any)["summary"].(map[string]any)
	if summary["total"] != float64(4) || summary["dedicated"] != float64(1) ||
		summary["shared"] != float64(3) || summary["assigned"] != float64(2) ||
		summary["unassigned"] != float64(2) {
		t.Fatalf("summary wrong: %v", summary)
	}
	// Dedicated-ify a multi-user IP conflicts; unassign works.
	if code, _ := do(t, h, "PATCH", "/api/v1/ips/"+sharedID, admin,
		`{"mode":"dedicated"}`); code != 409 {
		t.Fatalf("patch dedicated multi-user: want 409 got %d", code)
	}
	if code, _ := do(t, h, "POST", "/api/v1/ips/"+sharedID+"/unassign", admin,
		`{"user_id":"usr_reseller"}`); code != 200 {
		t.Fatalf("unassign: %d", code)
	}
	if code, _ := do(t, h, "POST", "/api/v1/ips/"+sharedID+"/unassign", admin,
		`{"user_id":"usr_reseller"}`); code != 404 {
		t.Fatalf("unassign again: want 404 got %d", code)
	}
	// Delete unused IP; unknown id 404.
	if code, _ := do(t, h, "DELETE", "/api/v1/ips/"+sharedID, admin, ""); code != 200 {
		t.Fatalf("delete ip: %d", code)
	}
	if code, _ := do(t, h, "DELETE", "/api/v1/ips/res_nope", admin, ""); code != 404 {
		t.Fatalf("delete unknown: want 404 got %d", code)
	}
}

func TestRC20WebsiteIPValidation(t *testing.T) {
	a, h := rc20App(t)
	admin := login(t, h, "admin@lirapanel.local")
	customer := login(t, h, "customer@lirapanel.local")

	code, out := do(t, h, "POST", "/api/v1/ips", admin,
		`{"address":"93.184.217.30","mode":"dedicated"}`)
	if code != 201 {
		t.Fatalf("create ip: %d %v", code, out)
	}
	ipID := out["data"].(map[string]any)["id"].(string)

	// Customer cannot use an IP not assigned to them.
	if code, out := do(t, h, "POST", "/api/v1/websites", customer,
		`{"domain":"rc20-unassigned.example.com","ip_id":"`+ipID+`"}`); code != 403 {
		t.Fatalf("unassigned ip website: want 403 got %d %v", code, out)
	}
	// Unknown IP rejected before creation.
	if code, _ := do(t, h, "POST", "/api/v1/websites", customer,
		`{"domain":"rc20-unknown.example.com","ip_address":"93.184.217.99"}`); code != 400 {
		t.Fatalf("unknown ip website: want 400 got %d", code)
	}
	for _, site := range a.store.Websites() {
		if strings.HasPrefix(site.Domain, "rc20-") {
			t.Fatalf("rejected website was created: %s", site.Domain)
		}
	}
	// Assign, then customer create succeeds and stores the IP.
	if code, _ := do(t, h, "POST", "/api/v1/ips/"+ipID+"/assign", admin,
		`{"user_id":"usr_customer","mode":"dedicated"}`); code != 200 {
		t.Fatalf("assign: %d", code)
	}
	code, out = do(t, h, "POST", "/api/v1/websites", customer,
		`{"domain":"rc20-shop.example.com","ip_address":"93.184.217.30"}`)
	if code != 201 {
		t.Fatalf("create website with ip: %d %v", code, out)
	}
	if out["data"].(map[string]any)["ip_address"] != "93.184.217.30" ||
		out["data"].(map[string]any)["ip_id"] != ipID ||
		out["access"].(map[string]any)["ip_address"] != "93.184.217.30" {
		t.Fatalf("website ip not stored/reported: %v", out)
	}
	// IP list shows the website usage; delete is blocked while in use.
	code, out = do(t, h, "GET", "/api/v1/ips", admin, "")
	rec := rc20FindIP(rc20IPs(t, out), "93.184.217.30")
	if rec == nil || rec["usage_count"] != float64(1) ||
		len(rec["websites"].([]any)) != 1 {
		t.Fatalf("ip usage wrong: %v", rec)
	}
	if code, _ := do(t, h, "DELETE", "/api/v1/ips/"+ipID, admin, ""); code != 409 {
		t.Fatalf("delete in-use ip: want 409 got %d", code)
	}
	// Admin may use any IP (detected, unassigned).
	code, out = do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"rc20-admin.example.com","ip_address":"93.184.216.80"}`)
	if code != 201 || out["access"].(map[string]any)["ip_address"] != "93.184.216.80" {
		t.Fatalf("admin website with detected ip: %d %v", code, out)
	}
	// No IP at all still works (existing behaviour preserved).
	if code, _ := do(t, h, "POST", "/api/v1/websites", customer,
		`{"domain":"rc20-plain.example.com"}`); code != 201 {
		t.Fatalf("plain website create: %d", code)
	}
}

func TestRC20PHPExtensionsAndAuth(t *testing.T) {
	_, h := rc20App(t)
	admin := login(t, h, "admin@lirapanel.local")
	customer := login(t, h, "customer@lirapanel.local")

	if len(phpManagerExtensions) < 45 {
		t.Fatalf("extension catalogue too small: %d", len(phpManagerExtensions))
	}
	for _, want := range []string{"apcu", "imagick", "mongodb", "redis",
		"swoole", "xdebug", "zmq", "rdkafka", "maxminddb", "gnupg",
		"opcache", "mysql", "sysvshm", "amqp", "protobuf"} {
		if !validPHPManagerExt(want) || phpExtDescription(want) == "" ||
			phpExtCategory(want) == "" {
			t.Fatalf("extension %s missing metadata", want)
		}
	}
	// Manager response: every extension carries description+category.
	code, out := do(t, h, "GET", "/api/v1/php/manager", customer, "")
	if code != 200 {
		t.Fatalf("php manager: %d %v", code, out)
	}
	versions := out["data"].(map[string]any)["versions"].([]any)
	if len(versions) == 0 {
		t.Fatal("no php versions")
	}
	exts := versions[0].(map[string]any)["extensions"].([]any)
	if len(exts) != len(phpManagerExtensions) {
		t.Fatalf("manager extensions %d != catalogue %d", len(exts), len(phpManagerExtensions))
	}
	for _, item := range exts {
		m := item.(map[string]any)
		if m["description"] == "" || m["description"] == nil ||
			m["category"] == "" || m["category"] == nil {
			t.Fatalf("extension missing description/category: %v", m)
		}
	}
	// Enable/disable: any logged-in user (demo mode => 503, not 403).
	for _, path := range []string{
		"/api/v1/php/versions/8.3/extensions/redis/enable",
		"/api/v1/php/versions/8.3/extensions/redis/disable",
		"/api/v1/php/manager/versions/8.3/extensions/swoole/enable",
	} {
		if code, out := do(t, h, "POST", path, customer, `{}`); code != 503 {
			t.Fatalf("customer %s: want 503 demo, got %d %v", path, code, out)
		}
	}
	if code, _ := do(t, h, "POST", "/api/v1/php/manager/extensions/enable",
		customer, `{"version":"8.3","extension":"redis"}`); code != 503 {
		t.Fatalf("customer body-form enable: want 503 got %d", code)
	}
	// Install + rebuild + version install stay admin.
	for _, path := range []string{
		"/api/v1/php/versions/8.3/extensions/redis/install",
		"/api/v1/php/versions/8.3/rebuild",
		"/api/v1/php/rebuild",
		"/api/v1/php/manager/rebuild",
		"/api/v1/php/versions/8.4/install",
	} {
		if code, _ := do(t, h, "POST", path, customer, `{}`); code != 403 {
			t.Fatalf("customer %s: want 403 got %d", path, code)
		}
	}
	// Rebuild aliases with {} default the version (demo => 503).
	for _, path := range []string{"/api/v1/php/rebuild", "/api/v1/php/manager/rebuild"} {
		if code, out := do(t, h, "POST", path, admin, `{}`); code != 503 {
			t.Fatalf("admin %s {}: want 503 demo, got %d %v", path, code, out)
		}
	}
	// PHP jobs: auth route, owner isolation => unknown job 404 for customer.
	if code, _ := do(t, h, "GET", "/api/v1/php/jobs/job8_nope", customer, ""); code != 404 {
		t.Fatalf("customer php job unknown: want 404 got %d", code)
	}
	if code, _ := do(t, h, "GET", "/api/v1/php/jobs/job8_nope", "", ""); code != 401 {
		t.Fatalf("anon php job: want 401 got %d", code)
	}
}

func TestRC20CMSAsyncValidationAndJob(t *testing.T) {
	a, h := rc20App(t)
	admin := login(t, h, "admin@lirapanel.local")
	customer := login(t, h, "customer@lirapanel.local")

	// Unknown job => 404.
	if code, _ := do(t, h, "GET", "/api/v1/marketplace/install-jobs/job8_nope",
		admin, ""); code != 404 {
		t.Fatalf("cms job unknown: want 404 got %d", code)
	}
	// Synchronous validation before async: unknown app, not-ready
	// recipe, missing website, demo mode — no job is created.
	cases := []struct {
		path, body string
		want       int
	}{
		{"/api/v1/marketplace/nope/install", `{"website_id":"web_1","async":true}`, 404},
		{"/api/v1/marketplace/prestashop/install", `{"website_id":"web_1","async":true}`, 400},
		{"/api/v1/marketplace/wordpress/install", `{"website_id":"web_nope","async":true}`, 404},
		{"/api/v1/marketplace/wordpress/install", `{"website_id":"web_1","async":true}`, 400}, // demo mode
		{"/api/v1/marketplace/wordpress/install", `{"website_id":"web_4","async":true}`, 400}, // suspended
	}
	for _, c := range cases {
		if code, out := do(t, h, "POST", c.path, admin, c.body); code != c.want {
			t.Fatalf("async %s %s: want %d got %d %v", c.path, c.body, c.want, code, out)
		}
	}
	if n := len(a.store.Resources("rc8_jobs")); n != 0 {
		t.Fatalf("validation failures must not create jobs, found %d", n)
	}
	// Job endpoint: credentials only to the exact owner.
	owner, _ := a.store.UserByID("usr_reseller")
	job := a.newRC8Job("cms_install", owner, "demo-shop.example.com", "wordpress")
	a.updateRC8Job(job, func(j *rc8Job) {
		j.Status, j.Stage, j.Percent = "done", "done", 100
		j.AccessURL = "https://demo-shop.example.com"
		j.Creds = map[string]any{"site_url": "https://demo-shop.example.com",
			"admin_url": "https://demo-shop.example.com/wp-admin/",
			"database":  "demo_shop_wordpress"}
	})
	reseller := login(t, h, "reseller@lirapanel.local")
	code, out := do(t, h, "GET", "/api/v1/marketplace/install-jobs/"+job.ID, reseller, "")
	if code != 200 || out["status"] != "done" || out["percent"] != float64(100) ||
		out["credentials"] == nil {
		t.Fatalf("owner cms job: %d %v", code, out)
	}
	// Admin can see progress but not credentials.
	code, out = do(t, h, "GET", "/api/v1/marketplace/install-jobs/"+job.ID, admin, "")
	if code != 200 || out["credentials"] != nil {
		t.Fatalf("admin cms job must hide credentials: %d %v", code, out)
	}
	// Another customer cannot see the job at all.
	if code, _ := do(t, h, "GET", "/api/v1/marketplace/install-jobs/"+job.ID,
		customer, ""); code != 404 {
		t.Fatalf("other customer cms job: want 404 got %d", code)
	}
	// A php_ job is not visible through the cms endpoint (prefix).
	phpJob := a.newRC8Job("php_rebuild", owner, "", "")
	if code, _ := do(t, h, "GET", "/api/v1/marketplace/install-jobs/"+phpJob.ID,
		reseller, ""); code != 404 {
		t.Fatalf("php job via cms endpoint: want 404 got %d", code)
	}
}

// Async CMS install end-to-end (stub provisioner + local zip recipe):
// 202 + job, poll to done, credentials with full access info.
func TestRC20CMSAsyncInstallCompletes(t *testing.T) {
	h, _, dir := testAppV5(t)
	admin := login(t, h, "admin@lirapanel.local")
	zipPath := filepath.Join(dir, "joomla-async.zip")
	makeAppZip(t, zipPath, map[string]string{"index.php": "<?php echo 'joomla';"})
	t.Setenv("LIRA_JOOMLA_URL", "file://"+zipPath)
	code, out := do(t, h, "POST", "/api/v1/marketplace/joomla/install", admin,
		`{"website_id":"web_1","async":true,"admin_user":"siteadmin","admin_email":"owner@example.com"}`)
	if code != 202 || out["job_id"] == "" || out["status"] != "running" {
		t.Fatalf("async install start: %d %v", code, out)
	}
	jobID := out["job_id"].(string)
	deadline := time.Now().Add(30 * time.Second)
	for {
		code, out = do(t, h, "GET", "/api/v1/marketplace/install-jobs/"+jobID, admin, "")
		if code != 200 {
			t.Fatalf("poll cms job: %d %v", code, out)
		}
		if out["status"] == "done" || out["status"] == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cms job never finished: %v", out)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if out["status"] != "done" || out["percent"] != float64(100) ||
		out["stage"] != "done" {
		t.Fatalf("cms job final state: %v", out)
	}
	creds, _ := out["credentials"].(map[string]any)
	if creds == nil || creds["site_url"] == "" || creds["admin_url"] == "" ||
		creds["admin_user"] != "siteadmin" ||
		creds["admin_email"] != "owner@example.com" ||
		creds["database"] == "" || creds["db_username"] == "" ||
		creds["db_password"] == "" || creds["db_host"] != "localhost" ||
		creds["db_port"] != float64(3306) {
		t.Fatalf("cms job credentials incomplete: %v", creds)
	}
	logText := ""
	for _, line := range out["log"].([]any) {
		logText += line.(string) + "\n"
	}
	for _, want := range []string{"Validated", "Creating database", "Downloading and installing"} {
		if !strings.Contains(logText, want) {
			t.Fatalf("cms job log missing %q:\n%s", want, logText)
		}
	}
}
