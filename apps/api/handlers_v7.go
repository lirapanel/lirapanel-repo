// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.7.0: email v2 (logs, deliverability, rate limit, webmail config),
// white-label branding, scoped API tokens, sessions, resource usage,
// security v2 (integrity, malware scan, ModSecurity status).

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (a *app) registerV7Routes(mux *http.ServeMux, auth, admin, adminReseller func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/v1/branding", a.handleGetBranding)
	mux.HandleFunc("PUT /api/v1/branding", admin(a.handlePutBranding))
	mux.HandleFunc("GET /api/v1/branding/effective", auth(a.handleEffectiveBranding))
	mux.HandleFunc("PUT /api/v1/branding/reseller", adminReseller(a.handlePutResellerBranding))
	mux.HandleFunc("GET /api/v1/api-tokens", auth(a.handleListAPITokens))
	mux.HandleFunc("POST /api/v1/api-tokens", auth(a.handleCreateAPIToken))
	mux.HandleFunc("DELETE /api/v1/api-tokens/{id}", auth(a.handleDeleteAPIToken))
	mux.HandleFunc("GET /api/v1/auth/sessions", auth(a.handleListSessions))
	mux.HandleFunc("DELETE /api/v1/auth/sessions/{id}", auth(a.handleRevokeSession))
	mux.HandleFunc("POST /api/v1/auth/sessions/revoke-others", auth(a.handleRevokeOtherSessions))
	mux.HandleFunc("GET /api/v1/mail/logs", adminReseller(a.handleMailLogs))
	mux.HandleFunc("GET /api/v1/mail/deliverability", auth(a.handleDeliverability))
	mux.HandleFunc("GET /api/v1/mail/rate-limit", admin(a.handleGetMailRateLimit))
	mux.HandleFunc("PUT /api/v1/mail/rate-limit", admin(a.handlePutMailRateLimit))
	mux.HandleFunc("POST /api/v1/mail/webmail/config", admin(a.handleWebmailConfig))
	mux.HandleFunc("GET /api/v1/mail/webmail", auth(a.handleWebmailRC6))
	mux.HandleFunc("GET /api/v1/resources/usage", auth(a.handleResourceUsage))
	mux.HandleFunc("GET /api/v1/security/integrity", admin(a.handleIntegrity))
	mux.HandleFunc("POST /api/v1/security/malware-scan", auth(a.handleMalwareScan))
	mux.HandleFunc("GET /api/v1/security/modsecurity", admin(a.handleModSecurity))
	mux.HandleFunc("GET /api/v1/security/rspamd", admin(a.handleRspamdStatus))
}

// --- Branding ---

var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type branding struct {
	PanelName    string `json:"panel_name"`
	LogoText     string `json:"logo_text"`
	PrimaryColor string `json:"primary_color"`
	AccentColor  string `json:"accent_color"`
	LoginMessage string `json:"login_message"`
	SupportEmail string `json:"support_email,omitempty"`
	Source       string `json:"source"`
	// PanelVersion is the single API-side version constant, exposed on
	// the public branding endpoint so the login page, sidebar and
	// footer all display the same version as Versions & Updates.
	PanelVersion string `json:"panel_version"`
}

func (a *app) brandingFor(prefix, source string) branding {
	get := func(k, def string) string {
		if v := a.store.Setting(prefix + k); v != "" {
			return v
		}
		return def
	}
	return branding{
		PanelName: get("panel_name", appName()), LogoText: get("logo_text", ""),
		PrimaryColor: get("primary_color", "#0c2b2e"), AccentColor: get("accent_color", "#2dd4bf"),
		LoginMessage: get("login_message", ""), SupportEmail: get("support_email", ""), Source: source,
		PanelVersion: version,
	}
}
func (a *app) handleGetBranding(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"data": a.brandingFor("branding.", "global")})
}
func (a *app) effectiveBranding(u *User) branding {
	// Reseller override: customer sees parent reseller branding; reseller own.
	owner := ""
	if u.Role == RoleReseller {
		owner = u.ID
	} else if u.Role == RoleCustomer && u.ParentID != "" {
		owner = u.ParentID
	}
	if owner != "" && a.store.Setting("branding.reseller."+owner+".panel_name") != "" {
		b := a.brandingFor("branding.reseller."+owner+".", "reseller")
		g := a.brandingFor("branding.", "global")
		if b.LogoText == "" {
			b.LogoText = g.LogoText
		}
		return b
	}
	return a.brandingFor("branding.", "global")
}
func (a *app) handleEffectiveBranding(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"data": a.effectiveBranding(userFrom(r.Context()))})
}

type brandingBody struct {
	PanelName    *string `json:"panel_name"`
	LogoText     *string `json:"logo_text"`
	PrimaryColor *string `json:"primary_color"`
	AccentColor  *string `json:"accent_color"`
	LoginMessage *string `json:"login_message"`
	SupportEmail *string `json:"support_email"`
	UserID       string  `json:"user_id"`
}

func (a *app) saveBranding(w http.ResponseWriter, r *http.Request, prefix string) bool {
	var body brandingBody
	if !decodeJSON(w, r, &body) {
		return false
	}
	// stash user_id for caller via header hack avoided: re-decode not needed;
	// caller reads body separately when needed. Here validate+save fields.
	fields := map[string]*string{"panel_name": body.PanelName, "logo_text": body.LogoText,
		"primary_color": body.PrimaryColor, "accent_color": body.AccentColor,
		"login_message": body.LoginMessage, "support_email": body.SupportEmail}
	for k, v := range fields {
		if v == nil {
			continue
		}
		val := strings.TrimSpace(*v)
		if len(val) > 300 || strings.ContainsAny(val, "<>\n\r") {
			writeError(w, r, 400, "validation", k+" is too long or contains invalid characters")
			return false
		}
		if (k == "primary_color" || k == "accent_color") && val != "" && !hexColorRe.MatchString(val) {
			writeError(w, r, 400, "validation", k+" must be a hex colour like #0c2b2e")
			return false
		}
		if k == "support_email" && val != "" && !emailRe.MatchString(val) {
			writeError(w, r, 400, "validation", "support_email must be a valid email")
			return false
		}
		a.store.SetSetting(prefix+k, val)
	}
	return true
}
func (a *app) handlePutBranding(w http.ResponseWriter, r *http.Request) {
	if a.saveBranding(w, r, "branding.") {
		writeJSON(w, 200, map[string]any{"data": a.brandingFor("branding.", "global"),
			"message": "Branding saved. Refresh the panel to see it (login page uses it too)."})
	}
}
func (a *app) handlePutResellerBranding(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	target := actor.ID
	// Admin may pass ?user_id= ; reseller only self.
	if actor.Role == RoleSuperAdmin && r.URL.Query().Get("user_id") != "" {
		target = r.URL.Query().Get("user_id")
		u, ok := a.store.UserByID(target)
		if !ok || u.Role != RoleReseller {
			writeError(w, r, 400, "validation", "user_id must be a reseller account")
			return
		}
	}
	if a.saveBranding(w, r, "branding.reseller."+target+".") {
		writeJSON(w, 200, map[string]any{"data": a.brandingFor("branding.reseller."+target+".", "reseller"),
			"message": "Reseller branding saved — your customers will see this name/colours."})
	}
}

// --- API tokens ---

var validScopes = map[string]bool{"read": true, "websites": true, "servers": true, "backups": true, "monitoring": true}

func (a *app) handleListAPITokens(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	out := []Resource{}
	for _, t := range a.store.Resources("api_tokens") {
		if actor.Role == RoleSuperAdmin || t.OwnerID == actor.ID {
			out = append(out, publicResource(t))
		}
	}
	writeJSON(w, 200, map[string]any{"data": out, "scopes": []string{"read", "websites", "servers", "backups", "monitoring"},
		"note": "Tokens are shown once at creation; only a SHA-256 hash is stored."})
}
func (a *app) handleCreateAPIToken(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" || len(body.Name) > 80 {
		writeError(w, r, 400, "validation", "name is required (max 80 chars)")
		return
	}
	if len(body.Scopes) == 0 {
		body.Scopes = []string{"read"}
	}
	for _, s := range body.Scopes {
		if !validScopes[s] {
			writeError(w, r, 400, "validation", "unknown scope "+s+" (allowed: read, websites, servers, backups, monitoring)")
			return
		}
	}
	raw := make([]byte, 24)
	_, _ = rand.Read(raw)
	token := "lpat_" + hex.EncodeToString(raw)
	scopesAny := make([]any, len(body.Scopes))
	for i, s := range body.Scopes {
		scopesAny[i] = s
	}
	res := a.store.CreateResource("api_tokens", Resource{OrganizationID: actor.OrganizationID, OwnerID: actor.ID,
		Fields: map[string]any{"name": body.Name, "scopes": scopesAny, "token_hash": hashToken(token),
			"prefix": token[:12], "status": "active", "last_used_at": ""}})
	writeJSON(w, 201, map[string]any{"data": publicResource(res), "token": token,
		"message": "Copy this token now — it will not be shown again. Use: Authorization: Bearer <token> or LIRAPANEL_TOKEN for the CLI."})
}
func (a *app) handleDeleteAPIToken(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	res, ok := a.store.Resource("api_tokens", r.PathValue("id"))
	if !ok || (actor.Role != RoleSuperAdmin && res.OwnerID != actor.ID) {
		writeError(w, r, 404, "not_found", "Token not found")
		return
	}
	a.store.DeleteResource("api_tokens", res.ID)
	writeJSON(w, 200, map[string]any{"ok": true, "message": "Token revoked immediately."})
}

// apiTokenUser resolves an lpat_ token (legacy vpat_ tokens issued
// before the rc2 rename keep working) to its owner + scopes.
func (a *app) apiTokenUser(token string) (*User, []string, bool) {
	if !strings.HasPrefix(token, "lpat_") && !strings.HasPrefix(token, "vpat_") {
		return nil, nil, false
	}
	h := hashToken(token)
	for _, t := range a.store.Resources("api_tokens") {
		if fieldStr(t, "token_hash") == h && fieldStr(t, "status") == "active" {
			u, ok := a.store.UserByID(t.OwnerID)
			if !ok || u.Status == "suspended" {
				return nil, nil, false
			}
			scopes := fieldStrSlice(t, "scopes")
			a.store.UpdateResource("api_tokens", t.ID, map[string]any{"last_used_at": time.Now().UTC().Format(time.RFC3339)})
			return u, scopes, true
		}
	}
	return nil, nil, false
}

// scopeAllows: read scope = GET only; write scopes map by path prefix.
func scopeAllows(scopes []string, method, path string) bool {
	has := func(s string) bool {
		for _, x := range scopes {
			if x == s {
				return true
			}
		}
		return false
	}
	if method == http.MethodGet {
		// rc2 least privilege: only "read" is a general read scope.
		// A write scope reads back only its own resource area, so a
		// backups/monitoring token cannot enumerate accounts,
		// security settings or other tenants' metadata.
		if has("read") {
			return true
		}
		switch {
		case strings.HasPrefix(path, "/api/v1/websites"):
			return has("websites")
		case strings.HasPrefix(path, "/api/v1/backups"):
			return has("backups")
		case strings.HasPrefix(path, "/api/v1/servers"):
			return has("servers")
		case strings.HasPrefix(path, "/api/v1/monitoring"),
			strings.HasPrefix(path, "/api/v1/system/metrics"),
			strings.HasPrefix(path, "/api/v1/system/services"):
			return has("monitoring")
		}
		return false
	}
	switch {
	case strings.HasPrefix(path, "/api/v1/websites"):
		return has("websites")
	case strings.HasPrefix(path, "/api/v1/backups"):
		return has("backups")
	case strings.HasPrefix(path, "/api/v1/servers"):
		return has("servers")
	}
	return false // tokens never get account/branding/security writes
}

// --- Sessions ---

func (a *app) handleListSessions(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	cur := bearerToken(r)
	out := a.sessions.list(actor.ID, cur)
	writeJSON(w, 200, map[string]any{"data": out, "note": "Sessions are in-memory; restarting the API signs everyone out."})
}
func (a *app) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	if a.sessions.revokeByID(actor.ID, r.PathValue("id")) {
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}
	writeError(w, r, 404, "not_found", "Session not found")
}
func (a *app) handleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	a.sessions.deleteUserExcept(actor.ID, bearerToken(r))
	writeJSON(w, 200, map[string]any{"ok": true, "message": "All other sessions signed out."})
}

// --- Email v2 ---

func mailLogPath() string { return envOr("LIRA_MAIL_LOG", "/var/log/mail.log") }

func (a *app) handleMailLogs(w http.ResponseWriter, r *http.Request) {
	lines := 100
	if n, err := strconv.Atoi(r.URL.Query().Get("lines")); err == nil && n > 0 && n <= 500 {
		lines = n
	}
	q := strings.ToLower(r.URL.Query().Get("q"))
	data, err := os.ReadFile(mailLogPath())
	if err != nil {
		writeJSON(w, 200, map[string]any{"data": []string{}, "available": false,
			"note": "Mail log not readable at " + mailLogPath() + " (demo mode, email not installed, or logrotate moved it). On the VPS check: journalctl -u postfix -u dovecot --no-pager -n 100"})
		return
	}
	all := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	out := []string{}
	for i := len(all) - 1; i >= 0 && len(out) < lines; i-- {
		if q == "" || strings.Contains(strings.ToLower(all[i]), q) {
			out = append(out, all[i])
		}
	}
	// chronological order
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	writeJSON(w, 200, map[string]any{"data": out, "available": true, "path": mailLogPath()})
}

type dnsCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, missing, warn, unknown
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// deliverabilityChecks does real DNS lookups (injectable resolver for tests
// via LIRA_DNS_FIXTURE=domain:spf,dkim,dmarc,mx,ptr simplified in tests by
// calling check functions directly).
func deliverabilityChecks(ctx context.Context, domain, serverIP string) []dnsCheck {
	res := net.DefaultResolver
	checks := []dnsCheck{}
	// MX
	if mx, err := res.LookupMX(ctx, domain); err == nil && len(mx) > 0 {
		hosts := []string{}
		for _, m := range mx {
			hosts = append(hosts, fmt.Sprintf("%d %s", m.Pref, strings.TrimSuffix(m.Host, ".")))
		}
		checks = append(checks, dnsCheck{"MX record", "ok", strings.Join(hosts, ", "), ""})
	} else {
		checks = append(checks, dnsCheck{"MX record", "missing", "No MX record found for " + domain,
			"Add MX 10 mail." + domain + " and A mail." + domain + " -> your VPS IP"})
	}
	txt := func(name string) []string {
		v, _ := res.LookupTXT(ctx, name)
		return v
	}
	find := func(recs []string, prefix string) string {
		for _, t := range recs {
			if strings.HasPrefix(strings.ToLower(t), prefix) {
				return t
			}
		}
		return ""
	}
	if spf := find(txt(domain), "v=spf1"); spf != "" {
		checks = append(checks, dnsCheck{"SPF", "ok", spf, ""})
	} else {
		checks = append(checks, dnsCheck{"SPF", "missing", "No v=spf1 TXT record",
			"Add TXT @ : v=spf1 mx a ip4:" + serverIP + " -all (adjust to your senders)"})
	}
	dkimFound := ""
	for _, sel := range []string{"lirapanel", "default", "mail", "dkim"} {
		if v := find(txt(sel+"._domainkey."+domain), "v=dkim1"); v != "" {
			dkimFound = sel + ": " + v[:min(80, len(v))] + "…"
			break
		}
	}
	if dkimFound != "" {
		checks = append(checks, dnsCheck{"DKIM", "ok", dkimFound, ""})
	} else {
		checks = append(checks, dnsCheck{"DKIM", "missing", "No DKIM TXT at lirapanel/default/mail/dkim selectors",
			"Email page shows the exact lirapanel._domainkey TXT record to publish"})
	}
	if dmarc := find(txt("_dmarc."+domain), "v=dmarc1"); dmarc != "" {
		checks = append(checks, dnsCheck{"DMARC", "ok", dmarc, ""})
	} else {
		checks = append(checks, dnsCheck{"DMARC", "missing", "No _dmarc TXT record",
			"Add TXT _dmarc : v=DMARC1; p=none; rua=mailto:postmaster@" + domain + " (tighten to quarantine/reject later)"})
	}
	if serverIP != "" {
		if names, err := res.LookupAddr(ctx, serverIP); err == nil && len(names) > 0 {
			checks = append(checks, dnsCheck{"PTR / rDNS", "ok", serverIP + " -> " + strings.TrimSuffix(names[0], "."), ""})
		} else {
			checks = append(checks, dnsCheck{"PTR / rDNS", "warn", "No PTR record for " + serverIP,
				"Set reverse DNS at your VPS provider to mail." + domain + " (panel cannot set this)"})
		}
	} else {
		checks = append(checks, dnsCheck{"PTR / rDNS", "unknown", "Server public IP unknown", "Set LIRA_PUBLIC_IP or check provider rDNS"})
	}
	checks = append(checks, dnsCheck{"Port 25 outbound", "unknown", "Cannot be tested from inside the panel reliably",
		"Many VPS providers block port 25 — ask provider to unblock, then send a test mail to your own external address"})
	return checks
}

func (a *app) handleDeliverability(w http.ResponseWriter, r *http.Request) {
	domain := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("domain")))
	if !validDomain(domain) {
		writeError(w, r, 400, "validation", "domain query parameter required, e.g. ?domain=example.com")
		return
	}
	ip := getenv("LIRA_PUBLIC_IP")
	if ip == "" {
		ip = collectMetrics().IP
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	checks := deliverabilityChecks(ctx, domain, ip)
	score := 0
	for _, c := range checks {
		if c.Status == "ok" {
			score++
		}
	}
	writeJSON(w, 200, map[string]any{"data": checks, "domain": domain, "server_ip": ip,
		"score": fmt.Sprintf("%d/%d checks ok", score, len(checks))})
}

func (a *app) handleGetMailRateLimit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"data": map[string]any{
		"messages_per_hour": atoiOrV7(a.store.Setting("mail.rate_per_hour"), 200),
		"enforcement":       "recorded + Postfix anvil snippet written when email is installed; per-mailbox policyd quota is not installed in this release — treat as a soft guard, monitor mail logs",
	}})
}
func atoiOrV7(s string, def int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return def
}
func (a *app) handlePutMailRateLimit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MessagesPerHour int `json:"messages_per_hour"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.MessagesPerHour < 1 || body.MessagesPerHour > 100000 {
		writeError(w, r, 400, "validation", "messages_per_hour must be 1–100000")
		return
	}
	a.store.SetSetting("mail.rate_per_hour", strconv.Itoa(body.MessagesPerHour))
	note := "Saved."
	if a.prov != nil {
		dir := envOr("LIRA_POSTFIX_DIR", "/etc/postfix")
		snippet := fmt.Sprintf("# Managed by LiraPanel v0.7.0 — outbound rate guard (soft)\n# Include from main.cf if desired; per-user quota needs policyd (not installed).\nanvil_rate_time_unit = 3600s\nsmtpd_client_message_rate_limit = %d\n", body.MessagesPerHour)
		if err := writeFileAtomic(filepath.Join(dir, "lirapanel-rate.cf"), []byte(snippet), 0o644); err == nil {
			note = "Saved + wrote " + filepath.Join(dir, "lirapanel-rate.cf") + " (include it in main.cf to enforce the anvil limit; per-mailbox quota needs policyd, not installed)."
		} else {
			note = "Saved in panel. Could not write Postfix snippet: " + err.Error()
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": note})
}

func (a *app) handleWebmailStatus(w http.ResponseWriter, r *http.Request) {
	domain := a.store.Setting("webmail.domain")
	status := "not configured"
	if domain != "" {
		status = "configured"
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{"status": status, "domain": domain,
		"url":  map[bool]string{true: "http://" + domain + "/", false: ""}[domain != ""],
		"note": "Install with install.sh --with-webmail, then configure here. HTTPS via certbot for the webmail domain after DNS points to the VPS."}})
}

// handleWebmailConfig generates Roundcube config + nginx vhost.
func (a *app) handleWebmailConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Domain string `json:"domain"` // webmail.example.com
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	domain := strings.ToLower(strings.TrimSpace(body.Domain))
	if !validDomain(domain) {
		writeError(w, r, 400, "validation", "Enter webmail domain like webmail.example.com")
		return
	}
	a.store.SetSetting("webmail.domain", domain)
	if a.prov == nil {
		writeJSON(w, 200, map[string]any{"ok": true, "message": "Demo mode: webmail domain recorded only. On the VPS this writes WebMail config + nginx vhost."})
		return
	}
	rcDir := envOr("LIRA_ROUNDCUBE_DIR", "/etc/roundcube")
	cfg := fmt.Sprintf("<?php\n// Managed by LiraPanel v0.7.0 — Roundcube for %s\n$config['imap_host'] = 'localhost:143';\n$config['smtp_host'] = 'localhost:587';\n$config['product_name'] = '%s Webmail';\n$config['support_url'] = '';\n", domain, a.brandingFor("branding.", "global").PanelName)
	msgs := []string{}
	if err := writeFileAtomic(filepath.Join(rcDir, "lirapanel.inc.php"), []byte(cfg), 0o640); err != nil {
		msgs = append(msgs, "WebMail config not written ("+err.Error()+") — is --with-webmail installed?")
	} else {
		msgs = append(msgs, "Wrote "+filepath.Join(rcDir, "lirapanel.inc.php")+" (include it from the WebMail config file)")
	}
	vhost := fmt.Sprintf("# Managed by LiraPanel — Roundcube webmail\nserver {\n    listen 80;\n    listen [::]:80;\n    server_name %s;\n    root /var/lib/roundcube/public_html;\n    index index.php;\n    client_max_body_size 25m;\n    location / { try_files $uri $uri/ /index.php?$query_string; }\n    location ~ \\.php$ {\n        try_files $fastcgi_script_name =404;\n        include fastcgi_params;\n        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;\n        fastcgi_pass unix:%s;\n    }\n    location ~ ^/(config|temp|logs)/ { deny all; }\n}\n", domain, a.prov.cfg.PHPSock)
	vpath := filepath.Join(a.prov.cfg.NginxAvailable, "lirapanel-webmail.conf")
	if err := writeFileAtomic(vpath, []byte(vhost), 0o644); err != nil {
		msgs = append(msgs, "nginx vhost not written: "+err.Error())
	} else {
		_ = enableVhost127(vpath, filepath.Join(a.prov.cfg.NginxEnabled, "lirapanel-webmail.conf")); _ = a.prov.reloadNginx(r.Context())
		msgs = append(msgs, "Wrote nginx vhost "+vpath+" — point DNS A "+domain+" to this VPS, run nginx -t && reload, then certbot for HTTPS")
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": strings.Join(msgs, ". ")})
}

func (a *app) handleRspamdStatus(w http.ResponseWriter, r *http.Request) {
	_, err := exec.LookPath(envOr("LIRA_RSPAMD_BIN", "rspamd"))
	installed := err == nil
	writeJSON(w, 200, map[string]any{"data": map[string]any{"installed": installed,
		"note": "Optional: install.sh --with-rspamd installs Rspamd + writes Postfix milter wiring note in /etc/rspamd/lirapanel-README. Enable the milter in main.cf only after testing — a broken milter can stop all mail."}})
}

// --- Resource usage ---

func dirSizeMB(path string) int64 {
	var total int64
	_ = filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total / (1024 * 1024)
}

func (a *app) handleResourceUsage(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	type row struct {
		WebsiteID  string `json:"website_id"`
		Domain     string `json:"domain"`
		DiskMB     int64  `json:"disk_mb"`
		PlanDiskMB int64  `json:"plan_disk_mb"`
		Percent    int    `json:"percent"`
		Warning    string `json:"warning,omitempty"`
	}
	rows := []row{}
	for _, site := range a.store.Websites() {
		if !a.canAccessWebsite(actor, site) {
			continue
		}
		used := site.DiskMB
		if a.prov != nil {
			used = dirSizeMB(a.prov.siteDir(site.Domain))
		}
		var planMB int64
		if site.OwnerID != "" {
			if owner, ok := a.store.UserByID(site.OwnerID); ok && owner.PlanID != "" {
				if plan, ok := a.store.Plan(owner.PlanID); ok {
					planMB = plan.DiskMB
				}
			}
		}
		pct, warn := 0, ""
		if planMB > 0 {
			pct = int(used * 100 / planMB)
			if pct >= 100 {
				warn = "over plan disk quota — upgrade plan or delete files/backups"
			} else if pct >= 80 {
				warn = "over 80% of plan disk quota"
			}
		}
		rows = append(rows, row{site.ID, site.Domain, used, planMB, pct, warn})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Percent > rows[j].Percent })
	writeJSON(w, 200, map[string]any{"data": rows,
		"note": "Disk usage is measured from the site directory. Quotas warn at 80%/100%; hard filesystem quotas (ext4 user quota) are not enabled in this release. Node/Python apps get systemd CPU/memory/task limits; PHP sites get per-pool limits."})
}

// --- Security v2 ---

func (a *app) handleIntegrity(w http.ResponseWriter, r *http.Request) {
	binDir := envOr("LIRA_BIN_DIR", "/opt/lirapanel/bin")
	names := []string{"lirapanel-api", "lirapanel-agent", "lirapanel"}
	type item struct {
		File   string `json:"file"`
		SHA256 string `json:"sha256,omitempty"`
		Status string `json:"status"`
	}
	items := []item{}
	for _, n := range names {
		p := filepath.Join(binDir, n)
		data, err := os.ReadFile(p)
		if err != nil {
			// dev fallback: current executable for api
			if n == "lirapanel-api" {
				if exe, e2 := os.Executable(); e2 == nil {
					data, err = os.ReadFile(exe)
					p = exe
				}
			}
		}
		if err != nil {
			items = append(items, item{p, "", "not found (dev/demo or not installed there)"})
			continue
		}
		sum := sha256.Sum256(data)
		items = append(items, item{p, hex.EncodeToString(sum[:]), "present — compare with release SHA256SUMS"})
	}
	writeJSON(w, 200, map[string]any{"data": items,
		"note": "Checksums are computed live. The release package ships SHA256SUMS; a mismatch after install means the binary changed — investigate before trusting the panel."})
}

func (a *app) handleMalwareScan(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		WebsiteID string `json:"website_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	site, ok := a.store.Website(body.WebsiteID)
	if !ok || !a.canAccessWebsite(actor, *site) {
		writeError(w, r, 404, "not_found", "Website not found")
		return
	}
	bin := envOr("LIRA_CLAMSCAN_BIN", "clamscan")
	path, err := exec.LookPath(bin)
	if err != nil {
		writeError(w, r, 501, "not_installed",
			"ClamAV is not installed, so no scan was run (nothing faked). Install with: curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-clamav — then this button scans the site files.")
		return
	}
	if a.prov == nil {
		writeError(w, r, 501, "demo_mode", "Demo mode: no site files to scan.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	out, runErr := exec.CommandContext(ctx, path, "-r", "-i", "--no-summary", a.prov.docRoot(site.Domain)).CombinedOutput()
	status := "clean"
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok && ee.ExitCode() == 1 {
			status = "infected files found — review output, do not auto-delete"
		} else {
			status = "scan error: " + runErr.Error()
		}
	}
	a.job(actor.OrganizationID, "security.malware_scan", site.Domain, "succeeded", status)
	writeJSON(w, 200, map[string]any{"data": map[string]any{"domain": site.Domain, "status": status,
		"output": strings.TrimSpace(string(out))}})
}

func (a *app) handleModSecurity(w http.ResponseWriter, r *http.Request) {
	_, err := os.Stat(envOr("LIRA_MODSEC_CONF", "/etc/nginx/modsec/main.conf"))
	installed := err == nil
	writeJSON(w, 200, map[string]any{"data": map[string]any{"installed": installed,
		"note": "Optional WAF: install.sh --with-modsecurity installs libnginx-mod-http-modsecurity + OWASP CRS packages and writes config in DetectionOnly mode. Switching to blocking mode can break WordPress/admin uploads — test first, see docs/SECURITY-V2.md."}})
}
