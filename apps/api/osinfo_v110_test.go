// SPDX-License-Identifier: AGPL-3.0-only
package main

import "testing"

// Mocked os-release matrix for v1.1.0 multi-OS support. This verifies
// the mapping logic only — live VM proof exists for Ubuntu 24.04.
func TestOSInfoMatrix(t *testing.T) {
	cases := []struct {
		id, ver, family, pkg, fw, web, bind, redis, clam, apache string
	}{
		{"almalinux", "8.10", "el", "dnf", "firewalld", "nginx", "named", "redis", "clamd@scan", "httpd"},
		{"almalinux", "9.4", "el", "dnf", "firewalld", "nginx", "named", "redis", "clamd@scan", "httpd"},
		{"centos", "8.5.2111", "el", "dnf", "firewalld", "nginx", "named", "redis", "clamd@scan", "httpd"},
		{"centos", "9", "el", "dnf", "firewalld", "nginx", "named", "redis", "clamd@scan", "httpd"},
		{"ubuntu", "22.04", "debian", "apt", "ufw", "www-data", "bind9", "redis-server", "clamav-daemon", "apache2"},
		{"ubuntu", "24.04", "debian", "apt", "ufw", "www-data", "bind9", "redis-server", "clamav-daemon", "apache2"},
		{"ubuntu", "26.04", "debian", "apt", "ufw", "www-data", "bind9", "redis-server", "clamav-daemon", "apache2"},
		{"debian", "11", "debian", "apt", "ufw", "www-data", "bind9", "redis-server", "clamav-daemon", "apache2"},
		{"debian", "12", "debian", "apt", "ufw", "www-data", "bind9", "redis-server", "clamav-daemon", "apache2"},
		{"debian", "13", "debian", "apt", "ufw", "www-data", "bind9", "redis-server", "clamav-daemon", "apache2"},
	}
	for _, c := range cases {
		info := osInfoFromRelease(c.id, c.ver)
		if info.Family != c.family || info.PkgManager != c.pkg || info.Firewall != c.fw ||
			info.WebUser != c.web || info.BindUnit != c.bind || info.RedisUnit != c.redis ||
			info.ClamAVUnit != c.clam || info.ApacheUnit != c.apache {
			t.Errorf("%s %s: got %+v", c.id, c.ver, info)
		}
	}
}

func TestOSInfoPHPNaming(t *testing.T) {
	el := osInfoFromRelease("almalinux", "9.4")
	if got := el.phpServiceName("8.3"); got != "php83-php-fpm" {
		t.Errorf("el php service = %s", got)
	}
	if got := el.phpSocketPath("8.4"); got != "/var/opt/remi/php84/run/php-fpm/www.sock" {
		t.Errorf("el php socket = %s", got)
	}
	if got := el.phpPackageName("8.3", "mysql"); got != "php83-php-mysqlnd" {
		t.Errorf("el php mysql pkg = %s", got)
	}
	if got := el.phpPackageName("8.3", "imagick"); got != "php83-php-pecl-imagick" {
		t.Errorf("el php imagick pkg = %s", got)
	}
	deb := osInfoFromRelease("ubuntu", "24.04")
	if got := deb.phpServiceName("8.3"); got != "php8.3-fpm" {
		t.Errorf("ubuntu php service = %s", got)
	}
	if got := deb.phpPackageName("8.4", "gd"); got != "php8.4-gd" {
		t.Errorf("ubuntu php gd pkg = %s", got)
	}
}

func TestPHPRepoPlanNeverWrongOS(t *testing.T) {
	for _, v := range []string{"8.2", "8.3", "8.4"} {
		if got := osInfoFromRelease("debian", "12").phpRepoPlan(v); got == "ondrej" {
			t.Errorf("debian %s must never use ondrej", v)
		}
		if got := osInfoFromRelease("ubuntu", "24.04").phpRepoPlan(v); got == "sury" {
			t.Errorf("ubuntu %s must never use sury", v)
		}
		if got := osInfoFromRelease("centos", "9").phpRepoPlan(v); got != "remi" {
			t.Errorf("centos %s repo = %s, want remi", v, got)
		}
	}
	if got := osInfoFromRelease("ubuntu", "24.04").phpRepoPlan("8.3"); got != "distro" {
		t.Errorf("ubuntu 24.04 php8.3 repo = %s, want distro", got)
	}
	if got := osInfoFromRelease("ubuntu", "24.04").phpRepoPlan("8.4"); got != "ondrej" {
		t.Errorf("ubuntu 24.04 php8.4 repo = %s, want ondrej", got)
	}
	if got := osInfoFromRelease("debian", "12").phpRepoPlan("8.4"); got != "sury" {
		t.Errorf("debian 12 php8.4 repo = %s, want sury", got)
	}
	if got := osInfoFromRelease("debian", "13").phpRepoPlan("8.4"); got != "distro" {
		t.Errorf("debian 13 php8.4 repo = %s, want distro", got)
	}
}

func TestParseOSRelease(t *testing.T) {
	rel := parseOSRelease("ID=\"almalinux\"\nVERSION_ID=\"9.4\"\nPRETTY_NAME=\"AlmaLinux 9.4\"\n")
	if rel["ID"] != "almalinux" || rel["VERSION_ID"] != "9.4" {
		t.Errorf("parse = %v", rel)
	}
}
