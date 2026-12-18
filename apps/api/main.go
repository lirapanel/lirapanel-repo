// SPDX-License-Identifier: AGPL-3.0-only
// LiraPanel control-plane API — v0.6.0 VPS test release (single server +
// remote-server registry).
//
// Persistent JSON state store + real provisioning (Nginx/PHP-FPM/MariaDB/
// certbot/files/backups/cron) on the local server. LIRAPANEL_DEMO=1 runs
// the labelled demo seed with no provisioning. PostgreSQL/Redis/NATS and
// multi-server agents remain roadmap (see README honest scope).
package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const version = "1.2.7"

// appName is the product name. LiraPanel is the final name (rc2);
// APP_NAME still overrides it for white-label installs.
func appName() string {
	if v := getenv("APP_NAME"); v != "" {
		return v
	}
	return "LiraPanel"
}

type app struct {
	store    Store
	sessions *sessionStore
	log      *slog.Logger
	prov     *Provisioner // nil in demo mode
	demo     bool
	v9       *v9State // v0.9.0 rate limiter + JWKS cache (hardening_v9.go)
	v9Mu     sync.Mutex
}

type ctxKey string

const (
	ctxUser      ctxKey = "user"
	ctxRequestID ctxKey = "request_id"
)

func withUser(ctx context.Context, u *User) context.Context {
	return context.WithValue(ctx, ctxUser, u)
}
func userFrom(ctx context.Context) *User {
	u, _ := ctx.Value(ctxUser).(*User)
	return u
}
func requestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(ctxRequestID).(string)
	return id
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// Consistent error envelope: {"error":{"code","message","request_id"}}
func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	writeErrorExtra(w, r, status, code, message, nil)
}

// writeErrorExtra is writeError plus optional structured fields
// merged into the error object (rc24: wrong_panel_port carries
// correct_url/correct_port). Existing clients that only read
// code/message/request_id are unaffected.
func writeErrorExtra(w http.ResponseWriter, r *http.Request, status int, code, message string, extra map[string]any) {
	errObj := map[string]any{
		"code": code, "message": message, "request_id": requestIDFrom(r.Context()),
	}
	for k, v := range extra {
		if k != "code" && k != "message" && k != "request_id" {
			errObj[k] = v
		}
	}
	writeJSON(w, status, map[string]any{"error": errObj})
}

func (a *app) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := r.Header.Get("X-Request-Id")
		if reqID == "" || len(reqID) > 64 || strings.ContainsAny(reqID, " \t\r\n") {
			reqID = newID("req")
		}
		w.Header().Set("X-Request-Id", reqID)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		// CORS is same-origin by default (rc2): only exact origins in
		// LIRA_CORS_ORIGINS are echoed, never "*". See security_rc2.go.
		if origin := r.Header.Get("Origin"); corsOriginAllowed(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-Id, X-Requested-With")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), ctxRequestID, reqID))
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		// Audit every authenticated mutating request (never bodies/secrets).
		if r.Method != http.MethodGet && r.Method != http.MethodOptions &&
			!strings.HasSuffix(r.URL.Path, "/auth/login") {
			if uid, ok := a.sessions.lookup(bearerToken(r)); ok {
				if actor, found := a.store.UserByID(uid); found {
					a.recordAudit(actor, strings.ToLower(r.Method)+" "+r.URL.Path, r.URL.Path,
						"status "+strconv.Itoa(rec.status), clientIP(r))
				}
			}
		}
		a.log.Info("request", "request_id", reqID, "method", r.Method,
			"path", r.URL.Path, "duration_ms", time.Since(start).Milliseconds())
	})
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	auth := a.requireAuth
	admin := a.requireRole(RoleSuperAdmin)
	adminReseller := a.requireRole(RoleSuperAdmin, RoleReseller)

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok", "service": "lirapanel-api", "app_name": appName(), "version": version,
			"store":        storeKindV9(a.demo),
			"provisioning": a.prov != nil, "time": time.Now().UTC(),
		})
	})
	mux.HandleFunc("POST /api/v1/auth/login", a.handleLoginRC6)
	// rc21 public webmail (no panel auth): status for the styled
	// webmail login page + Roundcube login bridge (handlers_rc21.go).
	mux.HandleFunc("GET /api/v1/public/webmail", a.handlePublicWebmailRC21)
	mux.HandleFunc("POST /api/v1/public/webmail/login", a.handlePublicWebmailLoginRC21)
	mux.HandleFunc("POST /api/v1/auth/logout", auth(a.handleLogout))
	mux.HandleFunc("GET /api/v1/auth/me", auth(a.handleMeRC6))
	mux.HandleFunc("POST /api/v1/auth/stop-impersonation", auth(a.handleStopImpersonation))
	// rc5 user dashboard + announcements
	mux.HandleFunc("GET /api/v1/me/dashboard", auth(a.handleMyDashboard))
	mux.HandleFunc("GET /api/v1/announcements", auth(a.handleListAnnouncements))
	mux.HandleFunc("POST /api/v1/announcements", admin(a.handleCreateAnnouncement))
	mux.HandleFunc("DELETE /api/v1/announcements/{id}", admin(a.handleDeleteAnnouncement))
	mux.HandleFunc("POST /api/v1/auth/change-password", auth(a.handleChangePassword))
	mux.HandleFunc("POST /api/v1/auth/change-email", auth(a.handleChangeEmailRC6))

	// v0.3.0 accounts + plans
	mux.HandleFunc("GET /api/v1/accounts", auth(a.handleListAccounts))
	mux.HandleFunc("POST /api/v1/accounts", adminReseller(a.handleCreateAccount))
	mux.HandleFunc("PATCH /api/v1/accounts/{id}", auth(a.handlePatchAccount))
	mux.HandleFunc("DELETE /api/v1/accounts/{id}", adminReseller(a.handleDeleteAccount))
	mux.HandleFunc("POST /api/v1/accounts/{id}/suspend", adminReseller(a.handleAccountStatus("suspended")))
	mux.HandleFunc("POST /api/v1/accounts/{id}/activate", adminReseller(a.handleAccountStatus("active")))
	mux.HandleFunc("POST /api/v1/accounts/{id}/reset-password", adminReseller(a.handleResetAccountPassword))
	mux.HandleFunc("POST /api/v1/accounts/{id}/impersonate", adminReseller(a.handleImpersonate))
	mux.HandleFunc("GET /api/v1/users", auth(a.handleListAccounts))
	mux.HandleFunc("GET /api/v1/plans", auth(a.handleListPlansRC5))
	mux.HandleFunc("POST /api/v1/plans", admin(a.handleCreatePlan))
	mux.HandleFunc("PATCH /api/v1/plans/{id}", admin(a.handlePatchPlan))
	mux.HandleFunc("DELETE /api/v1/plans/{id}", admin(a.handleDeletePlan))
	mux.HandleFunc("GET /api/v1/system/panel", admin(a.handleGetPanelRC6))
	mux.HandleFunc("GET /api/v1/system/panel/hostname", admin(a.handleGetPanelRC6))
	mux.HandleFunc("POST /api/v1/system/panel/check", admin(a.handlePanelCheckRC6))
	mux.HandleFunc("POST /api/v1/system/panel/hostname", admin(a.handleSetPanelHostnameRC6))
	mux.HandleFunc("POST /api/v1/system/panel/ssl", admin(a.handlePanelSSLRC6))

	mux.HandleFunc("GET /api/v1/organizations", auth(a.handleListOrgs))
	mux.HandleFunc("POST /api/v1/organizations", admin(a.handleCreateOrg))
	mux.HandleFunc("GET /api/v1/organizations/{id}", auth(a.handleGetOrg))
	mux.HandleFunc("PATCH /api/v1/organizations/{id}", adminReseller(a.handlePatchOrg))

	mux.HandleFunc("GET /api/v1/servers", adminReseller(a.handleListServers))
	mux.HandleFunc("POST /api/v1/servers", adminReseller(a.handleCreateServer))
	mux.HandleFunc("GET /api/v1/servers/{id}", adminReseller(a.handleGetServer))
	mux.HandleFunc("PATCH /api/v1/servers/{id}", adminReseller(a.handlePatchServer))
	mux.HandleFunc("DELETE /api/v1/servers/{id}", admin(a.handleDeleteServer))
	mux.HandleFunc("GET /api/v1/servers/{id}/metrics", adminReseller(a.handleServerMetrics))
	mux.HandleFunc("GET /api/v1/servers/{id}/services", adminReseller(a.handleServerServices))
	mux.HandleFunc("POST /api/v1/servers/{id}/reboot", admin(a.handleServerAction("reboot")))
	mux.HandleFunc("POST /api/v1/servers/{id}/maintenance", adminReseller(a.handleServerAction("maintenance")))

	mux.HandleFunc("GET /api/v1/websites", auth(a.handleListWebsites))
	mux.HandleFunc("POST /api/v1/websites", auth(a.requirePermission("websites.create")(a.handleCreateWebsiteRC6)))
	mux.HandleFunc("GET /api/v1/websites/{id}", auth(a.handleGetWebsite))
	mux.HandleFunc("PATCH /api/v1/websites/{id}", auth(a.handlePatchWebsite))
	mux.HandleFunc("DELETE /api/v1/websites/{id}", adminReseller(a.handleDeleteWebsite))
	mux.HandleFunc("POST /api/v1/websites/{id}/suspend", auth(a.handleWebsiteStatus("suspended")))
	mux.HandleFunc("POST /api/v1/websites/{id}/activate", auth(a.handleWebsiteStatus("active")))
	mux.HandleFunc("POST /api/v1/websites/{id}/ssl", auth(a.handleIssueSSL))
	mux.HandleFunc("POST /api/v1/websites/{id}/subdomains", auth(a.handleCreateSubdomain))
	mux.HandleFunc("DELETE /api/v1/websites/{id}/aliases/{alias}", auth(a.handleDeleteAlias))
	mux.HandleFunc("POST /api/v1/websites/{id}/wordpress", auth(a.handleInstallWordPressRC6))
	mux.HandleFunc("POST /api/v1/websites/{id}/repair", auth(a.handleRepairWebsiteRC6))
	mux.HandleFunc("POST /api/v1/system/repair", admin(a.handleSystemRepairRC6))
	mux.HandleFunc("POST /api/v1/websites/{id}/php-settings", auth(a.handlePHPSettingsRC27))
	mux.HandleFunc("PATCH /api/v1/websites/{id}/php-settings", auth(a.handlePHPSettingsRC27))
	mux.HandleFunc("PUT /api/v1/websites/{id}/php-settings", auth(a.handlePHPSettingsRC27))
	mux.HandleFunc("GET /api/v1/upload-limits", auth(a.handleUploadLimitsRC27))
	mux.HandleFunc("PUT /api/v1/admin/upload-limits", admin(a.handleAdminUploadLimitsRC27))
	mux.HandleFunc("PATCH /api/v1/admin/upload-limits", admin(a.handleAdminUploadLimitsRC27))
	mux.HandleFunc("GET /api/v1/websites/{id}/logs", auth(a.handleWebsiteLogs))
	mux.HandleFunc("GET /api/v1/websites/{id}/usage", auth(a.handleWebsiteUsage))
	mux.HandleFunc("GET /api/v1/websites/{id}/files", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleListFilesRC7)))
	mux.HandleFunc("GET /api/v1/websites/{id}/files/content", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleGetFileContent)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/content", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleSaveFileContent)))
	mux.HandleFunc("PUT /api/v1/websites/{id}/files/content", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleSaveFileContent)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/upload", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleUploadFile)))
	mux.HandleFunc("GET /api/v1/websites/{id}/files/download", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleDownloadFile)))
	mux.HandleFunc("DELETE /api/v1/websites/{id}/files", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleDeleteFile)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/mkdir", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleMkdir)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/rename", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleRenameFile)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/move", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleMoveFile)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/copy", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleCopyFile)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/zip", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleZipFiles)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/unzip", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleUnzipFile)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/chmod", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleChmodFile)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/create", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleCreateFile)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/trash", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleTrashFiles)))
	mux.HandleFunc("GET /api/v1/websites/{id}/files/trash", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleListTrash)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/trash/restore", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleRestoreTrash)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/trash/delete", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleDeleteTrash)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/trash/empty", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleEmptyTrash)))
	mux.HandleFunc("GET /api/v1/websites/{id}/files/search", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleSearchFiles)))
	mux.HandleFunc("GET /api/v1/websites/{id}/files/properties", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handleFileProperties)))
	mux.HandleFunc("POST /api/v1/websites/{id}/files/paste", auth(requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(a.handlePasteFiles)))

	mux.HandleFunc("GET /api/v1/databases", auth(a.handleListDatabasesRC6))
	mux.HandleFunc("GET /api/v1/databases/phpmyadmin", auth(a.handlePHPMyAdminStatus))
	mux.HandleFunc("POST /api/v1/databases/phpmyadmin/verify", a.handlePHPMyAdminVerify)
	mux.HandleFunc("GET /api/v1/databases/{id}", auth(a.handleGetDatabaseRC6))
	mux.HandleFunc("PATCH /api/v1/databases/{id}", auth(a.handlePatchDatabaseRC6))
	mux.HandleFunc("PUT /api/v1/databases/{id}", auth(a.handlePatchDatabaseRC6))
	mux.HandleFunc("POST /api/v1/databases/{id}/phpmyadmin-token", auth(a.handlePHPMyAdminToken))
	mux.HandleFunc("POST /api/v1/databases/{id}/password", auth(a.handleDatabasePasswordRC27))
	mux.HandleFunc("PUT /api/v1/databases/{id}/privileges", auth(a.handleDatabasePrivileges))
	mux.HandleFunc("PATCH /api/v1/databases/{id}/privileges", auth(a.handleDatabasePrivileges))
	mux.HandleFunc("GET /api/v1/databases/{id}/export", auth(a.handleDatabaseExportRC27))
	mux.HandleFunc("POST /api/v1/databases/{id}/import", auth(a.handleDatabaseImportRC27))
	mux.HandleFunc("POST /api/v1/databases", auth(a.requirePermission("databases.create")(a.handleCreateDatabase)))
	mux.HandleFunc("DELETE /api/v1/databases/{id}", auth(a.handleDeleteDatabase))
	mux.HandleFunc("GET /api/v1/backups", auth(requireFeature("LIRA_FEATURE_BACKUPS", "Backups", "--without-backups")(a.handleListResources("backups"))))
	mux.HandleFunc("POST /api/v1/backups", auth(requireFeature("LIRA_FEATURE_BACKUPS", "Backups", "--without-backups")(a.requirePermission("backups.create")(a.handleCreateBackup))))
	mux.HandleFunc("POST /api/v1/backups/{id}/restore", auth(requireFeature("LIRA_FEATURE_BACKUPS", "Backups", "--without-backups")(a.handleRestoreBackup)))
	mux.HandleFunc("DELETE /api/v1/backups/{id}", auth(requireFeature("LIRA_FEATURE_BACKUPS", "Backups", "--without-backups")(a.handleDeleteBackup)))

	mux.HandleFunc("GET /api/v1/system/metrics", adminReseller(a.handleSystemMetrics))
	mux.HandleFunc("GET /api/v1/system/services", adminReseller(a.handleSystemServices))
	mux.HandleFunc("POST /api/v1/system/services/{name}/restart", admin(a.handleRestartService))
	mux.HandleFunc("GET /api/v1/system/firewall", adminReseller(a.handleFirewall))
	mux.HandleFunc("GET /api/v1/system/cron", auth(a.handleListCronRC5))
	mux.HandleFunc("POST /api/v1/system/cron", auth(a.handleCreateCronRC5))
	mux.HandleFunc("DELETE /api/v1/system/cron/{id}", auth(a.handleDeleteCronRC5))
	mux.HandleFunc("GET /api/v1/cron", auth(a.handleListCronRC5))
	mux.HandleFunc("POST /api/v1/cron", auth(a.handleCreateCronRC5))
	mux.HandleFunc("DELETE /api/v1/cron/{id}", auth(a.handleDeleteCronRC5))

	mux.HandleFunc("GET /api/v1/domains", auth(a.handleListDomains))
	mux.HandleFunc("POST /api/v1/domains", auth(a.handleCreateDomainRC6))
	// v0.4.0 email
	mux.HandleFunc("GET /api/v1/mail/status", auth(a.handleMailStatus))
	mux.HandleFunc("GET /api/v1/mail/domains", auth(a.handleListMailDomains))
	mux.HandleFunc("POST /api/v1/mail/domains", auth(a.handleCreateMailDomain))
	mux.HandleFunc("DELETE /api/v1/mail/domains/{id}", auth(a.handleDeleteMailDomain))
	mux.HandleFunc("POST /api/v1/mail/domains/{id}/dkim/regenerate", auth(a.handleRegenerateDKIM))
	mux.HandleFunc("GET /api/v1/mail/dns-records", auth(a.handleMailDNSRecords))
	mux.HandleFunc("GET /api/v1/mail/queue", adminReseller(a.handleMailQueue))
	mux.HandleFunc("GET /api/v1/mailboxes", auth(a.handleListMailboxesRC6))
	mux.HandleFunc("POST /api/v1/mailboxes", auth(a.handleCreateMailboxRC6))
	mux.HandleFunc("PATCH /api/v1/mailboxes/{id}", auth(a.handlePatchMailbox))
	mux.HandleFunc("POST /api/v1/mailboxes/{id}/password", auth(a.handleMailboxPasswordRC27))
	mux.HandleFunc("POST /api/v1/email/mailboxes/{id}/password", auth(a.handleMailboxPasswordRC27))
	mux.HandleFunc("DELETE /api/v1/mailboxes/{id}", auth(a.handleDeleteMailbox))
	mux.HandleFunc("GET /api/v1/mail/aliases", auth(a.handleListMailAliases))
	mux.HandleFunc("POST /api/v1/mail/aliases", auth(a.handleCreateMailAlias))
	mux.HandleFunc("DELETE /api/v1/mail/aliases/{id}", auth(a.handleDeleteMailAlias))
	// v0.4.0 DNS
	mux.HandleFunc("GET /api/v1/dns/zones", auth(a.handleListDNSZones))
	mux.HandleFunc("POST /api/v1/dns/zones", auth(a.handleDNSZoneMutationRC8(a.handleCreateDNSZone)))
	mux.HandleFunc("DELETE /api/v1/dns/zones/{id}", auth(a.handleDNSZoneMutationRC8(a.handleDeleteDNSZone)))
	mux.HandleFunc("GET /api/v1/dns/zones/{id}/records", auth(a.handleListDNSRecords))
	mux.HandleFunc("POST /api/v1/dns/zones/{id}/records", auth(a.handleDNSZoneMutationRC8(a.handleCreateDNSRecord)))
	mux.HandleFunc("GET /api/v1/dns/zones/{id}/export", auth(a.handleExportZone))
	mux.HandleFunc("POST /api/v1/dns/zones/{id}/template", auth(a.handleDNSZoneMutationRC8(a.handleDNSTemplate)))
	mux.HandleFunc("PATCH /api/v1/dns/records/{id}", auth(a.handleDNSZoneMutationRC8(a.handlePatchDNSRecord)))
	mux.HandleFunc("DELETE /api/v1/dns/records/{id}", auth(a.handleDNSZoneMutationRC8(a.handleDeleteDNSRecord)))
	mux.HandleFunc("GET /api/v1/dns/propagation", auth(a.handleDNSPropagation))
	// rc8 BIND9 status/control
	mux.HandleFunc("GET /api/v1/dns/bind", auth(a.handleBindStatus))
	mux.HandleFunc("POST /api/v1/dns/bind/{action}", admin(a.handleBindAction))
	// v0.4.0 FTP
	mux.HandleFunc("GET /api/v1/ftp/accounts", auth(a.handleListFTP))
	mux.HandleFunc("POST /api/v1/ftp/accounts", auth(a.handleCreateFTP))
	mux.HandleFunc("PATCH /api/v1/ftp/accounts/{id}", auth(a.handlePatchFTP))
	mux.HandleFunc("DELETE /api/v1/ftp/accounts/{id}", auth(a.handleDeleteFTP))
	// v0.4.0 security centre + 2FA
	mux.HandleFunc("GET /api/v1/security/fail2ban", adminReseller(a.handleFail2ban))
	// rc23: Fail2ban unban, ClamAV status/scan/update, install builder
	mux.HandleFunc("POST /api/v1/security/fail2ban/unban", admin(a.handleFail2banUnban))
	mux.HandleFunc("GET /api/v1/security/clamav", adminReseller(a.handleClamAVStatus))
	mux.HandleFunc("POST /api/v1/security/clamav/scan", auth(a.handleClamAVScan))
	mux.HandleFunc("POST /api/v1/security/clamav/update", admin(a.handleClamAVUpdate))
	mux.HandleFunc("GET /api/v1/platform/install-command", admin(a.handleInstallCommand))
	mux.HandleFunc("POST /api/v1/platform/install-command", admin(a.handleInstallCommand))
	mux.HandleFunc("GET /api/v1/security/firewall/rules", adminReseller(a.handleFirewallRules))
	mux.HandleFunc("POST /api/v1/security/firewall/rules", admin(a.handleAddFirewallRule))
	mux.HandleFunc("DELETE /api/v1/security/firewall/rules", admin(a.handleDeleteFirewallRule))
	mux.HandleFunc("GET /api/v1/security/ssh-keys", admin(a.handleListSSHKeys))
	mux.HandleFunc("POST /api/v1/security/ssh-keys", admin(a.handleAddSSHKey))
	mux.HandleFunc("DELETE /api/v1/security/ssh-keys", admin(a.handleDeleteSSHKey))
	mux.HandleFunc("GET /api/v1/security/audit", auth(a.handleAuditLog("audit_logs")))
	mux.HandleFunc("GET /api/v1/security/login-history", auth(a.handleAuditLog("login_history")))
	mux.HandleFunc("GET /api/v1/auth/2fa/status", auth(a.handle2FAStatus))
	mux.HandleFunc("POST /api/v1/auth/2fa/enroll", auth(a.handle2FAEnroll))
	mux.HandleFunc("POST /api/v1/auth/2fa/confirm", auth(a.handle2FAConfirm))
	mux.HandleFunc("POST /api/v1/auth/2fa/disable", auth(a.handle2FADisable))

	collections := map[string]string{
		"ssl": "ssl",
	}
	for path, collection := range collections {
		mux.HandleFunc("GET /api/v1/"+path, auth(a.handleListResources(collection)))
		mux.HandleFunc("POST /api/v1/"+path, auth(a.handleCreateResource(collection)))
		mux.HandleFunc("DELETE /api/v1/"+path+"/{id}", adminReseller(a.handleDeleteResource(collection)))
	}

	mux.HandleFunc("GET /api/v1/jobs", adminReseller(a.handleListJobs))
	mux.HandleFunc("GET /api/v1/jobs/{id}", adminReseller(a.handleGetJob))
	mux.HandleFunc("POST /api/v1/jobs/{id}/cancel", adminReseller(a.handleCancelJob))
	mux.HandleFunc("GET /api/v1/jobs/{id}/logs", adminReseller(a.handleJobLogs))

	mux.HandleFunc("GET /api/v1/monitoring/overview", adminReseller(a.handleMonitoringOverviewRC6))

	// v0.5.0 Docker
	mux.HandleFunc("GET /api/v1/docker", adminReseller(a.handleDockerStatus))
	mux.HandleFunc("GET /api/v1/containers", adminReseller(a.handleDockerStatus))
	mux.HandleFunc("POST /api/v1/docker/containers", adminReseller(a.handleDockerCreate))
	mux.HandleFunc("POST /api/v1/containers", adminReseller(a.handleDockerCreate))
	mux.HandleFunc("POST /api/v1/docker/containers/{id}/start", adminReseller(a.handleDockerAction("start")))
	mux.HandleFunc("POST /api/v1/docker/containers/{id}/stop", adminReseller(a.handleDockerAction("stop")))
	mux.HandleFunc("POST /api/v1/docker/containers/{id}/restart", adminReseller(a.handleDockerAction("restart")))
	mux.HandleFunc("POST /api/v1/docker/containers/{id}/remove", adminReseller(a.handleDockerAction("remove")))
	mux.HandleFunc("DELETE /api/v1/docker/containers/{id}", adminReseller(a.handleDockerAction("remove")))
	mux.HandleFunc("GET /api/v1/docker/containers/{id}/logs", adminReseller(a.handleDockerLogs))
	// rc2 Docker Compose stacks
	// rc8: catalog with login hints, async install + live progress.
	// rc19: HTTP catalog apps on a direct public port
	// (http://<server-ip>:<port>/); /apps/<stack>/ proxy + optional
	// basic auth is secondary only.
	mux.HandleFunc("GET /api/v1/docker/catalog", auth(a.handleDockerCatalogRC8))
	mux.HandleFunc("POST /api/v1/docker/catalog/{id}/install", auth(a.handleDockerCatalogInstallRC8))
	mux.HandleFunc("GET /api/v1/docker/install-jobs/{id}", auth(a.handleDockerInstallJob))
	mux.HandleFunc("GET /api/v1/docker/stacks", auth(a.handleDockerStacksRC8))
	mux.HandleFunc("GET /api/v1/docker/stacks/{name}/access", auth(a.handleDockerStackAccessGet))
	mux.HandleFunc("POST /api/v1/docker/stacks/{name}/access", auth(a.handleDockerStackAccessSet))
	mux.HandleFunc("DELETE /api/v1/docker/stacks/{name}/access", auth(a.handleDockerStackAccessDelete))
	mux.HandleFunc("POST /api/v1/docker/stacks", adminReseller(a.handleDockerStackCreate))
	mux.HandleFunc("POST /api/v1/docker/stacks/from-git", adminReseller(a.handleDockerStackFromGit))
	mux.HandleFunc("POST /api/v1/docker/stacks/{name}/start", auth(a.handleDockerStackActionRC6("start")))
	mux.HandleFunc("POST /api/v1/docker/stacks/{name}/stop", auth(a.handleDockerStackActionRC6("stop")))
	mux.HandleFunc("POST /api/v1/docker/stacks/{name}/restart", auth(a.handleDockerStackActionRC6("restart")))
	mux.HandleFunc("POST /api/v1/docker/stacks/{name}/remove", auth(a.handleDockerStackRemoveRC8))
	mux.HandleFunc("DELETE /api/v1/docker/stacks/{name}", auth(a.handleDockerStackRemoveRC8))
	// v0.5.0 monitoring / alerts / notifications / uptime
	mux.HandleFunc("GET /api/v1/monitoring/history", adminReseller(a.handleMetricsHistory))
	mux.HandleFunc("GET /api/v1/monitoring/alert-rules", adminReseller(a.handleListAlertRules))
	mux.HandleFunc("POST /api/v1/monitoring/alert-rules", adminReseller(a.handleCreateAlertRule))
	mux.HandleFunc("PATCH /api/v1/monitoring/alert-rules/{id}", adminReseller(a.handlePatchAlertRule))
	mux.HandleFunc("DELETE /api/v1/monitoring/alert-rules/{id}", adminReseller(a.handleDeleteAlertRule))
	mux.HandleFunc("GET /api/v1/monitoring/alert-events", adminReseller(a.handleListAlertEvents))
	mux.HandleFunc("GET /api/v1/monitoring/notifications", admin(a.handleGetNotifySettings))
	mux.HandleFunc("POST /api/v1/monitoring/notifications", admin(a.handleSetNotifySettings))
	mux.HandleFunc("POST /api/v1/monitoring/notifications/test", admin(a.handleTestNotify))
	mux.HandleFunc("GET /api/v1/monitoring/uptime", adminReseller(a.handleListUptime))
	mux.HandleFunc("POST /api/v1/monitoring/uptime", auth(a.handleCreateUptime))
	mux.HandleFunc("POST /api/v1/monitoring/uptime/{id}/check", auth(a.handleRunUptime))
	mux.HandleFunc("DELETE /api/v1/monitoring/uptime/{id}", auth(a.handleDeleteUptime))
	// v0.5.0 marketplace
	mux.HandleFunc("GET /api/v1/marketplace", auth(a.handleMarketplaceCatalog))
	mux.HandleFunc("GET /api/v1/marketplace/installed", auth(a.handleInstalledAppsRC6))
	mux.HandleFunc("POST /api/v1/marketplace/{app}/install", auth(a.handleInstallApp))
	mux.HandleFunc("GET /api/v1/marketplace/install-jobs/{id}", auth(a.handleCMSInstallJob))
	mux.HandleFunc("DELETE /api/v1/marketplace/installed/{id}", auth(a.handleDeleteInstalledAppRC13))
	// v0.5.0 billing
	mux.HandleFunc("GET /api/v1/billing/settings", admin(a.handleGetBillingSettings))
	mux.HandleFunc("POST /api/v1/billing/settings", admin(a.handleSetBillingSettings))
	mux.HandleFunc("GET /api/v1/billing/invoices", auth(a.handleListInvoices))
	mux.HandleFunc("POST /api/v1/billing/invoices", adminReseller(a.handleCreateInvoice))
	mux.HandleFunc("PATCH /api/v1/billing/invoices/{id}", adminReseller(a.handlePatchInvoice))
	mux.HandleFunc("POST /api/v1/billing/invoices/{id}/mark-paid", adminReseller(a.handleMarkInvoicePaid))
	mux.HandleFunc("POST /api/v1/billing/invoices/{id}/cancel", adminReseller(a.handleCancelInvoice))
	mux.HandleFunc("POST /api/v1/billing/invoices/{id}/checkout", auth(a.handleInvoiceCheckout))
	mux.HandleFunc("DELETE /api/v1/billing/invoices/{id}", admin(a.handleDeleteInvoice))
	mux.HandleFunc("GET /api/v1/billing/subscriptions", auth(a.handleListSubscriptions))
	mux.HandleFunc("POST /api/v1/billing/subscriptions", adminReseller(a.handleCreateSubscription))
	mux.HandleFunc("PATCH /api/v1/billing/subscriptions/{id}", adminReseller(a.handlePatchSubscription))
	mux.HandleFunc("DELETE /api/v1/billing/subscriptions/{id}", adminReseller(a.handleDeleteSubscription))
	// v0.5.0 multi-server registry + agent heartbeat (token auth, no session)
	mux.HandleFunc("POST /api/v1/servers/remote", admin(a.handleRegisterRemoteServer))
	mux.HandleFunc("POST /api/v1/servers/{id}/enrollment-token", admin(a.handleRotateEnrollment))
	mux.HandleFunc("POST /api/v1/agent/heartbeat", a.handleAgentHeartbeat)
	// v0.5.0 support tickets
	mux.HandleFunc("GET /api/v1/tickets", auth(a.handleListTickets))
	mux.HandleFunc("POST /api/v1/tickets", auth(a.handleCreateTicket))
	mux.HandleFunc("GET /api/v1/tickets/{id}", auth(a.handleGetTicket))
	mux.HandleFunc("POST /api/v1/tickets/{id}/reply", auth(a.handleReplyTicket))
	mux.HandleFunc("PATCH /api/v1/tickets/{id}", auth(a.handlePatchTicket))

	// v0.6.0 developer platform, cache, backups v2, remote jobs, plugins
	a.registerV6Routes(mux, auth, adminReseller)
	a.registerV6RemoteRoutes(mux)
	a.registerV7Routes(mux, auth, admin, adminReseller)
	a.registerV8Routes(mux, auth, admin, adminReseller)
	a.registerV9(mux, auth, admin)
	a.registerWorkerRoutes(mux, auth) // queue workers
	// rc8 PHP manager (versions 8.1-8.5, extensions, rebuild; async jobs)
	// rc20: any logged-in user may enable/disable extensions and poll
	// their own PHP jobs; installing versions/extensions and rebuild
	// stay admin. /php/manager/... aliases match the frontend calls.
	mux.HandleFunc("GET /api/v1/php/manager", auth(a.handlePHPManager))
	mux.HandleFunc("POST /api/v1/php/versions/{v}/install", admin(a.handlePHPVersionInstall))
	mux.HandleFunc("POST /api/v1/php/versions/{v}/extensions/{ext}/install", admin(a.handlePHPExtensionAction("install")))
	mux.HandleFunc("POST /api/v1/php/versions/{v}/extensions/{ext}/enable", auth(a.handlePHPExtensionAction("enable")))
	mux.HandleFunc("POST /api/v1/php/versions/{v}/extensions/{ext}/disable", auth(a.handlePHPExtensionAction("disable")))
	mux.HandleFunc("POST /api/v1/php/versions/{v}/rebuild", admin(a.handlePHPRebuild))
	mux.HandleFunc("POST /api/v1/php/rebuild", admin(a.handlePHPRebuildAlias))
	mux.HandleFunc("POST /api/v1/php/manager/rebuild", admin(a.handlePHPRebuildAlias))
	mux.HandleFunc("POST /api/v1/php/manager/restart", admin(a.handlePHPRebuildAlias))
	mux.HandleFunc("POST /api/v1/php/manager/install", admin(a.handlePHPVersionInstallByBody))
	mux.HandleFunc("POST /api/v1/php/manager/versions/{v}/install", admin(a.handlePHPVersionInstall))
	mux.HandleFunc("POST /api/v1/php/manager/versions/{v}/extensions/{ext}/install", admin(a.handlePHPExtensionAction("install")))
	mux.HandleFunc("POST /api/v1/php/manager/versions/{v}/extensions/{ext}/enable", auth(a.handlePHPExtensionAction("enable")))
	mux.HandleFunc("POST /api/v1/php/manager/versions/{v}/extensions/{ext}/disable", auth(a.handlePHPExtensionAction("disable")))
	mux.HandleFunc("POST /api/v1/php/manager/extensions/install", admin(a.handlePHPExtensionActionByBody("install")))
	mux.HandleFunc("POST /api/v1/php/manager/extensions/enable", auth(a.handlePHPExtensionActionByBody("enable")))
	mux.HandleFunc("POST /api/v1/php/manager/extensions/disable", auth(a.handlePHPExtensionActionByBody("disable")))
	mux.HandleFunc("GET /api/v1/php/jobs/{id}", auth(a.handlePHPJob))
	// rc27 per-PHP-version upload limits (admin writes, any role reads)
	mux.HandleFunc("GET /api/v1/php/versions/{v}/limits", auth(a.handlePHPVersionLimitsRC27))
	mux.HandleFunc("PUT /api/v1/php/versions/{v}/limits", admin(a.handlePHPVersionLimitsRC27))
	mux.HandleFunc("PATCH /api/v1/php/versions/{v}/limits", admin(a.handlePHPVersionLimitsRC27))
	mux.HandleFunc("POST /api/v1/php/versions/{v}/limits", admin(a.handlePHPVersionLimitsRC27))
	// rc20 IP management (auto-detected + admin records/assignments)
	mux.HandleFunc("GET /api/v1/ips", auth(a.handleListIPs))
	mux.HandleFunc("POST /api/v1/ips", admin(a.handleCreateIP))
	mux.HandleFunc("PATCH /api/v1/ips/{id}", admin(a.handlePatchIP))
	mux.HandleFunc("DELETE /api/v1/ips/{id}", admin(a.handleDeleteIP))
	mux.HandleFunc("POST /api/v1/ips/{id}/assign", admin(a.handleAssignIP))
	mux.HandleFunc("POST /api/v1/ips/{id}/unassign", admin(a.handleUnassignIP))
	// rc14 search / notifications / activity / onboarding / scores /
	// clone / account 360 / audit export / cron
	// presets / database optimize (handlers_rc14.go). Cache purge
	// stays on its v6 route, now served by handleCachePurgeRC14.
	mux.HandleFunc("GET /api/v1/search", auth(a.handleSearchRC14))
	mux.HandleFunc("GET /api/v1/notifications", auth(a.handleNotificationsRC14))
	mux.HandleFunc("POST /api/v1/notifications/read", auth(a.handleNotificationsReadRC14))
	mux.HandleFunc("GET /api/v1/activity", auth(a.handleActivityRC14))
	mux.HandleFunc("GET /api/v1/onboarding", auth(a.handleOnboardingRC14))
	mux.HandleFunc("GET /api/v1/security/score", auth(a.handleSecurityScoreRC14))
	mux.HandleFunc("GET /api/v1/server/health-score", adminReseller(a.handleServerHealthScoreRC14))
	mux.HandleFunc("GET /api/v1/websites/{id}/health", auth(a.handleWebsiteHealthRC14))
	mux.HandleFunc("POST /api/v1/websites/{id}/clone", auth(a.handleCloneWebsiteRC14))
	mux.HandleFunc("GET /api/v1/accounts/{id}/360", adminReseller(a.handleAccount360RC14))
	mux.HandleFunc("GET /api/v1/security/audit/export", auth(a.handleAuditExportRC14))
	mux.HandleFunc("GET /api/v1/cron/presets", auth(a.handleCronPresetsRC14))
	mux.HandleFunc("POST /api/v1/databases/{id}/optimize", auth(a.handleDatabaseOptimizeRC14))
	mux.HandleFunc("GET /api/v1/remote-jobs", admin(a.handleListAllRemoteJobs))
	mux.HandleFunc("POST /api/v1/remote-jobs", admin(a.handleCreateRemoteJobByBody))

	// Serve the built frontend (SPA fallback) when present, so the panel
	// works behind the nginx panel vhosts (2087 admin / 2083 user,
	// panel domain) and directly on the API port.
	if dist := getenv("LIRA_WEB_DIST"); dist != "" {
		if _, err := os.Stat(dist + "/index.html"); err == nil {
			mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
				// rc1: never mask API 404s with the SPA shell — an
				// unknown /api/ path is a JSON 404, not index.html.
				if strings.HasPrefix(r.URL.Path, "/api/") {
					writeError(w, r, http.StatusNotFound, "not_found", "No such API endpoint: "+r.URL.Path)
					return
				}
				// Confine to dist: clean the joined path and require
				// it to stay inside, so /../ cannot escape the SPA root.
				cleanDist := filepath.Clean(dist)
				target := filepath.Join(cleanDist, filepath.Clean("/"+r.URL.Path))
				if target != cleanDist && !strings.HasPrefix(target, cleanDist+string(os.PathSeparator)) {
					serveStaticFile(w, r, filepath.Join(cleanDist, "index.html"))
					return
				}
				if info, err := os.Stat(target); err != nil || info.IsDir() {
					// SPA route (or unknown path): serve the shell.
					// rc17: cache/compression headers via serveStaticFile.
					serveStaticFile(w, r, filepath.Join(cleanDist, "index.html"))
					return
				}
				serveStaticFile(w, r, target)
			})
		}
	}

	return a.v9Middleware(a.middleware(mux))
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	store, demo, err := openStoreV9(getenv("LIRAPANEL_STATE"))
	if err != nil {
		log.Error("cannot open state store", "error", err)
		os.Exit(1)
	}
	// v1.2.0: apply the installer-chosen panel hostname (env) once.
	if !demo {
		applyInstallerPanelHostname(store)
	}
	a := &app{store: store, sessions: newSessionStore(), log: log, demo: demo}
	if !demo {
		a.prov = NewProvisioner(provConfigFromEnv())
		// rc6 upgrade backfill: mail domain + DNS defaults + app
		// records for websites created before rc6 (idempotent).
		go a.backfillOnStartupRC6(context.Background())
		a.startMonitoringLoop()
		go func() { // v0.6.0 scheduled backups ticker
			t := time.NewTicker(time.Minute)
			defer t.Stop()
			for range t.C {
				if backupsEnabled() { // v1.1.1 --without-backups
					a.runDueBackupSchedules(context.Background())
				}
			}
		}()
	}
	addr := getenv("LIRA_API_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8090"
		if demo {
			addr = ":8080"
		}
	}
	srv := &http.Server{
		Addr: addr, Handler: a.routes(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 60 * time.Second,
		WriteTimeout: 120 * time.Second, IdleTimeout: 120 * time.Second,
	}
	// v0.9.0: optional mTLS agent listener (LIRA_MTLS_ENABLED=1).
	if _, _, err := a.startMTLSListener(); err != nil {
		log.Error("cannot start mTLS listener", "error", err)
		os.Exit(1)
	}
	log.Info("api listening", "app_name", appName(), "addr", addr, "version", version,
		"demo", demo, "provisioning", a.prov != nil)
	if err := srv.ListenAndServe(); err != nil {
		log.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
