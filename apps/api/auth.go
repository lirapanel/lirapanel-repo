// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

// Password hashing: Argon2id (OWASP-recommended parameters for interactive
// login). Plaintext passwords are never stored.
const (
	argonTime    = 3
	argonMemory  = 64 * 1024 // KiB
	argonThreads = 2
	argonKeyLen  = 32
	saltLen      = 16
)

func hashPassword(password string) (hash, salt string) {
	b := make([]byte, saltLen)
	_, _ = rand.Read(b)
	salt = base64.RawStdEncoding.EncodeToString(b)
	key := argon2.IDKey([]byte(password), b, argonTime, argonMemory, argonThreads, argonKeyLen)
	return base64.RawStdEncoding.EncodeToString(key), salt
}

func verifyPassword(password, hash, salt string) bool {
	saltBytes, err := base64.RawStdEncoding.DecodeString(salt)
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(hash)
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), saltBytes, argonTime, argonMemory, argonThreads, argonKeyLen)
	return subtle.ConstantTimeCompare(got, want) == 1
}

type sessionStore struct {
	mu       sync.Mutex
	sessions map[string]session
}

func newSessionStore() *sessionStore { return &sessionStore{sessions: map[string]session{}} }

func (s *sessionStore) create(userID string) string { return s.createWithMeta(userID, "", "") }

func (s *sessionStore) createWithMeta(userID, ip, ua string) string {
	return s.createSession(session{UserID: userID, IP: ip, UserAgent: ua}, 12*time.Hour)
}

// createImpersonation creates a shorter-lived (2h) session for targetID
// marked with the impersonating admin/reseller (rc5).
func (s *sessionStore) createImpersonation(targetID string, actor *User, ip, ua string) string {
	return s.createSession(session{UserID: targetID, IP: ip, UserAgent: ua,
		ImpersonatorID: actor.ID, ImpersonatorEmail: actor.Email, ImpersonatorName: actor.Name},
		2*time.Hour)
}

func (s *sessionStore) createSession(sess session, ttl time.Duration) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := hex.EncodeToString(b)
	idb := make([]byte, 6)
	_, _ = rand.Read(idb)
	sess.ID = "ses_" + hex.EncodeToString(idb)
	sess.ExpiresAt = time.Now().Add(ttl)
	sess.CreatedAt = time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[token] = sess
	return token
}

// lookupSession returns the full session record (rc5: impersonation state).
// API tokens are not sessions and never resolve here.
func (s *sessionStore) lookupSession(token string) (session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[token]
	if !ok || time.Now().After(sess.ExpiresAt) {
		delete(s.sessions, token)
		return session{}, false
	}
	return sess, true
}

// list returns public session info for a user (never the token itself).
func (s *sessionStore) list(userID, currentToken string) []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []map[string]any{}
	for tok, sess := range s.sessions {
		if sess.UserID != userID || time.Now().After(sess.ExpiresAt) {
			continue
		}
		out = append(out, map[string]any{"id": sess.ID, "ip": sess.IP, "user_agent": sess.UserAgent,
			"created_at": sess.CreatedAt, "expires_at": sess.ExpiresAt, "current": tok == currentToken,
			"impersonated": sess.ImpersonatorID != "", "impersonator_email": sess.ImpersonatorEmail})
	}
	return out
}

func (s *sessionStore) revokeByID(userID, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for tok, sess := range s.sessions {
		if sess.UserID == userID && sess.ID == id {
			delete(s.sessions, tok)
			return true
		}
	}
	return false
}

func (s *sessionStore) lookup(token string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[token]
	if !ok || time.Now().After(sess.ExpiresAt) {
		delete(s.sessions, token)
		return "", false
	}
	return sess.UserID, true
}

func (s *sessionStore) deleteUserExcept(userID, keep string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for tok, sess := range s.sessions {
		if sess.UserID == userID && tok != keep {
			delete(s.sessions, tok)
		}
	}
}
func (s *sessionStore) deleteUser(userID string) { s.deleteUserExcept(userID, "") }
func (s *sessionStore) delete(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, token)
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	return ""
}

// requireAuth resolves the bearer token to a user and stores it in context.
func (a *app) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := bearerToken(r)
		userID, ok := a.sessions.lookup(tok)
		if !ok {
			// v0.7.0 scoped API tokens (lpat_..., legacy vpat_... accepted) for CLI/automation.
			// rc24: API tokens are exempt from panel port routing —
			// automation may call :2087 or :2083 (panel_port_rc24.go).
			if u, scopes, tokOK := a.apiTokenUser(tok); tokOK {
				if !scopeAllows(scopes, r.Method, r.URL.Path) {
					writeError(w, r, http.StatusForbidden, "insufficient_scope",
						"This API token's scopes do not allow "+r.Method+" "+r.URL.Path)
					return
				}
				next(w, r.WithContext(withUser(r.Context(), u)))
				return
			}
			writeError(w, r, http.StatusUnauthorized, "unauthorized", "Missing or expired bearer token")
			return
		}
		user, ok := a.store.UserByID(userID)
		if ok && user.Status == "suspended" {
			writeError(w, r, http.StatusForbidden, "account_suspended", "This account is suspended. Contact your hosting provider.")
			return
		}
		if !ok {
			writeError(w, r, http.StatusUnauthorized, "unauthorized", "Session user no longer exists")
			return
		}
		// rc24 panel port routing for browser sessions: admin
		// sessions belong on :2087, user/reseller on :2083. An
		// impersonated session is judged by the impersonator's
		// role (admin impersonating a customer stays on :2087,
		// reseller impersonating stays on :2083). No/other
		// X-Lira-Panel-Port (panel domain :443, demo :8080,
		// direct :8090) allows every role.
		if port := panelPort(r); port == panelAdminPort || port == panelUserPort {
			role := user.Role
			if sess, isSession := a.sessions.lookupSession(tok); isSession && sess.ImpersonatorID != "" {
				if actor, found := a.store.UserByID(sess.ImpersonatorID); found {
					role = actor.Role
				}
			}
			if !panelPortAllowed(port, role) {
				writeWrongPanelPort(w, r, role)
				return
			}
		}
		// rc5: an impersonated session acts as the target for support, but
		// must never take over the account: no password change, no 2FA
		// changes, no new API tokens. (Impersonation chaining is blocked
		// in handleImpersonate.)
		if sess, isSession := a.sessions.lookupSession(tok); isSession && sess.ImpersonatorID != "" &&
			r.Method != http.MethodGet {
			p := r.URL.Path
			if p == "/api/v1/auth/change-password" || p == "/api/v1/api-tokens" ||
				strings.HasPrefix(p, "/api/v1/auth/2fa/") {
				writeError(w, r, http.StatusForbidden, "impersonation_restricted",
					"This action is disabled while impersonating an account")
				return
			}
		}
		next(w, r.WithContext(withUser(r.Context(), user)))
	}
}

// requireRole is RBAC middleware: only the listed roles may proceed.
func (a *app) requireRole(roles ...Role) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return a.requireAuth(func(w http.ResponseWriter, r *http.Request) {
			user := userFrom(r.Context())
			for _, role := range roles {
				if user.Role == role {
					next(w, r)
					return
				}
			}
			writeError(w, r, http.StatusForbidden, "forbidden", "Your role does not allow this action")
		})
	}
}

// canAccessOrg enforces tenant isolation: super_admin sees every
// organization; everyone else only their own.
func canAccessOrg(user *User, orgID string) bool {
	return user.Role == RoleSuperAdmin || user.OrganizationID == orgID
}
