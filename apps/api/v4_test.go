// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// testAppV4: real provisioner pointed at temp dirs, service ops skipped.
func testAppV4(t *testing.T) (http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("LIRA_MAIL_ROOT", filepath.Join(dir, "mail"))
	t.Setenv("LIRA_POSTFIX_DIR", filepath.Join(dir, "postfix"))
	t.Setenv("LIRA_DOVECOT_DIR", filepath.Join(dir, "dovecot"))
	t.Setenv("LIRA_OPENDKIM_DIR", filepath.Join(dir, "opendkim"))
	t.Setenv("LIRA_BIND_DIR", filepath.Join(dir, "bind"))
	t.Setenv("LIRA_VSFTPD_DIR", filepath.Join(dir, "vsftpd"))
	t.Setenv("LIRA_SSH_AUTHORIZED_KEYS", filepath.Join(dir, "ssh", "authorized_keys"))
	t.Setenv("LIRA_WEB_ROOT", filepath.Join(dir, "www"))
	cfg := provConfigFromEnv()
	cfg.SkipServiceOps = true
	cfg.WebRoot = filepath.Join(dir, "www")
	a := &app{store: seedStore(), sessions: newSessionStore(),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), prov: NewProvisioner(cfg)}
	return a.routes(), dir
}

func TestSHA512CryptVector(t *testing.T) {
	// Known crypt(3) vector.
	got := sha512Crypt("Hello world!", "saltstring", 5000)
	want := "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"
	if got != want {
		t.Fatalf("sha512crypt mismatch:\n got %s\nwant %s", got, want)
	}
}

func TestMailboxLifecycleAndConfig(t *testing.T) {
	h, dir := testAppV4(t)
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/mailboxes", admin,
		`{"local_part":"info","domain":"shop.example.com","password":"Mailbox!Pass1","quota_mb":1024}`)
	if code != 201 {
		t.Fatalf("create mailbox: %d %v", code, out)
	}
	data := out["data"].(map[string]any)
	fields := data["fields"].(map[string]any)
	if fields["email"] != "info@shop.example.com" {
		t.Fatalf("email field: %v", fields)
	}
	if _, leaked := fields["password_hash"]; leaked {
		t.Fatal("password hash leaked in API response")
	}
	mbID := data["id"].(string)
	// Config files generated with hash only.
	users, err := os.ReadFile(filepath.Join(dir, "dovecot", "users"))
	if err != nil || !strings.Contains(string(users), "info@shop.example.com:{SHA512-CRYPT}$6$") {
		t.Fatalf("dovecot users file: %v %s", err, users)
	}
	if strings.Contains(string(users), "Mailbox!Pass1") {
		t.Fatal("plaintext password in dovecot users file")
	}
	boxMaps, _ := os.ReadFile(filepath.Join(dir, "postfix", "virtual_mailbox_maps"))
	if !strings.Contains(string(boxMaps), "info@shop.example.com shop.example.com/info/") {
		t.Fatalf("postfix mailbox maps: %s", boxMaps)
	}
	if _, err := os.Stat(filepath.Join(dir, "mail", "shop.example.com", "info", "Maildir", "cur")); err != nil {
		t.Fatalf("maildir not created: %v", err)
	}
	// DKIM auto-created for the domain.
	code, out = do(t, h, "GET", "/api/v1/mail/dns-records?domain=shop.example.com", admin, "")
	if code != 200 {
		t.Fatalf("dns records: %d %v", code, out)
	}
	raw, _ := json.Marshal(out)
	for _, want := range []string{"v=spf1", "v=DMARC1", "v=DKIM1", "MX"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("suggested DNS missing %s: %s", want, raw)
		}
	}
	priv := filepath.Join(dir, "opendkim", "keys", "shop.example.com", "default.private")
	if fi, err := os.Stat(priv); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("dkim private key perms: %v %v", fi, err)
	}
	// Duplicate + weak password rejected.
	code, _ = do(t, h, "POST", "/api/v1/mailboxes", admin,
		`{"local_part":"info","domain":"shop.example.com","password":"Mailbox!Pass1"}`)
	if code != 409 {
		t.Fatalf("duplicate mailbox: got %d want 409", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/mailboxes", admin,
		`{"local_part":"weak","domain":"shop.example.com","password":"short"}`)
	if code != 400 {
		t.Fatalf("weak password: got %d want 400", code)
	}
	// Alias + catch-all.
	code, out = do(t, h, "POST", "/api/v1/mail/aliases", admin,
		`{"source":"sales@shop.example.com","destination":"info@shop.example.com","kind":"alias"}`)
	if code != 201 {
		t.Fatalf("alias: %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/v1/mail/aliases", admin,
		`{"source":"shop.example.com","destination":"info@shop.example.com","kind":"catch_all"}`)
	if code != 201 || out["data"].(map[string]any)["fields"].(map[string]any)["source"] != "@shop.example.com" {
		t.Fatalf("catch-all: %d %v", code, out)
	}
	aliasMaps, _ := os.ReadFile(filepath.Join(dir, "postfix", "virtual_alias_maps"))
	if !strings.Contains(string(aliasMaps), "@shop.example.com info@shop.example.com") {
		t.Fatalf("alias maps: %s", aliasMaps)
	}
	// Patch quota + autoresponder.
	code, out = do(t, h, "PATCH", "/api/v1/mailboxes/"+mbID, admin,
		`{"quota_mb":512,"autoresponder_enabled":true,"autoresponder_subject":"Away","autoresponder_message":"Back soon"}`)
	if code != 200 {
		t.Fatalf("patch mailbox: %d %v", code, out)
	}
	sieve, err := os.ReadFile(filepath.Join(dir, "mail", "shop.example.com", "info", ".dovecot.sieve"))
	if err != nil || !strings.Contains(string(sieve), "vacation") {
		t.Fatalf("sieve autoresponder: %v %s", err, sieve)
	}
	// Isolation: demo customer cannot see admin mailbox.
	cust := login(t, h, "customer@lirapanel.local")
	code, out = do(t, h, "GET", "/api/v1/mailboxes", cust, "")
	raw, _ = json.Marshal(out)
	if strings.Contains(string(raw), "info@shop.example.com") {
		t.Fatalf("customer sees admin mailbox: %s", raw)
	}
	// Delete.
	code, _ = do(t, h, "DELETE", "/api/v1/mailboxes/"+mbID, admin, "")
	if code != 200 {
		t.Fatalf("delete mailbox: %d", code)
	}
}

func TestDNSZoneLifecycle(t *testing.T) {
	h, dir := testAppV4(t)
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/dns/zones", admin, `{"domain":"zone.example.com"}`)
	if code != 201 {
		t.Fatalf("create zone: %d %v", code, out)
	}
	zoneID := out["data"].(map[string]any)["id"].(string)
	code, out = do(t, h, "POST", "/api/v1/dns/zones/"+zoneID+"/template", admin,
		`{"template":"full","ip":"203.0.113.55"}`)
	if code != 200 || out["added"].(float64) < 8 {
		t.Fatalf("template: %d %v", code, out)
	}
	// Invalid A record rejected.
	code, _ = do(t, h, "POST", "/api/v1/dns/zones/"+zoneID+"/records", admin,
		`{"name":"bad","type":"A","value":"not-an-ip"}`)
	if code != 400 {
		t.Fatalf("invalid A: got %d want 400", code)
	}
	code, out = do(t, h, "POST", "/api/v1/dns/zones/"+zoneID+"/records", admin,
		`{"name":"api","type":"A","value":"203.0.113.56","ttl":300}`)
	if code != 201 {
		t.Fatalf("add record: %d %v", code, out)
	}
	recID := out["data"].(map[string]any)["id"].(string)
	// Zone file on disk + export.
	zf, err := os.ReadFile(filepath.Join(dir, "bind", "db.zone.example.com"))
	if err != nil || !strings.Contains(string(zf), "api 300 IN A 203.0.113.56") ||
		!strings.Contains(string(zf), "IN SOA") || !strings.Contains(string(zf), "IN MX 10 mail.zone.example.com.") {
		t.Fatalf("zone file: %v\n%s", err, zf)
	}
	code, out = do(t, h, "GET", "/api/v1/dns/zones/"+zoneID+"/export", admin, "")
	if code != 200 || !strings.Contains(out["data"].(map[string]any)["zone_file"].(string), "$TTL") {
		t.Fatalf("export: %d %v", code, out)
	}
	// Patch + delete record.
	code, _ = do(t, h, "PATCH", "/api/v1/dns/records/"+recID, admin, `{"value":"203.0.113.57"}`)
	if code != 200 {
		t.Fatalf("patch record: %d", code)
	}
	zf, _ = os.ReadFile(filepath.Join(dir, "bind", "db.zone.example.com"))
	if !strings.Contains(string(zf), "203.0.113.57") {
		t.Fatalf("zone file not updated after patch:\n%s", zf)
	}
	code, _ = do(t, h, "DELETE", "/api/v1/dns/records/"+recID, admin, "")
	if code != 200 {
		t.Fatalf("delete record: %d", code)
	}
	// Isolation.
	cust := login(t, h, "customer@lirapanel.local")
	code, out = do(t, h, "GET", "/api/v1/dns/zones/"+zoneID+"/records", cust, "")
	if code != 404 {
		t.Fatalf("customer reading admin zone: got %d want 404", code)
	}
}

func TestFTPAccountConfig(t *testing.T) {
	h, dir := testAppV4(t)
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/ftp/accounts", admin,
		`{"username":"shopftp","password":"FtpPassword!1","website_id":"web_1"}`)
	if code != 201 {
		t.Fatalf("create ftp: %d %v", code, out)
	}
	conf, err := os.ReadFile(filepath.Join(dir, "vsftpd", "users", "shopftp"))
	if err != nil || !strings.Contains(string(conf), "local_root=") ||
		!strings.Contains(string(conf), "chroot_local_user=YES") {
		t.Fatalf("vsftpd user conf: %v %s", err, conf)
	}
	if strings.Contains(string(conf), "FtpPassword!1") {
		t.Fatal("FTP password stored in config")
	}
	ftpID := out["data"].(map[string]any)["id"].(string)
	code, _ = do(t, h, "PATCH", "/api/v1/ftp/accounts/"+ftpID, admin, `{"password":"NewFtpPass!22"}`)
	if code != 200 {
		t.Fatalf("ftp password change: %d", code)
	}
	code, _ = do(t, h, "DELETE", "/api/v1/ftp/accounts/"+ftpID, admin, "")
	if code != 200 {
		t.Fatalf("delete ftp: %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "vsftpd", "users", "shopftp")); !os.IsNotExist(err) {
		t.Fatal("vsftpd user conf not removed")
	}
}

func TestSecuritySSHKeysFirewallAudit(t *testing.T) {
	h, _ := testAppV4(t)
	admin := login(t, h, "admin@lirapanel.local")
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(priv.Public())
	if err != nil {
		t.Fatal(err)
	}
	keyLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))) + " paneluser@test"
	body, _ := json.Marshal(map[string]string{"public_key": keyLine, "label": "laptop"})
	code, out := do(t, h, "POST", "/api/v1/security/ssh-keys", admin, string(body))
	if code != 201 {
		t.Fatalf("add ssh key: %d %v", code, out)
	}
	fp := out["data"].(map[string]any)["fingerprint"].(string)
	if !strings.HasPrefix(fp, "SHA256:") {
		t.Fatalf("fingerprint: %s", fp)
	}
	code, _ = do(t, h, "POST", "/api/v1/security/ssh-keys", admin, string(body))
	if code != 400 {
		t.Fatalf("duplicate ssh key: got %d want 400", code)
	}
	code, out = do(t, h, "GET", "/api/v1/security/ssh-keys", admin, "")
	if code != 200 || out["total"].(float64) != 1 {
		t.Fatalf("list ssh keys: %d %v", code, out)
	}
	// Customer cannot manage SSH keys.
	cust := login(t, h, "customer@lirapanel.local")
	code, _ = do(t, h, "GET", "/api/v1/security/ssh-keys", cust, "")
	if code != 403 {
		t.Fatalf("customer ssh keys: got %d want 403", code)
	}
	// Firewall validation + protected port guard.
	code, _ = do(t, h, "POST", "/api/v1/security/firewall/rules", admin,
		`{"port":99999,"proto":"tcp","action":"allow"}`)
	if code != 400 {
		t.Fatalf("invalid port: got %d want 400", code)
	}
	code, out = do(t, h, "DELETE", "/api/v1/security/firewall/rules", admin,
		`{"port":22,"proto":"tcp","action":"allow"}`)
	if code != 400 || !strings.Contains(out["error"].(map[string]any)["message"].(string), "lock yourself out") {
		t.Fatalf("protected SSH port: %d %v", code, out)
	}
	code, _ = do(t, h, "POST", "/api/v1/security/firewall/rules", admin,
		`{"port":8443,"proto":"tcp","action":"allow"}`)
	if code != 200 {
		t.Fatalf("add firewall rule (stubbed): %d", code)
	}
	// Audit + login history recorded.
	code, out = do(t, h, "GET", "/api/v1/security/audit", admin, "")
	if code != 200 || out["total"].(float64) == 0 {
		t.Fatalf("audit log empty: %d %v", code, out)
	}
	code, out = do(t, h, "GET", "/api/v1/security/login-history", admin, "")
	if code != 200 || out["total"].(float64) == 0 {
		t.Fatalf("login history empty: %d %v", code, out)
	}
	// Remove key.
	delBody, _ := json.Marshal(map[string]string{"fingerprint": fp})
	code, _ = do(t, h, "DELETE", "/api/v1/security/ssh-keys", admin, string(delBody))
	if code != 200 {
		t.Fatalf("delete ssh key: %d", code)
	}
}

func TestTOTPEnrollLoginRecovery(t *testing.T) {
	h, _ := testAppV4(t)
	admin := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "POST", "/api/v1/auth/2fa/enroll", admin, "")
	if code != 200 {
		t.Fatalf("enroll: %d %v", code, out)
	}
	secret := out["data"].(map[string]any)["secret"].(string)
	if !strings.Contains(out["data"].(map[string]any)["otpauth_url"].(string), "otpauth://totp/") {
		t.Fatalf("otpauth url: %v", out)
	}
	otp, err := totpCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, out = do(t, h, "POST", "/api/v1/auth/2fa/confirm", admin, `{"code":"`+otp+`"}`)
	if code != 200 {
		t.Fatalf("confirm: %d %v", code, out)
	}
	recovery := out["data"].(map[string]any)["recovery_codes"].([]any)
	if len(recovery) != 8 {
		t.Fatalf("recovery codes: %v", recovery)
	}
	// Login without code -> totp_required; with code -> ok.
	code, out = do(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"admin@lirapanel.local","password":"`+DemoPassword+`"}`)
	if code != 401 || out["error"].(map[string]any)["code"] != "totp_required" {
		t.Fatalf("login without 2fa: %d %v", code, out)
	}
	otp, _ = totpCode(secret, time.Now())
	code, out = do(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"admin@lirapanel.local","password":"`+DemoPassword+`","totp_code":"`+otp+`"}`)
	if code != 200 || out["token"] == nil {
		t.Fatalf("login with 2fa: %d %v", code, out)
	}
	// Recovery code works once.
	rc := recovery[0].(string)
	code, _ = do(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"admin@lirapanel.local","password":"`+DemoPassword+`","totp_code":"`+rc+`"}`)
	if code != 200 {
		t.Fatalf("login with recovery code: %d", code)
	}
	code, _ = do(t, h, "POST", "/api/v1/auth/login", "",
		`{"email":"admin@lirapanel.local","password":"`+DemoPassword+`","totp_code":"`+rc+`"}`)
	if code != 401 {
		t.Fatalf("recovery code reuse: got %d want 401", code)
	}
	// Disable requires password + code.
	otp, _ = totpCode(secret, time.Now())
	code, _ = do(t, h, "POST", "/api/v1/auth/2fa/disable", admin,
		`{"password":"`+DemoPassword+`","code":"`+otp+`"}`)
	if code != 200 {
		t.Fatalf("disable 2fa: %d", code)
	}
	code, _ = loginPw(t, h, "admin@lirapanel.local", DemoPassword)
	if code != 200 {
		t.Fatalf("login after disable: %d", code)
	}
}

func TestZoneFileAndValidation(t *testing.T) {
	zf := ZoneFile("example.com", 2026121501, []DNSRecord{
		{"@", "A", "203.0.113.10", 3600, 0},
		{"@", "MX", "mail.example.com", 3600, 10},
		{"@", "TXT", "v=spf1 mx -all", 3600, 0},
		{"_sip._tcp", "SRV", "5 5060 sip.example.com", 3600, 10},
	})
	for _, want := range []string{"2026121501 ; serial", "@ 3600 IN A 203.0.113.10",
		"@ 3600 IN MX 10 mail.example.com.", `"v=spf1 mx -all"`,
		"_sip._tcp 3600 IN SRV 10 5 5060 sip.example.com.", "IN NS ns1.example.com."} {
		if !strings.Contains(zf, want) {
			t.Fatalf("zone file missing %q:\n%s", want, zf)
		}
	}
	if err := validateDNSRecord("example.com", DNSRecord{"x", "CAA", `0 issue "letsencrypt.org"`, 3600, 0}); err != nil {
		t.Fatalf("valid CAA rejected: %v", err)
	}
	if err := validateDNSRecord("example.com", DNSRecord{"x; rm", "A", "203.0.113.1", 3600, 0}); err == nil {
		t.Fatal("injection-y DNS name accepted")
	}
	_ = context.Background
}
