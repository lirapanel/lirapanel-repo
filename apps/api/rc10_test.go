// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc10 tests: BIND ns1/ns2 glue. ZoneFile declares ns1/ns2.<zone>
// as NS, so in-zone A glue must exist or named-checkzone rejects
// the zone and record creates 502 (rc9 live: acceptance
// PASS40/FAIL1, first create after repair 502 once then ok).

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func glueCount(a *app, zoneID string) map[string]int {
	out := map[string]int{}
	for _, rec := range a.zoneRecords(zoneID) {
		if fieldStr(rec, "type") == "A" {
			out[fieldStr(rec, "name")]++
			if fieldStr(rec, "name") == "ns1" || fieldStr(rec, "name") == "ns2" {
				if fieldStr(rec, "value") != "203.0.113.10" {
					out["bad-value"]++
				}
			}
		}
	}
	return out
}

func TestRC10ZoneFileSynthesisesGlueFromApex(t *testing.T) {
	zf := ZoneFile("example.com", 2026121501, []DNSRecord{
		{Name: "@", Type: "A", Value: "203.0.113.10", TTL: 3600},
		{Name: "@", Type: "MX", Value: "mail.example.com", TTL: 3600, Priority: 10},
		{Name: "mail", Type: "A", Value: "203.0.113.10", TTL: 3600},
	})
	for _, want := range []string{
		"@ 3600 IN NS ns1.example.com.",
		"@ 3600 IN NS ns2.example.com.",
		"ns1 3600 IN A 203.0.113.10",
		"ns2 3600 IN A 203.0.113.10",
	} {
		if !strings.Contains(zf, want) {
			t.Fatalf("zone file missing %q:\n%s", want, zf)
		}
	}
	if bin, err := exec.LookPath("named-checkzone"); err == nil {
		path := filepath.Join(t.TempDir(), "db.example.com")
		if err := os.WriteFile(path, []byte(zf), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(bin, "example.com", path).CombinedOutput(); err != nil {
			t.Fatalf("named-checkzone rejected zone: %v\n%s\n%s", err, out, zf)
		}
	}
	// Existing glue is not duplicated by the fallback.
	zf2 := ZoneFile("example.com", 2026121501, []DNSRecord{
		{Name: "@", Type: "A", Value: "203.0.113.10", TTL: 3600},
		{Name: "ns1", Type: "A", Value: "203.0.113.10", TTL: 3600},
		{Name: "ns2", Type: "A", Value: "203.0.113.10", TTL: 3600},
	})
	if strings.Count(zf2, "ns1 3600 IN A") != 1 || strings.Count(zf2, "ns2 3600 IN A") != 1 {
		t.Fatalf("glue duplicated:\n%s", zf2)
	}
}

func TestRC10ManualZoneCreateGetsGlueAndFirstRecordOK(t *testing.T) {
	h, a, _ := rc6App(t)
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "POST", "/api/v1/dns/zones", admin,
		`{"domain":"glue.example.com"}`)
	if code != http.StatusCreated {
		t.Fatalf("zone create: %d %v", code, out)
	}
	zoneID := out["data"].(map[string]any)["id"].(string)
	if g := glueCount(a, zoneID); g["ns1"] != 1 || g["ns2"] != 1 || g["bad-value"] != 0 {
		t.Fatalf("glue after zone create: %v", g)
	}
	// First record create must succeed first time (no 502-then-ok).
	code, out = do(t, h, "POST", "/api/v1/dns/zones/"+zoneID+"/records", admin,
		`{"name":"accept","type":"TXT","value":"hello","ttl":300}`)
	if code != http.StatusCreated {
		t.Fatalf("first record create: %d %v", code, out)
	}
}

func TestRC10LegacyZoneWithoutGlueRepairedOnFirstCreate(t *testing.T) {
	h, a, _ := rc6App(t)
	admin := a.sessions.create("usr_admin")
	// Simulate a pre-rc10 zone: apex/mail records, no ns1/ns2 glue.
	zone := a.store.CreateResource("dns_zones", Resource{
		OrganizationID: "org_main", OwnerID: "usr_admin",
		Fields: map[string]any{"domain": "legacy.example.com",
			"name": "legacy.example.com", "serial": int64(2026121501),
			"status": "active"}})
	a.addDNSRecord(&zone, "usr_admin", DNSRecord{Name: "@", Type: "A", Value: "203.0.113.10", TTL: 3600})
	a.addDNSRecord(&zone, "usr_admin", DNSRecord{Name: "mail", Type: "A", Value: "203.0.113.10", TTL: 3600})
	if g := glueCount(a, zone.ID); g["ns1"] != 0 || g["ns2"] != 0 {
		t.Fatalf("legacy fixture should have no glue: %v", g)
	}
	code, out := do(t, h, "POST", "/api/v1/dns/zones/"+zone.ID+"/records", admin,
		`{"name":"accept","type":"TXT","value":"hello","ttl":300}`)
	if code != http.StatusCreated {
		t.Fatalf("first record create on legacy zone: %d %v", code, out)
	}
	if g := glueCount(a, zone.ID); g["ns1"] != 1 || g["ns2"] != 1 || g["bad-value"] != 0 {
		t.Fatalf("glue after repair: %v", g)
	}
	// Idempotent: second create adds no duplicate glue.
	code, _ = do(t, h, "POST", "/api/v1/dns/zones/"+zone.ID+"/records", admin,
		`{"name":"accept2","type":"TXT","value":"world","ttl":300}`)
	if code != http.StatusCreated {
		t.Fatalf("second record create: %d", code)
	}
	if g := glueCount(a, zone.ID); g["ns1"] != 1 || g["ns2"] != 1 {
		t.Fatalf("glue duplicated: %v", g)
	}
}
