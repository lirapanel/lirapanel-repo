// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc14 backend: global search, derived notifications (+ read state),
// activity feed, onboarding checklist, security/server/website health
// scores, website clone (staging), cache purge, account 360 view,
// audit CSV export, cron presets and database optimize.
// Invoices are not a visible feature (Salman rc14 correction):
// no invoice search/notification/360/print surface here.
//
// Isolation is the existing model throughout: canAccessWebsite /
// canAccessOwner for records, ownerScope for aggregate counts, and
// visibleAccounts for account search / 360. Demo mode (a.prov == nil)
// never fabricates a result: checks that need the real server report
// warn/unknown, and actions that cannot run report not_run.

import (
	"crypto/x509"
	"encoding/csv"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// --- shared helpers ----------------------------------------------------------

func rc14PrivateCache(w http.ResponseWriter) {
	// Short private cache for cheap derived GETs (search/notifications).
	// Private: per-account data must never sit in a shared cache.
	w.Header().Set("Cache-Control", "private, max-age=5")
}

func rc14Match(q string, fields ...string) bool {
	for _, f := range fields {
		if f != "" && strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

func rc14Limit(r *http.Request, def, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

type rc14Check struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status"` // pass | warn | fail
	Detail string `json:"detail"`
	Page   string `json:"page"`
}

// rc14Score: pass = full, warn = half, fail = 0, equally weighted.
func rc14Score(checks []rc14Check) (int, string, []string) {
	if len(checks) == 0 {
		return 0, "F", []string{}
	}
	points := 0.0
	recs := []string{}
	for _, c := range checks {
		switch c.Status {
		case "pass":
			points++
		case "warn":
			points += 0.5
			recs = append(recs, c.Label+": "+c.Detail)
		default:
			recs = append(recs, c.Label+": "+c.Detail)
		}
	}
	score := int(points/float64(len(checks))*100 + 0.5)
	grade := "F"
	switch {
	case score >= 90:
		grade = "A"
	case score >= 80:
		grade = "B"
	case score >= 70:
		grade = "C"
	case score >= 60:
		grade = "D"
	}
	return score, grade, recs
}

func rc14ScopedWebsites(a *app, actor *User) []Website {
	out := []Website{}
	for _, s := range a.store.Websites() {
		if a.canAccessWebsite(actor, s) {
			out = append(out, s)
		}
	}
	return out
}

func rc14ScopedResources(a *app, actor *User, collection string) []Resource {
	out := []Resource{}
	for _, res := range a.store.Resources(collection) {
		if a.canAccessOwner(actor, res.OrganizationID, res.OwnerID) {
			out = append(out, res)
		}
	}
	return out
}

// --- global search -----------------------------------------------------------

type rc14SearchResult struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Page     string `json:"page"`
	rank     int
}

func (a *app) handleSearchRC14(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	rc14PrivateCache(w)
	results := []rc14SearchResult{}
	if q != "" {
		add := func(typ, id, title, subtitle, page string) {
			rank := 2
			lt := strings.ToLower(title)
			if lt == q {
				rank = 0
			} else if strings.HasPrefix(lt, q) {
				rank = 1
			}
			results = append(results, rc14SearchResult{typ, id, title, subtitle, page, rank})
		}
		for _, s := range rc14ScopedWebsites(a, actor) {
			if rc14Match(q, s.Domain, s.Status, s.Kind, s.PHPVersion, strings.Join(s.Aliases, " ")) {
				add("website", s.ID, s.Domain,
					"Website · "+s.Status+" · PHP "+s.PHPVersion, "websites")
			}
		}
		for _, res := range rc14ScopedResources(a, actor, "databases") {
			name := fieldStr(res, "name")
			if rc14Match(q, name, fieldStr(res, "username"), fieldStr(res, "engine"), fieldStr(res, "status")) {
				add("database", res.ID, name,
					"Database · "+fieldStr(res, "engine")+" · "+fieldStr(res, "status"), "databases")
			}
		}
		for _, res := range rc14ScopedResources(a, actor, "mailboxes") {
			addr := fieldStr(res, "email")
			if addr == "" {
				addr = fieldStr(res, "address")
			}
			if rc14Match(q, addr, fieldStr(res, "domain"), fieldStr(res, "status")) {
				add("mailbox", res.ID, addr, "Mailbox · "+fieldStr(res, "status"), "email")
			}
		}
		for _, res := range rc14ScopedResources(a, actor, "dns_zones") {
			name := fieldStr(res, "domain")
			if name == "" {
				name = fieldStr(res, "name")
			}
			if rc14Match(q, name, fieldStr(res, "status")) {
				add("dns_zone", res.ID, name, "DNS zone · "+fieldStr(res, "status"), "dns")
			}
		}
		for _, res := range rc14ScopedResources(a, actor, "tickets") {
			if rc14Match(q, fieldStr(res, "subject"), fieldStr(res, "status"), fieldStr(res, "priority"), res.ID) {
				add("ticket", res.ID, fieldStr(res, "subject"),
					"Ticket · "+fieldStr(res, "status")+" · "+fieldStr(res, "priority"), "tickets")
			}
		}
		// Accounts are admin/reseller territory only.
		if actor.Role == RoleSuperAdmin || actor.Role == RoleReseller {
			for _, u := range a.visibleAccounts(actor) {
				if rc14Match(q, u.Name, u.Email, string(u.Role), u.Status) {
					add("account", u.ID, u.Name, "Account · "+u.Email+" · "+string(u.Role), "accounts")
				}
			}
		}
		for _, res := range rc14ScopedResources(a, actor, "docker_stacks") {
			name := fieldStr(res, "name")
			if rc14Match(q, name, fieldStr(res, "app"), fieldStr(res, "app_name"),
				fieldStr(res, "image"), fieldStr(res, "status")) {
				add("docker_stack", res.ID, name,
					"Docker stack · "+fieldStr(res, "status"), "docker")
			}
		}
		// Search originally covered only websites/databases/
		// mailboxes/DNS/tickets/accounts/docker — FTP accounts, cron
		// jobs, mail domains/aliases, installed apps, backups and
		// servers existed in the panel but were unfindable via API
		// search. All scoped exactly like the collections above.
		for _, res := range rc14ScopedResources(a, actor, "ftp_accounts") {
			name := fieldStr(res, "username")
			if rc14Match(q, name, fieldStr(res, "domain"), fieldStr(res, "status")) {
				add("ftp_account", res.ID, name, "FTP account", "ftp")
			}
		}
		for _, res := range rc14ScopedResources(a, actor, "cron_jobs") {
			cmd := fieldStr(res, "command")
			if rc14Match(q, cmd, fieldStr(res, "schedule")) {
				add("cron_job", res.ID, cmd, "Cron · "+fieldStr(res, "schedule"), "cron")
			}
		}
		for _, res := range rc14ScopedResources(a, actor, "mail_domains") {
			name := fieldStr(res, "domain")
			if rc14Match(q, name, fieldStr(res, "status")) {
				add("mail_domain", res.ID, name, "Mail domain · "+fieldStr(res, "status"), "email")
			}
		}
		for _, res := range rc14ScopedResources(a, actor, "mail_aliases") {
			src := fieldStr(res, "source")
			if rc14Match(q, src, fieldStr(res, "destination"), fieldStr(res, "kind")) {
				add("mail_alias", res.ID, src,
					"Mail "+fieldStr(res, "kind")+" · "+fieldStr(res, "destination"), "email")
			}
		}
		for _, res := range rc14ScopedResources(a, actor, "installed_apps") {
			name := fieldStr(res, "app_name")
			if name == "" {
				name = fieldStr(res, "app")
			}
			if rc14Match(q, name, fieldStr(res, "app"), fieldStr(res, "domain"), fieldStr(res, "status")) {
				add("installed_app", res.ID, name,
					"Application · "+fieldStr(res, "domain"), "applications")
			}
		}
		for _, res := range rc14ScopedResources(a, actor, "backups") {
			target := fieldStr(res, "target")
			if target == "" {
				target = fieldStr(res, "name")
			}
			if rc14Match(q, target, fieldStr(res, "kind"), fieldStr(res, "status")) {
				add("backup", res.ID, target, "Backup · "+fieldStr(res, "status"), "backups")
			}
		}
		// Servers are admin/reseller territory, like accounts.
		if actor.Role == RoleSuperAdmin || actor.Role == RoleReseller {
			for _, srv := range a.store.Servers() {
				if !canAccessOrg(actor, srv.OrganizationID) {
					continue
				}
				if rc14Match(q, srv.Name, srv.Hostname, srv.IP, srv.OS, srv.Status) {
					add("server", srv.ID, srv.Name,
						"Server · "+srv.Hostname+" · "+srv.Status, "servers")
				}
			}
		}
		sort.SliceStable(results, func(i, j int) bool {
			if results[i].rank != results[j].rank {
				return results[i].rank < results[j].rank
			}
			if results[i].Type != results[j].Type {
				return results[i].Type < results[j].Type
			}
			return results[i].Title < results[j].Title
		})
		if limit := rc14Limit(r, 30, 30); len(results) > limit {
			results = results[:limit]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"query": r.URL.Query().Get("q"), "results": results}})
}

// --- notifications -----------------------------------------------------------

type rc14Notification struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Level     string    `json:"level"` // info | warning | danger
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Page      string    `json:"page"`
	Read      bool      `json:"read"`
	CreatedAt time.Time `json:"created_at"`
}

func (a *app) rc14ReadNotificationIDs(actor *User) map[string]bool {
	read := map[string]bool{}
	for _, res := range a.store.Resources("notification_reads") {
		if res.OwnerID == actor.ID {
			if id := fieldStr(res, "notification_id"); id != "" {
				read[id] = true
			}
		}
	}
	return read
}

func (a *app) rc14Notifications(actor *User) []rc14Notification {
	read := a.rc14ReadNotificationIDs(actor)
	items := []rc14Notification{}
	add := func(id, kind, level, title, body, page string, at time.Time) {
		items = append(items, rc14Notification{id, kind, level, title, body, page, read[id], at})
	}
	for _, res := range a.store.Resources("announcements") {
		level := fieldStr(res, "level")
		if level == "maintenance" || level == "" {
			level = "warning"
			if fieldStr(res, "level") == "" {
				level = "info"
			}
		}
		add("announcement:"+res.ID, "announcement", level,
			fieldStr(res, "title"), fieldStr(res, "body"), "dashboard", res.CreatedAt)
	}
	for _, t := range rc14ScopedResources(a, actor, "tickets") {
		if st := fieldStr(t, "status"); st == "open" || st == "answered" {
			add("ticket:"+t.ID, "ticket", "info",
				"Open ticket: "+fieldStr(t, "subject"),
				"Status "+st+" · priority "+fieldStr(t, "priority"), "tickets", t.UpdatedAt)
		}
	}
	for _, s := range rc14ScopedWebsites(a, actor) {
		if s.Status == "suspended" {
			add("suspended:"+s.ID, "website_suspended", "danger",
				s.Domain+" is suspended",
				"Visitors cannot reach this website until it is activated again.",
				"websites", s.UpdatedAt)
		} else if !s.SSL {
			add("ssl:"+s.ID, "website_no_ssl", "warning",
				s.Domain+" has no SSL certificate",
				"Issue a free Let's Encrypt certificate so visitors get HTTPS.",
				"websites", s.CreatedAt)
		}
	}
	if !actor.TOTPEnabled {
		add("security:2fa:"+actor.ID, "security", "warning",
			"Two-factor authentication is off",
			"Enable 2FA so a stolen password alone cannot sign in to your account.",
			"security", actor.UpdatedAt)
	}
	if placeholderEmail(actor.Email) {
		add("security:email:"+actor.ID, "security", "warning",
			"Change the placeholder account email",
			"Your account still uses "+actor.Email+". Set a real email for password resets and alerts.",
			"security", actor.UpdatedAt)
	}
	if actor.MustChangePassword {
		add("security:password:"+actor.ID, "security", "danger",
			"Change your initial password",
			"This account is still flagged must-change-password. Set a new strong password now.",
			"security", actor.UpdatedAt)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		}
		return items[i].ID < items[j].ID
	})
	if len(items) > 100 {
		items = items[:100]
	}
	return items
}

func (a *app) handleNotificationsRC14(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	rc14PrivateCache(w)
	items := a.rc14Notifications(actor)
	unread := 0
	for _, it := range items {
		if !it.Read {
			unread++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"items": items, "unread_count": unread}})
}

func (a *app) handleNotificationsReadRC14(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		IDs []string `json:"ids"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if len(body.IDs) > 200 {
		writeError(w, r, http.StatusBadRequest, "validation", "ids is limited to 200 entries")
		return
	}
	already := a.rc14ReadNotificationIDs(actor)
	saved := []string{}
	for _, id := range body.IDs {
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 200 || already[id] {
			continue
		}
		a.store.CreateResource("notification_reads", Resource{
			OrganizationID: actor.OrganizationID, OwnerID: actor.ID,
			Fields: map[string]any{"notification_id": id,
				"read_at": time.Now().UTC().Format(time.RFC3339)}})
		already[id] = true
		saved = append(saved, id)
	}
	unread := 0
	for _, it := range a.rc14Notifications(actor) {
		if !it.Read {
			unread++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"read_ids": saved, "unread_count": unread}})
}

// --- activity feed -----------------------------------------------------------

// rc14ActivityScope: nil = everyone (super_admin). Otherwise the set of
// owner IDs whose audit/login rows the actor may see: self for a
// customer, self + own customers for a reseller (never legacy
// no-owner rows, which ownerScope would include for a reseller).
func (a *app) rc14ActivityScope(actor *User) map[string]bool {
	if actor.Role == RoleSuperAdmin {
		return nil
	}
	scope := map[string]bool{actor.ID: true}
	if actor.Role == RoleReseller {
		for _, u := range a.store.Users() {
			if u.ParentID == actor.ID {
				scope[u.ID] = true
			}
		}
	}
	return scope
}

func (a *app) rc14Activity(actor *User, scope map[string]bool, limit int) []map[string]any {
	items := []map[string]any{}
	visible := func(res Resource) bool {
		if scope == nil {
			return true
		}
		return scope[res.OwnerID] ||
			(actor != nil && fieldStr(res, "email") == actor.Email && res.OwnerID == actor.ID)
	}
	for _, res := range a.store.Resources("audit_logs") {
		if !visible(res) {
			continue
		}
		items = append(items, map[string]any{
			"id": res.ID, "kind": "audit", "action": fieldStr(res, "action"),
			"target": fieldStr(res, "target"), "detail": fieldStr(res, "detail"),
			"email": fieldStr(res, "email"), "ip": fieldStr(res, "ip"),
			"owner_id": res.OwnerID, "created_at": res.CreatedAt})
	}
	for _, res := range a.store.Resources("login_history") {
		if !visible(res) {
			continue
		}
		action := "login.failed"
		if fieldBool(res, "success") {
			action = "login.success"
		}
		items = append(items, map[string]any{
			"id": res.ID, "kind": "login", "action": action,
			"target": fieldStr(res, "email"), "detail": fieldStr(res, "detail"),
			"email": fieldStr(res, "email"), "ip": fieldStr(res, "ip"),
			"success":  fieldBool(res, "success"),
			"owner_id": res.OwnerID, "created_at": res.CreatedAt})
	}
	sort.SliceStable(items, func(i, j int) bool {
		ti, _ := items[i]["created_at"].(time.Time)
		tj, _ := items[j]["created_at"].(time.Time)
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return items[i]["id"].(string) > items[j]["id"].(string)
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items
}

func (a *app) handleActivityRC14(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	rc14PrivateCache(w)
	items := a.rc14Activity(actor, a.rc14ActivityScope(actor), rc14Limit(r, 50, 200))
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"items": items}})
}

// --- onboarding --------------------------------------------------------------

func (a *app) handleOnboardingRC14(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	sites := rc14ScopedWebsites(a, actor)
	sslDone := len(sites) > 0
	for _, s := range sites {
		if !s.SSL {
			sslDone = false
		}
	}
	type item struct {
		ID    string `json:"id"`
		Label string `json:"label"`
		Done  bool   `json:"done"`
		Page  string `json:"page"`
		Hint  string `json:"hint"`
	}
	items := []item{
		{"website", "Create your first website", len(sites) > 0, "websites",
			"Add a domain to get its document root, DNS zone and mail domain."},
		{"ssl", "Enable SSL (HTTPS) on every website", sslDone, "websites",
			"Issue a free Let's Encrypt certificate per website."},
		{"dns", "Set up a DNS zone", len(rc14ScopedResources(a, actor, "dns_zones")) > 0, "dns",
			"Zones are created with default A/MX/SPF/DKIM/DMARC records."},
		{"email", "Create a mailbox", len(rc14ScopedResources(a, actor, "mailboxes")) > 0, "email",
			"Create an address like hello@yourdomain and sign in to webmail."},
		{"database", "Create a database", len(rc14ScopedResources(a, actor, "databases")) > 0, "databases",
			"Databases come with a user, phpMyAdmin access and import/export."},
		{"backup", "Take a backup", len(rc14ScopedResources(a, actor, "backups")) > 0, "backups",
			"Back up files and databases before big changes."},
		{"2fa", "Enable two-factor authentication", actor.TOTPEnabled, "security",
			"Protect the panel login with an authenticator app."},
	}
	if actor.Role == RoleCustomer {
		items = append(items, item{"plan", "Check your hosting plan", actor.PlanID != "", "dashboard",
			"Your plan sets website, database, email and disk quotas."})
	} else {
		customers := 0
		for _, u := range a.visibleAccounts(actor) {
			if u.Role == RoleCustomer {
				customers++
			}
		}
		items = append(items, item{"customer", "Create a customer account", customers > 0, "accounts",
			"Customers get their own isolated dashboard, quotas and login."})
	}
	done := 0
	for _, it := range items {
		if it.Done {
			done++
		}
	}
	percent := 0
	if len(items) > 0 {
		percent = done * 100 / len(items)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"items": items, "done": done, "total": len(items), "percent": percent}})
}

// --- security score ----------------------------------------------------------

func (a *app) handleSecurityScoreRC14(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	demo := a.prov == nil
	checks := []rc14Check{}
	add := func(id, label, status, detail, page string) {
		checks = append(checks, rc14Check{id, label, status, detail, page})
	}
	if actor.TOTPEnabled {
		add("2fa", "Two-factor authentication", "pass", "2FA is enabled for your account.", "security")
	} else {
		add("2fa", "Two-factor authentication", "fail", "2FA is off — enable it in Security.", "security")
	}
	if placeholderEmail(actor.Email) {
		add("email", "Real account email", "fail",
			"Account email "+actor.Email+" is a placeholder — set a real address.", "security")
	} else {
		add("email", "Real account email", "pass", "Account email is "+actor.Email+".", "security")
	}
	if actor.MustChangePassword || (actor.Role == RoleSuperAdmin && placeholderEmail(actor.Email)) {
		add("password", "Initial password changed", "fail",
			"This account must still change its initial password.", "security")
	} else {
		add("password", "Initial password changed", "pass",
			"No forced password change is pending.", "security")
	}
	sessions := len(a.sessions.list(actor.ID, bearerToken(r)))
	switch {
	case sessions == 0:
		add("sessions", "Active sessions", "warn",
			"No browser session found for this request (API token?) — session count unknown.", "security")
	case sessions > 5:
		add("sessions", "Active sessions", "warn",
			fmt.Sprintf("%d active sessions — review and revoke ones you do not recognise.", sessions), "security")
	default:
		add("sessions", "Active sessions", "pass",
			fmt.Sprintf("%d active session(s).", sessions), "security")
	}
	if demo {
		add("firewall", "Firewall ("+currentOSInfo().Firewall+")", "warn",
			"Unknown in demo mode — the firewall is only queried on the real server install.", "security")
		add("fail2ban", "Fail2ban", "warn",
			"Unknown in demo mode — fail2ban is only queried on the real server install.", "security")
		add("modsecurity", "ModSecurity WAF", "warn",
			"Unknown in demo mode — ModSecurity presence is only checked on the real server.", "security")
	} else {
		if status, _ := a.prov.FirewallStatus(r.Context()); status == "active" {
			add("firewall", "Firewall ("+currentOSInfo().Firewall+")", "pass", currentOSInfo().Firewall+" is active.", "security")
		} else {
			add("firewall", "Firewall ("+currentOSInfo().Firewall+")", "fail",
				currentOSInfo().Firewall+" status is "+status+" — enable the firewall.", "security")
		}
		fb := a.prov.Fail2banStatus(r.Context())
		if fb["status"] == "active" {
			add("fail2ban", "Fail2ban", "pass", "fail2ban is running with active jails.", "security")
		} else {
			add("fail2ban", "Fail2ban", "warn",
				fmt.Sprintf("fail2ban status is %v — check the service.", fb["status"]), "security")
		}
		if _, err := os.Stat(envOr("LIRA_MODSEC_CONF", "/etc/nginx/modsec/main.conf")); err == nil {
			add("modsecurity", "ModSecurity WAF", "pass", "ModSecurity config is installed.", "security")
		} else {
			add("modsecurity", "ModSecurity WAF", "warn",
				"ModSecurity is not installed (optional; install.sh --with-modsecurity).", "security")
		}
	}
	sites := rc14ScopedWebsites(a, actor)
	withSSL := 0
	for _, s := range sites {
		if s.SSL {
			withSSL++
		}
	}
	switch {
	case len(sites) == 0:
		add("ssl", "SSL coverage", "warn", "No websites yet — nothing to cover.", "websites")
	case withSSL == len(sites):
		add("ssl", "SSL coverage", "pass",
			fmt.Sprintf("All %d website(s) have SSL.", len(sites)), "websites")
	case withSSL == 0:
		add("ssl", "SSL coverage", "fail",
			fmt.Sprintf("None of your %d website(s) has SSL.", len(sites)), "websites")
	default:
		add("ssl", "SSL coverage", "warn",
			fmt.Sprintf("%d of %d website(s) have SSL.", withSSL, len(sites)), "websites")
	}
	if n := len(rc14ScopedResources(a, actor, "backups")); n > 0 {
		add("backups", "Backups exist", "pass", fmt.Sprintf("%d backup(s) recorded.", n), "backups")
	} else {
		add("backups", "Backups exist", "warn", "No backups yet — take one before big changes.", "backups")
	}
	score, grade, recs := rc14Score(checks)
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"score": score, "grade": grade, "checks": checks,
		"recommendations": recs, "demo": demo}})
}

// --- server health score (admin/reseller) ------------------------------------

func (a *app) handleServerHealthScoreRC14(w http.ResponseWriter, r *http.Request) {
	demo := a.prov == nil
	m := collectMetrics()
	checks := []rc14Check{}
	usage := func(id, label string, pct float64) {
		status := "pass"
		if pct >= 90 {
			status = "fail"
		} else if pct >= 75 {
			status = "warn"
		}
		checks = append(checks, rc14Check{id, label, status,
			fmt.Sprintf("%.1f%% used.", pct), "monitoring"})
	}
	usage("cpu", "CPU usage", m.CPUPercent)
	usage("memory", "Memory usage", m.MemoryPercent)
	usage("disk", "Disk usage", m.DiskPercent)
	loadStatus := "pass"
	if m.CPUCount > 0 && m.Load1 > float64(m.CPUCount)*2 {
		loadStatus = "fail"
	} else if m.CPUCount > 0 && m.Load1 > float64(m.CPUCount) {
		loadStatus = "warn"
	}
	checks = append(checks, rc14Check{"load", "Load average (1m)", loadStatus,
		fmt.Sprintf("Load %.2f on %d CPU(s).", m.Load1, m.CPUCount), "monitoring"})

	services := []map[string]any{}
	if demo {
		for _, name := range []string{"nginx", "php-fpm", "mariadb", "postfix", "dovecot", "fail2ban", "docker"} {
			services = append(services, map[string]any{
				"name": name, "label": name, "status": "unknown (demo mode)"})
		}
		checks = append(checks, rc14Check{"services", "Services", "warn",
			"Unknown in demo mode — services are only probed on the real server install. " +
				"Metrics above are this host's real /proc values.", "monitoring"})
	} else {
		services = a.prov.ServiceStatuses(r.Context())
		active := 0
		for _, s := range services {
			if s["status"] == "active" {
				active++
			}
		}
		status := "pass"
		if active == 0 && len(services) > 0 {
			status = "fail"
		} else if active < len(services) {
			status = "warn"
		}
		checks = append(checks, rc14Check{"services", "Services", status,
			fmt.Sprintf("%d of %d managed services are active.", active, len(services)), "monitoring"})
	}
	score, grade, recs := rc14Score(checks)
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"score": score, "grade": grade, "checks": checks,
		"recommendations": recs, "metrics": m, "services": services, "demo": demo}})
}

// --- website health ----------------------------------------------------------

func rc14CertExpiry(domain string) (time.Time, bool) {
	if !validDomain(domain) {
		return time.Time{}, false
	}
	base := envOr("LIRA_LETSENCRYPT_DIR", "/etc/letsencrypt/live")
	path := filepath.Join(base, domain, "cert.pem")
	if !strings.HasPrefix(path, filepath.Clean(base)+string(os.PathSeparator)) {
		return time.Time{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, false
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return time.Time{}, false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}, false
	}
	return cert.NotAfter, true
}

func (a *app) handleWebsiteHealthRC14(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	site, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	checks := []rc14Check{}
	add := func(id, label, status, detail, page string) {
		checks = append(checks, rc14Check{id, label, status, detail, page})
	}
	switch site.Status {
	case "active":
		add("status", "Website status", "pass", site.Domain+" is active.", "websites")
	case "suspended":
		add("status", "Website status", "fail", site.Domain+" is suspended.", "websites")
	default:
		add("status", "Website status", "warn", "Status is "+site.Status+".", "websites")
	}
	// DNS zone + ns1/ns2 glue records.
	var zone *Resource
	for _, z := range a.store.Resources("dns_zones") {
		if fieldStr(z, "domain") == site.Domain || fieldStr(z, "name") == site.Domain {
			if a.canAccessOwner(actor, z.OrganizationID, z.OwnerID) || z.OwnerID == site.OwnerID {
				zz := z
				zone = &zz
			}
			break
		}
	}
	if zone == nil {
		add("dns_zone", "DNS zone", "warn",
			"No DNS zone for "+site.Domain+" in the panel (external DNS may still work).", "dns")
		add("dns_glue", "Nameserver glue (ns1/ns2)", "warn",
			"No zone, so no ns1/ns2 A glue records to check.", "dns")
	} else {
		records := a.zoneRecords(zone.ID)
		add("dns_zone", "DNS zone", "pass",
			fmt.Sprintf("Zone %s exists with %d record(s).", site.Domain, len(records)), "dns")
		glue := map[string]bool{}
		for _, rec := range records {
			if fieldStr(rec, "type") == "A" {
				glue[fieldStr(rec, "name")] = true
			}
		}
		if glue["ns1"] && glue["ns2"] {
			add("dns_glue", "Nameserver glue (ns1/ns2)", "pass",
				"ns1 and ns2 A records exist in the zone.", "dns")
		} else {
			add("dns_glue", "Nameserver glue (ns1/ns2)", "warn",
				"ns1/ns2 A glue records are missing — BIND rejects zones without them.", "dns")
		}
	}
	// SSL + real certificate expiry when readable.
	certExpires := ""
	daysLeft := -1
	if expiry, ok := rc14CertExpiry(site.Domain); ok {
		certExpires = expiry.UTC().Format(time.RFC3339)
		daysLeft = int(time.Until(expiry).Hours() / 24)
	}
	switch {
	case !site.SSL:
		add("ssl", "SSL certificate", "fail",
			"No SSL on this website — issue a Let's Encrypt certificate.", "websites")
	case certExpires != "" && daysLeft < 0:
		add("ssl", "SSL certificate", "fail",
			"Certificate expired on "+certExpires+" — renew it now.", "websites")
	case certExpires != "" && daysLeft < 14:
		add("ssl", "SSL certificate", "warn",
			fmt.Sprintf("Certificate expires in %d day(s) (%s).", daysLeft, certExpires), "websites")
	case certExpires != "":
		add("ssl", "SSL certificate", "pass",
			fmt.Sprintf("Certificate valid for %d more day(s), expires %s.", daysLeft, certExpires), "websites")
	default:
		add("ssl", "SSL certificate", "warn",
			"Panel records SSL as active, but no readable certificate was found at "+
				"/etc/letsencrypt/live/"+site.Domain+"/cert.pem to verify expiry.", "websites")
	}
	// Mail domain + DKIM.
	if md, ok := a.mailDomainRecord(site.Domain); ok &&
		(a.canAccessOwner(actor, md.OrganizationID, md.OwnerID) || md.OwnerID == site.OwnerID) {
		if fieldStr(*md, "dkim_txt") != "" {
			add("mail", "Mail domain + DKIM", "pass",
				"Mail domain exists and a DKIM key is published.", "email")
		} else {
			add("mail", "Mail domain + DKIM", "warn",
				"Mail domain exists but no DKIM key is recorded yet.", "email")
		}
	} else {
		add("mail", "Mail domain + DKIM", "warn",
			"No mail domain for "+site.Domain+" in the panel.", "email")
	}
	// PHP version.
	if site.PHPVersion == "" {
		add("php", "PHP version", "warn", "No PHP version recorded for this website.", "websites")
	} else if site.PHPVersion < "8.1" {
		add("php", "PHP version", "warn",
			"PHP "+site.PHPVersion+" is old — move to a supported 8.x version.", "websites")
	} else {
		add("php", "PHP version", "pass", "Running PHP "+site.PHPVersion+".", "websites")
	}
	diskStatus := "pass"
	if site.DiskMB > 10240 {
		diskStatus = "warn"
	}
	add("disk", "Disk usage", diskStatus,
		fmt.Sprintf("%d MB recorded for this website.", site.DiskMB), "websites")
	score, grade, recs := rc14Score(checks)
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"website_id": site.ID, "domain": site.Domain, "status": site.Status,
		"ssl": site.SSL, "php_version": site.PHPVersion, "disk_mb": site.DiskMB,
		"cert_expires_at": certExpires, "cert_days_left": daysLeft,
		"score": score, "grade": grade, "checks": checks, "recommendations": recs,
		"demo": a.prov == nil}})
}

// --- website clone / staging -------------------------------------------------

const (
	rc14CloneMaxFiles = 5000
	rc14CloneMaxBytes = 512 << 20 // 512 MiB
)

// rc14CopyDocroot recursively copies src -> dst, skipping symlinks and
// special files, capped by file count and total bytes. Both paths must
// already be validated by the caller.
func rc14CopyDocroot(src, dst string) (files int, bytes int64, truncated bool, err error) {
	err = filepath.WalkDir(src, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil // unreadable entry: skip, keep copying the rest
		}
		rel, relErr := filepath.Rel(src, path)
		if relErr != nil || rel == "." {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return nil
		}
		if files >= rc14CloneMaxFiles || bytes+info.Size() > rc14CloneMaxBytes {
			truncated = true
			return filepath.SkipAll
		}
		if mkErr := os.MkdirAll(filepath.Dir(target), 0o755); mkErr != nil {
			return nil
		}
		in, openErr := os.Open(path)
		if openErr != nil {
			return nil
		}
		out, createErr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm()&0o777)
		if createErr != nil {
			_ = in.Close()
			return nil
		}
		n, copyErr := io.Copy(out, in)
		_ = in.Close()
		_ = out.Close()
		if copyErr == nil {
			files++
			bytes += n
		}
		return nil
	})
	return files, bytes, truncated, err
}

func (a *app) handleCloneWebsiteRC14(w http.ResponseWriter, r *http.Request) {
	source, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Domain string `json:"domain"`
		Kind   string `json:"kind"` // staging (default) | clone
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	domain := strings.ToLower(strings.TrimSpace(body.Domain))
	if !validDomain(domain) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"Enter a valid domain for the clone, like staging.example.com")
		return
	}
	if domain == source.Domain {
		writeError(w, r, http.StatusBadRequest, "validation",
			"The clone domain must be different from "+source.Domain)
		return
	}
	kind := strings.ToLower(strings.TrimSpace(body.Kind))
	if kind == "" {
		kind = "staging"
	}
	if kind != "staging" && kind != "clone" {
		writeError(w, r, http.StatusBadRequest, "validation", "kind must be staging or clone")
		return
	}
	ownerID := source.OwnerID
	if ownerID == "" {
		ownerID = userFrom(r.Context()).ID
	}
	created, ok := a.createSiteRecord(w, r, domain, kind, ownerID, source.ID, Website{
		ServerID: source.ServerID, PHPVersion: source.PHPVersion,
		PHPMemoryMB: source.PHPMemoryMB, PHPUploadMB: source.PHPUploadMB,
		PHPMaxExecSec: source.PHPMaxExecSec, WordPress: source.WordPress,
	})
	if !ok {
		return // createSiteRecord already wrote conflict/quota/provision error
	}
	services := a.ensureDomainServicesRC6(r, created.OrganizationID, created.OwnerID, domain)

	filesCopied, bytesCopied, truncated := 0, int64(0), false
	warnings := []string{}
	demo := a.prov == nil
	if demo {
		warnings = append(warnings,
			"Demo mode: website, DNS zone and mail domain recorded only — no files were copied and no vhost was created.")
	} else {
		srcRoot := a.prov.docRoot(source.Domain)
		dstRoot := a.prov.docRoot(domain)
		webRoot := filepath.Clean(a.prov.cfg.WebRoot)
		safe := strings.HasPrefix(srcRoot, webRoot+string(os.PathSeparator)) &&
			strings.HasPrefix(dstRoot, webRoot+string(os.PathSeparator)) && srcRoot != dstRoot
		if !safe {
			warnings = append(warnings, "File copy skipped: document root is outside the web root.")
		} else if _, statErr := os.Stat(srcRoot); statErr != nil {
			warnings = append(warnings,
				"Source document root "+srcRoot+" does not exist yet, so no files were copied.")
		} else {
			var copyErr error
			filesCopied, bytesCopied, truncated, copyErr = rc14CopyDocroot(srcRoot, dstRoot)
			if copyErr != nil {
				warnings = append(warnings, "File copy stopped early: "+copyErr.Error())
			}
			if truncated {
				warnings = append(warnings, fmt.Sprintf(
					"Copy hit the safety cap (%d files / %d MiB) and was truncated — copy the rest over SSH/SFTP.",
					rc14CloneMaxFiles, rc14CloneMaxBytes>>20))
			}
			a.prov.chownWeb(dstRoot)
		}
	}
	warnings = append(warnings,
		"The database was not cloned. Copied config files (e.g. wp-config.php) still point at the source database and URLs — update them before using the clone.")
	msg := fmt.Sprintf("Cloned %s to %s (%s): %d file(s), %d byte(s) copied.",
		source.Domain, domain, kind, filesCopied, bytesCopied)
	job := a.job(created.OrganizationID, "website.clone", domain, "succeeded", msg)
	access := map[string]any{
		"title": domain, "domain": domain, "source_domain": source.Domain,
		"site_url": "http://" + domain, "url": "http://" + domain,
		"docroot": created.DocumentRoot, "php_version": created.PHPVersion,
		"ssl_status": "not_issued", "kind": kind,
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok": true, "data": created, "access": access, "services": services,
		"job": job, "message": msg, "warnings": warnings, "demo": demo,
		"files_copied": filesCopied, "bytes_copied": bytesCopied,
		"copy_truncated": truncated,
	})
}

// --- cache purge -------------------------------------------------------------
// Replaces the v6 handler on the same route: demo mode is an honest
// not_run (200) instead of an error. Real mode purges this site's
// FastCGI cache directory (safe path in PurgeFastcgiCache) and keeps
// the v6 Redis FLUSHDB behaviour/fields.

func (a *app) handleCachePurgeRC14(w http.ResponseWriter, r *http.Request) {
	web, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
			"website_id": web.ID, "domain": web.Domain, "status": "not_run", "demo": true,
			"fastcgi_entries_removed": 0,
			"message": "Demo mode: no cache was purged. On the real server this clears the " +
				"FastCGI cache directory for " + web.Domain + "."},
			"message": "Demo mode: cache purge not run."})
		return
	}
	removed, err := a.prov.PurgeFastcgiCache(web.Domain)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	redisFlushed, redisError := true, ""
	if err := a.prov.RedisFlush(r.Context()); err != nil {
		redisFlushed, redisError = false, err.Error()
	}
	job := a.job(web.OrganizationID, "cache.purge", web.Domain, "succeeded",
		fmt.Sprintf("fastcgi entries removed=%d redis_flushed=%v", removed, redisFlushed))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job": job, "data": map[string]any{
		"website_id": web.ID, "domain": web.Domain, "status": "purged", "demo": false,
		"fastcgi_entries_removed": removed,
		"redis_flushed":           redisFlushed, "redis_error": redisError,
		"note": "Redis purge runs FLUSHDB on database 0, which all sites using the panel constants share (per-site key prefixes keep data separate, but a purge clears cached objects for every site).",
		"message": fmt.Sprintf("FastCGI cache purged for %s (%d entr%s removed).",
			web.Domain, removed, map[bool]string{true: "y", false: "ies"}[removed == 1])},
		"message": "Cache purged for " + web.Domain + "."})
}

// --- account 360 (admin/reseller) --------------------------------------------

func (a *app) handleAccount360RC14(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	target, ok := a.store.UserByID(r.PathValue("id"))
	visible := false
	if ok {
		for _, u := range a.visibleAccounts(actor) {
			if u.ID == target.ID {
				visible = true
			}
		}
	}
	if !ok || !visible {
		writeError(w, r, http.StatusNotFound, "not_found", "Account not found")
		return
	}
	scope := map[string]bool{target.ID: true}
	websites := []Website{}
	for _, s := range a.store.Websites() {
		if s.OwnerID == target.ID {
			websites = append(websites, s)
		}
	}
	owned := func(collection string) []Resource {
		out := []Resource{}
		for _, res := range a.store.Resources(collection) {
			if res.OwnerID == target.ID {
				out = append(out, publicResource(res))
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
		return out
	}
	tickets := owned("tickets")
	openTickets := 0
	for _, t := range tickets {
		if st := fieldStr(t, "status"); st == "open" || st == "answered" {
			openTickets++
		}
	}
	var plan any
	if target.PlanID != "" {
		if p, found := a.store.Plan(target.PlanID); found {
			plan = p
		}
	}
	usage := map[string]any{
		"websites": len(websites), "databases": a.countForOwners(scope, "databases"),
		"email_accounts": a.countForOwners(scope, "mailboxes"),
		"dns_zones":      a.countForOwners(scope, "dns_zones"),
		"backups":        a.countForOwners(scope, "backups"),
		"cron_jobs":      a.countForOwners(scope, "cron_jobs"),
		"ftp_accounts":   a.countForOwners(scope, "ftp_accounts"),
		"disk_mb":        a.diskMBForOwners(scope),
		"tickets_open":   openTickets,
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"user": publicUser(target), "plan": plan, "usage": usage,
		"websites": websites, "tickets": tickets,
		"recent_activity": a.rc14Activity(target, scope, 20),
	}})
}

// --- audit CSV export --------------------------------------------------------

func rc14CSVCell(s string) string {
	// Neutralise spreadsheet formula injection.
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func (a *app) handleAuditExportRC14(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	scope := a.rc14ActivityScope(actor)
	rows := []Resource{}
	for _, res := range a.store.Resources("audit_logs") {
		if scope == nil || scope[res.OwnerID] {
			rows = append(rows, res)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].CreatedAt.After(rows[j].CreatedAt) })
	if len(rows) > 5000 {
		rows = rows[:5000]
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Disposition", "attachment; filename=\"audit-log.csv\"")
	out := csv.NewWriter(w)
	_ = out.Write([]string{"id", "created_at", "email", "action", "target", "detail", "ip"})
	for _, res := range rows {
		_ = out.Write([]string{
			rc14CSVCell(res.ID), res.CreatedAt.UTC().Format(time.RFC3339),
			rc14CSVCell(fieldStr(res, "email")), rc14CSVCell(fieldStr(res, "action")),
			rc14CSVCell(fieldStr(res, "target")), rc14CSVCell(fieldStr(res, "detail")),
			rc14CSVCell(fieldStr(res, "ip"))})
	}
	out.Flush()
}

// --- cron presets ------------------------------------------------------------

func (a *app) handleCronPresetsRC14(w http.ResponseWriter, r *http.Request) {
	presets := []map[string]any{
		{"id": "every_minute", "label": "Every minute", "schedule": "* * * * *",
			"description": "Runs every minute. Use sparingly — queues and health checks."},
		{"id": "every_5_minutes", "label": "Every 5 minutes", "schedule": "*/5 * * * *",
			"description": "Good default for WordPress cron and queue workers."},
		{"id": "every_15_minutes", "label": "Every 15 minutes", "schedule": "*/15 * * * *",
			"description": "Light polling, feeds and sync jobs."},
		{"id": "every_30_minutes", "label": "Every 30 minutes", "schedule": "*/30 * * * *",
			"description": "Half-hourly maintenance tasks."},
		{"id": "hourly", "label": "Hourly", "schedule": "0 * * * *",
			"description": "At minute 0 of every hour."},
		{"id": "every_6_hours", "label": "Every 6 hours", "schedule": "0 */6 * * *",
			"description": "Four times a day, on the hour."},
		{"id": "twice_daily", "label": "Twice daily", "schedule": "0 0,12 * * *",
			"description": "Midnight and midday."},
		{"id": "daily_midnight", "label": "Daily at midnight", "schedule": "0 0 * * *",
			"description": "Once a day at 00:00 server time."},
		{"id": "daily_3am", "label": "Daily at 3 AM", "schedule": "0 3 * * *",
			"description": "Quiet-hours slot — good for backups and reports."},
		{"id": "weekdays_9am", "label": "Weekdays at 9 AM", "schedule": "0 9 * * 1-5",
			"description": "Monday to Friday mornings."},
		{"id": "weekly_sunday", "label": "Weekly (Sunday 3 AM)", "schedule": "0 3 * * 0",
			"description": "Once a week in the quiet hours."},
		{"id": "monthly_first", "label": "Monthly (1st, 3 AM)", "schedule": "0 3 1 * *",
			"description": "First day of every month."},
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": presets, "presets": presets})
}

// --- database optimize -------------------------------------------------------

var rc14TableRe = regexp.MustCompile(`^[A-Za-z0-9_$]{1,64}$`)

func (a *app) handleDatabaseOptimizeRC14(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.databaseForActor(w, r)
	if !ok {
		return
	}
	name := fieldStr(*rec, "name")
	if !validIdent(name) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"This database record has no valid database name to optimize")
		return
	}
	engine := strings.ToLower(fieldStr(*rec, "engine"))
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
			"database": name, "engine": engine, "status": "not_run", "demo": true,
			"tables_optimized": 0,
			"message": "Demo mode: OPTIMIZE TABLE was not run. On the real server this " +
				"optimizes every table in " + name + "."},
			"message": "Demo mode: database optimize not run."})
		return
	}
	if engine == "postgresql" || engine == "postgres" {
		job := a.job(rec.OrganizationID, "database.optimize", name, "failed",
			"PostgreSQL optimize (VACUUM/ANALYZE) is not wired up in the panel yet")
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "job": job, "data": map[string]any{
			"database": name, "engine": engine, "status": "unavailable", "demo": false,
			"tables_optimized": 0,
			"message": "PostgreSQL optimize is not available in the panel yet — run " +
				"VACUUM ANALYZE over SSH. Nothing was changed."},
			"message": "PostgreSQL optimize is not available in the panel yet."})
		return
	}
	// Real MariaDB/MySQL path via the existing rc6 runSQL helper
	// (mysql client over stdin, arg array, no shell).
	out, err := a.runSQL(r.Context(),
		"SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA="+
			sqlQuote(name)+" AND TABLE_TYPE='BASE TABLE';\n")
	if err != nil {
		a.job(rec.OrganizationID, "database.optimize", name, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "provision_failed",
			"Could not list tables in "+name+": "+err.Error())
		return
	}
	tables := []string{}
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || t == "TABLE_NAME" {
			continue
		}
		if rc14TableRe.MatchString(t) {
			tables = append(tables, t)
		}
	}
	if len(tables) > 500 {
		tables = tables[:500]
	}
	if len(tables) == 0 {
		job := a.job(rec.OrganizationID, "database.optimize", name, "succeeded",
			"No tables found — nothing to optimize")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job": job, "data": map[string]any{
			"database": name, "engine": engine, "status": "completed", "demo": false,
			"tables_optimized": 0, "message": name + " has no tables — nothing to optimize."},
			"message": "No tables to optimize in " + name + "."})
		return
	}
	quoted := make([]string, len(tables))
	for i, t := range tables {
		quoted[i] = "`" + name + "`.`" + t + "`"
	}
	if _, err := a.runSQL(r.Context(), "OPTIMIZE TABLE "+strings.Join(quoted, ", ")+";\n"); err != nil {
		a.job(rec.OrganizationID, "database.optimize", name, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "provision_failed",
			"OPTIMIZE TABLE failed for "+name+": "+err.Error())
		return
	}
	msg := fmt.Sprintf("Optimized %d table(s) in %s.", len(tables), name)
	job := a.job(rec.OrganizationID, "database.optimize", name, "succeeded", msg)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job": job, "data": map[string]any{
		"database": name, "engine": engine, "status": "completed", "demo": false,
		"tables_optimized": len(tables), "message": msg},
		"message": msg})
}
