// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc27 tests: mailbox/database change-password authz+validation,
// streaming export .sql/.sql.gz + import validation/gzip/limit,
// upload-limit validation, cap enforcement and pool rendering,
// email/database create validation (generated password, charset).

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func rc27DemoApp(t *testing.T) (http.Handler, *app) {
	t.Helper()
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return a.routes(), a
}

func TestRC27MailboxPasswordChange(t *testing.T) {
	h, a := rc27DemoApp(t)
	customer := a.sessions.create("usr_customer")
	reseller := a.sessions.create("usr_reseller")
	rec := a.store.CreateResource("mailboxes", Resource{
		OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"email": "info@acme.example.com", "domain": "acme.example.com",
			"quota_mb": int64(1024), "password_hash": "oldhash", "status": "active"}})

	// Another tenant cannot change it.
	code, _ := do(t, h, "POST", "/api/v1/mailboxes/"+rec.ID+"/password", reseller, `{}`)
	if code != http.StatusNotFound {
		t.Fatalf("other tenant mailbox password: %d", code)
	}
	// Too short + confirm mismatch rejected.
	code, _ = do(t, h, "POST", "/api/v1/mailboxes/"+rec.ID+"/password", customer,
		`{"password":"short"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("short mailbox password: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/mailboxes/"+rec.ID+"/password", customer,
		`{"password":"LongEnough1!","confirm_password":"Different1!"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("confirm mismatch: %d", code)
	}
	// Generated: shown once, hash stored, plaintext never in state.
	code, out := do(t, h, "POST", "/api/v1/mailboxes/"+rec.ID+"/password", customer, `{}`)
	pw, _ := out["password_once"].(string)
	if code != http.StatusOK || len(pw) < 16 {
		t.Fatalf("mailbox password change: %d %v", code, out)
	}
	if strings.Contains(stateJSON(t, a), pw) {
		t.Fatal("mailbox plaintext password stored in state")
	}
	updated, _ := a.store.Resource("mailboxes", rec.ID)
	if fieldStr(*updated, "password_hash") == "oldhash" ||
		!strings.HasPrefix(fieldStr(*updated, "password_hash"), "{SHA512-CRYPT}") {
		t.Fatalf("hash not updated: %v", updated.Fields)
	}
	audited := false
	for _, r := range a.store.Resources("audit_logs") {
		if fieldStr(r, "action") == "mailbox.password.change" {
			audited = true
		}
	}
	if !audited {
		t.Fatal("mailbox password change not audited")
	}
}

func TestRC27DatabasePasswordConfirmAndCreateCharset(t *testing.T) {
	h, a := rc27DemoApp(t)
	customer := a.sessions.create("usr_customer")

	code, out := do(t, h, "POST", "/api/v1/databases", customer,
		`{"name":"shop_db","username":"shop_user","charset":"utf8mb4","collation":"latin1_swedish_ci"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("mismatched collation accepted: %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/v1/databases", customer,
		`{"name":"shop_db","username":"shop_user","charset":"utf8mb4","collation":"utf8mb4_unicode_ci","host":"db.remote.example.com"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("remote host accepted: %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/v1/databases", customer,
		`{"name":"shop_db","username":"shop_user","charset":"utf8mb4","collation":"utf8mb4_unicode_ci"}`)
	if code != http.StatusCreated {
		t.Fatalf("db create: %d %v", code, out)
	}
	dbID := out["data"].(map[string]any)["id"].(string)
	cred := out["credentials"].(map[string]any)
	if cred["charset"] != "utf8mb4" || cred["password"] == "" {
		t.Fatalf("credentials card payload: %v", cred)
	}

	code, _ = do(t, h, "POST", "/api/v1/databases/"+dbID+"/password", customer,
		`{"password":"LongEnough1!","confirm_password":"NopeNope1!"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("db confirm mismatch: %d", code)
	}
	code, out = do(t, h, "POST", "/api/v1/databases/"+dbID+"/password", customer, `{}`)
	pw, _ := out["password_once"].(string)
	if code != http.StatusOK || pw == "" || strings.Contains(stateJSON(t, a), pw) {
		t.Fatalf("db password change: %d", code)
	}
	if out["credentials"].(map[string]any)["username"] != "shop_user" {
		t.Fatalf("db credentials: %v", out["credentials"])
	}
}

func TestRC27MailboxCreateGeneratesPassword(t *testing.T) {
	h, a := rc27DemoApp(t)
	customer := a.sessions.create("usr_customer")
	code, out := do(t, h, "POST", "/api/v1/mailboxes", customer,
		`{"local_part":"info","domain":"acme.example.com","quota_mb":5120}`)
	if code != http.StatusCreated {
		t.Fatalf("mailbox create blank password: %d %v", code, out)
	}
	pw, _ := out["password_once"].(string)
	if len(pw) < 16 || strings.Contains(stateJSON(t, a), pw) {
		t.Fatalf("generated mailbox password not shown once / stored: %q", pw)
	}
	code, _ = do(t, h, "POST", "/api/v1/mailboxes", customer,
		`{"local_part":"big","domain":"acme.example.com","password":"LongEnough1!","quota_mb":999999}`)
	if code != http.StatusBadRequest {
		t.Fatalf("oversize quota accepted: %d", code)
	}
}

func rc27Import(t *testing.T, h http.Handler, token, dbID, filename string, content []byte) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", filename)
	_, _ = fw.Write(content)
	_ = mw.Close()
	req := httptest.NewRequest("POST", "/api/v1/databases/"+dbID+"/import", &buf)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestRC27ExportImportStreaming(t *testing.T) {
	h, a, _ := rc6App(t)
	customer := a.sessions.create("usr_customer")
	reseller := a.sessions.create("usr_reseller")
	db := a.store.CreateResource("databases", Resource{
		OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"name": "shop_db", "username": "shop_user", "host": "localhost"}})

	// Export .sql and .sql.gz; isolation enforced.
	for _, format := range []string{"sql", "gz"} {
		req := httptest.NewRequest("GET", "/api/v1/databases/"+db.ID+"/export?format="+format, nil)
		req.Header.Set("Authorization", "Bearer "+customer)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("export %s: %d %s", format, rec.Code, rec.Body.String())
		}
		body := rec.Body.Bytes()
		if format == "gz" {
			if !strings.Contains(rec.Header().Get("Content-Disposition"), ".sql.gz") {
				t.Fatalf("gz filename: %s", rec.Header().Get("Content-Disposition"))
			}
			gz, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				t.Fatalf("export gz invalid: %v", err)
			}
			plain, _ := io.ReadAll(gz)
			body = plain
		}
		if !strings.Contains(string(body), "-- dump") {
			t.Fatalf("export %s body: %q", format, body)
		}
	}
	code, _ := do(t, h, "GET", "/api/v1/databases/"+db.ID+"/export", reseller, "")
	if code != http.StatusNotFound {
		t.Fatalf("other tenant export: %d", code)
	}

	// Import validation: extension, fake gzip, dangerous SQL, USE.
	code, _ = rc27Import(t, h, customer, db.ID, "dump.txt", []byte("SELECT 1;\n"))
	if code != http.StatusBadRequest {
		t.Fatalf("txt import accepted: %d", code)
	}
	code, _ = rc27Import(t, h, customer, db.ID, "dump.sql.gz", []byte("SELECT 1;\n"))
	if code != http.StatusBadRequest {
		t.Fatalf("fake gzip accepted: %d", code)
	}
	code, _ = rc27Import(t, h, customer, db.ID, "dump.sql",
		[]byte("USE other_db;\nCREATE TABLE t (id INT);\n"))
	if code != http.StatusBadRequest {
		t.Fatalf("USE other db accepted: %d", code)
	}
	code, out := rc27Import(t, h, customer, db.ID, "dump.sql",
		[]byte("CREATE TABLE t (id INT);\nINSERT INTO t VALUES (1);\nINSERT INTO t VALUES (2);\n"))
	if code != http.StatusOK {
		t.Fatalf("import: %d %v", code, out)
	}
	counts := out["counts"].(map[string]any)
	if counts["tables"].(float64) != 1 || counts["inserts"].(float64) != 2 ||
		counts["statements"].(float64) != 3 {
		t.Fatalf("import counts: %v", counts)
	}
	// Real gzip import.
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	_, _ = gz.Write([]byte("INSERT INTO t VALUES (3);\n"))
	_ = gz.Close()
	code, _ = rc27Import(t, h, customer, db.ID, "dump.sql.gz", gzBuf.Bytes())
	if code != http.StatusOK {
		t.Fatalf("gzip import: %d", code)
	}
	// Other tenant import refused.
	code, _ = rc27Import(t, h, reseller, db.ID, "dump.sql", []byte("SELECT 1;\n"))
	if code != http.StatusNotFound {
		t.Fatalf("other tenant import: %d", code)
	}
	// Configurable limit: admin lowers to 1 MiB, big import refused.
	admin := a.sessions.create("usr_admin")
	code, _ = do(t, h, "PUT", "/api/v1/admin/upload-limits", admin, `{"db_import_max_mb":1}`)
	if code != http.StatusOK {
		t.Fatalf("set import limit: %d", code)
	}
	big := bytes.Repeat([]byte("-- padding padding padding\n"), 60000) // >1MiB
	big = append(big, []byte("SELECT 1;\n")...)
	code, out = rc27Import(t, h, customer, db.ID, "dump.sql", big)
	if code != http.StatusRequestEntityTooLarge {
		t.Fatalf("over-limit import: %d %v", code, out)
	}
}

func TestRC27ExportDemoHonestError(t *testing.T) {
	h, a := rc27DemoApp(t)
	customer := a.sessions.create("usr_customer")
	db := a.store.CreateResource("databases", Resource{
		OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"name": "shop_db", "username": "shop_user"}})
	code, out := do(t, h, "GET", "/api/v1/databases/"+db.ID+"/export", customer, "")
	if code != http.StatusServiceUnavailable {
		t.Fatalf("demo export must be honest error: %d %v", code, out)
	}
	// Demo import validates + counts, says not applied.
	code, out = rc27Import(t, h, customer, db.ID, "dump.sql",
		[]byte("CREATE TABLE t (id INT);\n"))
	if code != http.StatusOK || !strings.Contains(out["message"].(string), "not applied") {
		t.Fatalf("demo import: %d %v", code, out)
	}
}

func TestRC27UploadLimitsAndCap(t *testing.T) {
	h, a := rc27DemoApp(t)
	admin := a.sessions.create("usr_admin")
	customer := a.sessions.create("usr_customer")

	// Customer cannot set panel limits or version limits.
	code, _ := do(t, h, "PUT", "/api/v1/admin/upload-limits", customer, `{"php_upload_cap_mb":64}`)
	if code != http.StatusForbidden && code != http.StatusUnauthorized {
		t.Fatalf("customer set panel limits: %d", code)
	}
	code, _ = do(t, h, "PUT", "/api/v1/php/versions/8.1/limits", customer, `{"upload_mb":64}`)
	if code != http.StatusForbidden && code != http.StatusUnauthorized {
		t.Fatalf("customer set version limits: %d", code)
	}
	// Admin sets cap 128 + import limit; GET reflects it.
	code, _ = do(t, h, "PUT", "/api/v1/admin/upload-limits", admin,
		`{"php_upload_cap_mb":128,"db_import_max_mb":64,"file_manager_max_mb":96}`)
	if code != http.StatusOK {
		t.Fatalf("admin limits: %d", code)
	}
	code, out := do(t, h, "GET", "/api/v1/upload-limits", customer, "")
	data := out["data"].(map[string]any)
	if code != http.StatusOK || data["php_upload_cap_mb"].(float64) != 128 ||
		data["db_import_max_mb"].(float64) != 64 {
		t.Fatalf("upload-limits GET: %d %v", code, data)
	}
	// Customer website (web_4) over cap refused, within cap ok,
	// post auto-raised to upload, memory warning present.
	code, out = do(t, h, "POST", "/api/v1/websites/web_4/php-settings", customer,
		`{"upload_mb":256,"post_mb":256,"memory_mb":512,"max_execution_seconds":300,"max_input_seconds":300}`)
	if code != http.StatusBadRequest {
		t.Fatalf("over-cap php settings accepted: %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/v1/websites/web_4/php-settings", customer,
		`{"upload_mb":100,"post_mb":50,"memory_mb":64,"max_execution_seconds":300,"max_input_seconds":240}`)
	if code != http.StatusOK {
		t.Fatalf("php settings: %d %v", code, out)
	}
	eff := out["effective"].(map[string]any)
	if eff["post_mb"].(float64) != 100 || out["post_auto_adjusted"] != true {
		t.Fatalf("post auto-adjust: %v", eff)
	}
	if len(out["warnings"].([]any)) == 0 {
		t.Fatal("memory<post warning missing")
	}
	// Range validation.
	code, _ = do(t, h, "POST", "/api/v1/websites/web_4/php-settings", customer,
		`{"upload_mb":100,"max_execution_seconds":10}`)
	if code != http.StatusBadRequest {
		t.Fatalf("exec below range accepted: %d", code)
	}
	// Per-version limits become the effective default for sites
	// without their own values; website values still win.
	code, _ = do(t, h, "PUT", "/api/v1/php/versions/8.3/limits", admin,
		`{"upload_mb":200,"post_mb":200,"memory_mb":512,"max_execution_seconds":600,"max_input_seconds":600}`)
	if code != http.StatusOK {
		t.Fatalf("version limits: %d", code)
	}
	site, _ := a.store.Website("web_1") // PHP 8.3, no own limits
	if got := a.effectivePHPSettings(*site); got.UploadMB != 200 || got.MaxExecSec != 600 {
		t.Fatalf("version effective: %+v", got)
	}
	a.store.UpdateWebsite("web_1", map[string]any{"php_upload_mb": 32})
	site, _ = a.store.Website("web_1")
	if got := a.effectivePHPSettings(*site); got.UploadMB != 32 || got.PostMB != 200 {
		t.Fatalf("website override effective: %+v", got)
	}
}

func TestRC27PoolRender(t *testing.T) {
	prov, _ := testProvisioner(t)
	pool := prov.phpPoolOpts("shop.example.com", PHPSettings{
		MemoryMB: 512, UploadMB: 256, PostMB: 300, MaxExecSec: 600, MaxInputSec: 540})
	for _, want := range []string{
		"php_admin_value[memory_limit] = 512M",
		"php_admin_value[upload_max_filesize] = 256M",
		"php_admin_value[post_max_size] = 300M",
		"php_admin_value[max_execution_time] = 600",
		"php_admin_value[max_input_time] = 540",
	} {
		if !strings.Contains(pool, want) {
			t.Fatalf("pool missing %q:\n%s", want, pool)
		}
	}
	vhost := prov.nginxVhostOpts("shop.example.com", SiteOpts{PHP: PHPSettings{UploadMB: 256, PostMB: 300}})
	if !strings.Contains(vhost, "client_max_body_size 300m;") {
		t.Fatalf("vhost body size:\n%s", vhost)
	}
	// Validation ranges.
	if err := validPHPSettings(PHPSettings{MemoryMB: 256, UploadMB: 4096, PostMB: 64, MaxExecSec: 120, MaxInputSec: 120}.normalized()); err == nil {
		t.Fatal("upload >2048 accepted")
	}
	if _, err := validatePHPSettingsRC27(PHPSettings{MemoryMB: 256, UploadMB: 600, PostMB: 600, MaxExecSec: 120, MaxInputSec: 120}, 512, false); err == nil {
		t.Fatal("cap not enforced")
	}
	if _, err := validatePHPSettingsRC27(PHPSettings{MemoryMB: 256, UploadMB: 600, PostMB: 600, MaxExecSec: 120, MaxInputSec: 120}, 512, true); err != nil {
		t.Fatalf("admin blocked by cap: %v", err)
	}
}
