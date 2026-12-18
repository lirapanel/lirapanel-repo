// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.3.0 provisioning: subdomains/addon/alias/redirect vhosts, per-site PHP
// settings, logs/usage, WordPress one-click, panel hostname/SSL helper.
// Same rules as provision.go: typed functions, arg-array exec, validation.

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type PHPSettings struct {
	MemoryMB    int
	UploadMB    int // upload_max_filesize
	PostMB      int // post_max_size (rc27; 0 = follow UploadMB)
	MaxExecSec  int // max_execution_time
	MaxInputSec int // max_input_time (rc27; 0 = follow MaxExecSec)
}

func (s PHPSettings) normalized() PHPSettings {
	if s.MemoryMB <= 0 {
		s.MemoryMB = 256
	}
	if s.UploadMB <= 0 {
		s.UploadMB = 64
	}
	if s.MaxExecSec <= 0 {
		s.MaxExecSec = 120
	}
	if s.PostMB <= 0 {
		s.PostMB = s.UploadMB
	}
	if s.PostMB < s.UploadMB {
		s.PostMB = s.UploadMB
	}
	if s.MaxInputSec <= 0 {
		s.MaxInputSec = s.MaxExecSec
	}
	return s
}
func validPHPSettings(s PHPSettings) error {
	if s.MemoryMB < 32 || s.MemoryMB > 8192 {
		return fmt.Errorf("php memory_limit must be 32-8192 MB")
	}
	if s.UploadMB < 1 || s.UploadMB > 2048 {
		return fmt.Errorf("php upload_max_filesize must be 1-2048 MB")
	}
	if s.PostMB < 1 || s.PostMB > 2048 {
		return fmt.Errorf("php post_max_size must be 1-2048 MB")
	}
	if s.MaxExecSec < 30 || s.MaxExecSec > 3600 {
		return fmt.Errorf("php max_execution_time must be 30-3600 seconds")
	}
	if s.MaxInputSec < 30 || s.MaxInputSec > 3600 {
		return fmt.Errorf("php max_input_time must be 30-3600 seconds")
	}
	return nil
}

type SiteOpts struct {
	Aliases      []string
	IncludeWWW   bool
	RedirectTo   string
	RedirectCode int
	Suspended    bool
	PHP          PHPSettings
	PHPVersion   string // v0.8.0 per-website PHP-FPM version e.g. 8.2
}

func (p *Provisioner) serverNames(domain string, o SiteOpts) string {
	names := []string{domain}
	if o.IncludeWWW && !strings.HasPrefix(domain, "www.") {
		names = append(names, "www."+domain)
	}
	for _, a := range o.Aliases {
		if validDomain(a) && a != domain {
			names = append(names, a)
		}
	}
	return strings.Join(names, " ")
}

func (p *Provisioner) nginxVhostOpts(domain string, o SiteOpts) string {
	doc := p.docRoot(domain)
	logs := filepath.Join(p.siteDir(domain), "logs")
	names := p.serverNames(domain, o)
	if o.RedirectTo != "" {
		code := o.RedirectCode
		if code != 301 && code != 302 {
			code = 301
		}
		target := strings.TrimSuffix(o.RedirectTo, "/") + "$request_uri"
		return fmt.Sprintf("# Managed by LiraPanel — redirect.\nserver {\n    listen 80;\n    listen [::]:80;\n    server_name %s;\n    access_log %s/access.log;\n    error_log %s/error.log;\n    location / { return %d %s; }\n}\n",
			names, logs, logs, code, target)
	}
	if o.Suspended {
		return fmt.Sprintf("# Managed by LiraPanel — SUSPENDED.\nserver {\n    listen 80;\n    listen [::]:80;\n    server_name %s;\n    root %s;\n    access_log %s/access.log;\n    error_log %s/error.log;\n    location / { return 503 \"This website is suspended.\\n\"; }\n}\n",
			names, doc, logs, logs)
	}
	sock := p.phpSockFor(domain, o.PHPVersion)
	phpLim := o.PHP.normalized()
	upload := phpLim.PostMB
	if phpLim.UploadMB > upload {
		upload = phpLim.UploadMB
	}
	return fmt.Sprintf(`# Managed by LiraPanel — do not edit manually.
server {
    listen 80;
    listen [::]:80;
    server_name %s;
    root %s;
    index index.php index.html;
    access_log %s/access.log;
    error_log %s/error.log;
    client_max_body_size %dm;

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
`, names, doc, logs, logs, upload, sock)
}

func (p *Provisioner) phpPoolOpts(domain string, s PHPSettings) string {
	s = s.normalized()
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
php_admin_value[memory_limit] = %dM
php_admin_value[upload_max_filesize] = %dM
php_admin_value[post_max_size] = %dM
php_admin_value[max_execution_time] = %d
php_admin_value[max_input_time] = %d
`, domain, currentOSInfo().WebUser, currentOSInfo().WebGroup, domain, currentOSInfo().WebUser, currentOSInfo().WebGroup, p.siteDir(domain), p.siteDir(domain), s.MemoryMB, s.UploadMB, s.PostMB, s.MaxExecSec, s.MaxInputSec)
}

// ApplySite (re)writes docroot/vhost/pool for a site with options; used by
// create, subdomain, addon, alias, redirect, PHP-settings and suspend flows.
func (p *Provisioner) ApplySite(ctx context.Context, domain string, o SiteOpts) error {
	if !validDomain(domain) {
		return fmt.Errorf("invalid domain %q", domain)
	}
	for _, a := range o.Aliases {
		if !validDomain(a) {
			return fmt.Errorf("invalid alias domain %q", a)
		}
	}
	doc := p.docRoot(domain)
	for _, d := range []string{doc, filepath.Join(p.siteDir(domain), "logs"), filepath.Join(p.siteDir(domain), "tmp")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if o.RedirectTo == "" {
		index := filepath.Join(doc, "index.php")
		if _, err := os.Stat(index); os.IsNotExist(err) {
			if _, err := os.Stat(filepath.Join(doc, "index.html")); os.IsNotExist(err) {
				page := fmt.Sprintf("<?php // Created by LiraPanel ?>\n<!doctype html><html><head><title>%s</title></head><body style=\"font-family:system-ui;text-align:center;padding:4rem\"><h1>%s is live 🎉</h1><p>Hosted with LiraPanel. Upload files to public_html or install WordPress from the panel.</p><p>PHP <?php echo PHP_VERSION; ?></p></body></html>\n", domain, domain)
				if err := os.WriteFile(index, []byte(page), 0o644); err != nil {
					return err
				}
			}
		}
	}
	avail := filepath.Join(p.cfg.NginxAvailable, p.vhostName(domain))
	enabled := filepath.Join(p.cfg.NginxEnabled, p.vhostName(domain))
	// Snapshot the exact prior state before mutating anything.
	// ApplySite also runs on EXISTING sites (PHP switch, suspend,
	// alias, settings): rolling back by deleting vhost+pool (the old
	// behaviour) destroyed a live site when e.g. nginx -t failed for
	// an unrelated reason. Restore, don't delete. For a brand-new
	// site the snapshots simply don't exist and restore removes.
	snaps := []fileSnapshot{
		snapshotFile(avail), snapshotFile(enabled), snapshotFile(avail + ".pre-apply"),
	}
	for _, dir := range p.poolDirs() {
		snaps = append(snaps, snapshotFile(filepath.Join(dir, "lirapanel-"+domain+".conf")))
	}
	poolReloaded := false
	rollback := func() {
		for _, s := range snaps {
			s.restore()
		}
		if poolReloaded && !p.cfg.SkipServiceOps {
			_, _ = p.run(ctx, "", p.cfg.SystemctlBin,
				"reload-or-restart", p.phpServiceFor(o.PHPVersion))
		}
	}
	if o.RedirectTo == "" {
		// v0.8.0: pool lives in the selected PHP version's pool.d; stale
		// pools in other versions are removed so a switch really switches.
		// A pool dir that does not exist on a real install (PHP version
		// not installed) falls back to the shared socket instead of
		// failing the whole create — see poolDirUsable.
		if poolDir := p.phpPoolDirFor(o.PHPVersion); p.poolDirUsable(poolDir) {
			poolPath := filepath.Join(poolDir, "lirapanel-"+domain+".conf")
			if err := writeFileAtomic(poolPath, []byte(p.phpPoolOpts(domain, o.PHP)), 0o644); err != nil {
				rollback()
				return fmt.Errorf("writing PHP-FPM pool %s failed, rolled back: %w", poolPath, err)
			}
			p.removeStalePools(domain, poolDir)
			if !p.cfg.SkipServiceOps {
				// reload-or-restart also starts PHP-FPM when it is
				// not running yet on a fresh install.
				if _, err := p.run(ctx, "", p.cfg.SystemctlBin, "reload-or-restart", p.phpServiceFor(o.PHPVersion)); err != nil {
					rollback()
					return fmt.Errorf("PHP-FPM (%s) failed to reload with the new pool, rolled back — check `systemctl status %s`: %w",
						p.phpServiceFor(o.PHPVersion), p.phpServiceFor(o.PHPVersion), err)
				}
				poolReloaded = true
			}
		}
	}
	// Preserve certbot SSL block: if current vhost has 443 and new one is
	// plain, keep a backup so SSL can be re-issued/restored; warn via file.
	if cur, err := os.ReadFile(avail); err == nil && strings.Contains(string(cur), "443") && !o.Suspended {
		_ = writeFileAtomic(avail+".pre-apply", cur, 0o644)
	}
	vhostContent := p.withFastcgiCacheInclude(domain, p.nginxVhostOpts(domain, o))
	if err := writeFileAtomic(avail, []byte(vhostContent), 0o644); err != nil {
		rollback()
		return fmt.Errorf("writing nginx vhost %s failed, rolled back: %w", avail, err)
	}
	if err := os.MkdirAll(p.cfg.NginxEnabled, 0o755); err != nil {
		rollback()
		return fmt.Errorf("creating nginx enabled dir %s failed, rolled back: %w", p.cfg.NginxEnabled, err)
	}
	if err := enableVhost127(avail, enabled); err != nil {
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

// SetPHPInfo toggles a phpinfo page. Off by default; page name is fixed and
// the UI warns to turn it off after checking.
func (p *Provisioner) SetPHPInfo(domain string, on bool) error {
	path := filepath.Join(p.docRoot(domain), "lira-phpinfo.php")
	if !on {
		err := os.Remove(path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(p.docRoot(domain), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte("<?php // LiraPanel phpinfo — disable in panel after checking.\nphpinfo();\n"), 0o644)
}

// --- Logs & usage ---

func (p *Provisioner) TailLog(domain, kind string, lines int) (string, error) {
	if kind != "access" && kind != "error" {
		return "", fmt.Errorf("log type must be access or error")
	}
	if lines < 1 || lines > 1000 {
		lines = 200
	}
	path := filepath.Join(p.siteDir(domain), "logs", kind+".log")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "(no log file yet — visit the website first)", nil
	}
	if err != nil {
		return "", err
	}
	// Cap read to last 512KB.
	if len(data) > 512*1024 {
		data = data[len(data)-512*1024:]
	}
	ls := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(ls) > lines {
		ls = ls[len(ls)-lines:]
	}
	return strings.Join(ls, "\n"), nil
}

func (p *Provisioner) DiskUsageMB(domain string) int64 {
	var total int64
	_ = filepath.Walk(p.siteDir(domain), func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total / (1024 * 1024)
}

var accessBytesRe = regexp.MustCompile(`"\s(\d{3})\s(\d+|-)\s`)

// BandwidthMB approximates transfer from nginx combined access log bytes.
func (p *Provisioner) BandwidthMB(domain string) (mb float64, requests int) {
	data, err := os.ReadFile(filepath.Join(p.siteDir(domain), "logs", "access.log"))
	if err != nil {
		return 0, 0
	}
	var total int64
	for _, line := range strings.Split(string(data), "\n") {
		m := accessBytesRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		requests++
		if m[2] != "-" {
			n, _ := strconv.ParseInt(m[2], 10, 64)
			total += n
		}
	}
	return float64(total) / (1024 * 1024), requests
}

// --- WordPress ---

func wpSalt() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// wpConfig renders wp-config.php. Pure function — unit tested.
func wpConfig(dbName, dbUser, dbPass, prefix string) string {
	if prefix == "" {
		prefix = "wp_"
	}
	esc := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `'`, `\'`) }
	var b strings.Builder
	b.WriteString("<?php\n// Generated by LiraPanel — do not share this file.\n")
	fmt.Fprintf(&b, "define( 'DB_NAME', '%s' );\ndefine( 'DB_USER', '%s' );\ndefine( 'DB_PASSWORD', '%s' );\ndefine( 'DB_HOST', 'localhost' );\ndefine( 'DB_CHARSET', 'utf8mb4' );\ndefine( 'DB_COLLATE', '' );\n",
		esc(dbName), esc(dbUser), esc(dbPass))
	for _, k := range []string{"AUTH_KEY", "SECURE_AUTH_KEY", "LOGGED_IN_KEY", "NONCE_KEY", "AUTH_SALT", "SECURE_AUTH_SALT", "LOGGED_IN_SALT", "NONCE_SALT"} {
		fmt.Fprintf(&b, "define( '%s', '%s' );\n", k, wpSalt())
	}
	fmt.Fprintf(&b, "$table_prefix = '%s';\ndefine( 'WP_DEBUG', false );\ndefine( 'FS_METHOD', 'direct' );\nif ( ! defined( 'ABSPATH' ) ) { define( 'ABSPATH', __DIR__ . '/' ); }\nrequire_once ABSPATH . 'wp-settings.php';\n", esc(prefix))
	return b.String()
}

type WPInstallOpts struct {
	Domain, Title, AdminUser, AdminEmail, AdminPassword string
	DBName, DBUser, DBPassword                          string
	// OnDownloadProgress (rc24, may be nil) receives package
	// download bytes for the install job UI.
	OnDownloadProgress downloadProgressFn
}

// InstallWordPress downloads latest.zip (LIRA_WP_URL override for tests /
// mirrors), extracts safely into docroot, writes wp-config, then runs
// wp-cli `core install` (LIRA_WPCLI_BIN, default "wp"; installer fetches
// the phar). Any failure is returned honestly with the stage that failed.
func (p *Provisioner) InstallWordPress(ctx context.Context, o WPInstallOpts) (string, error) {
	if !validDomain(o.Domain) {
		return "", fmt.Errorf("invalid domain")
	}
	doc := p.docRoot(o.Domain)
	if _, err := os.Stat(filepath.Join(doc, "wp-config.php")); err == nil {
		return "", fmt.Errorf("WordPress already installed on %s (wp-config.php exists). Remove it first if you want a fresh install", o.Domain)
	}
	url := envOr("LIRA_WP_URL", "https://wordpress.org/latest.zip")
	tmpZip := filepath.Join(p.siteDir(o.Domain), "tmp", "wordpress-latest.zip")
	if err := os.MkdirAll(filepath.Dir(tmpZip), 0o755); err != nil {
		return "", err
	}
	if err := downloadFileProgress(ctx, url, tmpZip, o.OnDownloadProgress); err != nil {
		return "", fmt.Errorf("WordPress download failed from %s: %w (check server internet/DNS, then retry)", url, err)
	}
	defer os.Remove(tmpZip)
	if err := extractWPZip(tmpZip, doc); err != nil {
		return "", fmt.Errorf("WordPress extract failed: %w", err)
	}
	// Remove the default LiraPanel index so WP takes over (index.php is WP's).
	if err := writeFileAtomic(filepath.Join(doc, "wp-config.php"),
		[]byte(wpConfig(o.DBName, o.DBUser, o.DBPassword, "wp_")), 0o640); err != nil {
		return "", err
	}
	wpcli := envOr("LIRA_WPCLI_BIN", "wp")
	args := []string{"core", "install", "--path=" + doc,
		"--url=http://" + o.Domain, "--title=" + o.Title,
		"--admin_user=" + o.AdminUser, "--admin_password=" + o.AdminPassword,
		"--admin_email=" + o.AdminEmail, "--skip-email", "--allow-root"}
	out, err := p.run(ctx, "", wpcli, args...)
	if err != nil {
		return out, fmt.Errorf("WordPress files + wp-config are in place, but wp-cli install step failed: %w — you can finish at http://%s/wp-admin/install.php", err, o.Domain)
	}
	p.chownWeb(p.siteDir(o.Domain))
	return out, nil
}

// extractWPZip extracts wordpress/* entries into docroot, zip-slip safe.
func extractWPZip(zipPath, doc string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := os.MkdirAll(doc, 0o755); err != nil {
		return err
	}
	cleanDoc := filepath.Clean(doc)
	for _, f := range r.File {
		name := strings.TrimPrefix(f.Name, "wordpress/")
		if name == f.Name && !strings.HasPrefix(f.Name, "wordpress/") {
			continue // only the wordpress/ tree
		}
		if name == "" {
			continue
		}
		target := filepath.Join(cleanDoc, name)
		if !strings.HasPrefix(target, cleanDoc+string(os.PathSeparator)) {
			return fmt.Errorf("unsafe path in zip: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, io.LimitReader(rc, (512<<20)+1))
		out.Close()
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// --- Panel hostname / SSL ---

func (p *Provisioner) panelVhost(hostname string) string {
	return fmt.Sprintf(`# Managed by LiraPanel — panel vhost.
server {
    listen 80;
    listen [::]:80;
    server_name %s;
    client_max_body_size 2048m; # rc27 panel import/uploads; panel setting enforces the real limit
    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
`, hostname)
}

func (p *Provisioner) SetPanelHostname(ctx context.Context, hostname string) error {
	if !validDomain(hostname) {
		return fmt.Errorf("invalid panel hostname %q (example: panel.example.com)", hostname)
	}
	avail := filepath.Join(p.cfg.NginxAvailable, "lirapanel-panel-hostname.conf")
	enabled := filepath.Join(p.cfg.NginxEnabled, "lirapanel-panel-hostname.conf")
	if err := writeFileAtomic(avail, []byte(p.panelVhost(hostname)), 0o644); err != nil {
		return err
	}
	_ = os.MkdirAll(p.cfg.NginxEnabled, 0o755)
	if err := enableVhost127(avail, enabled); err != nil {
		_ = writeFileAtomic(enabled, []byte(p.panelVhost(hostname)), 0o644)
	}
	if err := p.reloadNginx(ctx); err != nil {
		return fmt.Errorf("nginx rejected panel vhost: %w", err)
	}
	return nil
}

func (p *Provisioner) IssuePanelSSL(ctx context.Context, hostname, email string) (string, error) {
	if !validDomain(hostname) {
		return "", fmt.Errorf("invalid panel hostname")
	}
	if err := p.checkDNS(hostname); err != nil {
		return "", err
	}
	args := append([]string{"--nginx", "-d", hostname,
		"--non-interactive", "--agree-tos", "-m", email, "--redirect", "--cert-name", hostname}, certbotHookArgs()...)
	out, err := runCertbotWithHookRetry(func(a []string) (string, error) {
		return p.run(ctx, "", p.cfg.CertbotBin, a...)
	}, args)
	if err != nil {
		return out, fmt.Errorf("certbot failed for panel hostname %s: %w", hostname, err)
	}
	return out, nil
}

// sortedKeys helper for deterministic listings.
func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
