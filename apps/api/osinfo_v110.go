// SPDX-License-Identifier: AGPL-3.0-only
package main

// v1.1.0 multi-OS support: one place that knows how the supported
// operating systems differ (package manager, firewall, web user,
// systemd unit names, PHP layout). The installer records what it
// detected in LIRA_OS_* / LIRA_*_UNIT env vars; when those are absent
// (older installs, demo, tests) we parse /etc/os-release ourselves
// (LIRA_OS_RELEASE_FILE overrides the path for tests) and fall back
// to the Debian/Ubuntu mapping, which is the live-proven path.
//
// Supported: AlmaLinux 8/9, CentOS 8 (EOL) / Stream 9,
// Ubuntu 22.04/24.04/26.04, Debian 11/12/13. See docs/OS-SUPPORT.md
// for the honest support matrix (only Ubuntu 24.04 is live-proven).

import (
	"os"
	"strings"
)

type osInfo struct {
	ID          string // ubuntu, debian, almalinux, centos, ...
	VersionID   string // 24.04, 12, 9.4, ...
	Family      string // "debian" or "el"
	PkgManager  string // "apt" or "dnf"
	Firewall    string // "ufw" or "firewalld"
	WebUser     string // www-data or nginx
	WebGroup    string
	BindUnit    string // bind9 or named
	RedisUnit   string // redis-server or redis
	ClamAVUnit  string // clamav-daemon or clamd@scan
	ApacheUnit  string // apache2 or httpd
	BindConfDir string // /etc/bind or /etc
}

func parseOSRelease(data string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return out
}

// osInfoFromRelease maps an os-release ID/VERSION_ID pair to the
// family mapping. Unknown IDs keep the Debian mapping (the proven
// default) but retain their ID so callers can warn honestly.
func osInfoFromRelease(id, versionID string) osInfo {
	id = strings.ToLower(strings.TrimSpace(id))
	info := osInfo{
		ID: id, VersionID: versionID, Family: "debian",
		PkgManager: "apt", Firewall: "ufw",
		WebUser: "www-data", WebGroup: "www-data",
		BindUnit: "bind9", RedisUnit: "redis-server",
		ClamAVUnit: "clamav-daemon", ApacheUnit: "apache2",
		BindConfDir: "/etc/bind",
	}
	switch id {
	case "almalinux", "centos", "rocky", "rhel":
		info.Family = "el"
		info.PkgManager = "dnf"
		info.Firewall = "firewalld"
		info.WebUser = "nginx"
		info.WebGroup = "nginx"
		info.BindUnit = "named"
		info.RedisUnit = "redis"
		info.ClamAVUnit = "clamd@scan"
		info.ApacheUnit = "httpd"
		info.BindConfDir = "/etc"
	}
	return info
}

// currentOSInfo resolves the OS mapping: installer-recorded env wins,
// then /etc/os-release, then the Debian default.
func currentOSInfo() osInfo {
	id := getenv("LIRA_OS_ID")
	ver := getenv("LIRA_OS_VERSION_ID")
	if id == "" {
		path := envOr("LIRA_OS_RELEASE_FILE", "/etc/os-release")
		if data, err := os.ReadFile(path); err == nil {
			rel := parseOSRelease(string(data))
			id = rel["ID"]
			if ver == "" {
				ver = rel["VERSION_ID"]
			}
		}
	}
	info := osInfoFromRelease(id, ver)
	// Installer-recorded overrides (exact unit names it configured).
	if v := getenv("LIRA_OS_FAMILY"); v == "el" || v == "debian" {
		if v != info.Family && id == "" {
			// Family recorded but no ID: rebuild from the family.
			if v == "el" {
				info = osInfoFromRelease("almalinux", ver)
			}
		}
	}
	if v := getenv("LIRA_PKG_MANAGER"); v != "" {
		info.PkgManager = v
	}
	if v := getenv("LIRA_FIREWALL_TOOL"); v != "" {
		info.Firewall = v
	}
	if v := getenv("LIRA_WEB_USER"); v != "" {
		info.WebUser = v
	}
	if v := getenv("LIRA_WEB_GROUP"); v != "" {
		info.WebGroup = v
	}
	if v := getenv("LIRA_BIND_UNIT"); v != "" {
		info.BindUnit = v
	}
	if v := getenv("LIRA_BIND_CONF_DIR"); v != "" {
		info.BindConfDir = v
	}
	if v := getenv("LIRA_REDIS_UNIT"); v != "" {
		info.RedisUnit = v
	}
	if v := getenv("LIRA_CLAMAV_UNIT"); v != "" {
		info.ClamAVUnit = v
	}
	if v := getenv("LIRA_APACHE_UNIT"); v != "" {
		info.ApacheUnit = v
	}
	return info
}

func (o osInfo) isEL() bool { return o.Family == "el" }

// phpServiceName: php8.3-fpm (Debian/Ubuntu) vs php83-php-fpm (EL Remi).
func (o osInfo) phpServiceName(v string) string {
	if o.isEL() {
		return "php" + strings.ReplaceAll(v, ".", "") + "-php-fpm"
	}
	return "php" + v + "-fpm"
}

// phpSocketPath: shared FPM socket for a version.
func (o osInfo) phpSocketPath(v string) string {
	if o.isEL() {
		return "/var/opt/remi/php" + strings.ReplaceAll(v, ".", "") + "/run/php-fpm/www.sock"
	}
	return "/run/php/php" + v + "-fpm.sock"
}

// phpPackageName maps a logical PHP package to the distro name:
// ext "fpm"/"cli"/"mysql"/"gd"/... for version v.
func (o osInfo) phpPackageName(v, ext string) string {
	if o.isEL() {
		base := "php" + strings.ReplaceAll(v, ".", "") + "-php-"
		switch ext {
		case "mysql":
			return base + "mysqlnd"
		case "sqlite3":
			return base + "pdo" // sqlite driver ships with Remi pdo/common
		case "curl", "json", "common":
			return base + "common"
		case "imagick", "redis", "memcached", "apcu", "igbinary", "msgpack":
			return base + "pecl-" + ext
		default:
			return base + ext
		}
	}
	return "php" + v + "-" + phpExtPackage(ext)
}

// phpRepoPlan says which third-party PHP repo (if any) a version needs
// on this OS. Never returns a wrong-OS repo: ondrej is Ubuntu-only,
// sury is Debian-only, Remi is EL-only.
func (o osInfo) phpRepoPlan(v string) string {
	switch {
	case o.isEL():
		return "remi"
	case o.ID == "debian":
		def := map[string]string{"11": "8.2", "12": "8.2", "13": "8.4"}[majorVersion(o.VersionID)]
		if v == def && majorVersion(o.VersionID) != "11" {
			return "distro"
		}
		return "sury"
	case o.ID == "ubuntu":
		def := map[string]string{"22.04": "8.1", "24.04": "8.3"}[o.VersionID]
		if v == def {
			return "distro"
		}
		return "ondrej"
	default:
		return "distro"
	}
}

func majorVersion(v string) string {
	if i := strings.Index(v, "."); i >= 0 {
		return v[:i]
	}
	return v
}

// firewallAllowArgs / firewallDeleteArgs build the argv for opening or
// closing one port with the OS firewall tool.
func (o osInfo) firewallBin() string {
	if o.Firewall == "firewalld" {
		return envOr("LIRA_FIREWALL_CMD_BIN", "firewall-cmd")
	}
	return envOr("LIRA_UFW_BIN", "ufw")
}

// defaultNginxAvailable/Enabled: EL nginx includes conf.d/*.conf only;
// Debian/Ubuntu use sites-available + sites-enabled. The installer
// records the real dirs in env, these are only fallbacks.
func defaultNginxAvailable() string {
	if currentOSInfo().isEL() {
		return "/etc/nginx/conf.d"
	}
	return "/etc/nginx/sites-available"
}

func defaultNginxEnabled() string {
	if currentOSInfo().isEL() {
		return "/etc/nginx/conf.d"
	}
	return "/etc/nginx/sites-enabled"
}

func defaultBindDir() string {
	if currentOSInfo().isEL() {
		return "/var/named/lirapanel"
	}
	return "/etc/bind/lirapanel"
}
