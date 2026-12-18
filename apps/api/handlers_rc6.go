// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc6 backend: panel domain + HTTPS, WordPress-on-create with access
// details, automatic mail domain + default DNS zone on website/domain
// create, one-click Docker catalog (owner-scoped), database tools
// (phpMyAdmin status/token, password, privileges, rename, import/
// export) and webmail URLs on mailboxes.
//
// Safety rules kept from earlier releases: typed operations only,
// external programs via exec arg arrays (never a shell string),
// identifiers validated before SQL, secrets returned once and never
// stored in state, owner isolation on every tenant resource.

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// --- shared helpers -----------------------------------------------------------

// captureWriter records a handler response so rc6 wrappers can enrich
// the JSON (access details, webmail_url, …) without duplicating the
// original handler logic.
type captureWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *captureWriter) Header() http.Header {
	if c.header == nil {
		c.header = http.Header{}
	}
	return c.header
}
func (c *captureWriter) WriteHeader(status int) { c.status = status }
func (c *captureWriter) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	return c.body.Write(b)
}

// runCaptured invokes next with a capture writer and returns the
// decoded JSON object (nil when the body is not a JSON object).
func runCaptured(next http.HandlerFunc, w http.ResponseWriter, r *http.Request) (*captureWriter, map[string]any) {
	cw := &captureWriter{}
	next(cw, r)
	if cw.status == 0 {
		cw.status = http.StatusOK
	}
	var out map[string]any
	_ = json.Unmarshal(cw.body.Bytes(), &out)
	return cw, out
}

func flushCaptured(w http.ResponseWriter, cw *captureWriter, out map[string]any) {
	for k, vs := range cw.Header() {
		w.Header()[k] = append([]string(nil), vs...)
	}
	if out == nil {
		w.WriteHeader(cw.status)
		_, _ = w.Write(cw.body.Bytes())
		return
	}
	writeJSON(w, cw.status, out)
}

// readJSONBody reads (bounded) and restores the request body so a
// wrapper can inspect create payloads before delegating.
func readJSONBody(r *http.Request) map[string]any {
	if r.Body == nil {
		return map[string]any{}
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return map[string]any{}
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	r.ContentLength = int64(len(data))
	out := map[string]any{}
	_ = json.Unmarshal(data, &out)
	return out
}

func bodyStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func bodyBool(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		switch v := m[k].(type) {
		case bool:
			if v {
				return true
			}
		case string:
			if v == "true" || v == "1" || strings.EqualFold(v, "wordpress") {
				return true
			}
		}
	}
	return false
}

// serverIPRC6 is the public IP used for DNS defaults and panel checks:
// explicit env/provisioner config first, then the local server record,
// then the detected primary interface address.
func (a *app) serverIPRC6() string {
	if v := getenv("LIRA_PUBLIC_IP"); net.ParseIP(v) != nil && net.ParseIP(v).To4() != nil {
		return v
	}
	if a.prov != nil && net.ParseIP(a.prov.cfg.PublicIP) != nil && net.ParseIP(a.prov.cfg.PublicIP).To4() != nil {
		return a.prov.cfg.PublicIP
	}
	for _, srv := range a.store.Servers() {
		if srv.Kind == "local" && net.ParseIP(srv.IP) != nil && net.ParseIP(srv.IP).To4() != nil {
			return srv.IP
		}
	}
	for _, srv := range a.store.Servers() {
		if net.ParseIP(srv.IP) != nil && net.ParseIP(srv.IP).To4() != nil {
			return srv.IP
		}
	}
	return primaryIP()
}

func randomTokenHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// --- 1. Panel domain ----------------------------------------------------------

// panelLookupHost is a var so tests can stub DNS.
var panelLookupHost = func(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupHost(ctx, host)
}

func acmeWebroot() string {
	return envOr("LIRA_ACME_WEBROOT", "/var/www/lirapanel-acme")
}
func letsEncryptLiveDir(host string) string {
	return filepath.Join(envOr("LIRA_LETSENCRYPT_DIR", "/etc/letsencrypt/live"), host)
}

// panelVhostRC6 renders the panel-domain nginx vhost. HTTP mode serves
// the ACME webroot challenge and proxies everything else to the panel
// API (127.0.0.1:8090, which also serves the web UI). HTTPS mode adds
// the 443 server and redirects HTTP to HTTPS (challenge excepted).
// The IP:2087 (admin) / IP:2083 (user) vhosts installed by the
// installer are never touched, so they keep working as a fallback.
func (p *Provisioner) panelVhostRC6(host string, https bool) string {
	// rc24: X-Lira-Panel-Port is always overwritten with $server_port
	// (443/80 here = all roles allowed) so clients cannot spoof the
	// trusted panel-port header through the panel domain.
	proxy := `        proxy_pass http://127.0.0.1:8090;
        proxy_set_header Host $host;
        proxy_set_header X-Lira-Panel-Port $server_port;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";`
	acme := fmt.Sprintf(`    location ^~ /.well-known/acme-challenge/ {
        root %s;
        default_type "text/plain";
        try_files $uri =404;
    }`, acmeWebroot())
	if !https {
		return fmt.Sprintf(`# Managed by LiraPanel — panel domain (HTTP). IP:2087/IP:2083 stay as fallback.
server {
    listen 80;
    listen [::]:80;
    server_name %s;
    client_max_body_size 100m;
%s
    location / {
%s
    }
}
`, host, acme, proxy)
	}
	certDir := letsEncryptLiveDir(host)
	return fmt.Sprintf(`# Managed by LiraPanel — panel domain (HTTPS). IP:2087/IP:2083 stay as fallback.
server {
    listen 80;
    listen [::]:80;
    server_name %s;
    client_max_body_size 100m;
%s
    location / {
        return 301 https://$host$request_uri;
    }
}
server {
    listen 443 ssl http2;
    listen [::]:443 ssl http2;
    server_name %s;
    client_max_body_size 100m;
    ssl_certificate %s/fullchain.pem;
    ssl_certificate_key %s/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_prefer_server_ciphers off;
    # NO Strict-Transport-Security here, deliberately: HSTS is
    # host-scoped across all ports and makes cert errors
    # non-bypassable, so an nginx-level header would keep poisoning
    # https://hostname:2087 (self-signed fallback) even after this
    # cert expires or is replaced. The API emits HSTS itself, only
    # when panel_https=1 (verified Let's Encrypt) and the request
    # host is the panel hostname — see panelHSTSValue.
    location / {
%s
    }
}
`, host, acme, host, certDir, certDir, proxy)
}

// writePanelVhostRC6 writes + enables the panel vhost and reloads
// nginx. On nginx -t failure the previous vhost is restored.
func (p *Provisioner) writePanelVhostRC6(ctx context.Context, host string, https bool) error {
	if !validDomain(host) {
		return fmt.Errorf("invalid panel hostname %q (example: panel.example.com)", host)
	}
	if err := func() error {
		e := os.MkdirAll(filepath.Join(acmeWebroot(), ".well-known", "acme-challenge"), 0o755)
		chmodDirs127(filepath.Join(acmeWebroot(), ".well-known", "acme-challenge"))
		return e
	}(); err != nil {
		return err
	}
	avail := filepath.Join(p.cfg.NginxAvailable, "lirapanel-panel-hostname.conf")
	enabled := filepath.Join(p.cfg.NginxEnabled, "lirapanel-panel-hostname.conf")
	prev, prevErr := os.ReadFile(avail)
	if err := writeFileAtomic(avail, []byte(p.panelVhostRC6(host, https)), 0o644); err != nil {
		return err
	}
	_ = os.MkdirAll(p.cfg.NginxEnabled, 0o755)
	if err := enableVhost127(avail, enabled); err != nil {
		_ = writeFileAtomic(enabled, []byte(p.panelVhostRC6(host, https)), 0o644)
	}
	if err := p.reloadNginx(ctx); err != nil {
		if prevErr == nil {
			_ = writeFileAtomic(avail, prev, 0o644)
			if serr := enableVhost127(avail, enabled); serr != nil {
				_ = writeFileAtomic(enabled, prev, 0o644)
			}
			_ = p.reloadNginx(ctx)
		} else {
			_ = os.Remove(avail)
			_ = os.Remove(enabled)
		}
		return fmt.Errorf("nginx rejected the panel vhost (previous config restored): %w", err)
	}
	return nil
}

// panelSSLStandaloneWorthTrying reports whether a failed webroot
// attempt could plausibly succeed via certbot --standalone. It cannot
// fix Let's Encrypt rate limits, a bad account email, or a missing
// certbot binary, and retrying those only burns the failed-validation
// budget (5/hour/hostname) — so those fail fast with the real error.
// Everything else (challenge 404/redirected/blocked, connection
// refused/reset/timeout, webroot permissions, nginx not serving the
// challenge) is exactly what standalone bypasses by answering port 80
// itself.
func panelSSLStandaloneWorthTrying(out string, err error) bool {
	s := strings.ToLower(out + " " + err.Error())
	for _, no := range []string{
		"ratelimited", "rate limit", "too many certificates",
		"too many failed authorizations", "invalid email",
		"executable file not found",
	} {
		if strings.Contains(s, no) {
			return false
		}
	}
	return true
}

// issuePanelSSLStandaloneRC6 is the fallback when webroot validation
// fails: certbot --standalone needs port 80 for itself, so nginx is
// stopped first and ALWAYS started again afterwards (even on certbot
// failure or request cancellation — a stopped nginx would take every
// website and the panel down with it). SkipServiceOps (tests/demo)
// skips the systemctl calls but still runs certbot, so the fallback
// logic itself stays testable with stub binaries.
func (p *Provisioner) issuePanelSSLStandaloneRC6(ctx context.Context, host, email string) (string, error) {
	// Restart must survive a cancelled/timed-out request context.
	restartCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()
	restart := func() error {
		if p.cfg.SkipServiceOps {
			return nil
		}
		if _, err := p.run(restartCtx, "", p.cfg.SystemctlBin, "start", "nginx"); err != nil {
			return fmt.Errorf("IMPORTANT: nginx could not be restarted after the standalone SSL attempt — websites/panel may be down until you run `systemctl start nginx`: %w", err)
		}
		return nil
	}
	if !p.cfg.SkipServiceOps {
		if _, err := p.run(ctx, "", p.cfg.SystemctlBin, "stop", "nginx"); err != nil {
			// Port 80 is probably still held; standalone would only
			// fail to bind. Try to leave nginx as we found it.
			_ = restart()
			return "", fmt.Errorf("could not stop nginx for the standalone SSL fallback (port 80 must be free): %w", err)
		}
	}
	args := append([]string{"certonly", "--standalone",
		"--preferred-challenges", "http", "-d", host,
		"--non-interactive", "--agree-tos", "-m", email,
		"--keep-until-expiring", "--cert-name", host}, certbotHookArgs()...)
	out, err := runCertbotWithHookRetry(func(a []string) (string, error) {
		return p.run(ctx, "", p.cfg.CertbotBin, a...)
	}, args)
	if rerr := restart(); rerr != nil {
		if err != nil {
			return out, fmt.Errorf("standalone certbot failed: %v; %w", err, rerr)
		}
		return out, rerr
	}
	if err != nil {
		return out, fmt.Errorf("standalone certbot failed: %w", err)
	}
	return out, nil
}

// issuePanelSSLRC6 issues the panel-domain certificate and switches
// the vhost to HTTPS + redirect. Webroot mode first (no nginx plugin,
// so certbot never rewrites panel vhosts; no downtime). If webroot
// validation fails, one standalone attempt follows (nginx stopped
// briefly, always restarted — see issuePanelSSLStandaloneRC6). The
// HTTPS vhost is written only after certbot succeeds AND, on a real
// install, the certificate files are actually on disk, so
// panel_https=1 / HSTS can never be switched on for a missing cert.
func (p *Provisioner) issuePanelSSLRC6(ctx context.Context, host, email string) (string, error) {
	if !validDomain(host) {
		return "", fmt.Errorf("invalid panel hostname")
	}
	if err := func() error {
		e := os.MkdirAll(filepath.Join(acmeWebroot(), ".well-known", "acme-challenge"), 0o755)
		chmodDirs127(filepath.Join(acmeWebroot(), ".well-known", "acme-challenge"))
		return e
	}(); err != nil {
		return "", err
	}
	args := append([]string{"certonly", "--webroot",
		"-w", acmeWebroot(), "-d", host,
		"--non-interactive", "--agree-tos", "-m", email,
		"--keep-until-expiring", "--cert-name", host}, certbotHookArgs()...)
	out, err := runCertbotWithHookRetry(func(a []string) (string, error) {
		return p.run(ctx, "", p.cfg.CertbotBin, a...)
	}, args)
	if err != nil {
		webrootOut, webrootErr := out, err
		if !panelSSLStandaloneWorthTrying(webrootOut, webrootErr) {
			return webrootOut, fmt.Errorf("certbot (webroot) failed for panel domain %s and a standalone retry cannot fix this error: %w", host, webrootErr)
		}
		saOut, saErr := p.issuePanelSSLStandaloneRC6(ctx, host, email)
		out = strings.TrimSpace(webrootOut + "\n" + saOut)
		if saErr != nil {
			return out, fmt.Errorf("certbot failed for panel domain %s. Webroot attempt: %v. Standalone fallback (nginx stopped briefly, then restarted): %v. "+
				"Check: DNS A record for %s points to this server (DNS-only, no proxy), port 80 is open in the provider firewall, and no other program holds port 80 — then click Issue SSL again in Settings → Panel Domain",
				host, webrootErr, saErr, host)
		}
		out += "\n(webroot validation failed; certificate issued via standalone fallback)"
	}
	if !p.cfg.SkipServiceOps {
		for _, f := range []string{"fullchain.pem", "privkey.pem"} {
			path := filepath.Join(letsEncryptLiveDir(host), f)
			if _, err := os.Stat(path); err != nil {
				return out, fmt.Errorf("certbot reported success but %s is missing — panel HTTPS was NOT enabled. Check `certbot certificates`, then click Issue SSL again in Settings → Panel Domain", path)
			}
		}
	}
	if err := p.writePanelVhostRC6(ctx, host, true); err != nil {
		return out, fmt.Errorf("certificate issued, but switching the panel vhost to HTTPS failed (click Issue SSL again to retry the switch; the existing certificate is kept): %w", err)
	}
	return out, nil
}

type panelCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // passed | failed | pending | skipped
	Detail string `json:"detail"`
}

// panelInfo builds the full panel-domain status object, running the
// DNS pre-check (bounded, stubbable) when a domain is set.
func (a *app) panelInfo(ctx context.Context) map[string]any {
	host := a.store.Setting("panel_hostname")
	https := a.store.Setting("panel_https") == "1"
	ip := a.serverIPRC6()
	status := a.store.Setting("panel_status")
	checks := []panelCheck{}
	dnsOK, dnsDetail := false, "No panel domain set yet."
	var resolved []string
	if host != "" {
		skip := getenv("LIRA_SKIP_DNS_CHECK") == "1" || (a.prov != nil && a.prov.cfg.SkipDNSCheck)
		if skip {
			dnsDetail = "DNS check skipped (LIRA_SKIP_DNS_CHECK=1)."
			checks = append(checks, panelCheck{"DNS A record", "skipped", dnsDetail})
		} else {
			cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			ips, err := panelLookupHost(cctx, host)
			cancel()
			resolved = ips
			switch {
			case err != nil || len(ips) == 0:
				dnsDetail = fmt.Sprintf("%s does not resolve yet. Add a DNS A record for %s pointing to %s, wait for propagation, then run the check again.", host, host, ip)
				checks = append(checks, panelCheck{"DNS A record", "failed", dnsDetail})
			case ip != "" && !containsStr(ips, ip):
				dnsDetail = fmt.Sprintf("%s resolves to %s, not this server (%s). Fix the A record (DNS-only / no proxy), wait for propagation, then check again.", host, strings.Join(ips, ", "), ip)
				checks = append(checks, panelCheck{"DNS A record", "failed", dnsDetail})
			default:
				dnsOK = true
				dnsDetail = fmt.Sprintf("%s resolves to %s (this server).", host, strings.Join(ips, ", "))
				checks = append(checks, panelCheck{"DNS A record", "passed", dnsDetail})
			}
		}
		// vhost + certificate presence (real install only).
		if a.prov != nil {
			vhost := filepath.Join(a.prov.cfg.NginxEnabled, "lirapanel-panel-hostname.conf")
			if _, err := os.Stat(vhost); err == nil {
				checks = append(checks, panelCheck{"Nginx panel vhost", "passed", "Panel vhost is enabled and proxies to 127.0.0.1:8090."})
			} else {
				checks = append(checks, panelCheck{"Nginx panel vhost", "pending", "Panel vhost not written yet — save the hostname again."})
			}
		} else {
			checks = append(checks, panelCheck{"Nginx panel vhost", "skipped", "Demo mode: no nginx vhost is written."})
		}
		cert := filepath.Join(letsEncryptLiveDir(host), "fullchain.pem")
		if _, err := os.Stat(cert); err == nil {
			checks = append(checks, panelCheck{"HTTPS certificate", "passed", "Let's Encrypt certificate present for " + host + "."})
		} else if https {
			checks = append(checks, panelCheck{"HTTPS certificate", "failed", "HTTPS is marked on but no certificate file was found at " + cert + " — issue SSL again."})
		} else {
			checks = append(checks, panelCheck{"HTTPS certificate", "pending", "No certificate yet — after DNS points here, click Issue SSL."})
		}
	}
	if status == "" {
		switch {
		case host == "":
			status = "not_configured"
		case https:
			status = "https_active"
		case dnsOK:
			status = "http_active"
		default:
			status = "pending_dns"
		}
	}
	httpsURL, httpURL := "", ""
	if host != "" {
		httpsURL = "https://" + host
		httpURL = "http://" + host
	}
	fallback := "https://YOUR_SERVER_IP:2087"
	if ip != "" {
		fallback = "https://" + ip + ":2087"
	}
	sslStatus := "not_issued"
	if https {
		sslStatus = "active"
	} else if status == "ssl_failed" {
		sslStatus = "failed"
	}
	return map[string]any{
		"domain": host, "hostname": host, "panel_hostname": host,
		"https_url": httpsURL, "http_url": httpURL, "url": httpsURL,
		"status": status, "ssl_status": sslStatus, "https_enabled": https,
		"server_ip": ip, "ip": ip, "resolved_ips": resolved,
		"dns_ok": dnsOK, "dns_detail": dnsDetail,
		"fallback_url": fallback,
		"checks":       checks,
		"email":        a.store.Setting("panel_ssl_email"),
		"app_name":     appName(), "version": version,
		"note": "The https://IP:2087 admin address (users/resellers: https://IP:2083) keeps working as a fallback even after the panel domain + HTTPS are active.",
	}
}

func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func (a *app) handleGetPanelRC6(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": a.panelInfo(r.Context())})
}

// handleSetPanelHostnameRC6 validates + saves the panel domain and
// writes the HTTP vhost immediately. A DNS mismatch does not block
// saving: the domain is stored as pending_dns with a clear message,
// so the admin can fix DNS and then issue SSL.
func (a *app) handleSetPanelHostnameRC6(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Hostname string `json:"hostname"`
		Domain   string `json:"domain"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	host := strings.ToLower(strings.TrimSpace(body.Hostname))
	if host == "" {
		host = strings.ToLower(strings.TrimSpace(body.Domain))
	}
	host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
	host = strings.TrimSuffix(strings.Split(host, "/")[0], ".")
	if !validDomain(host) {
		writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid panel domain like panel.example.com (no http://, no spaces, no port)")
		return
	}
	if host == a.store.Setting("panel_hostname") && a.store.Setting("panel_https") == "1" {
		// Re-saving the same HTTPS domain must not downgrade to HTTP.
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": a.panelInfo(r.Context()),
			"message": "Panel domain " + host + " is already active with HTTPS."})
		return
	}
	a.store.SetSetting("panel_hostname", host)
	a.store.SetSetting("panel_https", "")
	msg := ""
	if a.prov != nil {
		if err := a.prov.writePanelVhostRC6(r.Context(), host, false); err != nil {
			a.store.SetSetting("panel_status", "vhost_failed")
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
		msg = "Panel domain saved and nginx vhost written (proxies to the panel on 127.0.0.1:8090). "
	} else {
		msg = "Demo mode: panel domain recorded only, no nginx vhost written. "
	}
	info := a.panelInfo(r.Context())
	status := "pending_dns"
	if info["dns_ok"] == true {
		status = "http_active"
		msg += "DNS already points to this server — now issue SSL for HTTPS."
	} else {
		msg += info["dns_detail"].(string)
	}
	a.store.SetSetting("panel_status", status)
	info = a.panelInfo(r.Context())
	a.job(userFrom(r.Context()).OrganizationID, "panel.hostname", host, "succeeded", msg)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": info, "message": msg})
}

// handlePanelCheckRC6 re-runs DNS/vhost/cert checks and updates the
// stored status. Body may carry {domain|hostname} to check a domain
// before saving it.
func (a *app) handlePanelCheckRC6(w http.ResponseWriter, r *http.Request) {
	body := readJSONBody(r)
	if host := strings.ToLower(bodyStr(body, "hostname", "domain")); host != "" && host != a.store.Setting("panel_hostname") {
		if !validDomain(host) {
			writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid panel domain like panel.example.com")
			return
		}
		// Check-only for an unsaved domain: resolve without saving.
		ip := a.serverIPRC6()
		cctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		ips, err := panelLookupHost(cctx, host)
		cancel()
		dnsOK := err == nil && len(ips) > 0 && (ip == "" || containsStr(ips, ip))
		detail := ""
		st := "failed"
		switch {
		case err != nil || len(ips) == 0:
			detail = host + " does not resolve yet. Add a DNS A record pointing to " + ip + "."
		case !dnsOK:
			detail = host + " resolves to " + strings.Join(ips, ", ") + ", not this server (" + ip + ")."
		default:
			st, detail = "passed", host+" resolves to "+strings.Join(ips, ", ")+" (this server)."
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": dnsOK, "data": map[string]any{
			"domain": host, "hostname": host, "server_ip": ip, "ip": ip,
			"resolved_ips": ips, "dns_ok": dnsOK, "dns_detail": detail,
			"status":    map[bool]string{true: "dns_ok", false: "pending_dns"}[dnsOK],
			"checks":    []panelCheck{{"DNS A record", st, detail}},
			"https_url": "https://" + host,
		}, "message": detail})
		return
	}
	info := a.panelInfo(r.Context())
	if info["domain"] != "" && a.store.Setting("panel_https") != "1" {
		if info["dns_ok"] == true {
			a.store.SetSetting("panel_status", "http_active")
		} else if a.store.Setting("panel_status") != "ssl_failed" {
			a.store.SetSetting("panel_status", "pending_dns")
		}
		info = a.panelInfo(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": info,
		"message": info["dns_detail"].(string)})
}

func (a *app) handlePanelSSLRC6(w http.ResponseWriter, r *http.Request) {
	body := readJSONBody(r)
	host := a.store.Setting("panel_hostname")
	if d := strings.ToLower(bodyStr(body, "hostname", "domain")); d != "" {
		if !validDomain(d) {
			writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid panel domain like panel.example.com")
			return
		}
		host = d
	}
	if host == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "Save the panel domain first, point its DNS A record to this server, then issue SSL")
		return
	}
	email := bodyStr(body, "email")
	if email == "" {
		email = userFrom(r.Context()).Email
	}
	if !emailRe.MatchString(email) {
		writeError(w, r, http.StatusBadRequest, "validation", "A valid email is required for Let's Encrypt")
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "Panel SSL needs the real server install (demo mode: no certbot run)")
		return
	}
	// Make sure the panel vhost + ACME webroot exist for this domain.
	// A retry for the SAME hostname with verified HTTPS must not
	// downgrade the vhost to HTTP first: if issuance then fails, the
	// panel would lose its working 443 listener. The HTTPS vhost's
	// port-80 block still serves the ACME challenge, so webroot
	// validation works unchanged.
	if a.store.Setting("panel_hostname") != host {
		a.store.SetSetting("panel_hostname", host)
		a.store.SetSetting("panel_https", "")
	}
	keepHTTPS := a.store.Setting("panel_https") == "1"
	if err := a.prov.writePanelVhostRC6(r.Context(), host, keepHTTPS); err != nil {
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	// DNS pre-check with a clear, exact error (certbot would fail
	// with a much less helpful message).
	if getenv("LIRA_SKIP_DNS_CHECK") != "1" && !a.prov.cfg.SkipDNSCheck {
		ip := a.serverIPRC6()
		cctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		ips, err := panelLookupHost(cctx, host)
		cancel()
		if err != nil || len(ips) == 0 {
			if a.store.Setting("panel_https") != "1" {
				a.store.SetSetting("panel_status", "pending_dns")
			}
			writeError(w, r, http.StatusBadGateway, "dns_not_ready",
				host+" does not resolve yet. Add a DNS A record for "+host+" pointing to "+ip+", wait for propagation, run the check, then issue SSL again. The https://"+ip+":2087 admin fallback keeps working.")
			return
		}
		if ip != "" && !containsStr(ips, ip) {
			if a.store.Setting("panel_https") != "1" {
				a.store.SetSetting("panel_status", "pending_dns")
			}
			writeError(w, r, http.StatusBadGateway, "dns_not_ready",
				host+" resolves to "+strings.Join(ips, ", ")+", not this server ("+ip+"). Fix the A record (DNS-only, no proxy), wait for propagation, then issue SSL again.")
			return
		}
	}
	out, err := a.prov.issuePanelSSLRC6(r.Context(), host, email)
	if err != nil {
		// A failed re-issue for a hostname whose verified HTTPS is
		// still active must not mark it failed/downgrade it: the
		// existing certificate and 443 vhost are untouched.
		if a.store.Setting("panel_https") == "1" {
			a.store.SetSetting("panel_status", "https_active")
		} else {
			a.store.SetSetting("panel_status", "ssl_failed")
		}
		a.job(userFrom(r.Context()).OrganizationID, "panel.ssl", host, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "ssl_failed", err.Error()+" — the panel domain and the https://IP:2087 admin fallback still work; fix the cause and click Issue SSL again to retry.")
		return
	}
	a.store.SetSetting("panel_https", "1")
	a.store.SetSetting("panel_status", "https_active")
	a.store.SetSetting("panel_ssl_email", email)
	a.job(userFrom(r.Context()).OrganizationID, "panel.ssl", host, "succeeded", "Panel HTTPS active at https://"+host)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out,
		"data":    a.panelInfo(r.Context()),
		"message": "Panel SSL issued. Open https://" + host + " — the https://IP:2087 admin address keeps working as a fallback."})
}

// --- 3. Automatic mail domain + default DNS zone ------------------------------

// ensureDomainServicesRC6 idempotently creates the mail domain (with
// DKIM on a real install) and the DNS zone with default records
// (A @/www/mail/ftp/ns1/ns2, MX, SPF, DKIM, DMARC) for a
// website/domain. ns1/ns2 A are the in-zone glue for the NS
// records ZoneFile emits; without them named-checkzone rejects
// the whole zone (rc9 live FAIL, acceptance PASS40/FAIL1).
// Existing records are never duplicated or overwritten, and a zone or
// mail domain owned by another account is never hijacked.
func (a *app) ensureDomainServicesRC6(r *http.Request, orgID, ownerID, domain string) map[string]any {
	result := map[string]any{}
	var warnings []string
	ip := a.serverIPRC6()

	// Mail domain (+ DKIM).
	selector, dkimTXT := "default", ""
	if existing, ok := a.mailDomainRecord(domain); ok {
		if !a.canAccessOwner(&User{ID: ownerID, Role: RoleCustomer, OrganizationID: orgID}, existing.OrganizationID, existing.OwnerID) &&
			existing.OwnerID != ownerID {
			warnings = append(warnings, "Mail domain "+domain+" already exists under another account; left untouched.")
		}
		selector = fieldStr(*existing, "dkim_selector")
		if selector == "" {
			selector = "default"
		}
		dkimTXT = fieldStr(*existing, "dkim_txt")
		result["mail_domain"] = publicResource(*existing)
	} else {
		if a.prov != nil {
			txt, err := a.prov.GenerateDKIM(domain, selector)
			if err != nil {
				warnings = append(warnings, "DKIM key generation failed: "+err.Error())
			} else {
				dkimTXT = txt
			}
		}
		rec := a.store.CreateResource("mail_domains", Resource{
			OrganizationID: orgID, OwnerID: ownerID,
			Fields: map[string]any{"domain": domain, "dkim_selector": selector,
				"dkim_txt": dkimTXT, "status": "active"}})
		result["mail_domain"] = publicResource(rec)
		if err := a.syncMail(r); err != nil {
			warnings = append(warnings, "Mail config sync failed (mail domain saved): "+err.Error())
		}
	}

	// DNS zone + default records.
	var zone *Resource
	for _, z := range a.store.Resources("dns_zones") {
		if fieldStr(z, "domain") == domain || fieldStr(z, "name") == domain {
			zz := z
			zone = &zz
			break
		}
	}
	if zone != nil && zone.OwnerID != "" && zone.OwnerID != ownerID {
		warnings = append(warnings, "DNS zone "+domain+" already exists under another account; default records not added.")
		result["dns_zone"] = publicResource(*zone)
		result["warnings"] = warnings
		return result
	}
	if zone == nil {
		serial, _ := strconv.ParseInt(time.Now().UTC().Format("20060102")+"01", 10, 64)
		rec := a.store.CreateResource("dns_zones", Resource{
			OrganizationID: orgID, OwnerID: ownerID,
			Fields: map[string]any{"domain": domain, "name": domain,
				"serial": serial, "status": "active"}})
		zone = &rec
	}
	spf := "v=spf1 mx -all"
	if ip != "" {
		spf = "v=spf1 ip4:" + ip + " mx -all"
	}
	defaults := []DNSRecord{}
	if ip != "" && net.ParseIP(ip) != nil && net.ParseIP(ip).To4() != nil {
		for _, name := range []string{"@", "www", "mail", "ftp", "ns1", "ns2"} {
			defaults = append(defaults, DNSRecord{Name: name, Type: "A", Value: ip, TTL: 3600})
		}
	} else {
		warnings = append(warnings, "Server IP unknown (set LIRA_PUBLIC_IP); A records not created.")
	}
	defaults = append(defaults,
		DNSRecord{Name: "@", Type: "MX", Value: "mail." + domain, TTL: 3600, Priority: 10},
		DNSRecord{Name: "@", Type: "TXT", Value: spf, TTL: 3600},
		DNSRecord{Name: "_dmarc", Type: "TXT", TTL: 3600,
			Value: "v=DMARC1; p=none; rua=mailto:postmaster@" + domain},
	)
	if dkimTXT != "" {
		defaults = append(defaults, DNSRecord{Name: selector + "._domainkey",
			Type: "TXT", Value: dkimTXT, TTL: 3600})
	} else {
		warnings = append(warnings, "DKIM TXT record not created (no DKIM key yet — demo mode or DKIM generation failed).")
	}
	existing := a.zoneRecords(zone.ID)
	created := 0
	for _, want := range defaults {
		found := false
		for _, rec := range existing {
			if fieldStr(rec, "name") != want.Name || fieldStr(rec, "type") != want.Type {
				continue
			}
			// Several TXT records can share a name; match SPF/DKIM/
			// DMARC by their value prefix so user TXT records and
			// re-runs do not collide.
			if want.Type == "TXT" {
				prefix := strings.SplitN(want.Value, " ", 2)[0]
				if !strings.HasPrefix(fieldStr(rec, "value"), prefix) {
					continue
				}
			}
			found = true
			break
		}
		if found {
			continue
		}
		if err := validateDNSRecord(domain, want); err != nil {
			warnings = append(warnings, "Default record "+want.Type+" "+want.Name+" skipped: "+err.Error())
			continue
		}
		a.addDNSRecord(zone, ownerID, want)
		created++
	}
	// rc11: guarantee ns1/ns2 store records even if defaults
	// were skipped (unknown/invalid IP at create time).
	if a.ensureZoneGlueRC10(zone) {
		created++
	}
	if created > 0 {
		a.bumpSerial(zone)
	}
	// Always re-sync the zone file, even when no record was created:
	// repair/startup must rewrite zone files written by older
	// versions (rc8 wrote DKIM TXT as one >255-char string, which
	// named-checkzone rejects, leaving BIND serving a stale zone).
	if err := a.syncZone(r, zone); err != nil {
		warnings = append(warnings, "DNS zone file sync failed (records saved in panel): "+err.Error())
	}
	var records []Resource
	for _, rec := range a.zoneRecords(zone.ID) {
		records = append(records, publicResource(rec))
	}
	zoneOut := publicResource(*zone)
	zoneOut.Fields["records"] = len(records)
	result["dns_zone"] = zoneOut
	result["dns_records"] = records
	result["dns_records_created"] = created
	if len(warnings) > 0 {
		result["warnings"] = warnings
	}
	return result
}

// --- 2. WordPress -------------------------------------------------------------

type wpOptions struct {
	Title, AdminUser, AdminEmail, AdminPassword string
}

// wpDownloadURLAllowed: the download URL comes only from operator env
// (never user input). https wordpress.org hosts, or a file:// local
// mirror/fixture the operator configured.
func wpDownloadURLAllowed() error {
	u := envOr("LIRA_WP_URL", "https://wordpress.org/latest.zip")
	if strings.HasPrefix(u, "file://") {
		return nil // operator-configured local mirror / test fixture
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.Scheme != "https" {
		return fmt.Errorf("LIRA_WP_URL must be an https://wordpress.org URL")
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "wordpress.org", "downloads.wordpress.org":
		return nil
	}
	return fmt.Errorf("LIRA_WP_URL host %q is not allowlisted (wordpress.org only)", parsed.Hostname())
}

func wpDBNames(domain string) (string, string) {
	base := strings.NewReplacer(".", "_", "-", "_").Replace(domain)
	if len(base) > 40 {
		base = base[:40]
	}
	dbName, dbUser := "wp_"+base, "wp_"+base+"_u"
	if len(dbUser) > 64 {
		dbUser = dbUser[:64]
	}
	return dbName, dbUser
}

// installWordPressRC6 installs (or retries) WordPress on a site and
// returns access + wordpress status maps. The admin password is
// returned once in access.wp_password_once and is never persisted.
// On failure wordpress.status is "failed" with the exact error, and
// access still carries the URLs/docroot so the UI can show a retry.
func (a *app) installWordPressRC6(r *http.Request, site *Website, opts wpOptions) (map[string]any, map[string]any, error) {
	scheme := "http"
	sslStatus := "not_issued"
	if site.SSL {
		scheme, sslStatus = "https", "active"
	}
	docroot := site.DocumentRoot
	if a.prov != nil {
		docroot = a.prov.docRoot(site.Domain)
	}
	if opts.Title == "" {
		opts.Title = site.Domain
	}
	if opts.AdminUser == "" {
		opts.AdminUser = "admin"
	}
	if opts.AdminEmail == "" {
		if owner, ok := a.store.UserByID(site.OwnerID); ok && emailRe.MatchString(owner.Email) {
			opts.AdminEmail = owner.Email
		} else {
			opts.AdminEmail = "admin@" + site.Domain
		}
	}
	generated := false
	if opts.AdminPassword == "" {
		opts.AdminPassword = randomPassword()
		generated = true
	}
	access := map[string]any{
		"site_url":     scheme + "://" + site.Domain,
		"wp_admin_url": scheme + "://" + site.Domain + "/wp-admin",
		"wp_username":  opts.AdminUser,
		"docroot":      docroot, "php_version": site.PHPVersion,
		"ssl_status": sslStatus, "domain": site.Domain,
	}
	wp := map[string]any{
		"status": "failed", "url": access["site_url"],
		"admin_url": access["wp_admin_url"], "admin_user": opts.AdminUser,
		"admin_email": opts.AdminEmail,
	}
	fail := func(err error) (map[string]any, map[string]any, error) {
		wp["error"] = err.Error()
		a.job(site.OrganizationID, "wordpress.install", site.Domain, "failed", err.Error())
		return access, wp, err
	}
	if !regexpAdminUser.MatchString(opts.AdminUser) {
		return fail(fmt.Errorf("admin_user: letters, numbers, dot, dash, underscore, @ only"))
	}
	if !emailRe.MatchString(opts.AdminEmail) {
		return fail(fmt.Errorf("a valid WordPress admin email is required"))
	}
	if len(opts.AdminPassword) < 12 {
		return fail(fmt.Errorf("WordPress admin password must be at least 12 characters"))
	}
	if a.prov == nil {
		return fail(fmt.Errorf("WordPress install needs the real server install (demo mode: nothing was downloaded or installed)"))
	}
	if err := wpDownloadURLAllowed(); err != nil {
		return fail(err)
	}
	dbName, dbUser := wpDBNames(site.Domain)
	wp["database"], wp["database_user"] = dbName, dbUser
	access["database"], access["database_user"] = dbName, dbUser
	// Existing database record: reuse for retry on the same site,
	// refuse when another site/account owns the name.
	var existingDB *Resource
	for _, res := range a.store.Resources("databases") {
		if fieldStr(res, "name") == dbName {
			rr := res
			existingDB = &rr
			break
		}
	}
	if existingDB != nil && fieldStr(*existingDB, "website_id") != "" &&
		fieldStr(*existingDB, "website_id") != site.ID {
		return fail(fmt.Errorf("database %s already belongs to another website", dbName))
	}
	if existingDB == nil {
		if err := a.quotaCheck(site.OwnerID, "databases"); err != nil {
			return fail(err)
		}
	}
	dbPass, err := a.prov.CreateDatabase(r.Context(), dbName, dbUser, "")
	if err != nil {
		return fail(fmt.Errorf("database creation failed: %w", err))
	}
	// Install, or finish a previous partial install (wp-config
	// present but wp-cli step failed): rewrite wp-config with the
	// fresh DB password and run core install directly.
	var out string
	if _, statErr := os.Stat(filepath.Join(docroot, "wp-config.php")); statErr == nil {
		if err := writeFileAtomic(filepath.Join(docroot, "wp-config.php"),
			[]byte(wpConfig(dbName, dbUser, dbPass, "wp_")), 0o640); err != nil {
			return fail(err)
		}
		wpcli := envOr("LIRA_WPCLI_BIN", "wp")
		if _, err := a.prov.run(r.Context(), "", wpcli, "core", "is-installed",
			"--path="+docroot, "--allow-root"); err == nil {
			out = "WordPress was already installed; database password refreshed in wp-config.php. The existing WordPress admin password was not changed."
			access["note"] = out
			// Do not claim a password we did not set.
			opts.AdminPassword = ""
		} else {
			out, err = a.prov.run(r.Context(), "", wpcli, "core", "install",
				"--path="+docroot, "--url="+scheme+"://"+site.Domain,
				"--title="+opts.Title, "--admin_user="+opts.AdminUser,
				"--admin_password="+opts.AdminPassword,
				"--admin_email="+opts.AdminEmail, "--skip-email", "--allow-root")
			if err != nil {
				return fail(fmt.Errorf("WordPress files + wp-config are in place, but the install step failed: %w — retry from the panel or finish at %s/wp-admin/install.php", err, access["site_url"]))
			}
			a.prov.chownWeb(a.prov.siteDir(site.Domain))
		}
	} else {
		out, err = a.prov.InstallWordPress(r.Context(), WPInstallOpts{
			Domain: site.Domain, Title: opts.Title, AdminUser: opts.AdminUser,
			AdminEmail: opts.AdminEmail, AdminPassword: opts.AdminPassword,
			DBName: dbName, DBUser: dbUser, DBPassword: dbPass,
		})
		if err != nil {
			return fail(err)
		}
	}
	if existingDB == nil {
		a.store.CreateResource("databases", Resource{
			OrganizationID: site.OrganizationID, OwnerID: site.OwnerID,
			Fields: map[string]any{"name": dbName, "username": dbUser,
				"engine": "mariadb", "host": "localhost", "status": "active",
				"website_id": site.ID, "app": "wordpress",
				"privileges": []string{"ALL PRIVILEGES"}}})
	} else {
		a.store.UpdateResource("databases", existingDB.ID, map[string]any{
			"website_id": site.ID, "app": "wordpress", "status": "active"})
	}
	a.store.UpdateWebsite(site.ID, map[string]any{"wordpress": true})
	a.recordInstalledAppRC6(site, "wordpress", "WordPress", dbName)
	a.job(site.OrganizationID, "wordpress.install", site.Domain, "succeeded", "WordPress installed")
	wp["status"] = "installed"
	delete(wp, "error")
	if opts.AdminPassword != "" {
		access["wp_password_once"] = opts.AdminPassword
		wp["admin_password"] = opts.AdminPassword // shown once, never stored
	}
	_ = generated
	if out != "" {
		wp["output"] = out
	}
	return access, wp, nil
}

func (a *app) handleInstallWordPressRC6(w http.ResponseWriter, r *http.Request) {
	site, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	body := readJSONBody(r)
	access, wp, err := a.installWordPressRC6(r, site, wpOptions{
		Title:         bodyStr(body, "title"),
		AdminUser:     bodyStr(body, "admin_user", "wp_username", "username"),
		AdminEmail:    bodyStr(body, "admin_email", "email"),
		AdminPassword: bodyStr(body, "admin_password", "wp_password", "password"),
	})
	updated, _ := a.store.Website(site.ID)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok": false, "data": updated, "access": access, "wordpress": wp,
			"error": map[string]any{"code": "wordpress_failed", "message": err.Error(),
				"request_id": requestIDFrom(r.Context())},
			"message": "WordPress install failed: " + err.Error() + " Fix the cause and retry — the website itself is untouched.",
		})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok": true, "data": updated, "access": access, "wordpress": wp,
		"message": "WordPress installed on " + site.Domain + ". Save the admin password now — it is shown only once.",
	})
}

// --- website / domain create wrappers -----------------------------------------

// wantsWordPress reads the create payload flags:
// {"wordpress":true} | {"app":"wordpress"} | {"install_wordpress":true}
// plus optional wp_title/wp_admin_user/wp_admin_email/wp_admin_password
// (or wordpress_* / admin_* spellings). Unknown fields are stripped
// before delegating so the strict decoder in handleCreateWebsite
// does not reject the extended payload.
func wantsWordPress(body map[string]any) (bool, wpOptions) {
	want := bodyBool(body, "wordpress", "install_wordpress") ||
		strings.EqualFold(bodyStr(body, "app", "application"), "wordpress")
	return want, wpOptions{
		Title:         bodyStr(body, "wp_title", "wordpress_title", "title"),
		AdminUser:     bodyStr(body, "wp_admin_user", "wordpress_admin_user", "admin_user"),
		AdminEmail:    bodyStr(body, "wp_admin_email", "wordpress_admin_email", "admin_email"),
		AdminPassword: bodyStr(body, "wp_admin_password", "wordpress_admin_password", "admin_password"),
	}
}

var websiteCreateStrip = []string{"wordpress", "install_wordpress", "app", "application",
	"wp_title", "wordpress_title", "title", "wp_admin_user", "wordpress_admin_user",
	"admin_user", "wp_admin_email", "wordpress_admin_email", "admin_email",
	"wp_admin_password", "wordpress_admin_password", "admin_password",
	"ip_id", "ip_address"}

func stripBodyFields(r *http.Request, body map[string]any, keys []string) {
	for _, k := range keys {
		delete(body, k)
	}
	data, _ := json.Marshal(body)
	r.Body = io.NopCloser(bytes.NewReader(data))
	r.ContentLength = int64(len(data))
}

func (a *app) handleCreateWebsiteRC6(w http.ResponseWriter, r *http.Request) {
	body := readJSONBody(r)
	wantWP, wpOpts := wantsWordPress(body)
	// rc20: optional ip_id/ip_address — validated before creation so
	// a bad/unassigned IP never leaves a half-created website.
	actor := userFrom(r.Context())
	ownerID := bodyStr(body, "owner_id")
	if actor.Role == RoleCustomer || ownerID == "" {
		ownerID = actor.ID
	}
	ipRec, ipStatus, ipMsg := a.resolveWebsiteIP(actor, ownerID,
		bodyStr(body, "ip_id"), bodyStr(body, "ip_address"))
	if ipMsg != "" {
		code := "validation"
		if ipStatus == http.StatusForbidden {
			code = "forbidden"
		}
		writeError(w, r, ipStatus, code, ipMsg)
		return
	}
	stripBodyFields(r, body, websiteCreateStrip)
	cw, out := runCaptured(a.handleCreateWebsite, w, r)
	if out == nil || cw.status != http.StatusCreated {
		flushCaptured(w, cw, out)
		return
	}
	data, _ := out["data"].(map[string]any)
	siteID, _ := data["id"].(string)
	site, ok := a.store.Website(siteID)
	if !ok {
		flushCaptured(w, cw, out)
		return
	}
	if ipRec != nil {
		// Stored on the website; vhosts still listen on all
		// addresses (see handlers_rc20.go honest note).
		if updated, ok := a.store.UpdateWebsite(site.ID, map[string]any{
			"ip_id": ipRec.ID, "ip_address": fieldStr(*ipRec, "address")}); ok {
			site = updated
			out["data"] = updated
		}
	}
	services := a.ensureDomainServicesRC6(r, site.OrganizationID, site.OwnerID, site.Domain)
	out["services"] = services
	out["mail_domain"] = services["mail_domain"]
	out["dns_zone"] = services["dns_zone"]
	out["dns_records"] = services["dns_records"]
	scheme := "http"
	if site.SSL {
		scheme = "https"
	}
	access := map[string]any{
		"site_url": scheme + "://" + site.Domain, "domain": site.Domain,
		"docroot": site.DocumentRoot, "php_version": site.PHPVersion,
		"ssl_status": map[bool]string{true: "active", false: "not_issued"}[site.SSL],
	}
	if wantWP {
		wpAccess, wp, err := a.installWordPressRC6(r, site, wpOpts)
		access = wpAccess
		out["wordpress"] = wp
		if err != nil {
			out["message"] = "Website created, but WordPress install failed: " + err.Error() +
				" Use Install WordPress on the website to retry."
		} else {
			out["message"] = "Website + WordPress created. Save the WordPress admin password now — it is shown only once."
		}
		if updated, ok := a.store.Website(site.ID); ok {
			out["data"] = updated
		}
	} else {
		out["message"] = "Website created with mail domain + default DNS records (A/MX/SPF/DKIM/DMARC). Point the domain's DNS to this server if it is hosted elsewhere."
	}
	if ipRec != nil {
		access["ip_address"] = fieldStr(*ipRec, "address")
		access["ip_id"] = ipRec.ID
		access["ip_mode"] = ipMode(*ipRec)
		access["ip_note"] = "Assigned IP stored on the website. Point the domain's A/AAAA record to it; the vhost still listens on all server addresses."
		out["ip_address"] = access["ip_address"]
		out["ip_id"] = ipRec.ID
	}
	out["access"] = access
	flushCaptured(w, cw, out)
}

func (a *app) handleCreateDomainRC6(w http.ResponseWriter, r *http.Request) {
	body := readJSONBody(r)
	kind := strings.ToLower(bodyStr(body, "kind"))
	if kind == "" {
		kind = "addon"
	}
	cw, out := runCaptured(a.handleCreateDomain, w, r)
	if out == nil || cw.status != http.StatusCreated || (kind != "addon" && kind != "alias") {
		flushCaptured(w, cw, out)
		return
	}
	domain := strings.ToLower(bodyStr(body, "domain"))
	data, _ := out["data"].(map[string]any)
	ownerID, _ := data["owner_id"].(string)
	orgID, _ := data["organization_id"].(string)
	if ownerID == "" {
		ownerID = userFrom(r.Context()).ID
	}
	if orgID == "" {
		orgID = userFrom(r.Context()).OrganizationID
	}
	if !validDomain(domain) {
		flushCaptured(w, cw, out)
		return
	}
	services := a.ensureDomainServicesRC6(r, orgID, ownerID, domain)
	out["services"] = services
	out["mail_domain"] = services["mail_domain"]
	out["dns_zone"] = services["dns_zone"]
	out["dns_records"] = services["dns_records"]
	flushCaptured(w, cw, out)
}

// --- 6. Webmail ---------------------------------------------------------------

// webmailInfo resolves the webmail URL: explicit env, configured
// webmail domain, panel domain /webmail, else a relative /webmail
// path (the installer serves Roundcube there when installed).
func (a *app) webmailInfo() map[string]any {
	installed := false
	status := "not_installed"
	webmailURL := strings.TrimSuffix(getenv("LIRA_WEBMAIL_URL"), "/")
	if webmailURL != "" {
		installed, status = true, "installed"
	}
	if webmailURL == "" {
		if d := a.store.Setting("webmail.domain"); d != "" {
			webmailURL = "https://" + d
			installed, status = true, "configured"
		}
	}
	if !installed {
		if getenv("LIRA_WEBMAIL_INSTALLED") == "1" {
			installed, status = true, "installed"
		}
		for _, dir := range []string{
			envOr("LIRA_ROUNDCUBE_DIR", "/usr/share/roundcube"),
			"/var/lib/roundcube", "/var/lib/roundcube/public_html",
			"/usr/share/roundcube/public_html", "/var/www/roundcube",
			"/var/www/html/roundcube",
		} {
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				installed, status = true, "installed"
				break
			}
		}
		if a.store.Setting("webmail.installed") == "1" {
			installed, status = true, "installed"
		}
		if a.prov != nil {
			if _, err := os.Stat(filepath.Join(a.prov.cfg.NginxEnabled,
				"lirapanel-webmail.conf")); err == nil {
				installed, status = true, "installed"
			}
		}
	}
	if webmailURL == "" {
		if host := a.store.Setting("panel_hostname"); host != "" {
			scheme := "http"
			if a.store.Setting("panel_https") == "1" {
				scheme = "https"
			}
			webmailURL = scheme + "://" + host + "/webmail"
		} else {
			webmailURL = "/webmail"
		}
	}
	note := "Open webmail and sign in with the full mailbox address + password."
	if !installed {
		note = "WebMail is not installed on this server yet — install/upgrade with --with-webmail, or use any IMAP mail app with the mailbox address + password. The URL shown is where webmail will live."
	}
	return map[string]any{
		"installed": installed, "url": webmailURL, "webmail_url": webmailURL,
		"status": status, "note": note,
		"domain": a.store.Setting("webmail.domain"),
	}
}

func (a *app) webmailURLFor(email string) string {
	base, _ := a.webmailInfo()["url"].(string)
	if email == "" {
		return base
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + "_user=" + url.QueryEscape(email)
}

func (a *app) handleWebmailRC6(w http.ResponseWriter, r *http.Request) {
	info := a.webmailInfo()
	writeJSON(w, http.StatusOK, map[string]any{"data": info,
		"installed": info["installed"], "url": info["url"],
		"webmail_url": info["webmail_url"], "status": info["status"],
		"note": info["note"]})
}

func (a *app) mailboxWithWebmail(rec Resource) Resource {
	out := publicResource(rec)
	email := fieldStr(out, "email")
	if email == "" {
		email = fieldStr(out, "address")
	}
	out.Fields["webmail_url"] = a.webmailURLFor(email)
	return out
}

func (a *app) handleListMailboxesRC6(w http.ResponseWriter, r *http.Request) {
	var out []Resource
	for _, rec := range a.visibleResources(userFrom(r.Context()), "mailboxes") {
		out = append(out, a.mailboxWithWebmail(rec))
	}
	listResponse(w, r, out)
}

func (a *app) handleCreateMailboxRC6(w http.ResponseWriter, r *http.Request) {
	cw, out := runCaptured(a.handleCreateMailbox, w, r)
	if out == nil || cw.status != http.StatusCreated {
		flushCaptured(w, cw, out)
		return
	}
	if data, ok := out["data"].(map[string]any); ok {
		fields, _ := data["fields"].(map[string]any)
		email, _ := fields["email"].(string)
		webmailURL := a.webmailURLFor(email)
		if fields != nil {
			fields["webmail_url"] = webmailURL
		}
		out["webmail_url"] = webmailURL
		out["access"] = map[string]any{"email": email, "webmail_url": webmailURL,
			"note": "Sign in to webmail with the full mailbox address + the password you just set."}
	}
	flushCaptured(w, cw, out)
}

// --- 4. Docker catalog --------------------------------------------------------

type catalogApp struct {
	ID, Name, Description, Icon, Category, Image string
	ContainerPort                                int
	NeedsDB                                      bool
	Warning                                      string
	Username                                     string
	// compose renders the stack YAML. user/pass are the generated
	// app credentials; dbPass is a second generated secret for apps
	// with a bundled database service. publicURL is the direct
	// http://<server-ip>:<hostPort>/ address for HTTP apps ("" for
	// localhost-only TCP apps) and feeds per-app env (n8n
	// WEBHOOK_URL, Ghost url, Nextcloud trusted domains, ...).
	compose func(name string, hostPort int, user, pass, dbPass, publicURL string) string
}

// catalogCompose renders a single-service catalog stack. HTTP apps
// publish their port on all interfaces (public=true): apps such as
// n8n/Uptime Kuma/WordPress serve absolute asset paths (/static/...)
// that break under the /apps/<stack>/ sub-path proxy, so the direct
// http://<server-ip>:<port>/ URL is the primary access. TCP apps
// (MySQL/PostgreSQL/Redis) stay bound to 127.0.0.1 only.
func catalogCompose(image string, hostPort, containerPort int, public bool, env map[string]string,
	volumes []string, command string) string {
	var b strings.Builder
	b.WriteString("services:\n  app:\n")
	fmt.Fprintf(&b, "    image: %s\n    restart: unless-stopped\n", image)
	if public {
		fmt.Fprintf(&b, "    ports:\n      - \"%d:%d\"\n", hostPort, containerPort)
	} else {
		fmt.Fprintf(&b, "    ports:\n      - \"127.0.0.1:%d:%d\"\n", hostPort, containerPort)
	}
	if command != "" {
		fmt.Fprintf(&b, "    command: %s\n", command)
	}
	if len(env) > 0 {
		b.WriteString("    environment:\n")
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "      %s: %s\n", k, yamlQuote(env[k]))
		}
	}
	if len(volumes) > 0 {
		b.WriteString("    volumes:\n")
		for _, v := range volumes {
			fmt.Fprintf(&b, "      - %s\n", v)
		}
	}
	return b.String()
}

func catalogWithDB(image string, hostPort, containerPort int, public bool, appEnv map[string]string,
	appVolumes []string, dbImage string, dbEnv map[string]string, dbVolume string) string {
	var b strings.Builder
	b.WriteString("services:\n  app:\n")
	fmt.Fprintf(&b, "    image: %s\n    restart: unless-stopped\n", image)
	if public {
		fmt.Fprintf(&b, "    ports:\n      - \"%d:%d\"\n", hostPort, containerPort)
	} else {
		fmt.Fprintf(&b, "    ports:\n      - \"127.0.0.1:%d:%d\"\n", hostPort, containerPort)
	}
	b.WriteString("    depends_on:\n      - db\n")
	if len(appEnv) > 0 {
		b.WriteString("    environment:\n")
		keys := make([]string, 0, len(appEnv))
		for k := range appEnv {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "      %s: \"%s\"\n", k, appEnv[k])
		}
	}
	if len(appVolumes) > 0 {
		b.WriteString("    volumes:\n")
		for _, v := range appVolumes {
			fmt.Fprintf(&b, "      - %s\n", v)
		}
	}
	fmt.Fprintf(&b, "  db:\n    image: %s\n    restart: unless-stopped\n", dbImage)
	if len(dbEnv) > 0 {
		b.WriteString("    environment:\n")
		keys := make([]string, 0, len(dbEnv))
		for k := range dbEnv {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "      %s: %s\n", k, yamlQuote(dbEnv[k]))
		}
	}
	fmt.Fprintf(&b, "    volumes:\n      - %s\n", dbVolume)
	// Named volumes only — no host bind mounts, no privileged, no
	// host networking (also enforced by validateComposeYAML).
	seen := map[string]bool{}
	b.WriteString("volumes:\n")
	for _, v := range append(append([]string{}, appVolumes...), dbVolume) {
		name := strings.SplitN(v, ":", 2)[0]
		if !seen[name] {
			seen[name] = true
			fmt.Fprintf(&b, "  %s:\n", name)
		}
	}
	return b.String()
}

func dockerCatalog() []catalogApp {
	simple := func(image string, port int, public bool, env func(user, pass, publicURL string) map[string]string,
		volumes []string, command string) func(string, int, string, string, string, string) string {
		return func(name string, hostPort int, user, pass, dbPass, publicURL string) string {
			var e map[string]string
			if env != nil {
				e = env(user, pass, publicURL)
			}
			yaml := catalogCompose(image, hostPort, port, public, e, volumes, command)
			if len(volumes) > 0 {
				yaml += "volumes:\n"
				for _, v := range volumes {
					yaml += "  " + strings.SplitN(v, ":", 2)[0] + ":\n"
				}
			}
			return yaml
		}
	}
	return []catalogApp{
		{ID: "wordpress", Name: "WordPress", Icon: "wordpress", Category: "CMS",
			Description: "WordPress + MariaDB in Docker, ready to publish.",
			Image:       "wordpress:latest", ContainerPort: 80, NeedsDB: true, Username: "admin",
			Warning: "Uses ~512 MB RAM with its database. Finish the WordPress setup in the browser with the username/password shown once.",
			compose: func(name string, hostPort int, user, pass, dbPass, publicURL string) string {
				return catalogWithDB("wordpress:latest", hostPort, 80, true,
					map[string]string{"WORDPRESS_DB_HOST": "db", "WORDPRESS_DB_USER": "wordpress",
						"WORDPRESS_DB_PASSWORD": dbPass, "WORDPRESS_DB_NAME": "wordpress"},
					[]string{"wp-content:/var/www/html/wp-content"},
					"mariadb:11",
					map[string]string{"MARIADB_DATABASE": "wordpress", "MARIADB_USER": "wordpress",
						"MARIADB_PASSWORD": dbPass, "MARIADB_RANDOM_ROOT_PASSWORD": "1"},
					"db-data:/var/lib/mysql")
			}},
		{ID: "mysql", Name: "MySQL", Icon: "mysql", Category: "Database",
			Description: "MySQL 8 database server in Docker.",
			Image:       "mysql:8", ContainerPort: 3306, NeedsDB: false, Username: "app",
			Warning: "Database port is bound to localhost only — connect from apps on this server or via SSH tunnel.",
			compose: simple("mysql:8", 3306, false, func(user, pass, publicURL string) map[string]string {
				return map[string]string{"MYSQL_DATABASE": "app", "MYSQL_USER": user,
					"MYSQL_PASSWORD": pass, "MYSQL_RANDOM_ROOT_PASSWORD": "1"}
			}, []string{"db-data:/var/lib/mysql"}, "")},
		{ID: "postgresql", Name: "PostgreSQL", Icon: "postgresql", Category: "Database",
			Description: "PostgreSQL 16 database server in Docker.",
			Image:       "postgres:16", ContainerPort: 5432, Username: "app",
			Warning: "Database port is bound to localhost only — connect from apps on this server or via SSH tunnel.",
			compose: simple("postgres:16", 5432, false, func(user, pass, publicURL string) map[string]string {
				return map[string]string{"POSTGRES_DB": "app", "POSTGRES_USER": user,
					"POSTGRES_PASSWORD": pass}
			}, []string{"db-data:/var/lib/postgresql/data"}, "")},
		{ID: "redis", Name: "Redis", Icon: "redis", Category: "Cache",
			Description: "Redis 7 cache/queue store with password auth.",
			Image:       "redis:7-alpine", ContainerPort: 6379, Username: "default",
			Warning: "Bound to localhost only. Use the password shown once (AUTH).",
			compose: func(name string, hostPort int, user, pass, dbPass, publicURL string) string {
				// Pasted username (rc23) becomes a real Redis ACL
				// user; the default user keeps --requirepass.
				args := []string{"redis-server", "--appendonly", "yes", "--requirepass", pass}
				if user != "" && user != "default" {
					args = append(args, "--user", user, "on", ">"+pass, "allchannels", "+@all")
				}
				quoted := make([]string, len(args))
				for i, a := range args {
					var buf bytes.Buffer
					enc := json.NewEncoder(&buf)
					enc.SetEscapeHTML(false)
					_ = enc.Encode(a)
					// $$ escapes Compose interpolation (see yamlQuote).
					quoted[i] = strings.ReplaceAll(strings.TrimSpace(buf.String()), "$", "$$")
				}
				return catalogCompose("redis:7-alpine", hostPort, 6379, false, nil,
					[]string{"redis-data:/data"},
					"["+strings.Join(quoted, ", ")+"]") +
					"volumes:\n  redis-data:\n"
			}},
		{ID: "nginx", Name: "Nginx", Icon: "nginx", Category: "Web",
			Description: "Plain Nginx web server container.",
			Image:       "nginx:alpine", ContainerPort: 80, Username: "",
			Warning: "Serves the default Nginx page until you add your own content/config.",
			compose: simple("nginx:alpine", 80, true, nil, nil, "")},
		{ID: "nextcloud", Name: "Nextcloud", Icon: "nextcloud", Category: "Files",
			Description: "Your own files, calendar and contacts cloud.",
			Image:       "nextcloud:latest", ContainerPort: 80, Username: "admin",
			Warning: "Uses ~512 MB–1 GB RAM. Admin account is created from the credentials shown once.",
			compose: simple("nextcloud:latest", 80, true, func(user, pass, publicURL string) map[string]string {
				return mergeCatalogEnv(map[string]string{"NEXTCLOUD_ADMIN_USER": user,
					"NEXTCLOUD_ADMIN_PASSWORD": pass}, catalogPublicEnv("nextcloud", publicURL))
			}, []string{"nextcloud-data:/var/www/html"}, "")},
		{ID: "ghost", Name: "Ghost", Icon: "ghost", Category: "CMS",
			Description: "Modern publishing platform for blogs.",
			Image:       "ghost:latest", ContainerPort: 2368, Username: "admin",
			Warning: "Create the owner account on first visit (/ghost) — use the password shown once.",
			compose: simple("ghost:latest", 2368, true, func(user, pass, publicURL string) map[string]string {
				return mergeCatalogEnv(map[string]string{"NODE_ENV": "production"},
					catalogPublicEnv("ghost", publicURL))
			}, []string{"ghost-content:/var/lib/ghost/content"}, "")},
		{ID: "matomo", Name: "Matomo", Icon: "matomo", Category: "Analytics",
			Description: "Privacy-friendly web analytics + MariaDB.",
			Image:       "matomo:latest", ContainerPort: 80, NeedsDB: true, Username: "admin",
			Warning: "Uses ~512 MB RAM with its database. Database host is \"db\" in the setup wizard; create the admin with the password shown once.",
			compose: func(name string, hostPort int, user, pass, dbPass, publicURL string) string {
				return catalogWithDB("matomo:latest", hostPort, 80, true,
					map[string]string{"MATOMO_DATABASE_HOST": "db", "MATOMO_DATABASE_USERNAME": "matomo",
						"MATOMO_DATABASE_PASSWORD": dbPass, "MATOMO_DATABASE_DBNAME": "matomo"},
					[]string{"matomo-data:/var/www/html"},
					"mariadb:11",
					map[string]string{"MARIADB_DATABASE": "matomo", "MARIADB_USER": "matomo",
						"MARIADB_PASSWORD": dbPass, "MARIADB_RANDOM_ROOT_PASSWORD": "1"},
					"db-data:/var/lib/mysql")
			}},
		{ID: "phpmyadmin", Name: "phpMyAdmin", Icon: "phpmyadmin", Category: "Database",
			Description: "Manage MariaDB/MySQL in the browser (Docker).",
			Image:       "phpmyadmin:latest", ContainerPort: 80, Username: "",
			Warning: "Sign in with a database username/password. Server field: host.docker.internal for databases on this host.",
			compose: func(name string, hostPort int, user, pass, dbPass, publicURL string) string {
				yaml := catalogCompose("phpmyadmin:latest", hostPort, 80, true,
					map[string]string{"PMA_ARBITRARY": "1"}, nil, "")
				// Allow reaching MariaDB on the host without host networking.
				return yaml + "    extra_hosts:\n      - \"host.docker.internal:host-gateway\"\n"
			}},
		{ID: "uptime-kuma", Name: "Uptime Kuma", Icon: "uptime-kuma", Category: "Monitoring",
			Description: "Self-hosted uptime monitoring with status pages.",
			Image:       "louislam/uptime-kuma:1", ContainerPort: 3001, Username: "admin",
			Warning: "Create the admin account on first visit — use the password shown once.",
			compose: simple("louislam/uptime-kuma:1", 3001, true, nil,
				[]string{"kuma-data:/app/data"}, "")},
		{ID: "n8n", Name: "n8n", Icon: "n8n", Category: "Automation",
			Description: "Workflow automation (n8n) in Docker.",
			Image:       "n8nio/n8n:latest", ContainerPort: 5678, Username: "admin",
			Warning: "Uses ~512 MB RAM. Create the owner account on first visit — use the password shown once.",
			compose: simple("n8nio/n8n:latest", 5678, true, func(user, pass, publicURL string) map[string]string {
				return catalogPublicEnv("n8n", publicURL)
			}, []string{"n8n-data:/home/node/.n8n"}, "")},
		{ID: "vaultwarden", Name: "Vaultwarden", Icon: "vaultwarden", Category: "Security",
			Description: "Self-hosted Bitwarden-compatible password vault.",
			Image:       "vaultwarden/server:latest", ContainerPort: 80, Username: "admin",
			Warning: "The password shown once is the ADMIN_TOKEN for /admin. Put HTTPS in front before real use.",
			compose: simple("vaultwarden/server:latest", 80, true, func(user, pass, publicURL string) map[string]string {
				return mergeCatalogEnv(map[string]string{"ADMIN_TOKEN": pass, "SIGNUPS_ALLOWED": "false"},
					catalogPublicEnv("vaultwarden", publicURL))
			}, []string{"vault-data:/data"}, "")},
	}
}

func (a *app) handleDockerCatalog(w http.ResponseWriter, r *http.Request) {
	var out []map[string]any
	for _, app := range dockerCatalog() {
		out = append(out, map[string]any{
			"id": app.ID, "name": app.Name, "description": app.Description,
			"icon": app.Icon, "category": app.Category, "image": app.Image,
			"default_port": app.ContainerPort, "port": app.ContainerPort,
			"needs_db": app.NeedsDB, "resource_warning": app.Warning,
			"warning": app.Warning, "status": "ready",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out, "catalog": out, "total": len(out)})
}

// freeCatalogPort picks a random high port not used by a recorded
// catalog stack. HTTP apps publish it publicly; TCP apps bind it to
// localhost only (see catalogCompose).
func (a *app) freeCatalogPort() int {
	used := map[int]bool{}
	for _, rec := range a.store.Resources("docker_stacks") {
		used[int(fieldInt(rec, "port"))] = true
	}
	for i := 0; i < 100; i++ {
		b := make([]byte, 2)
		_, _ = rand.Read(b)
		port := 20000 + (int(b[0])<<8|int(b[1]))%25000
		if used[port] {
			continue
		}
		// HTTP apps publish this port publicly: skip ports another
		// service already listens on (best-effort; compose up is
		// still the final arbiter).
		ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
		if err != nil {
			continue
		}
		_ = ln.Close()
		return port
	}
	return 0
}

func (a *app) handleDockerCatalogInstall(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	var app *catalogApp
	for _, c := range dockerCatalog() {
		if c.ID == id {
			cc := c
			app = &cc
			break
		}
	}
	if app == nil {
		writeError(w, r, http.StatusNotFound, "not_found", "Unknown catalog app "+id)
		return
	}
	body := readJSONBody(r)
	name := strings.ToLower(strings.TrimSpace(bodyStr(body, "name", "instance_name")))
	if name == "" {
		name = app.ID + "-" + randomTokenHex(3)
	}
	if !stackNameRe.MatchString(name) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"Instance name must be lowercase letters/numbers/-/_ (max 64 chars), e.g. my-"+app.ID)
		return
	}
	for _, rec := range a.store.Resources("docker_stacks") {
		if fieldStr(rec, "name") == name {
			writeError(w, r, http.StatusConflict, "conflict",
				"A stack named "+name+" already exists — choose another instance name")
			return
		}
	}
	port := a.freeCatalogPort()
	if port == 0 {
		writeError(w, r, http.StatusServiceUnavailable, "no_port", "Could not allocate a free port; try again")
		return
	}
	user := app.Username
	pass := randomPassword()
	dbPass := randomPassword()
	accessType := catalogAccessType(app.ID)
	publicURL := ""
	if accessType == "http" {
		publicURL = a.catalogPublicURL(port)
	}
	yaml := app.compose(name, port, user, pass, dbPass, publicURL)
	if err := validateComposeYAML(yaml); err != nil {
		writeError(w, r, http.StatusInternalServerError, "catalog_invalid",
			"Generated compose file failed panel safety validation: "+err.Error())
		return
	}
	if err := a.createStack(r.Context(), name, yaml); err != nil {
		// Record ownership when files were kept, so the owner can
		// remove the failed stack from the panel.
		if _, statErr := os.Stat(filepath.Join(dockerStackRoot(), name)); statErr == nil {
			a.store.CreateResource("docker_stacks", Resource{
				OrganizationID: actor.OrganizationID, OwnerID: actor.ID,
				Fields: map[string]any{"name": name, "catalog_id": app.ID,
					"port": int64(port), "status": "failed", "source": "catalog"}})
		}
		a.job(actor.OrganizationID, "docker.catalog.install", name, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "provision_failed",
			"Installing "+app.Name+" failed: "+err.Error())
		return
	}
	accessURL := publicURL
	proxyURL := ""
	if accessType == "http" {
		proxyURL = appProxyURL(name)
		if accessURL == "" {
			accessURL = proxyURL
		}
	}
	rec := a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: actor.ID,
		Fields: map[string]any{"name": name, "catalog_id": app.ID,
			"port": int64(port), "status": "running", "source": "catalog",
			"url": accessURL, "access_url": accessURL, "proxy_url": proxyURL,
			"access_type": accessType, "public_bind": accessType == "http",
			"health": "starting", "access_ready": false}})
	if accessType == "http" {
		_ = a.ensureCatalogPortOpen(r.Context(), rec.ID, port)
		_ = a.writeAppProxy(r.Context(), name, port, false)
	}
	a.job(actor.OrganizationID, "docker.catalog.install", name, "succeeded",
		app.Name+" installed as stack "+name)
	accessURLField := accessURL
	if accessType != "http" {
		accessURLField = fmt.Sprintf("http://127.0.0.1:%d/", port)
	}
	access := map[string]any{
		"url": accessURLField, "access_url": accessURL, "proxy_url": proxyURL,
		"local_url": fmt.Sprintf("http://127.0.0.1:%d/", port),
		"username":  user, "password_once": pass, "port": port,
		"access_type": accessType, "public_bind": accessType == "http",
		"health": "starting", "access_ready": false,
		"login_hint": catalogLoginHint(app.ID),
	}
	if accessType == "http" {
		access["note"] = "Open " + accessURL + " (direct public port on this server). " +
			catalogLoginHint(app.ID)
	} else {
		access["note"] = "Bound to localhost on this server only. Connect from this server or via an SSH tunnel " +
			"(ssh -L " + strconv.Itoa(port) + ":127.0.0.1:" + strconv.Itoa(port) + " root@SERVER_IP). " + app.Warning
	}
	if user == "" {
		access["password_once"] = ""
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok": true,
		"data": map[string]any{"name": name, "project": name, "catalog_id": app.ID,
			"stack": publicResource(rec), "access": access},
		"access": access, "access_url": accessURL,
		"message": app.Name + " installed as stack " + name +
			". Save the password now — it is shown only once.",
	})
}

// Owner-scoped stack list/actions: admins/resellers keep the rc2
// behaviour; customers only see and control stacks they installed
// (recorded in the docker_stacks collection).
func (a *app) ownedStackNames(actor *User) map[string]bool {
	out := map[string]bool{}
	for _, rec := range a.store.Resources("docker_stacks") {
		if a.canAccessOwner(actor, rec.OrganizationID, rec.OwnerID) {
			out[fieldStr(rec, "name")] = true
		}
	}
	return out
}

func (a *app) handleDockerStacksRC6(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	if actor.Role != RoleCustomer {
		a.handleDockerStacks(w, r)
		return
	}
	owned := a.ownedStackNames(actor)
	prov := a.prov
	if prov == nil {
		prov = NewProvisioner(provConfigFromEnv())
	}
	containers, _, _, err := prov.DockerList(r.Context())
	if err != nil {
		stacks := []map[string]any{}
		for name := range owned {
			stacks = append(stacks, map[string]any{"name": name, "project": name,
				"source": "panel", "status": "not_created", "containers": []any{}})
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"installed": false, "error": err.Error(), "stacks": stacks,
			"hint": "Docker is not available on this server yet — ask your host to install it (install.sh --with-docker)."}})
		return
	}
	var stacks []DockerStack
	for _, s := range groupStacks(containers) {
		if owned[s.Name] {
			stacks = append(stacks, s)
		}
	}
	if stacks == nil {
		stacks = []DockerStack{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"installed": true, "stacks": stacks}})
}

func (a *app) handleDockerStackActionRC6(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor := userFrom(r.Context())
		name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
		if actor.Role == RoleCustomer && !a.ownedStackNames(actor)[name] {
			writeError(w, r, http.StatusNotFound, "not_found", "Stack not found")
			return
		}
		cw, out := runCaptured(a.handleDockerStackAction(action), w, r)
		if out != nil && cw.status == http.StatusOK && action != "remove" {
			// Keep health/access_ready honest across stop/start so
			// the UI does not offer Open for a stopped/starting app.
			health, ready := "starting", false
			if action == "stop" {
				health = "stopped"
			}
			for _, rec := range a.store.Resources("docker_stacks") {
				if fieldStr(rec, "name") == name &&
					a.canAccessOwner(actor, rec.OrganizationID, rec.OwnerID) {
					a.store.UpdateResource("docker_stacks", rec.ID, map[string]any{
						"health": health, "access_ready": ready})
				}
			}
		}
		if out != nil && cw.status == http.StatusOK && action == "remove" {
			for _, rec := range a.store.Resources("docker_stacks") {
				if fieldStr(rec, "name") == name &&
					a.canAccessOwner(actor, rec.OrganizationID, rec.OwnerID) {
					a.store.DeleteResource("docker_stacks", rec.ID)
				}
			}
		}
		flushCaptured(w, cw, out)
	}
}

// --- 5. Databases -------------------------------------------------------------

func (a *app) phpMyAdminInfo() map[string]any {
	installed := false
	status := "not_installed"
	pmaURL := strings.TrimSuffix(getenv("LIRA_PHPMYADMIN_URL"), "/")
	if pmaURL != "" {
		installed, status = true, "installed"
	} else {
		for _, dir := range []string{
			envOr("LIRA_PHPMYADMIN_DIR", "/usr/share/phpmyadmin"),
			"/var/www/phpmyadmin", "/usr/share/webapps/phpMyAdmin",
		} {
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				installed, status = true, "installed"
				break
			}
		}
		if a.store.Setting("phpmyadmin.installed") == "1" {
			installed, status = true, "installed"
		}
		if host := a.store.Setting("panel_hostname"); host != "" {
			scheme := "http"
			if a.store.Setting("panel_https") == "1" {
				scheme = "https"
			}
			pmaURL = scheme + "://" + host + "/phpmyadmin"
		} else {
			pmaURL = "/phpmyadmin"
		}
	}
	note := "Sign in with the database username + password."
	instructions := ""
	if !installed {
		note = "phpMyAdmin is not installed on this server yet."
		instructions = "Install it with: curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-phpmyadmin " +
			"(or set LIRA_PHPMYADMIN_URL to an existing phpMyAdmin). " +
			"Until then use Export/Import and the password/privileges tools here."
	}
	return map[string]any{
		"installed": installed, "url": pmaURL, "phpmyadmin_url": pmaURL,
		"status": status, "note": note, "instructions": instructions,
	}
}

func (a *app) databaseWithExtras(rec Resource) Resource {
	out := publicResource(rec)
	if _, ok := out.Fields["privileges"]; !ok {
		out.Fields["privileges"] = []string{"ALL PRIVILEGES"}
	}
	if _, ok := out.Fields["display_name"]; !ok {
		out.Fields["display_name"] = fieldStr(out, "name")
	}
	if _, ok := out.Fields["username"]; !ok {
		out.Fields["username"] = ""
	}
	out.Fields["phpmyadmin_url"] = a.phpMyAdminInfo()["url"]
	return out
}

func (a *app) handleListDatabasesRC6(w http.ResponseWriter, r *http.Request) {
	var out []Resource
	for _, rec := range a.visibleResources(userFrom(r.Context()), "databases") {
		out = append(out, a.databaseWithExtras(rec))
	}
	listResponse(w, r, out)
}

func (a *app) databaseForActor(w http.ResponseWriter, r *http.Request) (*Resource, bool) {
	return a.resourceForActor(w, r, "databases", r.PathValue("id"))
}

func (a *app) handleGetDatabaseRC6(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.databaseForActor(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": a.databaseWithExtras(*rec)})
}

func (a *app) handlePHPMyAdminStatus(w http.ResponseWriter, r *http.Request) {
	info := a.phpMyAdminInfo()
	writeJSON(w, http.StatusOK, map[string]any{"data": info,
		"installed": info["installed"], "url": info["url"],
		"status": info["status"], "note": info["note"],
		"instructions": info["instructions"]})
}

// phpMyAdmin sign-on token: HMAC-signed, 5-minute, single-use
// (nonce recorded hashed, consumed by the verify endpoint a
// phpMyAdmin signon script calls). The panel never stores database
// passwords, so the token identifies the database/user; phpMyAdmin
// still asks for the database password unless the installer wires
// its signon script to the verify endpoint.
func (a *app) pmaSignonSecret() string {
	if v := getenv("LIRA_PHPMYADMIN_SIGNON_SECRET"); v != "" {
		return v
	}
	if v := a.store.Setting("phpmyadmin.signon_secret"); v != "" {
		return v
	}
	secret := randomTokenHex(32)
	a.store.SetSetting("phpmyadmin.signon_secret", secret)
	return secret
}

func (a *app) handlePHPMyAdminToken(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.databaseForActor(w, r)
	if !ok {
		return
	}
	info := a.phpMyAdminInfo()
	if info["installed"] != true {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok": false, "installed": false, "status": "not_installed",
			"url": info["url"], "instructions": info["instructions"],
			"error": map[string]any{"code": "not_installed",
				"message":    "phpMyAdmin is not installed on this server yet. " + info["instructions"].(string),
				"request_id": requestIDFrom(r.Context())},
		})
		return
	}
	actor := userFrom(r.Context())
	nonce := randomTokenHex(16)
	exp := time.Now().Add(5 * time.Minute).Unix()
	payload, _ := json.Marshal(map[string]any{
		"db_id": rec.ID, "database": fieldStr(*rec, "name"),
		"username": fieldStr(*rec, "username"), "owner_id": actor.ID,
		"exp": exp, "nonce": nonce,
	})
	mac := hmac.New(sha256.New, []byte(a.pmaSignonSecret()))
	mac.Write(payload)
	token := base64.RawURLEncoding.EncodeToString(payload) + "." +
		base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	nonceHash := sha256.Sum256([]byte(nonce))
	a.store.CreateResource("phpmyadmin_tokens", Resource{
		OrganizationID: rec.OrganizationID, OwnerID: actor.ID,
		Fields: map[string]any{"nonce_hash": hex.EncodeToString(nonceHash[:]),
			"database_id": rec.ID, "expires_at": exp, "used": false}})
	base, _ := info["url"].(string)
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	tokenURL := base + sep + "lira_token=" + url.QueryEscape(token) +
		"&db=" + url.QueryEscape(fieldStr(*rec, "name"))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "installed": true,
		"data": map[string]any{"url": tokenURL, "token": token,
			"database": fieldStr(*rec, "name"), "username": fieldStr(*rec, "username"),
			"expires_at": time.Unix(exp, 0).UTC().Format(time.RFC3339)},
		"url": tokenURL, "token": token,
		"expires_at": time.Unix(exp, 0).UTC().Format(time.RFC3339),
		"note":       "One-time sign-on link, valid 5 minutes. If phpMyAdmin asks, sign in with the database username + password (the panel never stores database passwords).",
	})
}

// handlePHPMyAdminVerify consumes a sign-on token exactly once.
// Called by the phpMyAdmin signon script (token-authenticated, no
// panel session). Returns the database/username the token was for.
func (a *app) handlePHPMyAdminVerify(w http.ResponseWriter, r *http.Request) {
	body := readJSONBody(r)
	token := bodyStr(body, "token")
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		writeError(w, r, http.StatusBadRequest, "validation", "token is required")
		return
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", "Malformed token")
		return
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", "Malformed token")
		return
	}
	mac := hmac.New(sha256.New, []byte(a.pmaSignonSecret()))
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		writeError(w, r, http.StatusUnauthorized, "invalid_token", "Invalid sign-on token")
		return
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", "Malformed token")
		return
	}
	if exp, _ := claims["exp"].(float64); time.Now().Unix() > int64(exp) {
		writeError(w, r, http.StatusUnauthorized, "token_expired", "Sign-on token expired — request a new link from the panel")
		return
	}
	nonce, _ := claims["nonce"].(string)
	nonceHash := sha256.Sum256([]byte(nonce))
	hashHex := hex.EncodeToString(nonceHash[:])
	for _, rec := range a.store.Resources("phpmyadmin_tokens") {
		if fieldStr(rec, "nonce_hash") == hashHex {
			if fieldBool(rec, "used") {
				writeError(w, r, http.StatusUnauthorized, "token_used", "Sign-on token was already used — request a new link from the panel")
				return
			}
			a.store.UpdateResource("phpmyadmin_tokens", rec.ID, map[string]any{"used": true})
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
				"database": claims["database"], "username": claims["username"],
				"database_id": claims["db_id"], "owner_id": claims["owner_id"]}})
			return
		}
	}
	writeError(w, r, http.StatusUnauthorized, "invalid_token", "Unknown sign-on token")
}

// runSQL runs SQL via the mysql client stdin (arg array, no shell).
func (a *app) runSQL(ctx context.Context, sql string) (string, error) {
	return a.prov.run(ctx, sql, a.prov.cfg.MysqlBin, "-uroot")
}

func (a *app) handleDatabasePassword(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.databaseForActor(w, r)
	if !ok {
		return
	}
	body := readJSONBody(r)
	password := bodyStr(body, "password", "new_password")
	generated := false
	if password == "" {
		password = randomPassword()
		generated = true
	}
	if len(password) < 8 {
		writeError(w, r, http.StatusBadRequest, "validation", "Database password must be at least 8 characters")
		return
	}
	username := fieldStr(*rec, "username")
	if !validIdent(username) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"This database record has no valid username to change the password for")
		return
	}
	note := "Password changed. Update apps using this database user (e.g. wp-config.php)."
	if a.prov != nil {
		sql := fmt.Sprintf("ALTER USER %s@'localhost' IDENTIFIED BY %s;\nFLUSH PRIVILEGES;\n",
			sqlQuote(username), sqlQuote(password))
		if _, err := a.runSQL(r.Context(), sql); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed",
				"MariaDB password change failed: "+err.Error())
			return
		}
	} else {
		note = "Demo mode: password generated and shown once, but no MariaDB user was changed. " + note
	}
	a.job(rec.OrganizationID, "database.password", fieldStr(*rec, "name"), "succeeded",
		"Database user password changed")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "data": a.databaseWithExtras(*rec),
		"password_once": password, "generated": generated,
		"username": username, "database": fieldStr(*rec, "name"),
		"message": note + " Save the password now — it is shown only once.",
	})
}

var dbPrivilegeAllowlist = map[string]bool{
	"SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true,
	"CREATE": true, "DROP": true, "INDEX": true, "ALTER": true,
	"REFERENCES": true, "CREATE TEMPORARY TABLES": true,
	"LOCK TABLES": true, "EXECUTE": true, "CREATE VIEW": true,
	"SHOW VIEW": true, "CREATE ROUTINE": true, "ALTER ROUTINE": true,
	"EVENT": true, "TRIGGER": true, "ALL PRIVILEGES": true,
}

// stringList accepts a JSON array or a comma/space separated string.
type stringList []string

func (s *stringList) UnmarshalJSON(data []byte) error {
	var arr []string
	if err := json.Unmarshal(data, &arr); err == nil {
		*s = arr
		return nil
	}
	var str string
	if err := json.Unmarshal(data, &str); err != nil {
		return err
	}
	for _, part := range strings.FieldsFunc(str, func(r rune) bool {
		return r == ',' || r == ';'
	}) {
		if p := strings.TrimSpace(part); p != "" {
			*s = append(*s, p)
		}
	}
	return nil
}

func (a *app) handleDatabasePrivileges(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.databaseForActor(w, r)
	if !ok {
		return
	}
	var body struct {
		Privileges stringList `json:"privileges"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	var privs []string
	seen := map[string]bool{}
	for _, p := range body.Privileges {
		norm := strings.ToUpper(strings.Join(strings.Fields(
			strings.ReplaceAll(p, "_", " ")), " "))
		if norm == "ALL" {
			norm = "ALL PRIVILEGES"
		}
		if !dbPrivilegeAllowlist[norm] {
			writeError(w, r, http.StatusBadRequest, "validation",
				"Privilege "+p+" is not allowed. Allowed: SELECT, INSERT, UPDATE, DELETE, CREATE, DROP, INDEX, ALTER, REFERENCES, CREATE TEMPORARY TABLES, LOCK TABLES, EXECUTE, CREATE VIEW, SHOW VIEW, CREATE ROUTINE, ALTER ROUTINE, EVENT, TRIGGER, ALL PRIVILEGES")
			return
		}
		if !seen[norm] {
			seen[norm] = true
			privs = append(privs, norm)
		}
	}
	if privs == nil {
		privs = []string{}
	}
	name, username := fieldStr(*rec, "name"), fieldStr(*rec, "username")
	if !validIdent(name) || !validIdent(username) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"This database record has no valid name/username for privilege changes")
		return
	}
	note := "Privileges updated."
	if a.prov != nil {
		var sql strings.Builder
		fmt.Fprintf(&sql, "REVOKE ALL PRIVILEGES ON `%s`.* FROM %s@'localhost';\n",
			name, sqlQuote(username))
		if len(privs) > 0 {
			fmt.Fprintf(&sql, "GRANT %s ON `%s`.* TO %s@'localhost';\n",
				strings.Join(privs, ", "), name, sqlQuote(username))
		}
		sql.WriteString("FLUSH PRIVILEGES;\n")
		if _, err := a.runSQL(r.Context(), sql.String()); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed",
				"MariaDB privilege change failed: "+err.Error())
			return
		}
	} else {
		note = "Demo mode: privileges recorded only, no MariaDB GRANT was run."
	}
	updated, _ := a.store.UpdateResource("databases", rec.ID,
		map[string]any{"privileges": privs})
	a.job(rec.OrganizationID, "database.privileges", name, "succeeded",
		"Privileges set to "+strings.Join(privs, ", "))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "data": a.databaseWithExtras(*updated),
		"privileges": privs, "message": note})
}

// handlePatchDatabaseRC6 renames a database (real rename: dump →
// create new → import → grant → drop old, with rollback) and/or its
// user (RENAME USER), or updates the display label. Demo mode
// records the rename only and says so.
func (a *app) handlePatchDatabaseRC6(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.databaseForActor(w, r)
	if !ok {
		return
	}
	body := readJSONBody(r)
	oldName, oldUser := fieldStr(*rec, "name"), fieldStr(*rec, "username")
	newName := strings.ToLower(bodyStr(body, "name", "new_name"))
	newUser := strings.ToLower(bodyStr(body, "username", "new_username"))
	display := bodyStr(body, "display_name", "label")
	patch := map[string]any{}
	if display != "" {
		if len(display) > 120 {
			writeError(w, r, http.StatusBadRequest, "validation", "display_name is too long (max 120 chars)")
			return
		}
		patch["display_name"] = display
	}
	renameDB := newName != "" && newName != oldName
	renameUser := newUser != "" && newUser != oldUser
	if renameDB {
		if !validIdent(newName) {
			writeError(w, r, http.StatusBadRequest, "validation",
				"database name must be lowercase letters/numbers/underscore, start with a letter, 3-64 chars")
			return
		}
		for _, other := range a.store.Resources("databases") {
			if other.ID != rec.ID && fieldStr(other, "name") == newName {
				writeError(w, r, http.StatusConflict, "conflict",
					"database "+newName+" already exists in the panel")
				return
			}
		}
	}
	if renameUser && !validIdent(newUser) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"username must be lowercase letters/numbers/underscore, start with a letter, 3-64 chars")
		return
	}
	if !renameDB && !renameUser && display == "" {
		writeError(w, r, http.StatusBadRequest, "validation",
			"Nothing to update: send name, username and/or display_name")
		return
	}
	note := "Database updated."
	if a.prov != nil && (renameDB || renameUser) {
		if !validIdent(oldName) || !validIdent(oldUser) {
			writeError(w, r, http.StatusBadRequest, "validation",
				"This database record has no valid name/username to rename")
			return
		}
		effectiveUser := oldUser
		if renameDB {
			if err := a.renameDatabaseReal(r.Context(), oldName, newName, oldUser); err != nil {
				writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
				return
			}
			patch["name"] = newName
			note = "Database renamed from " + oldName + " to " + newName +
				" (dumped, recreated, verified by import, old database dropped). Update apps using the old name."
		}
		if renameUser {
			sql := fmt.Sprintf("RENAME USER %s@'localhost' TO %s@'localhost';\nFLUSH PRIVILEGES;\n",
				sqlQuote(effectiveUser), sqlQuote(newUser))
			if _, err := a.runSQL(r.Context(), sql); err != nil {
				writeError(w, r, http.StatusBadGateway, "provision_failed",
					"MariaDB user rename failed (database rename, if any, already applied): "+err.Error())
				if len(patch) > 0 {
					a.store.UpdateResource("databases", rec.ID, patch)
				}
				return
			}
			patch["username"] = newUser
			note += " User renamed to " + newUser + " (password unchanged)."
		}
	} else {
		if renameDB {
			patch["name"] = newName
		}
		if renameUser {
			patch["username"] = newUser
		}
		if a.prov == nil && (renameDB || renameUser) {
			note = "Demo mode: rename recorded only, no MariaDB database was moved."
		}
	}
	updated, _ := a.store.UpdateResource("databases", rec.ID, patch)
	a.job(rec.OrganizationID, "database.rename", oldName, "succeeded", note)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "data": a.databaseWithExtras(*updated), "message": note})
}

// renameDatabaseReal moves a database via dump/import. The old
// database is dropped only after the import into the new one
// succeeds; on failure the new database is dropped and the old one
// is left untouched.
func (a *app) renameDatabaseReal(ctx context.Context, oldName, newName, username string) error {
	dump, err := a.prov.run(ctx, "", a.prov.cfg.MysqldumpBin,
		"--single-transaction", "--routines", "--events", "--no-create-db", oldName)
	if err != nil {
		return fmt.Errorf("rename aborted, %s untouched: mysqldump failed: %w", oldName, err)
	}
	if len(dump) > 64<<20 {
		return fmt.Errorf("rename aborted, %s untouched: dump is larger than 64 MiB — rename large databases manually during a maintenance window", oldName)
	}
	create := fmt.Sprintf("CREATE DATABASE `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;\n", newName)
	if _, err := a.runSQL(ctx, create); err != nil {
		return fmt.Errorf("rename aborted, %s untouched: create %s failed: %w", oldName, newName, err)
	}
	if _, err := a.prov.run(ctx, dump, a.prov.cfg.MysqlBin, "-uroot", newName); err != nil {
		_, _ = a.runSQL(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS `%s`;\n", newName))
		return fmt.Errorf("rename aborted, %s untouched: import into %s failed: %w", oldName, newName, err)
	}
	grant := fmt.Sprintf("GRANT ALL PRIVILEGES ON `%s`.* TO %s@'localhost';\nFLUSH PRIVILEGES;\n",
		newName, sqlQuote(username))
	if _, err := a.runSQL(ctx, grant); err != nil {
		return fmt.Errorf("data moved to %s but granting %s failed (old database %s kept): %w",
			newName, username, oldName, err)
	}
	if _, err := a.runSQL(ctx, fmt.Sprintf("DROP DATABASE `%s`;\n", oldName)); err != nil {
		return fmt.Errorf("data moved to %s but dropping old database %s failed: %w",
			newName, oldName, err)
	}
	return nil
}

func (a *app) handleDatabaseExport(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.databaseForActor(w, r)
	if !ok {
		return
	}
	name := fieldStr(*rec, "name")
	if !validIdent(name) {
		writeError(w, r, http.StatusBadRequest, "validation", "Invalid database name on record")
		return
	}
	var dump string
	if a.prov != nil {
		out, err := a.prov.run(r.Context(), "", a.prov.cfg.MysqldumpBin,
			"--single-transaction", "--routines", "--events", name)
		if err != nil {
			writeError(w, r, http.StatusBadGateway, "export_failed",
				"mysqldump failed for "+name+": "+err.Error())
			return
		}
		dump = out
	} else {
		dump = "-- LiraPanel demo export for database `" + name + "`\n" +
			"-- Demo mode: no MariaDB dump was taken. On the real server this file is a full mysqldump.\n"
	}
	a.job(rec.OrganizationID, "database.export", name, "succeeded", "Database exported")
	w.Header().Set("Content-Type", "application/sql")
	w.Header().Set("Content-Disposition",
		"attachment; filename=\""+name+"-"+time.Now().UTC().Format("20060102-150405")+".sql\"")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, dump)
}

var dangerousSQLRe = regexp.MustCompile(`(?i)\b(CREATE\s+USER|DROP\s+USER|GRANT\s|REVOKE\s|DROP\s+DATABASE|CREATE\s+DATABASE|LOAD_FILE\s*\(|INTO\s+(OUTFILE|DUMPFILE)|LOAD\s+DATA\s+INFILE)\b`)

// validateImportSQL rejects statements that escape the target
// database. Ordinary dumps (CREATE TABLE, INSERT, DROP TABLE, …)
// pass. USE is allowed only for the target database.
func validateImportSQL(sql, dbName string) error {
	return validateImportSQLText(sql, dbName)
}
func (a *app) handleDatabaseImport(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.databaseForActor(w, r)
	if !ok {
		return
	}
	name := fieldStr(*rec, "name")
	if !validIdent(name) {
		writeError(w, r, http.StatusBadRequest, "validation", "Invalid database name on record")
		return
	}
	const maxImport = 32 << 20
	var data []byte
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(maxImport); err != nil {
			writeError(w, r, http.StatusBadRequest, "validation",
				"Upload too large or malformed (max 32 MiB): "+err.Error())
			return
		}
		var file io.ReadCloser
		for _, field := range []string{"file", "dump", "sql"} {
			if f, _, err := r.FormFile(field); err == nil {
				file = f
				break
			}
		}
		if file == nil {
			writeError(w, r, http.StatusBadRequest, "validation",
				"No file uploaded (form field \"file\")")
			return
		}
		defer file.Close()
		var err error
		data, err = io.ReadAll(io.LimitReader(file, maxImport+1))
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "validation", err.Error())
			return
		}
	} else {
		var err error
		data, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxImport))
		if err != nil {
			writeError(w, r, http.StatusRequestEntityTooLarge, "too_large",
				"Import is larger than 32 MiB — import large dumps via SSH/mysql directly")
			return
		}
	}
	if len(data) > maxImport {
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_large",
			"Import is larger than 32 MiB — import large dumps via SSH/mysql directly")
		return
	}
	// .sql.gz support.
	if len(data) > 2 && data[0] == 0x1f && data[1] == 0x8b {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "validation", "Invalid gzip file: "+err.Error())
			return
		}
		data, err = io.ReadAll(io.LimitReader(gz, maxImport+1))
		_ = gz.Close()
		if err != nil || len(data) > maxImport {
			writeError(w, r, http.StatusRequestEntityTooLarge, "too_large",
				"Decompressed import is larger than 32 MiB")
			return
		}
	}
	sql := string(data)
	if strings.TrimSpace(sql) == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "Import file is empty")
		return
	}
	if err := validateImportSQL(sql, name); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	note := "Imported into " + name + "."
	if a.prov != nil {
		if _, err := a.prov.run(r.Context(), sql, a.prov.cfg.MysqlBin, "-uroot", name); err != nil {
			a.job(rec.OrganizationID, "database.import", name, "failed", err.Error())
			writeError(w, r, http.StatusBadGateway, "import_failed",
				"MariaDB import into "+name+" failed: "+err.Error())
			return
		}
	} else {
		note = "Demo mode: SQL validated (" + strconv.Itoa(len(data)) +
			" bytes) but not applied — no MariaDB in demo mode."
	}
	a.job(rec.OrganizationID, "database.import", name, "succeeded", note)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "data": a.databaseWithExtras(*rec),
		"bytes": len(data), "message": note})
}

// --- 7. Live rc5 audit fixes: marketplace, monitoring, repair, first login ---

// recordInstalledAppRC6 idempotently records a marketplace install
// for a website (WordPress installed outside the marketplace — e.g.
// website-create or the rc5 live site — must still show as installed).
func (a *app) recordInstalledAppRC6(site *Website, appID, appName, dbName string) Resource {
	for _, res := range a.store.Resources("installed_apps") {
		if fieldStr(res, "website_id") == site.ID && fieldStr(res, "app") == appID {
			return publicResource(res)
		}
	}
	scheme := "http"
	if site.SSL {
		scheme = "https"
	}
	res := a.store.CreateResource("installed_apps", Resource{
		OrganizationID: site.OrganizationID, OwnerID: site.OwnerID,
		Fields: map[string]any{"app": appID, "app_name": appName,
			"website_id": site.ID, "domain": site.Domain, "database": dbName,
			"status": "installed", "url": scheme + "://" + site.Domain,
			"admin_url":    scheme + "://" + site.Domain + "/wp-admin",
			"installed_at": time.Now().UTC().Format(time.RFC3339),
			"source":       "backfill"}})
	return publicResource(res)
}

// siteHasWordPressRC6 detects WordPress from the website flag, a
// wp-config.php in the docroot, or a linked WordPress database.
func (a *app) siteHasWordPressRC6(site *Website) bool {
	if site.WordPress {
		return true
	}
	docroot := site.DocumentRoot
	if a.prov != nil {
		docroot = a.prov.docRoot(site.Domain)
	}
	if docroot != "" {
		if _, err := os.Stat(filepath.Join(docroot, "wp-config.php")); err == nil {
			return true
		}
	}
	for _, res := range a.store.Resources("databases") {
		if fieldStr(res, "website_id") == site.ID && fieldStr(res, "app") == "wordpress" {
			return true
		}
	}
	return false
}

// handleInstalledAppsRC6 backfills installed-app records for
// WordPress websites (rc5 live bug: marketplace/installed was []
// although a WordPress site existed), then lists owner-scoped apps.
func (a *app) handleInstalledAppsRC6(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	for _, site := range a.store.Websites() {
		if !a.canAccessWebsite(actor, site) {
			continue
		}
		s := site
		if a.siteHasWordPressRC6(&s) {
			dbName, _ := wpDBNames(site.Domain)
			for _, res := range a.store.Resources("databases") {
				if fieldStr(res, "website_id") == site.ID && fieldStr(res, "app") == "wordpress" {
					dbName = fieldStr(res, "name")
				}
			}
			a.recordInstalledAppRC6(&s, "wordpress", "WordPress", dbName)
			if !site.WordPress {
				a.store.UpdateWebsite(site.ID, map[string]any{"wordpress": true})
			}
		}
	}
	out := a.visibleResources(actor, "installed_apps")
	writeJSON(w, http.StatusOK, map[string]any{"data": out, "total": len(out)})
}

// handleMonitoringOverviewRC6 fixes counts: domains_total counts
// visible website domains + aliases (rc5 live bug: 0 domains with
// 1 website, because it only counted the legacy "domains"
// collection), websites_total is recomputed owner-scoped.
func (a *app) handleMonitoringOverviewRC6(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	cw, out := runCaptured(a.handleMonitoringOverview, w, r)
	if out == nil {
		flushCaptured(w, cw, out)
		return
	}
	websites, domains := 0, 0
	for _, site := range a.store.Websites() {
		if a.canAccessWebsite(actor, site) {
			websites++
			domains += 1 + len(site.Aliases)
		}
	}
	if data, ok := out["data"].(map[string]any); ok {
		data["websites_total"] = websites
		if legacy, _ := data["domains_total"].(float64); int(legacy) > domains {
			domains = int(legacy)
		}
		data["domains_total"] = domains
	}
	flushCaptured(w, cw, out)
}

// repairWebsiteRC6 backfills everything website-create now does
// automatically, for sites created before rc6: mail domain, DNS zone
// + default records, WordPress installed-app + database records and
// access details (password is never stored, so it cannot be shown
// again — the note says how to reset it). Idempotent.
func (a *app) repairWebsiteRC6(r *http.Request, site *Website) map[string]any {
	result := map[string]any{"website_id": site.ID, "domain": site.Domain}
	if site.Kind == "" || site.Kind == "primary" || site.Kind == "addon" {
		services := a.ensureDomainServicesRC6(r, site.OrganizationID, site.OwnerID, site.Domain)
		result["services"] = services
		result["mail_domain"] = services["mail_domain"]
		result["dns_zone"] = services["dns_zone"]
		result["dns_records"] = services["dns_records"]
	}
	// Root-audit repair: cert issued on disk but never installed into
	// the vhost (no 443 listener, ssl:false). Install existing cert.
	if !site.SSL && a.prov != nil {
		certDir := letsEncryptLiveDir(site.Domain)
		if _, err1 := os.Stat(filepath.Join(certDir, "fullchain.pem")); err1 == nil {
			if _, err2 := os.Stat(filepath.Join(certDir, "privkey.pem")); err2 == nil {
				out, err := a.prov.run(r.Context(), "", a.prov.cfg.CertbotBin,
					"install", "--nginx", "--cert-name", site.Domain,
					"--non-interactive", "--redirect")
				if err == nil {
					a.store.UpdateWebsite(site.ID, map[string]any{"ssl": true})
					site.SSL = true
					result["ssl_repair"] = "existing certificate installed into nginx vhost (443 + redirect)"
				} else {
					result["ssl_repair_error"] = "certificate exists but install failed: " + err.Error() + " " + out
				}
			}
		}
	}
	scheme, sslStatus := "http", "not_issued"
	if site.SSL {
		scheme, sslStatus = "https", "active"
	}
	docroot := site.DocumentRoot
	if a.prov != nil {
		docroot = a.prov.docRoot(site.Domain)
	}
	access := map[string]any{
		"site_url": scheme + "://" + site.Domain, "domain": site.Domain,
		"docroot": docroot, "php_version": site.PHPVersion, "ssl_status": sslStatus,
	}
	if !site.SSL {
		access["https_note"] = "HTTPS is not issued for this website yet, so https://" +
			site.Domain + " will not serve the site. Point DNS to this server, then use Issue SSL on the website."
	}
	if a.siteHasWordPressRC6(site) {
		dbName, dbUser := wpDBNames(site.Domain)
		var dbRec *Resource
		for _, res := range a.store.Resources("databases") {
			if fieldStr(res, "website_id") == site.ID && fieldStr(res, "app") == "wordpress" {
				rr := res
				dbRec = &rr
				dbName, dbUser = fieldStr(res, "name"), fieldStr(res, "username")
				break
			}
		}
		if dbRec == nil {
			// Link an existing unlinked database with the derived
			// name, else create the record so Databases/phpMyAdmin
			// and the marketplace show the WordPress database.
			for _, res := range a.store.Resources("databases") {
				if fieldStr(res, "name") == dbName && fieldStr(res, "website_id") == "" {
					a.store.UpdateResource("databases", res.ID, map[string]any{
						"website_id": site.ID, "app": "wordpress"})
					rr := res
					dbRec = &rr
					break
				}
			}
		}
		if dbRec == nil {
			rec := a.store.CreateResource("databases", Resource{
				OrganizationID: site.OrganizationID, OwnerID: site.OwnerID,
				Fields: map[string]any{"name": dbName, "username": dbUser,
					"engine": "mariadb", "host": "localhost", "status": "active",
					"website_id": site.ID, "app": "wordpress",
					"privileges": []string{"ALL PRIVILEGES"},
					"note":       "Record backfilled by repair; database password is in wp-config.php and is not stored by the panel."}})
			dbRec = &rec
		}
		a.store.UpdateWebsite(site.ID, map[string]any{"wordpress": true})
		result["installed_app"] = a.recordInstalledAppRC6(site, "wordpress", "WordPress", dbName)
		access["wp_admin_url"] = scheme + "://" + site.Domain + "/wp-admin"
		access["wp_username"] = "admin"
		access["database"], access["database_user"] = dbName, dbUser
		access["note"] = "WordPress admin password is not stored by the panel and cannot be shown again. " +
			"Reset it in WordPress (Lost your password) or with: wp user update admin --user_pass=NEW_PASSWORD --path=" + docroot
		result["wordpress"] = map[string]any{"status": "installed",
			"url": access["site_url"], "admin_url": access["wp_admin_url"],
			"database": dbName, "database_user": dbUser}
	}
	result["access"] = access
	if updated, ok := a.store.Website(site.ID); ok {
		result["data"] = updated
	}
	return result
}

func (a *app) handleRepairWebsiteRC6(w http.ResponseWriter, r *http.Request) {
	site, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	result := a.repairWebsiteRC6(r, site)
	a.job(site.OrganizationID, "website.repair", site.Domain, "succeeded",
		"Mail domain, DNS defaults and app records checked/backfilled")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": result["data"],
		"repair": result, "access": result["access"],
		"message": "Repair complete for " + site.Domain +
			": mail domain + default DNS records + app records are in place (existing records were kept)."})
}

// handleSystemRepairRC6 (admin) repairs every website — the upgrade
// path for sites created before rc6.
func (a *app) handleSystemRepairRC6(w http.ResponseWriter, r *http.Request) {
	var results []map[string]any
	for _, site := range a.store.Websites() {
		s := site
		results = append(results, a.repairWebsiteRC6(r, &s))
	}
	if results == nil {
		results = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true,
		"data":    map[string]any{"websites_repaired": len(results), "results": results},
		"message": "Repair/backfill complete for all websites. Existing mail/DNS records were kept; missing defaults were created."})
}

// backfillOnStartupRC6 runs the same repair for all websites after
// an upgrade/startup (non-demo only, called from main in a
// goroutine). Idempotent; failures are logged, never fatal.
func (a *app) backfillOnStartupRC6(ctx context.Context) int {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/system/repair", nil)
	if err != nil {
		return 0
	}
	n := 0
	for _, site := range a.store.Websites() {
		s := site
		func() {
			defer func() { _ = recover() }()
			a.repairWebsiteRC6(req, &s)
			n++
		}()
	}
	// rc10: repair every DNS zone too (zones without a website
	// never went through ensureDomainServicesRC6): syncZone adds
	// missing ns1/ns2 glue before rendering/reloading.
	for _, z := range a.store.Resources("dns_zones") {
		zz := z
		func() {
			defer func() { _ = recover() }()
			_ = a.syncZone(req, &zz)
		}()
	}
	if a.log != nil && n > 0 {
		a.log.Info("rc6 backfill complete", "websites", n)
	}
	return n
}

// First-login security prompt flags. A placeholder admin email
// (admin@example.com from the installer default) must trigger the
// prompt even when must_change_password was stored false.
func placeholderEmail(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	for _, suffix := range []string{"@example.com", "@example.net", "@example.org",
		"@lirapanel.local", "@localhost", ".local"} {
		if strings.HasSuffix(e, suffix) {
			return true
		}
	}
	return e == ""
}

func securityFlagsRC6(u *User) map[string]any {
	mustEmail := placeholderEmail(u.Email)
	mustPassword := u.MustChangePassword ||
		(u.Role == RoleSuperAdmin && mustEmail)
	must2FA := (u.Role == RoleSuperAdmin || u.Role == RoleReseller) && !u.TOTPEnabled
	var reasons []string
	if mustEmail {
		reasons = append(reasons, "Change the placeholder admin email ("+u.Email+") to your real email.")
	}
	if mustPassword {
		reasons = append(reasons, "Change the initial admin password.")
	}
	if must2FA {
		reasons = append(reasons, "Enable two-factor authentication (2FA) for this admin/reseller account.")
	}
	return map[string]any{
		"must_change_email":           mustEmail,
		"must_change_password":        mustPassword,
		"must_enable_2fa":             must2FA,
		"totp_enabled":                u.TOTPEnabled,
		"first_login_security_prompt": mustEmail || mustPassword || must2FA,
		"reasons":                     reasons,
	}
}

func (a *app) handleMeRC6(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	data := publicUser(user)
	data["impersonation"] = a.impersonationInfo(r)
	flags := securityFlagsRC6(user)
	data["security"] = flags
	for k, v := range flags {
		data[k] = v
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

func (a *app) handleLoginRC6(w http.ResponseWriter, r *http.Request) {
	cw, out := runCaptured(a.handleLogin, w, r)
	if out != nil && cw.status == http.StatusOK {
		if userMap, ok := out["user"].(map[string]any); ok {
			if id, _ := userMap["id"].(string); id != "" {
				if u, found := a.store.UserByID(id); found {
					flags := securityFlagsRC6(u)
					userMap["security"] = flags
					for k, v := range flags {
						userMap[k] = v
					}
					out["security"] = flags
					out["must_change_password"] = flags["must_change_password"]
					out["must_change_email"] = flags["must_change_email"]
					out["must_enable_2fa"] = flags["must_enable_2fa"]
				}
			}
		}
	}
	flushCaptured(w, cw, out)
}

// handleChangeEmailRC6 changes the signed-in account's login email
// (first-login prompt: installer placeholder admin@example.com).
// PATCH /accounts/{id} silently ignores email, hence this endpoint.
func (a *app) handleChangeEmailRC6(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	body := readJSONBody(r)
	email := strings.ToLower(bodyStr(body, "email", "new_email"))
	if !emailRe.MatchString(email) {
		writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid email address")
		return
	}
	if placeholderEmail(email) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"Use your real email address, not a placeholder like admin@example.com")
		return
	}
	for _, u := range a.store.Users() {
		if u.ID != actor.ID && strings.EqualFold(u.Email, email) {
			writeError(w, r, http.StatusConflict, "conflict",
				"Another account already uses "+email)
			return
		}
	}
	updated, ok := a.store.UpdateUser(actor.ID, map[string]any{"email": email})
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "Account not found")
		return
	}
	a.recordAudit(actor, "auth.change_email", actor.ID,
		"login email changed to "+email, clientIP(r))
	data := publicUser(updated)
	flags := securityFlagsRC6(updated)
	data["security"] = flags
	for k, v := range flags {
		data[k] = v
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": data,
		"message": "Login email changed to " + email + ". Use it next time you sign in."})
}
