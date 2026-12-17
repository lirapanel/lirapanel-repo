// SPDX-License-Identifier: AGPL-3.0-only
package main

// Queue/background workers: named systemd units
// (lirapanel-worker-<slug>.service) running an allowlisted preset in a
// validated working directory. Reuses the app machinery: encrypted env
// (encryptAppEnv), resource limits (appLimits), systemd env quoting,
// owner-scoped resources, demo-mode records.
//
// Presets only — a free-form shell command is never accepted:
//   laravel-queue  php artisan queue:work
//   node-worker    node worker.js
//   python-worker  python worker.py
//
// Working directory must be absolute and under the web root
// (LIRA_WEB_ROOT), the app root (LIRA_APP_ROOT) or an extra root from
// LIRA_WORKER_ROOTS (colon-separated). Symlinks are resolved before
// the containment check so a symlinked dir cannot escape the roots.
//
// Endpoints:
//   POST   /api/v1/workers
//   GET    /api/v1/workers
//   GET    /api/v1/workers/{id}
//   DELETE /api/v1/workers/{id}
//   POST   /api/v1/workers/{id}/restart
//   GET    /api/v1/workers/{id}/logs

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type workerPreset struct {
	ID    string
	Label string
}

var workerPresets = []workerPreset{
	{"laravel-queue", "php artisan queue:work"},
	{"node-worker", "node worker.js"},
	{"python-worker", "python worker.py"},
}

// resolveWorkerPreset accepts a preset id or its exact label. Anything
// else (including shell syntax) is rejected.
func resolveWorkerPreset(preset string) (workerPreset, error) {
	preset = strings.TrimSpace(preset)
	for _, wp := range workerPresets {
		if wp.ID == preset || wp.Label == preset {
			return wp, nil
		}
	}
	var allowed []string
	for _, wp := range workerPresets {
		allowed = append(allowed, wp.ID+" ("+wp.Label+")")
	}
	return workerPreset{}, fmt.Errorf("preset must be one of the allowlisted worker presets: %s — free-form shell commands are not allowed", strings.Join(allowed, ", "))
}

func workerPresetLabel(id string) string {
	for _, wp := range workerPresets {
		if wp.ID == id {
			return wp.Label
		}
	}
	return id
}

// workerRoots lists directories a worker working_dir may live under.
func (p *Provisioner) workerRoots() []string {
	roots := []string{p.cfg.WebRoot, p.v6().AppRoot}
	for _, extra := range filepath.SplitList(getenv("LIRA_WORKER_ROOTS")) {
		if strings.TrimSpace(extra) != "" {
			roots = append(roots, extra)
		}
	}
	return roots
}

// validateWorkerWorkingDir checks containment under an allowed root.
// When mustExist is set (real provisioning) the directory must exist.
func (p *Provisioner) validateWorkerWorkingDir(dir string, mustExist bool) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" || !filepath.IsAbs(dir) || strings.ContainsAny(dir, "\n\r\x00") {
		return "", fmt.Errorf("working_dir must be an absolute path under the web root (%s), the app root (%s) or LIRA_WORKER_ROOTS", p.cfg.WebRoot, p.v6().AppRoot)
	}
	clean := filepath.Clean(dir)
	resolved := clean
	if r, err := filepath.EvalSymlinks(clean); err == nil {
		resolved = r
	} else if mustExist {
		return "", fmt.Errorf("working_dir %s does not exist on this server — create/deploy the site or app first", clean)
	}
	if mustExist {
		if st, err := os.Stat(resolved); err != nil || !st.IsDir() {
			return "", fmt.Errorf("working_dir %s is not a directory", clean)
		}
	}
	for _, root := range p.workerRoots() {
		rootClean := filepath.Clean(root)
		if r, err := filepath.EvalSymlinks(rootClean); err == nil {
			rootClean = r
		}
		// Strictly under a root: the root itself would give the unit
		// write access to every site/app (ReadWritePaths).
		if strings.HasPrefix(resolved, rootClean+string(os.PathSeparator)) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("working_dir %s is outside the allowed roots (web root %s, app root %s, LIRA_WORKER_ROOTS)", clean, p.cfg.WebRoot, p.v6().AppRoot)
}

type WorkerSpec struct {
	Slug       string
	Name       string
	Preset     string // preset id
	WorkingDir string
	Env        map[string]string
	CPUPercent int
	MemoryMB   int
	TasksMax   int
}

func (p *Provisioner) workerUnitName(slug string) string {
	return "lirapanel-worker-" + slug + ".service"
}
func (p *Provisioner) workerUnitPath(slug string) string {
	return filepath.Join(p.v6().SystemdDir, p.workerUnitName(slug))
}
func (p *Provisioner) workerLogPath(slug string) string {
	return filepath.Join(p.v6().AppLogDir, "worker-"+slug+".log")
}

func (p *Provisioner) workerExecStart(spec WorkerSpec) (string, error) {
	cfg := p.v6()
	switch spec.Preset {
	case "laravel-queue":
		return absBin(cfg.PHPBin) + " artisan queue:work --sleep=3 --tries=3 --timeout=90", nil
	case "node-worker":
		return absBin(cfg.NodeBin) + " worker.js", nil
	case "python-worker":
		return absBin(cfg.PythonBin) + " worker.py", nil
	}
	return "", fmt.Errorf("unknown worker preset %q", spec.Preset)
}

func (p *Provisioner) workerUnit(spec WorkerSpec) (string, error) {
	cfg := p.v6()
	execStart, err := p.workerExecStart(spec)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# Managed by LiraPanel — do not edit manually (regenerated from the panel).\n")
	fmt.Fprintf(&b, "[Unit]\nDescription=LiraPanel worker %s (%s)\nAfter=network.target\n\n", spec.Slug, workerPresetLabel(spec.Preset))
	b.WriteString("[Service]\nType=simple\n")
	fmt.Fprintf(&b, "User=%s\n", cfg.WebUser)
	fmt.Fprintf(&b, "WorkingDirectory=%s\n", spec.WorkingDir)
	fmt.Fprintf(&b, "ExecStart=%s\n", execStart)
	// Queue workers must come back after crashes and deploys.
	b.WriteString("Restart=always\nRestartSec=5\n")
	fmt.Fprintf(&b, "StandardOutput=append:%s\nStandardError=append:%s\n", p.workerLogPath(spec.Slug), p.workerLogPath(spec.Slug))
	for _, k := range sortedKeys(spec.Env) {
		b.WriteString(systemdEnvLine(k, spec.Env[k]) + "\n")
	}
	b.WriteString("NoNewPrivileges=true\nPrivateTmp=true\nProtectSystem=strict\nProtectHome=true\n")
	fmt.Fprintf(&b, "ReadWritePaths=%s %s\n", spec.WorkingDir, cfg.AppLogDir)
	b.WriteString("CapabilityBoundingSet=\nLockPersonality=true\nRestrictSUIDSGID=true\n")
	cpu, mem, tasks := spec.CPUPercent, spec.MemoryMB, spec.TasksMax
	if cpu <= 0 {
		cpu = 100
	}
	if mem <= 0 {
		mem = 512
	}
	if tasks <= 0 {
		tasks = 128
	}
	fmt.Fprintf(&b, "CPUQuota=%d%%\nMemoryMax=%dM\nTasksMax=%d\n", cpu, mem, tasks)
	b.WriteString("\n[Install]\nWantedBy=multi-user.target\n")
	return b.String(), nil
}

// ProvisionWorker validates and writes the unit (0640: env values),
// then enables/starts it unless SkipServiceOps.
func (p *Provisioner) ProvisionWorker(ctx context.Context, spec WorkerSpec) error {
	if !validAppSlug(spec.Slug) {
		return fmt.Errorf("invalid worker slug %q", spec.Slug)
	}
	if _, err := resolveWorkerPreset(spec.Preset); err != nil {
		return err
	}
	if err := validateAppEnv(spec.Env); err != nil {
		return err
	}
	workDir, err := p.validateWorkerWorkingDir(spec.WorkingDir, true)
	if err != nil {
		return err
	}
	spec.WorkingDir = workDir
	if err := os.MkdirAll(p.v6().AppLogDir, 0o755); err != nil {
		return err
	}
	unit, err := p.workerUnit(spec)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(p.workerUnitPath(spec.Slug), []byte(unit), 0o640); err != nil {
		return err
	}
	p.chownWeb(p.v6().AppLogDir)
	if !p.cfg.SkipServiceOps {
		if _, err := p.run(ctx, "", p.cfg.SystemctlBin, "daemon-reload"); err != nil {
			return err
		}
		if _, err := p.run(ctx, "", p.cfg.SystemctlBin, "enable", "--now", p.workerUnitName(spec.Slug)); err != nil {
			return fmt.Errorf("starting worker service failed (check the worker logs): %w", err)
		}
	}
	return nil
}

// RestartWorker restarts the unit. Explicit user action, so it runs
// even when SkipServiceOps is set (tests stub systemctl) — same rule
// as RestartApp.
func (p *Provisioner) RestartWorker(ctx context.Context, slug string) error {
	if !validAppSlug(slug) {
		return fmt.Errorf("invalid worker slug %q", slug)
	}
	if !p.cfg.SkipServiceOps {
		_, _ = p.run(ctx, "", p.cfg.SystemctlBin, "daemon-reload")
	}
	_, err := p.run(ctx, "", p.cfg.SystemctlBin, "restart", p.workerUnitName(slug))
	return err
}

func (p *Provisioner) WorkerLogTail(slug string, lines int) (string, error) {
	if !validAppSlug(slug) {
		return "", fmt.Errorf("invalid worker slug %q", slug)
	}
	if lines < 1 || lines > 1000 {
		lines = 200
	}
	data, err := os.ReadFile(p.workerLogPath(slug))
	if os.IsNotExist(err) {
		return "(no log file yet — the worker has not written any output)", nil
	}
	if err != nil {
		return "", err
	}
	return tailLinesText(tailText(string(data), 512*1024), lines), nil
}

// DeleteWorkerFiles disables/removes the unit. Working dir and log are
// kept (they belong to the site/app).
func (p *Provisioner) DeleteWorkerFiles(ctx context.Context, slug string) error {
	if !validAppSlug(slug) {
		return fmt.Errorf("invalid worker slug %q", slug)
	}
	if !p.cfg.SkipServiceOps {
		_, _ = p.run(ctx, "", p.cfg.SystemctlBin, "disable", "--now", p.workerUnitName(slug))
	}
	_ = os.Remove(p.workerUnitPath(slug))
	if !p.cfg.SkipServiceOps {
		_, _ = p.run(ctx, "", p.cfg.SystemctlBin, "daemon-reload")
	}
	return nil
}

// --- HTTP handlers ------------------------------------------------------------

func (a *app) registerWorkerRoutes(mux *http.ServeMux, auth func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /api/v1/workers", auth(a.handleCreateWorker))
	mux.HandleFunc("GET /api/v1/workers", auth(a.handleListWorkers))
	mux.HandleFunc("GET /api/v1/workers/{id}", auth(a.handleGetWorker))
	mux.HandleFunc("DELETE /api/v1/workers/{id}", auth(a.handleDeleteWorker))
	mux.HandleFunc("POST /api/v1/workers/{id}/restart", auth(a.handleRestartWorker))
	mux.HandleFunc("GET /api/v1/workers/{id}/logs", auth(a.handleWorkerLogs))
}

// publicWorkerResource strips the encrypted env blob; only env key
// names are ever returned (same rule as apps).
func publicWorkerResource(r Resource) Resource {
	out := publicResource(r)
	delete(out.Fields, "env_secret_encrypted")
	out.Fields["env_keys"] = fieldStrSlice(r, "env_keys")
	if _, ok := out.Fields["command"]; !ok {
		out.Fields["command"] = workerPresetLabel(fieldStr(r, "preset"))
	}
	return out
}

func (a *app) handleListWorkers(w http.ResponseWriter, r *http.Request) {
	listResponse(w, r, visibleV6(userFrom(r.Context()), a, "workers", publicWorkerResource))
}

func (a *app) handleCreateWorker(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Name           string            `json:"name"`
		Slug           string            `json:"slug"`
		Preset         string            `json:"preset"`
		StartPreset    string            `json:"start_preset"` // alias
		WorkingDir     string            `json:"working_dir"`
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
	if body.Name == "" || len(body.Name) > 80 || strings.ContainsAny(body.Name, "\n\r") {
		writeError(w, r, http.StatusBadRequest, "validation", "name is required (max 80 chars)")
		return
	}
	if body.Preset == "" {
		body.Preset = body.StartPreset
	}
	preset, err := resolveWorkerPreset(body.Preset)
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
	for _, existing := range a.store.Resources("workers") {
		if fieldStr(existing, "slug") == slug {
			writeError(w, r, http.StatusConflict, "conflict", "a worker with slug "+slug+" already exists — choose a different name")
			return
		}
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
	// Validate the working dir even in demo mode (path rules only;
	// existence is required when really provisioning).
	prov := a.prov
	if prov == nil {
		prov = NewProvisioner(provConfigFromEnv())
	}
	workDir, err := prov.validateWorkerWorkingDir(body.WorkingDir, a.prov != nil)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	envEncrypted, err := encryptAppEnv(body.Env)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
		return
	}
	status, provisioning := "demo", "skipped (demo mode): record only, no systemd unit created"
	unit := "lirapanel-worker-" + slug + ".service"
	if a.prov != nil {
		spec := WorkerSpec{Slug: slug, Name: body.Name, Preset: preset.ID,
			WorkingDir: workDir, Env: body.Env,
			CPUPercent: cpuLim, MemoryMB: memLim, TasksMax: tasksLim}
		if err := a.prov.ProvisionWorker(r.Context(), spec); err != nil {
			a.job(orgForCreate(actor, body.OrganizationID), "worker.create", slug, "failed", err.Error())
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
		status, provisioning = "active", "systemd unit "+unit+" created (Restart=always)"
	}
	res := a.store.CreateResource("workers", Resource{
		OrganizationID: orgForCreate(actor, body.OrganizationID), OwnerID: ownerID,
		Fields: map[string]any{
			"name": body.Name, "slug": slug, "preset": preset.ID, "command": preset.Label,
			"working_dir": workDir, "env_keys": sortedKeys(body.Env),
			"env_secret_encrypted": envEncrypted,
			"status":               status, "provisioning": provisioning, "unit": unit,
			"cpu_percent": cpuLim, "memory_mb": memLim, "tasks_max": tasksLim,
		},
	})
	job := a.job(res.OrganizationID, "worker.create", slug, "succeeded", provisioning)
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicWorkerResource(res), "job": job,
		"note": "One process per worker; create another worker (different name) for a second queue/process. Restart the worker after deploying new code."})
}

func (a *app) handleGetWorker(w http.ResponseWriter, r *http.Request) {
	if res, ok := a.resourceForActor(w, r, "workers", r.PathValue("id")); ok {
		writeJSON(w, http.StatusOK, map[string]any{"data": publicWorkerResource(*res)})
	}
}

func (a *app) handleDeleteWorker(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "workers", r.PathValue("id"))
	if !ok {
		return
	}
	slug := fieldStr(*res, "slug")
	if a.prov != nil {
		if err := a.prov.DeleteWorkerFiles(r.Context(), slug); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
	}
	a.store.DeleteResource("workers", res.ID)
	msg := "Worker removed; systemd unit deleted, working directory and log kept"
	if a.prov == nil {
		msg = "Worker record deleted (demo mode: nothing was provisioned)"
	}
	job := a.job(res.OrganizationID, "worker.delete", slug, "succeeded", msg)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg, "job": job})
}

func (a *app) handleRestartWorker(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "workers", r.PathValue("id"))
	if !ok {
		return
	}
	if a.prov == nil {
		demoModeError(w, r, "Restarting a worker")
		return
	}
	if err := a.prov.RestartWorker(r.Context(), fieldStr(*res, "slug")); err != nil {
		a.job(res.OrganizationID, "worker.restart", fieldStr(*res, "slug"), "failed", err.Error())
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	updated, _ := a.store.UpdateResource("workers", res.ID, map[string]any{
		"status": "active", "last_restart_at": time.Now().UTC().Format(time.RFC3339)})
	job := a.job(res.OrganizationID, "worker.restart", fieldStr(*res, "slug"), "succeeded", "Worker service restarted")
	writeJSON(w, http.StatusOK, map[string]any{"data": publicWorkerResource(*updated), "job": job})
}

func (a *app) handleWorkerLogs(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "workers", r.PathValue("id"))
	if !ok {
		return
	}
	tail := 200
	if v, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil && v > 0 {
		tail = v
	}
	if a.prov == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"worker_id": res.ID, "slug": fieldStr(*res, "slug"), "logs": "",
			"note": "Demo mode: no worker process is running, so there are no logs."}})
		return
	}
	logs, err := a.prov.WorkerLogTail(fieldStr(*res, "slug"), tail)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"worker_id": res.ID, "slug": fieldStr(*res, "slug"), "logs": logs}})
}
