// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testAppV5: provisioner in temp dirs + stub docker/mysql/sendmail binaries.
func testAppV5(t *testing.T) (http.Handler, *app, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	_ = os.MkdirAll(bin, 0o755)
	dockerStub := filepath.Join(bin, "docker")
	script := `#!/bin/sh
echo "$@" >> ` + filepath.Join(dir, "docker.args") + `
case "$1" in
  version) echo "27.0.0" ;;
  ps) printf 'abc123\tlirapanel-nginx\tnginx:alpine\tUp 2 hours\trunning\t0.0.0.0:8081->80/tcp\tlirapanel.managed=true\n' ;;
  images) printf 'nginx\talpine\timg123\t43MB\n' ;;
  volume) printf 'lirapanel-data\tlocal\n' ;;
  run) echo "deadbeefcafe" ;;
  logs) echo "container log line" ;;
  *) echo "ok" ;;
esac
exit 0
`
	if err := os.WriteFile(dockerStub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIRA_DOCKER_BIN", dockerStub)
	t.Setenv("LIRA_SENDMAIL_BIN", stubBin(t, bin, "sendmail", ""))
	t.Setenv("LIRAPANEL_STATE", filepath.Join(dir, "state.json"))
	cfg := ProvConfig{
		WebRoot: filepath.Join(dir, "www"), NginxAvailable: filepath.Join(dir, "sa"),
		NginxEnabled: filepath.Join(dir, "se"), PHPSock: "/run/php/php8.3-fpm.sock",
		PHPService: "php8.3-fpm", PHPPoolDir: filepath.Join(dir, "pool"),
		BackupDir: filepath.Join(dir, "backups"), CronFile: filepath.Join(dir, "cron"),
		NginxBin: stubBin(t, bin, "nginx", "echo ok"), SystemctlBin: stubBin(t, bin, "systemctl", "echo active"),
		CertbotBin: stubBin(t, bin, "certbot", "echo ok"), MysqlBin: stubBin(t, bin, "mysql", ""),
		MysqldumpBin: stubBin(t, bin, "mysqldump", "echo dump"), UfwBin: stubBin(t, bin, "ufw", "echo 'Status: active'"),
		SkipDNSCheck: true, SkipServiceOps: true,
	}
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), prov: NewProvisioner(cfg)}
	return a.routes(), a, dir
}

func TestDockerValidationAndArgs(t *testing.T) {
	if err := validateContainerSpec("ok-name", "nginx:alpine", "unless-stopped", []string{"8081:80"}, map[string]string{"A": "1"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct {
		name, image, restart string
		ports                []string
		env                  map[string]string
	}{
		{"--privileged", "nginx", "", nil, nil},
		{"ok", "--privileged", "", nil, nil},
		{"ok", "nginx", "host", nil, nil},
		{"ok", "nginx", "", []string{"99999:80"}, nil},
		{"ok", "nginx", "", []string{"80"}, nil},
		{"ok", "nginx", "", nil, map[string]string{"BAD-KEY": "x"}},
		{"ok", "NGINX UP", "", nil, nil},
	} {
		if err := validateContainerSpec(bad.name, bad.image, bad.restart, bad.ports, bad.env); err == nil {
			t.Fatalf("accepted bad spec %+v", bad)
		}
	}
	args := strings.Join(dockerRunArgs("web", "nginx:alpine", "", []string{"8081:80"}, map[string]string{"B": "2", "A": "1"}), " ")
	for _, want := range []string{"run -d --name web", "--restart unless-stopped", "no-new-privileges", "--cap-drop ALL", "-p 8081:80", "-e A=1 -e B=2", "nginx:alpine"} {
		if !strings.Contains(args, want) {
			t.Fatalf("docker args missing %q: %s", want, args)
		}
	}
	for _, banned := range []string{"--privileged", "--network host", "-v ", "--volume"} {
		if strings.Contains(args, banned) {
			t.Fatalf("docker args contain banned %q: %s", banned, args)
		}
	}
}

func TestDockerLifecycleStubbed(t *testing.T) {
	h, _, dir := testAppV5(t)
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "GET", "/api/v1/docker", admin, "")
	data := out["data"].(map[string]any)
	if code != 200 || data["installed"] != true || len(data["containers"].([]any)) != 1 {
		t.Fatalf("docker status: %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/v1/docker/containers", admin,
		`{"name":"my-nginx","image":"nginx:alpine","ports":["8081:80"],"env":{"MODE":"prod"}}`)
	if code != 201 {
		t.Fatalf("docker create: %d %v", code, out)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "docker.args"))
	if !strings.Contains(string(args), "run -d --name my-nginx") || strings.Contains(string(args), "--privileged") {
		t.Fatalf("docker stub args: %s", args)
	}
	for _, action := range []string{"stop", "start", "restart", "remove"} {
		code, out = do(t, h, "POST", "/api/v1/docker/containers/my-nginx/"+action, admin, `{}`)
		if code != 200 {
			t.Fatalf("docker %s: %d %v", action, code, out)
		}
	}
	code, out = do(t, h, "GET", "/api/v1/docker/containers/my-nginx/logs?tail=50", admin, "")
	if code != 200 || !strings.Contains(out["data"].(map[string]any)["logs"].(string), "container log") {
		t.Fatalf("docker logs: %d %v", code, out)
	}
	// Customer cannot manage containers.
	cust := login(t, h, "customer@lirapanel.local")
	code, _ = do(t, h, "POST", "/api/v1/docker/containers", cust, `{"name":"x","image":"nginx"}`)
	if code != 403 {
		t.Fatalf("customer docker create: got %d want 403", code)
	}
}

func TestDockerNotInstalledHonest(t *testing.T) {
	h, _, _ := testAppV5(t)
	t.Setenv("LIRA_DOCKER_BIN", filepath.Join(t.TempDir(), "no-docker-here"))
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "GET", "/api/v1/docker", admin, "")
	data := out["data"].(map[string]any)
	if code != 200 || data["installed"] != false || !strings.Contains(data["error"].(string), "--with-docker") {
		t.Fatalf("docker missing: %d %v", code, out)
	}
}

func TestMonitoringHistoryAlertsWebhook(t *testing.T) {
	// rc2 SSRF guard: loopback webhook receiver needs operator opt-in.
	t.Setenv("LIRA_ALLOW_PRIVATE_OUTBOUND", "1")
	h, a, _ := testAppV5(t)
	admin := login(t, h, "admin@lirapanel.local")
	var received []map[string]any
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		received = append(received, payload)
		w.WriteHeader(200)
	}))
	defer hook.Close()
	code, out := do(t, h, "POST", "/api/v1/monitoring/notifications", admin,
		`{"webhook_url":"`+hook.URL+`","email":"alerts@example.com"}`)
	if code != 200 {
		t.Fatalf("notify settings: %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/v1/monitoring/notifications/test", admin, `{}`)
	if code != 200 || len(received) != 1 || received[0]["event"] != "alert.test" {
		t.Fatalf("webhook test: %d %v received=%v", code, out, received)
	}
	code, out = do(t, h, "POST", "/api/v1/monitoring/alert-rules", admin,
		`{"metric":"cpu","threshold":80}`)
	if code != 201 {
		t.Fatalf("alert rule: %d %v", code, out)
	}
	// Breach -> firing event + webhook; again -> no duplicate; resolve -> event.
	a.recordMetricsSample(SystemMetrics{CPUPercent: 95, MemoryPercent: 40, DiskPercent: 30, CollectedAt: time.Now().UTC()})
	a.recordMetricsSample(SystemMetrics{CPUPercent: 96, MemoryPercent: 40, DiskPercent: 30, CollectedAt: time.Now().UTC()})
	a.recordMetricsSample(SystemMetrics{CPUPercent: 10, MemoryPercent: 40, DiskPercent: 30, CollectedAt: time.Now().UTC()})
	events := a.store.Resources("alert_events")
	if len(events) != 2 || fieldStr(events[0], "state") != "firing" || fieldStr(events[1], "state") != "resolved" {
		t.Fatalf("alert events: %+v", events)
	}
	if len(received) != 3 { // test + firing + resolved
		t.Fatalf("webhook deliveries: %d (%v)", len(received), received)
	}
	code, out = do(t, h, "GET", "/api/v1/monitoring/history", admin, "")
	if code != 200 || len(out["data"].([]any)) != 3 {
		t.Fatalf("history: %d %v", code, out)
	}
	code, out = do(t, h, "GET", "/api/v1/monitoring/alert-events", admin, "")
	if code != 200 || len(out["data"].([]any)) != 2 {
		t.Fatalf("events api: %d %v", code, out)
	}
	// Bad rule rejected.
	code, _ = do(t, h, "POST", "/api/v1/monitoring/alert-rules", admin, `{"metric":"cpu","threshold":500}`)
	if code != 400 {
		t.Fatalf("bad threshold: got %d", code)
	}
}

func TestUptimeCheck(t *testing.T) {
	t.Setenv("LIRA_ALLOW_PRIVATE_OUTBOUND", "1")
	h, _, _ := testAppV5(t)
	admin := login(t, h, "admin@lirapanel.local")
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer site.Close()
	code, out := do(t, h, "POST", "/api/v1/monitoring/uptime", admin, `{"url":"`+site.URL+`"}`)
	if code != 201 || out["data"].(map[string]any)["fields"].(map[string]any)["status"] != "up" {
		t.Fatalf("uptime up: %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/v1/monitoring/uptime", admin, `{"url":"http://127.0.0.1:1/"}`)
	if code != 201 || out["data"].(map[string]any)["fields"].(map[string]any)["status"] != "down" {
		t.Fatalf("uptime down: %d %v", code, out)
	}
}

func makeAppZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(content))
	}
	_ = zw.Close()
	_ = f.Close()
}

func TestMarketplaceJoomlaAndComing(t *testing.T) {
	h, _, dir := testAppV5(t)
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "GET", "/api/v1/marketplace", admin, "")
	if code != 200 || len(out["data"].([]any)) < 8 {
		t.Fatalf("catalog: %d %v", code, out)
	}
	// Coming app: honest refusal, nothing installed.
	// (Ghost became ready in v0.7.0; PrestaShop is still coming.)
	code, out = do(t, h, "POST", "/api/v1/marketplace/prestashop/install", admin, `{"website_id":"web_1"}`)
	if code != 400 {
		t.Fatalf("prestashop coming: %d %v", code, out)
	}
	zipPath := filepath.Join(dir, "joomla.zip")
	makeAppZip(t, zipPath, map[string]string{
		"index.php": "<?php echo 'joomla';", "installation/index.php": "<?php // installer",
		"../evil.php": "evil",
	})
	t.Setenv("LIRA_JOOMLA_URL", "file://"+zipPath)
	code, out = do(t, h, "POST", "/api/v1/marketplace/joomla/install", admin, `{"website_id":"web_1"}`)
	if code != 201 {
		t.Fatalf("joomla install: %d %v", code, out)
	}
	doc := filepath.Join(dir, "www", "demo-shop.example.com", "public_html")
	cfg, err := os.ReadFile(filepath.Join(doc, "configuration.php"))
	if err != nil || !strings.Contains(string(cfg), "class JConfig") || !strings.Contains(string(cfg), "demo_shop_example_com_joomla") {
		t.Fatalf("joomla config: %v %s", err, cfg)
	}
	if _, err := os.Stat(filepath.Join(dir, "www", "demo-shop.example.com", "evil.php")); err == nil {
		t.Fatal("zip-slip file escaped docroot")
	}
	creds := out["credentials"].(map[string]any)
	if creds["password"] == "" {
		t.Fatal("db credentials not returned once")
	}
	code, out = do(t, h, "GET", "/api/v1/marketplace/installed", admin, "")
	if code != 200 || len(out["data"].([]any)) != 1 {
		t.Fatalf("installed list: %d %v", code, out)
	}
	// Second install refused (already installed).
	code, _ = do(t, h, "POST", "/api/v1/marketplace/joomla/install", admin, `{"website_id":"web_1"}`)
	if code != 502 {
		t.Fatalf("joomla reinstall: got %d want 502", code)
	}
	// Ghost is ready since v0.7.0: installs via stub docker.
	code, out = do(t, h, "POST", "/api/v1/marketplace/ghost/install", admin, `{"website_id":"web_1"}`)
	if code != 201 {
		t.Fatalf("ghost install: %d %v", code, out)
	}
	code, out = do(t, h, "GET", "/api/v1/marketplace/installed", admin, "")
	if code != 200 || len(out["data"].([]any)) != 2 {
		t.Fatalf("installed list after ghost: %d %v", code, out)
	}
}

func TestBillingLifecycleAndAutoSuspend(t *testing.T) {
	h, a, _ := testAppV5(t)
	admin := login(t, h, "admin@lirapanel.local")
	// Gateway keys encrypted at rest, never returned.
	code, out := do(t, h, "POST", "/api/v1/billing/settings", admin,
		`{"currency":"USD","stripe_secret_key":"sk_test_secret123","auto_suspend_overdue":true,"grace_days":0}`)
	raw, _ := json.Marshal(out)
	if code != 200 || strings.Contains(string(raw), "sk_test_secret123") ||
		out["data"].(map[string]any)["stripe_configured"] != true {
		t.Fatalf("billing settings: %d %s", code, raw)
	}
	if !strings.HasPrefix(a.store.Setting("billing_stripe_secret"), "enc:v1:") {
		t.Fatal("stripe key not encrypted at rest")
	}
	dec, err := decryptSecret(a.store.Setting("billing_stripe_secret"))
	if err != nil || dec != "sk_test_secret123" {
		t.Fatalf("decrypt: %q %v", dec, err)
	}
	// Subscription + invoice.
	code, out = do(t, h, "POST", "/api/v1/billing/subscriptions", admin,
		`{"customer_id":"usr_customer","plan_id":"plan_starter","amount":9.99,"cycle":"monthly"}`)
	if code != 201 {
		t.Fatalf("subscription: %d %v", code, out)
	}
	past := time.Now().UTC().AddDate(0, 0, -10).Format("2006-01-02")
	code, out = do(t, h, "POST", "/api/v1/billing/invoices", admin,
		`{"customer_id":"usr_customer","description":"Starter hosting","amount":9.99,"due_date":"`+past+`"}`)
	if code != 201 {
		t.Fatalf("invoice: %d %v", code, out)
	}
	invID := out["data"].(map[string]any)["id"].(string)
	// Checkout honest: configured but no fake charge.
	code, out = do(t, h, "POST", "/api/v1/billing/invoices/"+invID+"/checkout", admin, `{}`)
	if code != 200 || !strings.Contains(out["data"].(map[string]any)["message"].(string), "No charge was made") {
		t.Fatalf("checkout honesty: %d %v", code, out)
	}
	// Sweep: overdue + auto-suspend customer.
	a.runBillingSweep(context.Background())
	inv, _ := a.store.Resource("invoices", invID)
	cust, _ := a.store.UserByID("usr_customer")
	if fieldStr(*inv, "status") != "overdue" || cust.Status != "suspended" {
		t.Fatalf("sweep: invoice=%v customer=%v", inv.Fields, cust.Status)
	}
	// Mark paid -> customer reactivated.
	code, out = do(t, h, "POST", "/api/v1/billing/invoices/"+invID+"/mark-paid", admin,
		`{"method":"bank_transfer","note":"paid by bank"}`)
	cust, _ = a.store.UserByID("usr_customer")
	if code != 200 || cust.Status != "active" ||
		out["data"].(map[string]any)["fields"].(map[string]any)["status"] != "paid" {
		t.Fatalf("mark paid: %d %v customer=%s", code, out, cust.Status)
	}
	// Customer sees own invoices only.
	custTok := login(t, h, "customer@lirapanel.local")
	code, out = do(t, h, "GET", "/api/v1/billing/invoices", custTok, "")
	if code != 200 || len(out["data"].([]any)) != 1 {
		t.Fatalf("customer invoices: %d %v", code, out)
	}
}

func TestRemoteServerHeartbeat(t *testing.T) {
	h, a, _ := testAppV5(t)
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/servers/remote", admin,
		`{"name":"node-2","hostname":"node2.example.com","ip":"203.0.113.50","ssh_user":"root","region":"EU"}`)
	if code != 201 {
		t.Fatalf("register remote: %d %v", code, out)
	}
	token := out["enrollment"].(map[string]any)["token"].(string)
	srvID := out["data"].(map[string]any)["id"].(string)
	// Token hash only in store; plaintext nowhere in state snapshot.
	srv, _ := a.store.Server(srvID)
	if srv.EnrollmentTokenHash == token || srv.EnrollmentTokenHash != hashToken(token) {
		t.Fatal("enrollment token not stored as hash")
	}
	// Bad token rejected, good token flips online with metrics.
	code, _ = do(t, h, "POST", "/api/v1/agent/heartbeat", "ve_wrong", `{"cpu_percent":10}`)
	if code != 401 {
		t.Fatalf("bad heartbeat token: got %d", code)
	}
	code, out = do(t, h, "POST", "/api/v1/agent/heartbeat", token,
		`{"agent_version":"0.5.0","os":"Ubuntu 24.04","cpu_percent":42,"memory_percent":55,"disk_percent":61,"uptime_seconds":12345}`)
	if code != 200 {
		t.Fatalf("heartbeat: %d %v", code, out)
	}
	srv, _ = a.store.Server(srvID)
	if srv.Status != "online" || !srv.Enrolled || srv.CPUPercent != 42 || srv.LastSeenAt.IsZero() {
		t.Fatalf("server after heartbeat: %+v", srv)
	}
	// Stale heartbeat -> offline in list view.
	a.store.UpdateServer(srvID, map[string]any{"last_seen_at": time.Now().UTC().Add(-10 * time.Minute)})
	code, out = do(t, h, "GET", "/api/v1/servers", admin, "")
	found := false
	for _, s := range out["data"].([]any) {
		m := s.(map[string]any)
		if m["id"] == srvID && m["status"] == "offline" {
			found = true
		}
	}
	if code != 200 || !found {
		t.Fatalf("stale server not offline: %d %v", code, out)
	}
	// Rotate token: old dies.
	code, out = do(t, h, "POST", "/api/v1/servers/"+srvID+"/enrollment-token", admin, `{}`)
	newToken := out["enrollment"].(map[string]any)["token"].(string)
	code, _ = do(t, h, "POST", "/api/v1/agent/heartbeat", token, `{}`)
	if code != 401 {
		t.Fatalf("old token still works: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/agent/heartbeat", newToken, `{}`)
	if code != 200 {
		t.Fatalf("new token rejected: %d", code)
	}
}

func TestSupportTickets(t *testing.T) {
	h, _, _ := testAppV5(t)
	cust := login(t, h, "customer@lirapanel.local")
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/tickets", cust,
		`{"subject":"Website slow","message":"My site takes 10 seconds","priority":"high"}`)
	if code != 201 {
		t.Fatalf("create ticket: %d %v", code, out)
	}
	id := out["data"].(map[string]any)["id"].(string)
	code, out = do(t, h, "POST", "/api/v1/tickets/"+id+"/reply", admin,
		`{"message":"We are checking PHP-FPM now."}`)
	fields := out["data"].(map[string]any)["fields"].(map[string]any)
	if code != 200 || fields["status"] != "answered" || len(fields["messages"].([]any)) != 2 {
		t.Fatalf("admin reply: %d %v", code, out)
	}
	code, out = do(t, h, "PATCH", "/api/v1/tickets/"+id, admin, `{"status":"closed"}`)
	if code != 200 || out["data"].(map[string]any)["fields"].(map[string]any)["status"] != "closed" {
		t.Fatalf("close ticket: %d %v", code, out)
	}
	code, out = do(t, h, "GET", "/api/v1/tickets", cust, "")
	if code != 200 || len(out["data"].([]any)) != 1 {
		t.Fatalf("customer tickets: %d %v", code, out)
	}
}

func TestStateV5RoundTripPreservesTokenHash(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	t.Setenv("LIRAPANEL_ADMIN_EMAIL", "admin@example.com")
	t.Setenv("LIRAPANEL_ADMIN_PASSWORD", "AdminPass!1")
	store, _, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	srv := store.CreateServer(Server{OrganizationID: "org_main", Name: "node", Hostname: "node.example.com",
		Kind: "remote", EnrollmentTokenHash: hashToken("ve_test123")})
	store.SetSetting("billing_currency", "EUR")
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "ve_test123") {
		t.Fatal("plaintext enrollment token in state file")
	}
	// Reopen: hash + settings preserved, version 5.
	store2 := storeFromState(mustState(t, path))
	got, ok := store2.Server(srv.ID)
	if !ok || got.EnrollmentTokenHash != hashToken("ve_test123") || store2.Setting("billing_currency") != "EUR" {
		t.Fatalf("round trip: %+v", got)
	}
}

func mustState(t *testing.T, path string) stateFile {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var st stateFile
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if st.Version != 5 {
		t.Fatalf("state version %d want 5", st.Version)
	}
	return st
}
