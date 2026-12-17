// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.8.0 provisioning helpers: multiple PHP-FPM versions (detect, per-site
// pool/vhost switch, extension list) and Apache / OpenLiteSpeed vhost
// template generators with validation. Nginx remains the default, tested
// path; Apache/OLS templates are generated + validated but switching the
// live web server on port 80 is a deliberate manual step (port conflict),
// never done silently by the panel.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var phpVersionRe = regexp.MustCompile(`^8\.[0-9]$|^7\.4$`)

// supportedPHPVersions is what the installer can add (--with-php82/83/84).
var supportedPHPVersions = []string{"8.2", "8.3", "8.4"}

// phpEtcRoot is where distro PHP keeps per-version config: /etc/php/8.3/...
func (p *Provisioner) phpEtcRoot() string {
	if p != nil && p.cfg.PHPEtcRoot != "" {
		return p.cfg.PHPEtcRoot
	}
	return envOr("LIRA_PHP_ETC_ROOT", "/etc/php")
}

func (p *Provisioner) defaultPHPVersion() string {
	// Derive from the configured service (php8.3-fpm / php83-php-fpm)
	// or socket (/run/php/php8.3-fpm.sock / /var/opt/remi/php83/...).
	for _, s := range []string{p.cfg.PHPService, p.cfg.PHPSock} {
		for _, v := range append(supportedPHPVersions, "8.1", "8.0", "7.4") {
			if strings.Contains(s, v) || strings.Contains(s, "php"+strings.ReplaceAll(v, ".", "")) {
				return v
			}
		}
	}
	return "8.3"
}

// sanitizePHPVersion maps an empty or malformed version to the
// default. Stored records from before create-time validation could
// hold values like "../../etc"; they must never reach a filepath.Join
// under the PHP etc root (path traversal into arbitrary pool.d dirs).
func (p *Provisioner) sanitizePHPVersion(version string) string {
	version = strings.TrimSpace(version)
	if !phpVersionRe.MatchString(version) {
		return p.defaultPHPVersion()
	}
	return version
}

// phpPoolDirFor returns the pool.d for a version. When LIRA_PHP_POOL_DIR is
// set explicitly (installer/tests) and the version is the default, that dir
// wins; other versions resolve under the etc root. Empty = no pool mgmt.
func (p *Provisioner) phpPoolDirFor(version string) string {
	version = p.sanitizePHPVersion(version)
	if p.cfg.PHPPoolDir != "" && version == p.defaultPHPVersion() {
		return p.cfg.PHPPoolDir
	}
	if p.cfg.PHPPoolDir == "" && version == p.defaultPHPVersion() {
		return "" // legacy: shared default pool, no per-site pool
	}
	return filepath.Join(p.phpEtcRoot(), version, "fpm", "pool.d")
}

func (p *Provisioner) phpServiceFor(version string) string {
	version = p.sanitizePHPVersion(version)
	if version == p.defaultPHPVersion() {
		return p.cfg.PHPService
	}
	return currentOSInfo().phpServiceName(version)
}

// phpSockFor: per-site pool socket when pools are managed, else the
// version's shared FPM socket. A configured pool dir that does not
// exist on a real install (PHP not installed for that version) also
// falls back to the shared socket — see poolDirUsable.
func (p *Provisioner) phpSockFor(domain, version string) string {
	version = p.sanitizePHPVersion(version)
	if p.poolDirUsable(p.phpPoolDirFor(version)) {
		return "/run/php/lirapanel-" + domain + ".sock"
	}
	if version == p.defaultPHPVersion() && p.cfg.PHPSock != "" {
		return p.cfg.PHPSock
	}
	return currentOSInfo().phpSocketPath(version)
}

// poolDirs returns every pool.d a site pool may live in: the
// configured default dir plus each supported version's dir.
func (p *Provisioner) poolDirs() []string {
	seen := map[string]bool{}
	var dirs []string
	add := func(d string) {
		if d != "" && !seen[d] {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	add(p.cfg.PHPPoolDir)
	for _, v := range supportedPHPVersions {
		add(filepath.Join(p.phpEtcRoot(), v, "fpm", "pool.d"))
	}
	// Manager versions beyond the installer-supported set (8.1/8.5)
	// can also hold pools after a PHP-manager install.
	for _, v := range phpManagerVersions {
		add(filepath.Join(p.phpEtcRoot(), v, "fpm", "pool.d"))
	}
	return dirs
}

// removeStalePools deletes this site's pool file from every other PHP
// version's pool.d so switching version cannot leave two pools listening
// on the same socket.
func (p *Provisioner) removeStalePools(domain, keepDir string) {
	for _, d := range p.poolDirs() {
		if d != keepDir {
			_ = os.Remove(filepath.Join(d, "lirapanel-"+domain+".conf"))
		}
	}
}

type PHPVersionInfo struct {
	Version     string   `json:"version"`
	Installed   bool     `json:"installed"`
	FPMService  string   `json:"fpm_service"`
	Socket      string   `json:"socket"`
	PoolDir     string   `json:"pool_dir"`
	Extensions  []string `json:"extensions"`
	Default     bool     `json:"default"`
	InstallHint string   `json:"install_hint,omitempty"`
}

// detectPHPVersions scans the etc root + PATH for php-fpm binaries.
// Extensions come from the version's conf.d ini files (real, on-disk),
// falling back to `phpX.Y -m` when the CLI exists.
func (p *Provisioner) detectPHPVersions() []PHPVersionInfo {
	seen := map[string]bool{}
	var versions []string
	if entries, err := os.ReadDir(p.phpEtcRoot()); err == nil {
		for _, e := range entries {
			if e.IsDir() && phpVersionRe.MatchString(e.Name()) {
				seen[e.Name()] = true
				versions = append(versions, e.Name())
			}
		}
	}
	for _, v := range supportedPHPVersions {
		if !seen[v] {
			versions = append(versions, v)
		}
	}
	sort.Strings(versions)
	out := []PHPVersionInfo{}
	for _, v := range versions {
		poolDir := filepath.Join(p.phpEtcRoot(), v, "fpm", "pool.d")
		_, poolErr := os.Stat(poolDir)
		_, binErr := exec.LookPath("php-fpm" + v)
		_, cliErr := exec.LookPath("php" + v)
		installed := poolErr == nil || binErr == nil
		info := PHPVersionInfo{
			Version: v, Installed: installed,
			FPMService: currentOSInfo().phpServiceName(v),
			Socket:     currentOSInfo().phpSocketPath(v),
			PoolDir:    poolDir,
			Extensions: phpExtensions(p.phpEtcRoot(), v),
			Default:    v == p.defaultPHPVersion(),
		}
		if len(info.Extensions) == 0 && cliErr == nil {
			info.Extensions = phpModulesCLI(v)
		}
		if !installed {
			info.InstallHint = "Re-run installer with --with-php" + strings.ReplaceAll(v, ".", "") +
				" (repo by OS: ondrej PPA on Ubuntu, sury on Debian, Remi on Alma/CentOS)"
		}
		out = append(out, info)
	}
	return out
}

func phpExtensions(etcRoot, version string) []string {
	exts := map[string]bool{}
	for _, sub := range []string{"fpm/conf.d", "cli/conf.d", "mods-available"} {
		entries, err := os.ReadDir(filepath.Join(etcRoot, version, sub))
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := strings.TrimSuffix(e.Name(), ".ini")
			// 20-mysqli.ini -> mysqli ; opcache.ini -> opcache
			if i := strings.Index(name, "-"); i > 0 && i <= 3 {
				name = name[i+1:]
			}
			if name != "" && name != "20" {
				exts[name] = true
			}
		}
	}
	out := make([]string, 0, len(exts))
	for e := range exts {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

func phpModulesCLI(version string) []string {
	cmd := exec.Command("php"+version, "-m")
	raw, err := cmd.Output()
	if err != nil {
		return []string{}
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}
		out = append(out, strings.ToLower(line))
	}
	sort.Strings(out)
	return out
}

func (p *Provisioner) phpVersionInstalled(version string) bool {
	for _, info := range p.detectPHPVersions() {
		if info.Version == version {
			return info.Installed
		}
	}
	return false
}

// --- Apache / OpenLiteSpeed templates ---------------------------------------

func (p *Provisioner) apacheVhost(domain, phpVersion string) string {
	doc := p.docRoot(domain)
	logs := filepath.Join(p.siteDir(domain), "logs")
	sock := p.phpSockFor(domain, phpVersion)
	return fmt.Sprintf(`# Managed by LiraPanel (template) — Apache vhost for %s
# Requires: Apache (apache2/httpd) + proxy_fcgi
# NOTE: Apache and Nginx cannot both listen on :80. Switching the live
# web server is a manual, tested step — see docs/INSTALL-VPS.md.
<VirtualHost *:80>
    ServerName %s
    ServerAlias www.%s
    DocumentRoot %s
    DirectoryIndex index.php index.html
    ErrorLog %s/apache-error.log
    CustomLog %s/apache-access.log combined
    <Directory %s>
        Options -Indexes +FollowSymLinks
        AllowOverride All
        Require all granted
    </Directory>
    <FilesMatch \.php$>
        SetHandler "proxy:unix:%s|fcgi://localhost"
    </FilesMatch>
    <FilesMatch "^\.ht">
        Require all denied
    </FilesMatch>
</VirtualHost>
`, domain, domain, domain, doc, logs, logs, doc, sock)
}

func (p *Provisioner) olsVhost(domain, phpVersion string) string {
	doc := p.docRoot(domain)
	logs := filepath.Join(p.siteDir(domain), "logs")
	ver := phpVersion
	if ver == "" {
		ver = p.defaultPHPVersion()
	}
	return fmt.Sprintf(`# Managed by LiraPanel (template) — OpenLiteSpeed vhost for %s
# Place under /usr/local/lsws/conf/vhosts/%s/vhconf.conf and add a
# virtualHost + listener mapping in httpd_config.conf, then restart lsws.
# NOTE: OLS and Nginx cannot both listen on :80 — manual tested step.
docRoot                   %s
vhDomain                  %s
vhAliases                 www.%s
adminEmails               admin@%s
enableGzip                1
index  {
  useServer               0
  indexFiles              index.php, index.html
}
errorlog %s/ols-error.log {
  useServer               0
  logLevel                WARN
}
accesslog %s/ols-access.log {
  useServer               0
}
scripthandler  {
  add                     lsapi:lsphp%s php
}
extprocessor lsphp%s {
  type                    lsapi
  address                 uds://tmp/lshttpd/lsphp%s-%s.sock
  maxConns                35
  env                     PHP_LSAPI_CHILDREN=35
  initTimeout             60
  retryTimeout            0
  persistConn             1
  pcKeepAliveTimeout      1
  respBuffer              0
  autoStart               1
  path                    /usr/local/lsws/lsphp%s/bin/lsphp
  backlog                 100
  instances               1
  priority                3
  memSoftLimit            2047M
  memHardLimit            2047M
  procSoftLimit           400
  procHardLimit           500
}
rewrite  {
  enable                  1
  autoLoadHtaccess        1
}
`, domain, domain, doc, domain, domain, domain, logs, logs,
		strings.ReplaceAll(ver, ".", ""), strings.ReplaceAll(ver, ".", ""),
		strings.ReplaceAll(ver, ".", ""), domain, strings.ReplaceAll(ver, ".", ""))
}

// validateWebServerTemplate does structural validation (balanced blocks,
// required directives, no shell metacharacters in interpolated values).
// It does NOT claim apachectl/lsws accepted it — that needs the binary.
func validateWebServerTemplate(kind, domain, config string) []string {
	var errs []string
	if !validDomain(domain) {
		errs = append(errs, "invalid domain")
	}
	if strings.ContainsAny(config, "`$()") && kind == "apache" {
		// $ is legal in some Apache directives; only flag command subst.
		if strings.Contains(config, "$(") || strings.Contains(config, "`") {
			errs = append(errs, "config contains shell substitution characters")
		}
	}
	switch kind {
	case "apache":
		if strings.Count(config, "<VirtualHost") != strings.Count(config, "</VirtualHost>") {
			errs = append(errs, "unbalanced VirtualHost blocks")
		}
		if strings.Count(config, "<Directory") != strings.Count(config, "</Directory>") {
			errs = append(errs, "unbalanced Directory blocks")
		}
		for _, need := range []string{"ServerName " + domain, "DocumentRoot ", "proxy:unix:"} {
			if !strings.Contains(config, need) {
				errs = append(errs, "missing directive: "+need)
			}
		}
	case "openlitespeed":
		if strings.Count(config, "{") != strings.Count(config, "}") {
			errs = append(errs, "unbalanced braces")
		}
		for _, need := range []string{"docRoot", "vhDomain", "scripthandler"} {
			if !strings.Contains(config, need) {
				errs = append(errs, "missing directive: "+need)
			}
		}
	case "nginx":
		if strings.Count(config, "{") != strings.Count(config, "}") {
			errs = append(errs, "unbalanced braces")
		}
		if !strings.Contains(config, "server_name") {
			errs = append(errs, "missing server_name")
		}
	default:
		errs = append(errs, "unknown web server: "+kind)
	}
	return errs
}

func webServerInstalled(kind string) bool {
	switch kind {
	case "nginx":
		_, err := exec.LookPath("nginx")
		return err == nil
	case "apache":
		if _, err := exec.LookPath("apache2"); err == nil {
			return true
		}
		_, err := exec.LookPath("httpd")
		return err == nil
	case "openlitespeed":
		if _, err := os.Stat("/usr/local/lsws/bin/lswsctrl"); err == nil {
			return true
		}
		_, err := exec.LookPath("lswsctrl")
		return err == nil
	}
	return false
}
