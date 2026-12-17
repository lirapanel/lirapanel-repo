// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.9.0 mTLS for the agent endpoints.
//
// Design: when LIRA_MTLS_ENABLED=1 the API opens a SECOND listener
// (LIRA_MTLS_ADDR, default :8443) that serves only /api/v1/agent/* (plus
// /health) over HTTPS with RequireAndVerifyClientCert. The main listener
// is unchanged for the panel UI/API, except that the v9 middleware then
// refuses /api/v1/agent/* on the main listener (no client certificate
// there), so agents cannot bypass mTLS by using the plain port. Set
// LIRA_MTLS_ALLOW_MAIN_AGENT=1 only for a migration window where some
// agents cannot do mTLS yet — that re-opens the bypass, so remove it.
//
// Certificates:
//   LIRA_TLS_CERT / LIRA_TLS_KEY  server certificate for the mTLS listener
//   LIRA_CA_CERT                  CA that signs agent client certificates
//   LIRA_CERT_DIR                 directory used by the rotate action and
//                                 as a fallback location for ca.crt /
//                                 server.crt / server.key
// If LIRA_CA_CERT is unset, the panel agent CA from settings
// (mtls_ca_cert_pem, the same CA that signs agent CSRs since v0.6.0) is
// used, so the existing CSR flow keeps working unchanged.
//
// A client certificate is accepted only when ALL of these hold:
//   - it chains to the CA above (standard TLS verification),
//   - its serial is not on the revocation list (setting
//     mtls.revoked_serials, managed via /api/v1/system/mtls), and
//   - its CN or a DNS SAN equals a registered server id or hostname.
// The enrollment token / job HMAC checks inside the agent handlers still
// apply on top of mTLS (defence in depth; mTLS identifies the machine,
// the token identifies the enrollment).

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const settingRevokedSerials = "mtls.revoked_serials"

type mtlsConfig struct {
	Enabled        bool
	Addr           string
	CertFile       string
	KeyFile        string
	CAFile         string
	CertDir        string
	AllowMainAgent bool
}

func mtlsConfigFromEnv() mtlsConfig {
	c := mtlsConfig{
		Enabled:        envBool("LIRA_MTLS_ENABLED"),
		Addr:           envOr("LIRA_MTLS_ADDR", ":8443"),
		CertFile:       getenv("LIRA_TLS_CERT"),
		KeyFile:        getenv("LIRA_TLS_KEY"),
		CAFile:         getenv("LIRA_CA_CERT"),
		CertDir:        envOr("LIRA_CERT_DIR", "/var/lib/lirapanel/certs"),
		AllowMainAgent: envBool("LIRA_MTLS_ALLOW_MAIN_AGENT"),
	}
	if c.CertFile == "" {
		c.CertFile = filepath.Join(c.CertDir, "server.crt")
	}
	if c.KeyFile == "" {
		c.KeyFile = filepath.Join(c.CertDir, "server.key")
	}
	return c
}

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// --- revocation list (settings) ----------------------------------------------

func (a *app) revokedSerials() []string {
	raw := a.store.Setting(settingRevokedSerials)
	if raw == "" {
		return []string{}
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil {
		return []string{}
	}
	return out
}

func (a *app) isSerialRevoked(serial string) bool {
	for _, s := range a.revokedSerials() {
		if s == serial {
			return true
		}
	}
	return false
}

func (a *app) setSerialRevoked(serial string, revoked bool) []string {
	serial = strings.TrimSpace(serial)
	list := a.revokedSerials()
	out := []string{}
	for _, s := range list {
		if s != serial {
			out = append(out, s)
		}
	}
	if revoked {
		out = append(out, serial)
	}
	raw, _ := json.Marshal(out)
	a.store.SetSetting(settingRevokedSerials, string(raw))
	return out
}

// --- identity check -----------------------------------------------------------

// certIdentityAllowed reports whether the certificate CN or any DNS SAN
// names a registered server (by id or hostname).
func certIdentityAllowed(cert *x509.Certificate, servers []Server) bool {
	names := append([]string{cert.Subject.CommonName}, cert.DNSNames...)
	for _, name := range names {
		if name == "" {
			continue
		}
		for _, srv := range servers {
			if name == srv.ID || strings.EqualFold(name, srv.Hostname) {
				return true
			}
		}
	}
	return false
}

// verifyAgentPeerCertificate runs after normal chain verification
// (RequireAndVerifyClientCert): revocation + server identity.
func (a *app) verifyAgentPeerCertificate(rawCerts [][]byte, _ [][]*x509.Certificate) error {
	if len(rawCerts) == 0 {
		return fmt.Errorf("client certificate required")
	}
	leaf, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return fmt.Errorf("unparseable client certificate: %w", err)
	}
	if a.isSerialRevoked(leaf.SerialNumber.String()) {
		return fmt.Errorf("client certificate serial %s is revoked", leaf.SerialNumber)
	}
	if !certIdentityAllowed(leaf, a.store.Servers()) {
		return fmt.Errorf("client certificate CN/SAN %q does not match a registered server id or hostname",
			leaf.Subject.CommonName)
	}
	return nil
}

// --- TLS listener -------------------------------------------------------------

// mtlsCAPEM resolves the CA certificate PEM: LIRA_CA_CERT file first,
// then LIRA_CERT_DIR/ca.crt, then the panel agent CA in settings.
func (a *app) mtlsCAPEM(cfg mtlsConfig) ([]byte, string, error) {
	if cfg.CAFile != "" {
		raw, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, "", fmt.Errorf("LIRA_CA_CERT: %w", err)
		}
		return raw, cfg.CAFile, nil
	}
	if raw, err := os.ReadFile(filepath.Join(cfg.CertDir, "ca.crt")); err == nil {
		return raw, filepath.Join(cfg.CertDir, "ca.crt"), nil
	}
	if pemStr := a.store.Setting(settingCACert); pemStr != "" {
		return []byte(pemStr), "settings:" + settingCACert, nil
	}
	return nil, "", fmt.Errorf("no agent CA found: set LIRA_CA_CERT, put ca.crt in LIRA_CERT_DIR (%s), "+
		"or issue an agent certificate first so the panel CA exists (POST /api/v1/system/mtls {\"action\":\"rotate\"} creates one)", cfg.CertDir)
}

func (a *app) mtlsTLSConfig(cfg mtlsConfig) (*tls.Config, error) {
	serverCert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("mTLS server certificate (LIRA_TLS_CERT/LIRA_TLS_KEY): %w", err)
	}
	caPEM, _, err := a.mtlsCAPEM(cfg)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("agent CA certificate is not valid PEM")
	}
	return &tls.Config{
		Certificates:          []tls.Certificate{serverCert},
		ClientAuth:            tls.RequireAndVerifyClientCert,
		ClientCAs:             pool,
		MinVersion:            tls.VersionTLS12,
		VerifyPeerCertificate: a.verifyAgentPeerCertificate,
	}, nil
}

// agentRoutesHandler serves ONLY the agent endpoints (same handlers as
// the main mux) for the mTLS listener.
func (a *app) agentRoutesHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok", "service": "lirapanel-api-mtls", "version": version,
			"time": time.Now().UTC(),
		})
	})
	mux.HandleFunc("POST /api/v1/agent/heartbeat", a.handleAgentHeartbeat)
	mux.HandleFunc("POST /api/v1/agent/jobs/poll", a.handleAgentJobPoll)
	mux.HandleFunc("POST /api/v1/agent/jobs/{id}/result", a.handleAgentJobResult)
	return a.v9Middleware(a.middleware(mux))
}

// startMTLSListener starts the mTLS agent listener when enabled. It
// returns the bound address and a shutdown func; both nil when disabled.
func (a *app) startMTLSListener() (net.Addr, func(), error) {
	cfg := mtlsConfigFromEnv()
	if !cfg.Enabled {
		return nil, nil, nil
	}
	return a.startMTLSListenerOn(cfg, cfg.Addr)
}

func (a *app) startMTLSListenerOn(cfg mtlsConfig, addr string) (net.Addr, func(), error) {
	tlsCfg, err := a.mtlsTLSConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	ln, err := tls.Listen("tcp", addr, tlsCfg)
	if err != nil {
		return nil, nil, fmt.Errorf("mTLS listener %s: %w", addr, err)
	}
	srv := &http.Server{
		Handler:           a.agentRoutesHandler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 60 * time.Second,
		WriteTimeout: 120 * time.Second, IdleTimeout: 120 * time.Second,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			a.log.Error("mTLS listener stopped", "error", err)
		}
	}()
	a.log.Info("mTLS agent listener", "addr", ln.Addr().String())
	return ln.Addr(), func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}, nil
}

// --- CA / server certificate generation (rotate) ------------------------------

type generatedCert struct {
	Path        string `json:"path"`
	Fingerprint string `json:"fingerprint_sha256"`
	Serial      string `json:"serial"`
	NotAfter    string `json:"not_after"`
}

func certFingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// generateCA creates a fresh ECDSA P-256 CA (same shape as the v0.6.0
// panel CA). Returns cert, cert PEM, key, key PEM.
func generateCA() (*x509.Certificate, []byte, *ecdsa.PrivateKey, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: appName() + " Agent CA", Organization: []string{appName()}},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(agentCAValidity),
		IsCA:         true,
		KeyUsage:     x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		// Path length zero: end-entity agent/server certs only.
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return cert,
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		key,
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		nil
}

// issueLeafCert signs a leaf (server or client) certificate with the CA.
func issueLeafCert(caCert *x509.Certificate, caKey *ecdsa.PrivateKey, cn string,
	dnsNames []string, ips []net.IP, usage x509.ExtKeyUsage, validity time.Duration,
) (cert *x509.Certificate, certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, nil, err
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn, Organization: []string{appName()}},
		DNSNames:              dnsNames,
		IPAddresses:           ips,
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(validity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{usage},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, err
	}
	cert, err = x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, nil, err
	}
	return cert,
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		nil
}

// rotateMTLSCerts generates a NEW CA + server certificate into dir
// (ca.crt/ca.key, server.crt/server.key; keys 0600) and makes the new CA
// the panel agent CA in settings, so future agent CSRs are signed by it.
// Existing agent certificates stop verifying — agents need a new
// certificate + ca.crt after a rotation. Private keys are written to
// disk only, never returned by the API.
func (a *app) rotateMTLSCerts(dir, hostname string) (map[string]any, error) {
	if hostname == "" {
		hostname = a.store.Setting("panel_hostname")
	}
	if hostname == "" {
		hostname, _ = os.Hostname()
	}
	if hostname == "" {
		hostname = "localhost"
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	caCert, caPEM, caKey, caKeyPEM, err := generateCA()
	if err != nil {
		return nil, err
	}
	dnsNames := []string{"localhost"}
	if hostname != "localhost" {
		dnsNames = append([]string{hostname}, dnsNames...)
	}
	srvCert, srvPEM, srvKeyPEM, err := issueLeafCert(caCert, caKey, hostname, dnsNames,
		[]net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		x509.ExtKeyUsageServerAuth, agentCertValidity)
	if err != nil {
		return nil, err
	}
	files := []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{"ca.crt", caPEM, 0o644},
		{"ca.key", caKeyPEM, 0o600},
		{"server.crt", srvPEM, 0o644},
		{"server.key", srvKeyPEM, 0o600},
	}
	for _, f := range files {
		tmp := filepath.Join(dir, "."+f.name+".tmp")
		if err := os.WriteFile(tmp, f.data, f.mode); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp, filepath.Join(dir, f.name)); err != nil {
			return nil, err
		}
	}
	// The new CA becomes the panel agent CA (key stored encrypted, as in
	// v0.6.0); the on-disk ca.key is the operator's backup copy.
	encKey, err := encryptSecret(string(caKeyPEM))
	if err != nil {
		return nil, err
	}
	a.store.SetSetting(settingCACert, string(caPEM))
	a.store.SetSetting(settingCAKey, encKey)
	a.store.SetSetting("mtls.ca_fingerprint_sha256", certFingerprint(caCert.Raw))
	a.store.SetSetting("mtls.server_fingerprint_sha256", certFingerprint(srvCert.Raw))
	a.store.SetSetting("mtls.rotated_at", time.Now().UTC().Format(time.RFC3339))
	return map[string]any{
		"cert_dir": dir,
		"hostname": hostname,
		"ca": generatedCert{
			Path: filepath.Join(dir, "ca.crt"), Fingerprint: certFingerprint(caCert.Raw),
			Serial: caCert.SerialNumber.String(), NotAfter: caCert.NotAfter.Format(time.RFC3339),
		},
		"server": generatedCert{
			Path: filepath.Join(dir, "server.crt"), Fingerprint: certFingerprint(srvCert.Raw),
			Serial: srvCert.SerialNumber.String(), NotAfter: srvCert.NotAfter.Format(time.RFC3339),
		},
		"key_paths": []string{filepath.Join(dir, "ca.key"), filepath.Join(dir, "server.key")},
		"warning": "New CA generated. Existing agent certificates no longer verify: re-issue each " +
			"agent certificate (POST /api/v1/servers/{id}/certificate) and install the new ca.crt " +
			"on agents, then restart the API so the mTLS listener picks up the new files. " +
			"Private keys were written to disk (0600) only and are never returned by the API.",
	}, nil
}
