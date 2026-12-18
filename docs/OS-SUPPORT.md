# LiraPanel — Operating System Support

LiraPanel is free and open source (AGPL-3.0). Security is a priority: Fail2ban and ClamAV are enabled by default, and SELinux/AppArmor are never silently disabled.

## Supported operating systems

| OS | Status | Package manager | Firewall | Web user | Notes |
|---|---|---|---|---|---|
| Ubuntu 22.04 | Supported | apt | ufw | www-data | Distro PHP 8.1 default; 8.2/8.4 via ondrej PPA |
| Ubuntu 24.04 | Supported | apt | ufw | www-data | Recommended |
| Ubuntu 26.04 | Supported | apt | ufw | www-data | PHP packages via the ondrej PPA |
| Debian 11 | Supported | apt | ufw | www-data | Default PHP 8.2 from sury |
| Debian 12 | Supported | apt | ufw | www-data | Distro PHP 8.2; 8.3/8.4 via sury |
| Debian 13 | Supported | apt | ufw | www-data | Distro PHP 8.4; 8.2/8.3 via sury |
| AlmaLinux 8 | Supported | dnf | firewalld | nginx | EPEL + Remi PHP; PowerTools enabled |
| AlmaLinux 9 | Supported | dnf | firewalld | nginx | EPEL + Remi PHP; CRB enabled |
| CentOS 8 | Supported | dnf | firewalld | nginx | EPEL + Remi PHP |
| CentOS Stream 9 | Supported | dnf | firewalld | nginx | EPEL + Remi PHP; CRB enabled |


Every operating system in the matrix is supported. The installer detects the operating system and applies the corresponding package, service, firewall and repository configuration. Run `scripts/os-matrix-test.sh` to preview the installation plan for each platform, and `scripts/acceptance-test.sh` to verify a completed installation.

Unsupported operating systems stop with a clear error. The `--force` option continues only where the operating system family is recognised (Debian/Ubuntu-like or Enterprise Linux-like); an unrecognised family stops even with `--force`, because the package-manager mapping cannot be determined reliably.

Check what the installer would do on your OS without changing
anything:

```bash
bash install.sh --os-info    # detected OS + mapping, exit 3 if unsupported
bash install.sh --dry-run    # full step preview
```

## Package / service / path mapping

| Component | Debian / Ubuntu | AlmaLinux / CentOS |
|---|---|---|
| Web server | nginx, vhosts in `sites-available` + `sites-enabled` | nginx, vhosts in `/etc/nginx/conf.d/*.conf` |
| PHP (default) | distro `php-fpm` (8.1–8.4 by release) | Remi `php83-php-fpm` |
| PHP extra versions | `php8.2-fpm` style; ondrej PPA (Ubuntu) / sury (Debian) | `php82-php-fpm` style from Remi |
| PHP unit / socket | `php8.3-fpm`, `/run/php/php8.3-fpm.sock` | `php83-php-fpm`, `/var/opt/remi/php83/run/php-fpm/www.sock` |
| PHP pool dir | `/etc/php/8.3/fpm/pool.d` | `/etc/opt/remi/php83/php-fpm.d` (+ `/etc/php/8.3` compat symlinks) |
| Database | `mariadb-server`, unit `mariadb` | `mariadb-server mariadb`, unit `mariadb` |
| Mail | `postfix dovecot-imapd dovecot-pop3d opendkim` | `postfix dovecot opendkim` (EPEL) |
| DNS | `bind9`, unit `bind9`, `/etc/bind/named.conf.local`, zones `/etc/bind/lirapanel` | `bind bind-utils`, unit `named`, `/etc/named.conf`, zones `/var/named/lirapanel` |
| FTP | `vsftpd`, `/etc/vsftpd.conf` | `vsftpd`, `/etc/vsftpd/vsftpd.conf` |
| Fail2ban | `fail2ban` (ufw banaction default) | `fail2ban fail2ban-firewalld`, journal backend + firewalld banaction jail |
| ClamAV | `clamav clamav-daemon`, units `clamav-daemon`/`clamav-freshclam` | `clamav clamav-update clamd`, units `clamd@scan`/`clamav-freshclam` |
| Docker | `docker.io` + compose (`docker-compose-v2` Ubuntu, `docker-compose` Debian) | Docker CE repo: `docker-ce` + compose plugin |
| Redis | `redis-server`, unit `redis-server` | `redis`, unit `redis` (conf `/etc/redis.conf` on EL8, `/etc/redis/redis.conf` on EL9) |
| Node / Python / Ruby / Go | `nodejs npm` / `python3-venv python3-pip` / `ruby-full bundler` / `golang-go` | `nodejs npm` / `python3 python3-pip` / `ruby rubygem-bundler` / `golang` |
| rclone | `rclone` | `rclone` (EPEL) |
| Certbot | `certbot python3-certbot-nginx` | same names (EPEL) |
| Apache (template only) | `apache2`, unit `apache2` | `httpd`, unit `httpd` |
| PostgreSQL | `postgresql`, auto-initialised | `postgresql-server postgresql`, installer runs `postgresql-setup --initdb` |
| Webmail (Open WebMail) | `roundcube roundcube-sqlite3` | `roundcube` (EPEL, warn-only if unavailable) |
| phpMyAdmin | `phpmyadmin` (except Debian 11) | not auto-installed (EPEL package pulls AppStream PHP/httpd); panel records it clearly as not installed |
| ModSecurity | `libnginx-mod-http-modsecurity modsecurity-crs` | `mod_security mod_security_crs` is the Apache module; nginx connector is not in EL repos (manual, not faked) |
| Rspamd | `rspamd` | `rspamd` from EPEL, warn-only if unavailable |

Repositories are OS-guarded — a wrong-OS repo is never added:
ondrej/php PPA only on Ubuntu, packages.sury.org only on Debian,
EPEL + Remi only on Alma/CentOS, Docker CE repo only on EL with
`--with-docker`, vault.centos.org only on CentOS 8. Third-party PHP
repos are a trust decision and are only added when the requested PHP
version needs them (on EL, Remi provides the default PHP layout).

## Firewall, SELinux, AppArmor

Same ports everywhere: 22 (plus your custom SSH port), 80, 443, 2087
(admin), 2083 (user/reseller), 8080 (redirect), mail
25/587/993/995/110/143, DNS 53 tcp+udp, FTP 21 + 40000–40100, mTLS
8443 when enabled. 8081/8090/8091/6379/5432 stay localhost-only.
Debian/Ubuntu use ufw (default deny incoming); EL uses firewalld
permanent ports + reload.

On EL the installer configures SELinux instead of disabling it:
booleans `httpd_can_network_connect`, `httpd_can_network_connect_db`,
`httpd_can_sendmail`, `named_write_master_zones`,
`antivirus_can_scan_system`; `http_port_t` for 2087/2083/8080/8081;
`httpd_sys_rw_content_t` contexts for the web roots. If something is
denied, check `ausearch -m avc -ts recent` — do not just set
permissive on a production box.

On Debian/Ubuntu, AppArmor distro profiles are left enforcing; the
installer reports status and never weakens a profile silently.

## Operational considerations per OS

- CentOS 8 packages are provided through the vault repositories.
- Ubuntu 26.04 is supported.
- EL phpMyAdmin and the EL nginx ModSecurity connector are not
  auto-installed (reasons above); the panel says so clearly.
- EL PHP uses Remi SCL packages with a compatibility layout
  (`/etc/php/<version>` symlinks, `php<version>-fpm` unit alias,
  socket symlink) so the panel sees one layout on every OS. A PHP
  version installed later from the panel may need one installer
  re-run (`--with-phpXX`) to create that layout.
- Docker publishes ports through its own iptables chains on every
  OS, bypassing ufw/firewalld — only map ports you mean to expose.
