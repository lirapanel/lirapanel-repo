// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.9.0 agent mTLS client tests: real TLS handshake against a server
// requiring a client certificate.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testCA(t *testing.T) (*x509.Certificate, []byte, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "Test Agent CA"},
		NotBefore:    now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, KeyUsage: x509.KeyUsageCertSign,
		BasicConstraintsValid: true, MaxPathLenZero: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), key
}

func testLeaf(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey,
	cn string, usage x509.ExtKeyUsage, serial int64) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

func TestAgentMTLSClientHandshake(t *testing.T) {
	caCert, caPEM, caKey := testCA(t)
	srvCertPEM, srvKeyPEM := testLeaf(t, caCert, caKey, "localhost", x509.ExtKeyUsageServerAuth, 2)
	agentCertPEM, agentKeyPEM := testLeaf(t, caCert, caKey, "fra-web-01", x509.ExtKeyUsageClientAuth, 3)

	srvCert, err := tls.X509KeyPair(srvCertPEM, srvKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "no client cert", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("ok:" + r.TLS.PeerCertificates[0].Subject.CommonName))
	}))
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{srvCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
		MinVersion:   tls.VersionTLS12,
	}
	srv.StartTLS()
	defer srv.Close()

	dir := t.TempDir()
	write := func(name string, data []byte, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Setenv("LIRA_AGENT_TLS_CERT", write("agent.crt", agentCertPEM, 0o644))
	t.Setenv("LIRA_AGENT_TLS_KEY", write("agent.key", agentKeyPEM, 0o600))
	t.Setenv("LIRA_AGENT_TLS_CA", write("ca.crt", caPEM, 0o644))

	client, err := panelHTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("mTLS GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "ok:fra-web-01" {
		t.Fatalf("mTLS GET: %d %s", resp.StatusCode, body)
	}

	// A client without a certificate is rejected by the server.
	plain := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
	}, Timeout: 5 * time.Second}
	if _, err := plain.Get(srv.URL); err == nil {
		t.Fatal("no-cert client unexpectedly accepted")
	}
}

func TestAgentMTLSPartialConfigFails(t *testing.T) {
	t.Setenv("LIRA_AGENT_TLS_CERT", "/nonexistent/agent.crt")
	t.Setenv("LIRA_AGENT_TLS_KEY", "")
	t.Setenv("LIRA_AGENT_TLS_CA", "")
	if _, err := panelHTTPClient(); err == nil {
		t.Fatal("partial mTLS config should be an error, not a silent downgrade")
	}
	// Nothing set: plain client, no error.
	t.Setenv("LIRA_AGENT_TLS_CERT", "")
	if _, err := panelHTTPClient(); err != nil {
		t.Fatalf("unconfigured mTLS: %v", err)
	}
	// All set but files missing: error.
	t.Setenv("LIRA_AGENT_TLS_CERT", "/nonexistent/agent.crt")
	t.Setenv("LIRA_AGENT_TLS_KEY", "/nonexistent/agent.key")
	t.Setenv("LIRA_AGENT_TLS_CA", "/nonexistent/ca.crt")
	if _, err := panelHTTPClient(); err == nil {
		t.Fatal("missing mTLS files should be an error")
	}
}
