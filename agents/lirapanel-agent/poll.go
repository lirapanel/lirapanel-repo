// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.6.0: remote job polling + agent CSR generation.
//
//	LIRA_PANEL_URL=https://panel.example.com \
//	LIRA_AGENT_TOKEN=<enrollment token> \
//	LIRA_JOB_SECRET=<job secret shown once in the panel> \
//	  lirapanel-agent poll [--once|--loop]
//
// The panel signs each job with HMAC-SHA256 keyed by the per-server job
// secret. The agent verifies the signature, the 10-minute expiry and a
// persistent seen-nonce cache before running anything, and only ever
// runs allowlisted typed commands (commands.go) — never a shell.
// Use HTTPS in production: plain HTTP exposes the enrollment token.
//
//	lirapanel-agent csr [--force]
//
// generates agent.key (ECDSA P-256, 0600) + agent.csr under
// LIRA_AGENT_DIR for the panel CA to sign (POST /servers/{id}/certificate).
// mTLS transport enforcement is not active yet in v0.6.0 — see
// docs/MTLS-REMOTE-AGENTS.md in the panel repository.

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// remoteJob is the signed job payload returned by POST /agent/jobs/poll.
type remoteJob struct {
	ID        string            `json:"id"`
	ServerID  string            `json:"server_id"`
	Command   string            `json:"command"`
	Args      map[string]string `json:"args"`
	Status    string            `json:"status"`
	Nonce     string            `json:"nonce"`
	ExpiresAt string            `json:"expires_at"`
	Signature string            `json:"signature"`
}

// pollCommands is the only set of commands a polled job may run, even
// though the local registry knows more (e.g. website.provision).
var pollCommands = map[string]bool{
	"website.create":  true,
	"metrics.collect": true,
	"service.status":  true,
}

// canonicalJobPayload must byte-match the panel
// (apps/api/provision_v6_remote.go):
//
//	lirapanel-job-v1\n<job id>\n<command>\n<args JSON, sorted keys>\n<nonce>\n<expires_at RFC3339 UTC>
func canonicalJobPayload(job remoteJob) []byte {
	args := job.Args
	if args == nil {
		args = map[string]string{}
	}
	argsJSON, _ := json.Marshal(args) // encoding/json sorts map keys
	return []byte(strings.Join([]string{
		"lirapanel-job-v1", job.ID, job.Command, string(argsJSON),
		job.Nonce, job.ExpiresAt,
	}, "\n"))
}

func verifyJobSignature(secret string, job remoteJob) bool {
	if secret == "" || job.Signature == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(canonicalJobPayload(job))
	want, err := hex.DecodeString(job.Signature)
	if err != nil {
		return false
	}
	return hmac.Equal(mac.Sum(nil), want)
}

// --- seen-nonce replay cache --------------------------------------------------

func agentDir() string {
	if v := getenv("LIRA_AGENT_DIR"); v != "" {
		return v
	}
	return "/var/lib/lirapanel-agent"
}

func nonceCachePath() string {
	if v := getenv("LIRA_NONCE_CACHE"); v != "" {
		return v
	}
	return filepath.Join(agentDir(), "seen-nonces.json")
}

// claimNonce records a nonce in the persistent cache and reports whether
// it was fresh. A nonce already present (and unexpired) is a replay and
// must be rejected. The nonce is claimed BEFORE execution so a crash or
// a duplicated delivery can never run the same job twice.
func claimNonce(nonce string, expiresAt, now time.Time) (bool, error) {
	path := nonceCachePath()
	seen := map[string]string{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &seen) // corrupt cache: start fresh, expiry still guards
	}
	for n, exp := range seen {
		if t, err := time.Parse(time.RFC3339, exp); err != nil || now.After(t) {
			delete(seen, n)
		}
	}
	if _, replay := seen[nonce]; replay {
		return false, nil
	}
	seen[nonce] = expiresAt.Format(time.RFC3339)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	data, _ := json.Marshal(seen)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return false, err
	}
	return true, nil
}

// processJob verifies a polled job (allowlist, expiry, HMAC, nonce
// replay) and only then executes it. Verification failures return an
// error and nothing runs.
func processJob(job remoteJob, secret string, now time.Time) (CommandResult, error) {
	if !pollCommands[job.Command] {
		return CommandResult{}, fmt.Errorf("command %q is not allowlisted for remote jobs", job.Command)
	}
	expiresAt, err := time.Parse(time.RFC3339, job.ExpiresAt)
	if err != nil {
		return CommandResult{}, fmt.Errorf("job has an invalid expires_at %q", job.ExpiresAt)
	}
	if now.After(expiresAt) {
		return CommandResult{}, fmt.Errorf("job %s expired at %s; refusing to run it", job.ID, job.ExpiresAt)
	}
	if !verifyJobSignature(secret, job) {
		return CommandResult{}, fmt.Errorf(
			"job %s signature verification failed (wrong LIRA_JOB_SECRET, or the job was tampered with)", job.ID)
	}
	fresh, err := claimNonce(job.Nonce, expiresAt, now)
	if err != nil {
		return CommandResult{}, fmt.Errorf("cannot record job nonce: %w", err)
	}
	if !fresh {
		return CommandResult{}, fmt.Errorf("job %s nonce was already seen; replay rejected", job.ID)
	}
	return Execute(job.Command, job.Args), nil
}

// --- website.create (agent side) ----------------------------------------------

// createWebsite provisions a site locally: document root under
// LIRA_WEB_ROOT (default /var/www), an Nginx vhost under
// LIRA_NGINX_SITES_AVAILABLE (default /etc/nginx/sites-available),
// enabled by symlink into LIRA_NGINX_SITES_ENABLED (default
// /etc/nginx/sites-enabled), then `nginx -t` and a reload
// (`systemctl reload-or-restart nginx` when LIRA_SYSTEMCTL_BIN is set, else
// `nginx -s reload`; LIRA_AGENT_NO_RELOAD=1 skips the reload, e.g. in
// tests). No shell is ever used.
//
// When LIRA_PHP_POOL_DIR is set (e.g. /etc/php/8.3/fpm/pool.d) a
// per-site PHP-FPM pool named after the domain is written there and
// the vhost uses its socket /run/php/lirapanel-<domain>.sock
// (LIRA_PHP_SOCK_DIR overrides the socket directory; pool user/group
// default www-data, LIRA_PHP_POOL_USER / LIRA_PHP_POOL_GROUP override).
// Set LIRA_PHP_FPM_SERVICE (e.g. php8.3-fpm) + LIRA_SYSTEMCTL_BIN to
// also reload PHP-FPM so the new pool is picked up. Without a pool dir
// the vhost uses LIRA_PHP_FPM_SOCK (default /run/php/php-fpm.sock).
//
// Rollback: if `nginx -t` fails, the symlink, vhost and pool file are
// removed again and the job reports failed, so a broken vhost can
// never take the running Nginx down on its next reload. Re-running
// for the same domain is idempotent (files rewritten, symlink kept).
func createWebsite(domain string) CommandResult {
	fail := func(status, msg string) CommandResult {
		return CommandResult{Command: "website.create", Status: status, Message: msg}
	}
	if !domainPattern.MatchString(domain) || len(domain) > 253 {
		return fail("rejected", "domain argument failed validation")
	}
	webRoot := envOrAgent("LIRA_WEB_ROOT", "/var/www")
	sitesAvailable := envOrAgent("LIRA_NGINX_SITES_AVAILABLE", "/etc/nginx/sites-available")
	sitesEnabled := envOrAgent("LIRA_NGINX_SITES_ENABLED", "/etc/nginx/sites-enabled")
	docroot := filepath.Join(webRoot, domain, "public_html")
	// The domain regex already forbids traversal; verify containment
	// anyway so a future regex change cannot open a path escape.
	if rel, err := filepath.Rel(webRoot, docroot); err != nil ||
		rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fail("rejected", "document root would escape LIRA_WEB_ROOT")
	}
	if err := os.MkdirAll(docroot, 0o755); err != nil {
		return fail("failed", "cannot create document root: "+err.Error())
	}
	indexPath := filepath.Join(docroot, "index.html")
	if _, err := os.Stat(indexPath); os.IsNotExist(err) {
		placeholder := "<!doctype html>\n<html><head><meta charset=\"utf-8\">" +
			"<title>" + domain + "</title></head><body>" +
			"<h1>" + domain + "</h1><p>Site created by the " + appName() +
			" agent. Replace this file with your website.</p></body></html>\n"
		if err := os.WriteFile(indexPath, []byte(placeholder), 0o644); err != nil {
			return fail("failed", "cannot write placeholder index.html: "+err.Error())
		}
	}

	// Per-site PHP-FPM pool (optional, LIRA_PHP_POOL_DIR).
	poolDir := getenv("LIRA_PHP_POOL_DIR")
	poolPath := ""
	phpSock := envOrAgent("LIRA_PHP_FPM_SOCK", "/run/php/php-fpm.sock")
	if poolDir != "" {
		phpSock = filepath.Join(envOrAgent("LIRA_PHP_SOCK_DIR", "/run/php"),
			"lirapanel-"+domain+".sock")
		poolUser := envOrAgent("LIRA_PHP_POOL_USER", envOrAgent("LIRA_WEB_USER", "www-data"))
		poolGroup := envOrAgent("LIRA_PHP_POOL_GROUP", envOrAgent("LIRA_WEB_GROUP", "www-data"))
		pool := "; Managed by " + appName() + " agent (website.create). Manual edits may be overwritten.\n" +
			"[" + domain + "]\n" +
			"user = " + poolUser + "\n" +
			"group = " + poolGroup + "\n" +
			"listen = " + phpSock + "\n" +
			"listen.owner = " + poolUser + "\n" +
			"listen.group = " + poolGroup + "\n" +
			"listen.mode = 0660\n" +
			"pm = dynamic\n" +
			"pm.max_children = 5\n" +
			"pm.start_servers = 2\n" +
			"pm.min_spare_servers = 1\n" +
			"pm.max_spare_servers = 3\n" +
			"php_admin_value[open_basedir] = " + filepath.Join(webRoot, domain) + ":/tmp\n"
		if err := os.MkdirAll(poolDir, 0o755); err != nil {
			return fail("failed", "cannot create PHP-FPM pool directory: "+err.Error())
		}
		poolPath = filepath.Join(poolDir, domain+".conf")
		if err := writeFileAtomic(poolPath, []byte(pool), 0o644); err != nil {
			return fail("failed", "cannot write PHP-FPM pool: "+err.Error())
		}
	}

	vhost := "# Managed by " + appName() + " agent (website.create). Manual edits may be overwritten.\n" +
		"server {\n" +
		"    listen 80;\n" +
		"    listen [::]:80;\n" +
		"    server_name " + domain + ";\n" +
		"    root " + docroot + ";\n" +
		"    index index.php index.html;\n" +
		"    location / {\n" +
		"        try_files $uri $uri/ =404;\n" +
		"    }\n" +
		"    location ~ \\.php$ {\n" +
		"        include fastcgi_params;\n" +
		"        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;\n" +
		"        fastcgi_pass unix:" + phpSock + ";\n" +
		"    }\n" +
		"}\n"
	if err := os.MkdirAll(sitesAvailable, 0o755); err != nil {
		return fail("failed", "cannot create nginx sites directory: "+err.Error())
	}
	vhostPath := filepath.Join(sitesAvailable, domain)
	if err := writeFileAtomic(vhostPath, []byte(vhost), 0o644); err != nil {
		return fail("failed", "cannot write nginx vhost: "+err.Error())
	}

	// Enable: symlink sites-enabled/<domain> -> sites-available/<domain>.
	if err := os.MkdirAll(sitesEnabled, 0o755); err != nil {
		return fail("failed", "cannot create nginx sites-enabled directory: "+err.Error())
	}
	enabledPath := filepath.Join(sitesEnabled, domain)
	if target, err := os.Readlink(enabledPath); err != nil || target != vhostPath {
		// Missing, a stale symlink, or a regular file with our managed
		// name: replace it so re-runs converge (idempotent).
		_ = os.Remove(enabledPath)
		if err := os.Symlink(vhostPath, enabledPath); err != nil {
			return fail("failed", "cannot enable nginx site (symlink): "+err.Error())
		}
	}

	rollback := func() {
		_ = os.Remove(enabledPath)
		_ = os.Remove(vhostPath)
		if poolPath != "" {
			_ = os.Remove(poolPath)
		}
	}
	data := map[string]string{"domain": domain, "document_root": docroot,
		"vhost_path": vhostPath, "enabled_path": enabledPath, "php_sock": phpSock}
	if poolPath != "" {
		data["php_pool_path"] = poolPath
	}

	nginxBin := getenv("LIRA_NGINX_BIN")
	if nginxBin == "" {
		nginxBin, _ = exec.LookPath("nginx")
	}
	if nginxBin == "" {
		data["nginx_test"] = "skipped (nginx binary not found)"
		data["nginx_reload"] = "skipped (nginx binary not found)"
		return CommandResult{Command: "website.create", Status: "succeeded",
			Message: "Website " + domain + " created and enabled (symlink); " +
				"nginx binary not found, so the vhost was not tested or reloaded",
			Data: data}
	}
	if out, err := runAgentCmd(nginxBin, "-t"); err != nil {
		rollback()
		data["nginx_test"] = "failed"
		data["rolled_back"] = "true"
		return CommandResult{Command: "website.create", Status: "failed",
			Message: "nginx -t failed; symlink, vhost and PHP pool rolled back: " +
				strings.TrimSpace(out),
			Data: data}
	}
	data["nginx_test"] = "passed"

	// Reload PHP-FPM first (new pool), then Nginx. LIRA_AGENT_NO_RELOAD=1
	// skips both (tests / operator-managed reloads).
	if getenv("LIRA_AGENT_NO_RELOAD") == "1" {
		data["nginx_reload"] = "skipped (LIRA_AGENT_NO_RELOAD=1)"
		return CommandResult{Command: "website.create", Status: "succeeded",
			Message: "Website " + domain + " created, enabled, nginx -t passed; reload skipped (LIRA_AGENT_NO_RELOAD=1)",
			Data:    data}
	}
	systemctlBin := getenv("LIRA_SYSTEMCTL_BIN")
	if svc := getenv("LIRA_PHP_FPM_SERVICE"); svc != "" && poolPath != "" && systemctlBin != "" {
		if out, err := runAgentCmd(systemctlBin, "reload-or-restart", svc); err != nil {
			data["php_fpm_reload"] = "failed"
			return CommandResult{Command: "website.create", Status: "failed",
				Message: "site files are in place and nginx -t passed, but reloading PHP-FPM (" +
					svc + ") failed, so the new pool is not live yet: " + strings.TrimSpace(out),
				Data: data}
		}
		data["php_fpm_reload"] = "reloaded " + svc
	}
	var reloadOut string
	var reloadErr error
	if systemctlBin != "" {
		reloadOut, reloadErr = runAgentCmd(systemctlBin, "reload-or-restart", "nginx")
		data["nginx_reload"] = "systemctl reload-or-restart nginx"
	} else {
		reloadOut, reloadErr = runAgentCmd(nginxBin, "-s", "reload")
		data["nginx_reload"] = "nginx -s reload"
	}
	if reloadErr != nil {
		data["nginx_reload"] += " (failed)"
		return CommandResult{Command: "website.create", Status: "failed",
			Message: "site files are in place and nginx -t passed, but reloading nginx failed; " +
				"reload nginx manually to bring " + domain + " live: " + strings.TrimSpace(reloadOut),
			Data: data}
	}
	return CommandResult{Command: "website.create", Status: "succeeded",
		Message: "Website " + domain + " created, enabled, nginx -t passed and nginx reloaded",
		Data:    data}
}

// runAgentCmd runs one allowlisted binary with fixed arguments (never a
// shell) with a timeout, returning combined output.
func runAgentCmd(bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	return string(out), err
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func envOrAgent(key, def string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return def
}

// --- polling --------------------------------------------------------------------

type pollConfig struct {
	panelURL  string
	token     string
	jobSecret string
	client    *http.Client
}

func (c pollConfig) post(ctx context.Context, path string, body any) (int, []byte, error) {
	data, _ := json.Marshal(body)
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost,
		strings.TrimRight(c.panelURL, "/")+path, bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "lirapanel-agent/"+version)
	client := c.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("POST %s failed: %w", path, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, respBody, nil
}

// pollOnce polls for one job, executes it if present and posts the
// result. It reports whether a job was received. Verification failures
// are reported back to the panel as a failed result (nothing ran) so
// the job does not hang until expiry.
func pollOnce(ctx context.Context, cfg pollConfig) (bool, error) {
	code, body, err := cfg.post(ctx, "/api/v1/agent/jobs/poll", map[string]any{})
	if err != nil {
		return false, err
	}
	if code != http.StatusOK {
		return false, fmt.Errorf("panel answered HTTP %d for job poll (wrong token or panel URL?): %s",
			code, strings.TrimSpace(string(body)))
	}
	var envelope struct {
		Data *remoteJob `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return false, fmt.Errorf("cannot parse poll response: %w", err)
	}
	if envelope.Data == nil {
		return false, nil
	}
	job := *envelope.Data

	result, verr := processJob(job, cfg.jobSecret, time.Now().UTC())
	status, message := "succeeded", result.Message
	var resultPayload any = result
	if verr != nil {
		status, message = "failed", verr.Error()
		resultPayload = map[string]string{"command": job.Command, "status": "rejected",
			"message": verr.Error()}
	} else if result.Status != "succeeded" {
		status = "failed"
	}
	code, body, err = cfg.post(ctx, "/api/v1/agent/jobs/"+url.PathEscape(job.ID)+"/result",
		map[string]any{"nonce": job.Nonce, "status": status,
			"message": message, "result": resultPayload})
	if err != nil {
		return true, err
	}
	if code != http.StatusOK {
		return true, fmt.Errorf("panel answered HTTP %d for job result: %s",
			code, strings.TrimSpace(string(body)))
	}
	fmt.Printf("job %s %s: %s\n", job.ID, status, message)
	return true, nil
}

func runPoll(loop bool) {
	cfg := pollConfig{
		panelURL:  getenv("LIRA_PANEL_URL"),
		token:     getenv("LIRA_AGENT_TOKEN"),
		jobSecret: getenv("LIRA_JOB_SECRET"),
	}
	if cfg.panelURL == "" || cfg.token == "" || cfg.jobSecret == "" {
		fmt.Fprintln(os.Stderr, "poll requires LIRA_PANEL_URL, LIRA_AGENT_TOKEN and LIRA_JOB_SECRET "+
			"(the job secret is shown once in the panel: Servers -> job secret)")
		os.Exit(2)
	}
	if strings.HasPrefix(cfg.panelURL, "http://") {
		fmt.Fprintln(os.Stderr, "WARNING: LIRA_PANEL_URL is plain HTTP — the enrollment token travels "+
			"in clear text. Put the panel behind HTTPS.")
	}
	interval := 15 * time.Second
	if v := getenv("LIRA_POLL_INTERVAL_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 {
			interval = time.Duration(n) * time.Second
		}
	}
	for {
		hadJob, err := pollOnce(context.Background(), cfg)
		if err != nil {
			fmt.Fprintln(os.Stderr, "poll failed:", err)
			if !loop {
				os.Exit(1)
			}
		}
		if !loop {
			if !hadJob {
				fmt.Println("no queued job")
			}
			return
		}
		if !hadJob {
			time.Sleep(interval)
		}
	}
}

// --- CSR generation ---------------------------------------------------------------

// generateAgentCSR creates agent.key (ECDSA P-256, 0600) and agent.csr
// (CN=hostname) under dir. An existing key is never overwritten unless
// force is set — overwriting it would orphan any issued certificate.
func generateAgentCSR(dir, hostname string, force bool) (keyPath, csrPath string, err error) {
	if hostname == "" {
		return "", "", fmt.Errorf("hostname is empty; set LIRA_AGENT_HOSTNAME")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	keyPath = filepath.Join(dir, "agent.key")
	csrPath = filepath.Join(dir, "agent.csr")
	if _, err := os.Stat(keyPath); err == nil && !force {
		return "", "", fmt.Errorf("%s already exists; refusing to overwrite it (use csr --force only if you mean to re-key)", keyPath)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return "", "", err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return "", "", err
	}
	tmpl := &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: hostname, Organization: []string{appName()}},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}
	if domainPattern.MatchString(hostname) {
		tmpl.DNSNames = []string{hostname}
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, tmpl, key)
	if err != nil {
		return "", "", err
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	if err := os.WriteFile(csrPath, csrPEM, 0o644); err != nil {
		return "", "", err
	}
	return keyPath, csrPath, nil
}

func runCSR(args []string) {
	force := len(args) > 0 && args[0] == "--force"
	hostname := getenv("LIRA_AGENT_HOSTNAME")
	if hostname == "" {
		hostname, _ = os.Hostname()
	}
	keyPath, csrPath, err := generateAgentCSR(agentDir(), hostname, force)
	if err != nil {
		fmt.Fprintln(os.Stderr, "csr failed:", err)
		os.Exit(1)
	}
	fmt.Printf("private key: %s (0600, never leaves this server)\n", keyPath)
	fmt.Printf("CSR:         %s (CN=%s)\n", csrPath, hostname)
	fmt.Println("Next: send the CSR contents to the panel admin, who issues a client certificate with")
	fmt.Println("  POST /api/v1/servers/{id}/certificate  {\"csr_pem\": \"<contents of agent.csr>\"}")
	fmt.Println("Save the returned certificate_pem as agent.crt and ca_certificate_pem as ca.crt next to the key.")
}
