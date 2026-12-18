// SPDX-License-Identifier: AGPL-3.0-only
// lirapanel CLI v0.7.0 — talks to the panel API with a scoped API token
// (create one in panel > API Tokens, or POST /api/v1/api-tokens).
//
//	LIRAPANEL_URL=http://SERVER_IP:8080 LIRAPANEL_TOKEN=vpat_... lirapanel status
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const version = "1.2.7"

// getenv reads LIRAPANEL_* first and falls back to the pre-rename
// VELOPANEL_* name (rc2 rename compatibility).
func getenv(key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	if strings.HasPrefix(key, "LIRAPANEL_") {
		return os.Getenv("VELOPANEL_" + strings.TrimPrefix(key, "LIRAPANEL_"))
	}
	if strings.HasPrefix(key, "LIRA_") {
		return os.Getenv("VELO_" + strings.TrimPrefix(key, "LIRA_"))
	}
	return ""
}

func usage() {
	fmt.Printf(`lirapanel %s — LiraPanel command line

Usage:
  lirapanel version
  lirapanel health [api-url]
  lirapanel status                      Panel + monitoring overview (token)
  lirapanel websites list               List websites (token: read)
  lirapanel websites create <domain>    Create website (token: websites)
  lirapanel servers list                List servers (token: read)
  lirapanel backup create <website-id>  Create backup (token: backups)

Environment:
  LIRAPANEL_URL    Panel base URL (default http://localhost:8080)
  LIRAPANEL_TOKEN  Scoped API token (lpat_...; legacy vpat_... still accepted) from panel > API Tokens
`, version)
}

func baseURL() string {
	if v := getenv("LIRAPANEL_URL"); v != "" {
		return strings.TrimSuffix(v, "/")
	}
	return "http://localhost:8080"
}

func call(method, path string, body any) (int, []byte, error) {
	var rdr io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, baseURL()+path, rdr)
	if err != nil {
		return 0, nil, err
	}
	if tok := getenv("LIRAPANEL_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data, nil
}

func printCall(method, path string, body any) {
	code, data, err := call(method, path, body)
	if err != nil {
		fmt.Fprintln(os.Stderr, "request failed:", err)
		os.Exit(1)
	}
	var pretty bytes.Buffer
	if json.Indent(&pretty, data, "", "  ") == nil {
		fmt.Println(pretty.String())
	} else {
		fmt.Println(string(data))
	}
	if code >= 400 {
		if code == 401 || code == 403 {
			fmt.Fprintln(os.Stderr, "hint: set LIRAPANEL_TOKEN to a scoped API token (panel > API Tokens) and LIRAPANEL_URL to your panel URL")
		}
		os.Exit(1)
	}
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}
	switch args[0] {
	case "version", "--version", "-v":
		fmt.Println("lirapanel", version)
	case "help", "--help", "-h":
		usage()
	case "health":
		if len(args) > 1 {
			os.Setenv("LIRAPANEL_URL", args[1])
		}
		printCall("GET", "/health", nil)
	case "status":
		printCall("GET", "/api/v1/monitoring/overview", nil)
	case "websites":
		if len(args) >= 2 && args[1] == "list" {
			printCall("GET", "/api/v1/websites", nil)
		} else if len(args) >= 3 && args[1] == "create" {
			printCall("POST", "/api/v1/websites", map[string]any{"domain": args[2]})
		} else {
			usage()
			os.Exit(2)
		}
	case "servers":
		if len(args) >= 2 && args[1] == "list" {
			printCall("GET", "/api/v1/servers", nil)
		} else {
			usage()
			os.Exit(2)
		}
	case "backup":
		if len(args) >= 3 && args[1] == "create" {
			printCall("POST", "/api/v1/backups", map[string]any{"website_id": args[2]})
		} else {
			usage()
			os.Exit(2)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", args[0])
		usage()
		os.Exit(2)
	}
}
