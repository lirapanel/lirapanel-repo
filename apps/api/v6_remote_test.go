// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.6.0 part B tests: remote job queue round-trip, replay/expiry,
// CSR signing chain, plugin install rules and plugin token scopes.
// Routes are registered exactly as main.go must do via
// a.registerV6RemoteRoutes(mux).

import (
	"archive/zip"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const v6AgentToken = "ve_test_enrollment_token"

func testAppV6(t *testing.T) (*app, http.Handler, string, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("LIRAPANEL_STATE", filepath.Join(dir, "state.json"))
	t.Setenv("LIRA_PLUGIN_DIR", filepath.Join(dir, "plugins"))
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	mux := http.NewServeMux()
	a.registerV6RemoteRoutes(mux)
	admin := a.sessions.create("usr_admin")
	srv := a.store.CreateServer(Server{
		OrganizationID: "org_demo", Name: "remote-1", Hostname: "remote1.example.com",
		Kind: "remote", Status: "online", Enrolled: true,
		EnrollmentTokenHash: hashToken(v6AgentToken),
	})
	return a, a.middleware(mux), admin, srv.ID
}

func TestRemoteJobRoundTripAndReplay(t *testing.T) {
	_, h, admin, serverID := testAppV6(t)

	code, out := do(t, h, "POST", "/api/v1/servers/"+serverID+"/remote-jobs", "",
		`{"command":"metrics.collect","args":{}}`)
	if code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated job create: %d %v", code, out)
	}
	// Bad command / bad service / bad domain are rejected.
	for _, body := range []string{
		`{"command":"shell.exec","args":{}}`,
		`{"command":"service.status","args":{"service":"sshd"}}`,
		`{"command":"website.create","args":{"domain":"not a domain"}}`,
		`{"command":"website.create","args":{"domain":"ok.example.com","extra":"x"}}`,
		`{"command":"metrics.collect","args":{"domain":"ok.example.com"}}`,
	} {
		if code, out := do(t, h, "POST", "/api/v1/servers/"+serverID+"/remote-jobs", admin, body); code != 400 {
			t.Fatalf("invalid job %s: got %d %v", body, code, out)
		}
	}

	// First job lazily generates the job secret, shown once.
	code, out = do(t, h, "POST", "/api/v1/servers/"+serverID+"/remote-jobs", admin,
		`{"command":"website.create","args":{"domain":"shop.example.com"}}`)
	if code != http.StatusCreated {
		t.Fatalf("create job: %d %v", code, out)
	}
	secret, _ := out["job_secret"].(string)
	if !strings.HasPrefix(secret, "vjs_") {
		t.Fatalf("first job should return the generated job_secret once: %v", out)
	}
	job := out["data"].(map[string]any)
	jobID, nonce := job["id"].(string), job["nonce"].(string)
	if job["status"] != "queued" || job["command"] != "website.create" {
		t.Fatalf("job shape: %v", job)
	}
	// Second job does not re-show the secret.
	code, out = do(t, h, "POST", "/api/v1/servers/"+serverID+"/remote-jobs", admin,
		`{"command":"metrics.collect","args":{}}`)
	if code != http.StatusCreated || out["job_secret"] != nil {
		t.Fatalf("second job must not re-show secret: %d %v", code, out)
	}

	// Poll with a bad token -> 401; with the enrollment token -> signed job.
	if code, _ := do(t, h, "POST", "/api/v1/agent/jobs/poll", "ve_wrong", `{}`); code != 401 {
		t.Fatalf("poll bad token: %d", code)
	}
	code, out = do(t, h, "POST", "/api/v1/agent/jobs/poll", v6AgentToken, `{}`)
	if code != 200 {
		t.Fatalf("poll: %d %v", code, out)
	}
	polled := out["data"].(map[string]any)
	if polled["id"] != jobID || polled["status"] != "dispatched" {
		t.Fatalf("polled job: %v", polled)
	}
	// Independently recompute the HMAC over the documented canonical form.
	argsJSON, _ := json.Marshal(map[string]string{"domain": "shop.example.com"})
	canonical := strings.Join([]string{"lirapanel-job-v1", jobID, "website.create",
		string(argsJSON), nonce, polled["expires_at"].(string)}, "\n")
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(canonical))
	if want := hex.EncodeToString(mac.Sum(nil)); polled["signature"] != want {
		t.Fatalf("signature mismatch: got %v want %s", polled["signature"], want)
	}

	// Wrong nonce rejected; correct result accepted; replay -> 409.
	if code, out := do(t, h, "POST", "/api/v1/agent/jobs/"+jobID+"/result", v6AgentToken,
		`{"nonce":"deadbeef","status":"succeeded","result":{}}`); code != 400 {
		t.Fatalf("wrong nonce: %d %v", code, out)
	}
	resultBody := fmt.Sprintf(`{"nonce":%q,"status":"succeeded","message":"created",`+
		`"result":{"command":"website.create","status":"succeeded"}}`, nonce)
	code, out = do(t, h, "POST", "/api/v1/agent/jobs/"+jobID+"/result", v6AgentToken, resultBody)
	if code != 200 || out["data"].(map[string]any)["status"] != "succeeded" {
		t.Fatalf("result: %d %v", code, out)
	}
	if code, out := do(t, h, "POST", "/api/v1/agent/jobs/"+jobID+"/result", v6AgentToken, resultBody); code != 409 {
		t.Fatalf("replayed result must be 409: %d %v", code, out)
	}

	// Admin can read the finished job; secret rotation returns a new secret.
	code, out = do(t, h, "GET", "/api/v1/remote-jobs/"+jobID, admin, "")
	if code != 200 || out["data"].(map[string]any)["status"] != "succeeded" {
		t.Fatalf("get job: %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/v1/servers/"+serverID+"/job-secret", admin, `{}`)
	if code != 200 || out["job_secret"] == secret || out["job_secret"] == nil {
		t.Fatalf("rotate job secret: %d %v", code, out)
	}
}

func TestRemoteJobExpiryAndEnrollment(t *testing.T) {
	a, h, admin, serverID := testAppV6(t)

	// Unenrolled remote server cannot receive jobs.
	pending := a.store.CreateServer(Server{OrganizationID: "org_demo", Name: "p",
		Hostname: "pending.example.com", Kind: "remote", Status: "pending",
		EnrollmentTokenHash: hashToken("ve_pending")})
	if code, out := do(t, h, "POST", "/api/v1/servers/"+pending.ID+"/remote-jobs", admin,
		`{"command":"metrics.collect","args":{}}`); code != 409 {
		t.Fatalf("unenrolled job create: %d %v", code, out)
	}

	code, out := do(t, h, "POST", "/api/v1/servers/"+serverID+"/remote-jobs", admin,
		`{"command":"metrics.collect","args":{}}`)
	if code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	jobID := out["data"].(map[string]any)["id"].(string)
	nonce := out["data"].(map[string]any)["nonce"].(string)
	// Backdate expiry: poll must mark it expired and dispatch nothing.
	_, _ = a.store.UpdateResource("remote_jobs", jobID, map[string]any{
		"expires_at": time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)})
	code, out = do(t, h, "POST", "/api/v1/agent/jobs/poll", v6AgentToken, `{}`)
	if code != 200 || out["data"] != nil {
		t.Fatalf("expired job must not be dispatched: %d %v", code, out)
	}
	rec, _ := a.store.Resource("remote_jobs", jobID)
	if fieldStr(*rec, "status") != "expired" {
		t.Fatalf("job should be marked expired, got %q", fieldStr(*rec, "status"))
	}
	// Late result for an expired job -> 410.
	body := fmt.Sprintf(`{"nonce":%q,"status":"succeeded","result":{}}`, nonce)
	if code, out := do(t, h, "POST", "/api/v1/agent/jobs/"+jobID+"/result", v6AgentToken, body); code != 410 {
		t.Fatalf("late result: %d %v", code, out)
	}
}

func TestAgentCertificateSigning(t *testing.T) {
	_, h, admin, serverID := testAppV6(t)

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: "remote1.example.com", Organization: []string{"LiraPanel"}},
		DNSNames:           []string{"remote1.example.com"},
		SignatureAlgorithm: x509.ECDSAWithSHA256,
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	body, _ := json.Marshal(map[string]string{"csr_pem": string(csrPEM)})

	code, out := do(t, h, "POST", "/api/v1/servers/"+serverID+"/certificate", admin, string(body))
	if code != http.StatusCreated {
		t.Fatalf("issue cert: %d %v", code, out)
	}
	data := out["data"].(map[string]any)
	certBlock, _ := pem.Decode([]byte(data["certificate_pem"].(string)))
	caBlock, _ := pem.Decode([]byte(data["ca_certificate_pem"].(string)))
	if certBlock == nil || caBlock == nil {
		t.Fatalf("cert PEMs missing: %v", data)
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !caCert.IsCA {
		t.Fatal("CA cert is not a CA")
	}
	roots := x509.NewCertPool()
	roots.AddCert(caCert)
	if _, err := cert.Verify(x509.VerifyOptions{
		Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		t.Fatalf("issued cert does not verify against panel CA: %v", err)
	}
	if cert.Subject.CommonName != "remote1.example.com" {
		t.Fatalf("CN: %q", cert.Subject.CommonName)
	}
	// A second issuance reuses the same CA.
	code, out = do(t, h, "POST", "/api/v1/servers/"+serverID+"/certificate", admin, string(body))
	if code != 201 || out["data"].(map[string]any)["ca_certificate_pem"] != data["ca_certificate_pem"] {
		t.Fatalf("CA must be reused: %d %v", code, out)
	}
	// Garbage CSR rejected.
	if code, _ := do(t, h, "POST", "/api/v1/servers/"+serverID+"/certificate", admin,
		`{"csr_pem":"not a pem"}`); code != 400 {
		t.Fatalf("garbage CSR: %d", code)
	}
}

func pluginZip(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(content))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func installBody(manifest pluginManifest, zipB64, source string) string {
	raw, _ := json.Marshal(map[string]any{
		"manifest": manifest, "zip_base64": zipB64, "source": source})
	return string(raw)
}

func TestPluginInstallChecksumTraversalAndScopes(t *testing.T) {
	_, h, admin, _ := testAppV6(t)
	widget := "<section>hello</section>\n"
	checksum := fmt.Sprintf("%x", sha256.Sum256([]byte(widget)))
	manifest := pluginManifest{Name: "Hello Status", Slug: "hello-status", Version: "1.0.0",
		Description: "sample", Permissions: []string{"read:status"}, Checksum: checksum}
	manifestJSON, _ := json.Marshal(manifest)
	goodZip := pluginZip(t, map[string]string{
		"plugin.json": string(manifestJSON), "widget.html": widget, "README.md": "# hi\n"})

	// Checksum mismatch refused.
	bad := manifest
	bad.Checksum = strings.Repeat("0", 64)
	if code, out := do(t, h, "POST", "/api/v1/plugins/install", admin,
		installBody(bad, goodZip, "official")); code != 400 {
		t.Fatalf("checksum mismatch: %d %v", code, out)
	}
	// Path traversal entry refused.
	traversalZip := pluginZip(t, map[string]string{
		"widget.html": widget, "../evil.html": "x"})
	if code, out := do(t, h, "POST", "/api/v1/plugins/install", admin,
		installBody(manifest, traversalZip, "upload")); code != 400 {
		t.Fatalf("traversal zip: %d %v", code, out)
	}
	// Disallowed permission refused.
	badPerm := manifest
	badPerm.Slug = "bad-perm"
	badPerm.Permissions = []string{"admin:everything"}
	if code, out := do(t, h, "POST", "/api/v1/plugins/install", admin,
		installBody(badPerm, "", "upload")); code != 400 {
		t.Fatalf("bad permission: %d %v", code, out)
	}

	// Good install: disabled by default, files extracted, checksum verified.
	code, out := do(t, h, "POST", "/api/v1/plugins/install", admin,
		installBody(manifest, goodZip, "official"))
	if code != http.StatusCreated {
		t.Fatalf("install: %d %v", code, out)
	}
	plugin := out["data"].(map[string]any)
	pluginID := plugin["id"].(string)
	if plugin["enabled"] != false || plugin["checksum_verified"] != true {
		t.Fatalf("installed plugin: %v", plugin)
	}
	extracted, err := os.ReadFile(filepath.Join(os.Getenv("LIRA_PLUGIN_DIR"),
		"hello-status", "widget.html"))
	if err != nil || string(extracted) != widget {
		t.Fatalf("extracted widget: %q %v", extracted, err)
	}
	// Duplicate install -> 409.
	if code, _ := do(t, h, "POST", "/api/v1/plugins/install", admin,
		installBody(manifest, goodZip, "official")); code != 409 {
		t.Fatalf("duplicate install: %d", code)
	}

	// Token before enable: plugin-api refuses (disabled).
	code, out = do(t, h, "POST", "/api/v1/plugins/"+pluginID+"/token", admin, `{}`)
	if code != 201 {
		t.Fatalf("token: %d %v", code, out)
	}
	token := out["token"].(string)
	if code, out := do(t, h, "GET", "/api/v1/plugin-api/status", token, ""); code != 403 {
		t.Fatalf("disabled plugin status: %d %v", code, out)
	}
	// Enable -> status works with read:status; websites scope missing -> 403.
	if code, out := do(t, h, "POST", "/api/v1/plugins/"+pluginID+"/enable", admin, `{}`); code != 200 {
		t.Fatalf("enable: %d %v", code, out)
	}
	code, out = do(t, h, "GET", "/api/v1/plugin-api/status", token, "")
	if code != 200 || out["data"].(map[string]any)["plugin"] != "hello-status" {
		t.Fatalf("plugin status: %d %v", code, out)
	}
	if code, out := do(t, h, "GET", "/api/v1/plugin-api/websites", token, ""); code != 403 {
		t.Fatalf("wrong scope must be 403: %d %v", code, out)
	}
	if code, _ := do(t, h, "GET", "/api/v1/plugin-api/status", "vp_wrong", ""); code != 401 {
		t.Fatalf("bad plugin token: %d", code)
	}

	// A read:websites-only plugin gets 403 on status, 200 on websites.
	manifest2 := pluginManifest{Name: "Sites", Slug: "sites-list", Version: "0.1.0",
		Permissions: []string{"read:websites"}, Checksum: checksum}
	code, out = do(t, h, "POST", "/api/v1/plugins/install", admin,
		installBody(manifest2, "", "upload"))
	if code != 201 || out["data"].(map[string]any)["checksum_verified"] != false {
		t.Fatalf("manifest-only install: %d %v", code, out)
	}
	id2 := out["data"].(map[string]any)["id"].(string)
	_, _ = do(t, h, "POST", "/api/v1/plugins/"+id2+"/enable", admin, `{}`)
	_, out = do(t, h, "POST", "/api/v1/plugins/"+id2+"/token", admin, `{}`)
	token2 := out["token"].(string)
	if code, _ := do(t, h, "GET", "/api/v1/plugin-api/status", token2, ""); code != 403 {
		t.Fatalf("read:websites token on status: %d", code)
	}
	if code, out := do(t, h, "GET", "/api/v1/plugin-api/websites", token2, ""); code != 200 {
		t.Fatalf("read:websites token on websites: %d %v", code, out)
	}

	// Delete removes files and revokes tokens.
	if code, out := do(t, h, "DELETE", "/api/v1/plugins/"+pluginID, admin, ""); code != 200 {
		t.Fatalf("delete: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("LIRA_PLUGIN_DIR"), "hello-status")); !os.IsNotExist(err) {
		t.Fatalf("plugin dir should be removed, stat err=%v", err)
	}
	if code, _ := do(t, h, "GET", "/api/v1/plugin-api/status", token, ""); code != 401 {
		t.Fatalf("deleted plugin token must stop working: %d", code)
	}
}

// The bundled official sample plugin's manifest checksum must be the real
// SHA-256 of its widget.html, and the manifest must validate.
func TestBundledHelloStatusPlugin(t *testing.T) {
	dir := filepath.Join("..", "..", "plugins", "official", "hello-status")
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest pluginManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if err := validatePluginManifest(&manifest); err != nil {
		t.Fatalf("bundled manifest invalid: %v", err)
	}
	widget, err := os.ReadFile(filepath.Join(dir, "widget.html"))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(widget)); got != manifest.Checksum {
		t.Fatalf("bundled checksum %s != sha256(widget.html) %s", manifest.Checksum, got)
	}
}
