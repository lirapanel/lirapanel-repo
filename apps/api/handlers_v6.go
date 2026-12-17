// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.6.0 endpoints (part A): Node/Python apps, git deployments, per-site
// cache toggles and backups v2 (schedules, S3 destinations, upload,
// encryption). Records live in the generic Resource store:
//
//	apps, deployments, cache_settings, backup_schedules,
//	backup_destinations (+ existing backups)
//
// RBAC follows handlers_v4: userFrom + canAccessOwner /
// resourceForActor / visibleResources-style filtering. Demo mode
// (a.prov == nil) still allows records, honestly marked as provisioning
// skipped; actions that need the real server return 503 demo_mode.
//
// Route registration (add to routes() in main.go, or call
// a.registerV6Routes(mux, auth, adminReseller)):
//
//	mux.HandleFunc("GET /api/v1/apps", auth(a.handleListApps))
//	mux.HandleFunc("POST /api/v1/apps", auth(a.handleCreateApp))
//	mux.HandleFunc("GET /api/v1/apps/{id}", auth(a.handleGetApp))
//	mux.HandleFunc("PATCH /api/v1/apps/{id}", auth(a.handlePatchApp))
//	mux.HandleFunc("DELETE /api/v1/apps/{id}", auth(a.handleDeleteApp))
//	mux.HandleFunc("POST /api/v1/apps/{id}/restart", auth(a.handleRestartApp))
//	mux.HandleFunc("GET /api/v1/apps/{id}/logs", auth(a.handleAppLogs))
//	mux.HandleFunc("POST /api/v1/apps/{id}/rollback", auth(a.handleAppRollback))
//	mux.HandleFunc("GET /api/v1/deployments", auth(a.handleListDeployments))
//	mux.HandleFunc("POST /api/v1/deployments", auth(a.handleCreateDeployment))
//	mux.HandleFunc("GET /api/v1/deployments/{id}", auth(a.handleGetDeployment))
//	mux.HandleFunc("POST /api/v1/deployments/{id}/rollback", auth(a.handleRollbackDeployment))
//	mux.HandleFunc("GET /api/v1/websites/{id}/cache", auth(a.handleGetCache))
//	mux.HandleFunc("PUT /api/v1/websites/{id}/cache", auth(a.handlePutCache))
//	mux.HandleFunc("PATCH /api/v1/websites/{id}/cache", auth(a.handlePutCache))
//	mux.HandleFunc("POST /api/v1/websites/{id}/cache/purge", auth(a.handlePurgeCache))
//	mux.HandleFunc("GET /api/v1/cache/status", auth(a.handleCacheStatus))
//	mux.HandleFunc("GET /api/v1/backups/schedules", auth(a.handleListBackupSchedules))
//	mux.HandleFunc("POST /api/v1/backups/schedules", auth(a.handleCreateBackupSchedule))
//	mux.HandleFunc("GET /api/v1/backups/schedules/{id}", auth(a.handleGetBackupSchedule))
//	mux.HandleFunc("PATCH /api/v1/backups/schedules/{id}", auth(a.handlePatchBackupSchedule))
//	mux.HandleFunc("DELETE /api/v1/backups/schedules/{id}", auth(a.handleDeleteBackupSchedule))
//	mux.HandleFunc("POST /api/v1/backups/schedules/{id}/run", auth(a.handleRunBackupSchedule))
//	mux.HandleFunc("GET /api/v1/backups/destinations", auth(a.handleListBackupDestinations))
//	mux.HandleFunc("POST /api/v1/backups/destinations", auth(a.handleCreateBackupDestination))
//	mux.HandleFunc("GET /api/v1/backups/destinations/{id}", auth(a.handleGetBackupDestination))
//	mux.HandleFunc("PATCH /api/v1/backups/destinations/{id}", auth(a.handlePatchBackupDestination))
//	mux.HandleFunc("DELETE /api/v1/backups/destinations/{id}", auth(a.handleDeleteBackupDestination))
//	mux.HandleFunc("POST /api/v1/backups/{id}/upload", auth(a.handleUploadBackup))
//	mux.HandleFunc("POST /api/v1/backups/{id}/encrypt", auth(a.handleEncryptBackup))
//	// aliases: /api/v1/backup-schedules[/{id}[/run]] and
//	// /api/v1/backup-destinations[/{id}] mirror the two groups above.
//
// A background ticker in main.go should also call
// a.runDueBackupSchedules(ctx) periodically (e.g. every minute) so
// schedules fire without the run-now endpoint.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (a *app) registerV6Routes(mux *http.ServeMux, auth, adminReseller func(http.HandlerFunc) http.HandlerFunc) {
	_ = adminReseller // v6 actions are owner-scoped via canAccessOwner
	mux.HandleFunc("GET /api/v1/apps", auth(a.handleListApps))
	mux.HandleFunc("POST /api/v1/apps", auth(a.handleCreateApp))
	mux.HandleFunc("GET /api/v1/apps/{id}", auth(a.handleGetApp))
	mux.HandleFunc("PATCH /api/v1/apps/{id}", auth(a.handlePatchApp))
	mux.HandleFunc("DELETE /api/v1/apps/{id}", auth(a.handleDeleteApp))
	mux.HandleFunc("POST /api/v1/apps/{id}/restart", auth(a.handleRestartApp))
	mux.HandleFunc("GET /api/v1/apps/{id}/logs", auth(a.handleAppLogs))
	mux.HandleFunc("POST /api/v1/apps/{id}/rollback", auth(a.handleAppRollback))
	mux.HandleFunc("GET /api/v1/deployments", auth(a.handleListDeployments))
	mux.HandleFunc("POST /api/v1/deployments", auth(a.handleCreateDeployment))
	mux.HandleFunc("GET /api/v1/deployments/{id}", auth(a.handleGetDeployment))
	mux.HandleFunc("POST /api/v1/deployments/{id}/rollback", auth(a.handleRollbackDeployment))
	mux.HandleFunc("GET /api/v1/websites/{id}/cache", auth(a.handleGetCache))
	mux.HandleFunc("PUT /api/v1/websites/{id}/cache", auth(a.handlePutCache))
	mux.HandleFunc("PATCH /api/v1/websites/{id}/cache", auth(a.handlePutCache))
	mux.HandleFunc("POST /api/v1/websites/{id}/cache/purge", auth(a.handleCachePurgeRC14)) // rc14 handler, same route
	mux.HandleFunc("GET /api/v1/cache/status", auth(a.handleCacheStatus))
	for _, prefix := range []string{"/api/v1/backups/schedules", "/api/v1/backup-schedules"} {
		mux.HandleFunc("GET "+prefix, auth(a.handleListBackupSchedules))
		mux.HandleFunc("POST "+prefix, auth(a.handleCreateBackupSchedule))
		mux.HandleFunc("GET "+prefix+"/{id}", auth(a.handleGetBackupSchedule))
		mux.HandleFunc("PATCH "+prefix+"/{id}", auth(a.handlePatchBackupSchedule))
		mux.HandleFunc("DELETE "+prefix+"/{id}", auth(a.handleDeleteBackupSchedule))
		mux.HandleFunc("POST "+prefix+"/{id}/run", auth(a.handleRunBackupSchedule))
	}
	for _, prefix := range []string{"/api/v1/backups/destinations", "/api/v1/backup-destinations"} {
		mux.HandleFunc("GET "+prefix, auth(a.handleListBackupDestinations))
		mux.HandleFunc("POST "+prefix, auth(a.handleCreateBackupDestination))
		mux.HandleFunc("GET "+prefix+"/{id}", auth(a.handleGetBackupDestination))
		mux.HandleFunc("PATCH "+prefix+"/{id}", auth(a.handlePatchBackupDestination))
		mux.HandleFunc("DELETE "+prefix+"/{id}", auth(a.handleDeleteBackupDestination))
	}
	mux.HandleFunc("POST /api/v1/backups/{id}/upload", auth(a.handleUploadBackup))
	mux.HandleFunc("POST /api/v1/backups/{id}/encrypt", auth(a.handleEncryptBackup))
}

// --- shared v6 helpers --------------------------------------------------------

func visibleV6(actor *User, a *app, collection string, pub func(Resource) Resource) []Resource {
	out := []Resource{}
	for _, r := range a.store.Resources(collection) {
		if a.canAccessOwner(actor, r.OrganizationID, r.OwnerID) {
			out = append(out, pub(r))
		}
	}
	return out
}

func fieldStrSlice(r Resource, key string) []string {
	switch v := r.Fields[key].(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := []string{}
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return []string{}
}

// decodeOptionalJSON is decodeJSON for action endpoints where an empty
// body is valid (rollback with no explicit release, etc.).
func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.ContentLength == 0 {
		return true
	}
	return decodeJSON(w, r, dst)
}

func demoModeError(w http.ResponseWriter, r *http.Request, what string) {
	writeError(w, r, http.StatusServiceUnavailable, "demo_mode",
		what+" needs the real server install (demo mode records only, no provisioning)")
}

// --- Apps ---------------------------------------------------------------------

// publicAppResource strips the encrypted env blob; only env key names are
// ever returned.
func publicAppResource(r Resource) Resource {
	out := publicResource(r)
	delete(out.Fields, "env_secret_encrypted")
	out.Fields["env_keys"] = fieldStrSlice(r, "env_keys")
	if _, ok := out.Fields["start_command"]; !ok {
		out.Fields["start_command"] = startPresetLabel(fieldStr(r, "start_preset"))
	}
	return out
}

func encryptAppEnv(env map[string]string) (string, error) {
	if len(env) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return "", err
	}
	return encryptSecret(string(raw))
}

func decryptAppEnv(r Resource) (map[string]string, error) {
	stored := fieldStr(r, "env_secret_encrypted")
	if stored == "" {
		return map[string]string{}, nil
	}
	plain, err := decryptSecret(stored)
	if err != nil {
		return nil, fmt.Errorf("stored app environment cannot be decrypted: %w", err)
	}
	env := map[string]string{}
	if err := json.Unmarshal([]byte(plain), &env); err != nil {
		return nil, fmt.Errorf("stored app environment is corrupt: %w", err)
	}
	return env, nil
}

func appSpecFromFields(slug, name, domain, runtime string, port int, preset string, env map[string]string) AppSpec {
	return AppSpec{Slug: slug, Name: name, Domain: domain, Runtime: runtime, Port: port, StartPreset: preset, Env: env}
}

// v0.7.0 app resource limits with defaults + validation.
func appLimits(cpu, mem, tasks int) (int, int, int, error) {
	if cpu == 0 {
		cpu = 100
	}
	if mem == 0 {
		mem = 512
	}
	if tasks == 0 {
		tasks = 128
	}
	if cpu < 10 || cpu > 400 {
		return 0, 0, 0, fmt.Errorf("cpu_percent must be 10-400")
	}
	if mem < 64 || mem > 16384 {
		return 0, 0, 0, fmt.Errorf("memory_mb must be 64-16384")
	}
	if tasks < 16 || tasks > 2048 {
		return 0, 0, 0, fmt.Errorf("tasks_max must be 16-2048")
	}
	return cpu, mem, tasks, nil
}

// appConflict checks host-wide uniqueness (slug/domain/port) plus domain
// clashes with PHP websites, whose vhosts would fight for server_name.
func (a *app) appConflict(excludeID, slug, domain string, port int) string {
	for _, existing := range a.store.Resources("apps") {
		if existing.ID == excludeID {
			continue
		}
		if fieldStr(existing, "slug") == slug {
			return "an app with slug " + slug + " already exists — choose a different name"
		}
		if fieldStr(existing, "domain") == domain {
			return "domain " + domain + " is already used by another app"
		}
		if int(fieldInt(existing, "port")) == port {
			return fmt.Sprintf("port %d is already used by another app — choose a different port", port)
		}
	}
	for _, web := range a.store.Websites() {
		if web.Domain == domain {
			return "domain " + domain + " is already a website in the panel — delete it first or use a subdomain for the app"
		}
	}
	return ""
}

func (a *app) handleListApps(w http.ResponseWriter, r *http.Request) {
	listResponse(w, r, visibleV6(userFrom(r.Context()), a, "apps", publicAppResource))
}

func (a *app) handleCreateApp(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Name           string            `json:"name"`
		Slug           string            `json:"slug"`
		Domain         string            `json:"domain"`
		Runtime        string            `json:"runtime"`
		Port           int               `json:"port"`
		StartPreset    string            `json:"start_preset"`
		Env            map[string]string `json:"env"`
		CPUPercent     int               `json:"cpu_percent"`
		MemoryMB       int               `json:"memory_mb"`
		TasksMax       int               `json:"tasks_max"`
		OrganizationID string            `json:"organization_id"`
		OwnerID        string            `json:"owner_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Domain = strings.ToLower(strings.TrimSpace(body.Domain))
	body.Runtime = strings.ToLower(strings.TrimSpace(body.Runtime))
	if body.Name == "" || len(body.Name) > 80 || strings.ContainsAny(body.Name, "\n\r") {
		writeError(w, r, http.StatusBadRequest, "validation", "name is required (max 80 chars)")
		return
	}
	if !validDomain(body.Domain) {
		writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid domain like app.example.com (lowercase, no http://, no spaces)")
		return
	}
	if !validAppRuntime(body.Runtime) {
		writeError(w, r, http.StatusBadRequest, "validation", "runtime must be one of: "+strings.Join(appRuntimes, ", "))
		return
	}
	if body.Port < 1024 || body.Port > 65535 {
		writeError(w, r, http.StatusBadRequest, "validation", "port must be between 1024 and 65535 (example: 3000)")
		return
	}
	preset, err := resolveStartPreset(body.Runtime, body.StartPreset)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	if body.Env == nil {
		body.Env = map[string]string{}
	}
	if err := validateAppEnv(body.Env); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	slug := strings.ToLower(strings.TrimSpace(body.Slug))
	if slug == "" {
		slug = appSlugFromName(body.Name)
	}
	if !validAppSlug(slug) {
		writeError(w, r, http.StatusBadRequest, "validation", "slug must start with a letter and contain only lowercase letters, numbers and hyphens (2-63 chars)")
		return
	}
	if conflict := a.appConflict("", slug, body.Domain, body.Port); conflict != "" {
		writeError(w, r, http.StatusConflict, "conflict", conflict)
		return
	}
	ownerID, ok := a.resolveOwner(w, r, body.OwnerID)
	if !ok {
		return
	}
	cpuLim, memLim, tasksLim, limErr := appLimits(body.CPUPercent, body.MemoryMB, body.TasksMax)
	if limErr != nil {
		writeError(w, r, http.StatusBadRequest, "validation", limErr.Error())
		return
	}
	envEncrypted, err := encryptAppEnv(body.Env)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
		return
	}
	status, provisioning := "demo", "skipped (demo mode): record only, no systemd unit or vhost created"
	appDir, unit := "", "lirapanel-app-"+slug+".service"
	if a.prov != nil {
		spec := appSpecFromFields(slug, body.Name, body.Domain, body.Runtime, body.Port, preset.ID, body.Env)
		spec.CPUPercent, spec.MemoryMB, spec.TasksMax = cpuLim, memLim, tasksLim
		if err := a.prov.ProvisionApp(r.Context(), spec); err != nil {
			a.job(orgForCreate(actor, body.OrganizationID), "app.create", body.Domain, "failed", err.Error())
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
		status, provisioning = "active", "systemd unit "+unit+" + nginx reverse proxy created"
		appDir = a.prov.appDir(slug)
	}
	res := a.store.CreateResource("apps", Resource{
		OrganizationID: orgForCreate(actor, body.OrganizationID), OwnerID: ownerID,
		Fields: map[string]any{
			"name": body.Name, "slug": slug, "domain": body.Domain, "runtime": body.Runtime,
			"port": body.Port, "start_preset": preset.ID, "start_command": preset.Label,
			"env_keys": sortedKeys(body.Env), "env_secret_encrypted": envEncrypted,
			"status": status, "provisioning": provisioning, "app_dir": appDir, "unit": unit,
			"current_release": "initial", "cpu_percent": cpuLim, "memory_mb": memLim, "tasks_max": tasksLim,
		},
	})
	note := "Your app must listen on 127.0.0.1:$PORT (PORT is set for you). Deploy code from Git, then check Logs if it does not start."
	if body.Runtime == "python" {
		note += " Python apps run from a venv at " + filepath.Join(appDir, "venv") + " — use the pip-requirements build preset so gunicorn/uvicorn are installed into it."
	}
	switch body.Runtime {
	case "ruby":
		note += " Ruby apps need ruby + bundler on the server (LIRA_RUBY_BIN/LIRA_BUNDLE_BIN); run bundle install in the app dir — there is no bundle build preset yet. Puma preset binds 127.0.0.1 on the app port."
	case "go":
		note += " Go apps need the go toolchain on the server for the go-run preset (LIRA_GO_BIN), or deploy a prebuilt binary named app in the release dir for the ./app preset. There is no go build preset yet."
	case "bun":
		note += " Bun apps need bun on the server (LIRA_BUN_BIN); bun run start uses the start script in package.json."
	}
	job := a.job(res.OrganizationID, "app.create", body.Domain, "succeeded", provisioning)
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicAppResource(res), "job": job, "note": note})
}

func (a *app) handleGetApp(w http.ResponseWriter, r *http.Request) {
	if res, ok := a.resourceForActor(w, r, "apps", r.PathValue("id")); ok {
		writeJSON(w, http.StatusOK, map[string]any{"data": publicAppResource(*res)})
	}
}

func (a *app) handlePatchApp(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "apps", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		Name        *string            `json:"name"`
		Slug        *string            `json:"slug"`
		Domain      *string            `json:"domain"`
		Runtime     *string            `json:"runtime"`
		Port        *int               `json:"port"`
		StartPreset *string            `json:"start_preset"`
		Env         *map[string]string `json:"env"`
		CPUPercent  *int               `json:"cpu_percent"`
		MemoryMB    *int               `json:"memory_mb"`
		TasksMax    *int               `json:"tasks_max"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	slug := fieldStr(*res, "slug")
	if body.Slug != nil && *body.Slug != slug {
		writeError(w, r, http.StatusBadRequest, "validation", "slug cannot be changed (it names the systemd unit and app directory) — delete and recreate the app")
		return
	}
	name, domain, runtime := fieldStr(*res, "name"), fieldStr(*res, "domain"), fieldStr(*res, "runtime")
	port, presetID := int(fieldInt(*res, "port")), fieldStr(*res, "start_preset")
	if body.Name != nil {
		name = strings.TrimSpace(*body.Name)
	}
	if body.Domain != nil {
		domain = strings.ToLower(strings.TrimSpace(*body.Domain))
	}
	if body.Runtime != nil {
		runtime = strings.ToLower(strings.TrimSpace(*body.Runtime))
	}
	if body.Port != nil {
		port = *body.Port
	}
	if body.StartPreset != nil {
		presetID = *body.StartPreset
	}
	if name == "" || len(name) > 80 || strings.ContainsAny(name, "\n\r") {
		writeError(w, r, http.StatusBadRequest, "validation", "name is required (max 80 chars)")
		return
	}
	if !validDomain(domain) {
		writeError(w, r, http.StatusBadRequest, "validation", "Enter a valid domain like app.example.com")
		return
	}
	if !validAppRuntime(runtime) {
		writeError(w, r, http.StatusBadRequest, "validation", "runtime must be one of: "+strings.Join(appRuntimes, ", "))
		return
	}
	if port < 1024 || port > 65535 {
		writeError(w, r, http.StatusBadRequest, "validation", "port must be between 1024 and 65535")
		return
	}
	preset, err := resolveStartPreset(runtime, presetID)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	env, err := decryptAppEnv(*res)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
		return
	}
	if body.Env != nil {
		env = *body.Env
		if env == nil {
			env = map[string]string{}
		}
	}
	if err := validateAppEnv(env); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	if conflict := a.appConflict(res.ID, slug, domain, port); conflict != "" {
		writeError(w, r, http.StatusConflict, "conflict", conflict)
		return
	}
	envEncrypted, err := encryptAppEnv(env)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
		return
	}
	cpuLim, memLim, tasksLim := int(fieldInt(*res, "cpu_percent")), int(fieldInt(*res, "memory_mb")), int(fieldInt(*res, "tasks_max"))
	if body.CPUPercent != nil {
		cpuLim = *body.CPUPercent
	}
	if body.MemoryMB != nil {
		memLim = *body.MemoryMB
	}
	if body.TasksMax != nil {
		tasksLim = *body.TasksMax
	}
	cpuLim, memLim, tasksLim, limErr := appLimits(cpuLim, memLim, tasksLim)
	if limErr != nil {
		writeError(w, r, http.StatusBadRequest, "validation", limErr.Error())
		return
	}
	status, provisioning := fieldStr(*res, "status"), fieldStr(*res, "provisioning")
	if a.prov != nil {
		spec := appSpecFromFields(slug, name, domain, runtime, port, preset.ID, env)
		spec.CPUPercent, spec.MemoryMB, spec.TasksMax = cpuLim, memLim, tasksLim
		if err := a.prov.ProvisionApp(r.Context(), spec); err != nil {
			a.job(res.OrganizationID, "app.update", domain, "failed", err.Error())
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
		status, provisioning = "active", "systemd unit + nginx reverse proxy updated (restart the app to apply env/port changes)"
	}
	updated, _ := a.store.UpdateResource("apps", res.ID, map[string]any{
		"name": name, "domain": domain, "runtime": runtime, "port": port,
		"start_preset": preset.ID, "start_command": preset.Label,
		"env_keys": sortedKeys(env), "env_secret_encrypted": envEncrypted,
		"status": status, "provisioning": provisioning, "cpu_percent": cpuLim, "memory_mb": memLim, "tasks_max": tasksLim,
	})
	job := a.job(res.OrganizationID, "app.update", domain, "succeeded", provisioning)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicAppResource(*updated), "job": job,
		"note": "Restart the app to apply environment, port or start-preset changes."})
}

func (a *app) handleDeleteApp(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "apps", r.PathValue("id"))
	if !ok {
		return
	}
	deleteFiles := r.URL.Query().Get("delete_files") == "true"
	slug, domain := fieldStr(*res, "slug"), fieldStr(*res, "domain")
	if a.prov != nil {
		if err := a.prov.DeleteAppFiles(r.Context(), slug, deleteFiles); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
	}
	a.store.DeleteResource("apps", res.ID)
	msg := "App removed; systemd unit and vhost deleted, app files kept on the server"
	if deleteFiles {
		msg = "App, unit, vhost and app files deleted"
	}
	if a.prov == nil {
		msg = "App record deleted (demo mode: nothing was provisioned)"
	}
	job := a.job(res.OrganizationID, "app.delete", domain, "succeeded", msg)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg, "job": job})
}

func (a *app) handleRestartApp(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "apps", r.PathValue("id"))
	if !ok {
		return
	}
	if a.prov == nil {
		demoModeError(w, r, "Restarting an app")
		return
	}
	if err := a.prov.RestartApp(r.Context(), fieldStr(*res, "slug")); err != nil {
		a.job(res.OrganizationID, "app.restart", fieldStr(*res, "domain"), "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	updated, _ := a.store.UpdateResource("apps", res.ID, map[string]any{
		"status": "active", "last_restart_at": time.Now().UTC().Format(time.RFC3339)})
	job := a.job(res.OrganizationID, "app.restart", fieldStr(*res, "domain"), "succeeded", "App service restarted")
	writeJSON(w, http.StatusOK, map[string]any{"data": publicAppResource(*updated), "job": job})
}

func (a *app) handleAppLogs(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "apps", r.PathValue("id"))
	if !ok {
		return
	}
	tail := 200
	if v, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil && v > 0 {
		tail = v
	}
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"app_id": res.ID, "slug": fieldStr(*res, "slug"), "logs": "",
			"note": "Demo mode: no app process is running, so there are no logs."}})
		return
	}
	logs, err := a.prov.AppLogTail(fieldStr(*res, "slug"), tail)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"app_id": res.ID, "slug": fieldStr(*res, "slug"), "logs": logs}})
}

// --- Git deployments ------------------------------------------------------------

func publicDeploymentResource(r Resource) Resource {
	out := publicResource(r)
	out.Fields["deploy_key_note"] = deployKeyNote
	return out
}

func (a *app) handleListDeployments(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	appID, domain := r.URL.Query().Get("app_id"), r.URL.Query().Get("domain")
	out := []Resource{}
	for _, res := range visibleV6(actor, a, "deployments", publicDeploymentResource) {
		if appID != "" && fieldStr(res, "app_id") != appID {
			continue
		}
		if domain != "" && fieldStr(res, "domain") != domain {
			continue
		}
		out = append(out, res)
	}
	// Newest first for history views.
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	listResponse(w, r, out)
}

func (a *app) handleGetDeployment(w http.ResponseWriter, r *http.Request) {
	if res, ok := a.resourceForActor(w, r, "deployments", r.PathValue("id")); ok {
		writeJSON(w, http.StatusOK, map[string]any{"data": publicDeploymentResource(*res)})
	}
}

// deploymentTarget resolves app_id/domain to a base directory + owner/org.
type deploymentTarget struct {
	app       *Resource // nil for website-domain deploys
	websiteID string
	domain    string
	baseDir   string // "" in demo mode
	orgID     string
	ownerID   string
	note      string
}

func (a *app) resolveDeploymentTarget(w http.ResponseWriter, r *http.Request, appID, domain string) (*deploymentTarget, bool) {
	actor := userFrom(r.Context())
	if appID != "" {
		res, ok := a.resourceForActor(w, r, "apps", appID)
		if !ok {
			return nil, false
		}
		t := &deploymentTarget{app: res, domain: fieldStr(*res, "domain"),
			orgID: res.OrganizationID, ownerID: res.OwnerID}
		if a.prov != nil {
			t.baseDir = a.prov.appDir(fieldStr(*res, "slug"))
		}
		return t, true
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "app_id or domain is required")
		return nil, false
	}
	for _, res := range a.store.Resources("apps") {
		if fieldStr(res, "domain") == domain && a.canAccessOwner(actor, res.OrganizationID, res.OwnerID) {
			appRes := res
			t := &deploymentTarget{app: &appRes, domain: domain, orgID: res.OrganizationID, ownerID: res.OwnerID}
			if a.prov != nil {
				t.baseDir = a.prov.appDir(fieldStr(res, "slug"))
			}
			return t, true
		}
	}
	for _, web := range a.store.Websites() {
		if web.Domain == domain && a.canAccessWebsite(actor, web) {
			t := &deploymentTarget{websiteID: web.ID, domain: domain, orgID: web.OrganizationID, ownerID: web.OwnerID,
				note: "Deployed into releases/ + current/ under the website directory. The nginx document root still points at public_html, so copy or symlink your built files there if this is a static/PHP site; for Node/Python use an App instead."}
			if a.prov != nil {
				t.baseDir = a.prov.siteDir(domain)
			}
			return t, true
		}
	}
	writeError(w, r, http.StatusBadRequest, "validation", "no app or website with domain "+domain+" is accessible to you")
	return nil, false
}

func (a *app) handleCreateDeployment(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AppID       string `json:"app_id"`
		Domain      string `json:"domain"`
		RepoURL     string `json:"repo_url"`
		Branch      string `json:"branch"`
		BuildPreset string `json:"build_preset"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.RepoURL = strings.TrimSpace(body.RepoURL)
	if body.Branch == "" {
		body.Branch = "main"
	}
	if body.BuildPreset == "" {
		body.BuildPreset = "none"
	}
	if err := validateRepoURL(body.RepoURL); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	if err := validateBranch(body.Branch); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	if !validBuildPreset(body.BuildPreset) {
		writeError(w, r, http.StatusBadRequest, "validation", "build_preset must be one of: none, npm-ci, npm-install, pip-requirements, composer-install")
		return
	}
	target, ok := a.resolveDeploymentTarget(w, r, body.AppID, body.Domain)
	if !ok {
		return
	}
	appID := ""
	if target.app != nil {
		appID = target.app.ID
	}
	status := "running"
	if a.prov == nil {
		status = "skipped"
	}
	res := a.store.CreateResource("deployments", Resource{
		OrganizationID: target.orgID, OwnerID: target.ownerID,
		Fields: map[string]any{
			"app_id": appID, "website_id": target.websiteID, "domain": target.domain,
			"repo_url": body.RepoURL, "branch": body.Branch, "build_preset": body.BuildPreset,
			"status": status, "release": "", "previous_release": "", "log_tail": "",
			"started_at": time.Now().UTC().Format(time.RFC3339), "note": target.note,
		},
	})
	if a.prov == nil {
		updated, _ := a.store.UpdateResource("deployments", res.ID, map[string]any{
			"status": "skipped", "finished_at": time.Now().UTC().Format(time.RFC3339),
			"log_tail": "Demo mode: deployment recorded only, git was not run."})
		job := a.job(target.orgID, "deployment.create", target.domain, "succeeded", "Demo mode: deployment recorded only")
		writeJSON(w, http.StatusCreated, map[string]any{"data": publicDeploymentResource(*updated), "job": job,
			"note": "Demo mode: provisioning skipped. " + deployKeyNote})
		return
	}
	release, previous, logTail, err := a.prov.DeployGit(r.Context(), target.baseDir, body.RepoURL, body.Branch, body.BuildPreset)
	fields := map[string]any{
		"release": release, "previous_release": previous, "log_tail": logTail,
		"finished_at": time.Now().UTC().Format(time.RFC3339),
	}
	if err != nil {
		fields["status"] = "failed"
		fields["error"] = err.Error()
		updated, _ := a.store.UpdateResource("deployments", res.ID, fields)
		job := a.job(target.orgID, "deployment.create", target.domain, "failed", err.Error())
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"data": publicDeploymentResource(*updated), "job": job,
			"error": map[string]any{"code": "deploy_failed", "message": err.Error(),
				"request_id": requestIDFrom(r.Context())}})
		return
	}
	fields["status"] = "succeeded"
	restartNote := ""
	if target.app != nil {
		_, _ = a.store.UpdateResource("apps", target.app.ID, map[string]any{
			"current_release": release, "status": "active"})
		if !a.prov.cfg.SkipServiceOps {
			if rerr := a.prov.RestartApp(r.Context(), fieldStr(*target.app, "slug")); rerr != nil {
				restartNote = "Deployed, but restarting the app failed: " + rerr.Error() + " — check the app logs."
			} else {
				restartNote = "App restarted on the new release."
			}
		} else {
			restartNote = "Service ops disabled on this install: restart the app to pick up the new release."
		}
	}
	updated, _ := a.store.UpdateResource("deployments", res.ID, fields)
	job := a.job(target.orgID, "deployment.create", target.domain, "succeeded",
		"Deployed release "+release+" from "+body.RepoURL+" ("+body.Branch+")")
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicDeploymentResource(*updated), "job": job,
		"note": strings.TrimSpace(restartNote + " " + target.note + " " + deployKeyNote)})
}

// rollbackBase repoints current for a target and updates the app record.
func (a *app) rollbackBase(ctx context.Context, target *deploymentTarget, release string) (string, error) {
	live, err := a.prov.RollbackRelease(target.baseDir, release)
	if err != nil {
		return "", err
	}
	if target.app != nil {
		_, _ = a.store.UpdateResource("apps", target.app.ID, map[string]any{"current_release": live})
		if !a.prov.cfg.SkipServiceOps {
			_ = a.prov.RestartApp(ctx, fieldStr(*target.app, "slug"))
		}
	}
	return live, nil
}

func (a *app) handleRollbackDeployment(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "deployments", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		Release string `json:"release"`
	}
	if !decodeOptionalJSON(w, r, &body) {
		return
	}
	if a.prov == nil {
		demoModeError(w, r, "Rollback")
		return
	}
	target, ok := a.resolveDeploymentTarget(w, r, fieldStr(*res, "app_id"), fieldStr(*res, "domain"))
	if !ok {
		return
	}
	release := strings.TrimSpace(body.Release)
	if release == "" {
		// Deterministic: roll back to the release that was live before
		// this deployment (directory-name ordering is not chronological
		// within the same second).
		release = fieldStr(*res, "previous_release")
	}
	live, err := a.rollbackBase(r.Context(), target, release)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "rollback_failed", err.Error())
		return
	}
	updated, _ := a.store.UpdateResource("deployments", res.ID, map[string]any{
		"status": "rolled_back", "rolled_back_to": live, "current_release": live})
	job := a.job(res.OrganizationID, "deployment.rollback", target.domain, "succeeded", "Rolled back to release "+live)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicDeploymentResource(*updated), "job": job,
		"current_release": live, "note": "current now points at release " + live})
}

func (a *app) handleAppRollback(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "apps", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		Release string `json:"release"`
	}
	if !decodeOptionalJSON(w, r, &body) {
		return
	}
	if a.prov == nil {
		demoModeError(w, r, "Rollback")
		return
	}
	target := &deploymentTarget{app: res, domain: fieldStr(*res, "domain"),
		baseDir: a.prov.appDir(fieldStr(*res, "slug")), orgID: res.OrganizationID, ownerID: res.OwnerID}
	live, err := a.rollbackBase(r.Context(), target, strings.TrimSpace(body.Release))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "rollback_failed", err.Error())
		return
	}
	updated, _ := a.store.Resource("apps", res.ID)
	job := a.job(res.OrganizationID, "deployment.rollback", target.domain, "succeeded", "Rolled back to release "+live)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicAppResource(*updated), "job": job,
		"current_release": live})
}

// --- Cache ----------------------------------------------------------------------

func (a *app) cacheRecord(websiteID string) (*Resource, bool) {
	for _, res := range a.store.Resources("cache_settings") {
		if fieldStr(res, "website_id") == websiteID {
			r := res
			return &r, true
		}
	}
	return nil, false
}

func cacheData(web *Website, rec *Resource) map[string]any {
	data := map[string]any{
		"website_id": web.ID, "domain": web.Domain, "wordpress": web.WordPress,
		"redis_object_cache": false, "fastcgi_cache": false,
		"redis_note": redisPluginNote,
	}
	if rec != nil {
		data["id"] = rec.ID
		data["redis_object_cache"] = fieldBool(*rec, "redis_object_cache")
		data["fastcgi_cache"] = fieldBool(*rec, "fastcgi_cache")
		if note := fieldStr(*rec, "last_note"); note != "" {
			data["note"] = note
		}
	}
	return data
}

func (a *app) handleGetCache(w http.ResponseWriter, r *http.Request) {
	web, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	rec, _ := a.cacheRecord(web.ID)
	writeJSON(w, http.StatusOK, map[string]any{"data": cacheData(web, rec)})
}

func (a *app) handlePutCache(w http.ResponseWriter, r *http.Request) {
	web, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	var body struct {
		RedisObjectCache *bool `json:"redis_object_cache"`
		FastcgiCache     *bool `json:"fastcgi_cache"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.RedisObjectCache == nil && body.FastcgiCache == nil {
		writeError(w, r, http.StatusBadRequest, "validation", "send redis_object_cache and/or fastcgi_cache (true/false)")
		return
	}
	rec, exists := a.cacheRecord(web.ID)
	redisOn, fastcgiOn := false, false
	if exists {
		redisOn, fastcgiOn = fieldBool(*rec, "redis_object_cache"), fieldBool(*rec, "fastcgi_cache")
	}
	if body.RedisObjectCache != nil {
		redisOn = *body.RedisObjectCache
	}
	if body.FastcgiCache != nil {
		fastcgiOn = *body.FastcgiCache
	}
	notes := []string{}
	applied := map[string]any{"redis_object_cache": false, "fastcgi_cache": false}
	if a.prov == nil {
		notes = append(notes, "Demo mode: cache toggles recorded only, no wp-config.php or nginx changes made.")
	} else {
		if body.RedisObjectCache != nil {
			okApplied, note, err := a.prov.SetWPConfigRedis(web.Domain, redisOn)
			if err != nil {
				writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
				return
			}
			applied["redis_object_cache"] = okApplied
			if note != "" {
				notes = append(notes, note)
			}
		}
		if body.FastcgiCache != nil {
			okApplied, note, err := a.prov.SetFastcgiCache(r.Context(), web.Domain, fastcgiOn)
			if err != nil {
				writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
				return
			}
			applied["fastcgi_cache"] = okApplied
			if note != "" {
				notes = append(notes, note)
			}
		}
	}
	fields := map[string]any{
		"website_id": web.ID, "domain": web.Domain,
		"redis_object_cache": redisOn, "fastcgi_cache": fastcgiOn,
		"last_note": strings.Join(notes, " "),
	}
	var saved Resource
	if exists {
		updated, _ := a.store.UpdateResource("cache_settings", rec.ID, fields)
		saved = *updated
	} else {
		saved = a.store.CreateResource("cache_settings", Resource{
			OrganizationID: web.OrganizationID, OwnerID: web.OwnerID, Fields: fields})
	}
	job := a.job(web.OrganizationID, "cache.update", web.Domain, "succeeded",
		fmt.Sprintf("redis_object_cache=%v fastcgi_cache=%v", redisOn, fastcgiOn))
	writeJSON(w, http.StatusOK, map[string]any{"data": cacheData(web, &saved),
		"applied": applied, "notes": notes, "job": job})
}

func (a *app) handlePurgeCache(w http.ResponseWriter, r *http.Request) {
	web, ok := a.websiteForUser(w, r)
	if !ok {
		return
	}
	if a.prov == nil {
		demoModeError(w, r, "Cache purge")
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
		"website_id": web.ID, "domain": web.Domain,
		"fastcgi_entries_removed": removed,
		"redis_flushed":           redisFlushed,
		"redis_error":             redisError,
		"note":                    "Redis purge runs FLUSHDB on database 0, which all sites using the panel constants share (per-site key prefixes keep data separate, but a purge clears cached objects for every site).",
	}})
}

func (a *app) handleCacheStatus(w http.ResponseWriter, r *http.Request) {
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"provisioning": false,
			"redis":        map[string]any{"installed": false, "running": false, "error": "demo mode: Redis is not probed"},
			"note":         redisPluginNote}})
		return
	}
	cfg := a.prov.v6()
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"provisioning":      true,
		"redis":             a.prov.RedisStatus(r.Context()),
		"fastcgi_cache_dir": cfg.FastcgiCacheDir,
		"nginx_snippets":    cfg.NginxSnippets,
		"note":              redisPluginNote,
	}})
}

// --- Backup schedules -------------------------------------------------------------

func backupInterval(frequency string) time.Duration {
	if frequency == "weekly" {
		return 7 * 24 * time.Hour
	}
	return 24 * time.Hour
}

func publicScheduleResource(r Resource) Resource { return publicResource(r) }

func (a *app) handleListBackupSchedules(w http.ResponseWriter, r *http.Request) {
	listResponse(w, r, visibleV6(userFrom(r.Context()), a, "backup_schedules", publicScheduleResource))
}

func (a *app) validateDestinationRef(w http.ResponseWriter, r *http.Request, destinationID string) bool {
	if destinationID == "" {
		return true
	}
	_, ok := a.resourceForActor(w, r, "backup_destinations", destinationID)
	return ok
}

func (a *app) handleCreateBackupSchedule(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		WebsiteID     string `json:"website_id"`
		Frequency     string `json:"frequency"`
		Retention     int    `json:"retention"`
		Enabled       *bool  `json:"enabled"`
		DestinationID string `json:"destination_id"`
		NextRun       string `json:"next_run"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	web, ok := a.store.Website(body.WebsiteID)
	if body.WebsiteID == "" || !ok || !a.canAccessWebsite(actor, *web) {
		writeError(w, r, http.StatusBadRequest, "validation", "website_id not found")
		return
	}
	if body.Frequency == "" {
		body.Frequency = "daily"
	}
	if body.Frequency != "daily" && body.Frequency != "weekly" {
		writeError(w, r, http.StatusBadRequest, "validation", "frequency must be daily or weekly")
		return
	}
	if body.Retention == 0 {
		body.Retention = 7
	}
	if body.Retention < 1 || body.Retention > 100 {
		writeError(w, r, http.StatusBadRequest, "validation", "retention must be between 1 and 100 backups")
		return
	}
	if !a.validateDestinationRef(w, r, body.DestinationID) {
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	nextRun := time.Now().UTC().Add(backupInterval(body.Frequency))
	if body.NextRun != "" {
		parsed, err := time.Parse(time.RFC3339, body.NextRun)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "validation", "next_run must be RFC3339 (example: 2026-12-16T02:00:00Z)")
			return
		}
		nextRun = parsed.UTC()
	}
	status := "active"
	if !enabled {
		status = "paused"
	}
	res := a.store.CreateResource("backup_schedules", Resource{
		OrganizationID: web.OrganizationID, OwnerID: web.OwnerID,
		Fields: map[string]any{
			"website_id": web.ID, "domain": web.Domain, "frequency": body.Frequency,
			"retention": body.Retention, "enabled": enabled, "status": status,
			"destination_id": body.DestinationID,
			"next_run":       nextRun.Format(time.RFC3339), "last_run": "",
		},
	})
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicScheduleResource(res),
		"note": "Scheduled backups keep the newest " + strconv.Itoa(body.Retention) + " and prune older scheduled backups for this schedule. Manual backups are never pruned."})
}

func (a *app) handleGetBackupSchedule(w http.ResponseWriter, r *http.Request) {
	if res, ok := a.resourceForActor(w, r, "backup_schedules", r.PathValue("id")); ok {
		writeJSON(w, http.StatusOK, map[string]any{"data": publicScheduleResource(*res)})
	}
}

func (a *app) handlePatchBackupSchedule(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "backup_schedules", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		Frequency     *string `json:"frequency"`
		Retention     *int    `json:"retention"`
		Enabled       *bool   `json:"enabled"`
		DestinationID *string `json:"destination_id"`
		NextRun       *string `json:"next_run"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	fields := map[string]any{}
	frequency := fieldStr(*res, "frequency")
	if body.Frequency != nil {
		if *body.Frequency != "daily" && *body.Frequency != "weekly" {
			writeError(w, r, http.StatusBadRequest, "validation", "frequency must be daily or weekly")
			return
		}
		frequency = *body.Frequency
		fields["frequency"] = frequency
	}
	if body.Retention != nil {
		if *body.Retention < 1 || *body.Retention > 100 {
			writeError(w, r, http.StatusBadRequest, "validation", "retention must be between 1 and 100 backups")
			return
		}
		fields["retention"] = *body.Retention
	}
	if body.Enabled != nil {
		fields["enabled"] = *body.Enabled
		if *body.Enabled {
			fields["status"] = "active"
		} else {
			fields["status"] = "paused"
		}
	}
	if body.DestinationID != nil {
		if !a.validateDestinationRef(w, r, *body.DestinationID) {
			return
		}
		fields["destination_id"] = *body.DestinationID
	}
	if body.NextRun != nil {
		parsed, err := time.Parse(time.RFC3339, *body.NextRun)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "validation", "next_run must be RFC3339")
			return
		}
		fields["next_run"] = parsed.UTC().Format(time.RFC3339)
	} else if body.Frequency != nil {
		fields["next_run"] = time.Now().UTC().Add(backupInterval(frequency)).Format(time.RFC3339)
	}
	updated, _ := a.store.UpdateResource("backup_schedules", res.ID, fields)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicScheduleResource(*updated)})
}

func (a *app) handleDeleteBackupSchedule(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "backup_schedules", r.PathValue("id"))
	if !ok {
		return
	}
	a.store.DeleteResource("backup_schedules", res.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true,
		"message": "Backup schedule deleted; existing backups are kept"})
}

// pruneScheduledBackups deletes scheduled backups for one schedule beyond
// the retention count (oldest first). Manual backups are untouched.
func (a *app) pruneScheduledBackups(scheduleID string, retention int) int {
	var scheduled []Resource
	for _, res := range a.store.Resources("backups") {
		if fieldStr(res, "schedule_id") == scheduleID {
			scheduled = append(scheduled, res)
		}
	}
	sort.SliceStable(scheduled, func(i, j int) bool {
		return scheduled[i].CreatedAt.Before(scheduled[j].CreatedAt)
	})
	pruned := 0
	for len(scheduled) > retention && len(scheduled) > 0 {
		oldest := scheduled[0]
		scheduled = scheduled[1:]
		if a.prov != nil {
			if path := fieldStr(oldest, "path"); path != "" {
				clean := filepath.Clean(path)
				if strings.HasPrefix(clean, filepath.Clean(a.prov.cfg.BackupDir)+string(os.PathSeparator)) {
					_ = os.Remove(clean)
				}
			}
		}
		a.store.DeleteResource("backups", oldest.ID)
		pruned++
	}
	return pruned
}

// runBackupSchedule creates one scheduled backup now (reusing the existing
// tar.gz backup logic), optionally uploads it, prunes by retention and
// advances next_run. Used by the run endpoint and runDueBackupSchedules.
func (a *app) runBackupSchedule(ctx context.Context, schedule Resource) (backup Resource, pruned int, job Job, err error) {
	if a.prov == nil {
		return Resource{}, 0, Job{}, fmt.Errorf("demo mode: backups need the real server install")
	}
	web, ok := a.store.Website(fieldStr(schedule, "website_id"))
	if !ok {
		return Resource{}, 0, Job{}, fmt.Errorf("schedule website no longer exists")
	}
	path, size, err := a.prov.CreateBackup(ctx, web.Domain, "")
	if err != nil {
		a.job(web.OrganizationID, "backup.schedule", web.Domain, "failed", err.Error())
		return Resource{}, 0, Job{}, err
	}
	backup = a.store.CreateResource("backups", Resource{
		OrganizationID: web.OrganizationID, OwnerID: web.OwnerID,
		Fields: map[string]any{
			"target": web.Domain, "website_id": web.ID, "kind": "full",
			"path": path, "filename": filepath.Base(path),
			"size_bytes": size, "size_mb": size / (1024 * 1024), "status": "completed",
			"destination": "local", "schedule_id": schedule.ID, "scheduled": true,
			"frequency": fieldStr(schedule, "frequency"),
		},
	})
	if destinationID := fieldStr(schedule, "destination_id"); destinationID != "" {
		if dest, ok := a.store.Resource("backup_destinations", destinationID); ok {
			tool, uploadErr := a.uploadBackupWithDestination(ctx, *dest, path)
			if uploadErr != nil {
				updated, _ := a.store.UpdateResource("backups", backup.ID, map[string]any{
					"upload_error": uploadErr.Error()})
				backup = *updated
			} else {
				updated, _ := a.store.UpdateResource("backups", backup.ID, map[string]any{
					"destination": "s3", "destination_id": destinationID, "upload_tool": tool,
					"uploaded_at": time.Now().UTC().Format(time.RFC3339)})
				backup = *updated
			}
		}
	}
	retention := int(fieldInt(schedule, "retention"))
	if retention < 1 {
		retention = 7
	}
	pruned = a.pruneScheduledBackups(schedule.ID, retention)
	now := time.Now().UTC()
	_, _ = a.store.UpdateResource("backup_schedules", schedule.ID, map[string]any{
		"last_run": now.Format(time.RFC3339),
		"next_run": now.Add(backupInterval(fieldStr(schedule, "frequency"))).Format(time.RFC3339),
	})
	job = a.job(web.OrganizationID, "backup.schedule", web.Domain, "succeeded",
		fmt.Sprintf("Scheduled backup created: %s (pruned %d old)", filepath.Base(path), pruned))
	return backup, pruned, job, nil
}

// runDueBackupSchedules runs every enabled schedule whose next_run has
// passed. Wire a ticker in main.go: every minute, call this with a
// background context. Returns how many schedules ran successfully.
func (a *app) runDueBackupSchedules(ctx context.Context) int {
	if a.prov == nil {
		return 0
	}
	now := time.Now().UTC()
	ran := 0
	for _, schedule := range a.store.Resources("backup_schedules") {
		if !fieldBool(schedule, "enabled") {
			continue
		}
		next, err := time.Parse(time.RFC3339, fieldStr(schedule, "next_run"))
		if err != nil || next.After(now) {
			continue
		}
		if _, _, _, err := a.runBackupSchedule(ctx, schedule); err != nil {
			if a.log != nil {
				a.log.Error("scheduled backup failed", "schedule_id", schedule.ID, "error", err)
			}
			// Advance next_run anyway so a broken schedule does not
			// retry every minute forever.
			_, _ = a.store.UpdateResource("backup_schedules", schedule.ID, map[string]any{
				"next_run": now.Add(backupInterval(fieldStr(schedule, "frequency"))).Format(time.RFC3339)})
			continue
		}
		ran++
	}
	return ran
}

func (a *app) handleRunBackupSchedule(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "backup_schedules", r.PathValue("id"))
	if !ok {
		return
	}
	if a.prov == nil {
		demoModeError(w, r, "Running a backup schedule")
		return
	}
	backup, pruned, job, err := a.runBackupSchedule(r.Context(), *res)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "backup_failed", err.Error())
		return
	}
	schedule, _ := a.store.Resource("backup_schedules", res.ID)
	writeJSON(w, http.StatusCreated, map[string]any{
		"data": publicResource(backup), "schedule": publicScheduleResource(*schedule),
		"pruned": pruned, "job": job})
}

// --- Backup destinations (S3) -----------------------------------------------------

func publicDestinationResource(r Resource) Resource {
	out := publicResource(r)
	delete(out.Fields, "access_key_secret_encrypted")
	delete(out.Fields, "secret_key_secret_encrypted")
	out.Fields["access_key_configured"] = fieldStr(r, "access_key_secret_encrypted") != ""
	out.Fields["secret_key_configured"] = fieldStr(r, "secret_key_secret_encrypted") != ""
	return out
}

func validS3Key(value string) bool {
	return value != "" && len(value) <= 512 && !strings.ContainsAny(value, " \t\n\r\x00")
}

func (a *app) handleListBackupDestinations(w http.ResponseWriter, r *http.Request) {
	listResponse(w, r, visibleV6(userFrom(r.Context()), a, "backup_destinations", publicDestinationResource))
}

func (a *app) handleCreateBackupDestination(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Name           string `json:"name"`
		Type           string `json:"type"`
		Endpoint       string `json:"endpoint"`
		Bucket         string `json:"bucket"`
		Region         string `json:"region"`
		AccessKey      string `json:"access_key"`
		SecretKey      string `json:"secret_key"`
		OrganizationID string `json:"organization_id"`
		OwnerID        string `json:"owner_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Endpoint = strings.TrimSpace(body.Endpoint)
	body.Bucket = strings.ToLower(strings.TrimSpace(body.Bucket))
	body.Region = strings.ToLower(strings.TrimSpace(body.Region))
	if body.Type == "" {
		body.Type = "s3"
	}
	if body.Name == "" || len(body.Name) > 80 {
		writeError(w, r, http.StatusBadRequest, "validation", "name is required (max 80 chars)")
		return
	}
	if body.Type != "s3" {
		writeError(w, r, http.StatusBadRequest, "validation", "type must be s3 (S3-compatible storage: AWS, Wasabi, Backblaze B2, Cloudflare R2, MinIO)")
		return
	}
	if err := validateBucket(body.Bucket); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	if err := validateS3Endpoint(body.Endpoint); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	if body.Region == "" {
		body.Region = "us-east-1"
	}
	if !regionRe.MatchString(body.Region) {
		writeError(w, r, http.StatusBadRequest, "validation", "invalid region (example: us-east-1, eu-central-1, or auto for Cloudflare R2)")
		return
	}
	if !validS3Key(body.AccessKey) || !validS3Key(body.SecretKey) {
		writeError(w, r, http.StatusBadRequest, "validation", "access_key and secret_key are required (no spaces)")
		return
	}
	ownerID, ok := a.resolveOwner(w, r, body.OwnerID)
	if !ok {
		return
	}
	accessEncrypted, err := encryptSecret(body.AccessKey)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
		return
	}
	secretEncrypted, err := encryptSecret(body.SecretKey)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
		return
	}
	res := a.store.CreateResource("backup_destinations", Resource{
		OrganizationID: orgForCreate(actor, body.OrganizationID), OwnerID: ownerID,
		Fields: map[string]any{
			"name": body.Name, "type": "s3", "endpoint": body.Endpoint, "bucket": body.Bucket,
			"region": body.Region, "status": "active",
			"access_key_secret_encrypted": accessEncrypted,
			"secret_key_secret_encrypted": secretEncrypted,
		},
	})
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicDestinationResource(res),
		"note": "Keys are encrypted at rest (AES-256-GCM) and never shown again. Uploads use rclone or the aws CLI on the server; if neither is installed the upload endpoint returns an honest 501."})
}

func (a *app) handleGetBackupDestination(w http.ResponseWriter, r *http.Request) {
	if res, ok := a.resourceForActor(w, r, "backup_destinations", r.PathValue("id")); ok {
		writeJSON(w, http.StatusOK, map[string]any{"data": publicDestinationResource(*res)})
	}
}

func (a *app) handlePatchBackupDestination(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "backup_destinations", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		Name      *string `json:"name"`
		Endpoint  *string `json:"endpoint"`
		Bucket    *string `json:"bucket"`
		Region    *string `json:"region"`
		AccessKey *string `json:"access_key"`
		SecretKey *string `json:"secret_key"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	fields := map[string]any{}
	if body.Name != nil {
		if strings.TrimSpace(*body.Name) == "" || len(*body.Name) > 80 {
			writeError(w, r, http.StatusBadRequest, "validation", "name is required (max 80 chars)")
			return
		}
		fields["name"] = strings.TrimSpace(*body.Name)
	}
	if body.Endpoint != nil {
		endpoint := strings.TrimSpace(*body.Endpoint)
		if err := validateS3Endpoint(endpoint); err != nil {
			writeError(w, r, http.StatusBadRequest, "validation", err.Error())
			return
		}
		fields["endpoint"] = endpoint
	}
	if body.Bucket != nil {
		bucket := strings.ToLower(strings.TrimSpace(*body.Bucket))
		if err := validateBucket(bucket); err != nil {
			writeError(w, r, http.StatusBadRequest, "validation", err.Error())
			return
		}
		fields["bucket"] = bucket
	}
	if body.Region != nil {
		region := strings.ToLower(strings.TrimSpace(*body.Region))
		if !regionRe.MatchString(region) {
			writeError(w, r, http.StatusBadRequest, "validation", "invalid region (example: us-east-1)")
			return
		}
		fields["region"] = region
	}
	if body.AccessKey != nil && *body.AccessKey != "" {
		if !validS3Key(*body.AccessKey) {
			writeError(w, r, http.StatusBadRequest, "validation", "access_key must not contain spaces")
			return
		}
		encrypted, err := encryptSecret(*body.AccessKey)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
			return
		}
		fields["access_key_secret_encrypted"] = encrypted
	}
	if body.SecretKey != nil && *body.SecretKey != "" {
		if !validS3Key(*body.SecretKey) {
			writeError(w, r, http.StatusBadRequest, "validation", "secret_key must not contain spaces")
			return
		}
		encrypted, err := encryptSecret(*body.SecretKey)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
			return
		}
		fields["secret_key_secret_encrypted"] = encrypted
	}
	updated, _ := a.store.UpdateResource("backup_destinations", res.ID, fields)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicDestinationResource(*updated)})
}

func (a *app) handleDeleteBackupDestination(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "backup_destinations", r.PathValue("id"))
	if !ok {
		return
	}
	a.store.DeleteResource("backup_destinations", res.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true,
		"message": "Backup destination deleted; already-uploaded backups stay in the bucket"})
}

// uploadBackupWithDestination decrypts destination keys and uploads.
func (a *app) uploadBackupWithDestination(ctx context.Context, dest Resource, path string) (string, error) {
	accessKey, err := decryptSecret(fieldStr(dest, "access_key_secret_encrypted"))
	if err != nil {
		return "", fmt.Errorf("stored access key cannot be decrypted: %w", err)
	}
	secretKey, err := decryptSecret(fieldStr(dest, "secret_key_secret_encrypted"))
	if err != nil {
		return "", fmt.Errorf("stored secret key cannot be decrypted: %w", err)
	}
	return a.prov.UploadBackupToS3(ctx, S3Destination{
		Endpoint: fieldStr(dest, "endpoint"), Bucket: fieldStr(dest, "bucket"),
		Region: fieldStr(dest, "region"), AccessKey: accessKey, SecretKey: secretKey,
	}, path)
}

func (a *app) handleUploadBackup(w http.ResponseWriter, r *http.Request) {
	backup, ok := a.resourceForActor(w, r, "backups", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		DestinationID string `json:"destination_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.DestinationID == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "destination_id is required")
		return
	}
	dest, ok := a.resourceForActor(w, r, "backup_destinations", body.DestinationID)
	if !ok {
		return
	}
	if a.prov == nil {
		demoModeError(w, r, "Uploading a backup")
		return
	}
	path := fieldStr(*backup, "path")
	if path == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "backup record has no file path (demo record?)")
		return
	}
	tool, err := a.uploadBackupWithDestination(r.Context(), *dest, path)
	if err != nil {
		if errors.Is(err, errNoUploader) {
			writeError(w, r, http.StatusNotImplemented, "uploader_missing", err.Error())
			return
		}
		a.job(backup.OrganizationID, "backup.upload", fieldStr(*backup, "target"), "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "upload_failed", err.Error())
		return
	}
	updated, _ := a.store.UpdateResource("backups", backup.ID, map[string]any{
		"destination": "s3", "destination_id": dest.ID, "upload_tool": tool,
		"uploaded_at": time.Now().UTC().Format(time.RFC3339)})
	job := a.job(backup.OrganizationID, "backup.upload", fieldStr(*backup, "target"), "succeeded",
		"Backup uploaded to s3://"+fieldStr(*dest, "bucket")+" via "+tool)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated), "job": job,
		"note": "Uploaded to bucket " + fieldStr(*dest, "bucket") + " via " + tool + ". The local copy is kept."})
}

func (a *app) handleEncryptBackup(w http.ResponseWriter, r *http.Request) {
	backup, ok := a.resourceForActor(w, r, "backups", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		Passphrase string `json:"passphrase"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if len(body.Passphrase) < 8 || strings.ContainsAny(body.Passphrase, "\n\r\x00") {
		writeError(w, r, http.StatusBadRequest, "validation", "passphrase must be at least 8 characters — store it safely, it cannot be recovered")
		return
	}
	if a.prov == nil {
		demoModeError(w, r, "Encrypting a backup")
		return
	}
	path := fieldStr(*backup, "path")
	if path == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "backup record has no file path (demo record?)")
		return
	}
	encPath, size, err := a.prov.EncryptBackupFile(r.Context(), path, body.Passphrase)
	if err != nil {
		if strings.Contains(err.Error(), "openssl is not installed") {
			writeError(w, r, http.StatusNotImplemented, "openssl_missing", err.Error())
			return
		}
		a.job(backup.OrganizationID, "backup.encrypt", fieldStr(*backup, "target"), "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "encrypt_failed", err.Error())
		return
	}
	res := a.store.CreateResource("backups", Resource{
		OrganizationID: backup.OrganizationID, OwnerID: backup.OwnerID,
		Fields: map[string]any{
			"target": fieldStr(*backup, "target"), "website_id": fieldStr(*backup, "website_id"),
			"kind": "encrypted", "encrypted": true, "source_backup_id": backup.ID,
			"path": encPath, "filename": filepath.Base(encPath),
			"size_bytes": size, "size_mb": size / (1024 * 1024), "status": "completed",
			"destination": "local",
		},
	})
	job := a.job(backup.OrganizationID, "backup.encrypt", fieldStr(*backup, "target"), "succeeded",
		"Encrypted backup created: "+filepath.Base(encPath))
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(res), "job": job,
		"decrypt_hint": "openssl enc -d -aes-256-cbc -pbkdf2 -in " + filepath.Base(encPath) + " -out backup.tar.gz  (openssl will ask for your passphrase)",
		"note":         "The original unencrypted backup is kept — delete it if you only want the encrypted copy. The passphrase is not stored anywhere."})
}
