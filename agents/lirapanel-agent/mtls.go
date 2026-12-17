// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.9.0 agent mTLS client.
//
//   LIRA_AGENT_TLS_CERT=/var/lib/lirapanel-agent/agent.crt
//   LIRA_AGENT_TLS_KEY=/var/lib/lirapanel-agent/agent.key
//   LIRA_AGENT_TLS_CA=/var/lib/lirapanel-agent/ca.crt
//   LIRA_AGENT_TLS_SERVER_NAME=panel.example.com   (optional)
//
// When all three files are configured, heartbeat and poll talk to the
// panel's mTLS listener (LIRA_PANEL_URL=https://panel.example.com:8443)
// presenting the client certificate the panel CA issued for this server
// (see `lirapanel-agent csr` + POST /api/v1/servers/{id}/certificate).
// The enrollment token / job HMAC checks still apply on top.
//
// Wiring note: heartbeat.go and poll.go use http.DefaultClient, so this
// file installs the mTLS client as http.DefaultClient from init() when
// the env vars are set. A partial or broken mTLS configuration is a
// fatal startup error — silently falling back to plain TLS would hide
// exactly the misconfiguration mTLS is meant to catch.

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"os"
	"time"
)

// mtlsEnv reads the agent mTLS configuration. configured=false means no
// mTLS env vars are set at all (plain client, pre-v0.9.0 behaviour).
func mtlsEnv() (certFile, keyFile, caFile, serverName string, configured bool) {
	certFile = getenv("LIRA_AGENT_TLS_CERT")
	keyFile = getenv("LIRA_AGENT_TLS_KEY")
	caFile = getenv("LIRA_AGENT_TLS_CA")
	serverName = getenv("LIRA_AGENT_TLS_SERVER_NAME")
	configured = certFile != "" || keyFile != "" || caFile != ""
	return
}

// panelHTTPClient builds the HTTP client for panel calls: an mTLS
// client when configured, otherwise a plain client with a timeout.
// Partial configuration is an error, never a silent downgrade.
func panelHTTPClient() (*http.Client, error) {
	certFile, keyFile, caFile, serverName, configured := mtlsEnv()
	if !configured {
		return &http.Client{Timeout: 60 * time.Second}, nil
	}
	if certFile == "" || keyFile == "" || caFile == "" {
		return nil, fmt.Errorf("agent mTLS is partially configured: set all of " +
			"LIRA_AGENT_TLS_CERT, LIRA_AGENT_TLS_KEY and LIRA_AGENT_TLS_CA (or none)")
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("agent mTLS client certificate: %w", err)
	}
	caPEM, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("agent mTLS CA (LIRA_AGENT_TLS_CA): %w", err)
	}
	// Start from the system roots and add the panel CA, so the same
	// client can still reach a panel behind a public certificate.
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("agent mTLS CA file %s is not valid PEM", caFile)
	}
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
		MinVersion:   tls.VersionTLS12,
		ServerName:   serverName,
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsCfg
	return &http.Client{Transport: transport, Timeout: 60 * time.Second}, nil
}

func init() {
	if _, _, _, _, configured := mtlsEnv(); !configured {
		return
	}
	client, err := panelHTTPClient()
	if err != nil {
		fmt.Fprintln(os.Stderr, "lirapanel-agent:", err)
		os.Exit(1)
	}
	http.DefaultClient = client
}
