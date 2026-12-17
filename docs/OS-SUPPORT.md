# LiraPanel v1.2.3 — Operating System Support

LiraPanel is free and open source (AGPL-3.0). Security is a priority —
Fail2ban and ClamAV are on by default, SELinux/AppArmor are never
silently disabled — but no software is unhackable, and this document
states plainly what is proven and what is not.

## Honest support matrix

| OS | Level | Package manager | Firewall | Web user | Notes |
|---|---|---|---|---|---|
| Ubuntu 24.04 | **Proven** (live-installed + acceptance-tested) | apt | ufw | www-data | Recommended path today |
| Ubuntu 22.04 | Code-supported, VM validation pending | apt | ufw | www-data | Distro PHP 8.1 default; 8.2/8.4 via ondrej PPA |
| Ubuntu 26.04 | Future / best effort | apt | ufw | www-data | Not yet released/tested; PPA availability unproven |
| Debian 11 | Code-supported, VM validation pending | apt | ufw | www-data | Distro PHP 7.4 is too old: default PHP 8.2 from sury; phpMyAdmin skipped |
| Debian 12 | Code-supported, VM validation pending | apt | ufw | www-data | Distro PHP 8.2; 8.3/8.4 via sury |
| Debian 13 | Code-supported, VM validation pending | apt | ufw | www-data | Distro PHP 8.4; 8.2/8.3 via sury |
| AlmaLinux 8 | Code-supported, VM validation pending | dnf | firewalld | nginx | EPEL + Remi PHP; PowerTools enabled |
| AlmaLinux 9 | Code-supported, VM validation pending | dnf | firewalld | nginx | EPEL + Remi PHP; CRB enabled |
| CentOS Stream 9 | Code-supported, VM validation pending | dnf | firewalld | nginx | EPEL + Remi PHP; CRB enabled |
| CentOS 8 | **End-of-life** — code-supported with warning | dnf | firewalld | nginx | No security updates; installer switches base repos to vault.centos.org. Plan a move to AlmaLinux 9 / Stream 9 |

"Code-supported" means: OS detection, package/service/firewall/repo
mapping and the full installer flow are implemented and verified by
mocked-OS dry-run tests (`scripts/os-matrix-test.sh`, 237 checks) plus
unit tests — **not** by a live install on that OS. Do not host real
clients on a code-supported OS until you have installed it on a test
VM and run `scripts/acceptance-test.sh` there. Ubuntu 24.04 behaviour
is unchanged from v1.0.1 (same package list, same flags, same ports).

Unsupported OSes abort with a clear error. `--force` continues only
when the OS family is recognisable (Debian/Ubuntu-like or EL-like);
an unrecognisable family aborts even with `--force`, because the
package-manager mapping would be a guess.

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
| phpMyAdmin | `phpmyadmin` (except Debian 11) | not auto-installed (EPEL package pulls AppStream PHP/httpd); panel records it honestly as not installed |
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

## Known limits per OS

- Only Ubuntu 24.04 is live-proven. Every other OS needs a test-VM
  install + acceptance run before real clients.
- CentOS 8 is end-of-life: vault repos keep packages installable,
  but there are no security updates. Migrate.
- Ubuntu 26.04 is future/best-effort until released and tested.
- EL phpMyAdmin and the EL nginx ModSecurity connector are not
  auto-installed (reasons above); the panel says so honestly.
- EL PHP uses Remi SCL packages with a compatibility layout
  (`/etc/php/<version>` symlinks, `php<version>-fpm` unit alias,
  socket symlink) so the panel sees one layout on every OS. A PHP
  version installed later from the panel may need one installer
  re-run (`--with-phpXX`) to create that layout.
- Docker publishes ports through its own iptables chains on every
  OS, bypassing ufw/firewalld — only map ports you mean to expose.
