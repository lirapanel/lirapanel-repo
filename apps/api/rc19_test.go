// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc19 backend tests: Docker catalog HTTP apps on a direct public
// port (n8n blank-page fix), existing localhost-bound stack repair
// without reinstall, UFW opening as warning-only, health /
// access_ready, and honest catalog notes. External programs are
// stubbed (rc8 runners + rc19 UFW/probe vars + stub docker binary).

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type rc19Stub struct {
	mu       sync.Mutex
	ufwPorts []int
	ufwErr   error
	probeOK  bool
}

func (s *rc19Stub) install(t *testing.T) {
	t.Helper()
	oldUfw, oldProbe := rc19UfwAllow, rc19HealthProbe
	rc19UfwAllow = func(ctx context.Context, bin string, port int) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.ufwPorts = append(s.ufwPorts, port)
		return s.ufwErr
	}
	rc19HealthProbe = func(ctx context.Context, port int) bool { return s.probeOK }
	t.Cleanup(func() { rc19UfwAllow, rc19HealthProbe = oldUfw, oldProbe })
}

func (s *rc19Stub) ufwCalls() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int{}, s.ufwPorts...)
}

func writeStackCompose(t *testing.T, root, name, compose string) string {
	t.Helper()
	dir := filepath.Join(root, "stacks", name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(path, []byte(compose), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRC19CatalogPublicBindAndEnv(t *testing.T) {
	publicURL := "http://203.0.113.10:23456/"
	httpApps := map[string]bool{
		"wordpress": true, "nginx": true, "nextcloud": true, "ghost": true,
		"matomo": true, "phpmyadmin": true, "uptime-kuma": true,
		"n8n": true, "vaultwarden": true,
	}
	seen := map[string]bool{}
	for _, app := range dockerCatalog() {
		seen[app.ID] = true
		yaml := app.compose("test-"+app.ID, 23456, app.Username, "Passw0rd!x", "DbPassw0rd!x", publicURL)
		if err := validateComposeYAML(yaml); err != nil {
			t.Fatalf("catalog %s compose invalid: %v\n%s", app.ID, err, yaml)
		}
		if httpApps[app.ID] {
			if catalogAccessType(app.ID) != "http" {
				t.Fatalf("%s must be http access type", app.ID)
			}
			if !strings.Contains(yaml, fmt.Sprintf(`"23456:%d"`, app.ContainerPort)) ||
				strings.Contains(yaml, "127.0.0.1:23456:") {
				t.Fatalf("%s HTTP app not public-bound:\n%s", app.ID, yaml)
			}
		} else {
			if catalogAccessType(app.ID) != "tcp" {
				t.Fatalf("%s must be tcp access type", app.ID)
			}
			if !strings.Contains(yaml, "127.0.0.1:23456:") {
				t.Fatalf("%s TCP app must stay localhost-only:\n%s", app.ID, yaml)
			}
		}
		switch app.ID {
		case "n8n":
			for _, want := range []string{
				`WEBHOOK_URL: "http://203.0.113.10:23456/"`,
				`N8N_EDITOR_BASE_URL: "http://203.0.113.10:23456/"`,
				`N8N_HOST: "203.0.113.10"`, `N8N_PROTOCOL: "http"`,
				`N8N_SECURE_COOKIE: "false"`,
			} {
				if !strings.Contains(yaml, want) {
					t.Fatalf("n8n env missing %s:\n%s", want, yaml)
				}
			}
		case "ghost":
			if !strings.Contains(yaml, `url: "http://203.0.113.10:23456"`) {
				t.Fatalf("ghost url env missing:\n%s", yaml)
			}
		case "nextcloud":
			for _, want := range []string{
				`NEXTCLOUD_TRUSTED_DOMAINS: "203.0.113.10 203.0.113.10:23456"`,
				`OVERWRITEHOST: "203.0.113.10:23456"`,
				`OVERWRITEPROTOCOL: "http"`,
				`OVERWRITECLIURL: "http://203.0.113.10:23456"`,
			} {
				if !strings.Contains(yaml, want) {
					t.Fatalf("nextcloud env missing %s:\n%s", want, yaml)
				}
			}
		case "vaultwarden":
			if !strings.Contains(yaml, `DOMAIN: "http://203.0.113.10:23456"`) ||
				!strings.Contains(yaml, `ADMIN_TOKEN: "Passw0rd!x"`) {
				t.Fatalf("vaultwarden env wrong:\n%s", yaml)
			}
		case "wordpress", "matomo":
			// Bundled DB service must never publish a port.
			if strings.Count(yaml, "ports:") != 1 {
				t.Fatalf("%s must publish exactly one port:\n%s", app.ID, yaml)
			}
		}
	}
	for id := range httpApps {
		if !seen[id] {
			t.Fatalf("catalog missing HTTP app %s", id)
		}
	}
	for _, id := range []string{"mysql", "postgresql", "redis"} {
		if !seen[id] {
			t.Fatalf("catalog missing TCP app %s", id)
		}
	}
}

func TestRC19ExistingN8nRepairOnStackList(t *testing.T) {
	h, a, root := rc6App(t)
	stubDockerStacks(t, root)
	stub := &rc8Stub{}
	stub.install(t)
	rc19 := &rc19Stub{probeOK: true}
	rc19.install(t)
	admin := a.sessions.create("usr_admin")

	// the project owner's existing n8n: localhost-bound, proxy access_url,
	// data volume present. No reinstall must be needed.
	composePath := writeStackCompose(t, root, "n8n", `services:
  app:
    image: n8nio/n8n:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:23457:5678"
    environment:
      N8N_SECURE_COOKIE: "false"
    volumes:
      - n8n-data:/home/node/.n8n
volumes:
  n8n-data:
`)
	rec := a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "n8n", "catalog_id": "n8n",
			"port": int64(23457), "status": "running", "source": "catalog",
			"access_url": "/apps/n8n/", "proxy_url": "/apps/n8n/", "health": "ok"}})

	code, out := do(t, h, "GET", "/api/v1/docker/stacks", admin, "")
	if code != http.StatusOK {
		t.Fatalf("stacks: %d %v", code, out)
	}
	access := out["data"].(map[string]any)["access"].(map[string]any)["n8n"].(map[string]any)
	if access["access_url"] != "http://203.0.113.10:23457/" ||
		access["url"] != "http://203.0.113.10:23457/" ||
		access["proxy_url"] != "/apps/n8n/" || access["public_bind"] != true ||
		access["health"] != "ok" || access["access_ready"] != true {
		t.Fatalf("repaired access wrong: %v", access)
	}
	after, _ := os.ReadFile(composePath)
	for _, want := range []string{`"23457:5678"`,
		`WEBHOOK_URL: "http://203.0.113.10:23457/"`,
		`N8N_HOST: "203.0.113.10"`, "n8n-data:/home/node/.n8n"} {
		if !strings.Contains(string(after), want) {
			t.Fatalf("repaired compose missing %s:\n%s", want, after)
		}
	}
	if strings.Contains(string(after), "127.0.0.1:23457") {
		t.Fatalf("compose still localhost-bound:\n%s", after)
	}
	if !strings.Contains(stub.streamedText(), "up -d") {
		t.Fatalf("repair did not compose up: %s", stub.streamedText())
	}
	if calls := rc19.ufwCalls(); len(calls) != 1 || calls[0] != 23457 {
		t.Fatalf("ufw calls: %v", calls)
	}
	if fresh, ok := a.store.Resource("docker_stacks", rec.ID); !ok ||
		fieldStr(*fresh, "access_url") != "http://203.0.113.10:23457/" ||
		!fieldBool(*fresh, "access_ready") {
		t.Fatalf("record not updated: %v", fresh)
	}

	// Idempotent: a second list does no compose up and no UFW exec.
	upsBefore := strings.Count(stub.streamedText(), "up -d")
	code, out = do(t, h, "GET", "/api/v1/docker/stacks", admin, "")
	if code != http.StatusOK {
		t.Fatalf("stacks again: %d", code)
	}
	if got := strings.Count(stub.streamedText(), "up -d"); got != upsBefore {
		t.Fatalf("repair not idempotent: up count %d -> %d", upsBefore, got)
	}
	if calls := rc19.ufwCalls(); len(calls) != 1 {
		t.Fatalf("ufw re-executed on second list: %v", calls)
	}
	access = out["data"].(map[string]any)["access"].(map[string]any)["n8n"].(map[string]any)
	if access["access_url"] != "http://203.0.113.10:23457/" || access["access_ready"] != true {
		t.Fatalf("second list access wrong: %v", access)
	}

	// Access endpoint agrees.
	code, out = do(t, h, "GET", "/api/v1/docker/stacks/n8n/access", admin, "")
	if code != http.StatusOK ||
		out["access"].(map[string]any)["access_url"] != "http://203.0.113.10:23457/" {
		t.Fatalf("access endpoint: %d %v", code, out)
	}
}

func TestRC19RepairViaAccessEndpointAndInstallReclick(t *testing.T) {
	h, a, root := rc6App(t)
	stubDockerStacks(t, root)
	stub := &rc8Stub{}
	stub.install(t)
	rc19 := &rc19Stub{probeOK: true}
	rc19.install(t)
	admin := a.sessions.create("usr_admin")

	// Ghost repaired via the access endpoint; existing env kept.
	ghostPath := writeStackCompose(t, root, "my-ghost", `services:
  app:
    image: ghost:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:23458:2368"
    environment:
      NODE_ENV: "production"
    volumes:
      - ghost-content:/var/lib/ghost/content
volumes:
  ghost-content:
`)
	a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "my-ghost", "catalog_id": "ghost",
			"port": int64(23458), "status": "running", "source": "catalog"}})
	code, out := do(t, h, "GET", "/api/v1/docker/stacks/my-ghost/access", admin, "")
	access := out["access"].(map[string]any)
	if code != http.StatusOK || access["access_url"] != "http://203.0.113.10:23458/" ||
		access["access_ready"] != true {
		t.Fatalf("ghost access repair: %d %v", code, out)
	}
	ghostYAML, _ := os.ReadFile(ghostPath)
	if !strings.Contains(string(ghostYAML), `"23458:2368"`) ||
		!strings.Contains(string(ghostYAML), `url: "http://203.0.113.10:23458"`) ||
		!strings.Contains(string(ghostYAML), `NODE_ENV: "production"`) {
		t.Fatalf("ghost compose not repaired:\n%s", ghostYAML)
	}

	// Install re-click on a localhost-bound kuma repairs it and the
	// job reports the public URL + ready health.
	writeStackCompose(t, root, "my-kuma", `services:
  app:
    image: louislam/uptime-kuma:1
    restart: unless-stopped
    ports:
      - "127.0.0.1:23459:3001"
    volumes:
      - kuma-data:/app/data
volumes:
  kuma-data:
`)
	a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "my-kuma", "catalog_id": "uptime-kuma",
			"port": int64(23459), "status": "running", "source": "catalog",
			"access_url": "/apps/my-kuma/"}})
	code, out = do(t, h, "POST", "/api/v1/docker/catalog/uptime-kuma/install", admin,
		`{"name":"my-kuma"}`)
	if code != http.StatusOK || out["existing"] != true ||
		out["access_url"] != "http://203.0.113.10:23459/" {
		t.Fatalf("re-click repair: %d %v", code, out)
	}
	job := waitRC8Job(t, h, "/api/v1/docker/install-jobs/"+out["job_id"].(string), admin)
	if job["access_url"] != "http://203.0.113.10:23459/" ||
		job["health"] != "ok" || job["access_ready"] != true {
		t.Fatalf("re-click job: %v", job)
	}
	if calls := rc19.ufwCalls(); len(calls) != 2 {
		t.Fatalf("ufw calls for ghost+kuma: %v", calls)
	}
}

func TestRC19NewN8nInstallPublicURLAndUfw(t *testing.T) {
	h, a, root := rc6App(t)
	stubDockerStacks(t, root)
	stub := &rc8Stub{}
	stub.install(t)
	rc19 := &rc19Stub{probeOK: true}
	rc19.install(t)
	customer := a.sessions.create("usr_customer")

	code, out := do(t, h, "POST", "/api/v1/docker/catalog/n8n/install", customer,
		`{"name":"my-n8n"}`)
	if code != http.StatusCreated {
		t.Fatalf("install: %d %v", code, out)
	}
	access := out["access"].(map[string]any)
	port := int(access["port"].(float64))
	wantURL := fmt.Sprintf("http://203.0.113.10:%d/", port)
	if access["access_url"] != wantURL || access["proxy_url"] != "/apps/my-n8n/" ||
		access["health"] != "starting" || access["access_ready"] != false ||
		!strings.Contains(access["login_hint"].(string), "immediately") {
		t.Fatalf("install access: %v", access)
	}
	compose, _ := os.ReadFile(filepath.Join(root, "stacks/my-n8n/docker-compose.yml"))
	if strings.Contains(string(compose), "127.0.0.1:") ||
		!strings.Contains(string(compose), fmt.Sprintf(`WEBHOOK_URL: "%s"`, wantURL)) {
		t.Fatalf("n8n compose wrong:\n%s", compose)
	}
	job := waitRC8Job(t, h, "/api/v1/docker/install-jobs/"+out["job_id"].(string), customer)
	if job["status"] != "done" || job["access_url"] != wantURL ||
		job["health"] != "ok" || job["access_ready"] != true {
		t.Fatalf("install job: %v", job)
	}
	if calls := rc19.ufwCalls(); len(calls) != 1 || calls[0] != port {
		t.Fatalf("ufw calls: %v want [%d]", calls, port)
	}
	// Stack list shows the same public URL, ready.
	code, out = do(t, h, "GET", "/api/v1/docker/stacks", customer, "")
	info := out["data"].(map[string]any)["access"].(map[string]any)["my-n8n"].(map[string]any)
	if code != http.StatusOK || info["access_url"] != wantURL ||
		info["health"] != "ok" || info["access_ready"] != true {
		t.Fatalf("stack list access: %d %v", code, info)
	}
}

func TestRC19UfwFailureIsWarningNotFatal(t *testing.T) {
	h, a, root := rc6App(t)
	stubDockerStacks(t, root)
	stub := &rc8Stub{}
	stub.install(t)
	rc19 := &rc19Stub{probeOK: true, ufwErr: fmt.Errorf("ufw: command not found")}
	rc19.install(t)
	admin := a.sessions.create("usr_admin")

	writeStackCompose(t, root, "my-kuma", `services:
  app:
    image: louislam/uptime-kuma:1
    restart: unless-stopped
    ports:
      - "127.0.0.1:23460:3001"
    volumes:
      - kuma-data:/app/data
volumes:
  kuma-data:
`)
	a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "my-kuma", "catalog_id": "uptime-kuma",
			"port": int64(23460), "status": "running", "source": "catalog"}})
	code, out := do(t, h, "GET", "/api/v1/docker/stacks", admin, "")
	access := out["data"].(map[string]any)["access"].(map[string]any)["my-kuma"].(map[string]any)
	if code != http.StatusOK || access["access_url"] != "http://203.0.113.10:23460/" ||
		access["access_ready"] != true ||
		!strings.Contains(fmt.Sprint(access["ufw_error"]), "could not open port 23460/tcp") {
		t.Fatalf("ufw failure must warn, not fail repair: %d %v", code, access)
	}

	// Same for a fresh install: job still completes, log warns.
	code, out = do(t, h, "POST", "/api/v1/docker/catalog/nginx/install", admin,
		`{"name":"my-nginx"}`)
	if code != http.StatusCreated {
		t.Fatalf("install: %d %v", code, out)
	}
	job := waitRC8Job(t, h, "/api/v1/docker/install-jobs/"+out["job_id"].(string), admin)
	if job["status"] != "done" || job["access_ready"] != true ||
		!strings.Contains(fmt.Sprint(job["log"]), "WARNING: could not open port") {
		t.Fatalf("install with ufw failure: %v", job)
	}
}

func TestRC19RepairSkipsTCPDeletedDemoAndStopped(t *testing.T) {
	h, a, root := rc6App(t)
	stubDockerStacks(t, root)
	stub := &rc8Stub{}
	stub.install(t)
	rc19 := &rc19Stub{probeOK: true}
	rc19.install(t)
	admin := a.sessions.create("usr_admin")

	// TCP stack: never migrated, stays localhost-only.
	redisPath := writeStackCompose(t, root, "my-redis", `services:
  app:
    image: redis:7-alpine
    restart: unless-stopped
    ports:
      - "127.0.0.1:23461:6379"
    volumes:
      - redis-data:/data
volumes:
  redis-data:
`)
	a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "my-redis", "catalog_id": "redis",
			"port": int64(23461), "status": "running", "source": "catalog"}})
	code, out := do(t, h, "GET", "/api/v1/docker/stacks", admin, "")
	access := out["data"].(map[string]any)["access"].(map[string]any)["my-redis"].(map[string]any)
	redisYAML, _ := os.ReadFile(redisPath)
	if code != http.StatusOK || access["access_url"] != "" ||
		access["access_type"] != "tcp" || access["public_bind"] != false ||
		!strings.Contains(string(redisYAML), "127.0.0.1:23461:6379") {
		t.Fatalf("redis must stay localhost-only: %v\n%s", access, redisYAML)
	}
	if calls := rc19.ufwCalls(); len(calls) != 0 {
		t.Fatalf("ufw must not open TCP app ports: %v", calls)
	}

	// Deleted stack: stale record must not resurrect anything.
	n8nPath := writeStackCompose(t, root, "gone-n8n", `services:
  app:
    image: n8nio/n8n:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:23462:5678"
    volumes:
      - n8n-data:/home/node/.n8n
volumes:
  n8n-data:
`)
	gone := a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "gone-n8n", "catalog_id": "n8n",
			"port": int64(23462), "status": "running", "source": "catalog"}})
	a.store.DeleteResource("docker_stacks", gone.ID)
	_ = a.repairCatalogStackAccess(context.Background(), gone)
	after, _ := os.ReadFile(n8nPath)
	if !strings.Contains(string(after), "127.0.0.1:23462:5678") {
		t.Fatalf("deleted stack was modified:\n%s", after)
	}
	if _, ok := a.store.Resource("docker_stacks", gone.ID); ok {
		t.Fatal("deleted stack record resurrected")
	}

	// Demo mode (prov nil): repair is a no-op, proxy reported honestly.
	demoRec := a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "gone-n8n", "catalog_id": "n8n",
			"port": int64(23462), "status": "running", "source": "catalog"}})
	savedProv := a.prov
	a.prov = nil
	_ = a.repairCatalogStackAccess(context.Background(), demoRec)
	a.prov = savedProv
	after, _ = os.ReadFile(n8nPath)
	if !strings.Contains(string(after), "127.0.0.1:23462:5678") {
		t.Fatalf("demo mode modified compose:\n%s", after)
	}
	a.store.DeleteResource("docker_stacks", demoRec.ID)

	// Stopped stack: compose migrated but NOT started again.
	oldOut := rc8RunOutput
	rc8RunOutput = func(ctx context.Context, stdin string, name string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "ps -q") {
			return "", nil // no running containers
		}
		return oldOut(ctx, stdin, name, args...)
	}
	defer func() { rc8RunOutput = oldOut }()
	kumaPath := writeStackCompose(t, root, "stopped-kuma", `services:
  app:
    image: louislam/uptime-kuma:1
    restart: unless-stopped
    ports:
      - "127.0.0.1:23463:3001"
    volumes:
      - kuma-data:/app/data
volumes:
  kuma-data:
`)
	a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "stopped-kuma", "catalog_id": "uptime-kuma",
			"port": int64(23463), "status": "running", "source": "catalog"}})
	upsBefore := strings.Count(stub.streamedText(), "up -d")
	code, out = do(t, h, "GET", "/api/v1/docker/stacks/stopped-kuma/access", admin, "")
	access = out["access"].(map[string]any)
	kumaYAML, _ := os.ReadFile(kumaPath)
	if code != http.StatusOK || access["access_url"] != "http://203.0.113.10:23463/" ||
		access["health"] != "stopped" || access["access_ready"] != false ||
		!strings.Contains(string(kumaYAML), `"23463:3001"`) {
		t.Fatalf("stopped stack migration: %d %v\n%s", code, access, kumaYAML)
	}
	if got := strings.Count(stub.streamedText(), "up -d"); got != upsBefore {
		t.Fatalf("stopped stack was started by repair (up %d -> %d)", upsBefore, got)
	}
}

func TestRC19HealthStartingFlipsWhenAppAnswers(t *testing.T) {
	h, a, root := rc6App(t)
	stubDockerStacks(t, root)
	stub := &rc8Stub{}
	stub.install(t)
	rc19 := &rc19Stub{probeOK: false}
	rc19.install(t)
	admin := a.sessions.create("usr_admin")

	writeStackCompose(t, root, "my-kuma", `services:
  app:
    image: louislam/uptime-kuma:1
    restart: unless-stopped
    ports:
      - "23464:3001"
    volumes:
      - kuma-data:/app/data
volumes:
  kuma-data:
`)
	a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "my-kuma", "catalog_id": "uptime-kuma",
			"port": int64(23464), "status": "running", "source": "catalog",
			"health": "starting", "access_ready": false,
			"ufw_allowed_port": int64(23464)}})
	code, out := do(t, h, "GET", "/api/v1/docker/stacks/my-kuma/access", admin, "")
	access := out["access"].(map[string]any)
	if code != http.StatusOK || access["health"] != "starting" ||
		access["access_ready"] != false {
		t.Fatalf("starting health expected: %v", access)
	}
	rc19.probeOK = true
	code, out = do(t, h, "GET", "/api/v1/docker/stacks/my-kuma/access", admin, "")
	access = out["access"].(map[string]any)
	if code != http.StatusOK || access["health"] != "ok" ||
		access["access_ready"] != true {
		t.Fatalf("health must flip to ok/ready: %v", access)
	}
}

func TestRC19CatalogNotesAndHints(t *testing.T) {
	h, a, _ := rc6App(t)
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "GET", "/api/v1/docker/catalog", admin, "")
	if code != http.StatusOK {
		t.Fatalf("catalog: %d", code)
	}
	byID := map[string]map[string]any{}
	for _, item := range out["data"].([]any) {
		m := item.(map[string]any)
		byID[m["id"].(string)] = m
	}
	for _, id := range []string{"wordpress", "nginx", "nextcloud", "ghost", "matomo",
		"phpmyadmin", "uptime-kuma", "n8n", "vaultwarden"} {
		note := byID[id]["access_note"].(string)
		for _, want := range []string{"http://<panel-hostname-or-IP>:<port>/", "public port",
			"https://<panel-hostname-or-IP>:<port>/", "Paste your own username/password"} {
			if !strings.Contains(note, want) {
				t.Fatalf("%s access_note missing %q: %s", id, want, note)
			}
		}
		if strings.Contains(note, "opens publicly at /apps/") {
			t.Fatalf("%s access_note still promises sub-path access: %s", id, note)
		}
	}
	for _, id := range []string{"mysql", "postgresql", "redis"} {
		if !strings.Contains(byID[id]["access_note"].(string), "Localhost-only") {
			t.Fatalf("%s access_note: %v", id, byID[id]["access_note"])
		}
	}
	if hint := byID["wordpress"]["login_hint"].(string); strings.Contains(hint, "/apps/") ||
		!strings.Contains(hint, "Site URL") || !strings.Contains(hint, "immediately") {
		t.Fatalf("wordpress hint: %s", hint)
	}
	if hint := byID["n8n"]["login_hint"].(string); !strings.Contains(hint, "access URL") ||
		!strings.Contains(hint, "immediately") {
		t.Fatalf("n8n hint: %s", hint)
	}
	if hint := byID["vaultwarden"]["login_hint"].(string); !strings.Contains(hint, "HTTPS") {
		t.Fatalf("vaultwarden hint: %s", hint)
	}
}

func TestRC19RewriteComposeUnit(t *testing.T) {
	publicURL := "http://203.0.113.10:23465/"

	// List-style environment stays list-style; stale values updated.
	listYAML := `services:
  app:
    image: ghost:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:23465:2368"
    environment:
      - NODE_ENV=production
      - url=http://localhost:2368
    volumes:
      - ghost-content:/var/lib/ghost/content
volumes:
  ghost-content:
`
	out, changed := rewriteComposePublicAccess(listYAML, "ghost", publicURL, 23465)
	if !changed || !strings.Contains(out, `"23465:2368"`) ||
		!strings.Contains(out, "- url=http://203.0.113.10:23465") ||
		!strings.Contains(out, "- NODE_ENV=production") ||
		strings.Contains(out, `url: "`) {
		t.Fatalf("list-style rewrite wrong:\n%s", out)
	}
	if err := validateComposeYAML(out); err != nil {
		t.Fatalf("rewritten compose invalid: %v", err)
	}
	// Idempotent.
	out2, changed2 := rewriteComposePublicAccess(out, "ghost", publicURL, 23465)
	if changed2 || out2 != out {
		t.Fatalf("rewrite not idempotent:\n%s", out2)
	}

	// No environment block: one is created after ports (n8n).
	noEnv := `services:
  app:
    image: n8nio/n8n:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:23465:5678"
    volumes:
      - n8n-data:/home/node/.n8n
volumes:
  n8n-data:
`
	out, changed = rewriteComposePublicAccess(noEnv, "n8n", publicURL, 23465)
	if !changed || !strings.Contains(out, `WEBHOOK_URL: "http://203.0.113.10:23465/"`) ||
		!strings.Contains(out, "n8n-data:/home/node/.n8n") {
		t.Fatalf("no-env rewrite wrong:\n%s", out)
	}
	if err := validateComposeYAML(out); err != nil {
		t.Fatalf("rewritten compose invalid: %v\n%s", err, out)
	}

	// Specific-address bind is not claimed public.
	lanYAML := strings.Replace(noEnv, "127.0.0.1:23465", "192.168.1.50:23465", 1)
	out, _ = rewriteComposePublicAccess(lanYAML, "n8n", publicURL, 23465)
	if composeBindIsPublic(out, 23465) {
		t.Fatalf("LAN bind must not count as public:\n%s", out)
	}
}
