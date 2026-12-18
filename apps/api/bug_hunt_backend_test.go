// SPDX-License-Identifier: AGPL-3.0-only
package main

// A-Z backend bug-hunt regressions: DB import validator bypasses,
// website PATCH mass-assignment, alias/www name conflicts, email
// domain hijack, Docker Compose $ interpolation mangling pasted
// passwords, seed agent-version drift, search coverage gaps, and
// file-manager ".." substring / editor size-cap bugs.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBugHuntDBImportValidatorBypasses(t *testing.T) {
	bad := []string{
		"CREATE/**/USER 'x'@'localhost' IDENTIFIED BY 'p';",
		"DROP/**/DATABASE other_db;",
		"/*!50000 GRANT ALL ON *.* TO 'x'@'localhost' */;",
		"SELECT 1; USE other_db; CREATE TABLE t (id INT);",
		"INSERT INTO other_db.t VALUES (1);",
		"INSERT INTO `other_db`.`t` VALUES (1);",
		"UPDATE mysql.user SET authentication_string='x';",
		"CREATE TABLE other_db.t (id INT);",
		"LOAD/**/DATA INFILE '/etc/passwd' INTO TABLE t;",
		"ALTER USER 'root'@'localhost' IDENTIFIED BY 'p';",
		"DELETE FROM other_db.t;",
		"CALL other_db.evil();",
	}
	for _, sql := range bad {
		if err := validateImportSQL(sql, "shop_db"); err == nil {
			t.Fatalf("dangerous import accepted: %q", sql)
		}
		if _, err := scanImportSQLRC27(strings.NewReader(sql+"\n"), nil, "shop_db"); err == nil {
			t.Fatalf("dangerous import accepted by scanner: %q", sql)
		}
	}
	// Statement split across lines must still be caught by scanner.
	if _, err := scanImportSQLRC27(strings.NewReader("USE\n other_db;\n"), nil, "shop_db"); err == nil {
		t.Fatal("split-line USE other_db accepted by scanner")
	}
	good := []string{
		"CREATE TABLE t (id INT); INSERT INTO t VALUES (1);",
		"INSERT INTO t VALUES ('GRANT ALL; USE other_db; a.b');",
		"INSERT INTO shop_db.t VALUES (1);",
		"INSERT INTO `shop_db`.`t` VALUES (1);",
		"CREATE VIEW v AS SELECT t.id FROM shop_db.t t;",
		"/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;",
		"-- GRANT ALL is mentioned in a comment\nCREATE TABLE t (id INT);",
		"USE shop_db; CREATE TABLE t (id INT);",
	}
	for _, sql := range good {
		if err := validateImportSQL(sql, "shop_db"); err != nil {
			t.Fatalf("legit import rejected: %q: %v", sql, err)
		}
	}
}

func TestBugHuntPatchWebsiteMassAssignment(t *testing.T) {
	h, a := rc27DemoApp(t)
	customer := a.sessions.create("usr_customer")
	admin := a.sessions.create("usr_admin")
	// web_4 belongs to the demo customer.
	for _, body := range []string{
		`{"owner_id":"usr_admin"}`,
		`{"status":"active"}`,
		`{"ssl":true}`,
		`{"php_version":"../../etc"}`,
		`{"ip_address":"203.0.113.99"}`,
		`{"domain":"evil.example.com"}`,
	} {
		if code, out := do(t, h, "PATCH", "/api/v1/websites/web_4", customer, body); code < 400 {
			t.Fatalf("customer PATCH %s: got %d, want error: %v", body, code, out)
		}
	}
	site, _ := a.store.Website("web_4")
	if site.OwnerID != "usr_customer" || site.Status != "suspended" || site.SSL ||
		site.PHPVersion == "../../etc" {
		t.Fatalf("website mutated by rejected PATCH: %+v", site)
	}
	if code, out := do(t, h, "PATCH", "/api/v1/websites/web_4", admin,
		`{"owner_id":"usr_nobody"}`); code != http.StatusBadRequest {
		t.Fatalf("admin PATCH unknown owner: %d %v", code, out)
	}
	if code, out := do(t, h, "PATCH", "/api/v1/websites/web_4", admin,
		`{"status":"active"}`); code != http.StatusOK {
		t.Fatalf("admin PATCH status: %d %v", code, out)
	}
}

func TestBugHuntWebsiteAliasAndWWWConflicts(t *testing.T) {
	h, a := rc27DemoApp(t)
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "POST", "/api/v1/domains", admin,
		`{"domain":"taken.example.com","kind":"alias","website_id":"web_1"}`)
	if code != http.StatusCreated {
		t.Fatalf("create alias: %d %v", code, out)
	}
	// Same name as a new website, as another alias, and the www.
	// form of an existing primary site must all conflict.
	for _, tc := range []struct{ path, body string }{
		{"/api/v1/websites", `{"domain":"taken.example.com"}`},
		{"/api/v1/domains", `{"domain":"taken.example.com","kind":"alias","website_id":"web_2"}`},
		{"/api/v1/websites", `{"domain":"www.demo-shop.example.com"}`},
		{"/api/v1/domains", `{"domain":"www.demo-shop.example.com","kind":"alias","website_id":"web_2"}`},
	} {
		if code, out := do(t, h, "POST", tc.path, admin, tc.body); code != http.StatusConflict {
			t.Fatalf("POST %s %s: got %d, want 409: %v", tc.path, tc.body, code, out)
		}
	}
}

func TestBugHuntEmailDomainHijack(t *testing.T) {
	h, a := rc27DemoApp(t)
	customer := a.sessions.create("usr_customer")
	// demo-shop.example.com is the reseller's website.
	for _, tc := range []struct{ path, body string }{
		{"/api/v1/mailboxes", `{"local_part":"info","domain":"demo-shop.example.com","password":"LongEnough1!"}`},
		{"/api/v1/mail/aliases", `{"source":"demo-shop.example.com","destination":"x@acme-portfolio.example.com","kind":"catch_all"}`},
		{"/api/v1/mail/domains", `{"domain":"demo-shop.example.com"}`},
		{"/api/v1/mailboxes", `{"local_part":"info","domain":"sub.demo-shop.example.com","password":"LongEnough1!"}`},
	} {
		if code, out := do(t, h, "POST", tc.path, customer, tc.body); code != http.StatusForbidden {
			t.Fatalf("POST %s %s: got %d, want 403: %v", tc.path, tc.body, code, out)
		}
	}
	// Own domain and unclaimed standalone mail domain still work.
	if code, out := do(t, h, "POST", "/api/v1/mailboxes", customer,
		`{"local_part":"info","domain":"acme-portfolio.example.com","password":"LongEnough1!"}`); code != http.StatusCreated {
		t.Fatalf("own-domain mailbox: %d %v", code, out)
	}
	if code, out := do(t, h, "POST", "/api/v1/mailboxes", customer,
		`{"local_part":"info","domain":"standalone-mail.example.com","password":"LongEnough1!"}`); code != http.StatusCreated {
		t.Fatalf("unclaimed-domain mailbox: %d %v", code, out)
	}
}

func TestBugHuntDockerPasswordDollarEscaping(t *testing.T) {
	if got := yamlQuote("Pa$HOMEword1"); got != `"Pa$$HOMEword1"` {
		t.Fatalf("yamlQuote $ escaping: %s", got)
	}
	for _, id := range []string{"nextcloud", "redis", "mysql", "vaultwarden"} {
		var yaml string
		for _, c := range dockerCatalog() {
			if c.ID == id {
				yaml = c.compose(id+"-x", 20001, "boss", "Pa$HOMEword1", "dbpass", "http://example.com:20001/")
			}
		}
		if yaml == "" || !strings.Contains(yaml, "Pa$$HOMEword1") ||
			strings.Contains(yaml, "Pa$HOMEword1") {
			t.Fatalf("%s compose does not escape $ in pasted password:\n%s", id, yaml)
		}
	}
}

func TestBugHuntSeedAgentVersionMatchesPanel(t *testing.T) {
	for _, srv := range seedStore().Servers() {
		if srv.AgentVersion != version {
			t.Fatalf("seed server %s agent_version %q, want panel version %q",
				srv.ID, srv.AgentVersion, version)
		}
	}
}

func TestBugHuntSearchCoverageAndIsolation(t *testing.T) {
	h, store, tok := rc14App(t)
	store.CreateResource("ftp_accounts", Resource{
		OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"username": "acmeftp", "status": "active"}})
	store.CreateResource("cron_jobs", Resource{
		OrganizationID: "org_acme", OwnerID: "usr_customer",
		Fields: map[string]any{"schedule": "0 3 * * *", "command": "/usr/bin/php acme-cron.php"}})
	store.CreateResource("ftp_accounts", Resource{
		OrganizationID: "org_demo", OwnerID: "usr_reseller",
		Fields: map[string]any{"username": "secretftp", "status": "active"}})
	for _, q := range []string{"acmeftp", "acme-cron"} {
		code, out := do(t, h, "GET", "/api/v1/search?q="+q, tok["customer"], "")
		if code != 200 || len(rc14Data(t, out)["results"].([]any)) != 1 {
			t.Fatalf("customer search %q: %d %v", q, code, out)
		}
	}
	if _, out := do(t, h, "GET", "/api/v1/search?q=secretftp", tok["customer"], ""); len(rc14Data(t, out)["results"].([]any)) != 0 {
		t.Fatalf("customer search leaked other tenant FTP account: %v", out)
	}
	if _, out := do(t, h, "GET", "/api/v1/search?q=fra-web-01", tok["customer"], ""); len(rc14Data(t, out)["results"].([]any)) != 0 {
		t.Fatalf("customer search leaked server: %v", out)
	}
	if _, out := do(t, h, "GET", "/api/v1/search?q=fra-web-01", tok["admin"], ""); len(rc14Data(t, out)["results"].([]any)) == 0 {
		t.Fatalf("admin search should find server: %v", out)
	}
}

func TestBugHuntFileManagerDotDotAndEditorCap(t *testing.T) {
	h, a, root := rc6App(t)
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"files-bug.example.com"}`)
	if code != http.StatusCreated {
		t.Fatalf("create website: %d %v", code, out)
	}
	siteID := out["data"].(map[string]any)["id"].(string)
	// Legit ".." inside a filename segment is not traversal.
	if _, err := a.prov.resolveInDocRoot("files-bug.example.com", "archive..2026.txt"); err != nil {
		t.Fatalf("legit .. filename rejected: %v", err)
	}
	for _, rel := range []string{"../secret", "sub/../secret", ".."} {
		if _, err := a.prov.resolveInDocRoot("files-bug.example.com", rel); err == nil {
			t.Fatalf("traversal %q accepted", rel)
		}
	}
	// Editor save: >1 MiB (old decodeJSON cap) up to 2 MiB works.
	big := strings.Repeat("a", 1536*1024)
	code, out = do(t, h, "POST", "/api/v1/websites/"+siteID+"/files/content", admin,
		`{"path":"big.txt","content":"`+big+`"}`)
	if code != http.StatusOK {
		t.Fatalf("save 1.5MiB file: %d %v", code, out)
	}
	if info, err := os.Stat(filepath.Join(root,
		"www/files-bug.example.com/public_html/big.txt")); err != nil || info.Size() != int64(len(big)) {
		t.Fatalf("big.txt on disk: %v %v", info, err)
	}
	// Root and folders are not editable files.
	if code, _ := do(t, h, "POST", "/api/v1/websites/"+siteID+"/files/content", admin,
		`{"path":".","content":"x"}`); code != http.StatusBadRequest {
		t.Fatalf("save over root: %d, want 400", code)
	}
	_ = os.MkdirAll(filepath.Join(root, "www/files-bug.example.com/public_html/subdir"), 0o755)
	if code, _ := do(t, h, "POST", "/api/v1/websites/"+siteID+"/files/content", admin,
		`{"path":"subdir","content":"x"}`); code != http.StatusBadRequest {
		t.Fatalf("save over folder: %d, want 400", code)
	}
}
