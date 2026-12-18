// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc2 rename + security hardening tests.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRC2EnvLegacyFallback(t *testing.T) {
	t.Setenv("VELO_PUBLIC_IP", "203.0.113.9")
	t.Setenv("LIRA_PUBLIC_IP", "")
	if got := getenv("LIRA_PUBLIC_IP"); got != "203.0.113.9" {
		t.Fatalf("legacy VELO_ fallback: %q", got)
	}
	t.Setenv("LIRA_PUBLIC_IP", "198.51.100.4")
	if got := getenv("LIRA_PUBLIC_IP"); got != "198.51.100.4" {
		t.Fatalf("primary LIRA_ must win: %q", got)
	}
	t.Setenv("VELOPANEL_STATE", "/old/state.json")
	t.Setenv("LIRAPANEL_STATE", "")
	if got := getenv("LIRAPANEL_STATE"); got != "/old/state.json" {
		t.Fatalf("legacy VELOPANEL_ fallback: %q", got)
	}
	if legacyEnvKey("DATABASE_URL") != "" || legacyEnvKey("APP_NAME") != "" {
		t.Fatal("non-branded keys must have no legacy form")
	}
}

func TestRC2SSRFGuard(t *testing.T) {
	blocked := []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://127.0.0.1:8090/api/v1/servers",
		"http://10.0.0.5/admin",
		"http://192.168.1.1/",
		"http://[::1]/",
		"http://100.64.0.1/",
		"http://user:pass@example.com/",
		"file:///etc/passwd",
		"gopher://example.com/",
	}
	for _, u := range blocked {
		if err := validateOutboundURL(u, false); err == nil {
			t.Errorf("validateOutboundURL(%q) should be blocked", u)
		}
	}
	// Metadata stays blocked even with the private opt-in.
	if err := validateOutboundURL("http://169.254.169.254/", true); err == nil {
		t.Error("metadata must stay blocked with allowPrivate=true")
	}
	// Private allowed only with opt-in; public always fine.
	if err := validateOutboundURL("http://127.0.0.1:5678/hook", true); err != nil {
		t.Errorf("loopback with opt-in: %v", err)
	}
	if err := validateOutboundURL("https://example.com/hook", false); err != nil {
		t.Errorf("public URL: %v", err)
	}
	// Dialer-level: a hostname resolving to loopback is refused even
	// though the URL itself looks public (DNS rebinding).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	client := guardedHTTPClient(5*time.Second, false)
	if _, err := client.Get(srv.URL); err == nil {
		t.Error("guarded client should refuse loopback dial")
	}
	if !ipBlocked(net.ParseIP("169.254.169.254"), true) || ipBlocked(net.ParseIP("8.8.8.8"), false) {
		t.Error("ipBlocked basics wrong")
	}
}

func TestRC2WebhookAndUptimeSSRFRejected(t *testing.T) {
	if err := postWebhook(context.Background(), "http://169.254.169.254/hook", map[string]any{}); err == nil {
		t.Fatal("webhook to metadata should be rejected")
	}
	h, _, _ := testAppV5(t)
	admin := login(t, h, "admin@lirapanel.local")
	code, _ := do(t, h, "POST", "/api/v1/monitoring/uptime", admin,
		`{"url":"http://127.0.0.1:8090/api/v1/servers"}`)
	if code != 400 {
		t.Fatalf("uptime to loopback should 400 without opt-in, got %d", code)
	}
}

func TestRC2CORSDefaultDeny(t *testing.T) {
	h := testApp(t)
	req := httptest.NewRequest("GET", "/health", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("CORS must not echo unlisted origin, got %q", got)
	}
	t.Setenv("LIRA_CORS_ORIGINS", "https://panel.example.com, http://localhost:5173")
	req = httptest.NewRequest("GET", "/health", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("allowlisted origin should be echoed, got %q", got)
	}
}

func TestRC2ClientIPIgnoresSpoofedXFF(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "203.0.113.7:1234"
	req.Header.Set("X-Forwarded-For", "1.1.1.1")
	if got := clientIP(req); got != "203.0.113.7" {
		t.Fatalf("XFF must be ignored without trust-proxy, got %q", got)
	}
	t.Setenv("LIRA_TRUST_PROXY", "1")
	if got := clientIP(req); got != "1.1.1.1" {
		t.Fatalf("XFF honoured with LIRA_TRUST_PROXY=1, got %q", got)
	}
}

func TestRC2LoginUnknownUserSameError(t *testing.T) {
	h := testApp(t)
	code1, out1 := do(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"nobody@example.com","password":"Whatever!123"}`)
	code2, out2 := do(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"admin@lirapanel.local","password":"wrong-password"}`)
	if code1 != 401 || code2 != 401 {
		t.Fatalf("both should 401: %d %d", code1, code2)
	}
	msg := func(out map[string]any) string {
		return out["error"].(map[string]any)["message"].(string)
	}
	if msg(out1) != msg(out2) {
		t.Fatalf("error must not reveal account existence: %q vs %q", msg(out1), msg(out2))
	}
}

func TestRC2FileManagerSymlinkAncestorEscape(t *testing.T) {
	root := t.TempDir()
	webRoot := filepath.Join(root, "www")
	doc := filepath.Join(webRoot, "example.com", "public_html")
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(doc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	// Symlinked dir inside docroot pointing out; target file does not
	// exist yet (the rc1 check missed exactly this case).
	if err := os.Symlink(outside, filepath.Join(doc, "escape")); err != nil {
		t.Fatal(err)
	}
	p := NewProvisioner(ProvConfig{WebRoot: webRoot})
	if _, err := p.resolveInDocRoot("example.com", "escape/newfile.txt"); err == nil {
		t.Fatal("write through symlinked dir must be rejected")
	}
	if _, err := p.resolveInDocRoot("example.com", "escape"); err == nil {
		t.Fatal("symlinked dir itself must be rejected")
	}
	if _, err := p.resolveInDocRoot("example.com", "ok/newfile.txt"); err != nil {
		t.Fatalf("normal new file should pass: %v", err)
	}
}

func TestRC2RestoreConfinedToSite(t *testing.T) {
	root := t.TempDir()
	webRoot := filepath.Join(root, "www")
	backupDir := filepath.Join(root, "backups")
	if err := os.MkdirAll(filepath.Join(webRoot, "victim.example.com", "public_html"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Crafted backup for mine.example.com containing a victim path.
	backupPath := filepath.Join(backupDir, "mine.tar.gz")
	f, err := os.Create(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	body := []byte("pwned")
	_ = tw.WriteHeader(&tar.Header{Name: "victim.example.com/public_html/index.html",
		Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(body)
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()
	p := NewProvisioner(ProvConfig{WebRoot: webRoot, BackupDir: backupDir})
	if err := p.RestoreBackup(context.Background(), backupPath, "mine.example.com"); err == nil {
		t.Fatal("restore into another site must be rejected")
	}
	if _, err := os.Stat(filepath.Join(webRoot, "victim.example.com", "public_html", "index.html")); !os.IsNotExist(err) {
		t.Fatal("victim file must not have been written")
	}
}

func TestRC2TokenScopeLeastPrivilege(t *testing.T) {
	if scopeAllows([]string{"backups"}, "GET", "/api/v1/accounts") {
		t.Fatal("backups token must not read accounts")
	}
	if scopeAllows([]string{"monitoring"}, "GET", "/api/v1/security/audit") {
		t.Fatal("monitoring token must not read audit log")
	}
	if !scopeAllows([]string{"monitoring"}, "GET", "/api/v1/monitoring/overview") {
		t.Fatal("monitoring token should read monitoring")
	}
	if !scopeAllows([]string{"read"}, "GET", "/api/v1/accounts") {
		t.Fatal("read scope is the general read scope")
	}
	if scopeAllows([]string{"websites"}, "GET", "/api/v1/servers") {
		t.Fatal("websites token must not read servers")
	}
}

func TestRC2LegacyAPITokenStillWorks(t *testing.T) {
	h, a, _ := testAppV5(t)
	legacy := "vpat_" + strings.Repeat("ab", 24)
	a.store.CreateResource("api_tokens", Resource{
		OrganizationID: "org_main", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "legacy", "scopes": []any{"read"},
			"token_hash": hashToken(legacy), "prefix": legacy[:12], "status": "active"}})
	code, _ := do(t, h, "GET", "/api/v1/websites", legacy, "")
	if code != 200 {
		t.Fatalf("legacy vpat_ token should still work, got %d", code)
	}
}

func TestRC2LegacyPluginSignatureVerifies(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	fields := pluginSignFields{Name: "Hello", Version: "1.0.0", Author: "acme", Checksum: "abc123"}
	// Sign with the pre-rename canonical tag, as rc1 did.
	legacySig := ed25519.Sign(priv, canonicalPluginManifestWithTag(fields, pluginCanonicalLegacyTag))
	sig := "ed25519:acme:" + base64.StdEncoding.EncodeToString(legacySig)
	if _, err := verifyPluginSignature(fields, sig, pub); err != nil {
		t.Fatalf("legacy plugin signature must verify: %v", err)
	}
	// New signatures use the lirapanel tag and also verify.
	newSig, err := signPluginManifest(fields, priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifyPluginSignature(fields, newSig, pub); err != nil {
		t.Fatalf("new plugin signature must verify: %v", err)
	}
}

func TestRC2VersionAndHealth(t *testing.T) {
	if version != "1.2.8" {
		t.Fatalf("version = %q, want 1.2.8", version)
	}
	code, out := do(t, testApp(t), "GET", "/health", "", "")
	if code != 200 || out["service"] != "lirapanel-api" || out["app_name"] != "LiraPanel" {
		t.Fatalf("health identity: %d %v", code, out)
	}
}
