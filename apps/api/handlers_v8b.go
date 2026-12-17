// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.8.0: advanced RBAC (custom roles + permission checks), OIDC SSO
// skeleton, web-server choice + Apache/OpenLiteSpeed template preview.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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

func (a *app) registerV8bRoutes(mux *http.ServeMux, auth, admin, adminReseller func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/v1/rbac/permissions", auth(a.handleRBACPermissions))
	mux.HandleFunc("GET /api/v1/rbac/roles", auth(a.handleListCustomRoles))
	mux.HandleFunc("POST /api/v1/rbac/roles", admin(a.handleCreateCustomRole))
	mux.HandleFunc("PATCH /api/v1/rbac/roles/{id}", admin(a.handlePatchCustomRole))
	mux.HandleFunc("DELETE /api/v1/rbac/roles/{id}", admin(a.handleDeleteCustomRole))
	mux.HandleFunc("POST /api/v1/rbac/assign", admin(a.handleAssignCustomRole))
	mux.HandleFunc("GET /api/v1/rbac/me", auth(a.handleRBACMe))
	// SSO (OIDC skeleton)
	mux.HandleFunc("GET /api/v1/sso/settings", auth(a.handleGetSSOSettings))
	mux.HandleFunc("PUT /api/v1/sso/settings", admin(a.handlePutSSOSettings))
	mux.HandleFunc("POST /api/v1/sso/test", admin(a.handleSSOTest))
	mux.HandleFunc("GET /api/v1/sso/login", a.handleSSOLogin)
	mux.HandleFunc("GET /api/v1/sso/callback", a.handleSSOCallback)
	// Web server choice + templates
	mux.HandleFunc("GET /api/v1/webserver", auth(a.handleGetWebServer))
	mux.HandleFunc("PUT /api/v1/webserver", admin(a.handlePutWebServer))
	mux.HandleFunc("POST /api/v1/webserver/preview", auth(a.handleWebServerPreview))
}

// --- RBAC ---

// Permission catalogue. Custom roles pick from this list only.
var allPermissions = []string{
	"websites.view", "websites.create", "websites.delete", "websites.php",
	"databases.view", "databases.create", "backups.view", "backups.create",
	"email.view", "email.create", "dns.view", "dns.edit",
	"docker.view", "docker.create", "billing.view", "billing.create",
	"users.view", "users.create", "servers.view", "servers.create",
	"monitoring.view", "ai.use", "cloud.create", "settings.edit",
}

func validPermission(p string) bool {
	for _, v := range allPermissions {
		if v == p {
			return true
		}
	}
	return false
}

// userPermissions: super_admin = all; custom role = its set; legacy users
// without a custom role keep pre-v0.8 role behaviour (nil = unrestricted
// by RBAC, still bounded by role/tenant checks elsewhere).
func (a *app) userPermissions(u *User) []string {
	if u == nil {
		return nil
	}
	if u.Role == RoleSuperAdmin {
		return allPermissions
	}
	if u.CustomRoleID == "" {
		return nil
	}
	role, ok := a.store.Resource("custom_roles", u.CustomRoleID)
	if !ok {
		return []string{} // role deleted: deny permission-gated actions
	}
	return fieldStrSlice(*role, "permissions")
}

func (a *app) hasPermission(u *User, perm string) bool {
	perms := a.userPermissions(u)
	if perms == nil {
		return true // legacy role behaviour
	}
	for _, p := range perms {
		if p == perm {
			return true
		}
	}
	return false
}

// requirePermission gates a handler (auth must already have run).
func (a *app) requirePermission(perm string) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			u := userFrom(r.Context())
			if u == nil || !a.hasPermission(u, perm) {
				writeError(w, r, 403, "permission_denied",
					"Your custom role does not include permission "+perm)
				return
			}
			next(w, r)
		}
	}
}

func (a *app) handleRBACPermissions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"data": allPermissions})
}

func (a *app) handleRBACMe(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	perms := a.userPermissions(u)
	legacy := perms == nil
	if legacy {
		perms = []string{}
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{
		"role": u.Role, "custom_role_id": u.CustomRoleID,
		"permissions": perms, "legacy_role_behaviour": legacy,
		"note": "Users without a custom role keep legacy role access. Assign a custom role to restrict to its permission set."}})
}

func (a *app) handleListCustomRoles(w http.ResponseWriter, r *http.Request) {
	out := []map[string]any{}
	for _, rec := range a.store.Resources("custom_roles") {
		out = append(out, map[string]any{"id": rec.ID, "name": fieldStr(rec, "name"),
			"permissions": fieldStrSlice(rec, "permissions"), "created_at": rec.CreatedAt})
	}
	writeJSON(w, 200, map[string]any{"data": out})
}

func parseRoleBody(w http.ResponseWriter, r *http.Request) (string, []string, bool) {
	var body struct {
		Name        string   `json:"name"`
		Permissions []string `json:"permissions"`
	}
	if !decodeJSON(w, r, &body) {
		return "", nil, false
	}
	body.Name = strings.TrimSpace(body.Name)
	if len(body.Name) < 2 || len(body.Name) > 60 {
		writeError(w, r, 400, "validation", "role name required (2-60 chars)")
		return "", nil, false
	}
	seen := map[string]bool{}
	perms := []string{}
	for _, p := range body.Permissions {
		if !validPermission(p) {
			writeError(w, r, 400, "validation", "unknown permission: "+p)
			return "", nil, false
		}
		if !seen[p] {
			seen[p] = true
			perms = append(perms, p)
		}
	}
	sort.Strings(perms)
	// Store as []any for JSON round-trip through state file.
	return body.Name, perms, true
}

func permsField(perms []string) []any {
	out := make([]any, len(perms))
	for i, p := range perms {
		out[i] = p
	}
	return out
}

func (a *app) handleCreateCustomRole(w http.ResponseWriter, r *http.Request) {
	name, perms, ok := parseRoleBody(w, r)
	if !ok {
		return
	}
	for _, rec := range a.store.Resources("custom_roles") {
		if strings.EqualFold(fieldStr(rec, "name"), name) {
			writeError(w, r, 409, "conflict", "A custom role named "+name+" already exists")
			return
		}
	}
	actor := userFrom(r.Context())
	rec := a.store.CreateResource("custom_roles", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: actor.ID,
		Fields: map[string]any{"name": name, "permissions": permsField(perms)}})
	a.recordAudit(actor, "rbac.role.create", name, strings.Join(perms, ","), clientIP(r))
	writeJSON(w, 201, map[string]any{"data": map[string]any{
		"id": rec.ID, "name": name, "permissions": perms},
		"message": "Custom role " + name + " created"})
}

func (a *app) handlePatchCustomRole(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.store.Resource("custom_roles", r.PathValue("id"))
	if !ok {
		writeError(w, r, 404, "not_found", "Custom role not found")
		return
	}
	name, perms, ok := parseRoleBody(w, r)
	if !ok {
		return
	}
	updated, _ := a.store.UpdateResource("custom_roles", rec.ID,
		map[string]any{"name": name, "permissions": permsField(perms)})
	a.recordAudit(userFrom(r.Context()), "rbac.role.update", name, strings.Join(perms, ","), clientIP(r))
	writeJSON(w, 200, map[string]any{"data": map[string]any{
		"id": updated.ID, "name": name, "permissions": perms}})
}

func (a *app) handleDeleteCustomRole(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.store.Resource("custom_roles", r.PathValue("id"))
	if !ok {
		writeError(w, r, 404, "not_found", "Custom role not found")
		return
	}
	// Unassign users first so nobody is left pointing at a deleted role.
	for _, u := range a.store.Users() {
		if u.CustomRoleID == rec.ID {
			a.store.UpdateUser(u.ID, map[string]any{"custom_role_id": ""})
		}
	}
	a.store.DeleteResource("custom_roles", rec.ID)
	a.recordAudit(userFrom(r.Context()), "rbac.role.delete", fieldStr(*rec, "name"), "", clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true, "message": "Custom role deleted; assigned users returned to legacy role access"})
}

func (a *app) handleAssignCustomRole(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID string `json:"user_id"`
		RoleID string `json:"role_id"` // empty = unassign
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	target, ok := a.store.UserByID(body.UserID)
	if !ok {
		writeError(w, r, 404, "not_found", "User not found")
		return
	}
	if target.Role == RoleSuperAdmin && body.RoleID != "" {
		writeError(w, r, 400, "validation", "super_admin always has all permissions; custom roles apply to reseller/customer users")
		return
	}
	roleName := ""
	if body.RoleID != "" {
		rec, ok := a.store.Resource("custom_roles", body.RoleID)
		if !ok {
			writeError(w, r, 404, "not_found", "Custom role not found")
			return
		}
		roleName = fieldStr(*rec, "name")
	}
	updated, _ := a.store.UpdateUser(target.ID, map[string]any{"custom_role_id": body.RoleID})
	a.recordAudit(userFrom(r.Context()), "rbac.assign", target.Email, "role="+roleName, clientIP(r))
	writeJSON(w, 200, map[string]any{"data": publicUser(updated),
		"message": "Custom role updated for " + target.Email})
}

// --- OIDC SSO ---
// Config + discovery test + authorize redirect + callback that exchanges
// the code, verifies the id_token via JWKS (sso_jwks_v9.go: RS256
// signature, issuer, audience = client_id, exp/nbf), requires the
// id_token email claim to match the userinfo email, then maps to an
// EXISTING panel user by email (no auto-provisioning, no password
// bypass). If the token response has no id_token the callback rejects
// unless the admin explicitly opted in with
// sso.allow_userinfo_only=true (for IdPs that cannot issue id_tokens;
// that path trusts userinfo over TLS only, so it stays off by default).
// Keep local admin login enabled as a break-glass path.

func (a *app) ssoSettings() map[string]any {
	return map[string]any{
		"enabled":             a.store.Setting("sso.enabled") == "true",
		"issuer":              a.store.Setting("sso.issuer"),
		"client_id":           a.store.Setting("sso.client_id"),
		"secret_configured":   a.store.Setting("sso.client_secret_encrypted") != "",
		"redirect_uri":        a.store.Setting("sso.redirect_uri"),
		"allowed_domain":      a.store.Setting("sso.allowed_domain"),
		"allow_userinfo_only": a.store.Setting("sso.allow_userinfo_only") == "true",
		"note":                "OIDC: discovery + login redirect + code exchange + JWKS id_token verification (RS256, issuer, audience=client_id) with id_token email required to match userinfo email, mapped to an existing panel user. No auto-provisioning. A token response without an id_token is rejected unless allow_userinfo_only is explicitly enabled (userinfo-over-TLS only — weaker, off by default). Keep local admin login enabled.",
	}
}

func (a *app) handleGetSSOSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"data": a.ssoSettings()})
}

func (a *app) handlePutSSOSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled       *bool   `json:"enabled"`
		Issuer        string  `json:"issuer"`
		ClientID      string  `json:"client_id"`
		ClientSecret  *string `json:"client_secret"`
		RedirectURI   string  `json:"redirect_uri"`
		AllowedDomain string  `json:"allowed_domain"`
		// AllowUserinfoOnly: explicit opt-in to accept a token response
		// with no id_token (userinfo-only). Default off.
		AllowUserinfoOnly *bool `json:"allow_userinfo_only"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Issuer != "" {
		u, err := url.Parse(body.Issuer)
		if err != nil || (u.Scheme != "https" && u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") {
			writeError(w, r, 400, "validation", "issuer must be https (http only for localhost test IdP)")
			return
		}
		a.store.SetSetting("sso.issuer", strings.TrimSuffix(body.Issuer, "/"))
	}
	if body.ClientID != "" {
		a.store.SetSetting("sso.client_id", body.ClientID)
	}
	if body.RedirectURI != "" {
		a.store.SetSetting("sso.redirect_uri", body.RedirectURI)
	}
	if body.AllowedDomain != "" {
		if !validDomain(strings.ToLower(body.AllowedDomain)) {
			writeError(w, r, 400, "validation", "allowed_domain must be a domain like example.com")
			return
		}
		a.store.SetSetting("sso.allowed_domain", strings.ToLower(body.AllowedDomain))
	}
	if body.ClientSecret != nil && *body.ClientSecret != "" {
		enc, err := encryptSecret(*body.ClientSecret)
		if err != nil {
			writeError(w, r, 500, "secret_error", err.Error())
			return
		}
		a.store.SetSetting("sso.client_secret_encrypted", enc)
	}
	if body.Enabled != nil {
		a.store.SetSetting("sso.enabled", fmt.Sprint(*body.Enabled))
	}
	if body.AllowUserinfoOnly != nil {
		a.store.SetSetting("sso.allow_userinfo_only", fmt.Sprint(*body.AllowUserinfoOnly))
	}
	a.recordAudit(userFrom(r.Context()), "sso.settings", "sso", "SSO settings updated (secret never logged)", clientIP(r))
	a.handleGetSSOSettings(w, r)
}

type oidcDiscovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

func (a *app) oidcDiscover(ctx interface {
	Done() <-chan struct{}
}, r *http.Request) (*oidcDiscovery, error) {
	issuer := a.store.Setting("sso.issuer")
	if issuer == "" {
		return nil, fmt.Errorf("SSO issuer not configured")
	}
	req, err := http.NewRequestWithContext(r.Context(), "GET",
		strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, err
	}
	resp, err := externalHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("discovery unreachable: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("discovery returned %d: %s", resp.StatusCode, truncateStr(string(raw), 200))
	}
	var doc oidcDiscovery
	if json.Unmarshal(raw, &doc) != nil || doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" {
		return nil, fmt.Errorf("discovery document missing authorization/token endpoints")
	}
	return &doc, nil
}

func (a *app) handleSSOTest(w http.ResponseWriter, r *http.Request) {
	doc, err := a.oidcDiscover(r.Context(), r)
	if err != nil {
		writeError(w, r, 502, "sso_discovery_failed", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{
		"ok": true, "issuer": doc.Issuer,
		"authorization_endpoint": doc.AuthorizationEndpoint,
		"token_endpoint":         doc.TokenEndpoint,
		"userinfo_endpoint":      doc.UserinfoEndpoint,
		"jwks_uri":               doc.JWKSURI,
	}, "message": "OIDC discovery OK. Full login still needs client_id/secret + redirect URI registered at the IdP."})
}

// PKCE + state kept in settings-free in-memory map via sessions store hack:
// state -> code_verifier, 10-minute expiry, single use.
var ssoStates = map[string]struct {
	Verifier string
	Expires  time.Time
}{}

func (a *app) handleSSOLogin(w http.ResponseWriter, r *http.Request) {
	if a.store.Setting("sso.enabled") != "true" {
		writeError(w, r, 503, "sso_disabled", "SSO is not enabled. Use local login.")
		return
	}
	doc, err := a.oidcDiscover(r.Context(), r)
	if err != nil {
		writeError(w, r, 502, "sso_discovery_failed", err.Error())
		return
	}
	stateBytes := make([]byte, 16)
	_, _ = rand.Read(stateBytes)
	state := hex.EncodeToString(stateBytes)
	verifierBytes := make([]byte, 32)
	_, _ = rand.Read(verifierBytes)
	verifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	challengeSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])
	ssoStates[state] = struct {
		Verifier string
		Expires  time.Time
	}{verifier, time.Now().Add(10 * time.Minute)}
	q := url.Values{
		"response_type": {"code"}, "client_id": {a.store.Setting("sso.client_id")},
		"redirect_uri": {a.store.Setting("sso.redirect_uri")},
		"scope":        {"openid email profile"}, "state": {state},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
	http.Redirect(w, r, doc.AuthorizationEndpoint+"?"+q.Encode(), http.StatusFound)
}

func (a *app) handleSSOCallback(w http.ResponseWriter, r *http.Request) {
	if a.store.Setting("sso.enabled") != "true" {
		writeError(w, r, 503, "sso_disabled", "SSO is not enabled")
		return
	}
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	saved, ok := ssoStates[state]
	if !ok || time.Now().After(saved.Expires) || code == "" {
		writeError(w, r, 400, "sso_state", "Invalid or expired SSO state/code. Start login again.")
		return
	}
	delete(ssoStates, state)
	doc, err := a.oidcDiscover(r.Context(), r)
	if err != nil {
		writeError(w, r, 502, "sso_discovery_failed", err.Error())
		return
	}
	secret, _ := decryptSecret(a.store.Setting("sso.client_secret_encrypted"))
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri":  {a.store.Setting("sso.redirect_uri")},
		"client_id":     {a.store.Setting("sso.client_id")},
		"code_verifier": {saved.Verifier},
	}
	if secret != "" {
		form.Set("client_secret", secret)
	}
	req, _ := http.NewRequestWithContext(r.Context(), "POST", doc.TokenEndpoint,
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := externalHTTP.Do(req)
	if err != nil {
		writeError(w, r, 502, "sso_token_failed", err.Error())
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		writeError(w, r, 502, "sso_token_failed",
			fmt.Sprintf("token endpoint %d: %s", resp.StatusCode, truncateStr(string(raw), 200)))
		return
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
	}
	if json.Unmarshal(raw, &tok) != nil || tok.AccessToken == "" {
		writeError(w, r, 502, "sso_token_failed", "no access_token in token response")
		return
	}
	// Verify the id_token before trusting anything about identity.
	// Absent id_token: reject unless the admin explicitly opted in to
	// userinfo-only mode (sso.allow_userinfo_only=true, default off).
	var idClaims *idTokenClaims
	if strings.TrimSpace(tok.IDToken) == "" {
		if a.store.Setting("sso.allow_userinfo_only") != "true" {
			writeError(w, r, 401, "sso_id_token_missing",
				"IdP token response has no id_token, so identity cannot be verified via JWKS. "+
					"Fix the IdP (scope openid) or, only if the IdP cannot issue id_tokens, "+
					"explicitly enable allow_userinfo_only in SSO settings.")
			return
		}
	} else {
		claims, err := a.v9state().jwks.verifyIDToken(r.Context(),
			a.store.Setting("sso.issuer"), a.store.Setting("sso.client_id"),
			strings.TrimSpace(tok.IDToken))
		if err != nil {
			writeError(w, r, 401, "sso_id_token_invalid",
				"id_token verification failed: "+err.Error())
			return
		}
		if strings.TrimSpace(claims.Email) == "" {
			writeError(w, r, 401, "sso_id_token_invalid",
				"id_token has no email claim; cannot match it to userinfo/panel account")
			return
		}
		idClaims = claims
	}
	// Userinfo email -> existing panel user only (no auto-provisioning).
	uiReq, _ := http.NewRequestWithContext(r.Context(), "GET", doc.UserinfoEndpoint, nil)
	uiReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	uiResp, err := externalHTTP.Do(uiReq)
	if err != nil {
		writeError(w, r, 502, "sso_userinfo_failed", err.Error())
		return
	}
	defer uiResp.Body.Close()
	uiRaw, _ := io.ReadAll(io.LimitReader(uiResp.Body, 1<<20))
	var ui struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if json.Unmarshal(uiRaw, &ui) != nil || ui.Email == "" {
		writeError(w, r, 502, "sso_userinfo_failed", "userinfo has no email")
		return
	}
	email := strings.ToLower(strings.TrimSpace(ui.Email))
	if idClaims != nil && !strings.EqualFold(strings.TrimSpace(idClaims.Email), email) {
		writeError(w, r, 401, "sso_email_mismatch",
			"id_token email does not match userinfo email; refusing SSO login")
		return
	}
	if domain := a.store.Setting("sso.allowed_domain"); domain != "" &&
		!strings.HasSuffix(email, "@"+domain) {
		writeError(w, r, 403, "sso_domain", "SSO email domain not allowed")
		return
	}
	user, ok := a.store.UserByEmail(email)
	if !ok {
		writeError(w, r, 403, "sso_no_account",
			"No panel account for "+email+". SSO does not auto-create accounts — an admin must create the user first.")
		return
	}
	if user.Status == "suspended" {
		writeError(w, r, 403, "account_suspended", "This account is suspended")
		return
	}
	token := a.sessions.createWithMeta(user.ID, clientIP(r), r.UserAgent())
	a.recordLogin(email, clientIP(r), true, "OIDC SSO")
	a.recordAudit(user, "auth.sso.login", email, "OIDC callback", clientIP(r))
	writeJSON(w, 200, map[string]any{"token": token, "user": publicUser(user),
		"message": "SSO login OK. Store the token like a normal panel session."})
}

// --- Web server choice + templates ---

var webServerKinds = map[string]string{
	"nginx": "Nginx (default, tested path)", "apache": "Apache (template)",
	"openlitespeed": "OpenLiteSpeed (template)",
}

func (a *app) currentWebServer() string {
	// Per-server record wins for srv_local; else global setting; else nginx.
	for _, s := range a.store.Servers() {
		if s.ID == "srv_local" && s.WebServer != "" {
			return s.WebServer
		}
	}
	if v := a.store.Setting("web_server"); v != "" {
		return v
	}
	return "nginx"
}

func (a *app) handleGetWebServer(w http.ResponseWriter, r *http.Request) {
	available := []map[string]any{}
	for _, id := range []string{"nginx", "apache", "openlitespeed"} {
		note := map[string]string{
			"nginx":         "Default. All provisioning (vhosts, SSL, cache) targets Nginx.",
			"apache":        "Template generator + validation. Live switch needs manual port-80 migration (installer --with-apache).",
			"openlitespeed": "Template generator + validation. OLS install is manual (installer --with-openlitespeed prints steps).",
		}[id]
		available = append(available, map[string]any{"id": id, "label": webServerKinds[id],
			"installed": webServerInstalled(id), "note": note})
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{
		"current": a.currentWebServer(), "available": available,
		"note": "Recording a choice does not migrate live sites. Nginx stays the tested default; Apache/OLS vhosts are generated templates for a manual, tested switch."}})
}

func (a *app) handlePutWebServer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WebServer string `json:"web_server"`
		ServerID  string `json:"server_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if _, ok := webServerKinds[body.WebServer]; !ok {
		writeError(w, r, 400, "validation", "web_server must be nginx, apache or openlitespeed")
		return
	}
	a.store.SetSetting("web_server", body.WebServer)
	target := body.ServerID
	if target == "" {
		target = "srv_local"
	}
	if _, ok := a.store.Server(target); ok {
		a.store.UpdateServer(target, map[string]any{"web_server": body.WebServer})
	}
	a.recordAudit(userFrom(r.Context()), "webserver.choice", target, body.WebServer, clientIP(r))
	msg := "Web server choice recorded: " + body.WebServer + "."
	if body.WebServer != "nginx" {
		msg += " Live sites still run on Nginx until you do the manual port-80 migration (see INSTALL-VPS). Templates are available in preview."
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
}

var previewDomainRe = regexp.MustCompile(`^[a-z0-9.-]+$`)

func (a *app) handleWebServerPreview(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WebServer  string `json:"web_server"`
		Domain     string `json:"domain"`
		PHPVersion string `json:"php_version"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Domain = strings.ToLower(strings.TrimSpace(body.Domain))
	if _, ok := webServerKinds[body.WebServer]; !ok || !validDomain(body.Domain) || !previewDomainRe.MatchString(body.Domain) {
		writeError(w, r, 400, "validation", "web_server (nginx/apache/openlitespeed) and a valid domain required")
		return
	}
	if body.PHPVersion != "" && !phpVersionRe.MatchString(body.PHPVersion) {
		writeError(w, r, 400, "validation", "php_version must look like 8.3")
		return
	}
	prov := a.prov
	if prov == nil {
		prov = NewProvisioner(provConfigFromEnv())
	}
	var config string
	switch body.WebServer {
	case "apache":
		config = prov.apacheVhost(body.Domain, body.PHPVersion)
	case "openlitespeed":
		config = prov.olsVhost(body.Domain, body.PHPVersion)
	default:
		opts := SiteOpts{IncludeWWW: true, PHPVersion: body.PHPVersion}
		config = prov.nginxVhostOpts(body.Domain, opts)
	}
	errs := validateWebServerTemplate(body.WebServer, body.Domain, config)
	if errs == nil {
		errs = []string{}
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{
		"web_server": body.WebServer, "domain": body.Domain, "config": config,
		"valid": len(errs) == 0, "errors": errs,
		"note": "Structural validation only — the real binary (apachectl configtest / lswsctrl) must still accept it on the server."}})
}
