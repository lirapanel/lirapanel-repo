// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc8 backend tests: Docker catalog async install + live progress +
// public proxy/basic-auth, existing public-bind preservation, BIND9
// status/control + zone wiring, PHP manager + async apt jobs.
// External programs are stubbed via the rc8 runner vars + env bins.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type rc8Stub struct {
	mu       sync.Mutex
	streamed []string
	output   []string
}

func (s *rc8Stub) install(t *testing.T) {
	t.Helper()
	oldStream, oldOut, oldHealth := rc8RunStreaming, rc8RunOutput, rc8HealthCheck
	rc8RunStreaming = func(ctx context.Context, env []string, name string, args []string, onLine func(string)) error {
		s.mu.Lock()
		s.streamed = append(s.streamed, filepath.Base(name)+" "+strings.Join(args, " "))
		s.mu.Unlock()
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "pull"):
			onLine("app Pulling fs layer")
			onLine("app Downloading [====> ] 10MB/50MB")
			onLine("app Pull complete")
		case strings.Contains(joined, "up -d"):
			onLine("Network test_default Creating")
			onLine("Container test-app-1 Created")
			onLine("Container test-app-1 Starting")
			onLine("Container test-app-1 Started")
		default:
			onLine("ok: " + joined)
		}
		return nil
	}
	rc8RunOutput = func(ctx context.Context, stdin string, name string, args ...string) (string, error) {
		s.mu.Lock()
		s.output = append(s.output, filepath.Base(name)+" "+strings.Join(args, " "))
		s.mu.Unlock()
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "passwd -apr1"):
			if strings.TrimSpace(stdin) == "" {
				return "", fmt.Errorf("no password on stdin")
			}
			return "$apr1$stubhashvalue\n", nil
		case strings.HasPrefix(joined, "is-active"):
			return "active\n", nil
		case strings.HasPrefix(joined, "is-enabled"):
			return "enabled\n", nil
		case strings.HasPrefix(joined, "cat "):
			return "[Unit]\nDescription=stub\n", nil
		case joined == "-v":
			return "BIND 9.18.30 (Extended Support Version) <id:stub>\n", nil
		case strings.Contains(joined, "dpkg") || strings.HasPrefix(joined, "-W"):
			return "", fmt.Errorf("not installed")
		}
		return "ok\n", nil
	}
	rc8HealthCheck = func(ctx context.Context, port int, httpApp bool) error { return nil }
	t.Cleanup(func() {
		rc8RunStreaming, rc8RunOutput, rc8HealthCheck = oldStream, oldOut, oldHealth
	})
}

func (s *rc8Stub) streamedText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.streamed, "\n")
}

func waitRC8Job(t *testing.T, h http.Handler, path, token string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		code, out := do(t, h, "GET", path, token, "")
		if code != http.StatusOK {
			t.Fatalf("job poll %s: %d %v", path, code, out)
		}
		data := out["data"].(map[string]any)
		if data["status"] == "done" || data["status"] == "failed" {
			return data
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish", path)
	return nil
}

func TestRC8DockerInstallProgressProxyAndBasicAuth(t *testing.T) {
	h, a, root := rc6App(t)
	stubDockerStacks(t, root)
	stub := &rc8Stub{}
	stub.install(t)
	// Panel vhost exists so the apps include must be inserted.
	avail := filepath.Join(root, "sites-available")
	_ = os.MkdirAll(avail, 0o755)
	vhost := "server {\n    listen 8080;\n    location / {\n        proxy_pass http://127.0.0.1:8090;\n    }\n}\n"
	if err := os.WriteFile(filepath.Join(avail, "lirapanel-panel"), []byte(vhost), 0o644); err != nil {
		t.Fatal(err)
	}
	customer := a.sessions.create("usr_customer")
	other := a.store.CreateUser(&User{ID: "usr_other8", OrganizationID: "org_acme",
		Email: "other8@example.com", Name: "Other", Role: RoleCustomer, Status: "active"})
	otherTok := a.sessions.create(other.ID)
	admin := a.sessions.create("usr_admin")

	// Catalog carries login hints + access type.
	code, out := do(t, h, "GET", "/api/v1/docker/catalog", customer, "")
	if code != http.StatusOK {
		t.Fatalf("catalog: %d", code)
	}
	foundHint := false
	for _, item := range out["data"].([]any) {
		m := item.(map[string]any)
		if m["id"] == "uptime-kuma" && strings.Contains(m["login_hint"].(string), "create the admin") &&
			m["access_type"] == "http" {
			foundHint = true
		}
		if m["id"] == "redis" && m["access_type"] != "tcp" {
			t.Fatalf("redis must be tcp access: %v", m)
		}
	}
	if !foundHint {
		t.Fatal("uptime-kuma login_hint missing")
	}

	// Async install returns job_id + backward-compat access fields.
	code, out = do(t, h, "POST", "/api/v1/docker/catalog/uptime-kuma/install", customer,
		`{"name":"my-kuma"}`)
	if code != http.StatusCreated || out["job_id"] == "" || out["job_id"] == nil {
		t.Fatalf("install: %d %v", code, out)
	}
	jobID := out["job_id"].(string)
	access := out["access"].(map[string]any)
	// rc19: primary access is the direct public port; the
	// /apps/<stack>/ proxy is secondary only.
	wantAccessURL := fmt.Sprintf("http://203.0.113.10:%d/", int(access["port"].(float64)))
	if access["access_url"] != wantAccessURL || access["url"] != wantAccessURL ||
		access["proxy_url"] != "/apps/my-kuma/" || access["password_once"] == "" ||
		access["health"] != "starting" || access["access_ready"] != false ||
		access["public_bind"] != true {
		t.Fatalf("access fields: %v (want %s)", access, wantAccessURL)
	}
	if out["access_url"] != wantAccessURL {
		t.Fatalf("top-level access_url: %v", out["access_url"])
	}
	if strings.Contains(stateJSON(t, a), access["password_once"].(string)) {
		t.Fatal("catalog password persisted in state")
	}
	// Compose file exists immediately, public-bound (no 127.0.0.1).
	compose, err := os.ReadFile(filepath.Join(root, "stacks/my-kuma/docker-compose.yml"))
	if err != nil || strings.Contains(string(compose), "127.0.0.1:") ||
		!strings.Contains(string(compose), fmt.Sprintf("\"%d:3001\"", int(access["port"].(float64)))) {
		t.Fatalf("compose: %v\n%s", err, compose)
	}

	job := waitRC8Job(t, h, "/api/v1/docker/install-jobs/"+jobID, customer)
	if job["status"] != "done" || job["percent"].(float64) != 100 ||
		job["access_url"] != wantAccessURL || job["proxy_url"] != "/apps/my-kuma/" ||
		job["stack"] != "my-kuma" || job["health"] != "ok" || job["access_ready"] != true {
		t.Fatalf("job done expected: %v", job)
	}
	logText := fmt.Sprint(job["log"])
	if !strings.Contains(logText, "Pulling") || !strings.Contains(logText, "Access ready: "+wantAccessURL) ||
		!strings.Contains(logText, "opened in UFW") {
		t.Fatalf("job log missing progress: %v", job["log"])
	}
	creds, _ := job["credentials"].(map[string]any)
	if creds == nil || creds["password_once"] != access["password_once"] {
		t.Fatalf("owner credentials missing: %v", job)
	}
	// Other customer cannot see the job; admin can but gets no credentials.
	code, _ = do(t, h, "GET", "/api/v1/docker/install-jobs/"+jobID, otherTok, "")
	if code != http.StatusNotFound {
		t.Fatalf("other customer job: %d", code)
	}
	code, out = do(t, h, "GET", "/api/v1/docker/install-jobs/"+jobID, admin, "")
	if code != http.StatusOK || out["data"].(map[string]any)["credentials"] != nil {
		t.Fatalf("admin must not receive owner credentials: %d %v", code, out)
	}
	// Snippet + vhost include written.
	snippet, err := os.ReadFile(filepath.Join(root, "snippets/lirapanel-apps/my-kuma.conf"))
	if err != nil || !strings.Contains(string(snippet), "location ^~ /apps/my-kuma/") ||
		!strings.Contains(string(snippet), "proxy_pass http://127.0.0.1:") {
		t.Fatalf("snippet: %v\n%s", err, snippet)
	}
	vhostAfter, _ := os.ReadFile(filepath.Join(avail, "lirapanel-panel"))
	if !strings.Contains(string(vhostAfter), "snippets/lirapanel-apps/*.conf") {
		t.Fatalf("vhost include missing:\n%s", vhostAfter)
	}
	if !strings.Contains(stub.streamedText(), "pull") ||
		!strings.Contains(stub.streamedText(), "up -d") {
		t.Fatalf("compose pull/up not streamed: %s", stub.streamedText())
	}

	// Basic auth: validation, owner scope, set + delete.
	code, _ = do(t, h, "POST", "/api/v1/docker/stacks/my-kuma/access", otherTok,
		`{"basic_auth_user":"boss","password":"longenough1"}`)
	if code != http.StatusNotFound {
		t.Fatalf("other customer access set: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/docker/stacks/my-kuma/access", customer,
		`{"basic_auth_user":"bad user!","password":"longenough1"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("bad basic user: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/docker/stacks/my-kuma/access", customer,
		`{"basic_auth_user":"boss","password":"short"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("short password: %d", code)
	}
	code, out = do(t, h, "POST", "/api/v1/docker/stacks/my-kuma/access", customer,
		`{"basic_auth_user":"boss","password":"longenough1"}`)
	if code != http.StatusOK || out["access"].(map[string]any)["basic_auth"] != true ||
		!strings.Contains(out["access"].(map[string]any)["note"].(string), "bypasses it") ||
		out["access"].(map[string]any)["access_url"] != wantAccessURL {
		t.Fatalf("access set: %d %v", code, out)
	}
	snippet, _ = os.ReadFile(filepath.Join(root, "snippets/lirapanel-apps/my-kuma.conf"))
	if !strings.Contains(string(snippet), "auth_basic") ||
		!strings.Contains(string(snippet), "my-kuma.htpasswd") {
		t.Fatalf("snippet auth missing:\n%s", snippet)
	}
	htpasswd, err := os.ReadFile(filepath.Join(root, "lirapanel-apps-auth/my-kuma.htpasswd"))
	if err != nil || !strings.HasPrefix(string(htpasswd), "boss:$apr1$") ||
		strings.Contains(string(htpasswd), "longenough1") {
		t.Fatalf("htpasswd: %v %s", err, htpasswd)
	}
	code, out = do(t, h, "DELETE", "/api/v1/docker/stacks/my-kuma/access", customer, "")
	if code != http.StatusOK || out["access"].(map[string]any)["basic_auth"] != false {
		t.Fatalf("access delete: %d %v", code, out)
	}
	snippet, _ = os.ReadFile(filepath.Join(root, "snippets/lirapanel-apps/my-kuma.conf"))
	if strings.Contains(string(snippet), "auth_basic") {
		t.Fatalf("snippet auth not removed:\n%s", snippet)
	}
	if _, err := os.Stat(filepath.Join(root, "lirapanel-apps-auth/my-kuma.htpasswd")); !os.IsNotExist(err) {
		t.Fatal("htpasswd not removed")
	}

	// Remove drops the proxy snippet too.
	code, _ = do(t, h, "POST", "/api/v1/docker/stacks/my-kuma/remove", customer, `{}`)
	if code != http.StatusOK {
		t.Fatalf("remove: %d", code)
	}
	if _, err := os.Stat(filepath.Join(root, "snippets/lirapanel-apps/my-kuma.conf")); !os.IsNotExist(err) {
		t.Fatal("snippet not removed with stack")
	}
}

func TestRC8ExistingPublicBindPreserved(t *testing.T) {
	h, a, root := rc6App(t)
	stubDockerStacks(t, root)
	stub := &rc8Stub{}
	stub.install(t)
	admin := a.sessions.create("usr_admin")
	// Simulate the live fix: uptime-kuma already public on 42984.
	dir := filepath.Join(root, "stacks/uptime-kuma")
	_ = os.MkdirAll(dir, 0o750)
	compose := "services:\n  app:\n    image: louislam/uptime-kuma:1\n    restart: unless-stopped\n    ports:\n      - \"42984:3001\"\n    volumes:\n      - kuma-data:/app/data\nvolumes:\n  kuma-data:\n"
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(compose), 0o600); err != nil {
		t.Fatal(err)
	}
	a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "uptime-kuma", "catalog_id": "uptime-kuma",
			"port": int64(42984), "status": "running", "source": "catalog"}})

	code, out := do(t, h, "GET", "/api/v1/docker/stacks", admin, "")
	if code != http.StatusOK {
		t.Fatalf("stacks: %d %v", code, out)
	}
	access := out["data"].(map[string]any)["access"].(map[string]any)["uptime-kuma"].(map[string]any)
	if access["access_url"] != "http://203.0.113.10:42984/" ||
		access["proxy_url"] != "/apps/uptime-kuma/" || access["public_bind"] != true ||
		access["health"] != "ok" || access["access_ready"] != true {
		t.Fatalf("public bind access wrong: %v", access)
	}
	// Re-install click preserves bind/port instead of reverting.
	code, out = do(t, h, "POST", "/api/v1/docker/catalog/uptime-kuma/install", admin,
		`{"name":"uptime-kuma"}`)
	if code != http.StatusOK || out["existing"] != true ||
		out["access_url"] != "http://203.0.113.10:42984/" {
		t.Fatalf("preserve install: %d %v", code, out)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "docker-compose.yml"))
	if string(after) != compose {
		t.Fatalf("compose bind was reverted:\n%s", after)
	}
}

func TestRC8BindStatusControlAndZoneWiring(t *testing.T) {
	h, a, root := rc6App(t)
	stub := &rc8Stub{}
	stub.install(t)
	bindConf := filepath.Join(root, "bindconf")
	_ = os.MkdirAll(bindConf, 0o755)
	_ = os.WriteFile(filepath.Join(bindConf, "named.conf.local"), []byte("// local\n"), 0o644)
	_ = os.WriteFile(filepath.Join(bindConf, "named.conf"), []byte("// main\n"), 0o644)
	t.Setenv("LIRA_BIND_CONF_DIR", bindConf)
	namedStub := stubBin(t, filepath.Join(root, "bin"), "named", "echo 'BIND 9.18.30'")
	t.Setenv("LIRA_NAMED_BIN", namedStub)
	admin := a.sessions.create("usr_admin")
	customer := a.sessions.create("usr_customer")

	code, out := do(t, h, "GET", "/api/v1/dns/bind", admin, "")
	data := out["data"].(map[string]any)
	if code != http.StatusOK || data["installed"] != true || data["active"] != true ||
		data["enabled"] != true || !strings.Contains(data["version"].(string), "BIND 9.18") ||
		data["instructions"] == nil || data["note"] == "" {
		t.Fatalf("bind status: %d %v", code, out)
	}
	// Customer cannot control BIND; bad action rejected.
	code, _ = do(t, h, "POST", "/api/v1/dns/bind/restart", customer, `{}`)
	if code != http.StatusForbidden {
		t.Fatalf("customer bind restart: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/dns/bind/rm-rf", admin, `{}`)
	if code != http.StatusBadRequest {
		t.Fatalf("bad bind action: %d", code)
	}
	code, out = do(t, h, "POST", "/api/v1/dns/bind/restart", admin, `{}`)
	if code != http.StatusOK {
		t.Fatalf("bind restart: %d %v", code, out)
	}
	local, _ := os.ReadFile(filepath.Join(bindConf, "named.conf.local"))
	if !strings.Contains(string(local), "named.conf.lirapanel") ||
		!strings.Contains(string(local), "zones.conf") {
		t.Fatalf("bind includes not wired:\n%s", local)
	}
	// Zone create writes zone file + include and keeps wiring.
	code, out = do(t, h, "POST", "/api/v1/dns/zones", admin, `{"domain":"rc8zone.example.com"}`)
	if code != http.StatusCreated {
		t.Fatalf("zone create: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "bind/db.rc8zone.example.com")); err != nil {
		t.Fatalf("zone file missing: %v", err)
	}
	inc, err := os.ReadFile(filepath.Join(root, "bind/named.conf.lirapanel"))
	if err != nil || !strings.Contains(string(inc), `zone "rc8zone.example.com"`) {
		t.Fatalf("zone include: %v\n%s", err, inc)
	}
	code, out = do(t, h, "GET", "/api/v1/dns/bind", admin, "")
	if out["data"].(map[string]any)["zone_count"].(float64) < 1 {
		t.Fatalf("zone_count: %v", out)
	}
}

func TestRC8PHPManagerAndJobs(t *testing.T) {
	h, a, root := rc6App(t)
	stub := &rc8Stub{}
	stub.install(t)
	phpRoot := filepath.Join(root, "phpetc")
	_ = os.MkdirAll(filepath.Join(phpRoot, "8.3/fpm/conf.d"), 0o755)
	_ = os.MkdirAll(filepath.Join(phpRoot, "8.3/mods-available"), 0o755)
	_ = os.WriteFile(filepath.Join(phpRoot, "8.3/mods-available/gd.ini"), []byte("extension=gd.so\n"), 0o644)
	_ = os.WriteFile(filepath.Join(phpRoot, "8.3/mods-available/curl.ini"), []byte("extension=curl.so\n"), 0o644)
	_ = os.WriteFile(filepath.Join(phpRoot, "8.3/fpm/conf.d/20-gd.ini"), []byte("extension=gd.so\n"), 0o644)
	t.Setenv("LIRA_PHP_ETC_ROOT", phpRoot)
	a.prov.cfg.PHPEtcRoot = phpRoot
	sources := filepath.Join(root, "apt-sources")
	_ = os.MkdirAll(sources, 0o755)
	t.Setenv("LIRA_APT_SOURCES_DIR", sources)
	admin := a.sessions.create("usr_admin")
	customer := a.sessions.create("usr_customer")

	code, out := do(t, h, "GET", "/api/v1/php/manager", admin, "")
	if code != http.StatusOK {
		t.Fatalf("php manager: %d %v", code, out)
	}
	versions := out["data"].(map[string]any)["versions"].([]any)
	if len(versions) != 5 {
		t.Fatalf("want 5 versions 8.1-8.5, got %v", versions)
	}
	var v83, v85 map[string]any
	for _, item := range versions {
		m := item.(map[string]any)
		if m["version"] == "8.3" {
			v83 = m
		}
		if m["version"] == "8.5" {
			v85 = m
		}
	}
	if v83 == nil || v83["installed"] != true || v83["fpm_active"] != true {
		t.Fatalf("8.3 state: %v", v83)
	}
	if v85 == nil || v85["installed"] != false || v85["installable"] != true {
		t.Fatalf("8.5 state: %v", v85)
	}
	extState := map[string]map[string]any{}
	for _, e := range v83["extensions"].([]any) {
		m := e.(map[string]any)
		extState[m["name"].(string)] = m
	}
	if extState["gd"]["installed"] != true || extState["gd"]["enabled"] != true ||
		extState["curl"]["installed"] != true || extState["curl"]["enabled"] != false {
		t.Fatalf("extension state: gd=%v curl=%v", extState["gd"], extState["curl"])
	}

	// Validation + auth.
	code, _ = do(t, h, "POST", "/api/v1/php/versions/9.9/install", admin, `{}`)
	if code != http.StatusBadRequest {
		t.Fatalf("bad php version: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/php/versions/8.4/install", customer, `{}`)
	if code != http.StatusForbidden {
		t.Fatalf("customer php install: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/php/versions/8.3/extensions/evil/install", admin, `{}`)
	if code != http.StatusBadRequest {
		t.Fatalf("bad extension: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/php/versions/8.5/extensions/gd/install", admin, `{}`)
	if code != http.StatusConflict {
		t.Fatalf("ext on uninstalled version: %d", code)
	}

	// Install 8.4: PPA ensured, apt packages, FPM enabled, job done.
	code, out = do(t, h, "POST", "/api/v1/php/versions/8.4/install", admin, `{}`)
	if code != http.StatusAccepted || out["job_id"] == nil {
		t.Fatalf("php install start: %d %v", code, out)
	}
	job := waitRC8Job(t, h, "/api/v1/php/jobs/"+out["job_id"].(string), admin)
	if job["status"] != "done" || job["percent"].(float64) != 100 {
		t.Fatalf("php install job: %v", job)
	}
	streamed := stub.streamedText()
	for _, want := range []string{"ppa:ondrej/php", "php8.4-fpm", "php8.4-gd",
		"enable --now php8.4-fpm"} {
		if !strings.Contains(streamed, want) {
			t.Fatalf("php install commands missing %q:\n%s", want, streamed)
		}
	}

	// Extension install/enable/disable + rebuild jobs.
	for _, path := range []string{
		"/api/v1/php/versions/8.3/extensions/redis/install",
		"/api/v1/php/versions/8.3/extensions/curl/enable",
		"/api/v1/php/versions/8.3/extensions/gd/disable",
		"/api/v1/php/versions/8.3/rebuild",
	} {
		code, out = do(t, h, "POST", path, admin, `{}`)
		if code != http.StatusAccepted {
			t.Fatalf("%s: %d %v", path, code, out)
		}
		job = waitRC8Job(t, h, "/api/v1/php/jobs/"+out["job_id"].(string), admin)
		if job["status"] != "done" {
			t.Fatalf("%s job: %v", path, job)
		}
	}
	streamed = stub.streamedText()
	for _, want := range []string{"php8.3-redis", "-v 8.3 curl", "-v 8.3 gd",
		"restart php8.3-fpm", "reload nginx"} {
		if !strings.Contains(streamed, want) {
			t.Fatalf("php commands missing %q:\n%s", want, streamed)
		}
	}
	// rc20: PHP jobs are auth + owner isolation — a customer polling
	// the admin's job gets 404 (not 403, job existence not leaked).
	code, _ = do(t, h, "GET", "/api/v1/php/jobs/"+out["job_id"].(string), customer, "")
	if code != http.StatusNotFound {
		t.Fatalf("customer php job: %d", code)
	}
}
