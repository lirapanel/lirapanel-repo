// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc1 gap-fix tests: SSO callback JWKS rewiring, FastCGI cache include
// persistence, queue workers, Ruby/Go/Bun presets, MediaWiki/OpenCart
// marketplace recipes.

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// --- SSO callback -------------------------------------------------------------

type rc1IdP struct {
	issuer      string
	key         *rsa.PrivateKey
	otherKey    *rsa.PrivateKey
	idTokenMode string // good | badsig | mismatch | absent | wrongaud
}

func rc1IdPServer(t *testing.T) *rc1IdP {
	t.Helper()
	idp := &rc1IdP{idTokenMode: "good"}
	var err error
	idp.key, err = rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	idp.otherKey, err = rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": srv.URL, "jwks_uri": srv.URL + "/jwks",
			"authorization_endpoint": srv.URL + "/auth",
			"token_endpoint":         srv.URL + "/token",
			"userinfo_endpoint":      srv.URL + "/userinfo",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		pub := idp.key.Public().(*rsa.PublicKey)
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{
			"kty": "RSA", "kid": "test-key-1", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		now := time.Now().Unix()
		claims := map[string]any{"iss": srv.URL, "sub": "user-1", "aud": "lirapanel",
			"email": "Admin@LiraPanel.local", "exp": now + 3600, "iat": now}
		resp := map[string]any{"access_token": "at-123", "token_type": "Bearer"}
		switch idp.idTokenMode {
		case "absent":
			// no id_token at all
		case "badsig":
			resp["id_token"] = signIDToken(t, idp.otherKey, "test-key-1", claims)
		case "mismatch":
			claims["email"] = "customer@lirapanel.local"
			resp["id_token"] = signIDToken(t, idp.key, "test-key-1", claims)
		case "wrongaud":
			claims["aud"] = "someone-else"
			resp["id_token"] = signIDToken(t, idp.key, "test-key-1", claims)
		default:
			resp["id_token"] = signIDToken(t, idp.key, "test-key-1", claims)
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at-123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"email": "admin@lirapanel.local", "email_verified": true})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	idp.issuer = srv.URL
	return idp
}

// rc1SSOCallback runs login redirect + callback against the test IdP.
func rc1SSOCallback(t *testing.T, idp *rc1IdP, allowUserinfoOnly bool) (int, map[string]any) {
	t.Helper()
	a, h := v9App()
	a.store.SetSetting("sso.enabled", "true")
	a.store.SetSetting("sso.issuer", idp.issuer)
	a.store.SetSetting("sso.client_id", "lirapanel")
	a.store.SetSetting("sso.redirect_uri", "http://panel.example.com/api/v1/sso/callback")
	if allowUserinfoOnly {
		a.store.SetSetting("sso.allow_userinfo_only", "true")
	}
	// Settings expose the opt-in flag (default off).
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "GET", "/api/v1/sso/settings", admin, "")
	if code != 200 {
		t.Fatalf("sso settings: %d %v", code, out)
	}
	if got := out["data"].(map[string]any)["allow_userinfo_only"]; got != allowUserinfoOnly {
		t.Fatalf("allow_userinfo_only=%v want %v", got, allowUserinfoOnly)
	}
	// Login redirect -> state.
	req := httptest.NewRequest("GET", "/api/v1/sso/login", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("sso login redirect: %d %s", rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || loc.Query().Get("state") == "" {
		t.Fatalf("login Location: %q %v", rec.Header().Get("Location"), err)
	}
	return do(t, h, "GET", "/api/v1/sso/callback?code=authcode&state="+
		url.QueryEscape(loc.Query().Get("state")), "", "")
}

func TestRC1SSOCallbackJWKS(t *testing.T) {
	// Success: verified id_token, email matches userinfo (case-insensitive).
	idp := rc1IdPServer(t)
	code, out := rc1SSOCallback(t, idp, false)
	if code != 200 || out["token"] == nil || out["token"] == "" {
		t.Fatalf("sso success: %d %v", code, out)
	}
	// Bad signature rejected.
	idp.idTokenMode = "badsig"
	if code, out := rc1SSOCallback(t, idp, false); code != 401 {
		t.Fatalf("bad signature: %d %v", code, out)
	}
	// id_token email != userinfo email rejected.
	idp.idTokenMode = "mismatch"
	if code, out := rc1SSOCallback(t, idp, false); code != 401 {
		t.Fatalf("email mismatch: %d %v", code, out)
	}
	// Wrong audience rejected.
	idp.idTokenMode = "wrongaud"
	if code, out := rc1SSOCallback(t, idp, false); code != 401 {
		t.Fatalf("wrong aud: %d %v", code, out)
	}
	// Absent id_token rejected by default...
	idp.idTokenMode = "absent"
	code, out = rc1SSOCallback(t, idp, false)
	if code != 401 || !strings.Contains(jsonString(out), "allow_userinfo_only") {
		t.Fatalf("absent id_token default: %d %v", code, out)
	}
	// ...and accepted only with the explicit opt-in.
	if code, out := rc1SSOCallback(t, idp, true); code != 200 || out["token"] == "" {
		t.Fatalf("absent id_token opt-in: %d %v", code, out)
	}
}

func jsonString(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

// --- FastCGI cache persistence ------------------------------------------------

func TestRC1FastcgiCacheSurvivesRegeneration(t *testing.T) {
	p, root := testProvisioner(t)
	t.Setenv("LIRA_NGINX_SNIPPETS", filepath.Join(root, "snippets"))
	t.Setenv("LIRA_NGINX_CONF_D", filepath.Join(root, "confd"))
	t.Setenv("LIRA_FASTCGI_CACHE_DIR", filepath.Join(root, "fastcgi-cache"))
	ctx := context.Background()
	domain := "cache.example.com"
	if err := p.CreateWebsite(ctx, domain); err != nil {
		t.Fatal(err)
	}
	vhostPath := filepath.Join(root, "sites-available", "lirapanel-"+domain+".conf")
	readVhost := func() string {
		data, err := os.ReadFile(vhostPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if strings.Contains(readVhost(), fastcgiIncludeBegin) {
		t.Fatal("cache include present before enabling cache")
	}
	applied, note, err := p.SetFastcgiCache(ctx, domain, true)
	if err != nil || !applied {
		t.Fatalf("enable cache: %v %v %s", applied, err, note)
	}
	if strings.Contains(note, "drops the cache include") {
		t.Fatalf("stale note still says include is dropped: %s", note)
	}
	if n := strings.Count(readVhost(), fastcgiIncludeBegin); n != 1 {
		t.Fatalf("include count after enable: %d\n%s", n, readVhost())
	}
	// PHP-settings regeneration (ApplySite) keeps exactly one include.
	if err := p.ApplySite(ctx, domain, SiteOpts{IncludeWWW: true,
		PHP: PHPSettings{MemoryMB: 512, UploadMB: 32, MaxExecSec: 60}}); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(readVhost(), fastcgiIncludeBegin); n != 1 {
		t.Fatalf("include count after ApplySite: %d\n%s", n, readVhost())
	}
	// Suspend: no cache include on the 503 vhost. Activate: back again.
	if err := p.SetWebsiteSuspended(ctx, domain, true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readVhost(), fastcgiIncludeBegin) {
		t.Fatalf("suspended vhost kept cache include:\n%s", readVhost())
	}
	if err := p.SetWebsiteSuspended(ctx, domain, false); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(readVhost(), fastcgiIncludeBegin); n != 1 {
		t.Fatalf("include count after activate: %d\n%s", n, readVhost())
	}
	// SSL (certbot stub rewrites nothing, but reapply must keep include).
	if _, err := p.IssueSSL(ctx, domain, "admin@example.com"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(readVhost(), fastcgiIncludeBegin); n != 1 {
		t.Fatalf("include count after SSL: %d\n%s", n, readVhost())
	}
	// Disable, then regenerate: no stale include pointing at deleted snippet.
	if _, _, err := p.SetFastcgiCache(ctx, domain, false); err != nil {
		t.Fatal(err)
	}
	if err := p.ApplySite(ctx, domain, SiteOpts{IncludeWWW: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readVhost(), fastcgiIncludeBegin) {
		t.Fatalf("stale cache include after disable+regenerate:\n%s", readVhost())
	}
}

// --- shared rc1 app -----------------------------------------------------------

func rc1App(t *testing.T) (http.Handler, *app, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	_ = os.MkdirAll(bin, 0o755)
	t.Setenv("LIRA_APP_ROOT", filepath.Join(dir, "apps"))
	t.Setenv("LIRA_SYSTEMD_DIR", filepath.Join(dir, "systemd"))
	t.Setenv("LIRA_APP_LOG_DIR", filepath.Join(dir, "applogs"))
	t.Setenv("LIRA_NGINX_SNIPPETS", filepath.Join(dir, "snippets"))
	t.Setenv("LIRA_NGINX_CONF_D", filepath.Join(dir, "confd"))
	t.Setenv("LIRA_FASTCGI_CACHE_DIR", filepath.Join(dir, "fastcgi-cache"))
	t.Setenv("LIRA_SECRET_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("LIRAPANEL_STATE", filepath.Join(dir, "state.json"))
	t.Setenv("LIRA_PHP_BIN", "/opt/php/bin/php")
	t.Setenv("LIRA_RUBY_BIN", "/opt/ruby/bin/ruby")
	t.Setenv("LIRA_BUNDLE_BIN", "/opt/ruby/bin/bundle")
	t.Setenv("LIRA_GO_BIN", "/opt/go/bin/go")
	t.Setenv("LIRA_BUN_BIN", "/opt/bun/bin/bun")
	cfg := ProvConfig{
		WebRoot: filepath.Join(dir, "www"), NginxAvailable: filepath.Join(dir, "sa"),
		NginxEnabled: filepath.Join(dir, "se"), PHPSock: "/run/php/php8.3-fpm.sock",
		PHPService: "php8.3-fpm", PHPPoolDir: filepath.Join(dir, "pool"),
		BackupDir: filepath.Join(dir, "backups"), CronFile: filepath.Join(dir, "cron"),
		NginxBin: stubBin(t, bin, "nginx", "echo ok"), SystemctlBin: stubBin(t, bin, "systemctl", "echo active"),
		CertbotBin: stubBin(t, bin, "certbot", "echo ok"), MysqlBin: stubBin(t, bin, "mysql", ""),
		MysqldumpBin: stubBin(t, bin, "mysqldump", "echo dump"), UfwBin: stubBin(t, bin, "ufw", "echo 'Status: active'"),
		SkipDNSCheck: true, SkipServiceOps: true,
	}
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), prov: NewProvisioner(cfg)}
	return a.routes(), a, dir
}

// --- Ruby/Go/Bun presets ------------------------------------------------------

func TestRC1RuntimePresets(t *testing.T) {
	p, _ := testProvisioner(t)
	t.Setenv("LIRA_RUBY_BIN", "/opt/ruby/bin/ruby")
	t.Setenv("LIRA_BUNDLE_BIN", "/opt/ruby/bin/bundle")
	t.Setenv("LIRA_GO_BIN", "/opt/go/bin/go")
	t.Setenv("LIRA_BUN_BIN", "/opt/bun/bin/bun")
	cases := []struct{ runtime, preset, wantExec string }{
		{"ruby", "ruby-puma", "/opt/ruby/bin/bundle exec puma -b tcp://127.0.0.1:4567"},
		{"ruby", "ruby-app", "/opt/ruby/bin/ruby app.rb"},
		{"go", "go-run", "/opt/go/bin/go run ."},
		{"bun", "bun-start", "/opt/bun/bin/bun run start"},
		{"bun", "bun-index", "/opt/bun/bin/bun index.ts"},
	}
	for _, c := range cases {
		preset, err := resolveStartPreset(c.runtime, c.preset)
		if err != nil {
			t.Fatalf("%s/%s: %v", c.runtime, c.preset, err)
		}
		got, err := p.execStart(AppSpec{Slug: "demo", Runtime: c.runtime, Port: 4567, StartPreset: preset.ID})
		if err != nil || got != c.wantExec {
			t.Fatalf("%s execStart: %q %v want %q", c.preset, got, err, c.wantExec)
		}
	}
	// go-app: prebuilt binary in current/.
	got, err := p.execStart(AppSpec{Slug: "demo", Runtime: "go", Port: 4567, StartPreset: "go-app"})
	if err != nil || !strings.HasSuffix(got, filepath.Join("demo", "current", "app")) {
		t.Fatalf("go-app execStart: %q %v", got, err)
	}
	// Shell syntax / cross-runtime presets rejected.
	for _, bad := range [][2]string{
		{"ruby", "ruby app.rb; rm -rf /"}, {"go", "./app && curl evil"},
		{"bun", "bun run start | tee /tmp/x"}, {"ruby", "node-server"},
		{"php", "ruby-app"},
	} {
		if _, err := resolveStartPreset(bad[0], bad[1]); err == nil {
			t.Fatalf("accepted bad preset %v", bad)
		}
	}
	if validAppRuntime("php") || !validAppRuntime("ruby") || !validAppRuntime("go") || !validAppRuntime("bun") {
		t.Fatal("validAppRuntime wrong")
	}

	// End to end: create a Ruby app, unit carries puma bind + RACK_ENV.
	h, _, dir := rc1App(t)
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/apps", admin,
		`{"name":"Rails Shop","domain":"rails.example.com","runtime":"ruby","port":4567,"start_preset":"ruby-puma"}`)
	if code != 201 {
		t.Fatalf("create ruby app: %d %v", code, out)
	}
	unit, err := os.ReadFile(filepath.Join(dir, "systemd", "lirapanel-app-rails-shop.service"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ExecStart=/opt/ruby/bin/bundle exec puma -b tcp://127.0.0.1:4567",
		`Environment="RACK_ENV=production"`, "MemoryMax=512M"} {
		if !strings.Contains(string(unit), want) {
			t.Fatalf("ruby unit missing %q:\n%s", want, unit)
		}
	}
	// Unknown runtime rejected with the full list.
	code, out = do(t, h, "POST", "/api/v1/apps", admin,
		`{"name":"Bad","domain":"bad.example.com","runtime":"php","port":4568,"start_preset":"ruby-app"}`)
	if code != 400 || !strings.Contains(jsonString(out), "ruby") {
		t.Fatalf("bad runtime: %d %v", code, out)
	}
}

// --- Queue workers ------------------------------------------------------------

func TestRC1Workers(t *testing.T) {
	h, _, dir := rc1App(t)
	admin := login(t, h, "admin@lirapanel.local")
	workDir := filepath.Join(dir, "www", "shop.example.com", "public_html")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Validation failures.
	for name, body := range map[string]string{
		"shell preset":   `{"name":"W1","preset":"php artisan queue:work; rm -rf /","working_dir":"` + workDir + `"}`,
		"outside roots":  `{"name":"W2","preset":"laravel-queue","working_dir":"/etc"}`,
		"root itself":    `{"name":"W2b","preset":"laravel-queue","working_dir":"` + filepath.Join(dir, "www") + `"}`,
		"relative dir":   `{"name":"W3","preset":"laravel-queue","working_dir":"relative/path"}`,
		"missing dir":    `{"name":"W4","preset":"laravel-queue","working_dir":"` + filepath.Join(dir, "www", "nope.example.com") + `"}`,
		"bad env key":    `{"name":"W5","preset":"node-worker","working_dir":"` + workDir + `","env":{"BAD-KEY":"x"}}`,
		"limits too low": `{"name":"W6","preset":"node-worker","working_dir":"` + workDir + `","memory_mb":10}`,
	} {
		if code, out := do(t, h, "POST", "/api/v1/workers", admin, body); code != 400 {
			t.Fatalf("%s: got %d %v", name, code, out)
		}
	}
	// Create laravel-queue worker with env + limits.
	code, out := do(t, h, "POST", "/api/v1/workers", admin,
		`{"name":"Shop Queue","preset":"laravel-queue","working_dir":"`+workDir+
			`","env":{"QUEUE_CONNECTION":"redis","APP_SECRET":"s3cr3t-value"},"cpu_percent":50,"memory_mb":256,"tasks_max":64}`)
	if code != 201 {
		t.Fatalf("create worker: %d %v", code, out)
	}
	if strings.Contains(jsonString(out), "s3cr3t-value") || strings.Contains(jsonString(out), "env_secret_encrypted") {
		t.Fatalf("worker response leaks env: %v", out)
	}
	data := out["data"].(map[string]any)
	workerID := data["id"].(string)
	fields := data["fields"].(map[string]any)
	if fields["unit"] != "lirapanel-worker-shop-queue.service" || fields["status"] != "active" {
		t.Fatalf("worker fields: %v", fields)
	}
	unitPath := filepath.Join(dir, "systemd", "lirapanel-worker-shop-queue.service")
	unit, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ExecStart=/opt/php/bin/php artisan queue:work",
		"WorkingDirectory=" + workDir, "Restart=always",
		"CPUQuota=50%", "MemoryMax=256M", "TasksMax=64",
		`Environment="QUEUE_CONNECTION=redis"`,
	} {
		if !strings.Contains(string(unit), want) {
			t.Fatalf("worker unit missing %q:\n%s", want, unit)
		}
	}
	if st, _ := os.Stat(unitPath); st.Mode().Perm() != 0o640 {
		t.Fatalf("worker unit perms %v want 0640 (contains env)", st.Mode().Perm())
	}
	// Duplicate slug conflict.
	if code, _ := do(t, h, "POST", "/api/v1/workers", admin,
		`{"name":"Shop Queue","preset":"node-worker","working_dir":"`+workDir+`"}`); code != 409 {
		t.Fatalf("duplicate worker: got %d", code)
	}
	// List + get.
	if code, out := do(t, h, "GET", "/api/v1/workers", admin, ""); code != 200 ||
		len(out["data"].([]any)) != 1 {
		t.Fatalf("list workers: %d %v", code, out)
	}
	if code, _ := do(t, h, "GET", "/api/v1/workers/"+workerID, admin, ""); code != 200 {
		t.Fatalf("get worker: %d", code)
	}
	// Logs.
	logPath := filepath.Join(dir, "applogs", "worker-shop-queue.log")
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	if err := os.WriteFile(logPath, []byte("job processed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out = do(t, h, "GET", "/api/v1/workers/"+workerID+"/logs", admin, "")
	if code != 200 || !strings.Contains(jsonString(out), "job processed") {
		t.Fatalf("worker logs: %d %v", code, out)
	}
	// Restart hits stub systemctl with the unit name.
	if code, out := do(t, h, "POST", "/api/v1/workers/"+workerID+"/restart", admin, ""); code != 200 {
		t.Fatalf("restart worker: %d %v", code, out)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "bin", "systemctl.args"))
	if !strings.Contains(string(args), "restart lirapanel-worker-shop-queue.service") {
		t.Fatalf("systemctl args: %s", args)
	}
	// Delete removes unit + record, keeps working dir.
	if code, out := do(t, h, "DELETE", "/api/v1/workers/"+workerID, admin, ""); code != 200 {
		t.Fatalf("delete worker: %d %v", code, out)
	}
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Fatal("worker unit not removed")
	}
	if _, err := os.Stat(workDir); err != nil {
		t.Fatal("working dir must be kept")
	}
	if code, out := do(t, h, "GET", "/api/v1/workers", admin, ""); code != 200 ||
		len(out["data"].([]any)) != 0 {
		t.Fatalf("list after delete: %d %v", code, out)
	}
}

// --- Marketplace MediaWiki + OpenCart -----------------------------------------

func TestRC1MarketplaceMediaWikiOpenCart(t *testing.T) {
	// Catalog: both ready; prestashop/moodle coming with exact blockers.
	for _, r := range appCatalog() {
		switch r.ID {
		case "mediawiki", "opencart":
			if r.Status != "ready" || r.URL == "" {
				t.Fatalf("%s not ready: %+v", r.ID, r)
			}
		case "prestashop", "moodle":
			if r.Status != "coming" || !strings.Contains(r.Description, "blocker") {
				t.Fatalf("%s coming without blocker: %+v", r.ID, r)
			}
		}
	}
	h, _, dir := rc1App(t)
	admin := login(t, h, "admin@lirapanel.local")
	doc := filepath.Join(dir, "www", "demo-shop.example.com", "public_html")

	// MediaWiki tar.gz fixture via env URL override.
	mwPath := makeTarGz(t, map[string]string{
		"mediawiki-1.47.0/index.php":           "<?php // mediawiki",
		"mediawiki-1.47.0/mw-config/index.php": "<?php // installer",
		"mediawiki-1.47.0/../../evil.php":      "evil",
	})
	t.Setenv("LIRA_MEDIAWIKI_URL", "file://"+mwPath)
	code, out := do(t, h, "POST", "/api/v1/marketplace/mediawiki/install", admin, `{"website_id":"web_1"}`)
	if code != 201 {
		t.Fatalf("mediawiki install: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(doc, "mw-config", "index.php")); err != nil {
		t.Fatalf("mediawiki files: %v", err)
	}
	if _, err := os.Stat(filepath.Join(doc, "LocalSettings.php")); !os.IsNotExist(err) {
		t.Fatal("LocalSettings.php must not be pre-written")
	}
	if _, err := os.Stat(filepath.Join(dir, "www", "evil.php")); err == nil {
		t.Fatal("tar-slip escaped docroot")
	}
	if !strings.Contains(jsonString(out), "mw-config") {
		t.Fatalf("mediawiki note: %v", out)
	}

	// OpenCart zip fixture (upload/ tree) via env URL override.
	ocPath := filepath.Join(dir, "opencart.zip")
	makeAppZip(t, ocPath, map[string]string{
		"upload/index.php":             "<?php // opencart",
		"upload/config-dist.php":       "",
		"upload/admin/config-dist.php": "",
		"upload/install/index.php":     "<?php // installer",
		"upload/../evil.php":           "evil",
		"documentation/readme.txt":     "docs",
	})
	t.Setenv("LIRA_OPENCART_URL", "file://"+ocPath)
	code, out = do(t, h, "POST", "/api/v1/marketplace/opencart/install", admin, `{"website_id":"web_1"}`)
	if code != 201 {
		t.Fatalf("opencart install: %d %v", code, out)
	}
	for _, f := range []string{"config.php", filepath.Join("admin", "config.php"),
		filepath.Join("install", "index.php"), filepath.Join("system", "storage", "cache")} {
		if _, err := os.Stat(filepath.Join(doc, f)); err != nil {
			t.Fatalf("opencart missing %s: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(doc, "documentation")); err == nil {
		t.Fatal("non-upload tree extracted")
	}
	if _, err := os.Stat(filepath.Join(dir, "www", "demo-shop.example.com", "evil.php")); err == nil {
		t.Fatal("zip-slip escaped docroot")
	}
	if !strings.Contains(jsonString(out), "delete the install/") {
		t.Fatalf("opencart note: %v", out)
	}
	// Configured store (non-empty config.php) blocks reinstall.
	if err := os.WriteFile(filepath.Join(doc, "config.php"), []byte("<?php define('DB_DATABASE','x');"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _ := do(t, h, "POST", "/api/v1/marketplace/opencart/install", admin, `{"website_id":"web_1"}`); code != 502 {
		t.Fatalf("opencart reinstall: got %d want 502", code)
	}
}

// SPA fallback must not mask API 404s with index.html (rc1 fix found by
// the acceptance script: GET on the POST-only SSL endpoint returned 200).
func TestSPAfallbackDoesNotMaskAPI404(t *testing.T) {
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<html>panel</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIRA_WEB_DIST", dist)
	h := testApp(t)
	code, out := do(t, h, "GET", "/api/v1/websites/nope/ssl", "", "")
	if code != http.StatusNotFound {
		t.Fatalf("GET unknown API path: got %d (%v), want JSON 404", code, out)
	}
	req := httptest.NewRequest("GET", "/some/panel/route", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "panel") {
		t.Fatalf("SPA route: got %d %q, want index.html", rec.Code, rec.Body.String())
	}
}
