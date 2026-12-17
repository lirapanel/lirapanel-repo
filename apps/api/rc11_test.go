// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc11 tests: ns1/ns2 glue must exist as STORE records for every
// auto/manual zone (rc10 live: auto-created test zone records list
// missing ns1/ns2, zone file only synthesised glue).

import (
	"net/http"
	"strings"
	"testing"
)

func TestRC11RecordsListRepairsLegacyZoneGlue(t *testing.T) {
	h, a, _ := rc6App(t)
	admin := a.sessions.create("usr_admin")
	zone := a.store.CreateResource("dns_zones", Resource{
		OrganizationID: "org_main", OwnerID: "usr_admin",
		Fields: map[string]any{"domain": "accept-test.example.com",
			"name": "accept-test.example.com", "serial": int64(2026121501),
			"status": "active"}})
	a.addDNSRecord(&zone, "usr_admin", DNSRecord{Name: "@", Type: "A", Value: "203.0.113.10", TTL: 3600})
	a.addDNSRecord(&zone, "usr_admin", DNSRecord{Name: "mail", Type: "A", Value: "203.0.113.10", TTL: 3600})
	code, out := do(t, h, "GET", "/api/v1/dns/zones/"+zone.ID+"/records?limit=100", admin, "")
	if code != http.StatusOK {
		t.Fatalf("records list: %d %v", code, out)
	}
	if g := glueCount(a, zone.ID); g["ns1"] != 1 || g["ns2"] != 1 || g["bad-value"] != 0 {
		t.Fatalf("glue after records list repair: %v", g)
	}
	// Idempotent.
	code, _ = do(t, h, "GET", "/api/v1/dns/zones/"+zone.ID+"/records?limit=100", admin, "")
	if code != http.StatusOK {
		t.Fatalf("second records list: %d", code)
	}
	if g := glueCount(a, zone.ID); g["ns1"] != 1 || g["ns2"] != 1 {
		t.Fatalf("glue duplicated: %v", g)
	}
}

func TestRC11SyncZoneGlueWithoutProvisioner(t *testing.T) {
	_, a, _ := rc6App(t)
	a.prov = nil
	zone := a.store.CreateResource("dns_zones", Resource{
		OrganizationID: "org_main", OwnerID: "usr_admin",
		Fields: map[string]any{"domain": "noprov.example.com",
			"name": "noprov.example.com", "serial": int64(2026121501),
			"status": "active"}})
	if err := a.syncZone(nil, &zone); err != nil {
		t.Fatal(err)
	}
	if g := glueCount(a, zone.ID); g["ns1"] != 1 || g["ns2"] != 1 {
		t.Fatalf("glue without provisioner: %v", g)
	}
}

func TestRC11AutoWebsiteZoneHasGlueInRecordsList(t *testing.T) {
	h, a, _ := rc6App(t)
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"accept-test.example.com","php_version":"8.3"}`)
	if code != http.StatusCreated {
		t.Fatalf("website create: %d %v", code, out)
	}
	var zoneID string
	for _, z := range a.store.Resources("dns_zones") {
		if fieldStr(z, "domain") == "accept-test.example.com" {
			zoneID = z.ID
		}
	}
	if zoneID == "" {
		t.Fatal("auto zone missing")
	}
	code, out = do(t, h, "GET", "/api/v1/dns/zones/"+zoneID+"/records?limit=100", admin, "")
	if code != http.StatusOK {
		t.Fatalf("records list: %d %v", code, out)
	}
	seen := map[string]bool{}
	for _, item := range out["data"].([]any) {
		f := item.(map[string]any)["fields"].(map[string]any)
		if f["type"] == "A" && (f["name"] == "ns1" || f["name"] == "ns2") {
			seen[f["name"].(string)] = true
			if !strings.HasPrefix(f["value"].(string), "203.0.113.") {
				t.Fatalf("glue value: %v", f)
			}
		}
	}
	if !seen["ns1"] || !seen["ns2"] {
		t.Fatalf("records list missing glue: %v", seen)
	}
}
