// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.6.0 part B core logic: signed remote-agent jobs, agent client
// certificates (CSR signing by a panel CA) and the plugin manifest /
// package rules. HTTP handlers live in handlers_v6_remote.go; the design
// and honest limits are documented in docs/MTLS-REMOTE-AGENTS.md.

import (
	"archive/zip"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// v6Mu serialises the read-modify-write sequences that must not race:
// job dispatch (two polls must never receive the same job), job-secret
// generation, CA generation and plugin install/delete.
var v6Mu sync.Mutex

const (
	remoteJobTTL        = 10 * time.Minute
	agentCertValidity   = 365 * 24 * time.Hour
	agentCAValidity     = 10 * 365 * 24 * time.Hour
	maxPluginZipBytes   = 5 << 20 // decoded zip
	maxPluginFileBytes  = 1 << 20 // per extracted file
	pluginChecksumField = "widget.html"
)

// --- remote job command / argument allowlists -------------------------------

var remoteJobCommands = map[string]bool{
	"website.create":  true,
	"metrics.collect": true,
	"service.status":  true,
}

// remoteJobServices mirrors allowedServices in the agent
// (agents/lirapanel-agent/commands.go). Keep the two lists in sync.
var remoteJobServices = map[string]bool{
	"nginx": true, "apache2": true, "httpd": true, "php-fpm": true, "mariadb": true,
	"bind9": true, "named": true, "redis-server": true, "clamav-daemon": true, "clamd@scan": true,
	"mysql": true, "postgresql": true, "postfix": true, "dovecot": true,
	"docker": true, "redis": true,
	"lirapanel-agent": true, "lirapanel-api": true,
	"velopanel-agent": true, "velopanel-api": true, // rc1 names; agent maps to lirapanel-* units
}

// validateRemoteJobArgs enforces the per-command argument allowlist.
// Unknown commands, unknown argument keys and invalid values are rejected;
// nothing here is ever passed to a shell on either side.
func validateRemoteJobArgs(command string, args map[string]string) error {
	if !remoteJobCommands[command] {
		return fmt.Errorf("command %q is not allowlisted (website.create, metrics.collect, service.status)", command)
	}
	for k, v := range args {
		if len(v) > 253 || strings.ContainsAny(v, ";&|`$><\\\n\r") || strings.Contains(v, "..") {
			return fmt.Errorf("argument %q failed validation", k)
		}
	}
	switch command {
	case "website.create":
		for k := range args {
			if k != "domain" {
				return fmt.Errorf("website.create does not accept argument %q", k)
			}
		}
		if !validDomain(args["domain"]) {
			return fmt.Errorf("website.create requires a valid domain argument, e.g. example.com")
		}
	case "service.status":
		for k := range args {
			if k != "service" {
				return fmt.Errorf("service.status does not accept argument %q", k)
			}
		}
		if !remoteJobServices[args["service"]] {
			return fmt.Errorf("service %q is not in the allowlist", args["service"])
		}
	case "metrics.collect":
		if len(args) != 0 {
			return fmt.Errorf("metrics.collect takes no arguments")
		}
	}
	return nil
}

// canonicalJobPayload is the exact byte string covered by the job HMAC.
// The agent rebuilds it identically (agents/lirapanel-agent/poll.go):
//
//	lirapanel-job-v1\n<job id>\n<command>\n<args JSON, sorted keys>\n<nonce>\n<expires_at RFC3339 UTC>
func canonicalJobPayload(id, command string, args map[string]string, nonce, expiresAt string) []byte {
	if args == nil {
		args = map[string]string{}
	}
	argsJSON, _ := json.Marshal(args) // encoding/json sorts map keys
	return []byte(strings.Join([]string{
		"lirapanel-job-v1", id, command, string(argsJSON), nonce, expiresAt,
	}, "\n"))
}

func signRemoteJob(secret, id, command string, args map[string]string, nonce, expiresAt string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(canonicalJobPayload(id, command, args, nonce, expiresAt))
	return hex.EncodeToString(mac.Sum(nil))
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// argsFromField converts a stored Resource args field back to
// map[string]string (values survive JSON persistence as strings).
func argsFromField(r Resource) map[string]string {
	out := map[string]string{}
	if m, ok := r.Fields["args"].(map[string]any); ok {
		for k, v := range m {
			if s, ok := v.(string); ok {
				out[k] = s
			}
		}
	}
	return out
}

func argsToField(args map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range args {
		out[k] = v
	}
	return out
}

// --- per-server secrets (job secret + issued certificate record) ------------

// serverSecretRecord finds the "server_secrets" resource for a server.
func (a *app) serverSecretRecord(serverID string) (*Resource, bool) {
	for _, r := range a.store.Resources("server_secrets") {
		if fieldStr(r, "server_id") == serverID {
			rec := r
			return &rec, true
		}
	}
	return nil, false
}

// jobSecret returns the decrypted per-server job secret, if one exists.
// The secret itself is only ever stored AES-256-GCM encrypted
// (encryptSecret) and shown to the admin once at generation/rotation so
// it can be placed in the agent's LIRA_JOB_SECRET environment variable.
func (a *app) jobSecret(serverID string) (string, bool, error) {
	rec, ok := a.serverSecretRecord(serverID)
	if !ok {
		return "", false, nil
	}
	enc := fieldStr(*rec, "job_secret_encrypted")
	if enc == "" {
		return "", false, nil
	}
	plain, err := decryptSecret(enc)
	if err != nil {
		return "", false, fmt.Errorf("stored job secret cannot be decrypted: %w", err)
	}
	return plain, true, nil
}

// rotateJobSecret generates and stores a fresh job secret for a server.
// Caller must hold v6Mu. Queued jobs are signed at dispatch time, so they
// pick up the new secret; the agent env must be updated before it polls.
func (a *app) rotateJobSecret(srv *Server) (string, error) {
	secret := "vjs_" + randomHex(32)
	enc, err := encryptSecret(secret)
	if err != nil {
		return "", err
	}
	if rec, ok := a.serverSecretRecord(srv.ID); ok {
		_, _ = a.store.UpdateResource("server_secrets", rec.ID, map[string]any{
			"job_secret_encrypted":  enc,
			"job_secret_rotated_at": time.Now().UTC().Format(time.RFC3339),
		})
	} else {
		a.store.CreateResource("server_secrets", Resource{
			OrganizationID: srv.OrganizationID,
			Fields: map[string]any{
				"server_id":             srv.ID,
				"job_secret_encrypted":  enc,
				"job_secret_rotated_at": time.Now().UTC().Format(time.RFC3339),
			},
		})
	}
	return secret, nil
}

// ensureJobSecret returns the existing secret, or generates one lazily on
// first use (created=true, so the handler can show it once).
// Caller must hold v6Mu.
func (a *app) ensureJobSecret(srv *Server) (secret string, created bool, err error) {
	secret, ok, err := a.jobSecret(srv.ID)
	if err != nil || ok {
		return secret, false, err
	}
	secret, err = a.rotateJobSecret(srv)
	return secret, err == nil, err
}

// --- panel CA + agent client certificates -----------------------------------

const (
	settingCACert = "mtls_ca_cert_pem"
	settingCAKey  = "mtls_ca_key_encrypted" // encryptSecret(PEM), never returned
)

// panelCA loads the panel agent CA, generating a self-signed ECDSA P-256
// CA on first use. The CA certificate is stored in settings; the CA key
// is stored only encrypted. Caller must hold v6Mu.
func (a *app) panelCA() (cert *x509.Certificate, certPEM []byte, key *ecdsa.PrivateKey, err error) {
	if certPEMStr := a.store.Setting(settingCACert); certPEMStr != "" {
		block, _ := pem.Decode([]byte(certPEMStr))
		if block == nil {
			return nil, nil, nil, fmt.Errorf("stored CA certificate is corrupt")
		}
		cert, err = x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("stored CA certificate is corrupt: %w", err)
		}
		keyPEM, derr := decryptSecret(a.store.Setting(settingCAKey))
		if derr != nil || keyPEM == "" {
			return nil, nil, nil, fmt.Errorf("stored CA key cannot be decrypted")
		}
		kblock, _ := pem.Decode([]byte(keyPEM))
		if kblock == nil {
			return nil, nil, nil, fmt.Errorf("stored CA key is corrupt")
		}
		key, err = x509.ParseECPrivateKey(kblock.Bytes)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("stored CA key is corrupt: %w", err)
		}
		return cert, []byte(certPEMStr), key, nil
	}

	key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, nil, err
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: appName() + " Agent CA", Organization: []string{appName()}},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(agentCAValidity),
		IsCA:         true,
		KeyUsage:     x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		// Path length zero: this CA may sign end-entity agent certs only.
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, nil, err
	}
	cert, err = x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, nil, err
	}
	encKey, err := encryptSecret(string(pem.EncodeToMemory(
		&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})))
	if err != nil {
		return nil, nil, nil, err
	}
	a.store.SetSetting(settingCACert, string(certPEM))
	a.store.SetSetting(settingCAKey, encKey)
	return cert, certPEM, key, nil
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 127)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, err
	}
	return serial.Add(serial, big.NewInt(1)), nil
}

// signAgentCSR verifies a PEM CSR and issues a 1-year client certificate
// for the server. Caller must hold v6Mu (CA generation).
func (a *app) signAgentCSR(srv *Server, csrPEM []byte) (certPEM, caPEM []byte, issued *x509.Certificate, err error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return nil, nil, nil, fmt.Errorf("body must contain a PEM CERTIFICATE REQUEST (run: lirapanel-agent csr)")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("cannot parse CSR: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, nil, nil, fmt.Errorf("CSR signature does not verify: %w", err)
	}
	caCert, caPEM, caKey, err := a.panelCA()
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, nil, err
	}
	subject := csr.Subject
	if subject.CommonName == "" {
		subject.CommonName = srv.Hostname
	}
	dnsNames := append([]string(nil), csr.DNSNames...)
	if validDomain(srv.Hostname) && !containsString(dnsNames, srv.Hostname) {
		dnsNames = append(dnsNames, srv.Hostname)
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               subject,
		DNSNames:              dnsNames,
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(agentCertValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, csr.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, err
	}
	issued, err = x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})

	// Record what was issued (serial/expiry/fingerprint) for audit and
	// future revocation work. The agent's private key never leaves it.
	fingerprint := sha256.Sum256(der)
	record := map[string]any{
		"cert_serial":             serial.String(),
		"cert_expires_at":         issued.NotAfter.Format(time.RFC3339),
		"cert_fingerprint_sha256": hex.EncodeToString(fingerprint[:]),
		"cert_issued_at":          now.Format(time.RFC3339),
	}
	if rec, ok := a.serverSecretRecord(srv.ID); ok {
		_, _ = a.store.UpdateResource("server_secrets", rec.ID, record)
	} else {
		record["server_id"] = srv.ID
		a.store.CreateResource("server_secrets", Resource{
			OrganizationID: srv.OrganizationID, Fields: record})
	}
	return certPEM, caPEM, issued, nil
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// --- plugins ------------------------------------------------------------------

var pluginPermissions = map[string]bool{
	"read:status":     true,
	"read:websites":   true,
	"write:websites":  true, // reserved: no write endpoint in v0.6.0
	"read:monitoring": true,
}

var (
	pluginSlugRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,63}$`)
	pluginVersionRe = regexp.MustCompile(`^\d+\.\d+\.\d+([-.+][0-9A-Za-z.-]+)?$`)
	sha256HexRe     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// pluginManifest is plugin.json. Checksum is the SHA-256 (lowercase hex)
// of the plugin's widget.html — the one payload file every plugin ships —
// so the same definition works for a bundled directory and a zip upload.
// Signature is stored as declared by the publisher; v0.6.0 verifies the
// checksum only and does not claim publisher-signature verification.
type pluginManifest struct {
	Name        string   `json:"name"`
	Slug        string   `json:"slug"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
	Checksum    string   `json:"checksum"`
	Signature   string   `json:"signature,omitempty"`
}

func validatePluginManifest(m *pluginManifest) error {
	m.Name = strings.TrimSpace(m.Name)
	m.Slug = strings.TrimSpace(strings.ToLower(m.Slug))
	m.Version = strings.TrimSpace(m.Version)
	m.Description = strings.TrimSpace(m.Description)
	m.Checksum = strings.TrimSpace(strings.ToLower(m.Checksum))
	if m.Name == "" || len(m.Name) > 100 {
		return fmt.Errorf("manifest name is required (max 100 chars)")
	}
	if !pluginSlugRe.MatchString(m.Slug) {
		return fmt.Errorf("manifest slug must be lowercase letters, numbers and dashes, e.g. hello-status")
	}
	if !pluginVersionRe.MatchString(m.Version) {
		return fmt.Errorf("manifest version must look like 1.0.0")
	}
	if len(m.Description) > 500 {
		return fmt.Errorf("manifest description is too long (max 500 chars)")
	}
	if !sha256HexRe.MatchString(m.Checksum) {
		return fmt.Errorf("manifest checksum must be the lowercase hex SHA-256 of widget.html")
	}
	if len(m.Signature) > 512 {
		return fmt.Errorf("manifest signature is too long")
	}
	seen := map[string]bool{}
	for _, p := range m.Permissions {
		if !pluginPermissions[p] {
			return fmt.Errorf("permission %q is not allowlisted (read:status, read:websites, write:websites, read:monitoring)", p)
		}
		if seen[p] {
			return fmt.Errorf("permission %q is listed twice", p)
		}
		seen[p] = true
	}
	sort.Strings(m.Permissions)
	return nil
}

func pluginDir() string {
	if v := getenv("LIRA_PLUGIN_DIR"); v != "" {
		return v
	}
	return "/var/lib/lirapanel/plugins"
}

var pluginAllowedFiles = map[string]bool{
	"plugin.json": true,
	"widget.html": true,
	"README.md":   true,
}

// extractPluginZip validates a plugin zip and returns its files by name.
// Only plugin.json / widget.html / README.md at the zip root are allowed;
// path traversal, absolute paths, symlinks, duplicates and oversized
// entries are rejected. Nothing is written to disk here.
func extractPluginZip(zipBytes []byte) (map[string][]byte, error) {
	if len(zipBytes) > maxPluginZipBytes {
		return nil, fmt.Errorf("plugin zip is larger than %d MB", maxPluginZipBytes>>20)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, fmt.Errorf("zip_base64 does not decode to a valid zip: %w", err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		name := strings.TrimPrefix(f.Name, "./")
		if f.FileInfo().IsDir() {
			if name != "" && name != "." {
				return nil, fmt.Errorf("plugin zip must be flat; directory entry %q is not allowed", f.Name)
			}
			continue
		}
		if name != f.Name && name != strings.TrimPrefix(f.Name, "./") ||
			strings.Contains(name, "..") || strings.Contains(name, "/") ||
			strings.Contains(name, "\\") || filepath.IsAbs(name) {
			return nil, fmt.Errorf("plugin zip entry %q is not a plain root file name", f.Name)
		}
		if !pluginAllowedFiles[name] {
			return nil, fmt.Errorf("plugin zip entry %q is not allowed (only plugin.json, widget.html, README.md)", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("plugin zip entry %q is a symlink", f.Name)
		}
		if _, dup := files[name]; dup {
			return nil, fmt.Errorf("plugin zip contains %q twice", name)
		}
		if f.UncompressedSize64 > maxPluginFileBytes {
			return nil, fmt.Errorf("plugin file %q is larger than %d MB", name, maxPluginFileBytes>>20)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxPluginFileBytes+1))
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		if len(data) > maxPluginFileBytes {
			return nil, fmt.Errorf("plugin file %q is larger than %d MB", name, maxPluginFileBytes>>20)
		}
		files[name] = data
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("plugin zip is empty")
	}
	return files, nil
}

// writePluginFiles installs validated files under LIRA_PLUGIN_DIR/<slug>
// via a temporary sibling directory + rename, so a failed install never
// leaves a half-written plugin. Caller must hold v6Mu and must already
// have checked that the slug is not installed.
func writePluginFiles(slug string, files map[string][]byte) (string, error) {
	base := pluginDir()
	if err := os.MkdirAll(base, 0o750); err != nil {
		return "", err
	}
	dest := filepath.Join(base, slug)
	tmp, err := os.MkdirTemp(base, ".install-"+slug+"-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(tmp, name), data, 0o644); err != nil {
			return "", err
		}
	}
	if err := os.Rename(tmp, dest); err != nil {
		return "", err
	}
	return dest, nil
}

// permissionsFromField reads a stored permissions/scopes field.
func permissionsFromField(r Resource, key string) []string {
	var out []string
	switch v := r.Fields[key].(type) {
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, v...)
	}
	return out
}

func stringsToField(list []string) []any {
	out := make([]any, 0, len(list))
	for _, s := range list {
		out = append(out, s)
	}
	return out
}
