// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.5.0 part 2: marketplace, billing, multi-server registry + heartbeat,
// support tickets, gateway-key encryption at rest.

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// --- Marketplace ---

func (a *app) handleMarketplaceCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": appCatalog(),
		"note": "Ready recipes download the official package, create a MariaDB database and write config. 'Coming' apps are not faked — install manually via Files + Databases until their recipe lands."})
}

func (a *app) handleInstalledApps(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": a.visibleResources(userFrom(r.Context()), "installed_apps")})
}

// cmsInstallRequest is the validated marketplace install payload.
type cmsInstallRequest struct {
	WebsiteID  string `json:"website_id"`
	Title      string `json:"title"`
	AdminUser  string `json:"admin_user"`
	AdminEmail string `json:"admin_email"`
	AdminPass  string `json:"admin_password"`
	DBName     string `json:"database_name"`
	DBUser     string `json:"database_user"`
	Async      bool   `json:"async"`
}

// cmsInstallResult carries everything the sync response and the async
// job credentials need. Secrets live only in this struct / job memory.
type cmsInstallResult struct {
	Note       string
	Resource   Resource
	SiteURL    string
	AdminURL   string
	AdminUser  string
	AdminPass  string
	AdminEmail string
	DBName     string
	DBUser     string
	DBPass     string
	Status     string
}

// cmsInstallError preserves the exact sync error message.
type cmsInstallError struct{ msg string }

func (e *cmsInstallError) Error() string { return e.msg }

// installAppCore runs the install after synchronous validation.
// progress (may be nil) receives stage/percent/log updates for the
// async job: database -> download/install -> configure.
func (a *app) installAppCore(ctx context.Context, actor *User, recipe AppRecipe,
	site *Website, body cmsInstallRequest,
	progress func(stage string, percent int, msg string)) (*cmsInstallResult, error) {
	report := func(stage string, percent int, msg string) {
		if progress != nil {
			progress(stage, percent, msg)
		}
	}
	dbPass := ""
	var err error
	if recipe.NeedsDB {
		report("database", 20, "Creating database "+body.DBName+"…")
		dbPass, err = a.prov.CreateDatabase(ctx, body.DBName, body.DBUser, "")
		if err != nil {
			a.job(actor.OrganizationID, "app.install", recipe.ID+"@"+site.Domain, "failed", err.Error())
			return nil, &cmsInstallError{"Database creation failed: " + err.Error()}
		}
		a.store.CreateResource("databases", Resource{
			OrganizationID: site.OrganizationID, OwnerID: site.OwnerID,
			Fields: map[string]any{"name": body.DBName, "username": body.DBUser,
				"engine": "mariadb", "host": "localhost", "status": "active", "app": recipe.ID},
		})
		report("database", 35, "Database "+body.DBName+" created.")
	}

	note := ""
	adminPass := body.AdminPass
	report("download/install", 50, "Downloading and installing "+recipe.Name+" on "+site.Domain+"…")
	// rc24: real download progress (Nextcloud ~283 MiB) mapped into
	// the 50-80% band of the install job.
	onDownload := func(downloaded, total int64) {
		if total > 0 {
			pct := 50 + int(downloaded*30/total)
			report("download", pct, fmt.Sprintf("Downloading %s… %s of %s (%d%%)",
				recipe.Name, humanMiB(downloaded), humanMiB(total), downloaded*100/total))
		} else {
			report("download", 55, fmt.Sprintf("Downloading %s… %s so far", recipe.Name, humanMiB(downloaded)))
		}
	}
	if recipe.ID == "wordpress" {
		if body.AdminUser == "" {
			body.AdminUser = "admin"
		}
		if body.AdminEmail == "" {
			body.AdminEmail = actor.Email
		}
		if body.Title == "" {
			body.Title = site.Domain
		}
		if adminPass == "" {
			adminPass = randomPassword()
		}
		out, err := a.prov.InstallWordPress(ctx, WPInstallOpts{
			Domain: site.Domain, Title: body.Title, AdminUser: body.AdminUser,
			AdminEmail: body.AdminEmail, AdminPassword: adminPass,
			DBName: body.DBName, DBUser: body.DBUser, DBPassword: dbPass,
			OnDownloadProgress: onDownload})
		_ = out
		if err != nil {
			a.job(actor.OrganizationID, "app.install", recipe.ID+"@"+site.Domain, "failed", err.Error())
			return nil, &cmsInstallError{err.Error()}
		}
		a.store.UpdateWebsite(site.ID, map[string]any{"wordpress": true})
		note = "WordPress installed. Admin: http://" + site.Domain + "/wp-admin/"
	} else {
		note, err = a.prov.InstallAppRecipeProgress(ctx, recipe, site.Domain, body.DBName, body.DBUser, dbPass, onDownload)
		if err != nil {
			a.job(actor.OrganizationID, "app.install", recipe.ID+"@"+site.Domain, "failed", err.Error())
			return nil, &cmsInstallError{err.Error()}
		}
	}
	report("configure", 85, "Finishing configuration and recording the install…")
	scheme := "http"
	if site.SSL {
		scheme = "https"
	}
	status, adminURL := "pending_setup", scheme+"://"+site.Domain+"/"
	if recipe.ID == "wordpress" {
		status, adminURL = "installed", scheme+"://"+site.Domain+"/wp-admin/"
	}
	res := a.store.CreateResource("installed_apps", Resource{
		OrganizationID: site.OrganizationID, OwnerID: site.OwnerID,
		Fields: map[string]any{"app": recipe.ID, "app_name": recipe.Name,
			"website_id": site.ID, "domain": site.Domain, "database": body.DBName,
			"site_url": scheme + "://" + site.Domain, "admin_url": adminURL,
			"status": status, "installed_at": time.Now().UTC().Format(time.RFC3339)},
	})
	a.job(actor.OrganizationID, "app.install", recipe.ID+"@"+site.Domain, "succeeded", note)
	adminUser, adminEmail := body.AdminUser, body.AdminEmail
	if adminEmail == "" {
		adminEmail = actor.Email
	}
	return &cmsInstallResult{
		Note: note, Resource: res, SiteURL: scheme + "://" + site.Domain,
		AdminURL: adminURL, AdminUser: adminUser, AdminPass: adminPass,
		AdminEmail: adminEmail, DBName: body.DBName, DBUser: body.DBUser,
		DBPass: dbPass, Status: status,
	}, nil
}

// cmsJobCreds is the full access card for the async job. Served only
// to the job owner from memory (rc8Job.public), never persisted.
func cmsJobCreds(recipe AppRecipe, site *Website, res *cmsInstallResult) map[string]any {
	creds := map[string]any{
		"app": recipe.ID, "app_name": recipe.Name,
		"website_id": site.ID, "domain": site.Domain,
		"site_url": res.SiteURL, "admin_url": res.AdminURL,
		"admin_user": res.AdminUser, "admin_username": res.AdminUser,
		"admin_password": res.AdminPass, "admin_email": res.AdminEmail,
		"status": res.Status, "message": res.Note, "note": res.Note,
		"installed_app_id": res.Resource.ID,
	}
	if recipe.NeedsDB {
		creds["database"] = res.DBName
		creds["database_name"] = res.DBName
		creds["db_username"] = res.DBUser
		creds["database_user"] = res.DBUser
		creds["username"] = res.DBUser
		creds["db_password"] = res.DBPass
		creds["database_password"] = res.DBPass
		creds["password"] = res.DBPass
		creds["db_host"] = "localhost"
		creds["host"] = "localhost"
		creds["db_port"] = 3306
		creds["port"] = 3306
	}
	return creds
}

func (a *app) handleInstallApp(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	recipe, ok := recipeByID(r.PathValue("app"))
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "Unknown app")
		return
	}
	if recipe.Status != "ready" {
		writeError(w, r, http.StatusBadRequest, "not_ready",
			recipe.Name+" recipe is coming in a later release — nothing was installed. "+recipe.Description)
		return
	}
	var body cmsInstallRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	// Synchronous validation (also for async): recipe, website,
	// suspended, provisioning, DB identifiers and quota fail fast
	// with the same errors as the sync path, before any job exists.
	site, ok := a.store.Website(body.WebsiteID)
	if !ok || !a.canAccessWebsite(actor, *site) {
		writeError(w, r, http.StatusNotFound, "not_found", "Website not found — pick a website to install into")
		return
	}
	if site.Status == "suspended" {
		writeError(w, r, http.StatusBadRequest, "validation", "Website is suspended — activate it first")
		return
	}
	if !a.requireProv(w, r, "App installs") {
		return
	}
	// Database (shared by all ready recipes).
	// Full-domain DB names (rc9): first-label-only names collided
	// across TLDs/customers (shop.com vs shop.net) and CreateDatabase
	// ALTER USER silently reset the other site's password. Numeric
	// first labels also failed validIdent.
	short := strings.NewReplacer(".", "_", "-", "_").Replace(site.Domain)
	if short == "" || short[0] < 'a' || short[0] > 'z' {
		short = "site_" + short
	}
	if body.DBName == "" {
		body.DBName = short + "_" + recipe.ID
	}
	if body.DBUser == "" {
		body.DBUser = body.DBName + "_u"
	}
	if len(body.DBName) > 64 {
		body.DBName = body.DBName[:64]
	}
	if len(body.DBUser) > 64 {
		body.DBUser = body.DBUser[:64]
	}
	if !validIdent(body.DBName) || !validIdent(body.DBUser) {
		writeError(w, r, http.StatusBadRequest, "validation", "database name/user must be lowercase letters/numbers/underscore")
		return
	}
	if recipe.NeedsDB {
		if err := a.quotaCheck(site.OwnerID, "databases"); err != nil {
			writeError(w, r, http.StatusForbidden, "quota_exceeded", err.Error())
			return
		}
	}

	if body.Async {
		// rc20 async: 202 + job; poll
		// GET /api/v1/marketplace/install-jobs/{id}.
		job := a.newRC8Job("cms_install", actor, site.Domain, recipe.ID)
		a.updateRC8Job(job, func(j *rc8Job) {
			j.Status, j.Stage, j.Percent = "running", "validate", 5
		})
		a.logRC8Job(job, "Validated "+recipe.Name+" install for "+site.Domain+".")
		siteCopy := *site
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			a.updateRC8Job(job, func(j *rc8Job) { j.cancel = cancel })
			defer cancel()
			progress := func(stage string, percent int, msg string) {
				a.logRC8Job(job, msg)
				a.updateRC8Job(job, func(j *rc8Job) {
					j.Stage, j.Percent = stage, percent
				})
			}
			res, err := a.installAppCore(ctx, actor, recipe, &siteCopy, body, progress)
			if err != nil {
				a.failRC8Job(job, err)
				return
			}
			a.logRC8Job(job, res.Note)
			a.updateRC8Job(job, func(j *rc8Job) {
				j.Status, j.Stage, j.Percent = "done", "done", 100
				j.AccessURL = res.SiteURL
				j.AccessReady = true
				j.LoginHint = res.Note
				j.Creds = cmsJobCreds(recipe, &siteCopy, res)
			})
		}()
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true,
			"job_id": job.ID, "id": job.ID, "status": "running",
			"data": map[string]any{"job_id": job.ID, "id": job.ID,
				"kind": "cms_install", "status": "running",
				"stage": "validate", "percent": 5},
			"message": recipe.Name + " install started — poll the install job for live progress."})
		return
	}

	res, err := a.installAppCore(r.Context(), actor, recipe, site, body, nil)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	resp := map[string]any{"data": publicResource(res.Resource), "message": res.Note}
	if recipe.NeedsDB {
		resp["credentials"] = map[string]any{"database": res.DBName, "username": res.DBUser,
			"password": res.DBPass, "host": "localhost", "port": 3306}
	}
	if recipe.ID == "wordpress" {
		resp["wordpress"] = map[string]any{"admin_user": res.AdminUser,
			"admin_password": res.AdminPass, "admin_email": res.AdminEmail,
			"url": "http://" + site.Domain + "/wp-admin/"}
	}
	writeJSON(w, http.StatusCreated, resp)
}

// --- Billing ---

// Gateway keys are encrypted at rest with AES-256-GCM. The key lives in
// LIRA_SECRET_KEY (base64 32 bytes) or a 0600 file next to the state file.
// Keys are never returned by the API — only "configured: true/false".
func secretKey() ([]byte, error) {
	if v := getenv("LIRA_SECRET_KEY"); v != "" {
		k, err := base64.StdEncoding.DecodeString(v)
		if err != nil || len(k) != 32 {
			return nil, fmt.Errorf("LIRA_SECRET_KEY must be base64-encoded 32 bytes")
		}
		return k, nil
	}
	statePath := envOr("LIRAPANEL_STATE", "/var/lib/lirapanel/state.json")
	keyPath := filepath.Join(filepath.Dir(statePath), "secret.key")
	if data, err := os.ReadFile(keyPath); err == nil {
		// rc2: tighten a pre-existing loose-permission key file.
		_ = os.Chmod(keyPath, 0o600)
		k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
		if err == nil && len(k) == 32 {
			return k, nil
		}
		return nil, fmt.Errorf("secret key file %s is corrupt — restore it from backup or delete it and re-enter gateway keys", keyPath)
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o750); err != nil {
		return nil, err
	}
	// O_EXCL: never overwrite a key another process just created
	// (that would orphan every secret encrypted with it).
	f, err := os.OpenFile(keyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(k)); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	_ = os.Chmod(keyPath, 0o600)
	return k, nil
}

func encryptSecret(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	k, err := secretKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return "enc:v1:" + base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plain), nil)), nil
}

func decryptSecret(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if !strings.HasPrefix(stored, "enc:v1:") {
		return stored, nil // legacy/plain (should not happen)
	}
	k, err := secretKey()
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, "enc:v1:"))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", fmt.Errorf("stored secret is corrupt")
	}
	out, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	return string(out), err
}

func (a *app) billingSettings() map[string]any {
	return map[string]any{
		"currency":             envOr2(a.store.Setting("billing_currency"), "USD"),
		"stripe_configured":    a.store.Setting("billing_stripe_secret") != "",
		"paypal_configured":    a.store.Setting("billing_paypal_client_secret") != "",
		"paypal_client_id":     a.store.Setting("billing_paypal_client_id"),
		"auto_suspend_overdue": a.store.Setting("billing_auto_suspend") == "1",
		"grace_days":           atoiOr(a.store.Setting("billing_grace_days"), 7),
		"note":                 "Keys are encrypted at rest (AES-256-GCM) and never shown again. No charges are made by this release — mark payments manually, or generate a checkout link once a gateway is configured and verified by you.",
	}
}

func envOr2(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
func atoiOr(v string, def int) int {
	if n, err := strconv.Atoi(v); err == nil {
		return n
	}
	return def
}

func (a *app) handleGetBillingSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": a.billingSettings()})
}

func (a *app) handleSetBillingSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Currency           string `json:"currency"`
		StripeSecretKey    string `json:"stripe_secret_key"`
		PayPalClientID     string `json:"paypal_client_id"`
		PayPalClientSecret string `json:"paypal_client_secret"`
		AutoSuspend        *bool  `json:"auto_suspend_overdue"`
		GraceDays          *int   `json:"grace_days"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Currency != "" {
		if len(body.Currency) != 3 {
			writeError(w, r, http.StatusBadRequest, "validation", "currency must be a 3-letter code (USD, EUR…)")
			return
		}
		a.store.SetSetting("billing_currency", strings.ToUpper(body.Currency))
	}
	if body.StripeSecretKey != "" {
		enc, err := encryptSecret(body.StripeSecretKey)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
			return
		}
		a.store.SetSetting("billing_stripe_secret", enc)
	}
	if body.PayPalClientID != "" {
		a.store.SetSetting("billing_paypal_client_id", body.PayPalClientID)
	}
	if body.PayPalClientSecret != "" {
		enc, err := encryptSecret(body.PayPalClientSecret)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "secret_error", err.Error())
			return
		}
		a.store.SetSetting("billing_paypal_client_secret", enc)
	}
	if body.AutoSuspend != nil {
		a.store.SetSetting("billing_auto_suspend", map[bool]string{true: "1", false: "0"}[*body.AutoSuspend])
	}
	if body.GraceDays != nil {
		if *body.GraceDays < 0 || *body.GraceDays > 90 {
			writeError(w, r, http.StatusBadRequest, "validation", "grace_days must be 0–90")
			return
		}
		a.store.SetSetting("billing_grace_days", strconv.Itoa(*body.GraceDays))
	}
	a.handleGetBillingSettings(w, r)
}

func invoiceNumber(a *app) string {
	return fmt.Sprintf("INV-%s-%04d", time.Now().UTC().Format("200601"), len(a.store.Resources("invoices"))+1)
}

func (a *app) handleListInvoices(w http.ResponseWriter, r *http.Request) {
	invoices := a.visibleResources(userFrom(r.Context()), "invoices")
	sort.Slice(invoices, func(i, j int) bool { return invoices[i].CreatedAt.After(invoices[j].CreatedAt) })
	writeJSON(w, http.StatusOK, map[string]any{"data": invoices})
}

func (a *app) handleCreateInvoice(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		CustomerID  string  `json:"customer_id"`
		Description string  `json:"description"`
		Amount      float64 `json:"amount"`
		DueDate     string  `json:"due_date"`
		PlanID      string  `json:"plan_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	customer, ok := a.store.UserByID(body.CustomerID)
	if !ok || (actor.Role == RoleReseller && customer.ID != actor.ID && customer.ParentID != actor.ID) {
		writeError(w, r, http.StatusBadRequest, "validation", "customer_id must be one of your customers")
		return
	}
	if body.Amount <= 0 {
		writeError(w, r, http.StatusBadRequest, "validation", "amount must be greater than 0")
		return
	}
	due := body.DueDate
	if due == "" {
		due = time.Now().UTC().AddDate(0, 0, 14).Format("2006-01-02")
	} else if _, err := time.Parse("2006-01-02", due); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", "due_date must be YYYY-MM-DD")
		return
	}
	if strings.TrimSpace(body.Description) == "" {
		body.Description = "Hosting service"
	}
	res := a.store.CreateResource("invoices", Resource{
		OrganizationID: customer.OrganizationID, OwnerID: customer.ID,
		Fields: map[string]any{"number": invoiceNumber(a), "customer_id": customer.ID,
			"customer_email": customer.Email, "customer_name": customer.Name,
			"description": body.Description, "amount": body.Amount,
			"currency": envOr2(a.store.Setting("billing_currency"), "USD"),
			"status":   "unpaid", "due_date": due, "plan_id": body.PlanID,
			"paid_at": "", "payment_method": "", "payment_note": ""},
	})
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(res)})
}

func (a *app) invoiceForActor(w http.ResponseWriter, r *http.Request) (*Resource, bool) {
	return a.resourceForActor(w, r, "invoices", r.PathValue("id"))
}

func (a *app) handlePatchInvoice(w http.ResponseWriter, r *http.Request) {
	res, ok := a.invoiceForActor(w, r)
	if !ok {
		return
	}
	patch, ok := decodeMap(w, r)
	if !ok {
		return
	}
	allowed := map[string]any{}
	for _, k := range []string{"description", "amount", "due_date"} {
		if v, exists := patch[k]; exists {
			allowed[k] = v
		}
	}
	updated, _ := a.store.UpdateResource("invoices", res.ID, allowed)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated)})
}

func (a *app) handleMarkInvoicePaid(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	res, ok := a.invoiceForActor(w, r)
	if !ok {
		return
	}
	var body struct {
		Method string `json:"method"`
		Note   string `json:"note"`
	}
	_ = decodeJSON(w, r, &body)
	if body.Method == "" {
		body.Method = "manual"
	}
	updated, _ := a.store.UpdateResource("invoices", res.ID, map[string]any{
		"status": "paid", "paid_at": time.Now().UTC().Format(time.RFC3339),
		"payment_method": body.Method, "payment_note": body.Note})
	a.job(actor.OrganizationID, "billing.invoice_paid", fieldStr(*res, "number"), "succeeded",
		"Marked paid via "+body.Method)
	// Reactivate a customer who was auto-suspended for this invoice.
	if fieldBool(*res, "auto_suspended") {
		if cust, ok := a.store.UserByID(fieldStr(*res, "customer_id")); ok && cust.Status == "suspended" {
			a.setAccountStatusInternal(r.Context(), cust, "active")
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated),
		"message": "Invoice marked paid (manual record — no gateway charge was made by the panel)."})
}

func (a *app) handleCancelInvoice(w http.ResponseWriter, r *http.Request) {
	res, ok := a.invoiceForActor(w, r)
	if !ok {
		return
	}
	updated, _ := a.store.UpdateResource("invoices", res.ID, map[string]any{"status": "cancelled"})
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated)})
}

func (a *app) handleDeleteInvoice(w http.ResponseWriter, r *http.Request) {
	res, ok := a.invoiceForActor(w, r)
	if !ok {
		return
	}
	a.store.DeleteResource("invoices", res.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleInvoiceCheckout: honest gateway stub — never fakes a charge. With a
// Stripe key present it explains the next verification step instead of
// silently pretending; live checkout sessions land after key verification.
func (a *app) handleInvoiceCheckout(w http.ResponseWriter, r *http.Request) {
	res, ok := a.invoiceForActor(w, r)
	if !ok {
		return
	}
	if fieldStr(*res, "status") == "paid" {
		writeError(w, r, http.StatusBadRequest, "validation", "Invoice is already paid")
		return
	}
	stripe := a.store.Setting("billing_stripe_secret") != ""
	paypal := a.store.Setting("billing_paypal_client_secret") != ""
	if !stripe && !paypal {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"configured": false,
			"message":    "No payment gateway configured yet. Add Stripe/PayPal keys in Billing settings, or mark the invoice paid manually after collecting payment outside the panel.",
		}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"configured": true, "stripe": stripe, "paypal": paypal,
		"message": "Gateway keys are saved (encrypted). Live checkout-session creation is not enabled in this release until keys are verified end-to-end — collect payment via your gateway dashboard and mark this invoice paid. No charge was made.",
	}})
}

func (a *app) handleListSubscriptions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": a.visibleResources(userFrom(r.Context()), "subscriptions")})
}

func (a *app) handleCreateSubscription(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		CustomerID string  `json:"customer_id"`
		PlanID     string  `json:"plan_id"`
		Amount     float64 `json:"amount"`
		Cycle      string  `json:"cycle"` // monthly, yearly
		StartDate  string  `json:"start_date"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	customer, ok := a.store.UserByID(body.CustomerID)
	if !ok || (actor.Role == RoleReseller && customer.ID != actor.ID && customer.ParentID != actor.ID) {
		writeError(w, r, http.StatusBadRequest, "validation", "customer_id must be one of your customers")
		return
	}
	plan, ok := a.store.Plan(body.PlanID)
	if !ok {
		writeError(w, r, http.StatusBadRequest, "validation", "plan_id does not exist")
		return
	}
	if body.Cycle != "monthly" && body.Cycle != "yearly" {
		body.Cycle = "monthly"
	}
	start := body.StartDate
	if start == "" {
		start = time.Now().UTC().Format("2006-01-02")
	}
	next := nextBillingDate(start, body.Cycle)
	res := a.store.CreateResource("subscriptions", Resource{
		OrganizationID: customer.OrganizationID, OwnerID: customer.ID,
		Fields: map[string]any{"customer_id": customer.ID, "customer_email": customer.Email,
			"plan_id": plan.ID, "plan_name": plan.Name, "amount": body.Amount,
			"currency": envOr2(a.store.Setting("billing_currency"), "USD"),
			"cycle":    body.Cycle, "status": "active", "start_date": start, "next_billing_date": next},
	})
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(res)})
}

func nextBillingDate(start, cycle string) string {
	t, err := time.Parse("2006-01-02", start)
	if err != nil {
		t = time.Now().UTC()
	}
	if cycle == "yearly" {
		return t.AddDate(1, 0, 0).Format("2006-01-02")
	}
	return t.AddDate(0, 1, 0).Format("2006-01-02")
}

func (a *app) handlePatchSubscription(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "subscriptions", r.PathValue("id"))
	if !ok {
		return
	}
	patch, ok := decodeMap(w, r)
	if !ok {
		return
	}
	allowed := map[string]any{}
	for _, k := range []string{"amount", "status", "next_billing_date"} {
		if v, exists := patch[k]; exists {
			allowed[k] = v
		}
	}
	if s, _ := allowed["status"].(string); s != "" && s != "active" && s != "cancelled" && s != "paused" {
		writeError(w, r, http.StatusBadRequest, "validation", "status must be active, paused or cancelled")
		return
	}
	updated, _ := a.store.UpdateResource("subscriptions", res.ID, allowed)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated)})
}

func (a *app) handleDeleteSubscription(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "subscriptions", r.PathValue("id"))
	if !ok {
		return
	}
	a.store.DeleteResource("subscriptions", res.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// setAccountStatusInternal mirrors handleAccountStatus cascade without HTTP.
func (a *app) setAccountStatusInternal(ctx context.Context, target *User, status string) {
	if target.Role == RoleSuperAdmin {
		return
	}
	a.store.UpdateUser(target.ID, map[string]any{"status": status})
	if status == "suspended" {
		a.sessions.deleteUser(target.ID)
	}
	for _, site := range a.store.Websites() {
		if site.OwnerID != target.ID {
			continue
		}
		if a.prov != nil && site.Kind != "redirect" {
			_ = a.prov.ApplySite(ctx, site.Domain, a.siteOpts(site, status == "suspended"))
		}
		a.store.UpdateWebsite(site.ID, map[string]any{"status": status})
	}
}

// runBillingSweep: mark overdue invoices; auto-suspend when enabled and
// past due+grace. Called by the monitoring loop and directly in tests.
func (a *app) runBillingSweep(ctx context.Context) {
	today := time.Now().UTC().Format("2006-01-02")
	autoSuspend := a.store.Setting("billing_auto_suspend") == "1"
	grace := atoiOr(a.store.Setting("billing_grace_days"), 7)
	for _, inv := range a.store.Resources("invoices") {
		status := fieldStr(inv, "status")
		if status != "unpaid" && status != "overdue" {
			continue
		}
		due := fieldStr(inv, "due_date")
		if due == "" || due >= today {
			continue
		}
		if status == "unpaid" {
			a.store.UpdateResource("invoices", inv.ID, map[string]any{"status": "overdue"})
			a.job(inv.OrganizationID, "billing.invoice_overdue", fieldStr(inv, "number"), "succeeded",
				"Invoice overdue since "+due)
		}
		if autoSuspend && !fieldBool(inv, "auto_suspended") {
			dueT, err := time.Parse("2006-01-02", due)
			if err == nil && time.Now().UTC().After(dueT.AddDate(0, 0, grace)) {
				if cust, ok := a.store.UserByID(fieldStr(inv, "customer_id")); ok && cust.Status != "suspended" {
					a.setAccountStatusInternal(ctx, cust, "suspended")
					a.store.UpdateResource("invoices", inv.ID, map[string]any{"auto_suspended": true})
					a.job(inv.OrganizationID, "billing.auto_suspend", cust.Email, "succeeded",
						"Auto-suspended: invoice "+fieldStr(inv, "number")+" overdue beyond "+strconv.Itoa(grace)+"-day grace")
					a.notifyChannels(map[string]any{"event": "billing.auto_suspend",
						"customer": cust.Email, "invoice": fieldStr(inv, "number"),
						"at": time.Now().UTC().Format(time.RFC3339), "panel": appName()},
						appName()+": customer auto-suspended ("+cust.Email+")",
						"Invoice "+fieldStr(inv, "number")+" overdue beyond grace period.")
				}
			}
		}
	}
}

// --- Multi-server registry + agent heartbeat ---

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newEnrollmentToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return "le_" + hex.EncodeToString(b) // legacy ve_ tokens still verify (hash compare)
}

var sshUserRe = func(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

func (a *app) handleRegisterRemoteServer(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Name     string `json:"name"`
		Hostname string `json:"hostname"`
		IP       string `json:"ip"`
		SSHUser  string `json:"ssh_user"`
		SSHPort  int    `json:"ssh_port"`
		Region   string `json:"region"`
		OS       string `json:"os"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Name, body.Hostname, body.IP = strings.TrimSpace(body.Name), strings.TrimSpace(body.Hostname), strings.TrimSpace(body.IP)
	if body.Name == "" || body.Hostname == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "name and hostname are required")
		return
	}
	if body.IP != "" && net.ParseIP(body.IP) == nil {
		writeError(w, r, http.StatusBadRequest, "validation", "ip is not a valid IP address")
		return
	}
	if body.SSHUser == "" {
		body.SSHUser = "root"
	}
	if !sshUserRe(body.SSHUser) {
		writeError(w, r, http.StatusBadRequest, "validation", "ssh_user is invalid")
		return
	}
	if body.SSHPort == 0 {
		body.SSHPort = 22
	}
	if body.SSHPort < 1 || body.SSHPort > 65535 {
		writeError(w, r, http.StatusBadRequest, "validation", "ssh_port must be 1–65535")
		return
	}
	token := newEnrollmentToken()
	srv := a.store.CreateServer(Server{
		OrganizationID: actor.OrganizationID, Name: body.Name, Hostname: body.Hostname,
		IP: body.IP, OS: body.OS, Region: body.Region, Status: "pending",
		Kind: "remote", SSHUser: body.SSHUser, SSHPort: body.SSHPort,
		EnrollmentTokenHash: hashToken(token),
	})
	a.job(actor.OrganizationID, "server.register_remote", body.Hostname, "succeeded",
		"Remote server registered; waiting for agent heartbeat")
	writeJSON(w, http.StatusCreated, map[string]any{
		"data": srv,
		"enrollment": map[string]any{
			"token":         token, // shown ONCE; only its hash is stored
			"heartbeat_url": "/api/v1/agent/heartbeat",
			"instructions":  "On the remote server run the LiraPanel agent with LIRA_PANEL_URL=https://YOUR-PANEL and LIRA_AGENT_TOKEN=<token above>. The server flips to online on first heartbeat. Remote provisioning (websites on that server) is the next milestone — mTLS job channel is not in this release.",
		},
		"message": "Server registered. Copy the enrollment token now — it is shown only once.",
	})
}

func (a *app) handleRotateEnrollment(w http.ResponseWriter, r *http.Request) {
	srv, ok := a.serverForUser(w, r)
	if !ok {
		return
	}
	if srv.ID == "srv_local" {
		writeError(w, r, http.StatusBadRequest, "validation", "The local server does not use an enrollment token")
		return
	}
	token := newEnrollmentToken()
	a.store.UpdateServer(srv.ID, map[string]any{"enrollment_token_hash": hashToken(token), "enrolled": false, "status": "pending"})
	writeJSON(w, http.StatusOK, map[string]any{
		"enrollment": map[string]any{"token": token, "heartbeat_url": "/api/v1/agent/heartbeat"},
		"message":    "New enrollment token generated (shown once). The old token no longer works."})
}

// handleAgentHeartbeat authenticates by enrollment token (Bearer or
// X-Agent-Token), constant-time hash compare, updates last-seen + metrics.
func (a *app) handleAgentHeartbeat(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r)
	if token == "" {
		token = strings.TrimSpace(r.Header.Get("X-Agent-Token"))
	}
	if token == "" {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "Missing agent token")
		return
	}
	got := hashToken(token)
	var match *Server
	for _, srv := range a.store.Servers() {
		if srv.EnrollmentTokenHash != "" &&
			subtle.ConstantTimeCompare([]byte(got), []byte(srv.EnrollmentTokenHash)) == 1 {
			s := srv
			match = &s
			break
		}
	}
	if match == nil {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "Invalid agent token")
		return
	}
	var body struct {
		Hostname      string  `json:"hostname"`
		AgentVersion  string  `json:"agent_version"`
		OS            string  `json:"os"`
		CPUPercent    float64 `json:"cpu_percent"`
		MemoryPercent float64 `json:"memory_percent"`
		DiskPercent   float64 `json:"disk_percent"`
		UptimeSeconds int64   `json:"uptime_seconds"`
	}
	_ = decodeJSON(w, r, &body)
	clampPct := func(v float64) float64 {
		if v < 0 || v != v { // negative or NaN
			return 0
		}
		if v > 100 {
			return 100
		}
		return v
	}
	if body.UptimeSeconds < 0 {
		body.UptimeSeconds = 0
	}
	patch := map[string]any{
		"status": "online", "enrolled": true, "last_seen_at": time.Now().UTC(),
		"cpu_percent": clampPct(body.CPUPercent), "memory_percent": clampPct(body.MemoryPercent),
		"disk_percent": clampPct(body.DiskPercent), "uptime_seconds": body.UptimeSeconds,
	}
	if body.AgentVersion != "" {
		patch["agent_version"] = body.AgentVersion
	}
	if body.OS != "" {
		patch["os"] = body.OS
	}
	// Registered hostname is kept; the agent-reported hostname is not
	// allowed to overwrite the registry record.
	_ = body.Hostname
	updated, _ := a.store.UpdateServer(match.ID, patch)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"server_id": updated.ID, "status": "online",
		"next_heartbeat_seconds": 60,
		"note":                   "Heartbeat recorded. Remote provisioning jobs arrive with the mTLS milestone.",
	}})
}

// serverWithFreshness marks remote servers offline when heartbeat is stale.
func serverWithFreshness(s Server) Server {
	if s.Kind == "remote" && s.Enrolled && !s.LastSeenAt.IsZero() &&
		time.Since(s.LastSeenAt) > 3*time.Minute && s.Status == "online" {
		s.Status = "offline"
	}
	return s
}

// --- Support tickets ---

func (a *app) handleListTickets(w http.ResponseWriter, r *http.Request) {
	tickets := a.visibleResources(userFrom(r.Context()), "tickets")
	sort.Slice(tickets, func(i, j int) bool { return tickets[i].CreatedAt.After(tickets[j].CreatedAt) })
	writeJSON(w, http.StatusOK, map[string]any{"data": tickets})
}

func (a *app) handleCreateTicket(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	var body struct {
		Subject  string `json:"subject"`
		Message  string `json:"message"`
		Priority string `json:"priority"`
		OwnerID  string `json:"owner_id"` // admin creating on behalf of a customer
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Subject, body.Message = strings.TrimSpace(body.Subject), strings.TrimSpace(body.Message)
	if body.Subject == "" || body.Message == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "subject and message are required")
		return
	}
	switch body.Priority {
	case "low", "normal", "high", "urgent":
	default:
		body.Priority = "normal"
	}
	ownerID := actor.ID
	if body.OwnerID != "" && actor.Role != RoleCustomer {
		if _, ok := a.store.UserByID(body.OwnerID); ok {
			ownerID = body.OwnerID
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res := a.store.CreateResource("tickets", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: ownerID,
		Fields: map[string]any{
			"subject": body.Subject, "priority": body.Priority, "status": "open",
			"created_by": actor.Email,
			"messages": []any{map[string]any{"author": actor.Email, "role": string(actor.Role),
				"body": body.Message, "at": now}},
			"updated_at": now,
		},
	})
	writeJSON(w, http.StatusCreated, map[string]any{"data": publicResource(res)})
}

func (a *app) handleGetTicket(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "tickets", r.PathValue("id"))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*res)})
}

func (a *app) handleReplyTicket(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	res, ok := a.resourceForActor(w, r, "tickets", r.PathValue("id"))
	if !ok {
		return
	}
	var body struct {
		Message string `json:"message"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Message = strings.TrimSpace(body.Message)
	if body.Message == "" {
		writeError(w, r, http.StatusBadRequest, "validation", "message is required")
		return
	}
	messages, _ := res.Fields["messages"].([]any)
	now := time.Now().UTC().Format(time.RFC3339)
	messages = append(messages, map[string]any{"author": actor.Email,
		"role": string(actor.Role), "body": body.Message, "at": now})
	status := fieldStr(*res, "status")
	if actor.Role == RoleCustomer {
		status = "open"
	} else if status == "open" {
		status = "answered"
	}
	updated, _ := a.store.UpdateResource("tickets", res.ID, map[string]any{
		"messages": messages, "status": status, "updated_at": now})
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated)})
}

func (a *app) handlePatchTicket(w http.ResponseWriter, r *http.Request) {
	res, ok := a.resourceForActor(w, r, "tickets", r.PathValue("id"))
	if !ok {
		return
	}
	patch, ok := decodeMap(w, r)
	if !ok {
		return
	}
	allowed := map[string]any{}
	if v, exists := patch["status"].(string); exists {
		switch v {
		case "open", "answered", "closed":
			allowed["status"] = v
		default:
			writeError(w, r, http.StatusBadRequest, "validation", "status must be open, answered or closed")
			return
		}
	}
	if v, exists := patch["priority"].(string); exists {
		switch v {
		case "low", "normal", "high", "urgent":
			allowed["priority"] = v
		default:
			writeError(w, r, http.StatusBadRequest, "validation", "priority must be low, normal, high or urgent")
			return
		}
	}
	allowed["updated_at"] = time.Now().UTC().Format(time.RFC3339)
	updated, _ := a.store.UpdateResource("tickets", res.ID, allowed)
	writeJSON(w, http.StatusOK, map[string]any{"data": publicResource(*updated)})
}
