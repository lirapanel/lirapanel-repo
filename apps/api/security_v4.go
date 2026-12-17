// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.4.0 security: TOTP two-factor authentication (RFC 6238), recovery
// codes (hashed), audit log + login history recording.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// --- TOTP --------------------------------------------------------------------

func newTOTPSecret() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
}

func totpCode(secret string, t time.Time) (string, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).
		DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil {
		return "", err
	}
	counter := uint64(t.Unix() / 30)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset])&0x7f)<<24 | uint32(sum[offset+1])<<16 |
		uint32(sum[offset+2])<<8 | uint32(sum[offset+3])
	return fmt.Sprintf("%06d", code%1000000), nil
}

// verifyTOTP accepts the current 30s window ±1 step for clock drift.
func verifyTOTP(secret, code string, now time.Time) bool {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return false
	}
	for _, delta := range []time.Duration{-30 * time.Second, 0, 30 * time.Second} {
		want, err := totpCode(secret, now.Add(delta))
		if err == nil && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return true
		}
	}
	return false
}

func totpURL(secret, email string) string {
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", appName())
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return "otpauth://totp/" + url.PathEscape(appName()+":"+email) + "?" + q.Encode()
}

// Recovery codes: high-entropy, shown once, stored only as SHA-256 hashes.
func newRecoveryCodes(n int) (plain, hashes []string) {
	for i := 0; i < n; i++ {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		code := strings.ToUpper(hex.EncodeToString(b))
		code = code[:4] + "-" + code[4:8] + "-" + code[8:]
		plain = append(plain, code)
		hashes = append(hashes, hashRecoveryCode(code))
	}
	return plain, hashes
}
func hashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))))
	return hex.EncodeToString(sum[:])
}

// consumeRecoveryCode checks and burns a recovery code. Returns updated
// hash list when valid.
func consumeRecoveryCode(hashes []string, code string) ([]string, bool) {
	want := hashRecoveryCode(code)
	for i, h := range hashes {
		if subtle.ConstantTimeCompare([]byte(h), []byte(want)) == 1 {
			return append(append([]string{}, hashes[:i]...), hashes[i+1:]...), true
		}
	}
	return hashes, false
}

// --- Audit + login history ---------------------------------------------------

func clientIP(r *http.Request) string {
	// rc2: X-Forwarded-For is client-spoofable, so it is honoured
	// only when the operator sets LIRA_TRUST_PROXY=1 (panel behind a
	// proxy that overwrites the header). Otherwise audit/login
	// history would record an attacker-chosen IP.
	if envBool("LIRA_TRUST_PROXY") {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			return strings.TrimSpace(strings.Split(xff, ",")[0])
		}
	}
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i]
	}
	return strings.Trim(host, "[]")
}

// recordAudit appends to the audit log (capped in listing, newest first
// there). Detail must never contain passwords/secrets.
func (a *app) recordAudit(actor *User, action, target, detail, ip string) {
	org, email, owner := "", "", ""
	if actor != nil {
		org, email, owner = actor.OrganizationID, actor.Email, actor.ID
	}
	a.store.CreateResource("audit_logs", Resource{OrganizationID: org, OwnerID: owner,
		Fields: map[string]any{"action": action, "target": target, "detail": detail,
			"email": email, "ip": ip, "at": time.Now().UTC().Format(time.RFC3339)}})
}

func (a *app) recordLogin(email, ip string, success bool, detail string) {
	org, owner := "", ""
	if u, ok := a.store.UserByEmail(email); ok {
		org, owner = u.OrganizationID, u.ID
	}
	a.store.CreateResource("login_history", Resource{OrganizationID: org, OwnerID: owner,
		Fields: map[string]any{"email": email, "ip": ip, "success": success,
			"detail": detail, "at": time.Now().UTC().Format(time.RFC3339)}})
}

// statusRecorder captures the response status for audit middleware.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}
func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}
