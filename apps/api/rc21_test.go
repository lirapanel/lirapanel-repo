// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc21 backend tests: public webmail status + Roundcube login
// bridge against an httptest mock Roundcube (token extraction,
// success cookie forwarding, wrong password, not installed, demo,
// unreachable, rate limit).

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func rc21App(t *testing.T, demo bool) http.Handler {
	t.Helper()
	rc21ResetWebmailRateLimit()
	t.Cleanup(rc21ResetWebmailRateLimit)
	// Deterministic webmail detection: no env URL, no installed flag,
	// Roundcube dir pointing nowhere. (The hardcoded fallback dirs
	// are absent on the test host, same assumption as rc6 tests.)
	t.Setenv("LIRA_WEBMAIL_URL", "")
	t.Setenv("LIRA_ROUNDCUBE_INTERNAL_URL", "")
	t.Setenv("LIRA_WEBMAIL_INSTALLED", "")
	t.Setenv("LIRA_ROUNDCUBE_DIR", filepath.Join(t.TempDir(), "no-roundcube"))
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), demo: demo}
	return a.routes()
}

func rc21Do(t *testing.T, h http.Handler, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

// mockRoundcube mimics Roundcube's login flow: GET serves the login
// form with a _token + pre-auth session cookie (via one redirect hop
// from /start/), POST checks the form and either redirects to
// _task=mail with auth cookies or re-renders the login form.
type mockRoundcube struct {
	mu       sync.Mutex
	lastForm url.Values
	posts    int
}

const rc21LoginPage = `<!doctype html><html><body>
<form id="login-form" method="post" action="./?_task=login">
<input type="hidden" name="_token" value="tok-123">
<input type="hidden" name="_task" value="login">
<input type="hidden" name="_action" value="login">
<input name="_user" type="text"><input name="_pass" type="password">
</form></body></html>`

func (m *mockRoundcube) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/start/":
			http.Redirect(w, r, "/webmail/", http.StatusFound)
		case r.Method == http.MethodGet:
			http.SetCookie(w, &http.Cookie{Name: "roundcube_sessid",
				Value: "pre-auth", Path: "/", Domain: "internal.invalid", HttpOnly: true})
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, rc21LoginPage)
		case r.Method == http.MethodPost:
			_ = r.ParseForm()
			m.mu.Lock()
			m.lastForm = r.PostForm
			m.posts++
			m.mu.Unlock()
			if r.PostForm.Get("_pass") != "correct-horse" {
				w.Header().Set("Content-Type", "text/html")
				_, _ = io.WriteString(w, rc21LoginPage+"<p>Login failed</p>")
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "roundcube_sessid",
				Value: "authed-session", Path: "/webmail/",
				Domain: "internal.invalid", HttpOnly: true})
			http.SetCookie(w, &http.Cookie{Name: "roundcube_auth",
				Value: "auth-value", Path: "/", Domain: "internal.invalid"})
			http.Redirect(w, r, "/webmail/?_task=mail", http.StatusFound)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func TestRC21ExtractRoundcubeToken(t *testing.T) {
	cases := map[string]string{
		`<input type="hidden" name="_token" value="abc123">`:           "abc123",
		`<input value='xyz' type="hidden" name='_token'>`:              "xyz",
		`<script>rcmail.set_env({"request_token":"req-tok"})</script>`: "req-tok",
		`<input name="_token" value="a&amp;b">`:                        "a&b",
		`<html><body>no token here</body></html>`:                      "",
	}
	for page, want := range cases {
		if got := rc21ExtractRoundcubeToken(page); got != want {
			t.Fatalf("token from %q: want %q got %q", page, want, got)
		}
	}
}

func TestRC21PublicWebmailNotInstalled(t *testing.T) {
	h := rc21App(t, false)
	rec, out := rc21Do(t, h, "GET", "/api/v1/public/webmail", "")
	if rec.Code != 200 || out["installed"] != false ||
		out["status"] != "not_installed" || out["url"] != "/webmail" ||
		out["login_available"] != false || out["note"] == "" {
		t.Fatalf("public webmail not installed: %d %v", rec.Code, out)
	}
	if _, leaked := out["domain"]; leaked {
		t.Fatalf("public webmail must not expose domain setting: %v", out)
	}
}

func TestRC21PublicWebmailInstalledViaEnv(t *testing.T) {
	h := rc21App(t, false)
	t.Setenv("LIRA_WEBMAIL_URL", "https://panel.example.com/webmail")
	rec, out := rc21Do(t, h, "GET", "/api/v1/public/webmail", "")
	if rec.Code != 200 || out["installed"] != true ||
		out["url"] != "https://panel.example.com/webmail" ||
		out["login_available"] != true {
		t.Fatalf("public webmail installed: %d %v", rec.Code, out)
	}
}

func TestRC21WebmailLoginSuccessCookieForwarding(t *testing.T) {
	h := rc21App(t, false)
	mock := &mockRoundcube{}
	srv := httptest.NewServer(mock.handler())
	defer srv.Close()
	t.Setenv("LIRA_ROUNDCUBE_INTERNAL_URL", srv.URL+"/start")
	t.Setenv("LIRA_WEBMAIL_URL", "https://panel.example.com/webmail")

	rec, out := rc21Do(t, h, "POST", "/api/v1/public/webmail/login",
		`{"email":"info@shop.example.com","password":"correct-horse","timezone":"Europe/Berlin"}`)
	if rec.Code != 200 || out["ok"] != true ||
		out["redirect_url"] != "/webmail/?_task=mail" {
		t.Fatalf("webmail login success: %d %v", rec.Code, out)
	}
	if strings.Contains(rec.Body.String(), "correct-horse") {
		t.Fatal("password must never be echoed")
	}
	// Roundcube received the full login form with the extracted token.
	mock.mu.Lock()
	form := mock.lastForm
	mock.mu.Unlock()
	for k, want := range map[string]string{
		"_task": "login", "_action": "login", "_token": "tok-123",
		"_user": "info@shop.example.com", "_pass": "correct-horse",
		"_timezone": "Europe/Berlin", "_url": "_task=mail",
	} {
		if form.Get(k) != want {
			t.Fatalf("roundcube form %s: want %q got %q (%v)", k, want, form.Get(k), form)
		}
	}
	// Cookies forwarded: authed sessid (last wins over pre-auth) +
	// auth, Domain stripped, Path normalised under /webmail/.
	cookies := rec.Result().Cookies()
	byName := map[string]*http.Cookie{}
	for _, c := range cookies {
		byName[c.Name] = c
		if c.Domain != "" {
			t.Fatalf("cookie %s must have Domain stripped: %v", c.Name, c)
		}
		if c.Path != "/webmail/" {
			t.Fatalf("cookie %s path: want /webmail/ got %q", c.Name, c.Path)
		}
		if !c.HttpOnly {
			t.Fatalf("cookie %s must be HttpOnly", c.Name)
		}
	}
	if byName["roundcube_sessid"] == nil ||
		byName["roundcube_sessid"].Value != "authed-session" {
		t.Fatalf("sessid cookie not forwarded correctly: %v", cookies)
	}
	if byName["roundcube_auth"] == nil ||
		byName["roundcube_auth"].Value != "auth-value" {
		t.Fatalf("auth cookie not forwarded: %v", cookies)
	}
}

func TestRC21WebmailLoginWrongPassword(t *testing.T) {
	h := rc21App(t, false)
	mock := &mockRoundcube{}
	srv := httptest.NewServer(mock.handler())
	defer srv.Close()
	t.Setenv("LIRA_ROUNDCUBE_INTERNAL_URL", srv.URL+"/webmail")

	rec, out := rc21Do(t, h, "POST", "/api/v1/public/webmail/login",
		`{"email":"info@shop.example.com","password":"wrong-pass"}`)
	if rec.Code != 401 || out["ok"] != false ||
		out["error"].(map[string]any)["code"] != "invalid_credentials" {
		t.Fatalf("wrong password: want 401 invalid_credentials, got %d %v", rec.Code, out)
	}
	for _, c := range rec.Result().Cookies() {
		if strings.Contains(c.Name, "auth") {
			t.Fatalf("no auth cookie may be forwarded on failure: %v", c)
		}
	}
}

func TestRC21WebmailLoginNotInstalled(t *testing.T) {
	h := rc21App(t, false)
	rec, out := rc21Do(t, h, "POST", "/api/v1/public/webmail/login",
		`{"email":"info@shop.example.com","password":"whatever"}`)
	if rec.Code != 503 ||
		out["error"].(map[string]any)["code"] != "webmail_not_installed" ||
		out["note"] == "" {
		t.Fatalf("not installed: want 503 + fallback note, got %d %v", rec.Code, out)
	}
}

func TestRC21WebmailDemo(t *testing.T) {
	h := rc21App(t, true)
	// Even with a webmail URL configured, demo never bridges.
	t.Setenv("LIRA_WEBMAIL_URL", "https://panel.example.com/webmail")
	rec, out := rc21Do(t, h, "GET", "/api/v1/public/webmail", "")
	if rec.Code != 200 || out["status"] != "demo" ||
		out["installed"] != false || out["login_available"] != false {
		t.Fatalf("demo public webmail: %d %v", rec.Code, out)
	}
	rec, out = rc21Do(t, h, "POST", "/api/v1/public/webmail/login",
		`{"email":"info@shop.example.com","password":"whatever"}`)
	if rec.Code != 503 ||
		out["error"].(map[string]any)["code"] != "webmail_demo" {
		t.Fatalf("demo login: want 503 webmail_demo, got %d %v", rec.Code, out)
	}
}

func TestRC21WebmailLoginUnreachable(t *testing.T) {
	h := rc21App(t, false)
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close() // now nothing listens there
	t.Setenv("LIRA_ROUNDCUBE_INTERNAL_URL", deadURL+"/webmail")
	t.Setenv("LIRA_WEBMAIL_URL", "https://panel.example.com/webmail")
	rec, out := rc21Do(t, h, "POST", "/api/v1/public/webmail/login",
		`{"email":"info@shop.example.com","password":"whatever"}`)
	if rec.Code != 503 ||
		out["error"].(map[string]any)["code"] != "webmail_unavailable" {
		t.Fatalf("unreachable: want 503 webmail_unavailable, got %d %v", rec.Code, out)
	}
}

func TestRC21WebmailLoginRateLimit(t *testing.T) {
	h := rc21App(t, false)
	mock := &mockRoundcube{}
	srv := httptest.NewServer(mock.handler())
	defer srv.Close()
	t.Setenv("LIRA_ROUNDCUBE_INTERNAL_URL", srv.URL+"/webmail")
	body := `{"email":"limited@shop.example.com","password":"wrong-pass"}`
	for i := 0; i < rc21LoginMaxAttempts; i++ {
		if rec, _ := rc21Do(t, h, "POST", "/api/v1/public/webmail/login", body); rec.Code != 401 {
			t.Fatalf("attempt %d: want 401 got %d", i+1, rec.Code)
		}
	}
	rec, out := rc21Do(t, h, "POST", "/api/v1/public/webmail/login", body)
	if rec.Code != 429 ||
		out["error"].(map[string]any)["code"] != "rate_limited" ||
		rec.Header().Get("Retry-After") == "" {
		t.Fatalf("rate limit: want 429 + Retry-After, got %d %v", rec.Code, out)
	}
	// A different mailbox from the same IP is not limited.
	rec, _ = rc21Do(t, h, "POST", "/api/v1/public/webmail/login",
		`{"email":"other@shop.example.com","password":"wrong-pass"}`)
	if rec.Code != 401 {
		t.Fatalf("other mailbox must not be limited: got %d", rec.Code)
	}
}

func TestRC21WebmailLoginValidation(t *testing.T) {
	h := rc21App(t, false)
	for _, body := range []string{
		`{"email":"not-an-email","password":"x"}`,
		`{"email":"info@shop.example.com","password":""}`,
		`{"email":"","password":"x"}`,
	} {
		if rec, _ := rc21Do(t, h, "POST", "/api/v1/public/webmail/login", body); rec.Code != 400 {
			t.Fatalf("validation %s: want 400 got %d", body, rec.Code)
		}
	}
}

func TestRC21WebmailLoginCookieNoCSRFBlock(t *testing.T) {
	// A browser holding unrelated panel-host cookies but sending no
	// bearer token / X-Requested-With must still reach the public
	// webmail login handler (exempt like /auth/login), not get 403.
	h := rc21App(t, false)
	req := httptest.NewRequest("POST", "/api/v1/public/webmail/login",
		strings.NewReader(`{"email":"info@shop.example.com","password":"whatever"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "unrelated", Value: "1"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 503 { // not installed in this test app
		t.Fatalf("cookie request to webmail login: want 503, got %d %s",
			rec.Code, rec.Body.String())
	}
}
