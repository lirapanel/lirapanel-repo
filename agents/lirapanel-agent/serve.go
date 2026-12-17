// SPDX-License-Identifier: AGPL-3.0-only
package main

// Localhost agent daemon (v0.2.0): health + metrics + allowlisted commands,
// guarded by a token file. Multi-server mTLS transport is roadmap; this
// daemon never listens on a public interface by default.

import (
	"crypto/subtle"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

func serveAgent() {
	addr := getenv("LIRA_AGENT_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8091"
	}
	tokenFile := getenv("LIRA_AGENT_TOKEN_FILE")
	if tokenFile == "" {
		tokenFile = "/etc/lirapanel/agent.token"
	}
	tokenBytes, _ := os.ReadFile(tokenFile)
	token := strings.TrimSpace(string(tokenBytes))

	auth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Agent-Token")), []byte(token)) != 1 {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}
	write := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"status": "ok", "service": "lirapanel-agent",
			"version": version, "time": time.Now().UTC()})
	})
	mux.HandleFunc("GET /metrics", auth(func(w http.ResponseWriter, r *http.Request) {
		write(w, CollectMetrics())
	}))
	mux.HandleFunc("GET /heartbeat", auth(func(w http.ResponseWriter, r *http.Request) {
		write(w, BuildHeartbeat())
	}))
	mux.HandleFunc("POST /run", auth(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Command string            `json:"command"`
			Args    map[string]string `json:"args"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
			http.Error(w, `{"error":"bad json"}`, http.StatusBadRequest)
			return
		}
		write(w, Execute(body.Command, body.Args))
	}))
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("lirapanel-agent %s listening on %s (token auth %v)", version, addr, token != "")
	log.Fatal(srv.ListenAndServe())
}
