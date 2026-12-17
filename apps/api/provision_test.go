// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubBin writes an executable stub that logs argv+stdin and succeeds.
func stubBin(t *testing.T, dir, name, extra string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	script := "#!/bin/sh\ncat >> " + filepath.Join(dir, name+".stdin") + "\n" +
		"echo \"$@\" >> " + filepath.Join(dir, name+".args") + "\n" + extra + "\nexit 0\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func testProvisioner(t *testing.T) (*Provisioner, string) {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	_ = os.MkdirAll(bin, 0o755)
	cfg := ProvConfig{
		WebRoot:        filepath.Join(root, "www"),
		NginxAvailable: filepath.Join(root, "sites-available"),
		NginxEnabled:   filepath.Join(root, "sites-enabled"),
		PHPSock:        "/run/php/php8.3-fpm.sock",
		PHPService:     "php8.3-fpm",
		PHPPoolDir:     filepath.Join(root, "pool.d"),
		BackupDir:      filepath.Join(root, "backups"),
		CronFile:       filepath.Join(root, "cron.d", "lirapanel"),
		NginxBin:       stubBin(t, bin, "nginx", "echo 'nginx: test ok'"),
		SystemctlBin:   stubBin(t, bin, "systemctl", "echo active"),
		CertbotBin:     stubBin(t, bin, "certbot", "echo 'cert ok'"),
		MysqlBin:       stubBin(t, bin, "mysql", ""),
		MysqldumpBin:   stubBin(t, bin, "mysqldump", "echo '-- dump'"),
		UfwBin:         stubBin(t, bin, "ufw", "echo 'Status: active'"),
		SkipDNSCheck:   true,
		SkipServiceOps: true,
	}
	return NewProvisioner(cfg), root
}

func TestProvisionWebsiteLifecycle(t *testing.T) {
	p, root := testProvisioner(t)
	ctx := context.Background()
	if err := p.CreateWebsite(ctx, "shop.example.com"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{
		filepath.Join(root, "www/shop.example.com/public_html/index.php"),
		filepath.Join(root, "sites-available/lirapanel-shop.example.com.conf"),
		filepath.Join(root, "sites-enabled/lirapanel-shop.example.com.conf"),
		filepath.Join(root, "pool.d/lirapanel-shop.example.com.conf"),
	} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("missing %s", f)
		}
	}
	vhost, _ := os.ReadFile(filepath.Join(root, "sites-available/lirapanel-shop.example.com.conf"))
	if !strings.Contains(string(vhost), "server_name shop.example.com www.shop.example.com") ||
		!strings.Contains(string(vhost), "fastcgi_pass unix:/run/php/lirapanel-shop.example.com.sock") {
		t.Fatalf("vhost wrong:\n%s", vhost)
	}
	if err := p.SetWebsiteSuspended(ctx, "shop.example.com", true); err != nil {
		t.Fatal(err)
	}
	vhost, _ = os.ReadFile(filepath.Join(root, "sites-available/lirapanel-shop.example.com.conf"))
	if !strings.Contains(string(vhost), "503") {
		t.Fatal("suspended vhost should return 503")
	}
	if err := p.SetWebsiteSuspended(ctx, "shop.example.com", false); err != nil {
		t.Fatal(err)
	}
	if err := p.DeleteWebsite(ctx, "shop.example.com", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "www/shop.example.com")); !os.IsNotExist(err) {
		t.Fatal("site files should be deleted")
	}
}

func TestProvisionRejectsBadDomain(t *testing.T) {
	p, _ := testProvisioner(t)
	for _, d := range []string{"../etc", "bad_domain.com", "-bad.com", "a b.com", "example", "x.com;rm -rf /"} {
		if err := p.CreateWebsite(context.Background(), d); err == nil {
			t.Fatalf("domain %q should be rejected", d)
		}
	}
}

func TestProvisionDatabaseAndSSL(t *testing.T) {
	p, root := testProvisioner(t)
	ctx := context.Background()
	pw, err := p.CreateDatabase(ctx, "app_db", "app_user", "")
	if err != nil || len(pw) < 8 {
		t.Fatalf("create db: pw=%q err=%v", pw, err)
	}
	sql, _ := os.ReadFile(filepath.Join(root, "bin/mysql.stdin"))
	if !strings.Contains(string(sql), "CREATE DATABASE IF NOT EXISTS `app_db`") ||
		!strings.Contains(string(sql), "GRANT ALL PRIVILEGES ON `app_db`.*") {
		t.Fatalf("sql wrong: %s", sql)
	}
	if _, err := p.CreateDatabase(ctx, "bad;DROP", "x_user", ""); err == nil {
		t.Fatal("injection identifier should be rejected")
	}
	if _, err := p.IssueSSL(ctx, "shop.example.com", "admin@example.com"); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(root, "bin/certbot.args"))
	if !strings.Contains(string(args), "--nginx -d shop.example.com") {
		t.Fatalf("certbot args: %s", args)
	}
	if err := p.DeleteDatabase(ctx, "app_db", "app_user"); err != nil {
		t.Fatal(err)
	}
}

func TestBackupRestoreRoundTrip(t *testing.T) {
	p, _ := testProvisioner(t)
	ctx := context.Background()
	if err := p.CreateWebsite(ctx, "blog.example.com"); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(p.docRoot("blog.example.com"), "index.php")
	_ = os.WriteFile(index, []byte("ORIGINAL"), 0o644)
	path, size, err := p.CreateBackup(ctx, "blog.example.com", "blog_db")
	if err != nil || size == 0 {
		t.Fatalf("backup: %v size=%d", err, size)
	}
	_ = os.WriteFile(index, []byte("BROKEN"), 0o644)
	if err := p.RestoreBackup(ctx, path, "blog.example.com"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(index)
	if string(data) != "ORIGINAL" {
		t.Fatalf("restore failed, index=%q", data)
	}
	if err := p.RestoreBackup(ctx, "/etc/passwd", "blog.example.com"); err == nil {
		t.Fatal("restore outside backup dir should be rejected")
	}
}

func TestFileSandboxAndCron(t *testing.T) {
	p, _ := testProvisioner(t)
	if err := p.CreateWebsite(context.Background(), "files.example.com"); err != nil {
		t.Fatal(err)
	}
	_, entries, err := p.ListFiles("files.example.com", "")
	if err != nil || len(entries) == 0 {
		t.Fatalf("list files: %v %v", entries, err)
	}
	for _, rel := range []string{"../secret", "../../etc/passwd", "/etc/passwd"} {
		if _, err := p.resolveInDocRoot("files.example.com", rel); err == nil && rel != "/etc/passwd" {
			t.Fatalf("path %q should be rejected", rel)
		}
	}
	// /etc/passwd is normalised inside docroot, never the real file.
	target, err := p.resolveInDocRoot("files.example.com", "/etc/passwd")
	if err != nil || !strings.HasPrefix(target, p.docRoot("files.example.com")) {
		t.Fatalf("absolute path must stay in docroot: %s %v", target, err)
	}
	entry, err := p.AddCron("0 3 * * *", "/usr/bin/php /var/www/files.example.com/public_html/cron.php")
	if err != nil {
		t.Fatal(err)
	}
	list, _ := p.ListCron()
	if len(list) != 1 || list[0].Schedule != "0 3 * * *" {
		t.Fatalf("cron list: %+v", list)
	}
	if _, err := p.AddCron("bad schedule", "echo hi"); err == nil {
		t.Fatal("bad cron schedule accepted")
	}
	if err := p.DeleteCron(entry.ID); err != nil {
		t.Fatal(err)
	}
	list, _ = p.ListCron()
	if len(list) != 0 {
		t.Fatalf("cron after delete: %+v", list)
	}
}

func TestStatePersistenceSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	t.Setenv("LIRAPANEL_ADMIN_EMAIL", "admin@example.com")
	t.Setenv("LIRAPANEL_ADMIN_PASSWORD", "TestPass!234")
	t.Setenv("LIRAPANEL_DEMO", "")
	s, demo, err := openStore(path)
	if err != nil || demo {
		t.Fatalf("open: demo=%v err=%v", demo, err)
	}
	s.CreateWebsite(Website{OrganizationID: "org_main", ServerID: "srv_local",
		Domain: "persist.example.com", Status: "active"})
	if _, ok := s.UserByEmail("admin@example.com"); !ok {
		t.Fatal("admin not seeded from env")
	}
	// Simulate restart: release lock, reopen.
	s.lockFile.Close()
	s2, _, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.lockFile.Close()
	found := false
	for _, w := range s2.Websites() {
		if w.Domain == "persist.example.com" {
			found = true
		}
	}
	if !found {
		t.Fatal("website lost after restart")
	}
	u, ok := s2.UserByEmail("admin@example.com")
	if !ok || !verifyPassword("TestPass!234", u.PasswordHash, u.Salt) {
		t.Fatal("admin password hash not persisted")
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state file perms %v, want 0600", info.Mode().Perm())
	}
}

func TestRealMetrics(t *testing.T) {
	m := collectMetrics()
	if m.Hostname == "" || m.CPUCount == 0 {
		t.Fatalf("metrics empty: %+v", m)
	}
}
