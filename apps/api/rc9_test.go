// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc9 tests: BIND zone TXT chunking (DKIM >255 chars), existing-zone
// repair re-sync, marketplace/Docker catalog install audit checks.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestRC9LongTXTChunkedForBind(t *testing.T) {
	dkim := "v=DKIM1; k=rsa; p=" + strings.Repeat("AbCdEfGh12345678+/=", 22) // ~436 chars
	zf := ZoneFile("example.com", 2026121501, []DNSRecord{
		{Name: "default._domainkey", Type: "TXT", Value: dkim, TTL: 3600},
		{Name: "@", Type: "TXT", Value: "v=spf1 mx -all", TTL: 3600},
		{Name: "_dmarc", Type: "TXT", Value: "v=DMARC1; p=none; rua=mailto:postmaster@example.com", TTL: 3600},
	})
	// Every quoted character-string must be <=255 bytes.
	re := regexp.MustCompile(`"([^"]*)"`)
	var dkimChunks []string
	for _, line := range strings.Split(zf, "\n") {
		for _, m := range re.FindAllStringSubmatch(line, -1) {
			if len(m[1]) > 255 {
				t.Fatalf("quoted string %d chars >255 in line: %s", len(m[1]), line)
			}
		}
		if strings.Contains(line, "_domainkey") {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				dkimChunks = append(dkimChunks, m[1])
			}
		}
	}
	if len(dkimChunks) < 2 {
		t.Fatalf("DKIM TXT not chunked: %v", dkimChunks)
	}
	if strings.Join(dkimChunks, "") != dkim {
		t.Fatalf("chunk concatenation != original DKIM value")
	}
	// Short TXT stays a single string.
	if !strings.Contains(zf, `"v=spf1 mx -all"`) {
		t.Fatalf("short SPF TXT changed: %s", zf)
	}
	// Real named-checkzone when available on this host.
	if bin, err := exec.LookPath("named-checkzone"); err == nil {
		dir := t.TempDir()
		path := filepath.Join(dir, "db.example.com")
		if err := os.WriteFile(path, []byte(zf), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(bin, "example.com", path).CombinedOutput(); err != nil {
			t.Fatalf("named-checkzone rejected zone: %v\n%s\n%s", err, out, zf)
		}
	}
}

func TestRC9TxtZoneValueEdgeCases(t *testing.T) {
	if got := txtZoneValue(`"already quoted"`); got != `"already quoted"` {
		t.Fatalf("quoted input: %s", got)
	}
	long := strings.Repeat("é", 200) // 400 bytes UTF-8
	got := txtZoneValue(long)
	re := regexp.MustCompile(`"([^"]*)"`)
	var joined string
	for _, m := range re.FindAllStringSubmatch(got, -1) {
		if len(m[1]) > 255 {
			t.Fatalf("utf8 chunk %d bytes", len(m[1]))
		}
		joined += m[1]
	}
	if joined != long {
		t.Fatalf("utf8 concatenation mismatch")
	}
}

func TestRC9MarketplaceCatalogInstallable(t *testing.T) {
	ready := map[string]bool{}
	for _, app := range appCatalog() {
		if app.Status == "ready" {
			ready[app.ID] = true
			if app.ID != "wordpress" && app.ID != "ghost" && app.URL == "" {
				t.Fatalf("ready app %s has no download URL", app.ID)
			}
		}
	}
	for _, id := range []string{"wordpress", "drupal", "joomla", "matomo", "nextcloud", "ghost", "opencart", "mediawiki"} {
		if !ready[id] {
			t.Fatalf("marketplace app %s not ready", id)
		}
	}
}
