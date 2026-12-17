// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc5 user-dashboard backend: GET /me/dashboard, panel announcements,
// account impersonation (admin/reseller "login as customer"), owner-scoped
// cron, customer plan scoping, and /auth/me impersonation exposure.
//
// Isolation model (unchanged from handlers_v3.go): customer = own resources
// only (OwnerID == self; legacy no-owner resources never belong to a
// customer), reseller = self + own customers (+ legacy no-owner org
// resources), super_admin = everything. Usage totals on the dashboard use
// exactly that owner scope, so a reseller's usage counts themselves plus
// their customers against the reseller's plan, and an admin's usage is
// panel-wide. See docs/USER-DASHBOARD.md.

import (
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
)

// --- shared helpers ----------------------------------------------------------

// ownerScope returns the set of OwnerIDs whose resources count toward the
// actor's dashboard usage, or nil for super_admin (panel-wide: every owner,
// including legacy no-owner records).
func (a *app) ownerScope(actor *User) map[string]bool {
	switch actor.Role {
	case RoleSuperAdmin:
		return nil
	case RoleReseller:
		scope := map[string]bool{actor.ID: true, "": true} // "" = legacy org resource
		for _, u := range a.store.Users() {
			if u.ParentID == actor.ID {
				scope[u.ID] = true
			}
		}
		return scope
	default: // customer: strictly self, never legacy no-owner records
		return map[string]bool{actor.ID: true}
	}
}

func inScope(scope map[string]bool, ownerID string) bool {
	return scope == nil || scope[ownerID]
}

// diskMBForOwners sums website DiskMB + database size_mb + mailbox used_mb
// for the given owner scope. Bandwidth is never measured by the panel, so
// it is reported as null (bandwidth_reported=false), never invented.
func (a *app) diskMBForOwners(scope map[string]bool) int64 {
	var total int64
	for _, s := range a.store.Websites() {
		if inScope(scope, s.OwnerID) {
			total += s.DiskMB
		}
	}
	for _, res := range a.store.Resources("databases") {
		if inScope(scope, res.OwnerID) {
			total += fieldInt(res, "size_mb")
		}
	}
	for _, res := range a.store.Resources("mailboxes") {
		if inScope(scope, res.OwnerID) {
			total += fieldInt(res, "used_mb")
		}
	}
	return total
}

func (a *app) countForOwners(scope map[string]bool, collection string) int {
	n := 0
	for _, res := range a.store.Resources(collection) {
		if inScope(scope, res.OwnerID) {
			n++
		}
	}
	return n
}

// impersonationInfo describes the current session's impersonation state for
// /auth/me and /me/dashboard. API-token requests have no session, so they
// always report inactive.
func (a *app) impersonationInfo(r *http.Request) map[string]any {
	info := map[string]any{"active": false, "actor_id": "", "actor_email": "", "actor_name": ""}
	if sess, ok := a.sessions.lookupSession(bearerToken(r)); ok && sess.ImpersonatorID != "" {
		info["active"] = true
		info["actor_id"] = sess.ImpersonatorID
		info["actor_email"] = sess.ImpersonatorEmail
		info["actor_name"] = sess.ImpersonatorName
	}
	return info
}

// handleMeRC5 replaces handleMe: same publicUser payload plus an
// "impersonation" object so the frontend can show the impersonation banner.
func (a *app) handleMeRC5(w http.ResponseWriter, r *http.Request) {
	data := publicUser(userFrom(r.Context()))
	data["impersonation"] = a.impersonationInfo(r)
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

// handleListPlansRC5 replaces handleListPlans: customers see only their own
// plan (the dashboard gets the plan from /me/dashboard anyway); resellers
// and admins keep the full list for account management.
func (a *app) handleListPlansRC5(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	if actor.Role == RoleCustomer {
		out := []Plan{}
		if actor.PlanID != "" {
			if plan, ok := a.store.Plan(actor.PlanID); ok {
				out = append(out, *plan)
			}
		}
		listResponse(w, r, out)
		return
	}
	listResponse(w, r, a.store.Plans())
}

// --- announcements -----------------------------------------------------------

func announcementView(res Resource) map[string]any {
	return map[string]any{
		"id": res.ID,
		"fields": map[string]any{
			"title": fieldStr(res, "title"),
			"body":  fieldStr(res, "body"),
			"level": fieldStr(res, "level"),
		},
		"created_at": res.CreatedAt,
	}
}

// announcements are panel-wide: every role in every organization sees them
// (a maintenance notice must reach customers in other orgs too).
func (a *app) listAnnouncements() []map[string]any {
	rows := a.store.Resources("announcements")
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CreatedAt.Equal(rows[j].CreatedAt) {
			return rows[i].ID > rows[j].ID
		}
		return rows[i].CreatedAt.After(rows[j].CreatedAt)
	})
	out := []map[string]any{}
	for _, res := range rows {
		out = append(out, announcementView(res))
	}
	return out
}

func (a *app) handleListAnnouncements(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": a.listAnnouncements()})
}

func (a *app) handleCreateAnnouncement(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		Level string `json:"level"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Title = strings.TrimSpace(body.Title)
	body.Body = strings.TrimSpace(body.Body)
	if body.Level == "" {
		body.Level = "info"
	}
	if body.Title == "" || len(body.Title) > 200 || body.Body == "" || len(body.Body) > 5000 {
		writeError(w, r, http.StatusBadRequest, "validation",
			"title (max 200 chars) and body (max 5000 chars) are required")
		return
	}
	switch body.Level {
	case "info", "warning", "maintenance":
	default:
		writeError(w, r, http.StatusBadRequest, "validation", "level must be info, warning or maintenance")
		return
	}
	res := a.store.CreateResource("announcements", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: actor.ID,
		Fields: map[string]any{"title": body.Title, "body": body.Body, "level": body.Level},
	})
	writeJSON(w, http.StatusCreated, map[string]any{"data": announcementView(res)})
}

func (a *app) handleDeleteAnnouncement(w http.ResponseWriter, r *http.Request) {
	if !a.store.DeleteResource("announcements", r.PathValue("id")) {
		writeError(w, r, http.StatusNotFound, "not_found", "Announcement not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- impersonation -----------------------------------------------------------

// handleImpersonate starts a 2-hour session as the target account. Route is
// adminReseller; a real session is required (API tokens can never
// impersonate) and impersonation cannot be chained.
func (a *app) handleImpersonate(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	sess, ok := a.sessions.lookupSession(bearerToken(r))
	if !ok {
		writeError(w, r, http.StatusForbidden, "forbidden",
			"Impersonation requires a signed-in session; API tokens cannot impersonate")
		return
	}
	if sess.ImpersonatorID != "" {
		writeError(w, r, http.StatusForbidden, "forbidden",
			"You are already impersonating an account; stop impersonation first")
		return
	}
	target, ok := a.store.UserByID(r.PathValue("id"))
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "Account not found")
		return
	}
	if target.ID == actor.ID {
		writeError(w, r, http.StatusBadRequest, "validation", "You cannot impersonate yourself")
		return
	}
	if target.Role == RoleSuperAdmin {
		writeError(w, r, http.StatusForbidden, "forbidden", "Super admin accounts cannot be impersonated")
		return
	}
	if actor.Role == RoleReseller &&
		(target.Role != RoleCustomer || target.ParentID != actor.ID) {
		writeError(w, r, http.StatusForbidden, "forbidden",
			"Resellers can only impersonate their own customers")
		return
	}
	if target.Status == "suspended" {
		writeError(w, r, http.StatusBadRequest, "validation", "That account is suspended")
		return
	}
	token := a.sessions.createImpersonation(target.ID, actor, clientIP(r), r.UserAgent())
	a.recordAudit(actor, "account.impersonate.start", target.Email,
		"Impersonation started by "+actor.Email, clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"token": token, "user": publicUser(target), "expires_in": 7200,
		"impersonator": map[string]any{"id": actor.ID, "email": actor.Email, "name": actor.Name},
	}})
}

func (a *app) handleStopImpersonation(w http.ResponseWriter, r *http.Request) {
	tok := bearerToken(r)
	sess, ok := a.sessions.lookupSession(tok)
	if !ok || sess.ImpersonatorID == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "This session is not impersonating an account")
		return
	}
	user := userFrom(r.Context())
	a.recordAudit(user, "account.impersonate.stop", user.Email,
		"Impersonation by "+sess.ImpersonatorEmail+" stopped", clientIP(r))
	a.sessions.delete(tok)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- owner-scoped cron -------------------------------------------------------
//
// Cron entries are stored as "cron_jobs" resources (OwnerID = account that
// owns the job) so listing/deleting is owner-scoped like every other
// resource. On a real install the entry is also written to the managed
// crontab via the provisioner (commands run as www-data, as before); in
// demo mode the record is stored only and nothing executes. Crontab lines
// that predate rc5 have no owner record: only super_admin sees them (marked
// legacy) and only super_admin can delete them, by their line id.

const maxCronJobsPerOwner = 50

func cronView(res Resource) map[string]any {
	return map[string]any{
		"id": res.ID, "schedule": fieldStr(res, "schedule"),
		"command": fieldStr(res, "command"), "owner_id": res.OwnerID,
		"created_at": res.CreatedAt,
	}
}

// legacyCronEntries returns managed-crontab lines not represented by a
// cron_jobs record (matched as a schedule+command multiset).
func (a *app) legacyCronEntries() []CronEntry {
	if a.prov == nil {
		return nil
	}
	entries, err := a.prov.ListCron()
	if err != nil {
		return nil
	}
	recorded := map[string]int{}
	for _, res := range a.store.Resources("cron_jobs") {
		recorded[fieldStr(res, "schedule")+"\x00"+fieldStr(res, "command")]++
	}
	var out []CronEntry
	for _, e := range entries {
		key := e.Schedule + "\x00" + e.Command
		if recorded[key] > 0 {
			recorded[key]--
			continue
		}
		out = append(out, e)
	}
	return out
}

func (a *app) handleListCronRC5(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	out := []map[string]any{}
	for _, res := range a.visibleResources(actor, "cron_jobs") {
		out = append(out, cronView(res))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["created_at"].(time.Time).Before(out[j]["created_at"].(time.Time))
	})
	if actor.Role == RoleSuperAdmin {
		for _, e := range a.legacyCronEntries() {
			out = append(out, map[string]any{
				"id": e.ID, "schedule": e.Schedule, "command": e.Command,
				"owner_id": "", "legacy": true,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (a *app) handleCreateCronRC5(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Schedule string `json:"schedule"`
		Command  string `json:"command"`
		OwnerID  string `json:"owner_id"` // admin/reseller creating for a customer
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Schedule = strings.TrimSpace(body.Schedule)
	body.Command = strings.TrimSpace(body.Command)
	if !cronRe.MatchString(body.Schedule) {
		writeError(w, r, http.StatusBadRequest, "validation", "invalid cron schedule (example: 0 3 * * *)")
		return
	}
	if body.Command == "" || strings.ContainsAny(body.Command, "\n\r") || len(body.Command) > 500 {
		writeError(w, r, http.StatusBadRequest, "validation", "invalid cron command")
		return
	}
	ownerID, ok := a.resolveOwner(w, r, body.OwnerID)
	if !ok {
		return
	}
	if a.countForOwners(map[string]bool{ownerID: true}, "cron_jobs") >= maxCronJobsPerOwner {
		writeError(w, r, http.StatusForbidden, "quota_exceeded",
			"This account already has the maximum number of cron jobs")
		return
	}
	org := actor.OrganizationID
	if owner, found := a.store.UserByID(ownerID); found {
		org = owner.OrganizationID
	}
	if a.prov != nil {
		// Write the crontab first: if provisioning fails, no record is kept.
		if _, err := a.prov.AddCron(body.Schedule, body.Command); err != nil {
			writeError(w, r, http.StatusBadRequest, "validation", err.Error())
			return
		}
	}
	res := a.store.CreateResource("cron_jobs", Resource{
		OrganizationID: org, OwnerID: ownerID,
		Fields: map[string]any{"schedule": body.Schedule, "command": body.Command},
	})
	writeJSON(w, http.StatusCreated, map[string]any{"data": cronView(res)})
}

func (a *app) handleDeleteCronRC5(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	id := r.PathValue("id")
	res, ok := a.store.Resource("cron_jobs", id)
	if ok && a.canAccessOwner(actor, res.OrganizationID, res.OwnerID) {
		if a.prov != nil {
			// Remove one matching crontab line (duplicates are identical).
			if entries, err := a.prov.ListCron(); err == nil {
				for _, e := range entries {
					if e.Schedule == fieldStr(*res, "schedule") && e.Command == fieldStr(*res, "command") {
						_ = a.prov.DeleteCron(e.ID)
						break
					}
				}
			}
		}
		a.store.DeleteResource("cron_jobs", id)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	// Legacy pre-rc5 crontab line: super_admin only, by line id.
	if actor.Role == RoleSuperAdmin && a.prov != nil {
		if err := a.prov.DeleteCron(id); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
	}
	writeError(w, r, http.StatusNotFound, "not_found", "Cron job not found")
}

// --- dashboard ---------------------------------------------------------------

func (a *app) dashboardCustomers(actor *User) []map[string]any {
	out := []map[string]any{}
	if actor.Role == RoleCustomer {
		return out
	}
	for _, u := range a.store.Users() {
		switch actor.Role {
		case RoleReseller:
			if u.Role != RoleCustomer || u.ParentID != actor.ID {
				continue
			}
		case RoleSuperAdmin:
			if u.Role != RoleCustomer {
				continue
			}
		}
		scope := map[string]bool{u.ID: true}
		websites := 0
		for _, s := range a.store.Websites() {
			if s.OwnerID == u.ID {
				websites++
			}
		}
		m := publicUser(u)
		m["websites_count"] = websites
		m["databases_count"] = a.countForOwners(scope, "databases")
		m["email_count"] = a.countForOwners(scope, "mailboxes")
		m["disk_mb"] = a.diskMBForOwners(scope)
		m["plan_name"] = ""
		if u.PlanID != "" {
			if plan, ok := a.store.Plan(u.PlanID); ok {
				m["plan_name"] = plan.Name
			}
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["email"].(string) < out[j]["email"].(string)
	})
	return out
}

func (a *app) handleMyDashboard(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	scope := a.ownerScope(actor)

	var plan *Plan
	if actor.PlanID != "" {
		if p, ok := a.store.Plan(actor.PlanID); ok {
			plan = p
		}
	}
	var diskLimit, bandwidthLimit int64
	var websitesLimit, databasesLimit, emailLimit int
	if plan != nil {
		diskLimit, bandwidthLimit = plan.DiskMB, plan.BandwidthMB
		websitesLimit, databasesLimit, emailLimit = plan.MaxWebsites, plan.MaxDatabases, plan.MaxEmail
	}

	websites := []Website{}
	domains := 0
	for _, s := range a.store.Websites() {
		if a.canAccessWebsite(actor, s) {
			websites = append(websites, s)
			domains += 1 + len(s.Aliases)
		}
	}
	sort.Slice(websites, func(i, j int) bool { return websites[i].Domain < websites[j].Domain })

	cronJobs := a.countForOwners(scope, "cron_jobs")
	if actor.Role == RoleSuperAdmin {
		cronJobs += len(a.legacyCronEntries())
	}

	usage := map[string]any{
		"disk_mb":            a.diskMBForOwners(scope),
		"disk_limit_mb":      diskLimit,
		"bandwidth_mb":       nil, // unreported: the panel does not measure bandwidth
		"bandwidth_reported": false,
		"bandwidth_limit_mb": bandwidthLimit,
		"websites":           len(websites),
		"websites_limit":     websitesLimit,
		"databases":          a.countForOwners(scope, "databases"),
		"databases_limit":    databasesLimit,
		"email_accounts":     a.countForOwners(scope, "mailboxes"),
		"email_limit":        emailLimit,
		"ftp_accounts":       a.countForOwners(scope, "ftp_accounts"),
		"backups":            a.countForOwners(scope, "backups"),
		"domains":            domains,
		"cron_jobs":          cronJobs,
	}

	invoicesDue := []Resource{}
	var invoicesDueTotal float64
	for _, inv := range a.visibleResources(actor, "invoices") {
		if st := fieldStr(inv, "status"); st == "unpaid" || st == "overdue" {
			invoicesDue = append(invoicesDue, inv)
			invoicesDueTotal += fieldFloat(inv, "amount")
		}
	}
	sort.Slice(invoicesDue, func(i, j int) bool {
		di, dj := fieldStr(invoicesDue[i], "due_date"), fieldStr(invoicesDue[j], "due_date")
		if di == "" {
			return false // undated invoices last
		}
		if dj == "" {
			return true
		}
		return di < dj
	})
	invoicesDueTotal = math.Round(invoicesDueTotal*100) / 100

	ticketsOpen := []Resource{}
	for _, t := range a.visibleResources(actor, "tickets") {
		if st := fieldStr(t, "status"); st == "open" || st == "answered" {
			ticketsOpen = append(ticketsOpen, t)
		}
	}
	sort.Slice(ticketsOpen, func(i, j int) bool {
		return ticketsOpen[i].UpdatedAt.After(ticketsOpen[j].UpdatedAt)
	})

	var planOut any
	if plan != nil {
		planOut = plan
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"user":               publicUser(actor),
		"plan":               planOut,
		"usage":              usage,
		"websites":           websites,
		"invoices_due":       invoicesDue,
		"invoices_due_total": invoicesDueTotal,
		"currency":           envOr2(a.store.Setting("billing_currency"), "USD"),
		"tickets_open":       ticketsOpen,
		"tickets_open_count": len(ticketsOpen),
		"announcements":      a.listAnnouncements(),
		"customers":          a.dashboardCustomers(actor),
		"impersonation":      a.impersonationInfo(r),
	}})
}
