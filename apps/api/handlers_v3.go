// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.3.0 endpoints: accounts (customers/resellers), plans + quotas,
// subdomains/addon/alias/redirect domains, WordPress one-click, per-site
// PHP settings, password change, panel hostname/SSL, logs + usage.

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var regexpAdminUser = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,60}$`)

// --- Ownership / isolation ---
// super_admin: everything. reseller: self + own customers + their resources.
// customer: only own resources (OwnerID == self). Legacy v0.2 resources with
// no OwnerID belong to the org admin/reseller, never to a customer.

func (a *app) isOwnCustomer(actor *User, ownerID string) bool {
	if ownerID == actor.ID {
		return true
	}
	if actor.Role == RoleReseller {
		if u, ok := a.store.UserByID(ownerID); ok && u.ParentID == actor.ID {
			return true
		}
	}
	return false
}

func (a *app) canAccessOwner(actor *User, orgID, ownerID string) bool {
	if actor.Role == RoleSuperAdmin {
		return true
	}
	if !canAccessOrg(actor, orgID) {
		return false
	}
	if actor.Role == RoleCustomer {
		return ownerID == actor.ID
	}
	// reseller
	if ownerID == "" {
		return true // legacy org resource
	}
	return a.isOwnCustomer(actor, ownerID)
}

func (a *app) canAccessWebsite(actor *User, w Website) bool {
	return a.canAccessOwner(actor, w.OrganizationID, w.OwnerID)
}

// resolveOwner validates an owner_id assignment for create operations.
func (a *app) resolveOwner(w http.ResponseWriter, r *http.Request, requested string) (string, bool) {
	actor := userFrom(r.Context())
	if actor.Role == RoleCustomer {
		return actor.ID, true
	}
	if requested == "" {
		return actor.ID, true
	}
	target, ok := a.store.UserByID(requested)
	if !ok {
		writeError(w, r, http.StatusBadRequest, "validation", "owner_id user does not exist")
		return "", false
	}
	if actor.Role == RoleReseller && target.ID != actor.ID && target.ParentID != actor.ID {
		writeError(w, r, http.StatusForbidden, "forbidden", "You can only assign resources to your own customers")
		return "", false
	}
	if target.Status == "suspended" {
		writeError(w, r, http.StatusBadRequest, "validation", "That account is suspended")
		return "", false
	}
	return target.ID, true
}

// quotaCheck enforces plan count quotas for the owner (0 = unlimited).
func (a *app) quotaCheck(ownerID, kind string) error {
	owner, ok := a.store.UserByID(ownerID)
	if !ok || owner.Role == RoleSuperAdmin || owner.PlanID == "" {
		return nil
	}
	plan, ok := a.store.Plan(owner.PlanID)
	if !ok {
		return nil
	}
	switch kind {
	case "websites":
		if plan.MaxWebsites > 0 {
			n := 0
			for _, s := range a.store.Websites() {
				// Subdomains/redirects don't consume the website quota.
				if s.OwnerID == ownerID && s.Kind != "subdomain" && s.Kind != "redirect" {
					n++
				}
			}
			if n >= plan.MaxWebsites {
				return fmt.Errorf("plan %q allows %d website(s); this account already has %d. Upgrade the plan or delete a website", plan.Name, plan.MaxWebsites, n)
			}
		}
	case "databases":
		if plan.MaxDatabases > 0 {
			n := 0
			for _, res := range a.store.Resources("databases") {
				if res.OwnerID == ownerID {
					n++
				}
			}
			if n >= plan.MaxDatabases {
				return fmt.Errorf("plan %q allows %d database(s); this account already has %d", plan.Name, plan.MaxDatabases, n)
			}
		}
	case "email":
		if plan.MaxEmail > 0 {
			n := 0
			for _, res := range a.store.Resources("mailboxes") {
				if res.OwnerID == ownerID {
					n++
				}
			}
			if n >= plan.MaxEmail {
				return fmt.Errorf("plan %q allows %d mailbox(es); this account already has %d", plan.Name, plan.MaxEmail, n)
			}
		}
	}
	return nil
}

func publicUser(u *User) map[string]any {
	return map[string]any{
		"id": u.ID, "organization_id": u.OrganizationID, "parent_id": u.ParentID,
		"plan_id": u.PlanID, "custom_role_id": u.CustomRoleID, "status": u.Status, "email": u.Email, "name": u.Name,
		"role": u.Role, "must_change_password": u.MustChangePassword, "totp_enabled": u.TOTPEnabled,
		"created_at": u.CreatedAt, "updated_at": u.UpdatedAt,
	}
}

// --- Accounts ---

func (a *app) visibleAccounts(actor *User) []*User {
	var out []*User
	for _, u := range a.store.Users() {
		switch actor.Role {
		case RoleSuperAdmin:
			out = append(out, u)
		case RoleReseller:
			if u.ID == actor.ID || u.ParentID == actor.ID {
				out = append(out, u)
			}
		default:
			if u.ID == actor.ID {
				out = append(out, u)
			}
		}
	}
	return out
}

func (a *app) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	role := r.URL.Query().Get("role")
	var out []map[string]any
	for _, u := range a.visibleAccounts(actor) {
		if role != "" && string(u.Role) != role {
			continue
		}
		m := publicUser(u)
		// Usage counts for the accounts table.
		webs, dbs := 0, 0
		for _, s := range a.store.Websites() {
			if s.OwnerID == u.ID {
				webs++
			}
		}
		for _, res := range a.store.Resources("databases") {
			if res.OwnerID == u.ID {
				dbs++
			}
		}
		m["websites_count"], m["databases_count"] = webs, dbs
		out = append(out, m)
	}
	listResponse(w, r, out)
}

func (a *app) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Role     string `json:"role"`
		PlanID   string `json:"plan_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Email = strings.ToLower(strings.TrimSpace(body.Email))
	if body.Name == "" || !emailRe.MatchString(body.Email) {
		writeError(w, r, http.StatusBadRequest, "validation", "name and a valid email are required")
		return
	}
	if body.Role == "" {
		body.Role = "customer"
	}
	if body.Role != "customer" && body.Role != "reseller" {
		writeError(w, r, http.StatusBadRequest, "validation", "role must be customer or reseller")
		return
	}
	if actor.Role == RoleReseller && body.Role != "customer" {
		writeError(w, r, http.StatusForbidden, "forbidden", "Resellers can only create customer accounts")
		return
	}
	if _, exists := a.store.UserByEmail(body.Email); exists {
		writeError(w, r, http.StatusConflict, "conflict", "An account with this email already exists")
		return
	}
	if body.PlanID != "" {
		if _, ok := a.store.Plan(body.PlanID); !ok {
			writeError(w, r, http.StatusBadRequest, "validation", "plan_id does not exist")
			return
		}
	} else {
		body.PlanID = "plan_starter"
	}
	generated := false
	if body.Password == "" {
		body.Password = randomPassword()
		generated = true
	}
	if len(body.Password) < 12 {
		writeError(w, r, http.StatusBadRequest, "validation", "password must be at least 12 characters")
		return
	}
	hash, salt := hashPassword(body.Password)
	parent := ""
	if actor.Role == RoleReseller {
		parent = actor.ID
	}
	u := a.store.CreateUser(&User{
		OrganizationID: actor.OrganizationID, ParentID: parent, PlanID: body.PlanID,
		Status: "active", MustChangePassword: generated, Email: body.Email,
		Name: body.Name, Role: Role(body.Role), PasswordHash: hash, Salt: salt,
	})
	a.job(actor.OrganizationID, "account.create", u.Email, "succeeded", "Account created ("+body.Role+")")
	resp := map[string]any{"data": publicUser(u)}
	if generated {
		resp["generated_password"] = body.Password // shown once
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (a *app) accountForActor(w http.ResponseWriter, r *http.Request) (*User, bool) {
	actor := userFrom(r.Context())
	id := r.PathValue("id")
	for _, u := range a.visibleAccounts(actor) {
		if u.ID == id {
			return u, true
		}
	}
	writeError(w, r, http.StatusNotFound, "not_found", "Account not found")
	return nil, false
}

func (a *app) handlePatchAccount(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	target, ok := a.accountForActor(w, r)
	if !ok {
		return
	}
	if actor.Role == RoleCustomer && target.ID != actor.ID {
		writeError(w, r, http.StatusForbidden, "forbidden", "Customers can only edit themselves")
		return
	}
	patch, ok := decodeMap(w, r)
	if !ok {
		return
	}
	clean := map[string]any{}
	if v, ok := patch["name"].(string); ok && v != "" {
		clean["name"] = v
	}
	if actor.Role != RoleCustomer {
		if v, ok := patch["plan_id"].(string); ok {
			if _, exists := a.store.Plan(v); !exists && v != "" {
				writeError(w, r, http.StatusBadRequest, "validation", "plan_id does not exist")
				return
			}
			clean["plan_id"] = v
		}
	}
	updated, _ := a.store.UpdateUser(target.ID, clean)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicUser(updated)})
}

func (a *app) handleAccountStatus(status string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor := userFrom(r.Context())
		target, ok := a.accountForActor(w, r)
		if !ok {
			return
		}
		if target.Role == RoleSuperAdmin {
			writeError(w, r, http.StatusBadRequest, "validation", "The super admin account cannot be suspended")
			return
		}
		if _, ok := a.store.UpdateUser(target.ID, map[string]any{"status": status}); !ok {
			writeError(w, r, http.StatusNotFound, "not_found", "Account not found")
			return
		}
		if status == "suspended" {
			a.sessions.deleteUser(target.ID)
		}
		// Cascade to the account's websites (and a reseller's customers).
		affected := map[string]bool{target.ID: true}
		if target.Role == RoleReseller {
			for _, u := range a.store.Users() {
				if u.ParentID == target.ID {
					affected[u.ID] = true
					if status == "suspended" {
						a.sessions.deleteUser(u.ID)
					}
				}
			}
		}
		count := 0
		for _, site := range a.store.Websites() {
			if !affected[site.OwnerID] {
				continue
			}
			if a.prov != nil && site.Kind != "redirect" {
				_ = a.prov.ApplySite(r.Context(), site.Domain, a.siteOpts(site, status == "suspended"))
			}
			_, _ = a.store.UpdateWebsite(site.ID, map[string]any{"status": map[bool]string{true: "suspended", false: "active"}[status == "suspended"]})
			count++
		}
		a.job(actor.OrganizationID, "account."+status, target.Email, "succeeded",
			fmt.Sprintf("Account %s; %d website(s) updated", status, count))
		updated, _ := a.store.UserByID(target.ID)
		writeJSON(w, http.StatusOK, map[string]any{"data": publicUser(updated),
			"message": fmt.Sprintf("Account %s; %d website(s) %s", status, count, status)})
	}
}

func (a *app) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	target, ok := a.accountForActor(w, r)
	if !ok {
		return
	}
	if target.ID == actor.ID || target.Role == RoleSuperAdmin {
		writeError(w, r, http.StatusBadRequest, "validation", "You cannot delete your own / the super admin account")
		return
	}
	for _, site := range a.store.Websites() {
		if site.OwnerID == target.ID {
			writeError(w, r, http.StatusConflict, "conflict", "Account still owns websites — delete or reassign them first")
			return
		}
	}
	a.sessions.deleteUser(target.ID)
	a.store.DeleteUser(target.ID)
	a.job(actor.OrganizationID, "account.delete", target.Email, "succeeded", "Account deleted")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleResetAccountPassword(w http.ResponseWriter, r *http.Request) {
	target, ok := a.accountForActor(w, r)
	if !ok {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	_ = decodeJSON(w, r, &body)
	generated := false
	if body.Password == "" {
		body.Password = randomPassword()
		generated = true
	}
	if len(body.Password) < 12 {
		writeError(w, r, http.StatusBadRequest, "validation", "password must be at least 12 characters")
		return
	}
	hash, salt := hashPassword(body.Password)
	a.store.UpdateUser(target.ID, map[string]any{
		"password_hash": hash, "salt": salt, "must_change_password": true})
	a.sessions.deleteUser(target.ID)
	resp := map[string]any{"ok": true, "message": "Password reset; user must change it at next login"}
	if generated {
		resp["generated_password"] = body.Password
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- Plans ---

func (a *app) handleListPlans(w http.ResponseWriter, r *http.Request) {
	listResponse(w, r, a.store.Plans())
}

func (a *app) handleCreatePlan(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Name         string `json:"name"`
		DiskMB       int64  `json:"disk_mb"`
		BandwidthMB  int64  `json:"bandwidth_mb"`
		MaxWebsites  int    `json:"max_websites"`
		MaxDatabases int    `json:"max_databases"`
		MaxEmail     int    `json:"max_email"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Name) == "" || body.DiskMB < 0 || body.BandwidthMB < 0 ||
		body.MaxWebsites < 0 || body.MaxDatabases < 0 || body.MaxEmail < 0 {
		writeError(w, r, http.StatusBadRequest, "validation", "name is required and quotas cannot be negative (0 = unlimited)")
		return
	}
	plan := a.store.CreatePlan(Plan{OrganizationID: actor.OrganizationID, Name: body.Name,
		DiskMB: body.DiskMB, BandwidthMB: body.BandwidthMB, MaxWebsites: body.MaxWebsites,
		MaxDatabases: body.MaxDatabases, MaxEmail: body.MaxEmail})
	writeJSON(w, http.StatusCreated, map[string]any{"data": plan})
}

func (a *app) handlePatchPlan(w http.ResponseWriter, r *http.Request) {
	patch, ok := decodeMap(w, r)
	if !ok {
		return
	}
	clean := map[string]any{}
	if v, ok := patch["name"].(string); ok {
		clean["name"] = v
	}
	for _, k := range []string{"disk_mb", "bandwidth_mb"} {
		if v, ok := patch[k].(float64); ok {
			clean[k] = int64(v)
		}
	}
	for _, k := range []string{"max_websites", "max_databases", "max_email"} {
		if v, ok := patch[k].(float64); ok {
			clean[k] = int(v)
		}
	}
	plan, found := a.store.UpdatePlan(r.PathValue("id"), clean)
	if !found {
		writeError(w, r, http.StatusNotFound, "not_found", "Plan not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": plan})
}

func (a *app) handleDeletePlan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	for _, u := range a.store.Users() {
		if u.PlanID == id {
			writeError(w, r, http.StatusConflict, "conflict", "Plan is assigned to accounts — move them to another plan first")
			return
		}
	}
	if !a.store.DeletePlan(id) {
		writeError(w, r, http.StatusNotFound, "not_found", "Plan not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Password change (self) ---

func (a *app) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !verifyPassword(body.CurrentPassword, actor.PasswordHash, actor.Salt) {
		writeError(w, r, http.StatusUnauthorized, "invalid_credentials", "Current password is incorrect")
		return
	}
	if len(body.NewPassword) < 12 {
		writeError(w, r, http.StatusBadRequest, "validation", "new password must be at least 12 characters")
		return
	}
	if body.NewPassword == body.CurrentPassword {
		writeError(w, r, http.StatusBadRequest, "validation", "new password must be different from the current one")
		return
	}
	hash, salt := hashPassword(body.NewPassword)
	a.store.UpdateUser(actor.ID, map[string]any{
		"password_hash": hash, "salt": salt, "must_change_password": false})
	a.sessions.deleteUserExcept(actor.ID, bearerToken(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Password changed. Other sessions were signed out."})
}

// --- Site options helper ---

func (a *app) siteOpts(site Website, suspended bool) SiteOpts {
	return SiteOpts{
		Aliases: site.Aliases, IncludeWWW: site.Kind == "primary" || site.Kind == "addon" || site.Kind == "",
		RedirectTo: site.RedirectTo, RedirectCode: site.RedirectCode, Suspended: suspended,
		PHP:        a.effectivePHPSettings(site),
		PHPVersion: site.PHPVersion,
	}
}

// --- Domains: subdomains / addon / alias / redirect ---

// websiteNameConflict reports whether domain (plus its www. form
// when the new vhost will claim it) collides with any existing
// website's server_name set: its domain, its www. form for
// primary/addon sites, or any alias. Without the alias/www checks
// a second tenant could create a site/alias for a name another
// vhost already serves, producing duplicate nginx server_name
// entries (first vhost wins, the new site silently never serves).
func (a *app) websiteNameConflict(domain string, includeWWW bool) (string, bool) {
	wanted := map[string]bool{domain: true}
	if includeWWW && !strings.HasPrefix(domain, "www.") {
		wanted["www."+domain] = true
	}
	for _, existing := range a.store.Websites() {
		names := []string{existing.Domain}
		if (existing.Kind == "primary" || existing.Kind == "addon" || existing.Kind == "") &&
			!strings.HasPrefix(existing.Domain, "www.") {
			names = append(names, "www."+existing.Domain)
		}
		names = append(names, existing.Aliases...)
		for _, n := range names {
			if wanted[strings.ToLower(n)] {
				return existing.Domain, true
			}
		}
	}
	return "", false
}

func (a *app) createSiteRecord(w http.ResponseWriter, r *http.Request, domain, kind, ownerID, parentID string, extra Website) (Website, bool) {
	actor := userFrom(r.Context())
	if conflictWith, conflict := a.websiteNameConflict(domain, kind == "primary" || kind == "addon" || kind == ""); conflict {
		writeError(w, r, http.StatusConflict, "conflict", "Domain "+domain+" already exists in the panel (website/alias of "+conflictWith+")")
		return Website{}, false
	}
	if kind != "subdomain" && kind != "redirect" {
		if err := a.quotaCheck(ownerID, "websites"); err != nil {
			writeError(w, r, http.StatusForbidden, "quota_exceeded", err.Error())
			return Website{}, false
		}
	}
	site := extra
	site.OrganizationID, site.OwnerID, site.Domain = actor.OrganizationID, ownerID, domain
	site.Kind, site.ParentID, site.Status = kind, parentID, "active"
	if site.PHPVersion == "" {
		site.PHPVersion = "8.3"
		if a.prov != nil {
			site.PHPVersion = a.prov.defaultPHPVersion()
		}
	}
	if !phpVersionRe.MatchString(site.PHPVersion) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"php_version must look like 8.2, 8.3 or 8.4")
		return Website{}, false
	}
	if site.ServerID == "" {
		site.ServerID = "srv_local"
		for _, srv := range a.store.Servers() {
			if canAccessOrg(actor, srv.OrganizationID) {
				site.ServerID = srv.ID
				break
			}
		}
	}
	if a.prov != nil {
		if err := a.prov.ApplySite(r.Context(), domain, a.siteOpts(site, false)); err != nil {
			a.job(actor.OrganizationID, "website.create", domain, "failed", err.Error())
			// 500, not 502 (see handleCreateWebsite): local
			// provisioning failure, already rolled back.
			writeError(w, r, http.StatusInternalServerError, "provision_failed",
				"Website creation failed: "+err.Error())
			return Website{}, false
		}
		site.DocumentRoot = a.prov.docRoot(domain)
	} else {
		site.DocumentRoot = "/var/www/" + domain + "/public_html"
	}
	created := a.store.CreateWebsite(site)
	created2, _ := a.store.UpdateWebsite(created.ID, map[string]any{"status": "active"})
	return *created2, true
}

func (a *app) handleCreateSubdomain(w http.ResponseWriter, r *http.Request) {
	parent, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Subdomain string `json:"subdomain"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	label := strings.ToLower(strings.TrimSpace(body.Subdomain))
	domain := label
	if !strings.Contains(label, ".") {
		domain = label + "." + parent.Domain
	}
	if !validDomain(domain) || !strings.HasSuffix(domain, "."+parent.Domain) {
		writeError(w, r, http.StatusBadRequest, "validation", "Enter a subdomain label like blog (creates blog."+parent.Domain+")")
		return
	}
	site, ok := a.createSiteRecord(w, r, domain, "subdomain", parent.OwnerID, parent.ID, Website{ServerID: parent.ServerID})
	if !ok {
		return
	}
	a.job(site.OrganizationID, "subdomain.create", domain, "succeeded", "Subdomain created with its own document root")
	writeJSON(w, http.StatusCreated, map[string]any{"data": site,
		"message": "Subdomain " + domain + " created. Add a DNS A record for it pointing to this server."})
}

func (a *app) handleCreateDomain(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Domain       string `json:"domain"`
		Kind         string `json:"kind"` // addon, alias, redirect
		WebsiteID    string `json:"website_id"`
		RedirectTo   string `json:"redirect_to"`
		RedirectCode int    `json:"redirect_code"`
		OwnerID      string `json:"owner_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Domain = strings.ToLower(strings.TrimSpace(body.Domain))
	if !validDomain(body.Domain) {
		writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid domain like example.com")
		return
	}
	if body.Kind == "" {
		body.Kind = "addon"
	}
	switch body.Kind {
	case "addon":
		ownerID, ok := a.resolveOwner(w, r, body.OwnerID)
		if !ok {
			return
		}
		site, ok := a.createSiteRecord(w, r, body.Domain, "addon", ownerID, "", Website{})
		if !ok {
			return
		}
		a.job(site.OrganizationID, "domain.addon", body.Domain, "succeeded", "Addon domain created")
		writeJSON(w, http.StatusCreated, map[string]any{"data": site, "message": "Addon domain " + body.Domain + " created with its own website."})
	case "alias":
		if body.WebsiteID == "" {
			writeError(w, r, http.StatusBadRequest, "validation", "website_id is required for an alias")
			return
		}
		// Resolve target with isolation.
		var target *Website
		for _, s := range a.store.Websites() {
			if s.ID == body.WebsiteID && a.canAccessWebsite(actor, s) {
				cp := s
				target = &cp
			}
		}
		if target == nil {
			writeError(w, r, http.StatusNotFound, "not_found", "Website not found")
			return
		}
		if conflictWith, conflict := a.websiteNameConflict(body.Domain, false); conflict {
			writeError(w, r, http.StatusConflict, "conflict", "Domain already exists as a website/alias of "+conflictWith)
			return
		}
		aliases := append(append([]string{}, target.Aliases...), body.Domain)
		if a.prov != nil {
			opts := a.siteOpts(*target, target.Status == "suspended")
			opts.Aliases = aliases
			if err := a.prov.ApplySite(r.Context(), target.Domain, opts); err != nil {
				writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
				return
			}
		}
		updated, _ := a.store.UpdateWebsite(target.ID, map[string]any{"aliases": aliases})
		a.job(target.OrganizationID, "domain.alias", body.Domain, "succeeded", "Alias added to "+target.Domain)
		writeJSON(w, http.StatusCreated, map[string]any{"data": updated,
			"message": body.Domain + " now serves the same website as " + target.Domain + ". Point its DNS A record to this server."})
	case "redirect":
		to := strings.TrimSpace(body.RedirectTo)
		if !strings.HasPrefix(to, "http://") && !strings.HasPrefix(to, "https://") {
			writeError(w, r, http.StatusBadRequest, "validation", "redirect_to must start with http:// or https://")
			return
		}
		if body.RedirectCode != 301 && body.RedirectCode != 302 {
			body.RedirectCode = 301
		}
		ownerID, ok := a.resolveOwner(w, r, body.OwnerID)
		if !ok {
			return
		}
		site, ok := a.createSiteRecord(w, r, body.Domain, "redirect", ownerID, "",
			Website{RedirectTo: to, RedirectCode: body.RedirectCode})
		if !ok {
			return
		}
		a.job(site.OrganizationID, "domain.redirect", body.Domain, "succeeded",
			fmt.Sprintf("Redirect %d to %s", body.RedirectCode, to))
		writeJSON(w, http.StatusCreated, map[string]any{"data": site,
			"message": fmt.Sprintf("%s redirects (%d) to %s", body.Domain, body.RedirectCode, to)})
	default:
		writeError(w, r, http.StatusBadRequest, "validation", "kind must be addon, alias or redirect")
	}
}

func (a *app) handleListDomains(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var out []Website
	for _, s := range a.store.Websites() {
		if a.canAccessWebsite(actor, s) {
			out = append(out, s)
		}
	}
	listResponse(w, r, out)
}

func (a *app) handleDeleteAlias(w http.ResponseWriter, r *http.Request) {
	site, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	alias := strings.ToLower(r.PathValue("alias"))
	var aliases []string
	found := false
	for _, al := range site.Aliases {
		if al == alias {
			found = true
			continue
		}
		aliases = append(aliases, al)
	}
	if !found {
		writeError(w, r, http.StatusNotFound, "not_found", "Alias not found")
		return
	}
	if a.prov != nil {
		opts := a.siteOpts(*site, site.Status == "suspended")
		opts.Aliases = aliases
		if err := a.prov.ApplySite(r.Context(), site.Domain, opts); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
	}
	updated, _ := a.store.UpdateWebsite(site.ID, map[string]any{"aliases": aliases})
	writeJSON(w, http.StatusOK, map[string]any{"data": updated, "message": "Alias removed"})
}

// --- WordPress one-click ---

func (a *app) handleInstallWordPress(w http.ResponseWriter, r *http.Request) {
	site, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Title         string `json:"title"`
		AdminUser     string `json:"admin_user"`
		AdminEmail    string `json:"admin_email"`
		AdminPassword string `json:"admin_password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Title == "" {
		body.Title = site.Domain
	}
	if body.AdminUser == "" {
		body.AdminUser = "admin"
	}
	if !regexpAdminUser.MatchString(body.AdminUser) {
		writeError(w, r, http.StatusBadRequest, "validation", "admin_user: letters, numbers, dot, dash, underscore, @ only")
		return
	}
	if !emailRe.MatchString(body.AdminEmail) {
		writeError(w, r, http.StatusBadRequest, "validation", "A valid admin email is required")
		return
	}
	generated := false
	if body.AdminPassword == "" {
		body.AdminPassword = randomPassword()
		generated = true
	}
	if len(body.AdminPassword) < 12 {
		writeError(w, r, http.StatusBadRequest, "validation", "admin password must be at least 12 characters")
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "WordPress install needs the real server install (demo mode)")
		return
	}
	if err := a.quotaCheck(site.OwnerID, "databases"); err != nil {
		writeError(w, r, http.StatusForbidden, "quota_exceeded", err.Error())
		return
	}
	// Derive DB identifiers from domain.
	base := strings.NewReplacer(".", "_", "-", "_").Replace(site.Domain)
	if len(base) > 40 {
		base = base[:40]
	}
	dbName, dbUser := "wp_"+base, "wp_"+base+"_u"
	if len(dbUser) > 64 {
		dbUser = dbUser[:64]
	}
	for _, existing := range a.store.Resources("databases") {
		if existing.Fields["name"] == dbName {
			writeError(w, r, http.StatusConflict, "conflict", "Database "+dbName+" already exists — WordPress may already be installed")
			return
		}
	}
	dbPass, err := a.prov.CreateDatabase(r.Context(), dbName, dbUser, "")
	if err != nil {
		a.job(site.OrganizationID, "wordpress.install", site.Domain, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "provision_failed", "Database creation failed: "+err.Error())
		return
	}
	out, err := a.prov.InstallWordPress(r.Context(), WPInstallOpts{
		Domain: site.Domain, Title: body.Title, AdminUser: body.AdminUser,
		AdminEmail: body.AdminEmail, AdminPassword: body.AdminPassword,
		DBName: dbName, DBUser: dbUser, DBPassword: dbPass,
	})
	if err != nil {
		a.job(site.OrganizationID, "wordpress.install", site.Domain, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "wordpress_failed", err.Error())
		return
	}
	a.store.CreateResource("databases", Resource{OrganizationID: site.OrganizationID, OwnerID: site.OwnerID,
		Fields: map[string]any{"name": dbName, "username": dbUser, "engine": "mariadb",
			"host": "localhost", "status": "active", "website_id": site.ID, "app": "wordpress"}})
	a.store.UpdateWebsite(site.ID, map[string]any{"wordpress": true})
	a.job(site.OrganizationID, "wordpress.install", site.Domain, "succeeded", "WordPress installed")
	resp := map[string]any{"ok": true, "output": out,
		"message": "WordPress installed on " + site.Domain,
		"wordpress": map[string]any{
			"url": "http://" + site.Domain, "admin_url": "http://" + site.Domain + "/wp-admin",
			"admin_user": body.AdminUser, "admin_email": body.AdminEmail,
			"database": dbName, "database_user": dbUser,
		}}
	if generated {
		resp["wordpress"].(map[string]any)["admin_password"] = body.AdminPassword // once
	}
	writeJSON(w, http.StatusCreated, resp)
}

// --- PHP settings / logs / usage ---

func (a *app) handlePHPSettings(w http.ResponseWriter, r *http.Request) {
	site, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	var body struct {
		MemoryMB   int  `json:"memory_mb"`
		UploadMB   int  `json:"upload_mb"`
		MaxExecSec int  `json:"max_execution_seconds"`
		PHPInfo    bool `json:"phpinfo"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	settings := PHPSettings{MemoryMB: body.MemoryMB, UploadMB: body.UploadMB, MaxExecSec: body.MaxExecSec}.normalized()
	if err := validPHPSettings(settings); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	if a.prov != nil {
		opts := a.siteOpts(*site, site.Status == "suspended")
		opts.PHP = settings
		if err := a.prov.ApplySite(r.Context(), site.Domain, opts); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
		if err := a.prov.SetPHPInfo(site.Domain, body.PHPInfo); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
	}
	updated, _ := a.store.UpdateWebsite(site.ID, map[string]any{
		"php_memory_mb": settings.MemoryMB, "php_upload_mb": settings.UploadMB,
		"php_max_execution_seconds": settings.MaxExecSec, "phpinfo": body.PHPInfo})
	msg := "PHP settings saved and PHP-FPM pool reloaded"
	if body.PHPInfo {
		msg += ". phpinfo is ON at http://" + site.Domain + "/lira-phpinfo.php — turn it off after checking!"
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": updated, "message": msg})
}

func (a *app) handleWebsiteLogs(w http.ResponseWriter, r *http.Request) {
	site, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	kind := r.URL.Query().Get("type")
	if kind == "" {
		kind = "error"
	}
	lines, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"domain": site.Domain, "type": kind, "lines": "(demo mode — no real log files)"}})
		return
	}
	text, err := a.prov.TailLog(site.Domain, kind, lines)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"domain": site.Domain, "type": kind, "lines": text}})
}

func (a *app) handleWebsiteUsage(w http.ResponseWriter, r *http.Request) {
	site, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	diskMB, bwMB, reqs := site.DiskMB, 0.0, 0
	if a.prov != nil {
		diskMB = a.prov.DiskUsageMB(site.Domain)
		bwMB, reqs = a.prov.BandwidthMB(site.Domain)
		a.store.UpdateWebsite(site.ID, map[string]any{"disk_mb": diskMB})
	}
	var plan *Plan
	if owner, ok := a.store.UserByID(site.OwnerID); ok && owner.PlanID != "" {
		plan, _ = a.store.Plan(owner.PlanID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"domain": site.Domain, "disk_mb": diskMB, "bandwidth_mb": bwMB,
		"requests": reqs, "plan": plan,
		"note": "Bandwidth is approximated from the nginx access log on this server.",
	}})
}

// --- Panel settings ---

func (a *app) handleGetPanelSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"panel_hostname": a.store.Setting("panel_hostname"),
		"app_name":       appName(), "version": version,
	}})
}

func (a *app) handleSetPanelHostname(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Hostname string `json:"hostname"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Hostname = strings.ToLower(strings.TrimSpace(body.Hostname))
	if !validDomain(body.Hostname) {
		writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid hostname like panel.example.com")
		return
	}
	if a.prov != nil {
		if err := a.prov.SetPanelHostname(r.Context(), body.Hostname); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
	}
	a.store.SetSetting("panel_hostname", body.Hostname)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true,
		"message": "Panel hostname set to " + body.Hostname + ". Add a DNS A record for it pointing to this server, then issue panel SSL."})
}

func (a *app) handlePanelSSL(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
	}
	_ = decodeJSON(w, r, &body)
	hostname := a.store.Setting("panel_hostname")
	if hostname == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "Set the panel hostname first (Settings), point its DNS A record here, then issue SSL")
		return
	}
	if body.Email == "" {
		body.Email = userFrom(r.Context()).Email
	}
	if !emailRe.MatchString(body.Email) {
		writeError(w, r, http.StatusBadRequest, "validation", "A valid email is required for Let's Encrypt")
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "Panel SSL needs the real server install (demo mode)")
		return
	}
	out, err := a.prov.IssuePanelSSL(r.Context(), hostname, body.Email)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "ssl_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out,
		"message": "Panel SSL issued. Open https://" + hostname})
}
