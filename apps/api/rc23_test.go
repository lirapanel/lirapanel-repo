// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc23 backend tests: Docker HTTPS + pasted credentials (exactly the
// pasted pair, no system password), hostname access URLs, Fail2ban
// unban parsing, ClamAV status honesty, install-command builder.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRC23ParseDockerAccessChoice(t *testing.T) {
	// Blank = generated, HTTP default.
	c, err := parseDockerAccessChoice(map[string]any{}, "uptime-kuma")
	if err != nil || c.Pasted || c.Scheme != "http" || c.BasicAuth {
		t.Fatalf("blank choice: %+v %v", c, err)
	}
	// Pasted + HTTPS for a wizard app = basic-auth gate.
	c, err = parseDockerAccessChoice(map[string]any{
		"scheme": "https", "username": "paneluser", "password": "MyPasted!Pass1",
	}, "uptime-kuma")
	if err != nil || !c.Pasted || !c.BasicAuth || c.Kind != "basic_auth" ||
		c.Username != "paneluser" || c.Password != "MyPasted!Pass1" || !c.needsDedicatedProxy() {
		t.Fatalf("pasted https kuma: %+v %v", c, err)
	}
	// Pasted for env-admin apps = app admin, no basic-auth gate.
	c, err = parseDockerAccessChoice(map[string]any{
		"scheme": "https", "username": "boss", "password": "MyPasted!Pass1",
	}, "nextcloud")
	if err != nil || c.BasicAuth || c.Kind != "app_admin" {
		t.Fatalf("pasted nextcloud: %+v %v", c, err)
	}
	// Half-pasted, short password, bad scheme, HTTPS on TCP app: errors.
	for _, body := range []map[string]any{
		{"username": "only-user"},
		{"password": "only-password-1"},
		{"username": "u", "password": "short"},
		{"scheme": "ftp"},
		{"scheme": "https"},
	} {
		id := "uptime-kuma"
		if body["scheme"] == "https" && len(body) == 1 {
			id = "mysql"
		}
		if _, err := parseDockerAccessChoice(body, id); err == nil {
			t.Fatalf("choice %v for %s must fail", body, id)
		}
	}
	// Nested basic_auth shape (older frontend) still parses.
	c, err = parseDockerAccessChoice(map[string]any{
		"basic_auth": map[string]any{"username": "nested", "password": "Nested!Pass12"},
	}, "n8n")
	if err != nil || !c.Pasted || c.Username != "nested" {
		t.Fatalf("nested choice: %+v %v", c, err)
	}
}

func TestRC23InstallCommandBuilder(t *testing.T) {
	def := buildInstallCommand(nil)
	for _, want := range []string{"curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s --", "--with-fail2ban",
		"--with-clamav", "--with-email", "--with-dns", "--without-docker",
		"--without-php84", "--without-webmail"} {
		if !strings.Contains(def, want) {
			t.Fatalf("default command missing %s: %s", want, def)
		}
	}
	custom := buildInstallCommand(map[string]bool{
		"docker": true, "node": true, "redis": true, "rclone": true,
		"webmail": true, "php84": true, "php83": true, "clamav": false,
		"fail2ban": true, "dns": true,
	})
	for _, want := range []string{"--with-docker", "--with-node", "--with-redis",
		"--with-rclone", "--with-webmail", "--with-php84", "--with-php83",
		"--with-dns", "--with-fail2ban", "--without-clamav"} {
		if !strings.Contains(custom, want) {
			t.Fatalf("custom command missing %s: %s", want, custom)
		}
	}
	// Every catalog feature maps to exactly one flag.
	if n := strings.Count(custom, "--with-") + strings.Count(custom, "--without-"); n != len(installFeatures) {
		t.Fatalf("flags %d != features %d: %s", n, len(installFeatures), custom)
	}
}

func TestRC23ParseBannedIPs(t *testing.T) {
	out := "Status for the jail: sshd\n|- Filter\n|  `- Currently failed:\t2\n" +
		"`- Actions\n   |- Currently banned:\t2\n   |- Banned IP list:\t203.0.113.9 198.51.100.4\n"
	ips := parseBannedIPs(out)
	if len(ips) != 2 || ips[0] != "203.0.113.9" || ips[1] != "198.51.100.4" {
		t.Fatalf("banned ips: %v", ips)
	}
	if got := parseBannedIPs("Banned IP list:\t\n"); len(got) != 0 {
		t.Fatalf("empty banned list: %v", got)
	}
}

// End-to-end (stubbed docker/openssl): Uptime Kuma + HTTPS + pasted
// credentials on a panel hostname. The access card must show the
// https hostname URL and exactly the pasted pair; the app binds
// localhost behind a dedicated TLS proxy port with basic auth.
func TestRC23UptimeKumaHTTPSPastedCredentials(t *testing.T) {
	h, a, root := rc6App(t)
	stubDockerStacks(t, root)
	stub := &rc8Stub{}
	stub.install(t)
	ufw := &rc19Stub{probeOK: true}
	ufw.install(t)
	t.Setenv("LIRA_SKIP_APP_CERTBOT", "1") // self-signed path, labelled
	t.Setenv("LIRA_APP_CERT_DIR", filepath.Join(root, "app-certs"))
	a.store.SetSetting("panel_hostname", "panel.example.com")
	admin := a.sessions.create("usr_admin")

	code, out := do(t, h, "POST", "/api/v1/docker/catalog/uptime-kuma/install", admin,
		`{"name":"my-kuma","scheme":"https","username":"paneluser","password":"MyPasted!Pass1"}`)
	if code != http.StatusCreated {
		t.Fatalf("install: %d %v", code, out)
	}
	access := out["access"].(map[string]any)
	accessURL, _ := access["access_url"].(string)
	if !strings.HasPrefix(accessURL, "https://panel.example.com:") {
		t.Fatalf("access_url must be https hostname URL, got %q (%v)", accessURL, access)
	}
	if access["username"] != "paneluser" || access["password_once"] != "MyPasted!Pass1" ||
		access["credential_source"] != "pasted" || access["scheme"] != "https" {
		t.Fatalf("access card must show exactly the pasted pair: %v", access)
	}
	proxyPort := int(access["proxy_port"].(float64))
	appPort := int(access["port"].(float64))
	if proxyPort == 0 || proxyPort == appPort {
		t.Fatalf("proxy/app ports: %v", access)
	}
	job := waitRC8Job(t, h, "/api/v1/docker/install-jobs/"+out["job_id"].(string), admin)
	if job["status"] != "done" || job["access_url"] != accessURL || job["scheme"] != "https" {
		t.Fatalf("job: %v", job)
	}
	creds := job["credentials"].(map[string]any)
	if creds["username"] != "paneluser" || creds["password_once"] != "MyPasted!Pass1" {
		t.Fatalf("job credentials must be the pasted pair: %v", creds)
	}
	// Compose: app localhost-only (proxy cannot be bypassed).
	compose, err := os.ReadFile(filepath.Join(root, "stacks", "my-kuma", "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), "127.0.0.1:") {
		t.Fatalf("compose must bind localhost behind proxy:\n%s", compose)
	}
	// Dedicated vhost: TLS listen on proxy port, basic auth, root proxy.
	vhost, err := os.ReadFile(filepath.Join(root, "sites-available", "lirapanel-app-my-kuma.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ssl;", "auth_basic", "proxy_pass http://127.0.0.1:",
		"server_name panel.example.com", "X-Forwarded-Proto https"} {
		if !strings.Contains(string(vhost), want) {
			t.Fatalf("vhost missing %q:\n%s", want, vhost)
		}
	}
	// htpasswd holds the pasted username (hash only).
	authDir := filepath.Join(filepath.Dir(a.prov.cfg.NginxAvailable), "lirapanel-apps-auth")
	ht, err := os.ReadFile(filepath.Join(authDir, "my-kuma.htpasswd"))
	if err != nil || !strings.HasPrefix(string(ht), "paneluser:$apr1$") {
		t.Fatalf("htpasswd: %v %q", err, ht)
	}
	// UFW opened the proxy port, not the app port.
	foundProxy := false
	for _, p := range ufw.ufwCalls() {
		if p == proxyPort {
			foundProxy = true
		}
		if p == appPort {
			t.Fatalf("app port %d must not be opened in UFW", appPort)
		}
	}
	if !foundProxy {
		t.Fatalf("proxy port %d not opened in UFW: %v", proxyPort, ufw.ufwCalls())
	}
	// Stack access info keeps the https hostname URL (no rc19 repair
	// back to public HTTP).
	code, out = do(t, h, "GET", "/api/v1/docker/stacks/my-kuma/access", admin, "")
	if code != http.StatusOK {
		t.Fatalf("access get: %d %v", code, out)
	}
	info := out["access"].(map[string]any)
	if info["access_url"] != accessURL || info["scheme"] != "https" ||
		info["cert_type"] != "self-signed" {
		t.Fatalf("access info: %v", info)
	}
	if note, _ := info["access_note"].(string); !strings.Contains(note, "self-signed") {
		t.Fatalf("self-signed must be labelled: %q", note)
	}
}

// HTTP + blank credentials keeps the old behaviour, but the URL uses
// the panel hostname when set (IP only as fallback).
func TestRC23HTTPHostnameURLGeneratedCredentials(t *testing.T) {
	h, a, root := rc6App(t)
	stubDockerStacks(t, root)
	stub := &rc8Stub{}
	stub.install(t)
	ufw := &rc19Stub{probeOK: true}
	ufw.install(t)
	a.store.SetSetting("panel_hostname", "panel.example.com")
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "POST", "/api/v1/docker/catalog/uptime-kuma/install", admin,
		`{"name":"http-kuma","scheme":"http"}`)
	if code != http.StatusCreated {
		t.Fatalf("install: %d %v", code, out)
	}
	access := out["access"].(map[string]any)
	if url, _ := access["access_url"].(string); !strings.HasPrefix(url, "http://panel.example.com:") {
		t.Fatalf("http access_url must use hostname: %v", access)
	}
	if access["credential_source"] != "generated" || access["password_once"] == "" {
		t.Fatalf("blank credentials must generate: %v", access)
	}
	job := waitRC8Job(t, h, "/api/v1/docker/install-jobs/"+out["job_id"].(string), admin)
	if job["status"] != "done" {
		t.Fatalf("job: %v", job)
	}
}

// Pasted credentials for an env-admin app land in the compose env
// exactly (Nextcloud admin), with HTTPS env following the scheme.
func TestRC23NextcloudPastedAdminEnv(t *testing.T) {
	for _, app := range dockerCatalog() {
		if app.ID != "nextcloud" {
			continue
		}
		yaml := app.compose("nc", 23456, "boss", "MyPasted!Pass1", "DbPass!x",
			"https://panel.example.com:34567/")
		for _, want := range []string{`NEXTCLOUD_ADMIN_USER: "boss"`,
			`NEXTCLOUD_ADMIN_PASSWORD: "MyPasted!Pass1"`,
			`OVERWRITEPROTOCOL: "https"`,
			`OVERWRITECLIURL: "https://panel.example.com:34567"`} {
			if !strings.Contains(yaml, want) {
				t.Fatalf("nextcloud env missing %s:\n%s", want, yaml)
			}
		}
	}
	// n8n HTTPS env.
	env := catalogPublicEnv("n8n", "https://panel.example.com:34567/")
	if env["N8N_PROTOCOL"] != "https" || env["N8N_SECURE_COOKIE"] != "true" ||
		env["N8N_HOST"] != "panel.example.com" {
		t.Fatalf("n8n https env: %v", env)
	}
	// Redis pasted username = ACL user in command.
	for _, app := range dockerCatalog() {
		if app.ID != "redis" {
			continue
		}
		yaml := app.compose("r", 23456, "paneluser", "MyPasted!Pass1", "", "")
		if !strings.Contains(yaml, `"--user", "paneluser"`) ||
			!strings.Contains(yaml, `">MyPasted!Pass1"`) {
			t.Fatalf("redis ACL user missing:\n%s", yaml)
		}
	}
}

func TestRC23ClamAVAndInstallCommandEndpoints(t *testing.T) {
	h, a, root := rc6App(t)
	admin := a.sessions.create("usr_admin")
	// ClamAV status is honest whether or not clamscan exists here.
	t.Setenv("LIRA_CLAMSCAN_BIN", filepath.Join(root, "no-clamscan"))
	code, out := do(t, h, "GET", "/api/v1/security/clamav", admin, "")
	if code != http.StatusOK {
		t.Fatalf("clamav status: %d %v", code, out)
	}
	data := out["data"].(map[string]any)
	if data["installed"] != false || !strings.Contains(data["note"].(string), "--with-clamav") {
		t.Fatalf("clamav honest not-installed: %v", data)
	}
	// Scan without ClamAV: honest 501, nothing faked.
	code, _ = do(t, h, "POST", "/api/v1/security/clamav/scan", admin, `{"target":"websites"}`)
	if code != http.StatusNotImplemented {
		t.Fatalf("clamav scan missing: %d", code)
	}
	// Install-command endpoint: defaults + selection + unknown feature.
	code, out = do(t, h, "GET", "/api/v1/platform/install-command", admin, "")
	if code != http.StatusOK {
		t.Fatalf("install-command: %d %v", code, out)
	}
	cmd := out["data"].(map[string]any)["command"].(string)
	if !strings.Contains(cmd, "--with-fail2ban") || !strings.Contains(cmd, "--with-clamav") {
		t.Fatalf("default command: %s", cmd)
	}
	code, out = do(t, h, "POST", "/api/v1/platform/install-command", admin,
		`{"features":{"docker":true,"clamav":false}}`)
	if code != http.StatusOK {
		t.Fatalf("install-command post: %d %v", code, out)
	}
	cmd = out["data"].(map[string]any)["command"].(string)
	if !strings.Contains(cmd, "--with-docker") || !strings.Contains(cmd, "--without-clamav") {
		t.Fatalf("selected command: %s", cmd)
	}
	code, _ = do(t, h, "POST", "/api/v1/platform/install-command", admin,
		`{"features":{"nope":true}}`)
	if code != http.StatusBadRequest {
		t.Fatalf("unknown feature must 400: %d", code)
	}
	// Fail2ban unban validation.
	code, _ = do(t, h, "POST", "/api/v1/security/fail2ban/unban", admin,
		`{"jail":"sshd; rm -rf /","ip":"203.0.113.9"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("bad jail must 400: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/security/fail2ban/unban", admin,
		`{"jail":"sshd","ip":"not-an-ip"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("bad ip must 400: %d", code)
	}
}
