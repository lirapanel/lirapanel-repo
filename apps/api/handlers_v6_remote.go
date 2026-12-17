// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.6.0 part B endpoints: signed remote-agent job queue, agent client
// certificates and plugins. Register with a.registerV6RemoteRoutes(mux)
// from routes() in main.go. Design + honest limits:
// docs/MTLS-REMOTE-AGENTS.md.
//
// Remote jobs: an admin queues an allowlisted command for an enrolled
// remote server; the agent polls with its enrollment token, verifies the
// HMAC-SHA256 signature (per-server job secret), expiry and nonce, runs
// the typed command (never a shell) and posts the result back.

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// registerV6RemoteRoutes registers every v0.6.0 part B route.
func (a *app) registerV6RemoteRoutes(mux *http.ServeMux) {
	admin := a.requireRole(RoleSuperAdmin)

	// Remote job queue (admin creates; agent polls/results by token).
	mux.HandleFunc("POST /api/v1/servers/{id}/remote-jobs", admin(a.handleCreateRemoteJob))
	mux.HandleFunc("GET /api/v1/servers/{id}/remote-jobs", admin(a.handleListRemoteJobs))
	mux.HandleFunc("GET /api/v1/remote-jobs/{id}", admin(a.handleGetRemoteJob))
	mux.HandleFunc("POST /api/v1/servers/{id}/job-secret", admin(a.handleRotateJobSecret))
	mux.HandleFunc("POST /api/v1/agent/jobs/poll", a.handleAgentJobPoll)
	mux.HandleFunc("POST /api/v1/agent/jobs/{id}/result", a.handleAgentJobResult)

	// Agent client certificate (panel CA signs the agent CSR).
	mux.HandleFunc("POST /api/v1/servers/{id}/certificate", admin(a.handleIssueAgentCertificate))

	// Plugins (admin manages; plugin tokens read via plugin-api).
	mux.HandleFunc("GET /api/v1/plugins", admin(a.handleListPlugins))
	mux.HandleFunc("POST /api/v1/plugins/install", admin(a.handleInstallPlugin))
	mux.HandleFunc("POST /api/v1/plugins/{id}/enable", admin(a.handleSetPluginEnabled(true)))
	mux.HandleFunc("POST /api/v1/plugins/{id}/disable", admin(a.handleSetPluginEnabled(false)))
	mux.HandleFunc("DELETE /api/v1/plugins/{id}", admin(a.handleDeletePlugin))
	mux.HandleFunc("POST /api/v1/plugins/{id}/token", admin(a.handleCreatePluginToken))
	mux.HandleFunc("GET /api/v1/plugin-api/status", a.handlePluginAPIStatus)
	mux.HandleFunc("GET /api/v1/plugin-api/websites", a.handlePluginAPIWebsites)
	mux.HandleFunc("GET /api/v1/plugin-api/monitoring", a.handlePluginAPIMonitoring)
}

// --- shared helpers -----------------------------------------------------------

// remoteServerForAdmin resolves {id} and requires a remote server.
func (a *app) remoteServerForAdmin(w http.ResponseWriter, r *http.Request) (*Server, bool) {
	srv, ok := a.serverForUser(w, r)
	if !ok {
		return nil, false
	}
	if srv.Kind != "remote" {
		writeError(w, r, http.StatusBadRequest, "validation",
			"This server is not a remote server; register it via POST /api/v1/servers/remote first")
		return nil, false
	}
	return srv, true
}

// agentFromToken authenticates an agent by enrollment token, exactly like
// the heartbeat handler: Bearer (or X-Agent-Token), SHA-256 hash,
// constant-time compare. The panel stores only the hash.
func (a *app) agentFromToken(w http.ResponseWriter, r *http.Request) (*Server, bool) {
	token := bearerToken(r)
	if token == "" {
		token = r.Header.Get("X-Agent-Token")
	}
	if token == "" {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "Missing agent token")
		return nil, false
	}
	got := hashToken(token)
	for _, srv := range a.store.Servers() {
		if srv.EnrollmentTokenHash != "" &&
			subtle.ConstantTimeCompare([]byte(got), []byte(srv.EnrollmentTokenHash)) == 1 {
			match := srv
			return &match, true
		}
	}
	writeError(w, r, http.StatusUnauthorized, "unauthorized", "Invalid agent token")
	return nil, false
}

// expireRemoteJobs marks queued/dispatched/running jobs past their expiry
// as expired. Returns how many changed. Caller holds v6Mu when racing
// matters (poll/result); list/get call it under the same lock.
func (a *app) expireRemoteJobs(serverID string, now time.Time) int {
	changed := 0
	for _, job := range a.store.Resources("remote_jobs") {
		if serverID != "" && fieldStr(job, "server_id") != serverID {
			continue
		}
		switch fieldStr(job, "status") {
		case "queued", "dispatched", "running":
		default:
			continue
		}
		if exp, err := time.Parse(time.RFC3339, fieldStr(job, "expires_at")); err == nil && now.After(exp) {
			_, _ = a.store.UpdateResource("remote_jobs", job.ID, map[string]any{
				"status": "expired", "completed_at": now.Format(time.RFC3339),
			})
			changed++
		}
	}
	return changed
}

// publicRemoteJob is the admin/agent view of a job. The nonce is included
// (the agent must echo it); no secret material is ever in the record.
func publicRemoteJob(job Resource) map[string]any {
	out := map[string]any{
		"id":         job.ID,
		"server_id":  fieldStr(job, "server_id"),
		"command":    fieldStr(job, "command"),
		"args":       argsFromField(job),
		"status":     fieldStr(job, "status"),
		"nonce":      fieldStr(job, "nonce"),
		"expires_at": fieldStr(job, "expires_at"),
		"created_by": fieldStr(job, "created_by"),
		"created_at": job.CreatedAt.Format(time.RFC3339),
		"updated_at": job.UpdatedAt.Format(time.RFC3339),
	}
	for _, key := range []string{"dispatched_at", "completed_at", "message"} {
		if v := fieldStr(job, key); v != "" {
			out[key] = v
		}
	}
	if result, ok := job.Fields["result"]; ok && result != nil {
		out["result"] = result
	}
	return out
}

// --- remote jobs: admin side --------------------------------------------------

func (a *app) handleCreateRemoteJob(w http.ResponseWriter, r *http.Request) {
	srv, ok := a.remoteServerForAdmin(w, r)
	if !ok {
		return
	}
	if !srv.Enrolled || srv.EnrollmentTokenHash == "" {
		writeError(w, r, http.StatusConflict, "not_enrolled",
			"Server has not enrolled yet; wait for its first agent heartbeat before queueing jobs")
		return
	}
	var body struct {
		Command string            `json:"command"`
		Args    map[string]string `json:"args"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Args == nil {
		body.Args = map[string]string{}
	}
	if err := validateRemoteJobArgs(body.Command, body.Args); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	actor := userFrom(r.Context())

	v6Mu.Lock()
	secret, created, err := a.ensureJobSecret(srv)
	if err != nil {
		v6Mu.Unlock()
		writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
		return
	}
	now := time.Now().UTC()
	job := a.store.CreateResource("remote_jobs", Resource{
		OrganizationID: srv.OrganizationID,
		OwnerID:        actor.ID,
		Fields: map[string]any{
			"server_id":  srv.ID,
			"command":    body.Command,
			"args":       argsToField(body.Args),
			"status":     "queued",
			"nonce":      randomHex(16),
			"expires_at": now.Add(remoteJobTTL).Format(time.RFC3339),
			"created_by": actor.ID,
		},
	})
	v6Mu.Unlock()

	resp := map[string]any{
		"data": publicRemoteJob(job),
		"message": fmt.Sprintf("Job queued for %s; it expires in %d minutes if the agent does not poll.",
			srv.Hostname, int(remoteJobTTL.Minutes())),
	}
	if created {
		// Shown once: the panel stores the secret only encrypted and
		// cannot display it again. Rotate via POST .../job-secret.
		resp["job_secret"] = secret
		resp["job_secret_instructions"] = "A job secret was generated for this server and is shown only once. " +
			"Set it on the agent as LIRA_JOB_SECRET before it polls, or jobs will fail signature verification."
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (a *app) handleListRemoteJobs(w http.ResponseWriter, r *http.Request) {
	srv, ok := a.remoteServerForAdmin(w, r)
	if !ok {
		return
	}
	v6Mu.Lock()
	a.expireRemoteJobs(srv.ID, time.Now().UTC())
	v6Mu.Unlock()
	var out []map[string]any
	for _, job := range a.store.Resources("remote_jobs") {
		if fieldStr(job, "server_id") == srv.ID {
			out = append(out, publicRemoteJob(job))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["created_at"].(string) > out[j]["created_at"].(string)
	})
	if out == nil {
		out = []map[string]any{}
	}
	listResponse(w, r, out)
}

func (a *app) handleGetRemoteJob(w http.ResponseWriter, r *http.Request) {
	v6Mu.Lock()
	a.expireRemoteJobs("", time.Now().UTC())
	v6Mu.Unlock()
	job, ok := a.store.Resource("remote_jobs", r.PathValue("id"))
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "Remote job not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": publicRemoteJob(*job)})
}

// handleRotateJobSecret generates (or rotates) the per-server job secret
// and returns it ONCE for the admin to put in the agent environment as
// LIRA_JOB_SECRET. The panel keeps only an encrypted copy for signing.
func (a *app) handleRotateJobSecret(w http.ResponseWriter, r *http.Request) {
	srv, ok := a.remoteServerForAdmin(w, r)
	if !ok {
		return
	}
	v6Mu.Lock()
	secret, err := a.rotateJobSecret(srv)
	v6Mu.Unlock()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"job_secret": secret,
		"message": "Job secret generated and shown only once. Set LIRA_JOB_SECRET to this value on the agent " +
			"(and restart it) before it polls; jobs signed with the old secret will be rejected by the agent.",
	})
}

// --- remote jobs: agent side --------------------------------------------------

// handleAgentJobPoll returns the oldest queued, unexpired job for the
// authenticated server, HMAC-signed, and marks it dispatched. Expired
// jobs are marked expired and never dispatched. No job => data: null.
func (a *app) handleAgentJobPoll(w http.ResponseWriter, r *http.Request) {
	srv, ok := a.agentFromToken(w, r)
	if !ok {
		return
	}
	v6Mu.Lock()
	defer v6Mu.Unlock()
	now := time.Now().UTC()
	a.expireRemoteJobs(srv.ID, now)

	var next *Resource
	for _, job := range a.store.Resources("remote_jobs") {
		if fieldStr(job, "server_id") != srv.ID || fieldStr(job, "status") != "queued" {
			continue
		}
		if next == nil || job.CreatedAt.Before(next.CreatedAt) {
			candidate := job
			next = &candidate
		}
	}
	if next == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": nil, "job": nil})
		return
	}
	secret, found, err := a.jobSecret(srv.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
		return
	}
	if !found {
		writeError(w, r, http.StatusConflict, "job_secret_missing",
			"No job secret exists for this server; an admin must generate one (POST /api/v1/servers/{id}/job-secret)")
		return
	}
	updated, _ := a.store.UpdateResource("remote_jobs", next.ID, map[string]any{
		"status": "dispatched", "dispatched_at": now.Format(time.RFC3339),
	})
	payload := publicRemoteJob(*updated)
	payload["signature"] = signRemoteJob(secret, updated.ID,
		fieldStr(*updated, "command"), argsFromField(*updated),
		fieldStr(*updated, "nonce"), fieldStr(*updated, "expires_at"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": payload, "job": payload})
}

// handleAgentJobResult records the agent's result. Checks, in order:
// token owns the job, job not already completed (replay => 409), job not
// expired (=> 410, marked expired), nonce matches. A "running" status
// update is accepted once from dispatched; succeeded/failed are final.
func (a *app) handleAgentJobResult(w http.ResponseWriter, r *http.Request) {
	srv, ok := a.agentFromToken(w, r)
	if !ok {
		return
	}
	var body struct {
		Nonce   string `json:"nonce"`
		Status  string `json:"status"` // running, succeeded, failed
		Message string `json:"message"`
		Result  any    `json:"result"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Status != "running" && body.Status != "succeeded" && body.Status != "failed" {
		writeError(w, r, http.StatusBadRequest, "validation",
			"status must be running, succeeded or failed")
		return
	}
	if len(body.Message) > 2000 {
		body.Message = body.Message[:2000]
	}

	v6Mu.Lock()
	defer v6Mu.Unlock()
	job, found := a.store.Resource("remote_jobs", r.PathValue("id"))
	if !found || fieldStr(*job, "server_id") != srv.ID {
		writeError(w, r, http.StatusNotFound, "not_found", "Remote job not found for this server")
		return
	}
	now := time.Now().UTC()
	status := fieldStr(*job, "status")
	switch status {
	case "succeeded", "failed":
		writeError(w, r, http.StatusConflict, "already_completed",
			"This job already has a final result; replayed results are rejected")
		return
	case "expired":
		writeError(w, r, http.StatusGone, "job_expired", "This job expired before its result arrived")
		return
	case "queued":
		writeError(w, r, http.StatusConflict, "not_dispatched",
			"This job has not been dispatched; poll for it first")
		return
	}
	if exp, err := time.Parse(time.RFC3339, fieldStr(*job, "expires_at")); err == nil && now.After(exp) {
		_, _ = a.store.UpdateResource("remote_jobs", job.ID, map[string]any{
			"status": "expired", "completed_at": now.Format(time.RFC3339),
		})
		writeError(w, r, http.StatusGone, "job_expired", "This job expired before its result arrived")
		return
	}
	if subtle.ConstantTimeCompare([]byte(body.Nonce), []byte(fieldStr(*job, "nonce"))) != 1 {
		writeError(w, r, http.StatusBadRequest, "nonce_mismatch",
			"Result nonce does not match the dispatched job")
		return
	}
	patch := map[string]any{"status": body.Status, "message": body.Message}
	if body.Result != nil {
		patch["result"] = body.Result
	}
	if body.Status != "running" {
		patch["completed_at"] = now.Format(time.RFC3339)
	}
	updated, _ := a.store.UpdateResource("remote_jobs", job.ID, patch)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": publicRemoteJob(*updated)})
}

// --- agent client certificate -------------------------------------------------

// handleIssueAgentCertificate signs an agent CSR with the panel CA
// (generated on first use; key stored encrypted). Body is JSON
// {"csr_pem": "..."} or a raw PEM body. Returns the client certificate
// and CA certificate PEMs. NOTE: v0.6.0 does not yet enforce mTLS on the
// transport — see docs/MTLS-REMOTE-AGENTS.md.
func (a *app) handleIssueAgentCertificate(w http.ResponseWriter, r *http.Request) {
	srv, ok := a.remoteServerForAdmin(w, r)
	if !ok {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", "Cannot read request body")
		return
	}
	csrPEM := raw
	if strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
		var body struct {
			CSRPEM string `json:"csr_pem"`
		}
		if err := json.Unmarshal(raw, &body); err != nil || body.CSRPEM == "" {
			writeError(w, r, http.StatusBadRequest, "validation",
				`Send {"csr_pem": "-----BEGIN CERTIFICATE REQUEST-----..."} or a raw PEM body`)
			return
		}
		csrPEM = []byte(body.CSRPEM)
	}

	v6Mu.Lock()
	certPEM, caPEM, issued, err := a.signAgentCSR(srv, csrPEM)
	v6Mu.Unlock()
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "csr_invalid", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"data": map[string]any{
			"server_id":          srv.ID,
			"certificate_pem":    string(certPEM),
			"ca_certificate_pem": string(caPEM),
			"serial":             issued.SerialNumber.String(),
			"expires_at":         issued.NotAfter.Format(time.RFC3339),
		},
		"message": "Client certificate issued. Save certificate_pem as agent.crt and ca_certificate_pem as ca.crt " +
			"next to the agent key. mTLS transport enforcement is not active yet in v0.6.0 — " +
			"the agent still authenticates with its enrollment token + job HMAC over HTTPS.",
	})
}

// --- plugins ------------------------------------------------------------------

func publicPlugin(p Resource) map[string]any {
	return map[string]any{
		"id":                p.ID,
		"name":              fieldStr(p, "name"),
		"slug":              fieldStr(p, "slug"),
		"version":           fieldStr(p, "version"),
		"description":       fieldStr(p, "description"),
		"permissions":       permissionsFromField(p, "permissions"),
		"checksum":          fieldStr(p, "checksum"),
		"checksum_verified": fieldBool(p, "checksum_verified"),
		"signature":         fieldStr(p, "signature"),
		"enabled":           fieldBool(p, "enabled"),
		"source":            fieldStr(p, "source"),
		"installed_at":      p.CreatedAt.Format(time.RFC3339),
		"updated_at":        p.UpdatedAt.Format(time.RFC3339),
	}
}

func (a *app) pluginBySlug(slug string) (*Resource, bool) {
	for _, p := range a.store.Resources("plugins") {
		if fieldStr(p, "slug") == slug {
			rec := p
			return &rec, true
		}
	}
	return nil, false
}

func (a *app) handleListPlugins(w http.ResponseWriter, r *http.Request) {
	out := []map[string]any{}
	for _, p := range a.store.Resources("plugins") {
		out = append(out, publicPlugin(p))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["slug"].(string) < out[j]["slug"].(string)
	})
	listResponse(w, r, out)
}

// handleInstallPlugin installs a plugin from a JSON manifest plus an
// optional base64 zip. With a zip: entries are restricted to
// plugin.json/widget.html/README.md, traversal is rejected, and
// SHA-256(widget.html) must equal manifest.checksum. Without a zip the
// manifest is recorded as declared (checksum_verified=false) and only
// plugin.json is written. Plugins install disabled; an admin enables
// them explicitly. No plugin code is executed by the panel in v0.6.0.
func (a *app) handleInstallPlugin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Manifest  pluginManifest `json:"manifest"`
		ZipBase64 string         `json:"zip_base64"`
		Source    string         `json:"source"` // official | upload (default upload)
	}
	// decodeJSON caps bodies at 1 MB; a plugin zip needs more room.
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 12<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", "Invalid JSON body: "+err.Error())
		return
	}
	manifest := body.Manifest
	if err := validatePluginManifest(&manifest); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
		return
	}
	source := body.Source
	if source == "" {
		source = "upload"
	}
	if source != "official" && source != "upload" {
		writeError(w, r, http.StatusBadRequest, "validation", "source must be official or upload")
		return
	}

	files := map[string][]byte{}
	checksumVerified := false
	if body.ZipBase64 != "" {
		zipBytes, err := base64.StdEncoding.DecodeString(body.ZipBase64)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "validation", "zip_base64 is not valid base64")
			return
		}
		files, err = extractPluginZip(zipBytes)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "validation", err.Error())
			return
		}
		widget, ok := files[pluginChecksumField]
		if !ok {
			writeError(w, r, http.StatusBadRequest, "validation",
				"plugin zip must contain widget.html (the checksummed payload)")
			return
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(widget)); got != manifest.Checksum {
			writeError(w, r, http.StatusBadRequest, "checksum_mismatch",
				"SHA-256 of widget.html in the zip does not match manifest.checksum; refusing to install")
			return
		}
		checksumVerified = true
		if raw, ok := files["plugin.json"]; ok {
			var inZip pluginManifest
			if err := json.Unmarshal(raw, &inZip); err != nil {
				writeError(w, r, http.StatusBadRequest, "validation",
					"plugin.json inside the zip is not valid JSON")
				return
			}
			if err := validatePluginManifest(&inZip); err != nil {
				writeError(w, r, http.StatusBadRequest, "validation",
					"plugin.json inside the zip is invalid: "+err.Error())
				return
			}
			if inZip.Slug != manifest.Slug || inZip.Version != manifest.Version ||
				inZip.Checksum != manifest.Checksum {
				writeError(w, r, http.StatusBadRequest, "validation",
					"plugin.json inside the zip does not match the submitted manifest (slug/version/checksum)")
				return
			}
		}
	}
	if _, ok := files["plugin.json"]; !ok {
		raw, _ := json.MarshalIndent(manifest, "", "  ")
		files["plugin.json"] = append(raw, '\n')
	}

	actor := userFrom(r.Context())
	v6Mu.Lock()
	defer v6Mu.Unlock()
	if _, exists := a.pluginBySlug(manifest.Slug); exists {
		writeError(w, r, http.StatusConflict, "already_installed",
			"Plugin "+manifest.Slug+" is already installed; delete it before installing another version")
		return
	}
	dest := filepath.Join(pluginDir(), manifest.Slug)
	if _, err := os.Stat(dest); err == nil {
		writeError(w, r, http.StatusConflict, "already_installed",
			"Plugin directory "+dest+" already exists; remove it before installing")
		return
	}
	if _, err := writePluginFiles(manifest.Slug, files); err != nil {
		writeError(w, r, http.StatusInternalServerError, "install_failed",
			"Cannot write plugin files: "+err.Error())
		return
	}
	rec := a.store.CreateResource("plugins", Resource{
		OrganizationID: actor.OrganizationID,
		OwnerID:        actor.ID,
		Fields: map[string]any{
			"name":              manifest.Name,
			"slug":              manifest.Slug,
			"version":           manifest.Version,
			"description":       manifest.Description,
			"permissions":       stringsToField(manifest.Permissions),
			"checksum":          manifest.Checksum,
			"checksum_verified": checksumVerified,
			"signature":         manifest.Signature,
			"enabled":           false,
			"source":            source,
		},
	})
	note := "Plugin installed disabled. Enable it, then create a plugin API token if it needs panel data."
	if !checksumVerified {
		note += " No zip was supplied, so the checksum is recorded as declared and was NOT verified against widget.html."
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicPlugin(rec), "message": note})
}

func (a *app) handleSetPluginEnabled(enabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec, ok := a.store.Resource("plugins", r.PathValue("id"))
		if !ok {
			writeError(w, r, http.StatusNotFound, "not_found", "Plugin not found")
			return
		}
		updated, _ := a.store.UpdateResource("plugins", rec.ID,
			map[string]any{"enabled": enabled})
		writeJSON(w, http.StatusOK, map[string]any{"data": publicPlugin(*updated)})
	}
}

func (a *app) handleDeletePlugin(w http.ResponseWriter, r *http.Request) {
	v6Mu.Lock()
	defer v6Mu.Unlock()
	rec, ok := a.store.Resource("plugins", r.PathValue("id"))
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "Plugin not found")
		return
	}
	slug := fieldStr(*rec, "slug")
	// Revoke the plugin's API tokens with it.
	for _, tok := range a.store.Resources("plugin_tokens") {
		if fieldStr(tok, "plugin_id") == rec.ID {
			a.store.DeleteResource("plugin_tokens", tok.ID)
		}
	}
	a.store.DeleteResource("plugins", rec.ID)
	if pluginSlugRe.MatchString(slug) {
		// slug is regex-validated, so this join cannot escape pluginDir.
		_ = os.RemoveAll(filepath.Join(pluginDir(), slug))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true,
		"message": "Plugin " + slug + " deleted and its API tokens revoked."})
}

// handleCreatePluginToken issues a plugin API token (shown once; only
// its SHA-256 hash is stored). Scopes are exactly the plugin's declared
// permissions — a token can never exceed its manifest.
func (a *app) handleCreatePluginToken(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.store.Resource("plugins", r.PathValue("id"))
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "Plugin not found")
		return
	}
	actor := userFrom(r.Context())
	token := "vp_" + randomHex(24)
	scopes := permissionsFromField(*rec, "permissions")
	a.store.CreateResource("plugin_tokens", Resource{
		OrganizationID: rec.OrganizationID,
		OwnerID:        actor.ID,
		Fields: map[string]any{
			"plugin_id":  rec.ID,
			"token_hash": hashToken(token),
			"scopes":     stringsToField(scopes),
			"created_by": actor.ID,
		},
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":  token,
		"scopes": scopes,
		"message": "Plugin API token created and shown only once. Send it as " +
			"Authorization: Bearer <token> to /api/v1/plugin-api/*.",
	})
}

// pluginFromToken authenticates a plugin API token and enforces the
// required scope. Disabled or deleted plugins lose API access at once.
func (a *app) pluginFromToken(w http.ResponseWriter, r *http.Request, scope string) (*Resource, bool) {
	token := bearerToken(r)
	if token == "" {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "Missing plugin API token")
		return nil, false
	}
	got := hashToken(token)
	var tokenRec *Resource
	for _, t := range a.store.Resources("plugin_tokens") {
		if subtle.ConstantTimeCompare([]byte(got), []byte(fieldStr(t, "token_hash"))) == 1 {
			rec := t
			tokenRec = &rec
			break
		}
	}
	if tokenRec == nil {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "Invalid plugin API token")
		return nil, false
	}
	plugin, ok := a.store.Resource("plugins", fieldStr(*tokenRec, "plugin_id"))
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "Plugin no longer exists")
		return nil, false
	}
	if !fieldBool(*plugin, "enabled") {
		writeError(w, r, http.StatusForbidden, "plugin_disabled",
			"Plugin "+fieldStr(*plugin, "slug")+" is disabled")
		return nil, false
	}
	if !containsString(permissionsFromField(*tokenRec, "scopes"), scope) {
		writeError(w, r, http.StatusForbidden, "insufficient_scope",
			"This plugin token does not have the "+scope+" scope")
		return nil, false
	}
	_, _ = a.store.UpdateResource("plugin_tokens", tokenRec.ID,
		map[string]any{"last_used_at": time.Now().UTC().Format(time.RFC3339)})
	return plugin, true
}

func (a *app) handlePluginAPIStatus(w http.ResponseWriter, r *http.Request) {
	plugin, ok := a.pluginFromToken(w, r, "read:status")
	if !ok {
		return
	}
	online := 0
	for _, srv := range a.store.Servers() {
		if serverWithFreshness(srv).Status == "online" {
			online++
		}
	}
	enabledPlugins := 0
	for _, p := range a.store.Resources("plugins") {
		if fieldBool(p, "enabled") {
			enabledPlugins++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"app_name":        appName(),
		"version":         version,
		"plugin":          fieldStr(*plugin, "slug"),
		"servers_total":   len(a.store.Servers()),
		"servers_online":  online,
		"websites_total":  len(a.store.Websites()),
		"plugins_enabled": enabledPlugins,
		"time":            time.Now().UTC().Format(time.RFC3339),
	}})
}

func (a *app) handlePluginAPIWebsites(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pluginFromToken(w, r, "read:websites"); !ok {
		return
	}
	out := []map[string]any{}
	for _, site := range a.store.Websites() {
		out = append(out, map[string]any{
			"domain": site.Domain, "status": site.Status,
			"server_id": site.ServerID, "ssl": site.SSL,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out, "total": len(out)})
}

func (a *app) handlePluginAPIMonitoring(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pluginFromToken(w, r, "read:monitoring"); !ok {
		return
	}
	out := []map[string]any{}
	for _, srv := range a.store.Servers() {
		srv = serverWithFreshness(srv)
		out = append(out, map[string]any{
			"server_id": srv.ID, "hostname": srv.Hostname, "status": srv.Status,
			"cpu_percent": srv.CPUPercent, "memory_percent": srv.MemoryPercent,
			"disk_percent": srv.DiskPercent,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out, "total": len(out)})
}

// v0.6.0 integration aliases used by the Plugins & Remote page.
func (a *app) handleListAllRemoteJobs(w http.ResponseWriter, r *http.Request) {
	v6Mu.Lock()
	a.expireRemoteJobs("", time.Now().UTC())
	v6Mu.Unlock()
	out := []map[string]any{}
	for _, job := range a.store.Resources("remote_jobs") {
		out = append(out, publicRemoteJob(job))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["created_at"].(string) > out[j]["created_at"].(string)
	})
	listResponse(w, r, out)
}

func (a *app) handleCreateRemoteJobByBody(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_json", "Could not read request body")
		return
	}
	var peek struct {
		ServerID string `json:"server_id"`
	}
	_ = json.Unmarshal(raw, &peek)
	if peek.ServerID == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "server_id is required")
		return
	}
	var bodyMap map[string]json.RawMessage
	_ = json.Unmarshal(raw, &bodyMap)
	delete(bodyMap, "server_id")
	stripped, _ := json.Marshal(bodyMap)
	r.Body = io.NopCloser(strings.NewReader(string(stripped)))
	r.ContentLength = int64(len(stripped))
	r.SetPathValue("id", peek.ServerID)
	a.handleCreateRemoteJob(w, r)
}
