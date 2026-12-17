// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Typed command registry. The agent NEVER executes arbitrary shell commands:
// only commands registered here can run, each with strict argument
// validation. This is the PRD section 8 critical rule.
type CommandResult struct {
	Command string `json:"command"`
	Status  string `json:"status"` // succeeded, failed, not_implemented, rejected
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type commandFunc func(args map[string]string) CommandResult

var registry = map[string]commandFunc{
	"metrics.collect": func(args map[string]string) CommandResult {
		return CommandResult{Command: "metrics.collect", Status: "succeeded",
			Message: "Metrics collected from local system", Data: CollectMetrics()}
	},
	"service.status": func(args map[string]string) CommandResult {
		name := args["service"]
		if !allowedServices[name] {
			return CommandResult{Command: "service.status", Status: "rejected",
				Message: fmt.Sprintf("service %q is not in the allowlist", name)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// Arg-array exec only (never a shell). LIRA_SYSTEMCTL_BIN lets
		// tests and non-systemd hosts stub systemctl.
		bin := getenv("LIRA_SYSTEMCTL_BIN")
		if bin == "" {
			bin = "systemctl"
		}
		out, _ := exec.CommandContext(ctx, bin, "is-active", legacyServiceUnit(name)).CombinedOutput()
		status := strings.TrimSpace(string(out))
		if status == "" {
			status = "unknown"
		}
		return CommandResult{Command: "service.status", Status: "succeeded",
			Message: name + " is " + status,
			Data:    map[string]string{"service": name, "status": status}}
	},
	// website.create is the remote-job command (poll.go): real local
	// provisioning of docroot + Nginx vhost. website.provision below is
	// the older local-only placeholder and is not poll-allowlisted.
	"website.create": func(args map[string]string) CommandResult {
		return createWebsite(args["domain"])
	},
	"website.provision": func(args map[string]string) CommandResult {
		if !domainPattern.MatchString(args["domain"]) {
			return CommandResult{Command: "website.provision", Status: "rejected",
				Message: "domain argument failed validation"}
		}
		return CommandResult{Command: "website.provision", Status: "not_implemented",
			Message: "Website provisioning runs in the API process in v0.2.0; agent-side provisioning is roadmap",
			Data:    map[string]string{"domain": args["domain"]}}
	},
}

// allowedServices mirrors remoteJobServices in the panel
// (apps/api/provision_v6_remote.go). Keep the two lists in sync.
var allowedServices = map[string]bool{
	"nginx": true, "apache2": true, "httpd": true, "php-fpm": true, "mariadb": true,
	"bind9": true, "named": true, "redis-server": true, "clamav-daemon": true, "clamd@scan": true,
	"mysql": true, "postgresql": true, "postfix": true, "dovecot": true,
	"docker": true, "redis": true,
	"lirapanel-agent": true, "lirapanel-api": true,
	"velopanel-agent": true, "velopanel-api": true, // rc1 names, mapped below
}

// legacyServiceUnit maps a pre-rename unit name to its rc2 unit.
func legacyServiceUnit(name string) string {
	switch name {
	case "velopanel-api":
		return "lirapanel-api"
	case "velopanel-agent":
		return "lirapanel-agent"
	}
	return name
}

var domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// shellMeta rejects anything that smells like shell syntax in any argument.
var shellMeta = regexp.MustCompile("[;&|`$><\\\\\\n\\r]")

func RegisteredCommands() []string {
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Execute runs one registered command. Unknown commands — including anything
// resembling a shell invocation — are rejected, never executed.
func Execute(name string, args map[string]string) CommandResult {
	fn, ok := registry[name]
	if !ok {
		return CommandResult{Command: name, Status: "rejected",
			Message: "unknown command; arbitrary shell execution is not permitted"}
	}
	for k, v := range args {
		if shellMeta.MatchString(v) || strings.Contains(v, "..") {
			return CommandResult{Command: name, Status: "rejected",
				Message: fmt.Sprintf("argument %q failed validation", k)}
		}
	}
	return fn(args)
}
