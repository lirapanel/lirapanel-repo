// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.8.0: multiple PHP versions, AI assistant (bring-your-own key),
// cloud provider integrations + Cloudflare DNS sync. RBAC/SSO/web-server
// in handlers_v8b.go. Secrets AES-256-GCM encrypted, never returned.
// External calls use a replaceable client + base-URL settings so tests
// stub providers — no fake success when token/provider absent.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// externalHTTP is for admin/operator-configured endpoints (AI base
// URL, cloud APIs, SSO issuer, update check). Private/loopback is
// allowed (self-hosted AI/IdP), but cloud-metadata and link-local
// targets are always blocked at dial time — see security_rc2.go.
var externalHTTP = guardedHTTPClient(30*time.Second, true)

func (a *app) registerV8Routes(mux *http.ServeMux, auth, admin, adminReseller func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/v1/php/versions", auth(a.handlePHPVersions))
	mux.HandleFunc("POST /api/v1/websites/{id}/php-version", auth(a.requirePermission("websites.php")(a.handleSwitchPHPVersion)))
	mux.HandleFunc("GET /api/v1/ai/settings", auth(a.handleGetAISettings))
	mux.HandleFunc("PUT /api/v1/ai/settings", admin(a.handlePutAISettings))
	mux.HandleFunc("POST /api/v1/ai/chat", auth(a.requirePermission("ai.use")(a.handleAIChat)))
	mux.HandleFunc("POST /api/v1/ai/actions", auth(a.handleAIAction))
	mux.HandleFunc("GET /api/v1/cloud/providers", auth(a.handleCloudProviders))
	mux.HandleFunc("PUT /api/v1/cloud/providers/{provider}", admin(a.handlePutCloudToken))
	mux.HandleFunc("DELETE /api/v1/cloud/providers/{provider}", admin(a.handleDeleteCloudToken))
	mux.HandleFunc("GET /api/v1/cloud/{provider}/servers", auth(a.handleCloudListServers))
	mux.HandleFunc("POST /api/v1/cloud/{provider}/servers", admin(a.requirePermission("cloud.create")(a.handleCloudCreateServer)))
	mux.HandleFunc("GET /api/v1/cloud/requests", auth(a.handleCloudRequests))
	mux.HandleFunc("POST /api/v1/cloud/cloudflare/dns-sync", adminReseller(a.handleCloudflareSync))
	a.registerV8bRoutes(mux, auth, admin, adminReseller)
}

// --- PHP versions ---

func (a *app) handlePHPVersions(w http.ResponseWriter, r *http.Request) {
	prov := a.prov
	if prov == nil {
		prov = NewProvisioner(provConfigFromEnv())
	}
	note := "Detected from /etc/php + php-fpm binaries on this server."
	if a.prov == nil {
		note = "Demo mode: detection ran on the panel host; switching needs the real install."
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{
		"versions": prov.detectPHPVersions(), "note": note, "supported": supportedPHPVersions}})
}

func (a *app) handleSwitchPHPVersion(w http.ResponseWriter, r *http.Request) {
	site, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Version string `json:"version"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Version = strings.TrimSpace(body.Version)
	if !phpVersionRe.MatchString(body.Version) {
		writeError(w, r, 400, "validation", "version must look like 8.2, 8.3 or 8.4")
		return
	}
	if a.prov == nil {
		writeError(w, r, 503, "demo_mode", "PHP switching needs the real server install (demo mode)")
		return
	}
	if !a.prov.phpVersionInstalled(body.Version) {
		writeError(w, r, 409, "php_not_installed",
			"PHP "+body.Version+" is not installed. Re-run installer with --with-php"+strings.ReplaceAll(body.Version, ".", "")+" first.")
		return
	}
	old := site.PHPVersion
	opts := a.siteOpts(*site, site.Status == "suspended")
	opts.PHPVersion = body.Version
	if err := a.prov.ApplySite(r.Context(), site.Domain, opts); err != nil {
		a.job(site.OrganizationID, "website.php_version", site.Domain, "failed", err.Error())
		writeError(w, r, 502, "provision_failed", err.Error())
		return
	}
	updated, _ := a.store.UpdateWebsite(site.ID, map[string]any{"php_version": body.Version})
	a.job(site.OrganizationID, "website.php_version", site.Domain, "succeeded", "PHP "+old+" -> "+body.Version)
	a.recordAudit(userFrom(r.Context()), "website.php_version", site.Domain, old+" -> "+body.Version, clientIP(r))
	writeJSON(w, 200, map[string]any{"data": updated,
		"message": site.Domain + " now runs PHP " + body.Version + " (pool + vhost regenerated, php-fpm restarted)."})
}

// --- AI assistant ---

func (a *app) aiConfigured() bool {
	return a.store.Setting("ai.api_key_encrypted") != "" && a.store.Setting("ai.enabled") != "false"
}

func (a *app) handleGetAISettings(w http.ResponseWriter, r *http.Request) {
	base := a.store.Setting("ai.base_url")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	model := a.store.Setting("ai.model")
	if model == "" {
		model = "gpt-4o-mini"
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{
		"configured": a.store.Setting("ai.api_key_encrypted") != "",
		"enabled":    a.store.Setting("ai.enabled") != "false",
		"base_url":   base, "model": model,
		"note": "Bring your own OpenAI-compatible API key. AES-256-GCM encrypted, never shown again. No key = no AI answers (nothing faked)."}})
}

func (a *app) handlePutAISettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseURL string  `json:"base_url"`
		Model   string  `json:"model"`
		APIKey  *string `json:"api_key"`
		Enabled *bool   `json:"enabled"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.BaseURL != "" {
		u, err := url.Parse(body.BaseURL)
		if err != nil || (u.Scheme != "https" && u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") {
			writeError(w, r, 400, "validation", "base_url must be https (http only for localhost stubs)")
			return
		}
		a.store.SetSetting("ai.base_url", strings.TrimSuffix(body.BaseURL, "/"))
	}
	if body.Model != "" {
		if len(body.Model) > 100 || strings.ContainsAny(body.Model, " \t\n") {
			writeError(w, r, 400, "validation", "invalid model name")
			return
		}
		a.store.SetSetting("ai.model", body.Model)
	}
	if body.APIKey != nil {
		if *body.APIKey == "" {
			a.store.SetSetting("ai.api_key_encrypted", "")
		} else {
			enc, err := encryptSecret(*body.APIKey)
			if err != nil {
				writeError(w, r, 500, "secret_error", err.Error())
				return
			}
			a.store.SetSetting("ai.api_key_encrypted", enc)
		}
	}
	if body.Enabled != nil {
		a.store.SetSetting("ai.enabled", fmt.Sprint(*body.Enabled))
	}
	a.recordAudit(userFrom(r.Context()), "ai.settings", "ai", "AI settings updated (key never logged)", clientIP(r))
	a.handleGetAISettings(w, r)
}

var secretLikeRe = regexp.MustCompile(`(?i)(api[_-]?key|password|secret|token|bearer)\s*[:=]?\s*\S+`)
var longBlobRe = regexp.MustCompile(`\b[A-Za-z0-9+/=_-]{40,}\b`)

func redactContext(s string) string {
	s = secretLikeRe.ReplaceAllString(s, "$1=[redacted]")
	return longBlobRe.ReplaceAllString(s, "[redacted]")
}

func (a *app) aiContextSummary(actor *User) string {
	m := collectMetrics()
	var b strings.Builder
	fmt.Fprintf(&b, "Server %s (%s, %s): CPU %.0f%%, memory %.0f%% (%d/%d MB), disk %.0f%%, load %.2f/%.2f/%.2f, uptime %ds.\n",
		m.Hostname, m.OS, m.Arch, m.CPUPercent, m.MemoryPercent, m.MemoryUsedMB, m.MemoryTotalMB,
		m.DiskPercent, m.Load1, m.Load5, m.Load15, m.UptimeSeconds)
	webs := 0
	for _, s := range a.store.Websites() {
		if a.canAccessWebsite(actor, s) {
			webs++
		}
	}
	fmt.Fprintf(&b, "Panel: %d websites visible, %d servers registered.\n", webs, len(a.store.Servers()))
	events := a.visibleResources(actor, "alert_events")
	if len(events) > 5 {
		events = events[len(events)-5:]
	}
	for _, ev := range events {
		fmt.Fprintf(&b, "Alert: %s %s\n", fieldStr(ev, "type"), fieldStr(ev, "message"))
	}
	shown := 0
	for _, j := range a.store.Jobs() {
		if j.Status == "failed" && canAccessOrg(actor, j.OrganizationID) && shown < 5 {
			fmt.Fprintf(&b, "Failed job: %s %s — %s\n", j.Type, j.Target, j.Message)
			shown++
		}
	}
	return redactContext(b.String())
}

type aiSuggestedAction struct {
	Action               string         `json:"action"`
	Label                string         `json:"label"`
	RequiresConfirmation bool           `json:"requires_confirmation"`
	Params               map[string]any `json:"params"`
}

func parseAISuggestions(reply string) []aiSuggestedAction {
	allowed := map[string]bool{"service.restart": true, "website.suspend": true,
		"website.activate": true, "backup.create": true}
	out := []aiSuggestedAction{}
	start := strings.Index(reply, "```json")
	if start < 0 {
		return out
	}
	rest := reply[start+7:]
	end := strings.Index(rest, "```")
	if end < 0 {
		return out
	}
	var parsed struct {
		Actions []aiSuggestedAction `json:"actions"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(rest[:end])), &parsed) != nil {
		return out
	}
	for _, act := range parsed.Actions {
		if allowed[act.Action] {
			act.RequiresConfirmation = true
			if act.Params == nil {
				act.Params = map[string]any{}
			}
			out = append(out, act)
		}
	}
	return out
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func (a *app) handleAIChat(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Message        string `json:"message"`
		IncludeContext *bool  `json:"include_context"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Message = strings.TrimSpace(body.Message)
	if body.Message == "" || len(body.Message) > 4000 {
		writeError(w, r, 400, "validation", "message required (max 4000 chars)")
		return
	}
	if !a.aiConfigured() {
		writeError(w, r, 503, "ai_not_configured",
			"AI assistant is not configured. An admin must add an OpenAI-compatible API key in Platform v0.8 > AI Assistant. No fake answers are generated.")
		return
	}
	key, err := decryptSecret(a.store.Setting("ai.api_key_encrypted"))
	if err != nil {
		writeError(w, r, 500, "secret_error", "stored AI key cannot be decrypted; re-enter it")
		return
	}
	base := a.store.Setting("ai.base_url")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	model := a.store.Setting("ai.model")
	if model == "" {
		model = "gpt-4o-mini"
	}
	ctxSummary := ""
	system := "You are the LiraPanel server-troubleshooting assistant. Be concise. Never ask for passwords/keys. " +
		"If a fix needs a panel action, append a ```json block " +
		`{"actions":[{"action":"service.restart|website.suspend|website.activate|backup.create","label":"...","params":{}}]} ` +
		"— actions always require human confirmation."
	if body.IncludeContext == nil || *body.IncludeContext {
		ctxSummary = a.aiContextSummary(actor)
		system += "\nRedacted live context:\n" + ctxSummary
	}
	payload, _ := json.Marshal(map[string]any{"model": model, "messages": []map[string]string{
		{"role": "system", "content": system},
		{"role": "user", "content": redactContext(body.Message)}}})
	req, err := http.NewRequestWithContext(r.Context(), "POST",
		strings.TrimSuffix(base, "/")+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		writeError(w, r, 400, "validation", err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := externalHTTP.Do(req)
	if err != nil {
		writeError(w, r, 502, "ai_provider_error", "AI provider unreachable: "+err.Error())
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		writeError(w, r, 502, "ai_provider_error",
			fmt.Sprintf("AI provider returned %d: %s", resp.StatusCode, truncateStr(string(raw), 300)))
		return
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &parsed) != nil || len(parsed.Choices) == 0 {
		writeError(w, r, 502, "ai_provider_error", "AI provider returned unexpected response shape")
		return
	}
	reply := parsed.Choices[0].Message.Content
	a.recordAudit(actor, "ai.chat", "ai", fmt.Sprintf("chat (%d chars)", len(body.Message)), clientIP(r))
	writeJSON(w, 200, map[string]any{"data": map[string]any{
		"reply": reply, "model": model, "context_summary": ctxSummary,
		"suggested_actions": parseAISuggestions(reply)}})
}

// Only allowlisted actions, only with explicit human confirm=true.
func (a *app) handleAIAction(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Action  string         `json:"action"`
		Params  map[string]any `json:"params"`
		Confirm bool           `json:"confirm"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !body.Confirm {
		writeError(w, r, 400, "confirmation_required",
			"Explicit human confirmation required (confirm=true). The AI cannot execute actions itself.")
		return
	}
	param := func(k string) string {
		s, _ := body.Params[k].(string)
		return s
	}
	switch body.Action {
	case "service.restart":
		if actor.Role != RoleSuperAdmin {
			writeError(w, r, 403, "forbidden", "Only super_admin can restart services")
			return
		}
		if a.prov == nil {
			writeError(w, r, 503, "demo_mode", "Service restart needs the real install")
			return
		}
		if err := a.prov.RestartService(r.Context(), param("service")); err != nil {
			writeError(w, r, 502, "service_failed", err.Error())
			return
		}
		a.recordAudit(actor, "ai.action.service.restart", param("service"), "human confirmed", clientIP(r))
		writeJSON(w, 200, map[string]any{"ok": true, "message": param("service") + " restarted"})
	case "website.suspend", "website.activate":
		web, ok := a.store.Website(param("website_id"))
		if !ok || !a.canAccessWebsite(actor, *web) {
			writeError(w, r, 404, "not_found", "Website not found")
			return
		}
		status := "suspended"
		if body.Action == "website.activate" {
			status = "active"
		}
		if a.prov != nil {
			if err := a.prov.ApplySite(r.Context(), web.Domain, a.siteOpts(*web, status == "suspended")); err != nil {
				writeError(w, r, 502, "provision_failed", err.Error())
				return
			}
		}
		updated, _ := a.store.UpdateWebsite(web.ID, map[string]any{"status": status})
		a.recordAudit(actor, "ai.action."+body.Action, web.Domain, "human confirmed", clientIP(r))
		writeJSON(w, 200, map[string]any{"ok": true, "data": updated, "message": web.Domain + " is now " + status})
	case "backup.create":
		web, ok := a.store.Website(param("website_id"))
		if !ok || !a.canAccessWebsite(actor, *web) {
			writeError(w, r, 404, "not_found", "Website not found")
			return
		}
		if a.prov == nil {
			writeError(w, r, 503, "demo_mode", "Backup needs the real install")
			return
		}
		path, size, err := a.prov.CreateBackup(r.Context(), web.Domain, "")
		if err != nil {
			writeError(w, r, 502, "backup_failed", err.Error())
			return
		}
		rec := a.store.CreateResource("backups", Resource{OrganizationID: web.OrganizationID, OwnerID: web.OwnerID,
			Fields: map[string]any{"target": web.Domain, "website_id": web.ID, "kind": "full",
				"path": path, "size_bytes": size, "status": "completed", "source": "ai-action"}})
		a.recordAudit(actor, "ai.action.backup.create", web.Domain, "human confirmed", clientIP(r))
		writeJSON(w, 201, map[string]any{"ok": true, "data": publicResource(rec), "message": "Backup created for " + web.Domain})
	default:
		writeError(w, r, 400, "validation",
			"action not in allowlist (service.restart, website.suspend, website.activate, backup.create)")
	}
}

// --- Cloud integrations ---

var cloudProviders = map[string]struct{ Label, BaseURL, Note string }{
	"hetzner":      {"Hetzner Cloud", "https://api.hetzner.cloud/v1", "API token from Hetzner Cloud Console > Security > API Tokens"},
	"digitalocean": {"DigitalOcean", "https://api.digitalocean.com/v2", "Personal access token from DigitalOcean API settings"},
	"vultr":        {"Vultr", "https://api.vultr.com/v2", "API key from Vultr Account > API"},
	"cloudflare":   {"Cloudflare", "https://api.cloudflare.com/client/v4", "API token with Zone.DNS Edit for DNS sync"},
}

func (a *app) cloudBase(provider string) string {
	if v := a.store.Setting("cloud." + provider + ".base_url"); v != "" {
		return strings.TrimSuffix(v, "/")
	}
	if v := getenv("LIRA_CLOUD_" + strings.ToUpper(provider) + "_BASE_URL"); v != "" {
		return strings.TrimSuffix(v, "/")
	}
	return cloudProviders[provider].BaseURL
}

func (a *app) cloudToken(provider string) (string, bool) {
	enc := a.store.Setting("cloud." + provider + ".token_encrypted")
	if enc == "" {
		return "", false
	}
	tok, err := decryptSecret(enc)
	return tok, err == nil && tok != ""
}

func (a *app) handleCloudProviders(w http.ResponseWriter, r *http.Request) {
	out := []map[string]any{}
	for _, id := range []string{"hetzner", "digitalocean", "vultr", "cloudflare"} {
		_, configured := a.cloudToken(id)
		out = append(out, map[string]any{"provider": id, "label": cloudProviders[id].Label,
			"configured": configured, "note": cloudProviders[id].Note})
	}
	writeJSON(w, 200, map[string]any{"data": out})
}

func (a *app) handlePutCloudToken(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	if _, ok := cloudProviders[provider]; !ok {
		writeError(w, r, 400, "validation", "unknown provider (hetzner, digitalocean, vultr, cloudflare)")
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Token = strings.TrimSpace(body.Token)
	if len(body.Token) < 10 || strings.ContainsAny(body.Token, " \t\n") {
		writeError(w, r, 400, "validation", "token looks invalid (too short or spaces)")
		return
	}
	enc, err := encryptSecret(body.Token)
	if err != nil {
		writeError(w, r, 500, "secret_error", err.Error())
		return
	}
	a.store.SetSetting("cloud."+provider+".token_encrypted", enc)
	a.recordAudit(userFrom(r.Context()), "cloud.token.save", provider, "token saved encrypted", clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true,
		"message": cloudProviders[provider].Label + " token saved encrypted. It will not be shown again."})
}

func (a *app) handleDeleteCloudToken(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	if _, ok := cloudProviders[provider]; !ok {
		writeError(w, r, 400, "validation", "unknown provider")
		return
	}
	a.store.SetSetting("cloud."+provider+".token_encrypted", "")
	a.recordAudit(userFrom(r.Context()), "cloud.token.delete", provider, "", clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true, "message": provider + " token removed"})
}

func (a *app) cloudCall(ctx context.Context, provider, method, path string, payload any) (int, []byte, error) {
	token, ok := a.cloudToken(provider)
	if !ok {
		return 0, nil, fmt.Errorf("%s is not configured: add an API token first (Platform v0.8 > Cloud)", cloudProviders[provider].Label)
	}
	var reader io.Reader
	if payload != nil {
		raw, _ := json.Marshal(payload)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.cloudBase(provider)+path, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := externalHTTP.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%s API unreachable: %w", provider, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	return resp.StatusCode, raw, nil
}

func normalizeCloudServers(provider string, raw []byte) ([]map[string]any, error) {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return nil, fmt.Errorf("provider returned non-JSON")
	}
	key := map[string]string{"hetzner": "servers", "digitalocean": "droplets", "vultr": "instances"}[provider]
	list, _ := doc[key].([]any)
	out := []map[string]any{}
	for _, item := range list {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		row := map[string]any{"provider": provider, "id": fmt.Sprint(m["id"]),
			"name": fmt.Sprint(m["name"]), "status": fmt.Sprint(m["status"])}
		switch provider {
		case "hetzner":
			if pub, ok := m["public_net"].(map[string]any); ok {
				if v4, ok := pub["ipv4"].(map[string]any); ok {
					row["ip"] = fmt.Sprint(v4["ip"])
				}
			}
			if dc, ok := m["datacenter"].(map[string]any); ok {
				row["region"] = fmt.Sprint(dc["name"])
			}
			if st, ok := m["server_type"].(map[string]any); ok {
				row["size"] = fmt.Sprint(st["name"])
			}
		case "digitalocean":
			if nets, ok := m["networks"].(map[string]any); ok {
				if v4, ok := nets["v4"].([]any); ok && len(v4) > 0 {
					if first, ok := v4[0].(map[string]any); ok {
						row["ip"] = fmt.Sprint(first["ip_address"])
					}
				}
			}
			if reg, ok := m["region"].(map[string]any); ok {
				row["region"] = fmt.Sprint(reg["slug"])
			}
			row["size"] = fmt.Sprint(m["size_slug"])
		case "vultr":
			row["ip"] = fmt.Sprint(m["main_ip"])
			row["region"] = fmt.Sprint(m["region"])
			row["size"] = fmt.Sprint(m["plan"])
		}
		out = append(out, row)
	}
	return out, nil
}

func (a *app) handleCloudListServers(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	path, ok := map[string]string{"hetzner": "/servers", "digitalocean": "/droplets", "vultr": "/instances"}[provider]
	if !ok {
		writeError(w, r, 400, "validation", "server listing supports hetzner, digitalocean, vultr")
		return
	}
	code, raw, err := a.cloudCall(r.Context(), provider, "GET", path, nil)
	if err != nil {
		writeError(w, r, 503, "cloud_not_configured", err.Error())
		return
	}
	if code >= 300 {
		writeError(w, r, 502, "cloud_provider_error",
			fmt.Sprintf("%s returned %d: %s", provider, code, truncateStr(string(raw), 300)))
		return
	}
	servers, err := normalizeCloudServers(provider, raw)
	if err != nil {
		writeError(w, r, 502, "cloud_provider_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"data": servers})
}

var cloudNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

func (a *app) handleCloudCreateServer(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	if provider == "cloudflare" {
		writeError(w, r, 400, "validation", "Cloudflare is DNS-only here; VPS creation: hetzner, digitalocean, vultr")
		return
	}
	if _, ok := cloudProviders[provider]; !ok {
		writeError(w, r, 400, "validation", "unknown provider")
		return
	}
	var body struct {
		Name, Region, Size, Image string
	}
	// explicit tags via alias decode
	var rawBody struct {
		Name   string `json:"name"`
		Region string `json:"region"`
		Size   string `json:"size"`
		Image  string `json:"image"`
	}
	if !decodeJSON(w, r, &rawBody) {
		return
	}
	body.Name, body.Region, body.Size, body.Image = rawBody.Name, rawBody.Region, rawBody.Size, rawBody.Image
	body.Name = strings.ToLower(strings.TrimSpace(body.Name))
	if !cloudNameRe.MatchString(body.Name) || body.Region == "" || body.Size == "" {
		writeError(w, r, 400, "validation",
			"name (lowercase/hyphens), region and size/plan required — provider values e.g. hetzner region=fsn1 size=cx22")
		return
	}
	if body.Image == "" {
		body.Image = map[string]string{"hetzner": "ubuntu-24.04", "digitalocean": "ubuntu-24-04-x64", "vultr": "2284"}[provider]
	}
	actor := userFrom(r.Context())
	rec := a.store.CreateResource("cloud_requests", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: actor.ID,
		Fields: map[string]any{"provider": provider, "name": body.Name, "region": body.Region,
			"size": body.Size, "image": body.Image, "status": "requested"}})
	if _, configured := a.cloudToken(provider); !configured {
		updated, _ := a.store.UpdateResource("cloud_requests", rec.ID, map[string]any{
			"status": "recorded_no_token",
			"note":   "Recorded only — no token, so NO server was created and nothing charged."})
		writeJSON(w, 201, map[string]any{"data": publicResource(*updated),
			"message": "Request recorded. Add a " + provider + " token to actually create it — nothing created or charged."})
		return
	}
	var path string
	var payload map[string]any
	switch provider {
	case "hetzner":
		path, payload = "/servers", map[string]any{"name": body.Name, "server_type": body.Size,
			"image": body.Image, "location": body.Region, "start_after_create": true}
	case "digitalocean":
		path, payload = "/droplets", map[string]any{"name": body.Name, "region": body.Region,
			"size": body.Size, "image": body.Image}
	case "vultr":
		osID := 2284
		fmt.Sscan(body.Image, &osID)
		path, payload = "/instances", map[string]any{"label": body.Name, "hostname": body.Name,
			"region": body.Region, "plan": body.Size, "os_id": osID}
	}
	code, raw, err := a.cloudCall(r.Context(), provider, "POST", path, payload)
	if err != nil {
		a.store.UpdateResource("cloud_requests", rec.ID, map[string]any{"status": "failed", "note": err.Error()})
		writeError(w, r, 502, "cloud_provider_error", err.Error())
		return
	}
	if code >= 300 {
		note := fmt.Sprintf("%s returned %d: %s", provider, code, truncateStr(string(raw), 300))
		a.store.UpdateResource("cloud_requests", rec.ID, map[string]any{"status": "failed", "note": note})
		writeError(w, r, 502, "cloud_provider_error", note)
		return
	}
	updated, _ := a.store.UpdateResource("cloud_requests", rec.ID, map[string]any{
		"status": "created", "provider_response": truncateStr(string(raw), 1000)})
	a.recordAudit(actor, "cloud.server.create", provider+"/"+body.Name, "provider accepted", clientIP(r))
	writeJSON(w, 201, map[string]any{"data": publicResource(*updated),
		"message": "Creation accepted by " + provider + ". Then install LiraPanel on it / enroll as remote server."})
}

func (a *app) handleCloudRequests(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"data": a.visibleResources(userFrom(r.Context()), "cloud_requests")})
}

func (a *app) handleCloudflareSync(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ZoneID   string `json:"zone_id"`
		CFZoneID string `json:"cf_zone_id"`
		DryRun   bool   `json:"dry_run"` // preview/diff only, no CF writes
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.ZoneID == "" || body.CFZoneID == "" {
		writeError(w, r, 400, "validation", "zone_id (panel) and cf_zone_id (Cloudflare) required")
		return
	}
	zone, ok := a.resourceForActor(w, r, "dns_zones", body.ZoneID)
	if !ok {
		return
	}
	zoneName := fieldStr(*zone, "name")
	var records []Resource
	for _, rec := range a.store.Resources("dns_records") {
		if fieldStr(rec, "zone_id") == body.ZoneID {
			records = append(records, rec)
		}
	}
	if len(records) == 0 {
		writeError(w, r, 400, "validation", "panel zone has no records to sync")
		return
	}
	code, raw, err := a.cloudCall(r.Context(), "cloudflare", "GET",
		"/zones/"+url.PathEscape(body.CFZoneID)+"/dns_records?per_page=500", nil)
	if err != nil {
		writeError(w, r, 503, "cloud_not_configured", err.Error())
		return
	}
	if code >= 300 {
		writeError(w, r, 502, "cloud_provider_error",
			fmt.Sprintf("cloudflare returned %d: %s", code, truncateStr(string(raw), 300)))
		return
	}
	var cfDoc struct {
		Result []struct {
			ID, Type, Name, Content string
		} `json:"result"`
	}
	// CF fields are lowercase in JSON; decode via map to be safe.
	var cfRaw struct {
		Result []map[string]any `json:"result"`
	}
	_ = json.Unmarshal(raw, &cfRaw)
	existing := map[string][2]string{}
	for _, e := range cfRaw.Result {
		key := fmt.Sprint(e["type"]) + " " + strings.ToLower(fmt.Sprint(e["name"]))
		existing[key] = [2]string{fmt.Sprint(e["id"]), fmt.Sprint(e["content"])}
	}
	_ = cfDoc
	created, updatedCount, unchanged, failed := 0, 0, 0, 0
	var failures []string
	for _, rec := range records {
		typ := strings.ToUpper(fieldStr(rec, "type"))
		name := fieldStr(rec, "name")
		fqdn := name
		if name == "@" || name == "" {
			fqdn = zoneName
		} else if !strings.HasSuffix(name, zoneName) {
			fqdn = name + "." + zoneName
		}
		content := fieldStr(rec, "value")
		ttl := 3600
		if v, ok := rec.Fields["ttl"].(float64); ok && v >= 60 {
			ttl = int(v)
		}
		payload := map[string]any{"type": typ, "name": fqdn, "content": content, "ttl": ttl}
		cur, exists := existing[typ+" "+strings.ToLower(fqdn)]
		if exists && cur[1] == content {
			unchanged++
			continue
		}
		if body.DryRun {
			if exists {
				updatedCount++
			} else {
				created++
			}
			continue
		}
		method, path := "POST", "/zones/"+url.PathEscape(body.CFZoneID)+"/dns_records"
		if exists {
			method, path = "PUT", path+"/"+url.PathEscape(cur[0])
		}
		c, respRaw, cerr := a.cloudCall(r.Context(), "cloudflare", method, path, payload)
		if cerr != nil || c >= 300 {
			failed++
			failures = append(failures, fqdn+" "+typ+": "+truncateStr(string(respRaw), 120))
			continue
		}
		if exists {
			updatedCount++
		} else {
			created++
		}
	}
	sort.Strings(failures)
	if failures == nil {
		failures = []string{}
	}
	a.recordAudit(userFrom(r.Context()), "cloud.cloudflare.dns_sync", zoneName,
		fmt.Sprintf("created=%d updated=%d unchanged=%d failed=%d", created, updatedCount, unchanged, failed), clientIP(r))
	writeJSON(w, 200, map[string]any{"data": map[string]any{
		"zone": zoneName, "dry_run": body.DryRun, "created": created, "updated": updatedCount,
		"unchanged": unchanged, "failed": failed, "failures": failures},
		"message": fmt.Sprintf("Cloudflare sync %s: %d created, %d updated, %d unchanged, %d failed. CF-only records untouched.",
			zoneName, created, updatedCount, unchanged, failed)})
}
