// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc21 backend: public (no panel auth) webmail login bridge.
//
// The panel-styled webmail login page POSTs the mailbox address +
// password to POST /api/v1/public/webmail/login; this handler logs
// into the real Roundcube server-side (GET login page with a cookie
// jar, extract the _token CSRF field, POST the Roundcube login form),
// then forwards Roundcube's Set-Cookie headers to the browser so the
// redirect to /webmail/?_task=mail lands in the inbox already signed
// in. The password is used only for that one upstream form POST: it
// is never logged, stored, or echoed back.
//
// Base URL resolution for the server-side fetch, in order:
//  1. LIRA_ROUNDCUBE_INTERNAL_URL — operator/test override for the
//     internal address (e.g. https://127.0.0.1:2083/webmail behind
//     the user panel nginx vhost). Never returned to the browser.
//  2. LIRA_WEBMAIL_URL when it is an absolute http(s) URL.
//  3. The absolute URL from webmailInfo (configured webmail domain
//     or panel_hostname + /webmail).
//  4. /webmail on the same host as the incoming request.
//
// Honest limits: the forwarded cookies only work same-host (the
// redirect is always the relative /webmail/?_task=mail, matching the
// panel vhost which serves Roundcube there). If Roundcube is
// configured with ip_check, its session is bound to the address the
// panel fetched from (often 127.0.0.1) and the browser may be asked
// to sign in again — disable ip_check or trust the proxy headers
// sent here (X-Forwarded-For / X-Real-IP). Demo mode never bridges:
// it returns an honest 503.

import (
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	rc21WebmailRedirect = "/webmail/?_task=mail"
	rc21WebmailFallback = "You can still sign in directly in WebMail, or use any IMAP mail app with the full mailbox address + password."
	rc21DemoNote        = "Demo mode: webmail login is disabled in the demo — no mailbox is contacted. On a real install this signs you into WebMail."
)

// --- Public status -----------------------------------------------------------

// handlePublicWebmailRC21 serves GET /api/v1/public/webmail with no
// panel auth: only installed/status/url/note (from webmailInfo) plus
// demo/login_available flags. No settings, domains or other
// server internals are exposed.
func (a *app) handlePublicWebmailRC21(w http.ResponseWriter, r *http.Request) {
	info := a.webmailInfo()
	installed, _ := info["installed"].(bool)
	status, _ := info["status"].(string)
	webmailURL, _ := info["url"].(string)
	note, _ := info["note"].(string)
	if getenv("LIRA_ROUNDCUBE_INTERNAL_URL") != "" && !a.demo {
		// An explicit internal Roundcube address means the operator
		// wired webmail up even if dir detection missed it.
		installed, status = true, "installed"
		note = "Open webmail and sign in with the full mailbox address + password."
	}
	loginAvailable := installed && !a.demo
	if a.demo {
		installed, status, note = false, "demo", rc21DemoNote
	}
	data := map[string]any{
		"installed": installed, "status": status, "url": webmailURL,
		"webmail_url": webmailURL, "note": note,
		"demo": a.demo, "login_available": loginAvailable,
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "data": data,
		"installed": installed, "status": status, "url": webmailURL,
		"webmail_url": webmailURL, "note": note,
		"demo": a.demo, "login_available": loginAvailable,
	})
}

// --- Rate limit (per IP + email, in-memory) ----------------------------------

const (
	rc21LoginMaxAttempts = 10
	rc21LoginWindow      = 10 * time.Minute
)

var rc21LoginLimiter = struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}{hits: map[string][]time.Time{}}

// rc21AllowWebmailLogin records one attempt for ip+email and reports
// whether it is within 10 attempts / 10 minutes. The second return
// value is the Retry-After seconds when limited.
func rc21AllowWebmailLogin(ip, email string, now time.Time) (bool, int) {
	key := ip + "\x00" + strings.ToLower(strings.TrimSpace(email))
	rc21LoginLimiter.mu.Lock()
	defer rc21LoginLimiter.mu.Unlock()
	cutoff := now.Add(-rc21LoginWindow)
	kept := rc21LoginLimiter.hits[key][:0]
	for _, ts := range rc21LoginLimiter.hits[key] {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= rc21LoginMaxAttempts {
		rc21LoginLimiter.hits[key] = kept
		retry := int(kept[0].Add(rc21LoginWindow).Sub(now).Seconds()) + 1
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}
	rc21LoginLimiter.hits[key] = append(kept, now)
	// Opportunistic prune so the map cannot grow without bound.
	if len(rc21LoginLimiter.hits) > 10000 {
		for k, v := range rc21LoginLimiter.hits {
			fresh := v[:0]
			for _, ts := range v {
				if ts.After(cutoff) {
					fresh = append(fresh, ts)
				}
			}
			if len(fresh) == 0 {
				delete(rc21LoginLimiter.hits, k)
			} else {
				rc21LoginLimiter.hits[k] = fresh
			}
		}
	}
	return true, 0
}

// rc21ResetWebmailRateLimit clears the limiter (tests).
func rc21ResetWebmailRateLimit() {
	rc21LoginLimiter.mu.Lock()
	defer rc21LoginLimiter.mu.Unlock()
	rc21LoginLimiter.hits = map[string][]time.Time{}
}

// --- Login bridge --------------------------------------------------------------

type rc21WebmailLoginBody struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	// Timezone is optional (IANA name from the browser, e.g.
	// "Europe/Berlin"); forwarded as Roundcube's _timezone.
	Timezone string `json:"timezone"`
}

// rc21WebmailError writes the panel error envelope plus ok:false and
// the honest fallback fields the login page can show verbatim.
func (a *app) rc21WebmailError(w http.ResponseWriter, r *http.Request,
	status int, code, message string) {
	info := a.webmailInfo()
	installed, _ := info["installed"].(bool)
	webmailURL, _ := info["url"].(string)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]any{
		"ok": false,
		"error": map[string]any{
			"code": code, "message": message,
			"request_id": requestIDFrom(r.Context()),
		},
		"message":   message,
		"note":      rc21WebmailFallback,
		"url":       webmailURL,
		"installed": installed && !a.demo,
		"demo":      a.demo,
	})
}

var rc21TimezoneRe = regexp.MustCompile(`^[A-Za-z0-9/_+\-]{1,64}$`)

func (a *app) handlePublicWebmailLoginRC21(w http.ResponseWriter, r *http.Request) {
	var body rc21WebmailLoginBody
	if !decodeJSON(w, r, &body) {
		return
	}
	email := strings.TrimSpace(body.Email)
	if len(email) > 254 || !strings.Contains(email, "@") ||
		strings.ContainsAny(email, " \t\r\n") ||
		strings.HasPrefix(email, "@") || strings.HasSuffix(email, "@") {
		writeError(w, r, http.StatusBadRequest, "validation",
			"Enter the full mailbox address, like you@yourdomain.com")
		return
	}
	if body.Password == "" || len(body.Password) > 1024 {
		writeError(w, r, http.StatusBadRequest, "validation",
			"Enter the mailbox password")
		return
	}
	timezone := strings.TrimSpace(body.Timezone)
	if timezone == "" || !rc21TimezoneRe.MatchString(timezone) {
		timezone = "UTC"
	}

	if a.demo {
		a.rc21WebmailError(w, r, http.StatusServiceUnavailable,
			"webmail_demo", rc21DemoNote)
		return
	}
	info := a.webmailInfo()
	installed, _ := info["installed"].(bool)
	if !installed && getenv("LIRA_ROUNDCUBE_INTERNAL_URL") == "" {
		a.rc21WebmailError(w, r, http.StatusServiceUnavailable,
			"webmail_not_installed",
			"WebMail is not installed on this server yet — install/upgrade with --with-webmail. "+rc21WebmailFallback)
		return
	}
	if ok, retry := rc21AllowWebmailLogin(clientIP(r), email, time.Now()); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		a.rc21WebmailError(w, r, http.StatusTooManyRequests, "rate_limited",
			"Too many webmail login attempts. Wait a few minutes and try again.")
		return
	}

	base, err := a.rc21RoundcubeBase(r)
	if err != nil {
		a.log.Info("webmail login", "result", "bad_base_url", "ip", clientIP(r))
		a.rc21WebmailError(w, r, http.StatusServiceUnavailable,
			"webmail_unavailable",
			"Webmail is not reachable from the panel right now. "+rc21WebmailFallback)
		return
	}

	cookies, outcome := a.rc21RoundcubeLogin(r, base, email, body.Password, timezone)
	// Never log the password (or the email); result + IP only.
	a.log.Info("webmail login", "result", outcome, "ip", clientIP(r))
	switch outcome {
	case "ok":
		for _, c := range cookies {
			http.SetCookie(w, c)
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"redirect_url": rc21WebmailRedirect,
			"message":      "Signed in to webmail.",
		})
	case "bad_credentials":
		a.rc21WebmailError(w, r, http.StatusUnauthorized,
			"invalid_credentials",
			"Webmail sign-in failed — check the mailbox address and password and try again.")
	default: // unreachable / unexpected upstream response
		a.rc21WebmailError(w, r, http.StatusServiceUnavailable,
			"webmail_unavailable",
			"WebMail could not be reached or returned an unexpected response. "+rc21WebmailFallback)
	}
}

// rc21RoundcubeBase resolves the server-side Roundcube base URL
// (see the file comment for the order). The returned URL always has
// a trailing slash on its path.
func (a *app) rc21RoundcubeBase(r *http.Request) (*url.URL, error) {
	candidates := []string{getenv("LIRA_ROUNDCUBE_INTERNAL_URL"),
		getenv("LIRA_WEBMAIL_URL")}
	if infoURL, _ := a.webmailInfo()["url"].(string); infoURL != "" {
		candidates = append(candidates, infoURL)
	}
	for _, cand := range candidates {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		u, err := url.Parse(cand)
		if err != nil || u.Host == "" ||
			(u.Scheme != "http" && u.Scheme != "https") {
			continue // relative or invalid: fall through to same-host
		}
		u.RawQuery, u.Fragment = "", ""
		if !strings.HasSuffix(u.Path, "/") {
			u.Path += "/"
		}
		return u, nil
	}
	// Same host as the request, /webmail on the panel vhost.
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		return nil, errRC21NoBase
	}
	return &url.URL{Scheme: scheme, Host: host, Path: "/webmail/"}, nil
}

var errRC21NoBase = &rc21Error{"no webmail base URL"}

type rc21Error struct{ s string }

func (e *rc21Error) Error() string { return e.s }

// rc21RoundcubeLogin performs the Roundcube form login and returns
// the cookies to forward on success plus an outcome string:
// "ok", "bad_credentials" or "unavailable".
func (a *app) rc21RoundcubeLogin(r *http.Request, base *url.URL,
	email, password, timezone string) ([]*http.Cookie, string) {
	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Timeout: 15 * time.Second,
		Jar:     jar,
		// Redirects are inspected manually: a _task=mail redirect is
		// the success signal, and every hop's Set-Cookie must be
		// captured for forwarding (the jar drops cookie attributes).
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	var captured []*http.Cookie
	capture := func(resp *http.Response) {
		captured = append(captured, resp.Cookies()...)
	}
	newReq := func(method, rawURL string, form url.Values) (*http.Request, error) {
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, err := http.NewRequestWithContext(r.Context(), method, rawURL, body)
		if err != nil {
			return nil, err
		}
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		if ua := r.UserAgent(); ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		// Best effort for Roundcube ip_check / proxy-aware setups.
		if ip := clientIP(r); ip != "" {
			req.Header.Set("X-Forwarded-For", ip)
			req.Header.Set("X-Real-IP", ip)
		}
		return req, nil
	}
	readBody := func(resp *http.Response) string {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return string(b)
	}

	// 1. GET the login page (following same-server redirects such as
	// /webmail -> /webmail/), collecting pre-auth cookies.
	loginURL := base.String()
	var page string
	for hop := 0; ; hop++ {
		req, err := newReq(http.MethodGet, loginURL, nil)
		if err != nil {
			return nil, "unavailable"
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, "unavailable"
		}
		capture(resp)
		if isRedirect(resp.StatusCode) && hop < 3 {
			loc := resp.Header.Get("Location")
			_ = readBody(resp)
			next, err := resolveSameServer(base, loginURL, loc)
			if err != nil {
				return nil, "unavailable"
			}
			loginURL = next
			continue
		}
		page = readBody(resp)
		if resp.StatusCode != http.StatusOK {
			return nil, "unavailable"
		}
		break
	}
	token := rc21ExtractRoundcubeToken(page)
	if token == "" || !rc21HasLoginForm(page) {
		// Not a Roundcube login page (404 shell, SPA fallback,
		// maintenance page, ...): honest 503, never a fake success.
		return nil, "unavailable"
	}

	// 2. POST the Roundcube login form.
	form := url.Values{
		"_task":     {"login"},
		"_action":   {"login"},
		"_timezone": {timezone},
		"_url":      {"_task=mail"},
		"_token":    {token},
		"_user":     {email},
		"_pass":     {password},
	}
	postURL := loginURL
	if u, err := url.Parse(loginURL); err == nil {
		q := u.Query()
		q.Set("_task", "login")
		u.RawQuery = q.Encode()
		postURL = u.String()
	}
	req, err := newReq(http.MethodPost, postURL, form)
	if err != nil {
		return nil, "unavailable"
	}
	req.Header.Set("Referer", loginURL)
	resp, err := client.Do(req)
	if err != nil {
		return nil, "unavailable"
	}
	capture(resp)
	body := readBody(resp)

	// 3. Detect the outcome.
	if isRedirect(resp.StatusCode) {
		loc := resp.Header.Get("Location")
		task := rc21TaskFromLocation(loc)
		switch {
		case task == "mail" || (task != "" && task != "login"):
			return rc21ForwardCookies(captured, r), "ok"
		case task == "login":
			return nil, "bad_credentials"
		case rc21HasAuthCookie(resp.Cookies()):
			return rc21ForwardCookies(captured, r), "ok"
		default:
			// Redirect somewhere unrecognised with no auth cookie:
			// do not claim success.
			return nil, "unavailable"
		}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "unavailable"
	}
	if rc21HasLoginForm(body) {
		// Roundcube re-renders the login form on wrong credentials.
		return nil, "bad_credentials"
	}
	if rc21HasAuthCookie(resp.Cookies()) ||
		strings.Contains(body, "_task=mail") ||
		strings.Contains(body, "_task=logout") {
		return rc21ForwardCookies(captured, r), "ok"
	}
	return nil, "unavailable"
}

func isRedirect(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// resolveSameServer resolves a redirect Location against the current
// URL but rewrites scheme/host to the base's, so an internal fetch
// never hairpins out to the public address (or anywhere else).
func resolveSameServer(base *url.URL, current, loc string) (string, error) {
	if strings.TrimSpace(loc) == "" {
		return "", errRC21NoBase
	}
	cur, err := url.Parse(current)
	if err != nil {
		return "", err
	}
	ref, err := url.Parse(loc)
	if err != nil {
		return "", err
	}
	next := cur.ResolveReference(ref)
	next.Scheme, next.Host = base.Scheme, base.Host
	return next.String(), nil
}

// rc21TaskFromLocation returns the _task query value of a redirect
// Location ("" when absent/unparseable).
func rc21TaskFromLocation(loc string) string {
	u, err := url.Parse(loc)
	if err != nil {
		return ""
	}
	return u.Query().Get("_task")
}

var (
	rc21TokenNameFirstRe  = regexp.MustCompile(`(?is)<input[^>]*\bname\s*=\s*["']_token["'][^>]*\bvalue\s*=\s*["']([^"']*)["']`)
	rc21TokenValueFirstRe = regexp.MustCompile(`(?is)<input[^>]*\bvalue\s*=\s*["']([^"']*)["'][^>]*\bname\s*=\s*["']_token["']`)
	rc21RequestTokenRe    = regexp.MustCompile(`(?is)["']request_token["']\s*:\s*["']([^"']+)["']`)
)

// rc21ExtractRoundcubeToken pulls the login CSRF token out of a
// Roundcube login page: the hidden _token input (either attribute
// order) or the request_token value in its JS env block.
func rc21ExtractRoundcubeToken(page string) string {
	for _, re := range []*regexp.Regexp{
		rc21TokenNameFirstRe, rc21TokenValueFirstRe, rc21RequestTokenRe,
	} {
		if m := re.FindStringSubmatch(page); m != nil && m[1] != "" {
			return html.UnescapeString(m[1])
		}
	}
	return ""
}

// rc21HasLoginForm reports whether the page still shows the
// Roundcube login form (username + password fields).
func rc21HasLoginForm(page string) bool {
	return (strings.Contains(page, `name="_pass"`) ||
		strings.Contains(page, "name='_pass'")) &&
		(strings.Contains(page, `name="_user"`) ||
			strings.Contains(page, "name='_user'"))
}

func rc21HasAuthCookie(cookies []*http.Cookie) bool {
	for _, c := range cookies {
		if strings.Contains(strings.ToLower(c.Name), "auth") && c.Value != "" {
			return true
		}
	}
	return false
}

// rc21ForwardCookies prepares captured Roundcube cookies for the
// browser: last value per name wins, Domain is stripped (host-only
// cookie for the panel host), Path is normalised under /webmail/,
// HttpOnly is forced, Secure is added when the browser-facing
// request is HTTPS, and SameSite=Lax is set when upstream sent none.
func rc21ForwardCookies(captured []*http.Cookie, r *http.Request) []*http.Cookie {
	https := r.TLS != nil ||
		strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	order := []string{}
	byName := map[string]*http.Cookie{}
	for _, c := range captured {
		if c == nil || c.Name == "" {
			continue
		}
		out := *c
		out.Domain = ""
		out.Raw, out.RawExpires, out.Unparsed = "", "", nil
		if out.Path != "/webmail" && !strings.HasPrefix(out.Path, "/webmail/") {
			out.Path = "/webmail/"
		}
		out.HttpOnly = true
		if https {
			out.Secure = true
		}
		if out.SameSite == http.SameSiteDefaultMode {
			out.SameSite = http.SameSiteLaxMode
		}
		if _, seen := byName[out.Name]; !seen {
			order = append(order, out.Name)
		}
		cp := out
		byName[out.Name] = &cp
	}
	cookies := make([]*http.Cookie, 0, len(order))
	for _, name := range order {
		cookies = append(cookies, byName[name])
	}
	return cookies
}
