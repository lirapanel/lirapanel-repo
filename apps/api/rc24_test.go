// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc24 backend tests: panel port role routing (2087 admin / 2083
// user, X-Lira-Panel-Port) and public-only IP detection/cleanup.

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

func rc24App(t *testing.T) (*app, http.Handler) {
	t.Helper()
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return a, a.routes()
}

// rc24Do is do() plus panel-port header + Host control.
func rc24Do(t *testing.T, h http.Handler, method, path, token, body, panelPortHdr, host string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if panelPortHdr != "" {
		req.Header.Set(panelPortHeader, panelPortHdr)
	}
	if host != "" {
		req.Host = host
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func rc24Login(t *testing.T, h http.Handler, email, panelPortHdr, host string) (int, map[string]any) {
	t.Helper()
	return rc24Do(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"`+email+`","password":"`+DemoPassword+`"}`, panelPortHdr, host)
}

func rc24Err(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	errObj, _ := out["error"].(map[string]any)
	if errObj == nil {
		t.Fatalf("no error envelope: %v", out)
	}
	return errObj
}

func TestRC24LoginWrongPanelPort(t *testing.T) {
	_, h := rc24App(t)

	// Customer + reseller on the admin port => 403 + correct :2083 URL.
	for _, email := range []string{"customer@lirapanel.local", "reseller@lirapanel.local"} {
		code, out := rc24Login(t, h, email, "2087", "93.184.216.41:2087")
		errObj := rc24Err(t, out)
		if code != 403 || errObj["code"] != "wrong_panel_port" ||
			errObj["correct_url"] != "https://93.184.216.41:2083/" ||
			errObj["correct_port"] != float64(2083) ||
			!strings.Contains(errObj["message"].(string), "https://93.184.216.41:2083/") {
			t.Fatalf("%s on 2087: %d %v", email, code, out)
		}
		if out["token"] != nil {
			t.Fatalf("%s on wrong port must not get a session: %v", email, out)
		}
	}
	// Admin on the user port => 403 + correct :2087 URL (host port stripped).
	code, out := rc24Login(t, h, "admin@lirapanel.local", "2083", "panel.example.com:2083")
	errObj := rc24Err(t, out)
	if code != 403 || errObj["code"] != "wrong_panel_port" ||
		errObj["correct_url"] != "https://panel.example.com:2087/" ||
		errObj["correct_port"] != float64(2087) {
		t.Fatalf("admin on 2083: %d %v", code, out)
	}
	// Correct ports sign in.
	for _, tc := range []struct{ email, port string }{
		{"admin@lirapanel.local", "2087"},
		{"customer@lirapanel.local", "2083"},
		{"reseller@lirapanel.local", "2083"},
	} {
		if code, out := rc24Login(t, h, tc.email, tc.port, "93.184.216.41:"+tc.port); code != 200 || out["token"] == nil {
			t.Fatalf("%s on %s: %d %v", tc.email, tc.port, code, out)
		}
	}
	// No header (direct API/demo) and other ports (panel domain 443,
	// demo 8080) allow every role. Fresh app: login rate limiter.
	for _, port := range []string{"", "443", "8080", "8090", "garbage"} {
		_, h = rc24App(t)
		for _, email := range []string{"admin@lirapanel.local", "customer@lirapanel.local"} {
			if code, out := rc24Login(t, h, email, port, "panel.example.com"); code != 200 {
				t.Fatalf("%s port %q: %d %v", email, port, code, out)
			}
		}
	}
	// Wrong password on the wrong port stays a plain 401 (no role leak
	// before the password is verified).
	code, out = rc24Do(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"customer@lirapanel.local","password":"wrong"}`, "2087", "93.184.216.41:2087")
	if code != 401 || rc24Err(t, out)["code"] != "invalid_credentials" {
		t.Fatalf("wrong password wrong port: %d %v", code, out)
	}
}

func TestRC24RequireAuthWrongPanelPort(t *testing.T) {
	a, h := rc24App(t)
	admin := a.sessions.create("usr_admin")
	customer := a.sessions.create("usr_customer")
	reseller := a.sessions.create("usr_reseller")

	// Browser sessions on the wrong port are blocked with the
	// correct URL; on the right port / no header they pass.
	if code, out := rc24Do(t, h, "GET", "/api/v1/auth/me", customer, "", "2087", "93.184.216.41:2087"); code != 403 ||
		rc24Err(t, out)["code"] != "wrong_panel_port" ||
		rc24Err(t, out)["correct_url"] != "https://93.184.216.41:2083/" {
		t.Fatalf("customer session on 2087: %d %v", code, out)
	}
	if code, out := rc24Do(t, h, "GET", "/api/v1/auth/me", admin, "", "2083", "93.184.216.41:2083"); code != 403 ||
		rc24Err(t, out)["correct_url"] != "https://93.184.216.41:2087/" {
		t.Fatalf("admin session on 2083: %d %v", code, out)
	}
	for _, tc := range []struct{ token, port string }{
		{admin, "2087"}, {customer, "2083"}, {reseller, "2083"},
		{admin, ""}, {customer, "443"}, {admin, "8080"},
	} {
		if code, out := rc24Do(t, h, "GET", "/api/v1/auth/me", tc.token, "", tc.port, "93.184.216.41"); code != 200 {
			t.Fatalf("session port %q: %d %v", tc.port, code, out)
		}
	}

	// Impersonation is judged by the impersonator: admin
	// impersonating a customer works on 2087 (not 2083), reseller
	// impersonating a customer works on 2083 (not 2087).
	adminUser, _ := a.store.UserByID("usr_admin")
	resellerUser, _ := a.store.UserByID("usr_reseller")
	impByAdmin := a.sessions.createImpersonation("usr_customer", adminUser, "", "")
	impByReseller := a.sessions.createImpersonation("usr_customer", resellerUser, "", "")
	for _, tc := range []struct {
		token, port string
		want        int
	}{
		{impByAdmin, "2087", 200}, {impByAdmin, "2083", 403},
		{impByReseller, "2083", 200}, {impByReseller, "2087", 403},
	} {
		if code, out := rc24Do(t, h, "GET", "/api/v1/auth/me", tc.token, "", tc.port, "93.184.216.41"); code != tc.want {
			t.Fatalf("impersonated session port %s: want %d got %d %v", tc.port, tc.want, code, out)
		}
	}

	// API tokens are exempt on either port.
	code, out := rc24Do(t, h, "POST", "/api/v1/api-tokens", admin,
		`{"name":"rc24-cli","scopes":["read"]}`, "2087", "93.184.216.41:2087")
	if code != 201 {
		t.Fatalf("create api token: %d %v", code, out)
	}
	apiTok, _ := out["token"].(string)
	if !strings.HasPrefix(apiTok, "lpat_") {
		t.Fatalf("api token format: %q", apiTok)
	}
	for _, port := range []string{"2087", "2083"} {
		if code, out := rc24Do(t, h, "GET", "/api/v1/websites", apiTok, "", port, "93.184.216.41"); code != 200 {
			t.Fatalf("api token on %s: %d %v", port, code, out)
		}
	}
}

func TestRC24PublicPanelIPFilter(t *testing.T) {
	cases := []struct {
		ip, iface string
		want      bool
	}{
		// Public on real interfaces.
		{"93.184.216.41", "ens3", true},
		{"93.184.216.42", "ens3", true},
		{"93.184.216.41", "eth0", true},
		{"93.184.216.41", "bond0", true},
		{"93.184.216.41", "eth0.100", true},
		{"8.8.8.8", "enp1s0", true},
		{"2606:4700:4700::1111", "ens3", true},
		{"2400:cb00::1", "eth0", true},
		// Overlay/virtual interfaces, whatever the address.
		{"100.86.167.3", "tailscale0", false},
		{"172.17.0.1", "docker0", false},
		{"fd7a:115c:a1e0::1", "tailscale0", false},
		{"93.184.216.41", "tailscale0", false},
		{"93.184.216.41", "wg0", false},
		{"93.184.216.41", "br-abc123", false},
		{"93.184.216.41", "veth1234", false},
		{"93.184.216.41", "virbr0", false},
		{"93.184.216.41", "tun0", false},
		{"93.184.216.41", "tap0", false},
		{"93.184.216.41", "ztabc123", false},
		{"93.184.216.41", "cni0", false},
		{"93.184.216.41", "flannel.1", false},
		{"93.184.216.41", "lo", false},
		{"93.184.216.41", "dummy0", false},
		// Non-public IPv4 on a real interface.
		{"10.0.0.5", "ens3", false},
		{"172.16.0.5", "ens3", false},
		{"172.31.255.1", "ens3", false},
		{"192.168.1.5", "ens3", false},
		{"100.64.0.1", "ens3", false},
		{"100.127.255.1", "ens3", false},
		{"127.0.0.1", "ens3", false},
		{"169.254.1.1", "ens3", false},
		{"192.0.2.10", "ens3", false},
		{"198.51.100.10", "ens3", false},
		{"203.0.113.10", "ens3", false},
		{"198.18.0.1", "ens3", false},
		{"198.19.255.1", "ens3", false},
		{"192.0.0.1", "ens3", false},
		{"0.0.0.0", "ens3", false},
		{"224.0.0.1", "ens3", false},
		{"240.0.0.1", "ens3", false},
		{"255.255.255.255", "ens3", false},
		// Non-public IPv6 on a real interface.
		{"fd00::1", "ens3", false},            // ULA
		{"fc00::1", "ens3", false},            // ULA
		{"fe80::1", "ens3", false},            // link-local
		{"::1", "ens3", false},                // loopback
		{"::", "ens3", false},                 // unspecified
		{"ff02::1", "ens3", false},            // multicast
		{"2001:db8::10", "ens3", false},       // documentation
		{"::ffff:192.168.1.5", "ens3", false}, // v4-mapped private
		{"::ffff:93.184.216.41", "ens3", true}, // v4-mapped public
	}
	for _, tc := range cases {
		if got := isPublicPanelIP(net.ParseIP(tc.ip), tc.iface); got != tc.want {
			t.Errorf("isPublicPanelIP(%s, %q) = %v, want %v", tc.ip, tc.iface, got, tc.want)
		}
	}
	if isPublicPanelIP(nil, "ens3") {
		t.Error("nil IP must not be public")
	}
	// Empty interface judges the address only (manual add).
	if !isPublicPanelIP(net.ParseIP("93.184.216.41"), "") ||
		isPublicPanelIP(net.ParseIP("192.168.1.5"), "") {
		t.Error("empty interface must judge address only")
	}
}

func TestRC24IPCleanupAndManualAdd(t *testing.T) {
	old := rc20DetectIPs
	// Detection source returns junk too: ensure must filter it out.
	rc20DetectIPs = func() []detectedIP {
		return []detectedIP{
			{Address: "93.184.216.41", Interface: "ens3"},
			{Address: "93.184.216.42", Interface: "ens3"},
			{Address: "100.86.167.3", Interface: "tailscale0"},
			{Address: "172.17.0.1", Interface: "docker0"},
			{Address: "192.168.1.5", Interface: "ens3"},
		}
	}
	t.Cleanup(func() { rc20DetectIPs = old })
	a, h := rc24App(t)
	admin := login(t, h, "admin@lirapanel.local")

	seed := func(addr, iface string, detected bool, assignments []any) Resource {
		return a.store.CreateResource(ipCollection, Resource{
			OrganizationID: "org_demo",
			Fields: map[string]any{
				"address": addr, "label": "", "mode": "shared", "rdns": "",
				"interface": iface, "detected": detected,
				"configured": detected, "assignments": assignments,
			},
		})
	}
	// Stale bad detected records from before rc24.
	seed("100.86.167.3", "tailscale0", true, []any{}) // unassigned -> removed
	seed("172.17.0.1", "docker0", true, []any{})      // unassigned -> removed
	seed("203.0.113.99", "eth0", true, []any{})       // documentation -> removed
	seed("10.0.0.9", "eth0", true, []any{             // assigned -> kept
		map[string]any{"user_id": "usr_customer", "mode": "shared"}})
	used := seed("192.168.9.9", "eth0", true, []any{}) // website-used -> kept
	a.store.CreateWebsite(Website{OrganizationID: "org_demo", OwnerID: "usr_customer",
		Domain: "rc24-used.example.com", IPID: used.ID, IPAddress: "192.168.9.9",
		Status: "active"})
	seed("192.168.10.10", "", false, []any{}) // manual private -> kept

	code, out := do(t, h, "GET", "/api/v1/ips", admin, "")
	if code != 200 {
		t.Fatalf("GET ips: %d %v", code, out)
	}
	ips := rc20IPs(t, out)
	for _, gone := range []string{"100.86.167.3", "172.17.0.1", "203.0.113.99", "192.168.1.5"} {
		if rc20FindIP(ips, gone) != nil {
			t.Fatalf("bad IP %s must be cleaned/filtered: %v", gone, ips)
		}
	}
	for _, kept := range []string{"93.184.216.41", "93.184.216.42", "10.0.0.9", "192.168.9.9", "192.168.10.10"} {
		if rc20FindIP(ips, kept) == nil {
			t.Fatalf("IP %s must be present: %v", kept, ips)
		}
	}
	if note, _ := out["note"].(string); !strings.Contains(note, "Only public IPs") ||
		!strings.Contains(note, "Tailscale") {
		t.Fatalf("ip note must explain public-only detection: %q", note)
	}

	// Manual add: non-public rejected with a clear error, public OK.
	for _, addr := range []string{"192.168.1.50", "100.86.167.3", "10.1.2.4",
		"172.17.0.5", "203.0.113.5", "fd00::5", "127.0.0.1"} {
		code, out := do(t, h, "POST", "/api/v1/ips", admin, `{"address":"`+addr+`"}`)
		if code != 400 || !strings.Contains(rc24Err(t, out)["message"].(string), "not a public IP") &&
			!strings.Contains(rc24Err(t, out)["message"].(string), "public") {
			t.Fatalf("manual add %s: want 400 public-IP error, got %d %v", addr, code, out)
		}
	}
	code, out = do(t, h, "POST", "/api/v1/ips", admin,
		`{"address":"93.184.216.34","label":"Extra public"}`)
	if code != 201 || out["data"].(map[string]any)["address"] != "93.184.216.34" {
		t.Fatalf("manual add public: %d %v", code, out)
	}
}

// --- rc24 large CMS download (Nextcloud ~283 MiB > old 200 MiB cap) ---

func TestRC24DownloadLargeResumeRetryProgress(t *testing.T) {
	// 3 MiB payload stands in for a >200MiB package; the cap logic is
	// exercised via LIRA_CMS_MAX_DOWNLOAD_MB in the limit test below.
	payload := make([]byte, 3<<20)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	var ranges []string
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		ranges = append(ranges, r.Header.Get("Range"))
		if attempts == 1 {
			// Truncate mid-body: declare full length, send half.
			w.Header().Set("Content-Length", "3145728")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload[:1<<20])
			return
		}
		if rng := r.Header.Get("Range"); rng != "" {
			start, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-"), 10, 64)
			if start > 0 && start < int64(len(payload)) {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
				w.Header().Set("Content-Length", strconv.Itoa(len(payload)-int(start)))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(payload[start:])
				return
			}
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	dest := dir + "/nextcloud.zip"
	var lastPct int64 = -1
	err := downloadFileProgress(t.Context(), srv.URL+"/latest.zip", dest,
		func(downloaded, total int64) {
			if total > 0 {
				lastPct = downloaded * 100 / total
			}
		})
	if err != nil {
		t.Fatalf("download with resume failed: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || len(got) != len(payload) {
		t.Fatalf("dest size = %d err=%v, want %d", len(got), err, len(payload))
	}
	for i := range payload {
		if got[i] != payload[i] {
			t.Fatalf("payload mismatch at %d", i)
		}
	}
	if attempts < 2 || len(ranges) < 2 || ranges[1] == "" {
		t.Fatalf("expected a Range resume attempt, attempts=%d ranges=%v", attempts, ranges)
	}
	if lastPct != 100 {
		t.Fatalf("final progress = %d%%, want 100", lastPct)
	}
	if _, err := os.Stat(dest + ".part"); err == nil {
		t.Fatal(".part must be renamed away on success")
	}
}

func TestRC24DownloadLimitAndDiskHonest(t *testing.T) {
	t.Setenv("LIRA_CMS_MAX_DOWNLOAD_MB", "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "3145728")
		_, _ = w.Write(make([]byte, 3<<20))
	}))
	defer srv.Close()
	err := downloadFile(t.Context(), srv.URL+"/latest.zip", t.TempDir()+"/x.zip")
	if err == nil || !strings.Contains(err.Error(), "larger than the 1 MiB limit") {
		t.Fatalf("over-limit error = %v", err)
	}
	if err := checkFreeDisk(t.TempDir(), 1<<62); err == nil ||
		!strings.Contains(err.Error(), "not enough free disk space") {
		t.Fatalf("disk check error = %v", err)
	}
	// Default cap must clear Nextcloud (~283 MiB) with headroom.
	t.Setenv("LIRA_CMS_MAX_DOWNLOAD_MB", "")
	if cmsMaxDownloadBytes() < 512<<20 {
		t.Fatalf("default cap %d too small for Nextcloud", cmsMaxDownloadBytes())
	}
}
