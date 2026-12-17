// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testApp(t *testing.T) http.Handler {
	t.Helper()
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return a.routes()
}

func do(t *testing.T, h http.Handler, method, path, token, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func login(t *testing.T, h http.Handler, email string) string {
	t.Helper()
	code, out := do(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"`+email+`","password":"`+DemoPassword+`"}`)
	if code != http.StatusOK {
		t.Fatalf("login %s: got %d (%v)", email, code, out)
	}
	return out["token"].(string)
}

func TestHealth(t *testing.T) {
	code, out := do(t, testApp(t), "GET", "/health", "", "")
	if code != 200 || out["status"] != "ok" || out["version"] != version {
		t.Fatalf("health: %d %v", code, out)
	}
}

func TestLoginAndMe(t *testing.T) {
	h := testApp(t)
	token := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "GET", "/api/v1/auth/me", token, "")
	if code != 200 || out["data"].(map[string]any)["role"] != "super_admin" {
		t.Fatalf("me: %d %v", code, out)
	}
}

func TestLoginRejectsWrongPassword(t *testing.T) {
	code, _ := do(t, testApp(t), "POST", "/api/v1/auth/login", "",
		`{"email":"admin@lirapanel.local","password":"wrong"}`)
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", code)
	}
}

func TestUnauthenticatedRejected(t *testing.T) {
	code, out := do(t, testApp(t), "GET", "/api/v1/servers", "", "")
	if code != http.StatusUnauthorized || out["error"] == nil {
		t.Fatalf("expected 401 error envelope, got %d %v", code, out)
	}
}

func TestRBACDeniesCustomerServerCreate(t *testing.T) {
	h := testApp(t)
	token := login(t, h, "customer@lirapanel.local")
	code, _ := do(t, h, "POST", "/api/v1/servers", token,
		`{"name":"x","hostname":"x.example.com"}`)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 for customer creating server, got %d", code)
	}
}

func TestServerCRUD(t *testing.T) {
	h := testApp(t)
	token := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/servers", token,
		`{"name":"test-01","hostname":"test-01.example.com","os":"Debian 12"}`)
	if code != http.StatusCreated {
		t.Fatalf("create server: %d %v", code, out)
	}
	id := out["data"].(map[string]any)["id"].(string)
	if out["job"] == nil {
		t.Fatal("create server should return a job")
	}
	code, _ = do(t, h, "GET", "/api/v1/servers/"+id, token, "")
	if code != 200 {
		t.Fatalf("get server: %d", code)
	}
	code, _ = do(t, h, "DELETE", "/api/v1/servers/"+id, token, "")
	if code != 200 {
		t.Fatalf("delete server: %d", code)
	}
	code, _ = do(t, h, "GET", "/api/v1/servers/"+id, token, "")
	if code != http.StatusNotFound {
		t.Fatalf("deleted server should 404, got %d", code)
	}
}

func TestWebsiteCRUDAndSuspend(t *testing.T) {
	h := testApp(t)
	token := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/websites", token,
		`{"domain":"new-site.example.com","server_id":"srv_fra1"}`)
	if code != http.StatusCreated {
		t.Fatalf("create website: %d %v", code, out)
	}
	id := out["data"].(map[string]any)["id"].(string)
	code, out = do(t, h, "POST", "/api/v1/websites/"+id+"/suspend", token, "")
	if code != 200 || out["data"].(map[string]any)["status"] != "suspended" {
		t.Fatalf("suspend: %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/v1/websites/"+id+"/activate", token, "")
	if code != 200 || out["data"].(map[string]any)["status"] != "active" {
		t.Fatalf("activate: %d %v", code, out)
	}
}

func TestTenantIsolation(t *testing.T) {
	h := testApp(t)
	customer := login(t, h, "customer@lirapanel.local") // org_acme
	// Customer must not see org_demo's server or website. rc5: server
	// endpoints are admin/reseller-only, so customers get 403 outright.
	if code, _ := do(t, h, "GET", "/api/v1/servers/srv_fra1", customer, ""); code != http.StatusForbidden {
		t.Fatalf("customer server read should 403, got %d", code)
	}
	if code, _ := do(t, h, "GET", "/api/v1/websites/web_1", customer, ""); code != http.StatusNotFound {
		t.Fatalf("cross-tenant website should 404, got %d", code)
	}
	if code, _ := do(t, h, "GET", "/api/v1/servers", customer, ""); code != http.StatusForbidden {
		t.Fatalf("customer server list should 403, got %d", code)
	}
	// Customer creating a website cannot target another tenant's server.
	code, _ := do(t, h, "POST", "/api/v1/websites", customer,
		`{"domain":"evil.example.com","server_id":"srv_fra1"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("cross-tenant website create should 400, got %d", code)
	}
}

func TestJobCancel(t *testing.T) {
	h := testApp(t)
	token := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/jobs/job_demo2/cancel", token, "")
	if code != 200 || out["data"].(map[string]any)["status"] != "cancelled" {
		t.Fatalf("cancel queued job: %d %v", code, out)
	}
	code, _ = do(t, h, "POST", "/api/v1/jobs/job_demo1/cancel", token, "")
	if code != http.StatusConflict {
		t.Fatalf("cancelling succeeded job should 409, got %d", code)
	}
}

func TestMonitoringOverview(t *testing.T) {
	h := testApp(t)
	token := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "GET", "/api/v1/monitoring/overview", token, "")
	data := out["data"].(map[string]any)
	if code != 200 || data["servers_total"].(float64) != 3 || data["websites_total"].(float64) != 4 {
		t.Fatalf("overview: %d %v", code, out)
	}
}

func TestGenericResourceValidation(t *testing.T) {
	h := testApp(t)
	token := login(t, h, "admin@lirapanel.local")
	// v0.2.0: engine defaults to mariadb; invalid identifier is rejected.
	code, _ := do(t, h, "POST", "/api/v1/databases", token, `{"name":"Bad-Name!"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid database name should 400, got %d", code)
	}
	code, out := do(t, h, "POST", "/api/v1/databases", token,
		`{"name":"app_db","engine":"mariadb"}`)
	if code != http.StatusCreated || out["job"] == nil || out["credentials"] == nil {
		t.Fatalf("create database: %d %v", code, out)
	}
}

func TestPasswordHashing(t *testing.T) {
	hash, salt := hashPassword("secret-password")
	if hash == "secret-password" || !verifyPassword("secret-password", hash, salt) {
		t.Fatal("argon2id hash/verify failed")
	}
	if verifyPassword("wrong", hash, salt) {
		t.Fatal("wrong password verified")
	}
}
