// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"encoding/json"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", "Invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func decodeMap(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	var m map[string]any
	if !decodeJSON(w, r, &m) {
		return nil, false
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, true
}

// paginate applies ?limit=&offset= (default limit 50, max 200).
func paginate[T any](r *http.Request, items []T) ([]T, int) {
	limit, offset := 50, 0
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = min(v, 200)
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && v > 0 {
		offset = v
	}
	total := len(items)
	if offset >= total {
		return []T{}, total
	}
	end := min(offset+limit, total)
	return items[offset:end], total
}

func listResponse[T any](w http.ResponseWriter, r *http.Request, items []T) {
	page, total := paginate(r, items)
	if page == nil {
		page = []T{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": page, "total": total})
}

// orgForCreate: non-admins always create inside their own organization;
// super_admin may target another organization explicitly.
func orgForCreate(user *User, requested string) string {
	if user.Role == RoleSuperAdmin && requested != "" {
		return requested
	}
	return user.OrganizationID
}

// --- Auth ---

func (a *app) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(body.Email))
	// v1.2.0: "admin" (installer success-box username) maps to the
	// super-admin account; the full login email keeps working.
	user, ok := resolveLoginUser(a.store, email)
	// Timing equalisation (rc2): exactly one Argon2id verification on
	// every path — against a dummy hash when the email is unknown —
	// so response time does not reveal whether an account exists.
	hash, salt := dummyPasswordHash, dummyPasswordSalt
	if ok {
		hash, salt = user.PasswordHash, user.Salt
	}
	passwordOK := verifyPassword(body.Password, hash, salt)
	if ok && user.Status == "suspended" && passwordOK {
		a.recordLogin(email, clientIP(r), false, "account suspended")
		writeError(w, r, http.StatusForbidden, "account_suspended", "This account is suspended. Contact your hosting provider.")
		return
	}
	if !ok || !passwordOK {
		a.recordLogin(email, clientIP(r), false, "invalid credentials")
		writeError(w, r, http.StatusUnauthorized, "invalid_credentials", "Username/email or password is incorrect")
		return
	}
	// rc24 panel port routing: password is verified, so revealing
	// which port this account belongs on is safe — and checking
	// before TOTP means nobody types a 2FA code on the wrong port.
	// No/other X-Lira-Panel-Port (panel domain, demo, direct API)
	// allows every role; see panel_port_rc24.go.
	if !panelPortAllowed(panelPort(r), user.Role) {
		a.recordLogin(email, clientIP(r), false, "wrong panel port")
		writeWrongPanelPort(w, r, user.Role)
		return
	}
	if user.TOTPEnabled {
		code := strings.TrimSpace(body.TOTPCode)
		if code == "" {
			writeError(w, r, http.StatusUnauthorized, "totp_required", "Enter the 6-digit code from your authenticator app (or a recovery code)")
			return
		}
		if !verifyTOTP(user.TOTPSecret, code, time.Now()) {
			if remaining, used := consumeRecoveryCode(user.RecoveryCodeHashes, code); used {
				a.store.UpdateUser(user.ID, map[string]any{"recovery_code_hashes": remaining})
				a.recordAudit(user, "auth.login.recovery_code", user.Email, "Recovery code used at login", clientIP(r))
			} else {
				a.recordLogin(email, clientIP(r), false, "invalid 2FA code")
				writeError(w, r, http.StatusUnauthorized, "invalid_totp", "That 2FA code did not match")
				return
			}
		}
	}
	a.recordLogin(email, clientIP(r), true, "login ok")
	token := a.sessions.createWithMeta(user.ID, clientIP(r), r.UserAgent())
	writeJSON(w, http.StatusOK, map[string]any{
		"token": token, "token_type": "Bearer", "expires_in": 43200, "user": publicUser(user),
		"must_change_password": user.MustChangePassword,
	})
}

func (a *app) handleLogout(w http.ResponseWriter, r *http.Request) {
	a.sessions.delete(bearerToken(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": publicUser(userFrom(r.Context()))})
}

// --- Organizations ---

func (a *app) handleListOrgs(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var out []Organization
	for _, o := range a.store.Organizations() {
		if canAccessOrg(user, o.ID) {
			out = append(out, o)
		}
	}
	listResponse(w, r, out)
}

func (a *app) handleCreateOrg(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
		Plan string `json:"plan"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "name is required")
		return
	}
	if body.Plan == "" {
		body.Plan = "community"
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": a.store.CreateOrganization(
		Organization{Name: body.Name, Slug: body.Slug, Plan: body.Plan})})
}

func (a *app) handleGetOrg(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	org, ok := a.store.Organization(r.PathValue("id"))
	if !ok || !canAccessOrg(user, org.ID) {
		writeError(w, r, http.StatusNotFound, "not_found", "Organization not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": org})
}

func (a *app) handlePatchOrg(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	id := r.PathValue("id")
	if !canAccessOrg(user, id) {
		writeError(w, r, http.StatusNotFound, "not_found", "Organization not found")
		return
	}
	patch, ok := decodeMap(w, r)
	if !ok {
		return
	}
	org, found := a.store.UpdateOrganization(id, patch)
	if !found {
		writeError(w, r, http.StatusNotFound, "not_found", "Organization not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": org})
}

// --- Servers ---

func (a *app) handleListServers(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var out []Server
	for _, s := range a.store.Servers() {
		if canAccessOrg(user, s.OrganizationID) {
			if a.prov != nil && s.ID == "srv_local" {
				m := collectMetrics()
				s.CPUPercent, s.MemoryPercent, s.DiskPercent = m.CPUPercent, m.MemoryPercent, m.DiskPercent
				s.UptimeSeconds = int64(m.UptimeSeconds)
				s.Status, s.IP, s.OS = "online", m.IP, m.OS
			}
			out = append(out, serverWithFreshness(s))
		}
	}
	listResponse(w, r, out)
}

func (a *app) handleCreateServer(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var body struct {
		Name           string `json:"name"`
		Hostname       string `json:"hostname"`
		IP             string `json:"ip"`
		OS             string `json:"os"`
		Region         string `json:"region"`
		OrganizationID string `json:"organization_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Name) == "" || strings.TrimSpace(body.Hostname) == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "name and hostname are required")
		return
	}
	srv := a.store.CreateServer(Server{
		OrganizationID: orgForCreate(user, body.OrganizationID),
		Name:           body.Name, Hostname: body.Hostname, IP: body.IP, OS: body.OS, Region: body.Region,
	})
	job := a.store.CreateJob(Job{OrganizationID: srv.OrganizationID, Type: "server.register",
		Target: srv.Hostname, Message: "Server registered; agent install is Milestone 2"})
	writeJSON(w, http.StatusCreated, map[string]any{"data": srv, "job": job})
}

func (a *app) serverForUser(w http.ResponseWriter, r *http.Request) (*Server, bool) {
	user := userFrom(r.Context())
	srv, ok := a.store.Server(r.PathValue("id"))
	if !ok || !canAccessOrg(user, srv.OrganizationID) {
		writeError(w, r, http.StatusNotFound, "not_found", "Server not found")
		return nil, false
	}
	return srv, true
}

func (a *app) handleGetServer(w http.ResponseWriter, r *http.Request) {
	if srv, ok := a.serverForUser(w, r); ok {
		writeJSON(w, http.StatusOK, map[string]any{"data": srv})
	}
}

func (a *app) handlePatchServer(w http.ResponseWriter, r *http.Request) {
	srv, ok := a.serverForUser(w, r)
	if !ok {
		return
	}
	patch, ok := decodeMap(w, r)
	if !ok {
		return
	}
	updated, _ := a.store.UpdateServer(srv.ID, patch)
	writeJSON(w, http.StatusOK, map[string]any{"data": updated})
}

func (a *app) handleDeleteServer(w http.ResponseWriter, r *http.Request) {
	srv, ok := a.serverForUser(w, r)
	if !ok {
		return
	}
	a.store.DeleteServer(srv.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleServerMetrics(w http.ResponseWriter, r *http.Request) {
	srv, ok := a.serverForUser(w, r)
	if !ok {
		return
	}
	if a.prov != nil {
		m := collectMetrics()
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"server_id": srv.ID, "cpu_percent": m.CPUPercent,
			"memory_percent": m.MemoryPercent, "disk_percent": m.DiskPercent,
			"uptime_seconds": m.UptimeSeconds, "reported_at": m.CollectedAt,
			"source": "real-local", "system": m,
		}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"server_id": srv.ID, "cpu_percent": srv.CPUPercent,
		"memory_percent": srv.MemoryPercent, "disk_percent": srv.DiskPercent,
		"uptime_seconds": srv.UptimeSeconds, "reported_at": srv.UpdatedAt,
		"source": "demo-seed",
	}})
}

func (a *app) handleServerServices(w http.ResponseWriter, r *http.Request) {
	srv, ok := a.serverForUser(w, r)
	if !ok {
		return
	}
	if a.prov != nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": a.prov.ServiceStatuses(r.Context()), "source": "real-local"})
		return
	}
	services := []map[string]any{
		{"name": "nginx", "label": "Nginx", "status": "running"},
		{"name": "php-fpm", "label": "PHP-FPM", "status": "running"},
		{"name": "mariadb", "label": "MariaDB", "status": "running"},
	}
	if srv.Status != "online" {
		for _, s := range services {
			s["status"] = "unknown"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": services, "source": "demo-seed"})
}

func (a *app) handleServerAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		srv, ok := a.serverForUser(w, r)
		if !ok {
			return
		}
		job := a.store.CreateJob(Job{OrganizationID: srv.OrganizationID, Type: "server." + action,
			Target: srv.Hostname, Message: "Queued — agent execution lands in Milestone 2"})
		writeJSON(w, http.StatusAccepted, map[string]any{"data": job})
	}
}

// --- Websites ---

func (a *app) handleListWebsites(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var out []Website
	for _, s := range a.store.Websites() {
		if a.canAccessWebsite(user, s) {
			out = append(out, s)
		}
	}
	listResponse(w, r, out)
}

func (a *app) handleCreateWebsite(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var body struct {
		Domain         string `json:"domain"`
		ServerID       string `json:"server_id"`
		PHPVersion     string `json:"php_version"`
		OrganizationID string `json:"organization_id"`
		OwnerID        string `json:"owner_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Domain = strings.ToLower(strings.TrimSpace(body.Domain))
	if !validDomain(body.Domain) {
		writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid domain like example.com or shop.example.com (lowercase, no http://, no spaces)")
		return
	}
	// Single-server release: default to the local server record.
	if body.ServerID == "" {
		for _, srv := range a.store.Servers() {
			if canAccessOrg(user, srv.OrganizationID) {
				body.ServerID = srv.ID
				break
			}
		}
	}
	srv, ok := a.store.Server(body.ServerID)
	if !ok || !canAccessOrg(user, srv.OrganizationID) {
		writeError(w, r, http.StatusBadRequest, "validation", "server_id does not exist or is not accessible")
		return
	}
	if conflictWith, conflict := a.websiteNameConflict(body.Domain, true); conflict {
		writeError(w, r, http.StatusConflict, "conflict", "Website "+body.Domain+" already exists in the panel (website/alias of "+conflictWith+")")
		return
	}
	body.PHPVersion = strings.TrimSpace(body.PHPVersion)
	if body.PHPVersion == "" {
		body.PHPVersion = "8.3"
		if a.prov != nil {
			body.PHPVersion = a.prov.defaultPHPVersion()
		}
	}
	if !phpVersionRe.MatchString(body.PHPVersion) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"php_version must look like 8.2, 8.3 or 8.4")
		return
	}
	// A non-default version must actually be installed, exactly like
	// the PHP-version switch endpoint. The default version is always
	// allowed: on a --without-php / fresh install the site is created
	// on the shared socket instead of failing (v1.2.4 regression).
	if a.prov != nil && body.PHPVersion != a.prov.defaultPHPVersion() &&
		!a.prov.phpVersionInstalled(body.PHPVersion) {
		writeError(w, r, http.StatusConflict, "php_not_installed",
			"PHP "+body.PHPVersion+" is not installed. Install it in PHP Manager first, or create the website with PHP "+a.prov.defaultPHPVersion()+".")
		return
	}
	ownerID, ok := a.resolveOwner(w, r, body.OwnerID)
	if !ok {
		return
	}
	if err := a.quotaCheck(ownerID, "websites"); err != nil {
		writeError(w, r, http.StatusForbidden, "quota_exceeded", err.Error())
		return
	}
	docRoot := "/var/www/" + body.Domain + "/public_html"
	status, msg := "active", "Nginx vhost + PHP-FPM + document root created. Point DNS A record to this server, then open http://"+body.Domain
	if a.prov != nil {
		if err := a.prov.CreateWebsiteWithPHP(r.Context(), body.Domain, body.PHPVersion); err != nil {
			a.job(orgForCreate(user, body.OrganizationID), "website.create", body.Domain, "failed", err.Error())
			// 500, not 502: provisioning runs on this server, there is
			// no upstream gateway. The provisioner has already rolled
			// back pool/vhost, so the message names the exact cause
			// and the user can fix it and retry the same domain.
			writeError(w, r, http.StatusInternalServerError, "provision_failed",
				"Website creation failed: "+err.Error())
			return
		}
		docRoot = a.prov.docRoot(body.Domain)
	} else {
		msg = "Demo mode: recorded only, no vhost created"
	}
	web := a.store.CreateWebsite(Website{
		OrganizationID: orgForCreate(user, body.OrganizationID), OwnerID: ownerID, Kind: "primary",
		ServerID: body.ServerID, Domain: body.Domain, PHPVersion: body.PHPVersion,
		DocumentRoot: docRoot, Status: status,
	})
	// CreateWebsite defaults status only when empty; ensure active persisted.
	web2, _ := a.store.UpdateWebsite(web.ID, map[string]any{"status": status})
	job := a.job(web.OrganizationID, "website.create", web.Domain, "succeeded", msg)
	writeJSON(w, http.StatusCreated, map[string]any{"data": web2, "job": job})
}

func (a *app) websiteForUser(w http.ResponseWriter, r *http.Request) (*Website, bool) {
	user := userFrom(r.Context())
	web, ok := a.store.Website(r.PathValue("id"))
	if !ok || !a.canAccessWebsite(user, *web) {
		writeError(w, r, http.StatusNotFound, "not_found", "Website not found")
		return nil, false
	}
	return web, true
}

func (a *app) handleGetWebsite(w http.ResponseWriter, r *http.Request) {
	if web, ok := a.websiteForUser(w, r); ok {
		writeJSON(w, http.StatusOK, map[string]any{"data": web})
	}
}

func (a *app) handlePatchWebsite(w http.ResponseWriter, r *http.Request) {
	web, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	patch, ok := decodeMap(w, r)
	if !ok {
		return
	}
	// Allowlist, never mass-assign the raw body: UpdateWebsite also
	// honours owner_id/status/ssl/php_version/ip_*, so passing the
	// body through let any owner transfer their site to another
	// account, fake SSL/active status, or store a php_version like
	// "../../etc" that later flows into PHP-FPM pool paths.
	// php_version/aliases/phpinfo have dedicated endpoints that
	// re-provision the vhost; a record-only patch would desync.
	actor := userFrom(r.Context())
	clean := map[string]any{}
	for k, v := range patch {
		switch k {
		case "php_version", "aliases", "phpinfo", "wordpress",
			"disk_mb", "php_memory_mb", "php_upload_mb", "php_post_mb",
			"php_max_execution_seconds", "php_max_input_seconds":
			writeError(w, r, http.StatusBadRequest, "validation",
				k+" cannot be patched directly; use the website's dedicated settings endpoint so the server config stays in sync")
			return
		case "status", "ssl", "owner_id", "ip_address", "ip_id":
			if actor.Role != RoleSuperAdmin {
				writeError(w, r, http.StatusForbidden, "forbidden",
					"Only an admin can change a website's "+k)
				return
			}
			clean[k] = v
		default:
			writeError(w, r, http.StatusBadRequest, "validation", "Unknown website field: "+k)
			return
		}
	}
	if v, present := clean["status"]; present {
		if st, isStr := v.(string); !isStr || (st != "active" && st != "suspended") {
			writeError(w, r, http.StatusBadRequest, "validation", "status must be active or suspended")
			return
		}
	}
	if v, present := clean["ssl"]; present {
		if _, isBool := v.(bool); !isBool {
			writeError(w, r, http.StatusBadRequest, "validation", "ssl must be a boolean")
			return
		}
	}
	if v, present := clean["owner_id"]; present {
		ownerID, isStr := v.(string)
		if !isStr {
			writeError(w, r, http.StatusBadRequest, "validation", "owner_id must be a user id")
			return
		}
		if _, exists := a.store.UserByID(ownerID); !exists {
			writeError(w, r, http.StatusBadRequest, "validation", "owner_id user does not exist")
			return
		}
	}
	if v, present := clean["ip_address"]; present {
		ip, isStr := v.(string)
		if !isStr || (ip != "" && net.ParseIP(ip) == nil) {
			writeError(w, r, http.StatusBadRequest, "validation", "ip_address must be a valid IP address")
			return
		}
	}
	updated, _ := a.store.UpdateWebsite(web.ID, clean)
	writeJSON(w, http.StatusOK, map[string]any{"data": updated})
}

func (a *app) handleDeleteWebsite(w http.ResponseWriter, r *http.Request) {
	web, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	deleteFiles := r.URL.Query().Get("delete_files") == "true"
	if a.prov != nil {
		if err := a.prov.DeleteWebsite(r.Context(), web.Domain, deleteFiles); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
	}
	a.store.DeleteWebsite(web.ID)
	msg := "Website removed; files kept on server"
	if deleteFiles {
		msg = "Website and files deleted"
	}
	a.job(web.OrganizationID, "website.delete", web.Domain, "succeeded", msg)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}

func (a *app) handleWebsiteStatus(status string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		web, ok := a.websiteForUser(w, r)
		if !ok {
			return
		}
		if a.prov != nil {
			if err := a.prov.ApplySite(r.Context(), web.Domain, a.siteOpts(*web, status == "suspended")); err != nil {
				writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
				return
			}
		}
		updated, _ := a.store.UpdateWebsite(web.ID, map[string]any{"status": status})
		job := a.job(web.OrganizationID, "website."+status, web.Domain, "succeeded", "Website "+status)
		writeJSON(w, http.StatusOK, map[string]any{"data": updated, "job": job})
	}
}

// --- Generic tenant resources (domains, databases, mailboxes, DNS, SSL,
// backups, containers). Typed provisioning logic arrives per milestone;
// the API contract, tenant isolation and validation are real today. ---

var resourceSchemas = map[string][]string{ // collection -> required fields
	"domains":     {"name"},
	"databases":   {"name"},
	"mailboxes":   {"address"},
	"dns_zones":   {"name"},
	"dns_records": {"zone_id", "type", "name", "value"},
	"ssl":         {"domain"},
	"backups":     {"target", "kind"},
	"containers":  {"name", "image"},
}

func (a *app) handleListResources(collection string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := userFrom(r.Context())
		var out []Resource
		for _, res := range a.store.Resources(collection) {
			if a.canAccessOwner(user, res.OrganizationID, res.OwnerID) {
				out = append(out, res)
			}
		}
		listResponse(w, r, out)
	}
}

func (a *app) handleCreateResource(collection string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := userFrom(r.Context())
		fields, ok := decodeMap(w, r)
		if !ok {
			return
		}
		orgReq, _ := fields["organization_id"].(string)
		delete(fields, "organization_id")
		for _, req := range resourceSchemas[collection] {
			if v, present := fields[req]; !present || v == "" {
				writeError(w, r, http.StatusBadRequest, "validation", req+" is required")
				return
			}
		}
		if _, present := fields["status"]; !present {
			fields["status"] = "active"
		}
		res := a.store.CreateResource(collection, Resource{
			OrganizationID: orgForCreate(user, orgReq), Fields: fields})
		job := a.store.CreateJob(Job{OrganizationID: res.OrganizationID,
			Type: collection + ".create", Target: res.ID,
			Message: "Queued — agent execution lands in a later milestone"})
		writeJSON(w, http.StatusCreated, map[string]any{"data": res, "job": job})
	}
}

func (a *app) handleDeleteResource(collection string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := userFrom(r.Context())
		res, ok := a.store.Resource(collection, r.PathValue("id"))
		if !ok || !canAccessOrg(user, res.OrganizationID) {
			writeError(w, r, http.StatusNotFound, "not_found", "Resource not found")
			return
		}
		a.store.DeleteResource(collection, res.ID)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// --- Jobs ---

func (a *app) handleListJobs(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var out []Job
	for _, j := range a.store.Jobs() {
		if canAccessOrg(user, j.OrganizationID) {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	listResponse(w, r, out)
}

func (a *app) jobForUser(w http.ResponseWriter, r *http.Request) (*Job, bool) {
	user := userFrom(r.Context())
	job, ok := a.store.Job(r.PathValue("id"))
	if !ok || !canAccessOrg(user, job.OrganizationID) {
		writeError(w, r, http.StatusNotFound, "not_found", "Job not found")
		return nil, false
	}
	return job, true
}

func (a *app) handleGetJob(w http.ResponseWriter, r *http.Request) {
	if job, ok := a.jobForUser(w, r); ok {
		writeJSON(w, http.StatusOK, map[string]any{"data": job})
	}
}

func (a *app) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	job, ok := a.jobForUser(w, r)
	if !ok {
		return
	}
	if job.Status != "queued" && job.Status != "running" {
		writeError(w, r, http.StatusConflict, "conflict", "Only queued or running jobs can be cancelled")
		return
	}
	updated, _ := a.store.UpdateJob(job.ID, "cancelled")
	writeJSON(w, http.StatusOK, map[string]any{"data": updated})
}

func (a *app) handleJobLogs(w http.ResponseWriter, r *http.Request) {
	job, ok := a.jobForUser(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]any{
		{"at": job.CreatedAt, "level": "info", "message": "Job " + job.Type + " created for " + job.Target},
		{"at": job.UpdatedAt, "level": "info", "message": job.Message},
	}})
}

// --- Monitoring ---

func (a *app) handleMonitoringOverview(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	servers := []Server{}
	for _, s := range a.store.Servers() {
		if canAccessOrg(user, s.OrganizationID) {
			servers = append(servers, s)
		}
	}
	websites, online := 0, 0
	var cpu, mem, disk float64
	for _, s := range servers {
		if s.Status == "online" {
			online++
		}
		cpu += s.CPUPercent
		mem += s.MemoryPercent
		disk += s.DiskPercent
	}
	for _, web := range a.store.Websites() {
		if a.canAccessWebsite(user, web) {
			websites++
		}
	}
	avg := func(v float64) float64 {
		if len(servers) == 0 {
			return 0
		}
		return v / float64(len(servers))
	}
	count := func(collection string) int {
		n := 0
		for _, res := range a.store.Resources(collection) {
			if a.canAccessOwner(user, res.OrganizationID, res.OwnerID) {
				n++
			}
		}
		return n
	}
	jobs := []Job{}
	for _, j := range a.store.Jobs() {
		if canAccessOrg(user, j.OrganizationID) {
			jobs = append(jobs, j)
		}
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].CreatedAt.After(jobs[j].CreatedAt) })
	if len(jobs) > 5 {
		jobs = jobs[:5]
	}
	source := "demo-seed"
	sys := collectMetrics()
	avgCPU, avgMem, avgDisk := avg(cpu), avg(mem), avg(disk)
	if a.prov != nil {
		source = "real-local"
		avgCPU, avgMem, avgDisk = sys.CPUPercent, sys.MemoryPercent, sys.DiskPercent
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"servers_total": len(servers), "servers_online": online,
		"servers_offline": len(servers) - online,
		"websites_total":  websites, "domains_total": count("domains"),
		"databases_total": count("databases"), "mailboxes_total": count("mailboxes"),
		"containers_total": count("containers"), "backups_total": count("backups"),
		"avg_cpu_percent": avgCPU, "avg_memory_percent": avgMem, "avg_disk_percent": avgDisk,
		"system":      sys,
		"recent_jobs": jobs, "generated_at": time.Now().UTC(), "source": source,
	}})
}
