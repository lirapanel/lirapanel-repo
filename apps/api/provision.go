// SPDX-License-Identifier: AGPL-3.0-only
package main

// Real single-server provisioning for the v0.2.0 VPS test release.
// Typed allowlist only: every operation is a named function with strict
// validation; external programs run via exec.Command arg arrays (never a
// shell string). All paths/binaries are env-configurable so tests run in
// temp dirs with stub binaries on PATH.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type ProvConfig struct {
	WebRoot        string
	NginxAvailable string
	NginxEnabled   string
	PHPSock        string
	PHPService     string
	PHPPoolDir     string
	PHPEtcRoot     string // v0.8.0 multi-PHP: /etc/php
	BackupDir      string
	CronFile       string
	NginxBin       string
	SystemctlBin   string
	CertbotBin     string
	MysqlBin       string
	MysqldumpBin   string
	UfwBin         string
	SkipDNSCheck   bool
	SkipServiceOps bool // tests: don't reload/restart services
	PublicIP       string
}

func envOr(key, def string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return def
}

func provConfigFromEnv() ProvConfig {
	return ProvConfig{
		WebRoot:        envOr("LIRA_WEB_ROOT", "/var/www"),
		NginxAvailable: envOr("LIRA_NGINX_SITES_AVAILABLE", defaultNginxAvailable()),
		NginxEnabled:   envOr("LIRA_NGINX_SITES_ENABLED", defaultNginxEnabled()),
		PHPSock:        envOr("LIRA_PHP_FPM_SOCK", "/run/php/php8.3-fpm.sock"),
		PHPService:     envOr("LIRA_PHP_FPM_SERVICE", "php8.3-fpm"),
		PHPPoolDir:     getenv("LIRA_PHP_POOL_DIR"),
		PHPEtcRoot:     envOr("LIRA_PHP_ETC_ROOT", "/etc/php"),
		BackupDir:      envOr("LIRA_BACKUP_DIR", "/var/lib/lirapanel/backups"),
		CronFile:       envOr("LIRA_CRON_FILE", "/etc/cron.d/lirapanel"),
		NginxBin:       envOr("LIRA_NGINX_BIN", "nginx"),
		SystemctlBin:   envOr("LIRA_SYSTEMCTL_BIN", "systemctl"),
		CertbotBin:     envOr("LIRA_CERTBOT_BIN", "certbot"),
		MysqlBin:       envOr("LIRA_MYSQL_BIN", "mysql"),
		MysqldumpBin:   envOr("LIRA_MYSQLDUMP_BIN", "mysqldump"),
		UfwBin:         envOr("LIRA_UFW_BIN", "ufw"),
		SkipDNSCheck:   getenv("LIRA_SKIP_DNS_CHECK") == "1",
		PublicIP:       getenv("LIRA_PUBLIC_IP"),
	}
}

type Provisioner struct{ cfg ProvConfig }

func NewProvisioner(cfg ProvConfig) *Provisioner { return &Provisioner{cfg: cfg} }

var (
	domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	identRe  = regexp.MustCompile(`^[a-z][a-z0-9_]{2,63}$`)
	emailRe  = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	cronRe   = regexp.MustCompile(`^(@(hourly|daily|weekly|monthly|reboot)|([\d\*\/,-]+\s+){4}[\d\*\/,-]+)$`)
)

func validDomain(d string) bool {
	return len(d) <= 253 && domainRe.MatchString(d) && !strings.Contains(d, "..")
}
func validIdent(s string) bool { return identRe.MatchString(s) }

func (p *Provisioner) run(ctx context.Context, stdin string, name string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s failed: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp-" + newID("w")
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	// The shipped systemd unit runs with UMask=0077, which would
	// silently turn a requested 0644 into 0600 (unreadable for the
	// nginx/BIND/PHP-FPM users that must read vhosts, zone files and
	// pools). Force the exact requested mode before the rename.
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// fileSnapshot captures a file (or symlink) before provisioning
// mutates it, so a failed apply can restore the exact prior state
// instead of deleting a live site's vhost/pool/zone file. Restore is
// best-effort: it runs on an already-failing path.
type fileSnapshot struct {
	path    string
	exists  bool
	link    string // symlink target, "" for a regular file
	content []byte
	perm    os.FileMode
}

func snapshotFile(path string) fileSnapshot {
	s := fileSnapshot{path: path, perm: 0o644}
	st, err := os.Lstat(path)
	if err != nil {
		return s
	}
	s.exists = true
	s.perm = st.Mode().Perm()
	if st.Mode()&os.ModeSymlink != 0 {
		s.link, _ = os.Readlink(path)
		return s
	}
	s.content, _ = os.ReadFile(path)
	return s
}

func (s fileSnapshot) restore() {
	if s.path == "" {
		return
	}
	if !s.exists {
		_ = os.Remove(s.path)
		return
	}
	_ = os.Remove(s.path)
	if s.link != "" {
		if err := os.Symlink(s.link, s.path); err == nil {
			return
		}
		// Fall through: write the target's content as a plain file.
		if data, err := os.ReadFile(s.link); err == nil {
			s.content = data
		}
	}
	_ = writeFileAtomic(s.path, s.content, s.perm)
}

func (p *Provisioner) siteDir(domain string) string { return filepath.Join(p.cfg.WebRoot, domain) }

// chownWeb gives the site tree to the web user (www-data) so PHP-FPM can
// write uploads/cache. Best-effort: skipped when not root or user missing
// (dev machines, tests).
func (p *Provisioner) chownWeb(path string) {
	if os.Geteuid() != 0 {
		return
	}
	u, err := user.Lookup(currentOSInfo().WebUser)
	if err != nil {
		return
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	_ = filepath.Walk(path, func(fp string, info os.FileInfo, err error) error {
		if err == nil {
			_ = os.Chown(fp, uid, gid)
		}
		return nil
	})
}
func (p *Provisioner) docRoot(domain string) string {
	return filepath.Join(p.cfg.WebRoot, domain, "public_html")
}
func (p *Provisioner) vhostName(domain string) string { return "lirapanel-" + domain + ".conf" }

// poolDirUsable reports whether per-site PHP pools can be managed in
// dir. On a real install (service ops enabled) a configured pool dir
// that does not exist means PHP-FPM is not installed for that version
// (or the env still holds placeholder paths, e.g. --without-php):
// creating the directory ourselves would fake a pool no FPM reads and
// the subsequent service restart would fail the whole website create.
// In that case callers fall back to the shared PHP socket. Tests set
// SkipServiceOps and create pool files in temp dirs, so there the
// directory may legitimately not exist yet.
func (p *Provisioner) poolDirUsable(dir string) bool {
	if dir == "" {
		return false
	}
	if p.cfg.SkipServiceOps {
		return true
	}
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

func (p *Provisioner) nginxVhost(domain string, suspended bool) string {
	return p.nginxVhostSock(domain, suspended, "")
}

// nginxVhostSock renders the vhost; sockOverride forces the PHP-FPM
// socket (shared-socket fallback when no per-site pool is usable).
func (p *Provisioner) nginxVhostSock(domain string, suspended bool, sockOverride string) string {
	doc := p.docRoot(domain)
	logs := filepath.Join(p.siteDir(domain), "logs")
	if suspended {
		return fmt.Sprintf(`# Managed by LiraPanel — do not edit manually. SUSPENDED.
server {
    listen 80;
    listen [::]:80;
    server_name %s www.%s;
    root %s;
    access_log %s/access.log;
    error_log %s/error.log;
    location / { return 503 "This website is suspended.\\n"; }
}
`, domain, domain, doc, logs, logs)
	}
	sock := p.cfg.PHPSock
	if p.poolDirUsable(p.cfg.PHPPoolDir) {
		sock = "/run/php/lirapanel-" + domain + ".sock"
	}
	if sockOverride != "" {
		sock = sockOverride
	}
	return fmt.Sprintf(`# Managed by LiraPanel — do not edit manually.
server {
    listen 80;
    listen [::]:80;
    server_name %s www.%s;
    root %s;
    index index.php index.html;
    access_log %s/access.log;
    error_log %s/error.log;
    client_max_body_size 100m;

    location / {
        try_files $uri $uri/ /index.php?$query_string;
    }
    location ~ \.php$ {
        try_files $fastcgi_script_name =404;
        fastcgi_split_path_info ^(.+?\.php)(/.*)$;
        fastcgi_param PATH_INFO $fastcgi_path_info;
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        fastcgi_pass unix:%s;
    }
    location ~ /\.ht { deny all; }
}
`, domain, domain, doc, logs, logs, sock)
}

func (p *Provisioner) phpPool(domain string) string {
	return fmt.Sprintf(`; Managed by LiraPanel — do not edit manually.
[lirapanel-%s]
user = %s
group = %s
listen = /run/php/lirapanel-%s.sock
listen.owner = %s
listen.group = %s
pm = ondemand
pm.max_children = 10
pm.process_idle_timeout = 10s
pm.max_requests = 500
php_admin_value[open_basedir] = %s:/tmp
php_admin_value[upload_tmp_dir] = %s/tmp
`, domain, currentOSInfo().WebUser, currentOSInfo().WebGroup, domain, currentOSInfo().WebUser, currentOSInfo().WebGroup, p.siteDir(domain), p.siteDir(domain))
}

func (p *Provisioner) reloadNginx(ctx context.Context) error {
	if _, err := p.run(ctx, "", p.cfg.NginxBin, "-t"); err != nil {
		return fmt.Errorf("nginx config test (nginx -t) failed: %w", err)
	}
	if p.cfg.SkipServiceOps {
		return nil
	}
	// reload-or-restart, not reload: on a fresh install nginx may not
	// be active yet (first start pending or failed), and plain
	// `systemctl reload-or-restart nginx` fails on an inactive unit — which used
	// to fail every website creation with a 502 even though the vhost
	// itself was valid. reload-or-restart reloads when running and
	// starts nginx when it is not.
	if _, err := p.run(ctx, "", p.cfg.SystemctlBin, "reload-or-restart", "nginx"); err != nil {
		return fmt.Errorf("nginx reload-or-restart failed (is nginx installed and able to bind ports 80/443?): %w", err)
	}
	return nil
}

// CreateWebsite provisions docroot + index + nginx vhost (+ php pool)
// on the default PHP version.
func (p *Provisioner) CreateWebsite(ctx context.Context, domain string) error {
	return p.CreateWebsiteWithPHP(ctx, domain, "")
}

// CreateWebsiteWithPHP is CreateWebsite for a selected PHP version:
// the per-site pool goes into that version's pool.d, that version's
// FPM service is reloaded, and the vhost points at that version's
// socket. (Before this, website creation ignored the selected
// version and always provisioned the default pool/service while the
// record claimed the selected version.)
// On any failure after the pool/vhost are written, all three (pool,
// vhost, enabled link) are rolled back so a retry starts clean; the
// docroot files are kept. When the version's PHP pool dir does not
// exist on a real install (PHP-FPM not installed / placeholder env),
// the site is created on the shared PHP socket instead of failing.
func (p *Provisioner) CreateWebsiteWithPHP(ctx context.Context, domain, phpVersion string) error {
	if !validDomain(domain) {
		return fmt.Errorf("invalid domain %q (use lowercase letters, numbers, hyphens and dots, e.g. example.com)", domain)
	}
	phpVersion = p.sanitizePHPVersion(phpVersion)
	doc := p.docRoot(domain)
	for _, d := range []string{doc, filepath.Join(p.siteDir(domain), "logs"), filepath.Join(p.siteDir(domain), "tmp")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("creating website directories under %s failed: %w", p.siteDir(domain), err)
		}
		// UMask=0077 in the shipped unit would make these 0700;
		// the web user must be able to traverse them.
		_ = os.Chmod(d, 0o755)
	}
	_ = os.Chmod(p.siteDir(domain), 0o755)
	index := filepath.Join(doc, "index.php")
	if _, err := os.Stat(index); os.IsNotExist(err) {
		if _, err := os.Stat(filepath.Join(doc, "index.html")); os.IsNotExist(err) {
			page := fmt.Sprintf("<?php\n// Created by LiraPanel. Replace this file with your website.\n?>\n<!doctype html><html><head><title>%s</title></head><body style=\"font-family:system-ui;text-align:center;padding:4rem\"><h1>%s is live 🎉</h1><p>Hosted with LiraPanel. Upload your files to public_html or edit index.php in the File Manager.</p><p>PHP <?php echo PHP_VERSION; ?></p></body></html>\n", domain, domain)
			if err := os.WriteFile(index, []byte(page), 0o644); err != nil {
				return fmt.Errorf("writing %s failed: %w", index, err)
			}
			_ = os.Chmod(index, 0o644)
		}
	}
	avail := filepath.Join(p.cfg.NginxAvailable, p.vhostName(domain))
	enabled := filepath.Join(p.cfg.NginxEnabled, p.vhostName(domain))
	poolPath := ""
	poolReloaded := false
	rollback := func() {
		_ = os.Remove(enabled)
		_ = os.Remove(avail)
		if poolPath != "" {
			_ = os.Remove(poolPath)
			if poolReloaded && !p.cfg.SkipServiceOps {
				// The pool was already loaded by FPM; reload so
				// the removed pool's socket does not linger.
				_, _ = p.run(ctx, "", p.cfg.SystemctlBin,
					"reload-or-restart", p.phpServiceFor(phpVersion))
			}
		}
	}
	if poolDir := p.phpPoolDirFor(phpVersion); p.poolDirUsable(poolDir) {
		poolPath = filepath.Join(poolDir, "lirapanel-"+domain+".conf")
		if err := writeFileAtomic(poolPath, []byte(p.phpPool(domain)), 0o644); err != nil {
			failed := poolPath
			poolPath = ""
			return fmt.Errorf("writing PHP-FPM pool %s failed, rolled back: %w", failed, err)
		}
		if !p.cfg.SkipServiceOps {
			// reload-or-restart: also starts PHP-FPM when it is not
			// running yet on a fresh install.
			svc := p.phpServiceFor(phpVersion)
			if _, err := p.run(ctx, "", p.cfg.SystemctlBin, "reload-or-restart", svc); err != nil {
				rollback()
				return fmt.Errorf("PHP-FPM (%s) failed to reload with the new pool, rolled back — check `systemctl status %s`: %w",
					svc, svc, err)
			}
			poolReloaded = true
		}
	}
	vhostContent := p.withFastcgiCacheInclude(domain,
		p.nginxVhostSock(domain, false, p.phpSockFor(domain, phpVersion)))
	if err := writeFileAtomic(avail, []byte(vhostContent), 0o644); err != nil {
		rollback()
		return fmt.Errorf("writing nginx vhost %s failed, rolled back: %w", avail, err)
	}
	if err := os.MkdirAll(p.cfg.NginxEnabled, 0o755); err != nil {
		rollback()
		return fmt.Errorf("creating nginx enabled dir %s failed, rolled back: %w", p.cfg.NginxEnabled, err)
	}
	if err := enableVhost127(avail, enabled); err != nil {
		// Filesystems without symlink support in tests: copy instead.
		if err2 := writeFileAtomic(enabled, []byte(vhostContent), 0o644); err2 != nil {
			rollback()
			return fmt.Errorf("enabling nginx vhost %s failed, rolled back: %w", enabled, err2)
		}
	}
	if err := p.reloadNginx(ctx); err != nil {
		rollback()
		return fmt.Errorf("website provisioning failed and was rolled back (fix the cause, then retry): %w", err)
	}
	p.chownWeb(p.siteDir(domain))
	return nil
}

func (p *Provisioner) SetWebsiteSuspended(ctx context.Context, domain string, suspended bool) error {
	if !validDomain(domain) {
		return fmt.Errorf("invalid domain")
	}
	avail := filepath.Join(p.cfg.NginxAvailable, p.vhostName(domain))
	enabled := filepath.Join(p.cfg.NginxEnabled, p.vhostName(domain))
	backup := avail + ".presuspend"
	// Snapshot so a failed nginx reload restores the live vhost
	// instead of leaving the suspended/active file on disk while
	// nginx keeps serving the old config (state divergence).
	availSnap := snapshotFile(avail)
	enabledSnap := snapshotFile(enabled)
	backupSnap := snapshotFile(backup)
	rollback := func(err error) error {
		availSnap.restore()
		enabledSnap.restore()
		backupSnap.restore()
		return err
	}
	if suspended {
		// Preserve certbot's SSL edits so activate can restore them.
		if cur, err := os.ReadFile(avail); err == nil && strings.Contains(string(cur), "443") {
			_ = writeFileAtomic(backup, cur, 0o644)
		}
		if err := writeFileAtomic(avail, []byte(p.withFastcgiCacheInclude(domain, p.nginxVhost(domain, true))), 0o644); err != nil {
			return rollback(err)
		}
	} else if saved, err := os.ReadFile(backup); err == nil {
		if err := writeFileAtomic(avail, []byte(p.withFastcgiCacheInclude(domain, string(saved))), 0o644); err != nil {
			return rollback(err)
		}
		_ = os.Remove(backup)
	} else if err := writeFileAtomic(avail, []byte(p.withFastcgiCacheInclude(domain, p.nginxVhost(domain, false))), 0o644); err != nil {
		return rollback(err)
	}
	if _, err := os.Lstat(enabled); os.IsNotExist(err) {
		_ = enableVhost127(avail, enabled)
	}
	if err := p.reloadNginx(ctx); err != nil {
		return rollback(fmt.Errorf("website suspend/activate failed and was rolled back: %w", err))
	}
	return nil
}

func (p *Provisioner) DeleteWebsite(ctx context.Context, domain string, deleteFiles bool) error {
	if !validDomain(domain) {
		return fmt.Errorf("invalid domain")
	}
	_ = os.Remove(filepath.Join(p.cfg.NginxEnabled, p.vhostName(domain)))
	_ = os.Remove(filepath.Join(p.cfg.NginxAvailable, p.vhostName(domain)))
	// Remove the site pool from EVERY PHP version's pool.d, not only
	// the default: a site created/switched to PHP 8.2 keeps its pool
	// there, and deleting only the default dir left an orphan pool
	// (and socket) behind. Reload each FPM that actually had a pool.
	removedSvc := map[string]bool{}
	for _, dir := range p.poolDirs() {
		pool := filepath.Join(dir, "lirapanel-"+domain+".conf")
		if _, err := os.Stat(pool); err != nil {
			continue
		}
		_ = os.Remove(pool)
		svc := p.cfg.PHPService
		if dir != p.cfg.PHPPoolDir {
			// .../<etc>/<version>/fpm/pool.d
			svc = p.phpServiceFor(filepath.Base(filepath.Dir(filepath.Dir(dir))))
		}
		removedSvc[svc] = true
	}
	if !p.cfg.SkipServiceOps {
		for svc := range removedSvc {
			_, _ = p.run(ctx, "", p.cfg.SystemctlBin, "reload-or-restart", svc)
		}
	}
	if err := p.reloadNginx(ctx); err != nil {
		return err
	}
	if deleteFiles {
		dir := p.siteDir(domain)
		if !strings.HasPrefix(dir, filepath.Clean(p.cfg.WebRoot)+string(os.PathSeparator)) {
			return fmt.Errorf("refusing to delete outside web root")
		}
		return os.RemoveAll(dir)
	}
	return nil
}

func sqlQuote(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `'`, `\'`) + "'"
}

func randomPassword() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b) + "A1!"
}

// CreateDatabase creates MariaDB database + user. Identifiers are strictly
// validated before they ever reach SQL; password is quoted.
func (p *Provisioner) CreateDatabase(ctx context.Context, name, user, password string) (string, error) {
	if !validIdent(name) {
		return "", fmt.Errorf("database name must be lowercase letters/numbers/underscore, start with a letter, 3-64 chars")
	}
	if !validIdent(user) {
		return "", fmt.Errorf("database username must be lowercase letters/numbers/underscore, start with a letter, 3-64 chars")
	}
	if password == "" {
		password = randomPassword()
	}
	if len(password) < 8 {
		return "", fmt.Errorf("database password must be at least 8 characters")
	}
	sql := fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;\nCREATE USER IF NOT EXISTS %s@'localhost' IDENTIFIED BY %s;\nALTER USER %s@'localhost' IDENTIFIED BY %s;\nGRANT ALL PRIVILEGES ON `%s`.* TO %s@'localhost';\nFLUSH PRIVILEGES;\n",
		name, sqlQuote(user), sqlQuote(password), sqlQuote(user), sqlQuote(password), name, sqlQuote(user))
	if _, err := p.run(ctx, sql, p.cfg.MysqlBin, "-uroot"); err != nil {
		return "", fmt.Errorf("MariaDB create failed (is mariadb running?): %w", err)
	}
	return password, nil
}

func (p *Provisioner) DeleteDatabase(ctx context.Context, name, user string) error {
	if !validIdent(name) {
		return fmt.Errorf("invalid database name")
	}
	sql := fmt.Sprintf("DROP DATABASE IF EXISTS `%s`;\n", name)
	if validIdent(user) {
		sql += fmt.Sprintf("DROP USER IF EXISTS %s@'localhost';\n", sqlQuote(user))
	}
	_, err := p.run(ctx, sql, p.cfg.MysqlBin, "-uroot")
	return err
}

// checkDNS verifies the domain resolves (to this server when PublicIP set).
func (p *Provisioner) checkDNS(domain string) error {
	return p.checkDNSCtx(context.Background(), domain)
}
func (p *Provisioner) checkDNSCtx(ctx context.Context, domain string) error {
	if p.cfg.SkipDNSCheck {
		return nil
	}
	ips, err := net.DefaultResolver.LookupHost(ctx, domain)
	if err != nil || len(ips) == 0 {
		return fmt.Errorf("DNS for %s does not resolve yet. Add an A record pointing to this server's IP, wait for propagation, then try again", domain)
	}
	if p.cfg.PublicIP != "" {
		for _, ip := range ips {
			if ip == p.cfg.PublicIP {
				return nil
			}
		}
		return fmt.Errorf("DNS for %s points to %s, not this server (%s). Fix the A record, wait for propagation, then try again", domain, strings.Join(ips, ", "), p.cfg.PublicIP)
	}
	return nil
}

// IssueSSL runs certbot --nginx. Pre-checks DNS so the error is clear.
func (p *Provisioner) IssueSSL(ctx context.Context, domain, email string) (string, error) {
	if !validDomain(domain) {
		return "", fmt.Errorf("invalid domain")
	}
	if !emailRe.MatchString(email) {
		return "", fmt.Errorf("a valid email is required for Let's Encrypt")
	}
	if err := p.checkDNSCtx(ctx, domain); err != nil {
		return "", err
	}
	runCertbot := func(args []string) (string, error) {
		return p.run(ctx, "", p.cfg.CertbotBin, args...)
	}
	args := append([]string{"--nginx", "-d", domain, "-d", "www." + domain,
		"--non-interactive", "--agree-tos", "-m", email, "--redirect", "--cert-name", domain}, certbotHookArgs()...)
	out, err := runCertbotWithHookRetry(runCertbot, args)
	if err != nil {
		// www may not resolve; retry apex only.
		args2 := append([]string{"--nginx", "-d", domain,
			"--non-interactive", "--agree-tos", "-m", email, "--redirect", "--cert-name", domain}, certbotHookArgs()...)
		out2, err2 := runCertbotWithHookRetry(runCertbot, args2)
		if err2 != nil {
			return out + out2, fmt.Errorf("certbot failed: %w", err2)
		}
		out = out2
	}
	// Certbot rewrites the vhost; make sure a FastCGI cache include
	// (snippet+zone on disk) survives that rewrite.
	if err := p.reapplyFastcgiCacheInclude(domain); err != nil {
		return out, fmt.Errorf("SSL issued, but re-applying the FastCGI cache include failed: %w", err)
	}
	if p.fastcgiCacheEnabled(domain) {
		if err := p.reloadNginx(ctx); err != nil {
			return out, fmt.Errorf("SSL issued, but nginx reload after re-applying the FastCGI cache include failed: %w", err)
		}
	}
	return out, nil
}

// --- Backups (tar.gz of site dir + optional DB dump) ---

func (p *Provisioner) CreateBackup(ctx context.Context, domain, dbName string) (path string, size int64, err error) {
	if !validDomain(domain) {
		return "", 0, fmt.Errorf("invalid domain")
	}
	if err := os.MkdirAll(p.cfg.BackupDir, 0o750); err != nil {
		return "", 0, err
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	path = filepath.Join(p.cfg.BackupDir, domain+"-"+stamp+".tar.gz")
	f, err := os.Create(path)
	if err != nil {
		return "", 0, err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	site := p.siteDir(domain)
	walkErr := filepath.Walk(site, func(fp string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(p.cfg.WebRoot, fp)
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			fh, err := os.Open(fp)
			if err != nil {
				return nil
			}
			_, err = io.Copy(tw, fh)
			fh.Close()
			return err
		}
		return nil
	})
	if walkErr != nil {
		tw.Close()
		gz.Close()
		f.Close()
		return "", 0, walkErr
	}
	if dbName != "" {
		if !validIdent(dbName) {
			tw.Close()
			gz.Close()
			f.Close()
			return "", 0, fmt.Errorf("invalid database name")
		}
		dump, err := p.run(ctx, "", p.cfg.MysqldumpBin, "-uroot", "--single-transaction", dbName)
		if err != nil {
			tw.Close()
			gz.Close()
			f.Close()
			return "", 0, fmt.Errorf("database dump failed: %w", err)
		}
		hdr := &tar.Header{Name: "database-" + dbName + ".sql", Mode: 0o600, Size: int64(len(dump)), ModTime: time.Now()}
		if err := tw.WriteHeader(hdr); err != nil {
			return "", 0, err
		}
		if _, err := tw.Write([]byte(dump)); err != nil {
			return "", 0, err
		}
	}
	if err := tw.Close(); err != nil {
		return "", 0, err
	}
	if err := gz.Close(); err != nil {
		return "", 0, err
	}
	if err := f.Close(); err != nil {
		return "", 0, err
	}
	st, _ := os.Stat(path)
	return path, st.Size(), nil
}

func (p *Provisioner) RestoreBackup(ctx context.Context, backupPath, domain string) error {
	if !validDomain(domain) {
		return fmt.Errorf("invalid domain")
	}
	clean := filepath.Clean(backupPath)
	if !strings.HasPrefix(clean, filepath.Clean(p.cfg.BackupDir)+string(os.PathSeparator)) {
		return fmt.Errorf("backup path outside backup directory")
	}
	f, err := os.Open(clean)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	webRoot := filepath.Clean(p.cfg.WebRoot)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(hdr.Name)
		if strings.HasPrefix(name, "..") || filepath.IsAbs(name) {
			return fmt.Errorf("unsafe path in backup: %s", hdr.Name)
		}
		if strings.HasPrefix(name, "database-") && strings.HasSuffix(name, ".sql") {
			db := strings.TrimSuffix(strings.TrimPrefix(name, "database-"), ".sql")
			if validIdent(db) {
				data, _ := io.ReadAll(tr)
				if _, err := p.run(ctx, string(data), p.cfg.MysqlBin, "-uroot", db); err != nil {
					return fmt.Errorf("database restore failed: %w", err)
				}
			}
			continue
		}
		target := filepath.Join(webRoot, name)
		// rc2: a restore may only write inside THIS site's directory
		// (tar entries are <domain>/...), never another tenant's
		// site, and never through a pre-existing symlink.
		siteDir := filepath.Join(webRoot, domain)
		if target != siteDir && !strings.HasPrefix(target, siteDir+string(os.PathSeparator)) {
			return fmt.Errorf("unsafe restore target outside %s: %s", domain, name)
		}
		if err := checkNoSymlinkEscape(siteDir, target); err != nil {
			return fmt.Errorf("unsafe restore target: %s (%v)", name, err)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			_ = os.MkdirAll(target, 0o755)
		case tar.TypeReg:
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(hdr.Mode)&0o755) // never setuid/setgid/world-writable from a tar header
			if err != nil {
				return err
			}
			_, err = io.Copy(out, tr)
			out.Close()
			if err != nil {
				return err
			}
		}
	}
	p.chownWeb(p.siteDir(domain))
	return nil
}

// --- Services / firewall / cron ---

func (p *Provisioner) allowedService(name string) (string, bool) {
	m := map[string]string{
		"nginx": "nginx", "mariadb": "mariadb", "fail2ban": "fail2ban",
		"postfix": "postfix", "dovecot": "dovecot", "opendkim": "opendkim",
		"bind9": currentOSInfo().BindUnit, "named": currentOSInfo().BindUnit,
		"redis": currentOSInfo().RedisUnit, "redis-server": currentOSInfo().RedisUnit,
		"clamav": currentOSInfo().ClamAVUnit, "clamav-daemon": currentOSInfo().ClamAVUnit,
		"apache": currentOSInfo().ApacheUnit, "apache2": currentOSInfo().ApacheUnit, "httpd": currentOSInfo().ApacheUnit,
		"vsftpd": "vsftpd", "docker": "docker",
		"lirapanel-api": "lirapanel-api", "lirapanel-agent": "lirapanel-agent",
		"velopanel-api": "lirapanel-api", "velopanel-agent": "lirapanel-agent", // rc1 names, mapped after rename
		"php-fpm": p.cfg.PHPService,
	}
	v, ok := m[name]
	return v, ok
}

func (p *Provisioner) ServiceStatuses(ctx context.Context) []map[string]any {
	names := []struct{ id, label string }{
		{"nginx", "Nginx"}, {"php-fpm", "PHP-FPM (" + p.cfg.PHPService + ")"},
		{"mariadb", "MariaDB"}, {"fail2ban", "Fail2ban"},
		{"postfix", "Postfix (mail)"}, {"dovecot", "Dovecot (IMAP/POP3)"},
		{"opendkim", "OpenDKIM"}, {"bind9", "BIND (DNS)"}, {"vsftpd", "vsftpd (FTP)"},
		{"docker", "Docker"}, {"lirapanel-api", "LiraPanel API"}, {"lirapanel-agent", "LiraPanel Agent"},
	}
	// rc2: per-runtime process stats from /proc (memory/processes
	// always, cpu_percent from the second sample on).
	runtimeByService := map[string]string{
		"nginx": "nginx", "php-fpm": "php", "mariadb": "mysql",
		"fail2ban": "fail2ban", "postfix": "postfix", "dovecot": "dovecot",
		"bind9": "dns", "vsftpd": "ftp", "docker": "docker",
	}
	statsByID := map[string]RuntimeStat{}
	if runtimes, _ := runtimeProcessStats(nil, 0); runtimes != nil {
		for _, rs := range runtimes {
			statsByID[rs.ID] = rs
		}
	}
	out := []map[string]any{}
	for _, n := range names {
		unit, _ := p.allowedService(n.id)
		status := "unknown"
		if o, err := p.run(ctx, "", p.cfg.SystemctlBin, "is-active", unit); err == nil {
			status = strings.TrimSpace(o)
		} else if strings.TrimSpace(o) != "" {
			status = strings.TrimSpace(o)
		}
		row := map[string]any{"name": n.id, "label": n.label, "status": status}
		if rs, ok := statsByID[runtimeByService[n.id]]; ok {
			row["processes"] = rs.Processes
			row["memory_mb"] = rs.MemoryMB
			if rs.CPUPercent != nil {
				row["cpu_percent"] = *rs.CPUPercent
			}
		}
		out = append(out, row)
	}
	return out
}

func (p *Provisioner) RestartService(ctx context.Context, name string) error {
	unit, ok := p.allowedService(name)
	if !ok {
		return fmt.Errorf("service %q is not in the allowlist", name)
	}
	if name == "nginx" {
		if _, err := p.run(ctx, "", p.cfg.NginxBin, "-t"); err != nil {
			return err
		}
	}
	_, err := p.run(ctx, "", p.cfg.SystemctlBin, "restart", unit)
	return err
}

func (p *Provisioner) FirewallStatus(ctx context.Context) (string, string) {
	if currentOSInfo().Firewall == "firewalld" && getenv("LIRA_UFW_BIN") == "" {
		out, err := p.run(ctx, "", currentOSInfo().firewallBin(), "--state")
		if err != nil {
			return "unknown", strings.TrimSpace(out + " " + err.Error())
		}
		if strings.Contains(out, "running") {
			ports, _ := p.run(ctx, "", currentOSInfo().firewallBin(), "--list-ports")
			return "active", "Status: active (firewalld)\n" + ports
		}
		return "inactive", out
	}
	out, err := p.run(ctx, "", p.cfg.UfwBin, "status", "verbose")
	if err != nil {
		return "unknown", strings.TrimSpace(out + " " + err.Error())
	}
	status := "inactive"
	if strings.Contains(out, "Status: active") {
		status = "active"
	}
	return status, out
}

type CronEntry struct {
	ID       string `json:"id"`
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
}

func (p *Provisioner) ListCron() ([]CronEntry, error) {
	data, err := os.ReadFile(p.cfg.CronFile)
	if os.IsNotExist(err) {
		return []CronEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	entries := []CronEntry{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.Contains(line, "=") && !strings.Contains(line, " ") {
			continue
		}
		// Format: schedule <web-user> command
		fields := strings.Fields(line)
		var sched, cmd string
		if strings.HasPrefix(fields[0], "@") && len(fields) >= 3 {
			sched, cmd = fields[0], strings.Join(fields[2:], " ")
		} else if len(fields) >= 7 {
			sched, cmd = strings.Join(fields[:5], " "), strings.Join(fields[6:], " ")
		} else {
			continue
		}
		entries = append(entries, CronEntry{ID: strconv.Itoa(i), Schedule: sched, Command: cmd})
	}
	return entries, nil
}

func (p *Provisioner) writeCron(entries []CronEntry) error {
	var b strings.Builder
	b.WriteString("# Managed by LiraPanel — do not edit manually.\nSHELL=/bin/bash\nPATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n")
	for _, e := range entries {
		b.WriteString(fmt.Sprintf("%s %s %s\n", e.Schedule, currentOSInfo().WebUser, e.Command))
	}
	return writeFileAtomic(p.cfg.CronFile, []byte(b.String()), 0o644)
}

func (p *Provisioner) AddCron(schedule, command string) (CronEntry, error) {
	schedule = strings.TrimSpace(schedule)
	command = strings.TrimSpace(command)
	if !cronRe.MatchString(schedule) {
		return CronEntry{}, fmt.Errorf("invalid cron schedule (example: 0 3 * * *)")
	}
	if command == "" || strings.ContainsAny(command, "\n\r") || len(command) > 500 {
		return CronEntry{}, fmt.Errorf("invalid cron command")
	}
	entries, err := p.ListCron()
	if err != nil {
		return CronEntry{}, err
	}
	e := CronEntry{Schedule: schedule, Command: command}
	entries = append(entries, e)
	if err := p.writeCron(entries); err != nil {
		return CronEntry{}, err
	}
	// Re-list to get stable line id.
	all, _ := p.ListCron()
	return all[len(all)-1], nil
}

func (p *Provisioner) DeleteCron(id string) error {
	entries, err := p.ListCron()
	if err != nil {
		return err
	}
	kept := []CronEntry{}
	found := false
	for _, e := range entries {
		if e.ID == id {
			found = true
			continue
		}
		kept = append(kept, e)
	}
	if !found {
		return fmt.Errorf("cron entry not found")
	}
	return p.writeCron(kept)
}

// --- Sandboxed file manager ---

func (p *Provisioner) resolveInDocRoot(domain, rel string) (string, error) {
	if !validDomain(domain) {
		return "", fmt.Errorf("invalid domain")
	}
	// Reject ".." as a path segment only: a legit file named
	// "archive..2026.txt" or "my..notes" must stay usable.
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path outside website root")
		}
	}
	root := filepath.Clean(p.docRoot(domain))
	rel = strings.TrimPrefix(filepath.Clean("/"+rel), "/")
	target := filepath.Join(root, rel)
	if target != root && !strings.HasPrefix(target, root+string(os.PathSeparator)) {
		return "", fmt.Errorf("path outside website root")
	}
	// Symlink escape check (rc2): resolve the nearest EXISTING
	// ancestor, not just the target. A not-yet-created file under a
	// symlinked directory would otherwise be written through the
	// symlink to outside the docroot (EvalSymlinks on the missing
	// target errors and the old check silently passed).
	if err := checkNoSymlinkEscape(root, target); err != nil {
		return "", err
	}
	return target, nil
}

// checkNoSymlinkEscape verifies that target, after resolving symlinks
// in its nearest existing ancestor, stays inside root (also resolved).
// Used by the file manager and backup restore.
func checkNoSymlinkEscape(root, target string) error {
	rootResolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		rootResolved = filepath.Clean(root)
	}
	ancestor := filepath.Clean(target)
	for {
		if _, err := os.Lstat(ancestor); err == nil {
			break
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			break
		}
		ancestor = parent
	}
	resolvedAncestor, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return nil // ancestor vanished; lexical check already passed
	}
	suffix, err := filepath.Rel(ancestor, filepath.Clean(target))
	if err != nil {
		return fmt.Errorf("path outside website root (symlink)")
	}
	resolved := filepath.Join(resolvedAncestor, suffix)
	if resolved != rootResolved && !strings.HasPrefix(resolved, rootResolved+string(os.PathSeparator)) {
		return fmt.Errorf("path outside website root (symlink)")
	}
	return nil
}

type FileEntry struct {
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	IsDir      bool      `json:"is_dir"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
	// rc3 additive fields (existing fields above unchanged):
	Modified    time.Time `json:"modified"`
	Mode        string    `json:"mode"`        // octal permission bits, e.g. "0644"
	Permissions string    `json:"permissions"` // rwx form, e.g. "rw-r--r--"
	IsSymlink   bool      `json:"is_symlink"`
}

func (p *Provisioner) ListFiles(domain, rel string) (string, []FileEntry, error) {
	dir, err := p.resolveInDocRoot(domain, rel)
	if err != nil {
		return "", nil, err
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, err
	}
	baseRel := cleanRel(rel)
	entries := []FileEntry{}
	for _, it := range items {
		info, _ := it.Info()
		e := FileEntry{Name: it.Name(), IsDir: it.IsDir(),
			Path:      joinRel(baseRel, it.Name()),
			IsSymlink: it.Type()&os.ModeSymlink != 0}
		if info != nil {
			e.Size, e.ModifiedAt = info.Size(), info.ModTime()
			e.Modified = info.ModTime()
			e.Mode = modeString(info.Mode())
			e.Permissions = permissionsString(info.Mode().Perm())
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return entries[i].Name < entries[j].Name
	})
	return baseRel, entries, nil
}
