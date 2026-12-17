// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.9.0 hardening middleware + system endpoints helpers.
//
//   - Rate limiting: fixed-window per client IP. Login bucket
//     LIRA_RATE_LOGIN_PER_MIN (default 10) for POST /api/v1/auth/login,
//     API bucket LIRA_RATE_API_PER_MIN (default 300) for other /api/v1/*
//     requests. 0 disables a bucket. 429 + Retry-After on excess.
//     Client IP is the TCP peer unless LIRA_TRUST_PROXY=1, in which case
//     X-Forwarded-For is honoured (only enable behind a proxy that sets
//     it — otherwise clients can spoof their way around the limiter).
//   - Security headers on every response, including a panel CSP.
//   - CSRF: the API authenticates with an Authorization: Bearer token,
//     which browsers never attach ambiently, so bearer requests are
//     CSRF-safe by construction. As defence in depth, a mutating
//     /api/v1/* request that carries cookies but no bearer token must
//     send X-Requested-With (a header cross-site forms cannot set), or
//     it is refused. Login/SSO endpoints are exempt (no session yet).
//   - mTLS gate: when LIRA_MTLS_ENABLED=1, /api/v1/agent/* on a
//     connection without a verified client certificate is refused here,
//     so the plain main listener cannot be used to bypass the mTLS
//     listener (LIRA_MTLS_ALLOW_MAIN_AGENT=1 disables this for migration).
//   - Plugin install signature policy (plugin_sign_v9.go).

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// v9State is per-app v0.9.0 runtime state (rate limiter, JWKS cache).
type v9State struct {
	limiter *rateLimiter
	jwks    *jwksCache
}

func (a *app) v9state() *v9State {
	a.v9Mu.Lock()
	defer a.v9Mu.Unlock()
	if a.v9 == nil {
		a.v9 = &v9State{
			limiter: newRateLimiterFromEnv(),
			jwks:    newJWKSCache(nil),
		}
	}
	return a.v9
}

// --- rate limiter -------------------------------------------------------------

type rateBucket struct {
	windowStart time.Time
	count       int
}

type rateLimiter struct {
	mu       sync.Mutex
	loginMax int
	apiMax   int
	buckets  map[string]*rateBucket
	now      func() time.Time
}

func envIntOr(key string, def int) int {
	if v := strings.TrimSpace(getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return def
}

func newRateLimiterFromEnv() *rateLimiter {
	return &rateLimiter{
		loginMax: envIntOr("LIRA_RATE_LOGIN_PER_MIN", 10),
		apiMax:   envIntOr("LIRA_RATE_API_PER_MIN", 300),
		buckets:  map[string]*rateBucket{},
		now:      time.Now,
	}
}

// allow records one request in the named bucket for ip and reports
// whether it is within limit per minute, plus seconds until reset.
func (l *rateLimiter) allow(bucket, ip string, limit int) (bool, int) {
	if limit <= 0 {
		return true, 0
	}
	now := l.now()
	key := bucket + "|" + ip
	l.mu.Lock()
	defer l.mu.Unlock()
	// Opportunistic cleanup so the map cannot grow without bound.
	if len(l.buckets) > 10000 {
		for k, b := range l.buckets {
			if now.Sub(b.windowStart) >= time.Minute {
				delete(l.buckets, k)
			}
		}
	}
	b, ok := l.buckets[key]
	if !ok || now.Sub(b.windowStart) >= time.Minute {
		l.buckets[key] = &rateBucket{windowStart: now, count: 1}
		return true, 0
	}
	if b.count >= limit {
		retry := int(time.Until(b.windowStart.Add(time.Minute)).Seconds()) + 1
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}
	b.count++
	return true, 0
}

func rateLimitClientIP(r *http.Request) string {
	if envBool("LIRA_TRUST_PROXY") {
		return clientIP(r)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// --- security headers ---------------------------------------------------------

// panelCSP is written for the panel SPA + JSON API on one origin:
// everything self-hosted, inline styles allowed (the UI uses style
// attributes), no framing, no plugins/objects, forms only to self.
const panelCSP = "default-src 'self'; script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; " +
	"font-src 'self' data:; connect-src 'self'; worker-src 'self' blob:; " +
	"frame-ancestors 'none'; base-uri 'self'; form-action 'self'; object-src 'none'"

func setSecurityHeaders(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", panelCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	// CSRF note header: bearer-token API, see file comment.
	h.Set("X-LiraPanel-CSRF", "bearer-token-api; cookie requests need X-Requested-With")
	if r.TLS != nil {
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
}

// --- middleware ---------------------------------------------------------------

func isMutating(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// v9Middleware wraps the whole mux (main listener and mTLS listener).
func (a *app) v9Middleware(next http.Handler) http.Handler {
	st := a.v9state()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w, r)
		path := r.URL.Path

		// Rate limiting (health checks exempt).
		if strings.HasPrefix(path, "/api/v1/") {
			bucket, limit := "api", st.limiter.apiMax
			if path == "/api/v1/auth/login" && r.Method == http.MethodPost {
				bucket, limit = "login", st.limiter.loginMax
			}
			if ok, retry := st.limiter.allow(bucket, rateLimitClientIP(r), limit); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(retry))
				writeError(w, r, http.StatusTooManyRequests, "rate_limited",
					"Too many requests. Retry after "+strconv.Itoa(retry)+" seconds.")
				return
			}
		}

		// mTLS gate for agent endpoints.
		if strings.HasPrefix(path, "/api/v1/agent/") {
			cfg := mtlsConfigFromEnv()
			if cfg.Enabled && !cfg.AllowMainAgent {
				hasCert := r.TLS != nil && len(r.TLS.PeerCertificates) > 0
				if !hasCert {
					writeError(w, r, http.StatusForbidden, "mtls_required",
						"Agent endpoints require mTLS: connect to the mTLS listener ("+cfg.Addr+
							") with a client certificate issued by the panel CA.")
					return
				}
			}
		}

		// CSRF defence in depth (see file comment). The two public
		// credential logins (panel + rc21 webmail bridge) are exempt
		// like each other: they take a JSON body (cross-origin simple
		// requests cannot send one) and authenticate by the supplied
		// password, not by any cookie the browser may also send.
		if isMutating(r.Method) && strings.HasPrefix(path, "/api/v1/") &&
			path != "/api/v1/auth/login" &&
			path != "/api/v1/public/webmail/login" &&
			!strings.HasPrefix(path, "/api/v1/sso/") {
			if bearerToken(r) == "" && r.Header.Get("X-Agent-Token") == "" &&
				len(r.Cookies()) > 0 && r.Header.Get("X-Requested-With") == "" {
				writeError(w, r, http.StatusForbidden, "csrf",
					"Cookie-authenticated mutating requests must send X-Requested-With. "+
						"The panel API normally uses Authorization: Bearer, which is CSRF-safe.")
				return
			}
		}

		// Plugin signature policy on the pre-existing install handler.
		if r.Method == http.MethodPost && path == "/api/v1/plugins/install" && bearerToken(r) != "" {
			a.interceptPluginInstall(w, r, next)
			return
		}

		next.ServeHTTP(w, r)
	})
}
