// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.9.0 OIDC ID-token verification via JWKS (RS256).
//
// The v0.8.0 SSO callback exchanges the code and trusts the userinfo
// endpoint; it discards the id_token. This file adds real ID-token
// verification: discovery ({issuer}/.well-known/openid-configuration ->
// jwks_uri), JWKS fetch with a 1-hour cache (forced refresh once on an
// unknown kid, for key rotation), RS256 signature check, and
// exp/nbf/iss/aud validation.
//
// It is exposed as POST /api/v1/sso/verify-id-token (admin) so an
// operator can test an IdP end to end, and the SSO callback
// (handlers_v8b.go) now calls verifyIDToken on the id_token from the
// token response, requiring claims email == userinfo email. A token
// response without an id_token is rejected there unless the admin
// explicitly enabled sso.allow_userinfo_only (default off).

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const jwksCacheTTL = time.Hour
const idTokenClockSkew = 60 * time.Second

type idTokenClaims struct {
	Issuer        string   `json:"iss"`
	Subject       string   `json:"sub"`
	Audience      []string `json:"-"`
	Email         string   `json:"email,omitempty"`
	EmailVerified bool     `json:"email_verified,omitempty"`
	ExpiresAt     int64    `json:"exp"`
	IssuedAt      int64    `json:"iat,omitempty"`
	NotBefore     int64    `json:"nbf,omitempty"`
}

type jwksCache struct {
	mu        sync.Mutex
	client    *http.Client
	now       func() time.Time
	issuer    string
	jwksURI   string
	keys      map[string]*rsa.PublicKey
	fetchedAt time.Time
}

func newJWKSCache(client *http.Client) *jwksCache {
	if client == nil {
		client = externalHTTP
	}
	return &jwksCache{client: client, now: time.Now, keys: map[string]*rsa.PublicKey{}}
}

// issuerURLAllowed mirrors the SSO settings rule: https, except loopback
// test IdPs.
func issuerURLAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	return u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")
}

func (c *jwksCache) fetchJSON(ctx context.Context, url string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s returned %d", url, resp.StatusCode)
	}
	return json.Unmarshal(raw, dst)
}

// refreshLocked re-runs discovery + JWKS fetch. Caller holds c.mu.
func (c *jwksCache) refreshLocked(ctx context.Context, issuer string) error {
	var doc oidcDiscovery
	discoveryURL := strings.TrimSuffix(issuer, "/") + "/.well-known/openid-configuration"
	if err := c.fetchJSON(ctx, discoveryURL, &doc); err != nil {
		return fmt.Errorf("OIDC discovery: %w", err)
	}
	if doc.JWKSURI == "" {
		return fmt.Errorf("OIDC discovery document has no jwks_uri")
	}
	if !issuerURLAllowed(doc.JWKSURI) {
		return fmt.Errorf("jwks_uri %q is not https (http only for loopback test IdP)", doc.JWKSURI)
	}
	var jwks struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := c.fetchJSON(ctx, doc.JWKSURI, &jwks); err != nil {
		return fmt.Errorf("JWKS fetch: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range jwks.Keys {
		if k.Kty != "RSA" || k.Kid == "" {
			continue
		}
		nBytes, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			continue
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil || len(eBytes) == 0 || len(eBytes) > 4 {
			continue
		}
		e := 0
		for _, b := range eBytes {
			e = e<<8 | int(b)
		}
		if e < 3 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: e}
	}
	if len(keys) == 0 {
		return fmt.Errorf("JWKS document contains no usable RSA keys")
	}
	c.issuer, c.jwksURI, c.keys, c.fetchedAt = issuer, doc.JWKSURI, keys, c.now()
	return nil
}

// keyFor returns the RSA key for kid, refreshing the cache when stale,
// when the issuer changed, or once when the kid is unknown (rotation).
func (c *jwksCache) keyFor(ctx context.Context, issuer, kid string) (*rsa.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fresh := c.issuer == issuer && c.now().Sub(c.fetchedAt) < jwksCacheTTL
	if !fresh {
		if err := c.refreshLocked(ctx, issuer); err != nil {
			return nil, err
		}
	}
	if key, ok := c.keys[kid]; ok {
		return key, nil
	}
	if fresh {
		// Unknown kid with a fresh cache: the IdP may have rotated keys.
		if err := c.refreshLocked(ctx, issuer); err != nil {
			return nil, err
		}
		if key, ok := c.keys[kid]; ok {
			return key, nil
		}
	}
	return nil, fmt.Errorf("unknown kid %q in JWKS for issuer %s", kid, issuer)
}

// verifyIDToken verifies an RS256 ID token against the issuer's JWKS and
// validates exp/nbf/iss/aud. audience may be empty to skip the aud check
// (the admin test endpoint passes the configured client_id by default).
func (c *jwksCache) verifyIDToken(ctx context.Context, issuer, audience, token string) (*idTokenClaims, error) {
	issuer = strings.TrimSuffix(strings.TrimSpace(issuer), "/")
	if issuer == "" {
		return nil, fmt.Errorf("issuer is not configured")
	}
	if !issuerURLAllowed(issuer) {
		return nil, fmt.Errorf("issuer must be https (http only for loopback test IdP)")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("id_token is not a JWT (expected 3 segments)")
	}
	headerRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("id_token header is not base64url")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
		Typ string `json:"typ"`
	}
	if json.Unmarshal(headerRaw, &header) != nil {
		return nil, fmt.Errorf("id_token header is not JSON")
	}
	if header.Alg != "RS256" {
		return nil, fmt.Errorf("id_token alg %q is not allowed (RS256 only)", header.Alg)
	}
	if header.Kid == "" {
		return nil, fmt.Errorf("id_token header has no kid")
	}
	key, err := c.keyFor(ctx, issuer, header.Kid)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("id_token signature is not base64url")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig); err != nil {
		return nil, fmt.Errorf("id_token signature does not verify")
	}
	claimsRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("id_token claims are not base64url")
	}
	var raw struct {
		Issuer        string          `json:"iss"`
		Subject       string          `json:"sub"`
		Audience      json.RawMessage `json:"aud"`
		Email         string          `json:"email"`
		EmailVerified bool            `json:"email_verified"`
		ExpiresAt     int64           `json:"exp"`
		IssuedAt      int64           `json:"iat"`
		NotBefore     int64           `json:"nbf"`
	}
	if json.Unmarshal(claimsRaw, &raw) != nil {
		return nil, fmt.Errorf("id_token claims are not JSON")
	}
	claims := &idTokenClaims{
		Issuer: raw.Issuer, Subject: raw.Subject, Email: raw.Email,
		EmailVerified: raw.EmailVerified, ExpiresAt: raw.ExpiresAt,
		IssuedAt: raw.IssuedAt, NotBefore: raw.NotBefore,
	}
	// aud may be a string or an array of strings (OIDC Core 2).
	var audOne string
	if json.Unmarshal(raw.Audience, &audOne) == nil && audOne != "" {
		claims.Audience = []string{audOne}
	} else {
		_ = json.Unmarshal(raw.Audience, &claims.Audience)
	}
	now := c.now()
	if claims.ExpiresAt == 0 {
		return nil, fmt.Errorf("id_token has no exp claim")
	}
	if now.After(time.Unix(claims.ExpiresAt, 0).Add(idTokenClockSkew)) {
		return nil, fmt.Errorf("id_token is expired")
	}
	if claims.NotBefore != 0 && now.Add(idTokenClockSkew).Before(time.Unix(claims.NotBefore, 0)) {
		return nil, fmt.Errorf("id_token is not valid yet (nbf)")
	}
	if strings.TrimSuffix(claims.Issuer, "/") != issuer {
		return nil, fmt.Errorf("id_token iss %q does not match configured issuer %q", claims.Issuer, issuer)
	}
	if audience != "" {
		ok := false
		for _, aud := range claims.Audience {
			if aud == audience {
				ok = true
			}
		}
		if !ok {
			return nil, fmt.Errorf("id_token aud %v does not include client_id %q", claims.Audience, audience)
		}
	}
	return claims, nil
}
