// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc27 (Salman): rich email/database create flows support,
// change-password for mailboxes (database already had one, now with
// confirm + audit + access-card payload), streaming database
// export (.sql/.sql.gz) and import with a configurable panel limit,
// and upload-limit controls: per-website and per-PHP-version PHP
// limits (upload_max_filesize/post_max_size/memory_limit/
// max_execution_time/max_input_time) plus panel-level DB-import and
// file-manager upload limits with an admin cap for customers.
//
// Honest limits: in demo mode (no provisioner) export returns an
// error instead of a fake dump, import validates and counts but
// does not apply, and PHP limit changes are persisted but no
// php-fpm pool is rewritten. On a real install the pool file and
// nginx vhost are rewritten via ApplySite and php-fpm is restarted
// by the existing provisioner pattern.

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ---------- shared password helpers ----------

func generateStrongPasswordRC27() string {
	const letters = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKMNPQRSTUVWXYZ"
	const digits = "23456789"
	const symbols = "!@#$%^&*-_=+"
	pick := func(set string) byte {
		b := make([]byte, 1)
		_, _ = rand.Read(b)
		return set[int(b[0])%len(set)]
	}
	out := make([]byte, 0, 20)
	for i := 0; i < 14; i++ {
		out = append(out, pick(letters))
	}
	for i := 0; i < 4; i++ {
		out = append(out, pick(digits))
	}
	for i := 0; i < 2; i++ {
		out = append(out, pick(symbols))
	}
	// Fisher-Yates with crypto rand.
	for i := len(out) - 1; i > 0; i-- {
		b := make([]byte, 1)
		_, _ = rand.Read(b)
		j := int(b[0]) % (i + 1)
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

// parsePasswordChange reads {password, confirm_password}; blank
// password generates one. Returns password, generated, error text.
func parsePasswordChange(body map[string]any, minLen int, label string) (string, bool, string) {
	pw := bodyStr(body, "password", "new_password")
	confirm := bodyStr(body, "confirm_password", "password_confirmation", "confirm")
	if pw == "" {
		return generateStrongPasswordRC27(), true, ""
	}
	if len(pw) < minLen {
		return "", false, fmt.Sprintf("%s password must be at least %d characters", label, minLen)
	}
	if confirm != "" && confirm != pw {
		return "", false, "Password and confirmation do not match"
	}
	return pw, false, ""
}

// ---------- mailbox change password ----------

func (a *app) handleMailboxPasswordRC27(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	rec, ok := a.resourceForActor(w, r, "mailboxes", r.PathValue("id"))
	if !ok {
		return
	}
	body := readJSONBody(r)
	password, generated, errText := parsePasswordChange(body, 10, "Mailbox")
	if errText != "" {
		writeError(w, r, http.StatusBadRequest, "validation", errText)
		return
	}
	email := fieldStr(*rec, "email")
	if email == "" {
		email = fieldStr(*rec, "address")
	}
	hash := ""
	if a.prov != nil {
		hash = a.prov.hashMailboxPassword(r.Context(), password)
	} else {
		hash = "{SHA512-CRYPT}" + sha512Crypt(password, randomSalt(16), 5000)
	}
	updated, _ := a.store.UpdateResource("mailboxes", rec.ID,
		map[string]any{"password_hash": hash})
	if err := a.syncMail(r); err != nil {
		writeError(w, r, http.StatusBadGateway, "mail_sync_failed",
			"Password hash saved but Postfix/Dovecot config sync failed: "+err.Error())
		return
	}
	note := "Mailbox password changed. Update the password in mail apps and any device using this mailbox."
	if a.prov == nil {
		note = "Demo mode: password hash recorded only, no Dovecot/Postfix mailbox was changed. " + note
	}
	a.job(rec.OrganizationID, "mailbox.password", email, "succeeded", "Mailbox password changed")
	a.recordAudit(actor, "mailbox.password.change", email, "Mailbox password changed", clientIP(r))
	domain := fieldStr(*rec, "domain")
	if domain == "" {
		if parts := strings.SplitN(email, "@", 2); len(parts) == 2 {
			domain = parts[1]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "data": a.mailboxWithWebmail(*updated),
		"password_once": password, "generated": generated, "email": email,
		"credentials": map[string]any{
			"email": email, "password": password,
			"imap_host": "mail." + domain, "smtp_host": "mail." + domain,
			"webmail_url": a.webmailURLFor(email)},
		"message": note + " Save the password now — it is shown only once.",
	})
}

// ---------- database change password (confirm + audit + card) ----------

func (a *app) handleDatabasePasswordRC27(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	rec, ok := a.databaseForActor(w, r)
	if !ok {
		return
	}
	body := readJSONBody(r)
	password, generated, errText := parsePasswordChange(body, 8, "Database")
	if errText != "" {
		writeError(w, r, http.StatusBadRequest, "validation", errText)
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
			a.job(rec.OrganizationID, "database.password", fieldStr(*rec, "name"), "failed", err.Error())
			writeError(w, r, http.StatusBadGateway, "provision_failed",
				"MariaDB password change failed: "+err.Error())
			return
		}
	} else {
		note = "Demo mode: password generated and shown once, but no MariaDB user was changed. " + note
	}
	a.job(rec.OrganizationID, "database.password", fieldStr(*rec, "name"), "succeeded",
		"Database user password changed")
	a.recordAudit(actor, "database.password.change", fieldStr(*rec, "name"),
		"Database user "+username+" password changed", clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "data": a.databaseWithExtras(*rec),
		"password_once": password, "generated": generated,
		"username": username, "database": fieldStr(*rec, "name"),
		"credentials": map[string]any{
			"database": fieldStr(*rec, "name"), "username": username,
			"password": password, "host": "localhost", "port": 3306},
		"message": note + " Save the password now — it is shown only once.",
	})
}

// ---------- database create charset/collation ----------

var dbCharsetsRC27 = map[string][]string{
	"utf8mb4": {"utf8mb4_unicode_ci", "utf8mb4_general_ci", "utf8mb4_bin"},
	"utf8":    {"utf8_general_ci", "utf8_unicode_ci", "utf8_bin"},
	"latin1":  {"latin1_swedish_ci", "latin1_general_ci", "latin1_bin"},
	"ascii":   {"ascii_general_ci", "ascii_bin"},
}

func validCharsetCollationRC27(charset, collation string) (string, string, error) {
	if charset == "" {
		charset = "utf8mb4"
	}
	allowed, ok := dbCharsetsRC27[charset]
	if !ok {
		return "", "", fmt.Errorf("charset must be one of utf8mb4, utf8, latin1, ascii")
	}
	if collation == "" {
		collation = allowed[0]
	}
	for _, c := range allowed {
		if c == collation {
			return charset, collation, nil
		}
	}
	return "", "", fmt.Errorf("collation %s does not belong to charset %s (allowed: %s)",
		collation, charset, strings.Join(allowed, ", "))
}

// CreateDatabaseCharset is CreateDatabase with an explicit
// charset/collation (allowlisted by the caller).
func (p *Provisioner) CreateDatabaseCharset(ctx context.Context, name, user, password, charset, collation string) (string, error) {
	if !validIdent(name) || !validIdent(user) {
		return "", fmt.Errorf("invalid database name or username")
	}
	if _, _, err := validCharsetCollationRC27(charset, collation); err != nil {
		return "", err
	}
	if password == "" {
		password = generateStrongPasswordRC27()
	}
	if len(password) < 8 {
		return "", fmt.Errorf("database password must be at least 8 characters")
	}
	sql := fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET %s COLLATE %s;\nCREATE USER IF NOT EXISTS %s@'localhost' IDENTIFIED BY %s;\nALTER USER %s@'localhost' IDENTIFIED BY %s;\nGRANT ALL PRIVILEGES ON `%s`.* TO %s@'localhost';\nFLUSH PRIVILEGES;\n",
		name, charset, collation, sqlQuote(user), sqlQuote(password),
		sqlQuote(user), sqlQuote(password), name, sqlQuote(user))
	if _, err := p.run(ctx, sql, p.cfg.MysqlBin, "-uroot"); err != nil {
		return "", fmt.Errorf("MariaDB create failed (is mariadb running?): %w", err)
	}
	return password, nil
}

// ---------- panel upload limits ----------

type panelLimitsRC27 struct {
	DBImportMaxMB    int
	FileManagerMaxMB int
	PHPUploadCapMB   int // max a non-admin may set per website
	DefaultPHP       PHPSettings
	NginxBodySizeMB  int // what the installer writes for the panel vhost
}

func defaultPanelLimitsRC27() panelLimitsRC27 {
	return panelLimitsRC27{
		DBImportMaxMB: 256, FileManagerMaxMB: 256, PHPUploadCapMB: 512,
		DefaultPHP:      PHPSettings{MemoryMB: 256, UploadMB: 64, PostMB: 64, MaxExecSec: 120, MaxInputSec: 120},
		NginxBodySizeMB: 2048,
	}
}

func (a *app) panelLimits() panelLimitsRC27 {
	lim := defaultPanelLimitsRC27()
	for _, rec := range a.store.Resources("panel_settings") {
		if fieldStr(rec, "key") != "upload_limits" {
			continue
		}
		if v := fieldInt(rec, "db_import_max_mb"); v > 0 {
			lim.DBImportMaxMB = int(v)
		}
		if v := fieldInt(rec, "file_manager_max_mb"); v > 0 {
			lim.FileManagerMaxMB = int(v)
		}
		if v := fieldInt(rec, "php_upload_cap_mb"); v > 0 {
			lim.PHPUploadCapMB = int(v)
		}
		if v := fieldInt(rec, "default_memory_mb"); v > 0 {
			lim.DefaultPHP.MemoryMB = int(v)
		}
		if v := fieldInt(rec, "default_upload_mb"); v > 0 {
			lim.DefaultPHP.UploadMB = int(v)
		}
		if v := fieldInt(rec, "default_post_mb"); v > 0 {
			lim.DefaultPHP.PostMB = int(v)
		}
		if v := fieldInt(rec, "default_max_execution_seconds"); v > 0 {
			lim.DefaultPHP.MaxExecSec = int(v)
		}
		if v := fieldInt(rec, "default_max_input_seconds"); v > 0 {
			lim.DefaultPHP.MaxInputSec = int(v)
		}
	}
	return lim
}

func (a *app) savePanelLimits(lim panelLimitsRC27) {
	fields := map[string]any{
		"key":              "upload_limits",
		"db_import_max_mb": lim.DBImportMaxMB, "file_manager_max_mb": lim.FileManagerMaxMB,
		"php_upload_cap_mb": lim.PHPUploadCapMB,
		"default_memory_mb": lim.DefaultPHP.MemoryMB, "default_upload_mb": lim.DefaultPHP.UploadMB,
		"default_post_mb":               lim.DefaultPHP.PostMB,
		"default_max_execution_seconds": lim.DefaultPHP.MaxExecSec,
		"default_max_input_seconds":     lim.DefaultPHP.MaxInputSec,
	}
	for _, rec := range a.store.Resources("panel_settings") {
		if fieldStr(rec, "key") == "upload_limits" {
			a.store.UpdateResource("panel_settings", rec.ID, fields)
			return
		}
	}
	a.store.CreateResource("panel_settings", Resource{Fields: fields})
}

func phpSettingsJSON(s PHPSettings) map[string]any {
	s = s.normalized()
	return map[string]any{
		"memory_mb": s.MemoryMB, "upload_mb": s.UploadMB, "post_mb": s.PostMB,
		"upload_max_filesize_mb": s.UploadMB, "post_max_size_mb": s.PostMB,
		"memory_limit_mb":       s.MemoryMB,
		"max_execution_seconds": s.MaxExecSec, "max_input_seconds": s.MaxInputSec,
	}
}

func (a *app) phpVersionLimits(version string) (PHPSettings, bool) {
	for _, rec := range a.store.Resources("php_version_limits") {
		if fieldStr(rec, "version") == version {
			return PHPSettings{
				MemoryMB: int(fieldInt(rec, "memory_mb")), UploadMB: int(fieldInt(rec, "upload_mb")),
				PostMB: int(fieldInt(rec, "post_mb")), MaxExecSec: int(fieldInt(rec, "max_execution_seconds")),
				MaxInputSec: int(fieldInt(rec, "max_input_seconds")),
			}, true
		}
	}
	return PHPSettings{}, false
}

func (a *app) savePHPVersionLimits(version string, s PHPSettings) {
	fields := map[string]any{"version": version, "memory_mb": s.MemoryMB,
		"upload_mb": s.UploadMB, "post_mb": s.PostMB,
		"max_execution_seconds": s.MaxExecSec, "max_input_seconds": s.MaxInputSec}
	for _, rec := range a.store.Resources("php_version_limits") {
		if fieldStr(rec, "version") == version {
			a.store.UpdateResource("php_version_limits", rec.ID, fields)
			return
		}
	}
	a.store.CreateResource("php_version_limits", Resource{Fields: fields})
}

// effectivePHPSettings: global default <- per-version <- per-website
// (non-zero fields win), then normalized (post >= upload).
func (a *app) effectivePHPSettings(site Website) PHPSettings {
	s := a.panelLimits().DefaultPHP
	if v, ok := a.phpVersionLimits(site.PHPVersion); ok {
		if v.MemoryMB > 0 {
			s.MemoryMB = v.MemoryMB
		}
		if v.UploadMB > 0 {
			s.UploadMB = v.UploadMB
		}
		if v.PostMB > 0 {
			s.PostMB = v.PostMB
		}
		if v.MaxExecSec > 0 {
			s.MaxExecSec = v.MaxExecSec
		}
		if v.MaxInputSec > 0 {
			s.MaxInputSec = v.MaxInputSec
		}
	}
	if site.PHPMemoryMB > 0 {
		s.MemoryMB = site.PHPMemoryMB
	}
	if site.PHPUploadMB > 0 {
		s.UploadMB = site.PHPUploadMB
	}
	if site.PHPPostMB > 0 {
		s.PostMB = site.PHPPostMB
	}
	if site.PHPMaxExecSec > 0 {
		s.MaxExecSec = site.PHPMaxExecSec
	}
	if site.PHPMaxInputSec > 0 {
		s.MaxInputSec = site.PHPMaxInputSec
	}
	return s.normalized()
}

// validatePHPSettingsRC27 enforces ranges and (for non-admins) the
// admin cap. Returns warnings (non-fatal) separately.
func validatePHPSettingsRC27(s PHPSettings, capMB int, isAdmin bool) ([]string, error) {
	if err := validPHPSettings(s); err != nil {
		return nil, err
	}
	if !isAdmin && capMB > 0 {
		if s.UploadMB > capMB {
			return nil, fmt.Errorf("upload_max_filesize %d MB exceeds the admin cap of %d MB for your account — ask your host to raise it", s.UploadMB, capMB)
		}
		if s.PostMB > capMB {
			return nil, fmt.Errorf("post_max_size %d MB exceeds the admin cap of %d MB for your account — ask your host to raise it", s.PostMB, capMB)
		}
	}
	var warnings []string
	if s.MemoryMB < s.PostMB {
		warnings = append(warnings, fmt.Sprintf(
			"memory_limit (%d MB) is smaller than post_max_size (%d MB): large uploads may run out of memory. Consider memory_limit >= post_max_size.",
			s.MemoryMB, s.PostMB))
	}
	return warnings, nil
}

func bodyIntRC27(body map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		switch v := body[k].(type) {
		case float64:
			return int(v), true
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.ToUpper(v), "M"))); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

// parsePHPSettingsBody merges body fields over base; returns the
// settings and whether post was auto-raised to match upload.
func parsePHPSettingsBody(body map[string]any, base PHPSettings) (PHPSettings, bool) {
	s := base
	if v, ok := bodyIntRC27(body, "memory_mb", "memory_limit_mb", "memory_limit"); ok {
		s.MemoryMB = v
	}
	if v, ok := bodyIntRC27(body, "upload_mb", "upload_max_filesize_mb", "upload_max_filesize"); ok {
		s.UploadMB = v
	}
	postGiven := false
	if v, ok := bodyIntRC27(body, "post_mb", "post_max_size_mb", "post_max_size"); ok {
		s.PostMB = v
		postGiven = true
	}
	if v, ok := bodyIntRC27(body, "max_execution_seconds", "max_execution_time"); ok {
		s.MaxExecSec = v
	}
	if v, ok := bodyIntRC27(body, "max_input_seconds", "max_input_time"); ok {
		s.MaxInputSec = v
	}
	autoAdjusted := false
	if s.PostMB < s.UploadMB {
		// post_max_size must be >= upload_max_filesize or uploads
		// silently fail; raise it and tell the user.
		_ = postGiven
		s.PostMB = s.UploadMB
		autoAdjusted = true
	}
	return s, autoAdjusted
}

func (a *app) handleUploadLimitsRC27(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	lim := a.panelLimits()
	versions := map[string]any{}
	for _, rec := range a.store.Resources("php_version_limits") {
		if v, ok := a.phpVersionLimits(fieldStr(rec, "version")); ok {
			versions[fieldStr(rec, "version")] = phpSettingsJSON(v)
		}
	}
	sites := []map[string]any{}
	for _, site := range a.store.Websites() {
		if !a.canAccessWebsite(actor, site) {
			continue
		}
		sites = append(sites, map[string]any{
			"website_id": site.ID, "domain": site.Domain, "php_version": site.PHPVersion,
			"effective": phpSettingsJSON(a.effectivePHPSettings(site))})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"db_import_max_mb": lim.DBImportMaxMB, "file_manager_max_mb": lim.FileManagerMaxMB,
		"php_upload_cap_mb": lim.PHPUploadCapMB, "nginx_client_max_body_size_mb": lim.NginxBodySizeMB,
		"default_php": phpSettingsJSON(lim.DefaultPHP), "php_version_limits": versions,
		"websites": sites, "is_admin": actor.Role == RoleSuperAdmin,
		"ranges": map[string]any{"upload_mb": "1-2048", "post_mb": "1-2048 (>= upload)",
			"memory_mb": "32-8192", "max_execution_seconds": "30-3600", "max_input_seconds": "30-3600"},
		"note": "Panel nginx client_max_body_size is set generously by the installer (2048m); if you lower the panel import limit below that, the panel limit still applies. Raising the import limit above the nginx value needs an nginx reload after editing the panel vhost.",
	}})
}

func (a *app) handleAdminUploadLimitsRC27(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	if actor.Role != RoleSuperAdmin {
		writeError(w, r, http.StatusForbidden, "forbidden", "Only the server admin can change panel upload limits")
		return
	}
	body := readJSONBody(r)
	lim := a.panelLimits()
	if v, ok := bodyIntRC27(body, "db_import_max_mb"); ok {
		if v < 1 || v > 2048 {
			writeError(w, r, http.StatusBadRequest, "validation", "db_import_max_mb must be 1-2048")
			return
		}
		lim.DBImportMaxMB = v
	}
	if v, ok := bodyIntRC27(body, "file_manager_max_mb"); ok {
		if v < 1 || v > 2048 {
			writeError(w, r, http.StatusBadRequest, "validation", "file_manager_max_mb must be 1-2048")
			return
		}
		lim.FileManagerMaxMB = v
	}
	if v, ok := bodyIntRC27(body, "php_upload_cap_mb"); ok {
		if v < 1 || v > 2048 {
			writeError(w, r, http.StatusBadRequest, "validation", "php_upload_cap_mb must be 1-2048")
			return
		}
		lim.PHPUploadCapMB = v
	}
	if _, has := body["default_php"]; has {
		if sub, ok := body["default_php"].(map[string]any); ok {
			s, _ := parsePHPSettingsBody(sub, lim.DefaultPHP)
			if _, err := validatePHPSettingsRC27(s, 0, true); err != nil {
				writeError(w, r, http.StatusBadRequest, "validation", err.Error())
				return
			}
			lim.DefaultPHP = s.normalized()
		}
	} else {
		s, _ := parsePHPSettingsBody(body, lim.DefaultPHP)
		// Only apply default-PHP fields the caller actually sent.
		sent := false
		for _, k := range []string{"default_memory_mb", "default_upload_mb", "default_post_mb"} {
			if _, ok := body[k]; ok {
				sent = true
			}
		}
		if sent {
			if v, ok := bodyIntRC27(body, "default_memory_mb"); ok {
				s.MemoryMB = v
			}
			if v, ok := bodyIntRC27(body, "default_upload_mb"); ok {
				s.UploadMB = v
			}
			if v, ok := bodyIntRC27(body, "default_post_mb"); ok {
				s.PostMB = v
			}
			if s.PostMB < s.UploadMB {
				s.PostMB = s.UploadMB
			}
			if _, err := validatePHPSettingsRC27(s, 0, true); err != nil {
				writeError(w, r, http.StatusBadRequest, "validation", err.Error())
				return
			}
			lim.DefaultPHP = s.normalized()
		}
	}
	a.savePanelLimits(lim)
	a.recordAudit(actor, "panel.upload_limits.update", "panel",
		fmt.Sprintf("import=%dMB filemanager=%dMB php_cap=%dMB", lim.DBImportMaxMB, lim.FileManagerMaxMB, lim.PHPUploadCapMB), clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"db_import_max_mb": lim.DBImportMaxMB, "file_manager_max_mb": lim.FileManagerMaxMB,
		"php_upload_cap_mb": lim.PHPUploadCapMB, "default_php": phpSettingsJSON(lim.DefaultPHP)},
		"message": "Panel upload limits saved. They apply immediately to database import and file-manager uploads."})
}

func (a *app) handlePHPVersionLimitsRC27(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	version := r.PathValue("v")
	if !validPHPManagerVersion(version) {
		writeError(w, r, http.StatusBadRequest, "validation", "Unknown PHP version "+version)
		return
	}
	if r.Method == http.MethodGet {
		s, ok := a.phpVersionLimits(version)
		if !ok {
			s = a.panelLimits().DefaultPHP
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
			"version": version, "limits": phpSettingsJSON(s), "custom": ok}})
		return
	}
	body := readJSONBody(r)
	base := a.panelLimits().DefaultPHP
	if cur, ok := a.phpVersionLimits(version); ok {
		base = cur.normalized()
	}
	s, autoAdjusted := parsePHPSettingsBody(body, base)
	warnings, err := validatePHPSettingsRC27(s, 0, true)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	s = s.normalized()
	a.savePHPVersionLimits(version, s)
	// Re-apply pools for websites on this version (their own
	// per-website values still win via effectivePHPSettings).
	applied, failed := 0, []string{}
	if a.prov != nil {
		for _, site := range a.store.Websites() {
			if site.PHPVersion != version || site.Kind == "redirect" {
				continue
			}
			if err := a.prov.ApplySite(r.Context(), site.Domain, a.siteOpts(site, site.Status == "suspended")); err != nil {
				failed = append(failed, site.Domain+": "+err.Error())
			} else {
				applied++
			}
		}
	}
	a.recordAudit(actor, "php.version_limits.update", "php "+version,
		fmt.Sprintf("upload=%dMB post=%dMB memory=%dMB", s.UploadMB, s.PostMB, s.MemoryMB), clientIP(r))
	note := fmt.Sprintf("PHP %s default limits saved.", version)
	if a.prov == nil {
		note += " Demo mode: persisted only, no php-fpm pool was rewritten."
	} else {
		note += fmt.Sprintf(" Re-applied to %d website pool(s) on PHP %s and php-fpm restarted.", applied, version)
	}
	if autoAdjusted {
		note += " post_max_size was raised to match upload_max_filesize."
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"version": version, "limits": phpSettingsJSON(s), "applied_websites": applied,
		"failed": failed, "warnings": warnings, "post_auto_adjusted": autoAdjusted},
		"message": note})
}

// handlePHPSettingsRC27 replaces handlePHPSettings: full limit set,
// admin cap for non-admins, post auto-adjust note, memory warning.
func (a *app) handlePHPSettingsRC27(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	site, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	body := readJSONBody(r)
	base := a.effectivePHPSettings(*site)
	s, autoAdjusted := parsePHPSettingsBody(body, base)
	// Back-compat: old clients send all three fields; zeros mean
	// "keep" via base merge only when absent. Explicit 0 is invalid.
	lim := a.panelLimits()
	warnings, err := validatePHPSettingsRC27(s, lim.PHPUploadCapMB, actor.Role == RoleSuperAdmin)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	s = s.normalized()
	phpInfo := site.PHPInfo
	if v, ok := body["phpinfo"].(bool); ok {
		phpInfo = v
	}
	if a.prov != nil {
		opts := a.siteOpts(*site, site.Status == "suspended")
		opts.PHP = s
		if err := a.prov.ApplySite(r.Context(), site.Domain, opts); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
		if err := a.prov.SetPHPInfo(site.Domain, phpInfo); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
	}
	updated, _ := a.store.UpdateWebsite(site.ID, map[string]any{
		"php_memory_mb": s.MemoryMB, "php_upload_mb": s.UploadMB, "php_post_mb": s.PostMB,
		"php_max_execution_seconds": s.MaxExecSec, "php_max_input_seconds": s.MaxInputSec,
		"phpinfo": phpInfo})
	msg := "PHP upload limits saved"
	if a.prov != nil {
		msg += " and PHP-FPM pool reloaded (php_admin_value + nginx client_max_body_size updated)"
	} else {
		msg += " (demo mode: persisted only, no php-fpm pool rewritten)"
	}
	if autoAdjusted {
		msg += ". post_max_size was raised to match upload_max_filesize (post must be >= upload)"
	}
	if phpInfo {
		msg += ". phpinfo is ON at http://" + site.Domain + "/lira-phpinfo.php — turn it off after checking!"
	}
	a.recordAudit(actor, "website.php_limits.update", site.Domain,
		fmt.Sprintf("upload=%dMB post=%dMB memory=%dMB exec=%ds", s.UploadMB, s.PostMB, s.MemoryMB, s.MaxExecSec), clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": updated,
		"effective": phpSettingsJSON(s), "warnings": warnings,
		"post_auto_adjusted": autoAdjusted, "php_upload_cap_mb": lim.PHPUploadCapMB,
		"message": msg})
}

// ---------- streaming database export ----------

func (a *app) handleDatabaseExportRC27(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	rec, ok := a.databaseForActor(w, r)
	if !ok {
		return
	}
	name := fieldStr(*rec, "name")
	if !validIdent(name) {
		writeError(w, r, http.StatusBadRequest, "validation", "Invalid database name on record")
		return
	}
	format := strings.ToLower(r.URL.Query().Get("format"))
	gz := format == "gz" || format == "gzip" || strings.HasSuffix(strings.ToLower(r.URL.Query().Get("filename")), ".gz")
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode",
			"Database export needs the real server install — demo mode has no MariaDB to dump, so no file was created.")
		return
	}
	bin := a.prov.cfg.MysqldumpBin
	if _, err := exec.LookPath(bin); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "mysqldump_unavailable",
			"mysqldump is not available on this server ("+bin+" not found). Install MariaDB client tools, then retry.")
		return
	}
	cmd := exec.CommandContext(r.Context(), bin,
		"--single-transaction", "--routines", "--events", name)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "export_failed", err.Error())
		return
	}
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, max: 4096}
	if err := cmd.Start(); err != nil {
		writeError(w, r, http.StatusBadGateway, "export_failed", "mysqldump failed to start: "+err.Error())
		return
	}
	ext := ".sql"
	if gz {
		ext = ".sql.gz"
		w.Header().Set("Content-Type", "application/gzip")
	} else {
		w.Header().Set("Content-Type", "application/sql")
	}
	w.Header().Set("Content-Disposition",
		"attachment; filename=\""+name+"-export"+ext+"\"")
	w.WriteHeader(http.StatusOK)
	var out io.Writer = w
	var gzw *gzip.Writer
	if gz {
		gzw = gzip.NewWriter(w)
		out = gzw
	}
	_, copyErr := io.Copy(out, stdout)
	if gzw != nil {
		_ = gzw.Close()
	}
	waitErr := cmd.Wait()
	if copyErr != nil || waitErr != nil {
		// Headers/file already streamed; record the failure honestly.
		a.job(rec.OrganizationID, "database.export", name, "failed",
			"mysqldump stream failed: "+strings.TrimSpace(stderr.String()))
		return
	}
	a.job(rec.OrganizationID, "database.export", name, "succeeded",
		"Database exported ("+strings.TrimPrefix(ext, ".")+")")
	a.recordAudit(actor, "database.export", name, "Exported as "+ext, clientIP(r))
}

type limitedWriter struct {
	w   io.Writer
	max int
	n   int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n < l.max {
		keep := p
		if l.n+len(keep) > l.max {
			keep = keep[:l.max-l.n]
		}
		_, _ = l.w.Write(keep)
		l.n += len(keep)
	}
	return len(p), nil
}

// ---------- streaming database import ----------

type importCountsRC27 struct {
	Bytes      int64 `json:"bytes"`
	Statements int   `json:"statements"`
	Tables     int   `json:"tables"`
	Inserts    int   `json:"inserts"`
}

var (
	createTableReRC27 = regexp.MustCompile(`(?i)^\s*CREATE\s+TABLE\b`)
	insertReRC27      = regexp.MustCompile(`(?i)^\s*(INSERT|REPLACE)\s+INTO\b`)
	useReRC27         = regexp.MustCompile("(?i)^\\s*USE\\s+`?([a-z0-9_]+)`?\\s*;")
)

// --- import SQL validation (shared by rc6 + rc27 import) ---
//
// The import runs as MariaDB root, so the validator is the only
// thing keeping a tenant inside their own database. The previous
// line regexes were bypassable: MySQL treats /*...*/ as whitespace
// (CREATE/**/USER, DROP/**/DATABASE), USE only had to not be at
// line start (";USE other;"), and qualified names
// (INSERT INTO other_db.t ...) were never checked at all.
// normalizeSQLForValidation therefore strips string literals and
// ordinary comments (so INSERT text mentioning GRANT is fine),
// expands executable /*!...*/ comments to the code MySQL will
// actually run, and the checks below run on that normalized form.

var dangerousSQLReRC27 = regexp.MustCompile(`(?i)\b((CREATE|ALTER|DROP)\s+USER|GRANT\s|REVOKE\s|(CREATE|ALTER|DROP)\s+(DATABASE|SCHEMA)|LOAD_FILE\s*\(|INTO\s+(OUTFILE|DUMPFILE)|LOAD\s+DATA\s+INFILE|(INSTALL|UNINSTALL)\s+PLUGIN|SONAME\b|SET\s+PASSWORD|FLUSH\s+PRIVILEGES)\b`)

var useSQLReRC27 = regexp.MustCompile("(?i)\\bUSE\\s+`?([a-z0-9_$]+)`?")

// Qualified db.table in a table-name position (FROM/JOIN/INTO/
// TABLE/UPDATE/ON/CALL/...). Bare t.col column references in
// views are deliberately not matched.
var qualifiedTableReRC27 = regexp.MustCompile("(?i)\\b(?:FROM|JOIN|INTO|UPDATE|TABLE|REFERENCES|ON|CALL|TRUNCATE(?:\\s+TABLE)?|INSERT(?:\\s+IGNORE)?|REPLACE(?:\\s+IGNORE)?|DELETE|LOCK\\s+TABLES|RENAME\\s+TABLE|ALTER\\s+TABLE|CREATE\\s+(?:TABLE|VIEW|INDEX|TRIGGER|PROCEDURE|FUNCTION|EVENT)(?:\\s+IF\\s+NOT\\s+EXISTS)?|DROP\\s+(?:TABLE|VIEW|INDEX|TRIGGER|PROCEDURE|FUNCTION|EVENT)(?:\\s+IF\\s+EXISTS)?)\\s+(?:`([a-z0-9_$]+)`|([a-z_][a-z0-9_$]*))\\s*\\.")

func normalizeSQLForValidation(sql string) string {
	var b strings.Builder
	b.Grow(len(sql))
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			end := strings.Index(sql[i+2:], "*/")
			var inner string
			if end < 0 {
				inner = sql[i+2:]
				i = len(sql)
			} else {
				inner = sql[i+2 : i+2+end]
				i += 2 + end + 2
			}
			if strings.HasPrefix(inner, "!") {
				// Executable comment: /*!50000 code */ runs code.
				code := strings.TrimLeft(inner[1:], "0123456789")
				b.WriteByte(' ')
				b.WriteString(normalizeSQLForValidation(code))
				b.WriteByte(' ')
			} else {
				b.WriteByte(' ')
			}
		case c == '-' && i+2 < len(sql) && sql[i+1] == '-' &&
			(sql[i+2] == ' ' || sql[i+2] == '\t' || sql[i+2] == '\r' || sql[i+2] == '\n'):
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
		case c == '#':
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
		case c == '\'' || c == '"':
			quote := c
			i++
			for i < len(sql) {
				if sql[i] == '\\' {
					i += 2
					continue
				}
				if sql[i] == quote {
					if i+1 < len(sql) && sql[i+1] == quote {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			b.WriteString("''")
		case c == '`':
			start := i
			i++
			for i < len(sql) {
				if sql[i] == '`' {
					if i+1 < len(sql) && sql[i+1] == '`' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			b.WriteString(sql[start:i])
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

func validateNormalizedSQL(normalized, dbName string) error {
	if dangerousSQLReRC27.MatchString(normalized) {
		return fmt.Errorf("import rejected: the SQL contains user/grant/database-level or file-access statements (CREATE USER, GRANT, DROP DATABASE, LOAD_FILE, INTO OUTFILE, …). Export a plain table dump and retry")
	}
	for _, m := range useSQLReRC27.FindAllStringSubmatch(normalized, -1) {
		if !strings.EqualFold(m[1], dbName) {
			return fmt.Errorf("import rejected: SQL switches to database %s, but the target is %s", m[1], dbName)
		}
	}
	for _, m := range qualifiedTableReRC27.FindAllStringSubmatch(normalized, -1) {
		qualifier := m[1]
		if qualifier == "" {
			qualifier = m[2]
		}
		if qualifier != "" && !strings.EqualFold(qualifier, dbName) {
			return fmt.Errorf("import rejected: SQL references database %s, but the target is %s — remove database-qualified names for other databases and retry", qualifier, dbName)
		}
	}
	return nil
}

func validateImportSQLText(sql, dbName string) error {
	for _, line := range strings.Split(sql, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, `\!`) ||
			strings.HasPrefix(strings.ToUpper(trimmed), "SOURCE ") {
			return fmt.Errorf("import rejected: mysql client shell/source commands are not allowed")
		}
	}
	return validateNormalizedSQL(normalizeSQLForValidation(sql), dbName)
}

// scanImportSQLRC27 validates + counts a SQL stream line by line
// (never loads the dump into memory), copying it to dst if given.
func scanImportSQLRC27(src io.Reader, dst io.Writer, dbName string) (importCountsRC27, error) {
	var counts importCountsRC27
	prevNormalized := ""
	br := bufio.NewReaderSize(src, 64<<10)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			counts.Bytes += int64(len(line))
			if dst != nil {
				if _, werr := io.WriteString(dst, line); werr != nil {
					return counts, werr
				}
			}
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, `\!`) || strings.HasPrefix(strings.ToUpper(trimmed), "SOURCE ") {
				return counts, fmt.Errorf("import rejected: mysql client shell/source commands are not allowed")
			}
			// Validate this line plus the previous one joined, so a
			// statement split across lines (USE\n other_db;) is
			// still caught; comment-as-whitespace and qualified
			// cross-database names are handled by the normalizer.
			normalized := normalizeSQLForValidation(line)
			if err := validateNormalizedSQL(prevNormalized+"\n"+normalized, dbName); err != nil {
				return counts, err
			}
			prevNormalized = normalized
			if createTableReRC27.MatchString(line) {
				counts.Tables++
			}
			if insertReRC27.MatchString(line) {
				counts.Inserts++
			}
			if strings.HasSuffix(trimmed, ";") && !strings.HasPrefix(trimmed, "--") {
				counts.Statements++
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return counts, err
		}
	}
	return counts, nil
}

func validImportFilenameRC27(name string) bool {
	lower := strings.ToLower(filepath.Base(name))
	return strings.HasSuffix(lower, ".sql") || strings.HasSuffix(lower, ".sql.gz") ||
		strings.HasSuffix(lower, ".gz")
}

func (a *app) handleDatabaseImportRC27(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	rec, ok := a.databaseForActor(w, r)
	if !ok {
		return
	}
	name := fieldStr(*rec, "name")
	if !validIdent(name) {
		writeError(w, r, http.StatusBadRequest, "validation", "Invalid database name on record")
		return
	}
	lim := a.panelLimits()
	maxBytes := int64(lim.DBImportMaxMB) << 20

	// Obtain the upload as a stream + filename.
	var src io.Reader
	filename := r.URL.Query().Get("filename")
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		mr, err := r.MultipartReader()
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "validation", "Malformed multipart upload: "+err.Error())
			return
		}
		var part *multipart.Part
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				writeError(w, r, http.StatusBadRequest, "validation", "Malformed multipart upload: "+err.Error())
				return
			}
			if p.FileName() != "" && (p.FormName() == "file" || p.FormName() == "dump" || p.FormName() == "sql") {
				part = p
				filename = p.FileName()
				break
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(p, 1<<20))
			_ = p.Close()
		}
		if part == nil {
			writeError(w, r, http.StatusBadRequest, "validation", "No file uploaded (form field \"file\")")
			return
		}
		defer part.Close()
		src = part
	} else {
		src = r.Body
		if filename == "" {
			filename = "import.sql"
		}
	}
	if !validImportFilenameRC27(filename) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"Only .sql and .sql.gz files can be imported (got "+filepath.Base(filename)+")")
		return
	}

	// Stream to a private temp file with a hard size cap; the
	// client filename is never used as a path (traversal-safe).
	tmpDir, err := os.MkdirTemp("", "lirapanel-import-*")
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "import_failed", err.Error())
		return
	}
	defer os.RemoveAll(tmpDir)
	uploadPath := filepath.Join(tmpDir, "upload.bin")
	uf, err := os.OpenFile(uploadPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "import_failed", err.Error())
		return
	}
	written, err := io.Copy(uf, io.LimitReader(src, maxBytes+1))
	_ = uf.Close()
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", "Upload failed: "+err.Error())
		return
	}
	if written > maxBytes {
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("Import is larger than the panel limit of %d MiB. An admin can raise it under PHP Manager → Upload limits, or import large dumps via SSH/mysql directly.", lim.DBImportMaxMB))
		return
	}
	if written == 0 {
		writeError(w, r, http.StatusBadRequest, "validation", "Import file is empty")
		return
	}

	// Detect gzip by magic bytes; a .gz name without gzip magic is
	// rejected, gzip content with a .sql name is accepted.
	raw, err := os.Open(uploadPath)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "import_failed", err.Error())
		return
	}
	head := make([]byte, 2)
	_, _ = io.ReadFull(raw, head)
	_, _ = raw.Seek(0, io.SeekStart)
	isGzip := len(head) == 2 && head[0] == 0x1f && head[1] == 0x8b
	lowerName := strings.ToLower(filename)
	if strings.HasSuffix(lowerName, ".gz") && !isGzip {
		_ = raw.Close()
		writeError(w, r, http.StatusBadRequest, "validation",
			"File is named .gz but is not gzip data (bad magic bytes) — re-export or rename it to .sql")
		return
	}
	var sqlSrc io.Reader = raw
	if isGzip {
		gz, err := gzip.NewReader(raw)
		if err != nil {
			_ = raw.Close()
			writeError(w, r, http.StatusBadRequest, "validation", "Invalid gzip file: "+err.Error())
			return
		}
		defer gz.Close()
		sqlSrc = gz
	}

	// Validate + count while writing the plain SQL to a temp file,
	// capping the decompressed size at the same panel limit.
	sqlPath := filepath.Join(tmpDir, "import.sql")
	sf, err := os.OpenFile(sqlPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_ = raw.Close()
		writeError(w, r, http.StatusInternalServerError, "import_failed", err.Error())
		return
	}
	counts, scanErr := scanImportSQLRC27(io.LimitReader(sqlSrc, maxBytes+1), sf, name)
	_ = sf.Close()
	_ = raw.Close()
	if scanErr != nil {
		writeError(w, r, http.StatusBadRequest, "validation", scanErr.Error())
		return
	}
	if counts.Bytes > maxBytes {
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("Decompressed import is larger than the panel limit of %d MiB.", lim.DBImportMaxMB))
		return
	}
	if counts.Bytes == 0 || counts.Statements == 0 {
		writeError(w, r, http.StatusBadRequest, "validation",
			"Import file contains no SQL statements")
		return
	}

	note := fmt.Sprintf("Imported %s into %s: %d statement(s), %d table(s), %d insert(s), %d bytes.",
		filepath.Base(filename), name, counts.Statements, counts.Tables, counts.Inserts, counts.Bytes)
	if a.prov != nil {
		if _, err := exec.LookPath(a.prov.cfg.MysqlBin); err != nil {
			writeError(w, r, http.StatusServiceUnavailable, "mysql_unavailable",
				"mysql client is not available on this server ("+a.prov.cfg.MysqlBin+" not found). Nothing was imported.")
			return
		}
		f, err := os.Open(sqlPath)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "import_failed", err.Error())
			return
		}
		cmd := exec.CommandContext(r.Context(), a.prov.cfg.MysqlBin, "-uroot", name)
		cmd.Stdin = f
		out, runErr := cmd.CombinedOutput()
		_ = f.Close()
		if runErr != nil {
			detail := strings.TrimSpace(string(out))
			if len(detail) > 500 {
				detail = detail[:500]
			}
			a.job(rec.OrganizationID, "database.import", name, "failed", detail)
			a.recordAudit(actor, "database.import", name, "Import failed", clientIP(r))
			writeError(w, r, http.StatusBadGateway, "import_failed",
				"MariaDB import into "+name+" failed: "+detail)
			return
		}
	} else {
		note = fmt.Sprintf("Demo mode: SQL validated (%d statement(s), %d table(s), %d insert(s), %d bytes) but not applied — no MariaDB in demo mode.",
			counts.Statements, counts.Tables, counts.Inserts, counts.Bytes)
	}
	a.job(rec.OrganizationID, "database.import", name, "succeeded", note)
	a.recordAudit(actor, "database.import", name,
		fmt.Sprintf("Imported %d statements from %s", counts.Statements, filepath.Base(filename)), clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "data": a.databaseWithExtras(*rec), "bytes": counts.Bytes,
		"counts": counts, "limit_mb": lim.DBImportMaxMB, "message": note})
}
