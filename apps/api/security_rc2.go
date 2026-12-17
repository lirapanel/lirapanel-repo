// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc2 security hardening: SSRF guard for outbound HTTP, login timing
// equalisation helpers, and CORS origin policy.
//
// SSRF model:
//   - Cloud metadata endpoints (169.254.169.254, fd00:ec2::254,
//     100.100.100.200, metadata.google.internal) and link-local /
//     multicast / unspecified addresses are ALWAYS blocked, for every
//     outbound client, including admin-configured ones (AI/cloud/SSO).
//   - Tenant-influenced URLs (uptime checks, notification webhooks)
//     additionally block loopback/private/CGNAT targets by default.
//     Self-hosted receivers on the same box/LAN are a legitimate use,
//     so an operator can opt in with LIRA_ALLOW_PRIVATE_OUTBOUND=1
//     (legacy VELO_ALLOW_PRIVATE_OUTBOUND also honoured). Metadata
//     stays blocked even then.
//   - The check runs in the dialer (net.Dialer.Control), i.e. after
//     DNS resolution on the actual IP being connected to, so DNS
//     rebinding to a private address is blocked too. Redirects are
//     re-validated and capped at 5.

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

var metadataIPs = map[string]bool{
	"169.254.169.254": true, // AWS/Azure/GCP/OpenStack IMDS
	"fd00:ec2::254":   true, // AWS IMDS IPv6
	"100.100.100.200": true, // Alibaba Cloud metadata
	"192.0.0.192":     true, // Oracle Cloud metadata (legacy)
}

var metadataHosts = map[string]bool{
	"metadata.google.internal": true,
	"metadata":                 true,
}

// ipBlocked reports whether dialing ip is forbidden. allowPrivate
// permits loopback/RFC1918/ULA/CGNAT (self-hosted services) but never
// metadata, link-local, multicast or unspecified addresses.
func ipBlocked(ip net.IP, allowPrivate bool) bool {
	if ip == nil {
		return true
	}
	if metadataIPs[ip.String()] {
		return true
	}
	if ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	if allowPrivate {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() {
		return true
	}
	// CGNAT 100.64.0.0/10 (not covered by IsPrivate).
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1]&0xc0 == 0x40 {
		return true
	}
	return false
}

// validateOutboundURL rejects non-http(s) URLs, URLs with embedded
// credentials, metadata hostnames, and literal-IP hosts that are
// blocked. Hostnames are enforced at dial time (see guarded client).
func validateOutboundURL(raw string, allowPrivate bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("URL must be a valid http(s) URL")
	}
	if u.User != nil {
		return fmt.Errorf("URL must not contain embedded credentials")
	}
	host := strings.ToLower(u.Hostname())
	if metadataHosts[host] {
		return fmt.Errorf("URL host %q is blocked (cloud metadata endpoint)", host)
	}
	if ip := net.ParseIP(host); ip != nil && ipBlocked(ip, allowPrivate) {
		return fmt.Errorf("URL host %s is a private/metadata address and is blocked "+
			"(set LIRA_ALLOW_PRIVATE_OUTBOUND=1 only for a trusted self-hosted receiver)", host)
	}
	return nil
}

// allowPrivateOutbound is the operator opt-in for tenant-influenced
// URLs (webhooks/uptime) pointing at loopback/LAN receivers.
func allowPrivateOutbound() bool { return envBool("LIRA_ALLOW_PRIVATE_OUTBOUND") }

// guardedHTTPClient returns a client whose dialer refuses blocked IPs
// (post-DNS, so rebinding fails) and whose redirects are re-validated.
func guardedHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("blocked outbound address %q", address)
			}
			if ipBlocked(net.ParseIP(host), allowPrivate) {
				return fmt.Errorf("outbound connection to %s blocked (private/metadata address)", host)
			}
			return nil
		},
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = dialer.DialContext
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			return validateOutboundURL(req.URL.String(), allowPrivate)
		},
	}
}

// --- login timing -------------------------------------------------------------

// dummyPasswordHash/Salt are a fixed Argon2id pair verified against
// when the login email does not exist, so unknown-user and
// wrong-password logins take the same time (no account enumeration
// via response timing). Computed once at init with the real cost
// parameters; the plaintext is random-looking and never accepted
// (handleLogin only succeeds for a real user record).
var dummyPasswordHash, dummyPasswordSalt = hashPassword("lirapanel-timing-equaliser-not-a-login")

// --- CORS ---------------------------------------------------------------------

// corsOriginAllowed: the panel UI is same-origin, so CORS is off by
// default. Operators running the UI on another origin (dev Vite
// server) list exact origins in LIRA_CORS_ORIGINS (comma-separated).
// A wildcard is never emitted: bearer tokens must not be usable from
// arbitrary websites.
func corsOriginAllowed(origin string) bool {
	if origin == "" {
		return false
	}
	for _, allowed := range strings.Split(getenv("LIRA_CORS_ORIGINS"), ",") {
		if strings.TrimSpace(allowed) == origin {
			return true
		}
	}
	return false
}
