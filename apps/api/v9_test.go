// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.9.0 tests: mTLS handshake, PostgreSQL store logic (fake querier),
// SSO JWKS verification, plugin signing + install policy, hardening
// (rate limit, headers, CSRF, versions, update check, config export).

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func doH(t *testing.T, h http.Handler, method, path, token, body string, headers map[string]string) (int, map[string]any, http.Header) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, rec.Header()
}

func v9App() (*app, http.Handler) {
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return a, a.routes()
}

// --- mTLS ---------------------------------------------------------------------

func TestV9MTLSHandshake(t *testing.T) {
	a, _ := v9App()
	dir := t.TempDir()
	caCert, caPEM, caKey, _, err := generateCA()
	if err != nil {
		t.Fatal(err)
	}
	_, srvPEM, srvKeyPEM, err := issueLeafCert(caCert, caKey, "localhost",
		[]string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")},
		x509.ExtKeyUsageServerAuth, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "server.crt"), srvPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "server.key"), srvKeyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ca.crt"), caPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := mtlsConfig{Enabled: true, CertDir: dir,
		CertFile: filepath.Join(dir, "server.crt"), KeyFile: filepath.Join(dir, "server.key")}
	addr, shutdown, err := a.startMTLSListenerOn(cfg, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer shutdown()
	url := "https://" + addr.String() + "/health"

	mkClient := func(certPEM, keyPEM []byte) *http.Client {
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(caPEM)
		tlsCfg := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
		if certPEM != nil {
			cert, err := tls.X509KeyPair(certPEM, keyPEM)
			if err != nil {
				t.Fatal(err)
			}
			tlsCfg.Certificates = []tls.Certificate{cert}
		}
		return &http.Client{Transport: &http.Transport{
			TLSClientConfig: tlsCfg, DisableKeepAlives: true},
			Timeout: 5 * time.Second}
	}
	get := func(c *http.Client) (int, error) {
		resp, err := c.Get(url)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, nil
	}

	// Valid client cert: CN = registered server hostname (seed srv_fra1).
	goodCert, goodPEM, goodKeyPEM, err := issueLeafCert(caCert, caKey,
		"fra-web-01.demo.lirapanel.local", []string{"fra-web-01.demo.lirapanel.local"},
		nil, x509.ExtKeyUsageClientAuth, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if code, err := get(mkClient(goodPEM, goodKeyPEM)); err != nil || code != 200 {
		t.Fatalf("valid client cert: code=%d err=%v", code, err)
	}
	// No client cert: handshake must fail.
	if _, err := get(mkClient(nil, nil)); err == nil {
		t.Fatal("no client cert: expected handshake failure")
	}
	// Wrong CN/SAN: not a registered server.
	_, badPEM, badKeyPEM, err := issueLeafCert(caCert, caKey, "evil.example.com",
		[]string{"evil.example.com"}, nil, x509.ExtKeyUsageClientAuth, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := get(mkClient(badPEM, badKeyPEM)); err == nil {
		t.Fatal("wrong CN: expected handshake failure")
	}
	// Revoked serial: previously valid cert now rejected.
	a.setSerialRevoked(goodCert.SerialNumber.String(), true)
	if _, err := get(mkClient(goodPEM, goodKeyPEM)); err == nil {
		t.Fatal("revoked serial: expected handshake failure")
	}
	// Un-revoke: accepted again.
	a.setSerialRevoked(goodCert.SerialNumber.String(), false)
	if code, err := get(mkClient(goodPEM, goodKeyPEM)); err != nil || code != 200 {
		t.Fatalf("un-revoked client cert: code=%d err=%v", code, err)
	}
}

func TestV9MTLSMainListenerGateAndAdmin(t *testing.T) {
	t.Setenv("LIRA_MTLS_ENABLED", "1")
	certDir := t.TempDir(); t.Setenv("LIRA_CERT_DIR", certDir); t.Setenv("VELO_CERT_DIR", certDir)
	_, h := v9App()
	// Agent endpoint on the plain listener is refused when mTLS is on.
	code, out := do(t, h, "POST", "/api/v1/agent/heartbeat", "sometoken", `{}`)
	if code != http.StatusForbidden {
		t.Fatalf("agent heartbeat without mTLS: got %d (%v)", code, out)
	}
	token := login(t, h, "admin@lirapanel.local")
	code, out = do(t, h, "GET", "/api/v1/system/mtls", token, "")
	if code != 200 || out["data"].(map[string]any)["enabled"] != true {
		t.Fatalf("mtls status: %d %v", code, out)
	}
	// Revoke + unrevoke round trip.
	code, out = do(t, h, "POST", "/api/v1/system/mtls", token,
		`{"action":"revoke","serial":"12345"}`)
	if code != 200 {
		t.Fatalf("revoke: %d %v", code, out)
	}
	_, out = do(t, h, "GET", "/api/v1/system/mtls", token, "")
	revoked := out["data"].(map[string]any)["revoked_serials"].([]any)
	if len(revoked) != 1 || revoked[0] != "12345" {
		t.Fatalf("revoked list: %v", revoked)
	}
	t.Setenv("LIRA_CERT_DIR", certDir); t.Setenv("VELO_CERT_DIR", certDir); t.Setenv("LIRA_DATA_DIR", certDir); t.Setenv("VELO_DATA_DIR", certDir) // Rotate: files written, no private key in the response.
	code, out = do(t, h, "POST", "/api/v1/system/mtls", token,
		`{"action":"rotate","hostname":"panel.example.com"}`)
	if code != 200 {
		t.Fatalf("rotate: %d %v", code, out)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "PRIVATE KEY") {
		t.Fatal("rotate response leaked a private key")
	}
	data := out["data"].(map[string]any)
	ca := data["ca"].(map[string]any)
	if ca["fingerprint_sha256"] == "" {
		t.Fatalf("rotate missing CA fingerprint: %v", data)
	}
	for _, f := range []string{"ca.crt", "ca.key", "server.crt", "server.key"} {
		info, err := os.Stat(filepath.Join(os.Getenv("LIRA_CERT_DIR"), f))
		if err != nil {
			t.Fatalf("rotate did not write %s: %v", f, err)
		}
		if strings.HasSuffix(f, ".key") && info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v, want 0600", f, info.Mode().Perm())
		}
	}
}

// --- PostgreSQL store (fake querier, no live PG) ------------------------------

type fakeQuerier struct {
	execs   []string
	applied []string
	state   string
	hasRow  bool
}

func (f *fakeQuerier) Exec(_ context.Context, query string, _ ...any) error {
	f.execs = append(f.execs, query)
	return nil
}
func (f *fakeQuerier) QueryRowScan(_ context.Context, _ string, _ []any, dest ...any) error {
	if !f.hasRow {
		return sql.ErrNoRows
	}
	*(dest[0].(*string)) = f.state
	return nil
}
func (f *fakeQuerier) QueryStrings(_ context.Context, _ string, _ ...any) ([]string, error) {
	return f.applied, nil
}

func TestV9PGMigrationsIdempotent(t *testing.T) {
	ctx := context.Background()
	f := &fakeQuerier{}
	if err := runPGMigrations(ctx, f); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(f.execs, "\n")
	for _, want := range []string{"lirapanel_state", "lirapanel_audit", "schema_migrations", "jsonb", "bigserial"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("migrations missing %q:\n%s", want, joined)
		}
	}
	// Second run with all versions applied: no table DDL re-run.
	f2 := &fakeQuerier{applied: []string{"1", "2", "3"}}
	if err := runPGMigrations(ctx, f2); err != nil {
		t.Fatal(err)
	}
	for _, q := range f2.execs {
		if strings.Contains(q, "lirapanel_state") || strings.Contains(q, "lirapanel_audit") {
			t.Fatalf("idempotent run re-ran DDL: %s", q)
		}
	}
	if got := migrationStatements(map[int]bool{1: true}); len(got) != 2 || got[0].Version != 2 || got[1].Version != 3 {
		t.Fatalf("migrationStatements: %v", got)
	}
}

func TestV9PGDSNParsing(t *testing.T) {
	redacted, err := parseDatabaseURL("postgres://velo:s3cret@db.example.com:5432/lirapanel?sslmode=require")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(redacted, "s3cret") || !strings.Contains(redacted, "db.example.com") {
		t.Fatalf("redacted DSN wrong: %s", redacted)
	}
	for _, bad := range []string{"", "mysql://u:p@h/db", "postgres://u:p@h", "postgres:///db"} {
		if _, err := parseDatabaseURL(bad); err == nil {
			t.Fatalf("DSN %q should be rejected", bad)
		}
	}
}

func TestV9PGStateRoundTripAndAuditDiff(t *testing.T) {
	ctx := context.Background()
	mem := seedStore()
	st := mem.snapshot()
	data, err := marshalState(st)
	if err != nil {
		t.Fatal(err)
	}
	back, err := unmarshalState(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Users) != len(st.Users) || back.Users[0].Email != st.Users[0].Email {
		t.Fatalf("round trip lost users: %+v", back.Users)
	}
	// Load via fake querier.
	f := &fakeQuerier{state: string(data), hasRow: true}
	loaded, found, err := loadPGState(ctx, f)
	if err != nil || !found || len(loaded.Servers) != len(st.Servers) {
		t.Fatalf("loadPGState: found=%v err=%v", found, err)
	}
	if _, found, _ := loadPGState(ctx, &fakeQuerier{}); found {
		t.Fatal("empty table should report found=false")
	}
	// Save: upsert + audit inserts once, then no duplicate audit rows.
	a := &app{store: mem, sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	admin, _ := mem.UserByEmail("admin@lirapanel.local")
	a.recordAudit(admin, "test.action", "target", "detail", "127.0.0.1")
	fake := &fakeQuerier{}
	pg := &pgStateStore{q: fake, mem: mem, seenAudit: map[string]bool{}}
	if err := pg.save(ctx); err != nil {
		t.Fatal(err)
	}
	countAudit := func() int {
		n := 0
		for _, q := range fake.execs {
			if strings.Contains(q, "INSERT INTO lirapanel_audit") {
				n++
			}
		}
		return n
	}
	first := countAudit()
	if first == 0 {
		t.Fatal("save inserted no audit rows")
	}
	if !strings.Contains(strings.Join(fake.execs, "\n"), "ON CONFLICT (id) DO UPDATE") {
		t.Fatal("save did not upsert lirapanel_state")
	}
	if err := pg.save(ctx); err != nil {
		t.Fatal(err)
	}
	if countAudit() != first {
		t.Fatalf("second save re-inserted audit rows: %d -> %d", first, countAudit())
	}
	a.recordAudit(admin, "test.action2", "target", "detail", "127.0.0.1")
	if err := pg.save(ctx); err != nil {
		t.Fatal(err)
	}
	if countAudit() != first+1 {
		t.Fatalf("new audit entry not inserted exactly once: %d -> %d", first, countAudit())
	}
}

// --- SSO JWKS -----------------------------------------------------------------

func jwksTestServer(t *testing.T) (issuer string, key *rsa.PrivateKey, hits *int) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	hits = new(int)
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		*hits++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": srv.URL, "jwks_uri": srv.URL + "/jwks",
			"authorization_endpoint": srv.URL + "/auth", "token_endpoint": srv.URL + "/token",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		pub := key.Public().(*rsa.PublicKey)
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{
			"kty": "RSA", "kid": "test-key-1", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
		}}})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, key, hits
}

func signIDToken(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": kid, "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	signing := base64.RawURLEncoding.EncodeToString(header) + "." +
		base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestV9JWKSVerifyIDToken(t *testing.T) {
	issuer, key, hits := jwksTestServer(t)
	cache := newJWKSCache(http.DefaultClient)
	ctx := context.Background()
	now := time.Now().Unix()
	base := func() map[string]any {
		return map[string]any{"iss": issuer, "sub": "user-1", "aud": "lirapanel",
			"email": "admin@lirapanel.local", "exp": now + 3600, "iat": now}
	}
	// Valid.
	claims, err := cache.verifyIDToken(ctx, issuer, "lirapanel", signIDToken(t, key, "test-key-1", base()))
	if err != nil || claims.Subject != "user-1" {
		t.Fatalf("valid token: %v %+v", err, claims)
	}
	// Cached: no second discovery fetch.
	if _, err := cache.verifyIDToken(ctx, issuer, "lirapanel", signIDToken(t, key, "test-key-1", base())); err != nil {
		t.Fatal(err)
	}
	if *hits != 1 {
		t.Fatalf("JWKS cache not used: discovery hits=%d", *hits)
	}
	// aud as array.
	c := base()
	c["aud"] = []string{"other", "lirapanel"}
	if _, err := cache.verifyIDToken(ctx, issuer, "lirapanel", signIDToken(t, key, "test-key-1", c)); err != nil {
		t.Fatalf("aud array: %v", err)
	}
	// Expired.
	c = base()
	c["exp"] = now - 3600
	if _, err := cache.verifyIDToken(ctx, issuer, "lirapanel", signIDToken(t, key, "test-key-1", c)); err == nil ||
		!strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired token: %v", err)
	}
	// Wrong audience.
	c = base()
	c["aud"] = "someone-else"
	if _, err := cache.verifyIDToken(ctx, issuer, "lirapanel", signIDToken(t, key, "test-key-1", c)); err == nil ||
		!strings.Contains(err.Error(), "aud") {
		t.Fatalf("wrong aud: %v", err)
	}
	// Wrong issuer.
	c = base()
	c["iss"] = issuer + "/other"
	if _, err := cache.verifyIDToken(ctx, issuer, "lirapanel", signIDToken(t, key, "test-key-1", c)); err == nil {
		t.Fatal("wrong iss accepted")
	}
	// Unknown kid (forces one refresh, still rejected).
	if _, err := cache.verifyIDToken(ctx, issuer, "lirapanel", signIDToken(t, key, "nope", base())); err == nil ||
		!strings.Contains(err.Error(), "unknown kid") {
		t.Fatalf("unknown kid: %v", err)
	}
	// Tampered payload.
	good := signIDToken(t, key, "test-key-1", base())
	parts := strings.Split(good, ".")
	forged := base()
	forged["sub"] = "attacker"
	raw, _ := json.Marshal(forged)
	parts[1] = base64.RawURLEncoding.EncodeToString(raw)
	if _, err := cache.verifyIDToken(ctx, issuer, "lirapanel", strings.Join(parts, ".")); err == nil ||
		!strings.Contains(err.Error(), "signature") {
		t.Fatalf("tampered token: %v", err)
	}
	// alg=none rejected.
	noneHeader := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","kid":"test-key-1"}`))
	payload, _ := json.Marshal(base())
	noneToken := noneHeader + "." + base64.RawURLEncoding.EncodeToString(payload) + "."
	if _, err := cache.verifyIDToken(ctx, issuer, "lirapanel", noneToken); err == nil {
		t.Fatal("alg none accepted")
	}
}

func TestV9VerifyIDTokenEndpoint(t *testing.T) {
	issuer, key, _ := jwksTestServer(t)
	a, h := v9App()
	a.store.SetSetting("sso.issuer", issuer)
	a.store.SetSetting("sso.client_id", "lirapanel")
	token := login(t, h, "admin@lirapanel.local")
	now := time.Now().Unix()
	idToken := signIDToken(t, key, "test-key-1", map[string]any{
		"iss": issuer, "sub": "user-1", "aud": "lirapanel", "exp": now + 600})
	body, _ := json.Marshal(map[string]string{"id_token": idToken})
	code, out := do(t, h, "POST", "/api/v1/sso/verify-id-token", token, string(body))
	if code != 200 || out["data"].(map[string]any)["valid"] != true {
		t.Fatalf("verify endpoint: %d %v", code, out)
	}
	code, _ = do(t, h, "POST", "/api/v1/sso/verify-id-token", token, `{"id_token":"a.b.c"}`)
	if code != http.StatusUnauthorized {
		t.Fatalf("bad token endpoint: got %d", code)
	}
}

// --- plugin signing -----------------------------------------------------------

func TestV9PluginSignVerifyUnit(t *testing.T) {
	_, h := v9App()
	token := login(t, h, "admin@lirapanel.local")
	// Keypair + register.
	code, out := do(t, h, "POST", "/api/v1/plugins/publishers/keypair", token, `{"name":"acme"}`)
	if code != http.StatusCreated {
		t.Fatalf("keypair: %d %v", code, out)
	}
	data := out["data"].(map[string]any)
	priv := data["private_key"].(string)
	// Sign via endpoint.
	checksum := strings.Repeat("a", 64)
	signBody := fmt.Sprintf(`{"manifest":{"name":"Hello","version":"1.0.0","author":"acme","checksum":%q},"private_key":%q}`,
		checksum, priv)
	code, out = do(t, h, "POST", "/api/v1/plugins/sign", token, signBody)
	if code != 200 {
		t.Fatalf("sign: %d %v", code, out)
	}
	sig := out["data"].(map[string]any)["signature"].(string)
	if !strings.HasPrefix(sig, "ed25519:acme:") {
		t.Fatalf("signature format: %s", sig)
	}
	// Verify endpoint: valid, then tampered checksum.
	verify := func(sum string) map[string]any {
		body := fmt.Sprintf(`{"manifest":{"name":"Hello","slug":"hello","version":"1.0.0","checksum":%q,"signature":%q}}`,
			sum, sig)
		_, out := do(t, h, "POST", "/api/v1/plugins/verify", token, body)
		return out["data"].(map[string]any)
	}
	if v := verify(checksum); v["valid"] != true || v["publisher"] != "acme" {
		t.Fatalf("verify valid: %v", v)
	}
	if v := verify(strings.Repeat("b", 64)); v["valid"] == true {
		t.Fatalf("verify tampered accepted: %v", v)
	}
	// Publishers CRUD.
	code, out = do(t, h, "GET", "/api/v1/plugins/publishers", token, "")
	if code != 200 || len(out["data"].([]any)) != 1 {
		t.Fatalf("list publishers: %d %v", code, out)
	}
	code, _ = do(t, h, "DELETE", "/api/v1/plugins/publishers/acme", token, "")
	if code != 200 {
		t.Fatalf("delete publisher: %d", code)
	}
	if v := verify(checksum); v["valid"] == true {
		t.Fatal("verify after publisher removal accepted")
	}
}

func TestV9PluginInstallSignaturePolicy(t *testing.T) {
	t.Setenv("LIRA_PLUGIN_DIR", t.TempDir())
	a, h := v9App()
	token := login(t, h, "admin@lirapanel.local")
	checksum := strings.Repeat("c", 64)
	install := func(slug, signature string) (int, map[string]any, http.Header) {
		body := fmt.Sprintf(`{"manifest":{"name":"Plug %s","slug":%q,"version":"1.0.0","description":"d","permissions":[],"checksum":%q,"signature":%q}}`,
			slug, slug, checksum, signature)
		return doH(t, h, "POST", "/api/v1/plugins/install", token, body, nil)
	}
	// Unsigned + toggle off: allowed with warning header.
	code, _, hdr := install("unsigned-ok", "")
	if code != http.StatusCreated || hdr.Get("X-LiraPanel-Plugin-Warning") == "" {
		t.Fatalf("unsigned allowed: code=%d warning=%q", code, hdr.Get("X-LiraPanel-Plugin-Warning"))
	}
	// Toggle on: unsigned blocked.
	code, _ = do(t, h, "POST", "/api/v1/plugins/signing-settings", token, `{"require_signed":true}`)
	if code != 200 {
		t.Fatalf("signing settings: %d", code)
	}
	code, out, _ := install("unsigned-blocked", "")
	if code != http.StatusForbidden {
		t.Fatalf("unsigned blocked: code=%d %v", code, out)
	}
	// Signed by registered publisher: allowed + verified header.
	_, out = do(t, h, "POST", "/api/v1/plugins/publishers/keypair", token, `{"name":"acme"}`)
	priv := out["data"].(map[string]any)["private_key"].(string)
	privKey, err := parseEd25519PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := signPluginManifest(pluginSignFields{
		Name: "Plug signed-ok", Version: "1.0.0", Author: "acme", Checksum: checksum}, privKey)
	if err != nil {
		t.Fatal(err)
	}
	code, out, hdr = install("signed-ok", sig)
	if code != http.StatusCreated || hdr.Get("X-LiraPanel-Plugin-Signature") != "verified:acme" {
		t.Fatalf("signed install: code=%d hdr=%q %v", code, hdr.Get("X-LiraPanel-Plugin-Signature"), out)
	}
	// Tampered: signature for a different name.
	code, _, _ = install("signed-tampered", sig)
	if code != http.StatusForbidden {
		t.Fatalf("tampered install: code=%d", code)
	}
	// Unknown publisher.
	otherSig, _ := signPluginManifest(pluginSignFields{
		Name: "Plug ghost", Version: "1.0.0", Author: "ghost", Checksum: checksum}, privKey)
	code, _, _ = install("ghost", otherSig)
	if code != http.StatusForbidden {
		t.Fatalf("unknown publisher install: code=%d", code)
	}
	_ = a
}

// --- hardening ----------------------------------------------------------------

func TestV9RateLimitLoginAndAPI(t *testing.T) {
	t.Setenv("LIRA_RATE_LOGIN_PER_MIN", "3")
	t.Setenv("LIRA_RATE_API_PER_MIN", "5")
	_, h := v9App()
	for i := 0; i < 3; i++ {
		code, _ := do(t, h, "POST", "/api/v1/auth/login", "",
			`{"email":"admin@lirapanel.local","password":"wrong"}`)
		if code != http.StatusUnauthorized {
			t.Fatalf("login attempt %d: got %d", i, code)
		}
	}
	code, _, hdr := doH(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"admin@lirapanel.local","password":"wrong"}`, nil)
	if code != http.StatusTooManyRequests || hdr.Get("Retry-After") == "" {
		t.Fatalf("login rate limit: code=%d retry=%q", code, hdr.Get("Retry-After"))
	}
	// API bucket: 5 allowed (401s), 6th is 429. Health stays exempt.
	for i := 0; i < 5; i++ {
		code, _ = do(t, h, "GET", "/api/v1/system/versions", "", "")
		if code != http.StatusUnauthorized {
			t.Fatalf("api attempt %d: got %d", i, code)
		}
	}
	code, _ = do(t, h, "GET", "/api/v1/system/versions", "", "")
	if code != http.StatusTooManyRequests {
		t.Fatalf("api rate limit: got %d", code)
	}
	code, _ = do(t, h, "GET", "/health", "", "")
	if code != 200 {
		t.Fatalf("health should be exempt: %d", code)
	}
}

func TestV9SecurityHeadersAndCSRF(t *testing.T) {
	_, h := v9App()
	_, _, hdr := doH(t, h, "GET", "/health", "", "", nil)
	for _, name := range []string{"Content-Security-Policy", "Referrer-Policy",
		"Permissions-Policy", "X-Content-Type-Options", "X-Frame-Options"} {
		if hdr.Get(name) == "" {
			t.Fatalf("missing header %s", name)
		}
	}
	if !strings.Contains(hdr.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("CSP: %s", hdr.Get("Content-Security-Policy"))
	}
	// Cookie without bearer + no X-Requested-With: CSRF refusal.
	code, out, _ := doH(t, h, "POST", "/api/v1/websites", "", `{"domain":"x.example.com"}`,
		map[string]string{"Cookie": "session=abc"})
	if code != http.StatusForbidden {
		t.Fatalf("csrf cookie request: %d %v", code, out)
	}
	// Bearer + cookie, no X-Requested-With: bearer is CSRF-safe.
	token := login(t, h, "admin@lirapanel.local")
	code, out, _ = doH(t, h, "POST", "/api/v1/websites", token,
		`{"domain":"csrf-ok.example.com","server_id":"srv_fra1"}`,
		map[string]string{"Cookie": "session=abc"})
	if code == http.StatusForbidden {
		t.Fatalf("bearer request blocked as CSRF: %v", out)
	}
}

func TestV9VersionsAndUpdateCheck(t *testing.T) {
	_, h := v9App()
	token := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "GET", "/api/v1/system/versions", token, "")
	data := out["data"].(map[string]any)
	if code != 200 || data["panel_version"] != version || data["go_version"] == "" ||
		data["os"] == "" || data["dependencies"] == nil {
		t.Fatalf("versions: %d %v", code, out)
	}
	// Not configured: honest answer.
	code, out = do(t, h, "GET", "/api/v1/system/update-check", token, "")
	if code != 200 || out["data"].(map[string]any)["configured"] != false {
		t.Fatalf("update-check unconfigured: %d %v", code, out)
	}
	// Configured against a local server.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version": "99.0.0", "url": "https://example.com/lirapanel", "notes": "big"})
	}))
	defer srv.Close()
	t.Setenv("LIRA_UPDATE_URL", srv.URL)
	code, out = do(t, h, "GET", "/api/v1/system/update-check", token, "")
	data = out["data"].(map[string]any)
	if code != 200 || data["update_available"] != true || data["latest_version"] != "99.0.0" {
		t.Fatalf("update-check configured: %d %v", code, out)
	}
	if compareVersions("0.9.0", "0.10.0") != -1 || compareVersions("1.0.0", "1.0.0") != 0 ||
		compareVersions("2.0.0", "1.9.9") != 1 {
		t.Fatal("compareVersions wrong")
	}
}

func TestV9ConfigExportImport(t *testing.T) {
	a, h := v9App()
	a.store.SetSetting("branding.panel_name", "Acme Panel")
	a.store.SetSetting("sso.issuer", "https://idp.example.com")
	a.store.SetSetting(settingCAKey, "ca-private-key-material")
	token := login(t, h, "admin@lirapanel.local")
	pass := map[string]string{"X-Export-Passphrase": "correct horse battery"}
	// No passphrase: refused.
	code, _ := do(t, h, "GET", "/api/v1/system/config/export", token, "")
	if code != http.StatusBadRequest {
		t.Fatalf("export without passphrase: %d", code)
	}
	code, out, _ := doH(t, h, "GET", "/api/v1/system/config/export", token, "", pass)
	if code != 200 {
		t.Fatalf("export: %d %v", code, out)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "Acme Panel") || strings.Contains(string(raw), "ca-private") {
		t.Fatal("export leaked plaintext settings")
	}
	envelope := out["data"]
	// Decrypted scope check: branding+sso in, CA key out.
	envRaw, _ := json.Marshal(envelope)
	var env configEnvelope
	if err := json.Unmarshal(envRaw, &env); err != nil {
		t.Fatal(err)
	}
	settings, err := decryptConfigExport(&env, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if settings["branding.panel_name"] != "Acme Panel" || settings["sso.issuer"] == "" {
		t.Fatalf("export scope: %v", settings)
	}
	if _, leaked := settings[settingCAKey]; leaked {
		t.Fatal("CA private key exported")
	}
	// Change a setting, import the export response shape, value restored.
	a.store.SetSetting("branding.panel_name", "Changed")
	code, out, _ = doH(t, h, "POST", "/api/v1/system/config/import", token, string(raw), pass)
	if code != 200 {
		t.Fatalf("import: %d %v", code, out)
	}
	if got := a.store.Setting("branding.panel_name"); got != "Acme Panel" {
		t.Fatalf("import did not restore branding: %q", got)
	}
	if a.store.Setting("config.backup.last") == "" {
		t.Fatal("import did not save a backup of previous settings")
	}
	// Wrong passphrase: refused, settings untouched.
	a.store.SetSetting("branding.panel_name", "Keep Me")
	code, _, _ = doH(t, h, "POST", "/api/v1/system/config/import", token, string(raw),
		map[string]string{"X-Export-Passphrase": "wrong passphrase here"})
	if code != http.StatusBadRequest {
		t.Fatalf("import wrong passphrase: %d", code)
	}
	if got := a.store.Setting("branding.panel_name"); got != "Keep Me" {
		t.Fatalf("failed import changed settings: %q", got)
	}
}
