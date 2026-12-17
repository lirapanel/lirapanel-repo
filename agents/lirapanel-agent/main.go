// SPDX-License-Identifier: AGPL-3.0-only
// lirapanel-agent — lightweight per-server agent (v0.6.0: metrics,
// heartbeat, signed remote-job polling, CSR generation for the panel CA;
// mTLS transport enforcement is next — docs/MTLS-REMOTE-AGENTS.md).
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

const version = "1.2.1"

// appName: LiraPanel is the final name (rc2); APP_NAME overrides for white-label.
func appName() string {
	if v := getenv("APP_NAME"); v != "" {
		return v
	}
	return "LiraPanel"
}

func usage() {
	fmt.Printf(`lirapanel-agent %s — %s server agent

Usage:
  lirapanel-agent version            Print version
  lirapanel-agent metrics            Print real local metrics as JSON
  lirapanel-agent heartbeat [--loop] Send heartbeat to panel (LIRA_PANEL_URL +
                                     LIRA_AGENT_TOKEN), or print payload dry-run
  lirapanel-agent poll [--once|--loop]
                                     Poll panel for one signed remote job
                                     (LIRA_PANEL_URL + LIRA_AGENT_TOKEN +
                                     LIRA_JOB_SECRET), verify and run it
  lirapanel-agent csr [--force]      Generate agent.key + agent.csr under
                                     LIRA_AGENT_DIR for the panel CA
  lirapanel-agent commands           List allowlisted commands
  lirapanel-agent run <command> [key=value ...]
                                     Run one allowlisted command
  lirapanel-agent serve              Localhost daemon (127.0.0.1:8091, token auth)
`, version, appName())
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	printJSON := func(v any) {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(v)
	}
	switch os.Args[1] {
	case "serve":
		serveAgent()
	case "version", "--version", "-v":
		fmt.Println("lirapanel-agent", version)
	case "metrics":
		printJSON(CollectMetrics())
	case "heartbeat":
		loop := len(os.Args) > 2 && os.Args[2] == "--loop"
		runHeartbeat(loop)
	case "poll":
		loop := len(os.Args) > 2 && os.Args[2] == "--loop"
		runPoll(loop)
	case "csr":
		runCSR(os.Args[2:])
	case "commands":
		for _, c := range RegisteredCommands() {
			fmt.Println(c)
		}
	case "run":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "run requires a command name")
			os.Exit(2)
		}
		args := map[string]string{}
		for _, kv := range os.Args[3:] {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				fmt.Fprintf(os.Stderr, "argument %q is not key=value\n", kv)
				os.Exit(2)
			}
			args[k] = v
		}
		result := Execute(os.Args[2], args)
		printJSON(result)
		if result.Status == "rejected" {
			os.Exit(1)
		}
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}
