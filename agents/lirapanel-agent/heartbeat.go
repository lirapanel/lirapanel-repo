// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.5.0: agent heartbeat to the control plane registry.
//   LIRA_PANEL_URL=https://panel.example.com LIRA_AGENT_TOKEN=ve_... \
//     lirapanel-agent heartbeat [--loop]
// Without those env vars, prints the payload JSON (dry run). The token is
// the one-time enrollment token from Servers → Add remote server; the
// panel stores only its hash. Use HTTPS in production — plain HTTP sends
// the token in clear text (warned loudly).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

func heartbeatPayload() map[string]any {
	m := CollectMetrics()
	// Real sampled percents from CollectMetrics (CPU from /proc/stat
	// delta, memory/disk from raw bytes) — the same figures the
	// panel API reports for the local server. Load average is not
	// CPU utilisation and truncated GB fields made disk_percent
	// jump in whole-GB steps.
	return map[string]any{
		"hostname": m.Hostname, "agent_version": version, "os": m.OS,
		"cpu_percent": m.CPUPercent, "memory_percent": m.MemoryPercent,
		"disk_percent":   m.DiskPercent,
		"uptime_seconds": int64(m.UptimeSeconds),
	}
}

func sendHeartbeat(ctx context.Context, panelURL, token string) error {
	url := strings.TrimRight(panelURL, "/") + "/api/v1/agent/heartbeat"
	data, _ := json.Marshal(heartbeatPayload())
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "lirapanel-agent/"+version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("heartbeat POST %s failed: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("panel answered HTTP %d for heartbeat (wrong token or panel URL?)", resp.StatusCode)
	}
	return nil
}

func runHeartbeat(loop bool) {
	panelURL := getenv("LIRA_PANEL_URL")
	token := getenv("LIRA_AGENT_TOKEN")
	if panelURL == "" || token == "" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(heartbeatPayload())
		fmt.Fprintln(os.Stderr, "dry run: set LIRA_PANEL_URL and LIRA_AGENT_TOKEN to send this heartbeat to your panel")
		return
	}
	if strings.HasPrefix(panelURL, "http://") {
		fmt.Fprintln(os.Stderr, "WARNING: LIRA_PANEL_URL is plain HTTP — the enrollment token travels in clear text. Put the panel behind HTTPS.")
	}
	for {
		if err := sendHeartbeat(context.Background(), panelURL, token); err != nil {
			fmt.Fprintln(os.Stderr, "heartbeat failed:", err)
			if !loop {
				os.Exit(1)
			}
		} else {
			fmt.Println("heartbeat ok", time.Now().UTC().Format(time.RFC3339))
			if !loop {
				return
			}
		}
		time.Sleep(60 * time.Second)
	}
}
