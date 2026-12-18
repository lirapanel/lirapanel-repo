// SPDX-License-Identifier: AGPL-3.0-only
package main

// Regression tests for the HSTS lockout + panel SSL retry fixes:
//
//   - HSTS must never be sent from the self-signed hostname:2087/:2083
//     or IP fallback, nor before Let's Encrypt is verified for the
//     panel hostname — it is host-scoped across ports and makes cert
//     errors non-bypassable, locking the admin out of Settings →
//     Panel Domain → Issue SSL, the page needed to fix SSL.
//   - The nginx panel vhost carries no HSTS at all; the API emits it
//     conditionally (panelHSTSValue).
//   - issuePanelSSLRC6 falls back to certbot --standalone (nginx
//     stopped, always restarted) when webroot validation fails, but
//     not for errors standalone cannot fix (rate limit etc.).
//   - Re-issuing SSL for a hostname with verified HTTPS never
//     downgrades the vhost/status on failure.

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hstsFor(t *testing.T, a *app, host string, https bool, forwardedProto string) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://placeholder/", nil)
	r.Host = host
	if https {
		r.TLS = &tls.ConnectionState{}
	}
	if forwardedProto != "" {
		r.Header.Set("X-Forwarded-Proto", forwardedProto)
	}
	rec := httptest.NewRecorder()
	a.setSecurityHeaders(rec, r)
	return rec.Header().Get("Strict-Transport-Security")
}

func TestPanelHSTSOnlyForVerifiedPanelHostname(t *testing.T) {
	a := &app{store: seedStore()}
	a.store.SetSetting("panel_hostname", "panel.example.com")

	// Unverified (self-signed fallback era): no positive HSTS anywhere.
	// Matching host over HTTPS gets max-age=0 (clear stale policy);
	// IP/other hosts and plain HTTP get nothing.
	a.store.SetSetting("panel_https", "")
	if got := hstsFor(t, a, "panel.example.com:2087", true, ""); got != "max-age=0" {
		t.Fatalf("unverified hostname:2087 HSTS = %q, want max-age=0 (never positive)", got)
	}
	if got := hstsFor(t, a, "203.0.113.10:2087", true, ""); got != "" {
		t.Fatalf("unverified IP:2087 HSTS = %q, want none", got)
	}
	if got := hstsFor(t, a, "panel.example.com", false, "http"); got != "" {
		t.Fatalf("unverified HTTP HSTS = %q, want none", got)
	}
	if got := hstsFor(t, a, "other.example.com", true, ""); got != "" {
		t.Fatalf("unverified other host HSTS = %q, want none", got)
	}

	// Verified Let's Encrypt: positive HSTS only for the exact panel
	// hostname over HTTPS (any port, case/trailing-dot insensitive,
	// direct TLS or nginx X-Forwarded-Proto).
	a.store.SetSetting("panel_https", "1")
	for _, host := range []string{"panel.example.com", "panel.example.com:443",
		"panel.example.com:2087", "PANEL.Example.COM:2083", "panel.example.com."} {
		if got := hstsFor(t, a, host, true, ""); got != "max-age=31536000" {
			t.Fatalf("verified %s HSTS = %q, want max-age=31536000", host, got)
		}
	}
	if got := hstsFor(t, a, "panel.example.com", false, "https"); got != "max-age=31536000" {
		t.Fatalf("verified behind nginx (XFP https) HSTS = %q", got)
	}
	// Never for IP, subdomains, other names, or plain HTTP — even
	// when verified. No includeSubDomains either.
	for _, tc := range []struct {
		host  string
		https bool
		xfp   string
	}{
		{"203.0.113.10:2087", true, ""},
		{"sub.panel.example.com", true, ""},
		{"example.com", true, ""},
		{"panel.example.com", false, "http"},
		{"panel.example.com", false, ""},
	} {
		if got := hstsFor(t, a, tc.host, tc.https, tc.xfp); got != "" {
			t.Fatalf("verified %s https=%v xfp=%q HSTS = %q, want none", tc.host, tc.https, tc.xfp, got)
		}
	}
	if got := hstsFor(t, a, "panel.example.com", true, ""); strings.Contains(got, "includeSubDomains") {
		t.Fatalf("HSTS must not includeSubDomains: %q", got)
	}

	// No panel hostname configured: never HSTS.
	a.store.SetSetting("panel_hostname", "")
	if got := hstsFor(t, a, "panel.example.com", true, ""); got != "" {
		t.Fatalf("no panel hostname HSTS = %q, want none", got)
	}
}

func TestPanelVhostHasNoNginxHSTS(t *testing.T) {
	p, _ := testProvisioner(t)
	for _, https := range []bool{false, true} {
		vhost := p.panelVhostRC6("panel.example.com", https)
		if strings.Contains(vhost, "add_header Strict-Transport-Security") {
			t.Fatalf("panel vhost https=%v must not set nginx HSTS:\n%s", https, vhost)
		}
	}
}

// writeStubScript writes an executable stub binary with the given body.
func writeStubScript(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestIssuePanelSSLStandaloneFallback(t *testing.T) {
	p, root := testProvisioner(t)
	t.Setenv("LIRA_ACME_WEBROOT", filepath.Join(root, "acme"))
	t.Setenv("LIRA_LETSENCRYPT_DIR", filepath.Join(root, "letsencrypt"))
	log := filepath.Join(root, "calls.log")
	// Webroot fails (challenge not served), standalone succeeds.
	p.cfg.CertbotBin = writeStubScript(t, filepath.Join(root, "bin", "certbot-fallback"),
		"echo \"certbot $@\" >> "+log+"\n"+
			"case \"$*\" in *--standalone*) echo 'standalone ok'; exit 0;; *) echo 'unauthorized 404 challenge' >&2; exit 1;; esac")
	// Real service ops: systemctl/nginx stubs record call order.
	p.cfg.SkipServiceOps = false
	p.cfg.SystemctlBin = writeStubScript(t, filepath.Join(root, "bin", "systemctl-log"),
		"echo \"systemctl $@\" >> "+log+"\nexit 0")
	p.cfg.NginxBin = writeStubScript(t, filepath.Join(root, "bin", "nginx-log"),
		"echo \"nginx $@\" >> "+log+"\nexit 0")
	// Cert files must exist for the post-issuance check.
	certDir := filepath.Join(root, "letsencrypt", "panel.example.com")
	if err := os.MkdirAll(certDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"fullchain.pem", "privkey.pem"} {
		if err := os.WriteFile(filepath.Join(certDir, f), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	out, err := p.issuePanelSSLRC6(context.Background(), "panel.example.com", "admin@real.example.org")
	if err != nil {
		t.Fatalf("standalone fallback should succeed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "standalone fallback") {
		t.Fatalf("output should note fallback: %s", out)
	}
	calls, _ := os.ReadFile(log)
	s := string(calls)
	order := []string{"certbot certonly --webroot", "systemctl stop nginx",
		"certbot certonly --standalone", "systemctl start nginx", "nginx -t"}
	prev := -1
	for _, want := range order {
		i := strings.Index(s, want)
		if i < 0 || i < prev {
			t.Fatalf("call order wrong, missing/out-of-order %q in:\n%s", want, s)
		}
		prev = i
	}
	vhost, _ := os.ReadFile(filepath.Join(root, "sites-available/lirapanel-panel-hostname.conf"))
	if !strings.Contains(string(vhost), "listen 443 ssl") ||
		strings.Contains(string(vhost), "add_header Strict-Transport-Security") {
		t.Fatalf("https vhost wrong:\n%s", vhost)
	}
}

func TestIssuePanelSSLNoFallbackOnRateLimitAndBothFail(t *testing.T) {
	p, root := testProvisioner(t)
	t.Setenv("LIRA_ACME_WEBROOT", filepath.Join(root, "acme"))
	t.Setenv("LIRA_LETSENCRYPT_DIR", filepath.Join(root, "letsencrypt"))
	log := filepath.Join(root, "calls.log")

	// Rate limit: standalone must NOT be attempted.
	p.cfg.CertbotBin = writeStubScript(t, filepath.Join(root, "bin", "certbot-ratelimit"),
		"echo \"certbot $@\" >> "+log+"\necho 'rateLimited: too many certificates' >&2\nexit 1")
	_, err := p.issuePanelSSLRC6(context.Background(), "panel.example.com", "admin@real.example.org")
	if err == nil || !strings.Contains(err.Error(), "standalone retry cannot fix") {
		t.Fatalf("rate-limit error: %v", err)
	}
	calls, _ := os.ReadFile(log)
	if strings.Contains(string(calls), "--standalone") {
		t.Fatalf("standalone attempted despite rate limit:\n%s", calls)
	}

	// Both attempts fail: error names both + the fix checklist, and
	// nginx is restarted even though standalone failed.
	_ = os.Remove(log)
	p.cfg.SkipServiceOps = false
	p.cfg.SystemctlBin = writeStubScript(t, filepath.Join(root, "bin", "systemctl-log"),
		"echo \"systemctl $@\" >> "+log+"\nexit 0")
	p.cfg.NginxBin = writeStubScript(t, filepath.Join(root, "bin", "nginx-log"),
		"echo \"nginx $@\" >> "+log+"\nexit 0")
	p.cfg.CertbotBin = writeStubScript(t, filepath.Join(root, "bin", "certbot-alwaysfail"),
		"echo \"certbot $@\" >> "+log+"\necho 'connection refused' >&2\nexit 1")
	_, err = p.issuePanelSSLRC6(context.Background(), "panel.example.com", "admin@real.example.org")
	if err == nil || !strings.Contains(err.Error(), "Webroot attempt") ||
		!strings.Contains(err.Error(), "Standalone fallback") ||
		!strings.Contains(err.Error(), "port 80") {
		t.Fatalf("both-fail error unclear: %v", err)
	}
	calls, _ = os.ReadFile(log)
	if !strings.Contains(string(calls), "systemctl stop nginx") ||
		!strings.Contains(string(calls), "systemctl start nginx") {
		t.Fatalf("nginx not stopped+restarted around standalone:\n%s", calls)
	}
}

func TestIssuePanelSSLMissingCertFilesNotEnabled(t *testing.T) {
	p, root := testProvisioner(t)
	t.Setenv("LIRA_ACME_WEBROOT", filepath.Join(root, "acme"))
	t.Setenv("LIRA_LETSENCRYPT_DIR", filepath.Join(root, "letsencrypt"))
	p.cfg.SkipServiceOps = false
	p.cfg.SystemctlBin = writeStubScript(t, filepath.Join(root, "bin", "systemctl-ok"), "exit 0")
	p.cfg.NginxBin = writeStubScript(t, filepath.Join(root, "bin", "nginx-ok"), "exit 0")
	p.cfg.CertbotBin = writeStubScript(t, filepath.Join(root, "bin", "certbot-ok"), "echo ok\nexit 0")
	_, err := p.issuePanelSSLRC6(context.Background(), "panel.example.com", "admin@real.example.org")
	if err == nil || !strings.Contains(err.Error(), "NOT enabled") {
		t.Fatalf("missing cert files must not enable HTTPS: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "sites-available/lirapanel-panel-hostname.conf")); !os.IsNotExist(statErr) {
		t.Fatalf("https vhost written despite missing cert: %v", statErr)
	}
}

// Retry from Settings → Panel Domain → Issue SSL for a hostname that
// already has verified HTTPS: a failed re-issue keeps the 443 vhost,
// panel_https=1 and https_active status.
func TestPanelSSLRetryFailureKeepsHTTPS(t *testing.T) {
	h, a, root := rc6App(t)
	a.store.SetSetting("panel_hostname", "panel.example.com")
	a.store.SetSetting("panel_https", "1")
	a.store.SetSetting("panel_status", "https_active")
	// Existing HTTPS vhost on disk.
	if err := a.prov.writePanelVhostRC6(context.Background(), "panel.example.com", true); err != nil {
		t.Fatal(err)
	}
	a.prov.cfg.CertbotBin = writeStubScript(t, filepath.Join(root, "bin", "certbot-fail"),
		"echo 'connection refused' >&2\nexit 1")
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "POST", "/api/v1/system/panel/ssl", admin,
		`{"domain":"panel.example.com","email":"admin@real.example.org"}`)
	if code != http.StatusBadGateway {
		t.Fatalf("failed re-issue: %d %v", code, out)
	}
	if a.store.Setting("panel_https") != "1" || a.store.Setting("panel_status") != "https_active" {
		t.Fatalf("verified HTTPS state downgraded: panel_https=%q status=%q",
			a.store.Setting("panel_https"), a.store.Setting("panel_status"))
	}
	vhost, _ := os.ReadFile(filepath.Join(root, "sites-available/lirapanel-panel-hostname.conf"))
	if !strings.Contains(string(vhost), "listen 443 ssl") {
		t.Fatalf("443 vhost lost on failed retry:\n%s", vhost)
	}
}
