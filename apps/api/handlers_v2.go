// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.2.0 VPS-testable endpoints: real provisioning, file manager, backups,
// services, firewall, cron, system metrics. When a.prov is nil (demo mode)
// operations are recorded honestly as demo jobs instead of faking success
// on a real system.

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func (a *app) job(org, typ, target, status, msg string) Job {
	return a.store.CreateJob(Job{OrganizationID: org, Type: typ, Target: target, Status: status, Message: msg})
}

// --- SSL ---

func (a *app) handleIssueSSL(w http.ResponseWriter, r *http.Request) {
	web, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	_ = decodeJSON(w, r, &body)
	if body.Email == "" {
		body.Email = userFrom(r.Context()).Email
	}
	if a.prov == nil {
		job := a.job(web.OrganizationID, "ssl.issue", web.Domain, "failed", "Demo mode: certbot not run")
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "SSL issuance needs the real server install (demo mode). Job "+job.ID)
		return
	}
	out, err := a.prov.IssueSSL(r.Context(), web.Domain, body.Email)
	if err != nil {
		a.job(web.OrganizationID, "ssl.issue", web.Domain, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "ssl_failed", err.Error())
		return
	}
	updated, _ := a.store.UpdateWebsite(web.ID, map[string]any{"ssl": true})
	job := a.job(web.OrganizationID, "ssl.issue", web.Domain, "succeeded", "Let's Encrypt certificate installed; HTTPS redirect enabled")
	writeJSON(w, http.StatusOK, map[string]any{"data": updated, "job": job, "output": out})
}

// --- Databases (real MariaDB when provisioner present) ---

func (a *app) handleCreateDatabase(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var body struct {
		Name           string `json:"name"`
		Username       string `json:"username"`
		Password       string `json:"password"`
		Engine         string `json:"engine"`
		Charset        string `json:"charset"`
		Collation      string `json:"collation"`
		Host           string `json:"host"`
		OrganizationID string `json:"organization_id"`
		OwnerID        string `json:"owner_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Name = strings.ToLower(strings.TrimSpace(body.Name))
	body.Username = strings.ToLower(strings.TrimSpace(body.Username))
	if body.Engine == "" {
		body.Engine = "mariadb"
	}
	charset, collation, cerr := validCharsetCollationRC27(
		strings.ToLower(strings.TrimSpace(body.Charset)),
		strings.ToLower(strings.TrimSpace(body.Collation)))
	if cerr != nil {
		writeError(w, r, http.StatusBadRequest, "validation", cerr.Error())
		return
	}
	if body.Host != "" && body.Host != "localhost" {
		writeError(w, r, http.StatusBadRequest, "validation", "Database host is localhost only on this server (remote database hosts are not enabled)")
		return
	}
	if body.Engine != "mariadb" {
		writeError(w, r, http.StatusBadRequest, "validation", "v0.3.0 supports MariaDB only (PostgreSQL provisioning is on the roadmap)")
		return
	}
	if !validIdent(body.Name) {
		writeError(w, r, http.StatusBadRequest, "validation", "database name must be lowercase letters/numbers/underscore, start with a letter, 3-64 chars (example: myapp_db)")
		return
	}
	if body.Username == "" {
		body.Username = body.Name + "_user"
		if len(body.Username) > 64 {
			body.Username = body.Username[:64]
		}
	}
	if !validIdent(body.Username) {
		writeError(w, r, http.StatusBadRequest, "validation", "username must be lowercase letters/numbers/underscore, start with a letter, 3-64 chars")
		return
	}
	for _, existing := range a.store.Resources("databases") {
		if existing.Fields["name"] == body.Name && canAccessOrg(user, existing.OrganizationID) {
			writeError(w, r, http.StatusConflict, "conflict", "database "+body.Name+" already exists in the panel")
			return
		}
	}
	ownerID, ok := a.resolveOwner(w, r, body.OwnerID)
	if !ok {
		return
	}
	if err := a.quotaCheck(ownerID, "databases"); err != nil {
		writeError(w, r, http.StatusForbidden, "quota_exceeded", err.Error())
		return
	}
	password := body.Password
	status, msg := "active", "MariaDB database and user created"
	if a.prov != nil {
		pw, err := a.prov.CreateDatabaseCharset(r.Context(), body.Name, body.Username, body.Password, charset, collation)
		if err != nil {
			a.job(orgForCreate(user, body.OrganizationID), "database.create", body.Name, "failed", err.Error())
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
		password = pw
	} else {
		msg = "Demo mode: recorded only, no MariaDB database created"
		if password == "" {
			password = randomPassword()
		}
	}
	res := a.store.CreateResource("databases", Resource{
		OrganizationID: orgForCreate(user, body.OrganizationID), OwnerID: ownerID,
		Fields: map[string]any{"name": body.Name, "username": body.Username,
			"engine": "mariadb", "host": "localhost", "status": status,
			"charset": charset, "collation": collation,
			"privileges": []string{"ALL PRIVILEGES"}},
	})
	job := a.job(res.OrganizationID, "database.create", body.Name, "succeeded", msg)
	// Password returned ONCE, never stored.
	writeJSON(w, http.StatusCreated, map[string]any{"data": res, "job": job,
		"credentials": map[string]any{"database": body.Name, "username": body.Username,
			"password": password, "host": "localhost", "port": 3306,
			"charset": charset, "collation": collation,
			"privileges": "ALL PRIVILEGES on " + body.Name + ".*"}})
}

func (a *app) handleDeleteDatabase(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	res, ok := a.store.Resource("databases", r.PathValue("id"))
	if !ok || !a.canAccessOwner(user, res.OrganizationID, res.OwnerID) {
		writeError(w, r, http.StatusNotFound, "not_found", "Database not found")
		return
	}
	name, _ := res.Fields["name"].(string)
	username, _ := res.Fields["username"].(string)
	if a.prov != nil && name != "" {
		if err := a.prov.DeleteDatabase(r.Context(), name, username); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
	}
	a.store.DeleteResource("databases", res.ID)
	a.job(res.OrganizationID, "database.delete", name, "succeeded", "Database and user dropped")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Backups ---

func (a *app) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	var body struct {
		WebsiteID    string `json:"website_id"`
		DatabaseName string `json:"database_name"`
		Target       string `json:"target"`
		Kind         string `json:"kind"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	var web *Website
	if body.WebsiteID != "" {
		var ok bool
		web, ok = a.store.Website(body.WebsiteID)
		if !ok || !a.canAccessWebsite(user, *web) {
			writeError(w, r, http.StatusBadRequest, "validation", "website_id not found")
			return
		}
	} else if body.Target != "" {
		for i, cand := range a.store.Websites() {
			if cand.Domain == body.Target && a.canAccessWebsite(user, cand) {
				web = &a.store.Websites()[i]
				break
			}
		}
	}
	if web == nil {
		writeError(w, r, http.StatusBadRequest, "validation", "choose a website to back up (website_id)")
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "Backups need the real server install (demo mode)")
		return
	}
	path, size, err := a.prov.CreateBackup(r.Context(), web.Domain, strings.ToLower(strings.TrimSpace(body.DatabaseName)))
	if err != nil {
		a.job(web.OrganizationID, "backup.create", web.Domain, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "backup_failed", err.Error())
		return
	}
	res := a.store.CreateResource("backups", Resource{
		OrganizationID: web.OrganizationID, OwnerID: web.OwnerID,
		Fields: map[string]any{"target": web.Domain, "website_id": web.ID, "kind": "full",
			"database_name": body.DatabaseName, "path": path, "filename": filepath.Base(path),
			"size_bytes": size, "size_mb": size / (1024 * 1024), "status": "completed",
			"destination": "local"},
	})
	job := a.job(web.OrganizationID, "backup.create", web.Domain, "succeeded", "Backup created: "+filepath.Base(path))
	writeJSON(w, http.StatusCreated, map[string]any{"data": res, "job": job})
}

func (a *app) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	res, ok := a.store.Resource("backups", r.PathValue("id"))
	if !ok || !a.canAccessOwner(user, res.OrganizationID, res.OwnerID) {
		writeError(w, r, http.StatusNotFound, "not_found", "Backup not found")
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "Restore needs the real server install (demo mode)")
		return
	}
	path, _ := res.Fields["path"].(string)
	domain, _ := res.Fields["target"].(string)
	if path == "" || domain == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "backup record has no file path (demo record?)")
		return
	}
	if err := a.prov.RestoreBackup(r.Context(), path, domain); err != nil {
		a.job(res.OrganizationID, "backup.restore", domain, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "restore_failed", err.Error())
		return
	}
	job := a.job(res.OrganizationID, "backup.restore", domain, "succeeded", "Backup restored")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job": job})
}

func (a *app) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	res, ok := a.store.Resource("backups", r.PathValue("id"))
	if !ok || !a.canAccessOwner(user, res.OrganizationID, res.OwnerID) {
		writeError(w, r, http.StatusNotFound, "not_found", "Backup not found")
		return
	}
	if path, _ := res.Fields["path"].(string); path != "" && a.prov != nil {
		clean := filepath.Clean(path)
		if strings.HasPrefix(clean, filepath.Clean(a.prov.cfg.BackupDir)+string(os.PathSeparator)) {
			_ = os.Remove(clean)
		}
	}
	a.store.DeleteResource("backups", res.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- File manager (sandboxed to website docroot) ---

func (a *app) fileWebsite(w http.ResponseWriter, r *http.Request) (*Website, bool) {
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "File manager needs the real server install (demo mode)")
		return nil, false
	}
	return a.websiteForUser(w, r)
}

func (a *app) handleListFiles(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	cleanRel, entries, err := a.prov.ListFiles(web.Domain, rel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "file_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"path": cleanRel, "entries": entries, "domain": web.Domain}})
}

func (a *app) handleGetFileContent(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	target, err := a.prov.resolveInDocRoot(web.Domain, rel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "file_error", err.Error())
		return
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		writeError(w, r, http.StatusNotFound, "not_found", "File not found")
		return
	}
	if info.Size() > 2*1024*1024 {
		writeError(w, r, http.StatusBadRequest, "too_large", "File is larger than 2 MB — download it instead of editing")
		return
	}
	data, err := os.ReadFile(target)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "file_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"path": rel, "content": string(data)}})
}

func (a *app) handleSaveFileContent(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	var body struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	// decodeJSON caps bodies at 1 MiB, but the editor GET allows
	// files up to 2 MiB — saving such a file always failed. Decode
	// with headroom for JSON escaping and cap the content itself.
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024*1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", "Invalid JSON body: "+err.Error())
		return
	}
	if body.Path == "" || cleanRel(body.Path) == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "path is required")
		return
	}
	if len(body.Content) > 2*1024*1024 {
		writeError(w, r, http.StatusBadRequest, "too_large", "File is larger than 2 MB — upload it instead of editing")
		return
	}
	target, err := a.prov.resolveInDocRoot(web.Domain, body.Path)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "file_error", err.Error())
		return
	}
	if info, statErr := os.Stat(target); statErr == nil && info.IsDir() {
		writeError(w, r, http.StatusBadRequest, "validation", "path is a folder, not a file")
		return
	}
	if err := writeFileAtomic(target, []byte(body.Content), 0o644); err != nil {
		writeError(w, r, http.StatusBadGateway, "file_error", err.Error())
		return
	}
	a.prov.chownWeb(target)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{"path": body.Path}})
}

func (a *app) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	maxUpload := int64(a.panelLimits().FileManagerMaxMB) << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(1<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, r, http.StatusBadRequest, "upload_error",
			"Upload failed or larger than the panel file-manager limit ("+
				strconv.Itoa(a.panelLimits().FileManagerMaxMB)+" MiB): "+err.Error())
		return
	}
	relDir := r.FormValue("path")
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "upload_error", "No file in upload (field name must be 'file')")
		return
	}
	defer file.Close()
	name := filepath.Base(header.Filename)
	if name == "." || name == ".." || name == "/" || name == "" {
		writeError(w, r, http.StatusBadRequest, "upload_error", "Invalid file name")
		return
	}
	target, err := a.prov.resolveInDocRoot(web.Domain, filepath.Join(relDir, name))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "file_error", err.Error())
		return
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		writeError(w, r, http.StatusBadGateway, "file_error", err.Error())
		return
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "file_error", err.Error())
		return
	}
	written, err := io.Copy(out, io.LimitReader(file, maxUpload+1))
	if written > maxUpload {
		out.Close()
		_ = os.Remove(target)
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_large",
			"File is larger than the panel file-manager limit ("+
				strconv.Itoa(a.panelLimits().FileManagerMaxMB)+" MiB)")
		return
	}
	out.Close()
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "file_error", err.Error())
		return
	}
	a.prov.chownWeb(target)
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true,
		"data": map[string]any{"path": filepath.Join(relDir, name), "size": written}})
}

func (a *app) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	target, err := a.prov.resolveInDocRoot(web.Domain, rel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "file_error", err.Error())
		return
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		writeError(w, r, http.StatusNotFound, "not_found", "File not found")
		return
	}
	w.Header().Set("Content-Disposition", "attachment; filename="+strconv.Quote(filepath.Base(target)))
	http.ServeFile(w, r, target)
}

func (a *app) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" || rel == "/" || rel == "." {
		writeError(w, r, http.StatusBadRequest, "validation", "Refusing to delete the website root")
		return
	}
	target, err := a.prov.resolveInDocRoot(web.Domain, rel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "file_error", err.Error())
		return
	}
	if err := os.RemoveAll(target); err != nil {
		writeError(w, r, http.StatusBadGateway, "file_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleMkdir(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	target, err := a.prov.resolveInDocRoot(web.Domain, body.Path)
	if err != nil || body.Path == "" {
		writeError(w, r, http.StatusBadRequest, "file_error", "invalid folder path")
		return
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		writeError(w, r, http.StatusBadGateway, "file_error", err.Error())
		return
	}
	a.prov.chownWeb(target)
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "data": map[string]any{"path": body.Path}})
}

// --- System ---

func (a *app) handleSystemMetrics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": collectMetrics()})
}

func (a *app) handleSystemServices(w http.ResponseWriter, r *http.Request) {
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]any{
			{"name": "nginx", "label": "Nginx", "status": "unknown (demo mode)"},
			{"name": "php-fpm", "label": "PHP-FPM", "status": "unknown (demo mode)"},
			{"name": "mariadb", "label": "MariaDB", "status": "unknown (demo mode)"},
		}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": a.prov.ServiceStatuses(r.Context())})
}

func (a *app) handleRestartService(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "Service restart needs the real server install (demo mode)")
		return
	}
	if err := a.prov.RestartService(r.Context(), name); err != nil {
		a.job(userFrom(r.Context()).OrganizationID, "service.restart", name, "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "service_failed", err.Error())
		return
	}
	job := a.job(userFrom(r.Context()).OrganizationID, "service.restart", name, "succeeded", name+" restarted")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job": job})
}

func (a *app) handleFirewall(w http.ResponseWriter, r *http.Request) {
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"status": "unknown", "raw": "Demo mode: firewall not queried. On the VPS the installer enables the OS firewall (ufw/firewalld) (22/80/443/2087/2083)."}})
		return
	}
	status, raw := a.prov.FirewallStatus(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"status": status, "raw": raw}})
}

func (a *app) handleListCron(w http.ResponseWriter, r *http.Request) {
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": []CronEntry{}})
		return
	}
	entries, err := a.prov.ListCron()
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "cron_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": entries})
}

func (a *app) handleCreateCron(w http.ResponseWriter, r *http.Request) {
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "Cron needs the real server install (demo mode)")
		return
	}
	var body struct {
		Schedule string `json:"schedule"`
		Command  string `json:"command"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	entry, err := a.prov.AddCron(body.Schedule, body.Command)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": entry})
}

func (a *app) handleDeleteCron(w http.ResponseWriter, r *http.Request) {
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode", "Cron needs the real server install (demo mode)")
		return
	}
	if err := a.prov.DeleteCron(r.PathValue("id")); err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
