// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.6.0 poll tests: HMAC verification, expiry, nonce replay,
// website.create in temp dirs, service.status with a stub systemctl,
// and CSR generation.

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testJobSecret = "vjs_test_secret"

// signForTest builds the signature exactly as the panel documents it,
// independently of the agent's own canonicalisation helper.
func signForTest(secret string, job remoteJob) string {
	argsJSON, _ := json.Marshal(job.Args)
	canonical := strings.Join([]string{"lirapanel-job-v1", job.ID, job.Command,
		string(argsJSON), job.Nonce, job.ExpiresAt}, "\n")
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil))
}

func testJob(command string, args map[string]string, expires time.Time) remoteJob {
	job := remoteJob{
		ID: "res_testjob1", ServerID: "srv_test", Command: command, Args: args,
		Status: "dispatched", Nonce: "0123456789abcdef0123456789abcdef",
		ExpiresAt: expires.UTC().Format(time.RFC3339),
	}
	job.Signature = signForTest(testJobSecret, job)
	return job
}

func TestVerifyJobSignature(t *testing.T) {
	job := testJob("metrics.collect", map[string]string{}, time.Now().Add(5*time.Minute))
	if !verifyJobSignature(testJobSecret, job) {
		t.Fatal("valid signature rejected")
	}
	if verifyJobSignature("vjs_wrong", job) {
		t.Fatal("wrong secret accepted")
	}
	tampered := job
	tampered.Command = "website.create"
	tampered.Args = map[string]string{"domain": "evil.example.com"}
	if verifyJobSignature(testJobSecret, tampered) {
		t.Fatal("tampered job accepted")
	}
	unsigned := job
	unsigned.Signature = ""
	if verifyJobSignature(testJobSecret, unsigned) {
		t.Fatal("unsigned job accepted")
	}
}

func TestProcessJobReplayAndExpiry(t *testing.T) {
	t.Setenv("LIRA_AGENT_DIR", t.TempDir())
	now := time.Now().UTC()
	job := testJob("metrics.collect", map[string]string{}, now.Add(5*time.Minute))

	result, err := processJob(job, testJobSecret, now)
	if err != nil || result.Status != "succeeded" {
		t.Fatalf("first run: %v %+v", err, result)
	}
	// Same nonce again -> replay rejected, nothing runs.
	if _, err := processJob(job, testJobSecret, now); err == nil ||
		!strings.Contains(err.Error(), "replay") {
		t.Fatalf("replay should be rejected, got %v", err)
	}
	// Expired job rejected even with a valid signature.
	expired := testJob("metrics.collect", map[string]string{}, now.Add(-time.Minute))
	expired.Nonce = "fedcba9876543210fedcba9876543210"
	expired.Signature = signForTest(testJobSecret, expired)
	if _, err := processJob(expired, testJobSecret, now); err == nil ||
		!strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired job should be rejected, got %v", err)
	}
	// Non-allowlisted command rejected even if signed.
	other := testJob("website.provision", map[string]string{"domain": "x.example.com"},
		now.Add(5*time.Minute))
	other.Nonce = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	other.Signature = signForTest(testJobSecret, other)
	if _, err := processJob(other, testJobSecret, now); err == nil {
		t.Fatal("non-poll-allowlisted command should be rejected")
	}
	// Bad signature rejected.
	bad := testJob("metrics.collect", map[string]string{}, now.Add(5*time.Minute))
	bad.Nonce = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, err := processJob(bad, "vjs_wrong", now); err == nil {
		t.Fatal("bad signature should be rejected")
	}
}

func TestWebsiteCreateTempDirs(t *testing.T) {
	dir := t.TempDir()
	webRoot := filepath.Join(dir, "www")
	sites := filepath.Join(dir, "sites-available")
	t.Setenv("LIRA_WEB_ROOT", webRoot)
	t.Setenv("LIRA_NGINX_SITES_AVAILABLE", sites)
	t.Setenv("LIRA_NGINX_SITES_ENABLED", filepath.Join(dir, "sites-enabled"))
	t.Setenv("LIRA_NGINX_BIN", filepath.Join(dir, "no-such-nginx"))
	// LookPath fallback: point LIRA_NGINX_BIN at a stub that passes -t.
	stub := filepath.Join(dir, "nginx")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\necho 'syntax is ok'\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIRA_NGINX_BIN", stub)

	result := Execute("website.create", map[string]string{"domain": "shop.example.com"})
	if result.Status != "succeeded" {
		t.Fatalf("website.create: %+v", result)
	}
	index, err := os.ReadFile(filepath.Join(webRoot, "shop.example.com", "public_html", "index.html"))
	if err != nil || !strings.Contains(string(index), "shop.example.com") {
		t.Fatalf("index.html: %q %v", index, err)
	}
	vhost, err := os.ReadFile(filepath.Join(sites, "shop.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"server_name shop.example.com;",
		"root " + filepath.Join(webRoot, "shop.example.com", "public_html") + ";"} {
		if !strings.Contains(string(vhost), want) {
			t.Fatalf("vhost missing %q:\n%s", want, vhost)
		}
	}
	// Invalid / traversal domains rejected, nothing created outside.
	for _, domain := range []string{"../escape.example.com", "not a domain", "-bad-.example.com"} {
		if r := Execute("website.create", map[string]string{"domain": domain}); r.Status != "rejected" {
			t.Fatalf("domain %q: got %s", domain, r.Status)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.example.com")); !os.IsNotExist(err) {
		t.Fatal("traversal domain created files outside the web root")
	}
}

func TestServiceStatusStubSystemctl(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "systemctl")
	script := "#!/bin/sh\necho \"$@\" >> " + filepath.Join(dir, "args") + "\necho active\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIRA_SYSTEMCTL_BIN", stub)
	result := Execute("service.status", map[string]string{"service": "mariadb"})
	if result.Status != "succeeded" || !strings.Contains(result.Message, "active") {
		t.Fatalf("service.status: %+v", result)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	if strings.TrimSpace(string(args)) != "is-active mariadb" {
		t.Fatalf("systemctl args: %q", args)
	}
}

func TestGenerateAgentCSR(t *testing.T) {
	dir := t.TempDir()
	keyPath, csrPath, err := generateAgentCSR(dir, "remote1.example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(keyPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key perms: %v %v", info.Mode(), err)
	}
	raw, err := os.ReadFile(csrPath)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		t.Fatalf("CSR PEM: %q", raw)
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := csr.CheckSignature(); err != nil {
		t.Fatalf("CSR signature: %v", err)
	}
	if csr.Subject.CommonName != "remote1.example.com" {
		t.Fatalf("CSR CN: %q", csr.Subject.CommonName)
	}
	// Refuses to overwrite an existing key without --force.
	if _, _, err := generateAgentCSR(dir, "remote1.example.com", false); err == nil {
		t.Fatal("second CSR generation should refuse to overwrite the key")
	}
	if _, _, err := generateAgentCSR(dir, "remote1.example.com", true); err != nil {
		t.Fatalf("forced re-key: %v", err)
	}
}
