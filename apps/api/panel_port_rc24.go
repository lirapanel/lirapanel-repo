// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc24: panel port role routing (cPanel/WHM style).
//
// The installer serves two HTTPS panel vhosts:
//   - :2087 — admin (super_admin) only
//   - :2083 — user/reseller (customer + reseller)
//
// nginx overwrites the trusted X-Lira-Panel-Port header with
// $server_port on every panel vhost, so clients cannot spoof it
// through nginx. The backend only enforces routing when the header
// is exactly 2087 or 2083:
//
//   - No header / any other port (panel domain :443, demo :8080,
//     direct API :8090, local dev) allows every role. The panel
//     domain is a single hostname for all roles, and demo/direct
//     access must keep working.
//   - API tokens (lpat_/vpat_) are exempt: CLI/automation may call
//     either port (enforced in requireAuth, which returns before
//     the port check on the token path).
//   - Impersonation is judged by the impersonator's role: an admin
//     impersonating a customer stays on :2087, a reseller
//     impersonating a customer stays on :2083.
//
// This is routing/UX separation, not an authorization boundary:
// role checks (requireRole, tenant isolation) still decide what an
// account may do on either port.

import (
	"net"
	"net/http"
	"strconv"
	"strings"
)

const (
	panelAdminPort  = 2087 // super_admin
	panelUserPort   = 2083 // customer + reseller
	panelPortHeader = "X-Lira-Panel-Port"
)

// panelPort returns the trusted nginx $server_port, or 0 when the
// header is absent/invalid (direct API, demo, tests).
func panelPort(r *http.Request) int {
	n, err := strconv.Atoi(strings.TrimSpace(r.Header.Get(panelPortHeader)))
	if err != nil || n < 1 || n > 65535 {
		return 0
	}
	return n
}

// correctPanelPort is the port a role belongs on.
func correctPanelPort(role Role) int {
	if role == RoleSuperAdmin {
		return panelAdminPort
	}
	return panelUserPort
}

// panelPortAllowed reports whether role may use the panel on port.
// Only the two role ports restrict; everything else allows.
func panelPortAllowed(port int, role Role) bool {
	switch port {
	case panelAdminPort:
		return role == RoleSuperAdmin
	case panelUserPort:
		return role != RoleSuperAdmin
	default:
		return true
	}
}

// panelHostOnly strips any :port from r.Host (IPv6-safe). Empty
// host falls back to a placeholder so the message stays usable.
func panelHostOnly(r *http.Request) string {
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return "YOUR_SERVER_IP"
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else if strings.HasPrefix(host, "[") {
		if end := strings.Index(host, "]"); end > 0 {
			host = host[1:end]
		}
	}
	if host == "" {
		return "YOUR_SERVER_IP"
	}
	return host
}

// correctPanelURL builds https://<host-without-port>:<correct port>/
func correctPanelURL(r *http.Request, role Role) string {
	host := panelHostOnly(r)
	if strings.Contains(host, ":") { // bare IPv6 literal
		host = "[" + host + "]"
	}
	return "https://" + host + ":" + strconv.Itoa(correctPanelPort(role)) + "/"
}

// writeWrongPanelPort answers 403 wrong_panel_port with the correct
// sign-in URL both in the message (human + simple frontend parsing)
// and as structured error.correct_url / error.correct_port fields.
func writeWrongPanelPort(w http.ResponseWriter, r *http.Request, role Role) {
	url := correctPanelURL(r, role)
	var msg string
	if role == RoleSuperAdmin {
		msg = "This is the user/reseller panel (port 2083). Admin accounts sign in at " +
			url + " — please use that address."
	} else {
		msg = "This is the admin panel (port 2087). User/reseller accounts sign in at " +
			url + " — please use that address."
	}
	writeErrorExtra(w, r, http.StatusForbidden, "wrong_panel_port", msg, map[string]any{
		"correct_url":  url,
		"correct_port": correctPanelPort(role),
	})
}
