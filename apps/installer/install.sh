#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# LiraPanel v1.2.8 installer — single-server (all-in-one) install.
# v1.2.0: --hostname=panel.example.com sets the panel hostname
# (interactive /dev/tty prompt when missing on a terminal install,
# server IP/hostname fallback when non-interactive), attempts free
# Let's Encrypt SSL for it, and finishes with a success box showing
# Admin/User/WebMail URLs + Username: admin + the one-time password.
# SSL fix: when the system hostname (MAILNAME) is already a public
# FQDN it is the default panel-hostname candidate — Enter at the
# prompt adopts it, non-interactive installs adopt it too and stop
# BEFORE installing (exit 4) if its DNS does not point here — so a
# fresh install can no longer report self-signed "success" on the IP
# while the user opens the system hostname and hits a certificate
# error with no Proceed button (prior HSTS). With a known public
# hostname, success requires issued AND verified Let's Encrypt;
# an explicit SSL skip is reported NOT complete. Installer vhosts
# send no HSTS header at all. Certbot tries webroot first, then a
# standalone fallback (nginx stopped, then always restarted).
# LiraPanel is the final name (rc2; rc1 was VeloPanel — this installer
# migrates rc1 paths/state, see docs/UPGRADE-v1.0.0-rc1-to-v1.0.0-rc2.md).
# Licensed AGPL-3.0-only — see LICENSE in the release folder.)
#
# Run this from inside the extracted release folder, as root:
#   unzip lirapanel-v1.2.8-node.zip && cd lirapanel-v1.2.8
#   sudo bash install.sh --dry-run     # preview: prints steps, changes nothing
#   sudo bash install.sh               # real install
#
# Expected release layout (next to this script):
#   install.sh  uninstall.sh  bin/lirapanel-api  bin/lirapanel-agent
#   web/dist/...  systemd/lirapanel-api.service  systemd/lirapanel-agent.service
#   nginx/lirapanel-panel.conf  docs/INSTALL-VPS.md  LICENSE  README.md  VERSION
#
# v1.1.0 multi-OS: AlmaLinux 8/9, CentOS 8 (EOL, vault repos) +
# CentOS Stream 9, Ubuntu 22.04/24.04/26.04 (26.04 future/best-effort),
# Debian 11/12/13. Ubuntu 24.04 is the recommended path; the other OSes
# are code-supported + dry-run tested and still need VM validation
# (see docs/OS-SUPPORT.md). Fresh server recommended; upgrade
# preserves state.
# The API runs as root so it can provision nginx / PHP-FPM / MariaDB /
# Postfix / Dovecot / OpenDKIM / BIND9 / vsftpd, and to manage
# Node/Python app services, cache and plugins.
# Do not install this on a server that hosts real client websites yet.
# v0.8.0 opt-ins: --with-php82/--with-php83/--with-php84 (multi-PHP;
# 8.2/8.4 need the ondrej/php PPA on Ubuntu 24.04), --with-apache
# (installed stopped, template only — nginx stays on port 80) and
# --with-openlitespeed (recorded + manual instructions only).
# v1.1.1 core flags (all DEFAULT ON): --with-nginx (required — the
# installer REFUSES --without-nginx: the panel UI, websites, webmail/
# phpMyAdmin and app proxying all sit behind nginx and the API binds
# 127.0.0.1 only, so an API-only install would have no usable panel),
# --with-mariadb (alias --with-mysql), --with-php (base PHP-FPM),
# --with-ssl (Certbot/Let's Encrypt), --with-phpmyadmin,
# --with-filemanager / --with-backups (built into the panel; recorded
# as LIRA_FEATURE_FILEMANAGER / LIRA_FEATURE_BACKUPS and enforced by
# the API). --without-bind9 is an alias for --without-dns. Turning a
# core flag off skips its packages/services; it never uninstalls
# anything already present on an upgrade.
# v0.9.0 opt-ins: --with-postgres (PostgreSQL JSONB state store;
# generated DB password lives only in /etc/lirapanel/lirapanel.env,
# 0600, never printed) and --with-mtls (CA + server certificate in
# /etc/lirapanel/certs, separate agent mTLS listener on :8443;
# an existing CA is NEVER overwritten on upgrade).
set -euo pipefail

VERSION="1.2.8"
DRY_RUN=0
FORCE=0
OS_INFO=0
ADMIN_EMAIL="admin@example.com"
ADMIN_EMAIL_SET=0
# v1.2.0 panel hostname: --hostname flag, else interactive prompt on
# a tty install, else server IP/hostname fallback (see
# resolve_panel_hostname below). INSTALL_PANEL_HOSTNAME is the FQDN
# stored as panel_hostname; PANEL_DISPLAY_HOST is what the success
# box URLs use (the FQDN, or the fallback IP/hostname).
PANEL_HOSTNAME_INPUT=""
PANEL_HOSTNAME_SET=0
NONINTERACTIVE=0
INSTALL_PANEL_HOSTNAME=""
PANEL_DISPLAY_HOST=""
PANEL_HOSTNAME_SOURCE=""
PANEL_SSL_RESULT="not attempted yet"
# Panel SSL completion gate: when a panel hostname is given (and SSL
# is not explicitly skipped with --without-ssl / the preflight skip
# choice), the install is only reported successful after a real
# Let's Encrypt certificate is issued AND https://<hostname>:2087
# verifies with no browser warning (curl without -k). Otherwise the
# final box says SSL FAILED with the exact reason + retry, and the
# installer exits non-zero — never a fake "installed successfully".
PANEL_SSL_ISSUED=0
PANEL_SSL_VERIFIED=0
PANEL_SSL_SKIPPED=0
# SYSTEM_PANEL_HOSTNAME_CANDIDATE: the system hostname (MAILNAME)
# when it is a valid public FQDN (not reserved/local). It is the
# default panel hostname (prompt default; adopted non-interactively
# subject to the DNS preflight). PANEL_SSL_WAIVED=1 only when the
# user EXPLICITLY chooses no hostname/SSL at the prompt (typing
# "skip", or entering an IP) despite a known candidate — even then
# the final box says NOT complete, never plain self-signed success.
SYSTEM_PANEL_HOSTNAME_CANDIDATE=""
PANEL_SSL_WAIVED=0
PANEL_SSL_REASON=""
PANEL_DNS_STATUS="not checked"
PANEL_DNS_IPS=""
PANEL_SERVER_IPS=""
SKIP_DNS_CHECK=0
# Feature switches. Email, FTP and DNS (BIND9) are ON by default (a
# hosting panel is expected to do mail + FTP + DNS; rc8 made BIND9
# default-on — zones only answer publicly after registrar NS/glue
# delegation, but the server itself must be installed and active).
# Webmail is OFF by default. Every switch has an explicit on/off flag.
# v1.1.1 core switches, all ON by default.
WITH_NGINX=1
WITH_MARIADB=1
WITH_PHP=1
WITH_SSL=1
WITH_PHPMYADMIN=1
WITH_FILEMANAGER=1
WITH_BACKUPS=1
WITH_EMAIL=1
WITH_DNS=1
WITH_FTP=1
WITH_WEBMAIL=0
WITH_DOCKER=0
# v0.8.0 feature switches. Python venv support is ON by default (small,
# needed for Python apps); Node.js, Redis and rclone are opt-in.
WITH_NODE=0
WITH_PYTHON=1
WITH_REDIS=0
WITH_RCLONE=0
# Rspamd spam filter + ModSecurity WAF are opt-in. rc23 (Salman):
# Fail2ban and ClamAV are installed + active BY DEFAULT
# (--without-fail2ban / --without-clamav opt out). ClamAV's daemon
# uses roughly 1 GB RAM for signatures — said out loud in --help.
WITH_RSPAMD=0
WITH_FAIL2BAN=1
WITH_CLAMAV=1
WITH_MODSECURITY=0
# v0.8.0 opt-in: extra PHP versions for per-website PHP switching,
# Apache (template only, left stopped) and OpenLiteSpeed (recorded
# flag + manual install instructions; never faked). All OFF by default.
WITH_PHP82=0
WITH_PHP83=0
WITH_PHP84=0
WITH_APACHE=0
WITH_OPENLITESPEED=0
# v0.9.0 opt-ins: PostgreSQL JSONB state store and enforced mTLS
# agent listener. Both OFF by default; both are remembered from the
# env file on upgrade (omitting the flag does not disable them;
# explicit --no-postgres / --no-mtls does, without deleting data).
# v1.0.0-rc2 opt-ins: Ruby / Go app runtimes from Ubuntu packages.
# Bun has no Ubuntu package: --with-bun records the flag + prints
# manual install steps, never faked (same pattern as OpenLiteSpeed).
WITH_RUBY=0
WITH_GOLANG=0
WITH_BUN=0
WITH_POSTGRES=0
WITH_MTLS=0
POSTGRES_FLAG_SET=0
MTLS_FLAG_SET=0

usage() {
  cat <<'EOF'
LiraPanel v1.2.8 installer (single-server production)

Usage:
  sudo bash install.sh [options]

Options:
  --dry-run            Print every step that WOULD run. Change nothing.
                       Works without root and on any OS (warnings only).
  --force              Continue on an unsupported OS at your own risk
                       (only when the OS family is recognisable:
                       Debian/Ubuntu-like or EL-like). Supported:
                       AlmaLinux 8/9, CentOS 8 (EOL) / Stream 9,
                       Ubuntu 22.04/24.04/26.04, Debian 11/12/13.
                       Ubuntu 24.04 is the recommended path; others
                       are code-supported, VM validation pending.
  --os-info            Print the detected OS and the package/service/
                       firewall/repo mapping that would be used, then
                       exit. Changes nothing, needs no root. Exit 3
                       on an unsupported OS.
  --admin-email=EMAIL  Admin login email to seed on first install.
                       Default: admin@example.com
                       (You can always sign in with Username: admin
                       plus the generated password shown once at
                       the end; the admin email works too.)
  --hostname=HOST      Panel hostname, e.g. panel.example.com (also
  --hostname HOST      accepted: --panel-hostname). Point its DNS
                       A record at this server first. The installer
                       stores it as the panel hostname, writes its
                       nginx vhost and issues free Let's Encrypt
                       SSL for it (certbot webroot first, then a
                       standalone fallback with nginx stopped and
                       always restarted). BEFORE installing, the
                       installer verifies the hostname's DNS A
                       record points at this server: on a terminal
                       you can fix DNS and retry, skip SSL, or quit;
                       non-interactive installs STOP (exit 4) with
                       the exact fix instead of half-installing.
                       The install is only reported successful after
                       https://HOST:2087 verifies with the real
                       certificate (no browser warning); if SSL
                       fails you get the exact reason + retry steps
                       and a non-zero exit, while http://HOST/ and
                       the self-signed https://IP:2087 address keep
                       working so you can enter and fix it. If you
                       omit it and the system hostname is already a
                       public FQDN (e.g. panel.example.com set by
                       your VPS provider), that hostname is the
                       default panel hostname: press Enter at the
                       prompt to use it (type another hostname, or
                       type skip for the IP fallback), and
                       non-interactive installs adopt it too — then
                       the same DNS rule applies, so a mismatch
                       stops before installing (exit 4) with the
                       exact fix instead of reporting self-signed
                       success while the hostname shows a browser
                       certificate error with no Proceed button.
                       Only when there is no public system hostname
                       does Enter / non-interactive fall back to
                       the server IP. An existing panel hostname
                       is kept on upgrade without asking. With a
                       known public hostname, success requires
                       verified Let's Encrypt; explicitly skipping
                       SSL is reported NOT complete.
  --non-interactive    Never prompt (for automation/cloud-init).
                       Without --hostname, a public system
                       hostname is adopted as the panel hostname
                       (DNS must point here, else exit 4 before
                       changing anything); with no public system
                       hostname the panel address falls back to
                       the server IP. Same exit-4 rule for a
                       --hostname whose DNS does not point here
                       yet, unless --skip-dns-check is given.
  --skip-dns-check     Continue even if the panel hostname DNS A
                       record does not point at this server yet
                       (automation where DNS is fixed during the
                       install). Let's Encrypt is still attempted
                       before completion and the install still only
                       succeeds if https://HOST:2087 verifies;
                       use --without-ssl to skip SSL entirely.
  --with-nginx         Install nginx (panel UI on 2087/2083, websites,
                       webmail/phpMyAdmin, app proxying). DEFAULT and
                       REQUIRED: --without-nginx is REFUSED with an
                       error and nothing is installed, because the
                       API binds 127.0.0.1 only and there would be
                       no usable panel or website server without it.
  --without-nginx, --no-nginx
                       Refused (see above). Untick it in a command
                       builder and the installer stops immediately
                       with a clear message instead of half-installing.
  --with-mariadb       Install MariaDB server (website databases,
                       phpMyAdmin target). This is the DEFAULT.
                       Alias: --with-mysql.
  --without-mariadb, --no-mariadb, --without-mysql, --no-mysql
                       Skip MariaDB packages and service. Website
                       database features and phpMyAdmin then have no
                       local database until you install one (or point
                       them at an external MySQL/MariaDB yourself).
                       Does not uninstall an existing MariaDB.
  --with-php           Install the base PHP-FPM + extensions (the
                       panel default PHP for websites/webmail/
                       phpMyAdmin/WP-CLI). This is the DEFAULT.
  --without-php, --no-php
                       Skip the base PHP-FPM packages and service
                       (extra versions via --with-php82/83/84 still
                       install if requested). PHP websites, webmail,
                       phpMyAdmin and WP-CLI will not work; phpMyAdmin
                       is skipped too because it needs PHP. Does not
                       uninstall an existing PHP.
  --with-ssl           Install Certbot + the nginx plugin for free
                       Let's Encrypt certificates. This is the
                       DEFAULT. (The panel itself always starts with
                       a self-signed cert until a domain cert is issued.)
  --without-ssl, --no-ssl
                       Skip Certbot. The panel keeps its self-signed
                       certificate (browser warning) and Let's Encrypt
                       issuance from the panel will fail until Certbot
                       is installed. Does not uninstall Certbot. When
                       a public panel/system hostname is known this
                       explicit skip is reported NOT complete (never
                       plain success), with the retry command.
  --with-phpmyadmin    Install phpMyAdmin at panel /phpmyadmin/
                       (Debian/Ubuntu; on EL and Debian 11 it is not
                       auto-installed — see docs/OS-SUPPORT.md).
                       This is the DEFAULT where supported.
  --without-phpmyadmin, --no-phpmyadmin
                       Skip the phpMyAdmin package and its config;
                       /phpmyadmin/ will 404. Does not uninstall an
                       existing phpMyAdmin.
  --with-filemanager   Enable the panel File Manager (built in, no
                       packages). This is the DEFAULT. Recorded as
                       LIRA_FEATURE_FILEMANAGER=1 in the env file.
  --without-filemanager, --no-filemanager
                       Record LIRA_FEATURE_FILEMANAGER=0; the API then
                       refuses every File Manager endpoint with a
                       clear "disabled by installer flag" error.
                       Files on disk are untouched (SFTP/SSH still work).
  --with-backups       Enable panel Backups (built in, no packages;
                       S3 upload still needs --with-rclone). DEFAULT.
                       Recorded as LIRA_FEATURE_BACKUPS=1.
  --without-backups, --no-backups
                       Record LIRA_FEATURE_BACKUPS=0; the API refuses
                       backup list/create/restore/delete and scheduled
                       backups do not run. Existing backup files are
                       kept on disk, untouched.
  --with-email         Install Postfix + Dovecot (IMAP/POP3) + OpenDKIM.
                       This is the DEFAULT.
  --no-email           Skip the mail server (no Postfix/Dovecot/OpenDKIM,
                       no mail firewall ports).
  --with-dns           Install + enable BIND9 DNS server and open
                       53/tcp+udp. This is the DEFAULT (rc8).
                       You must still delegate NS/glue records at your
                       registrar — see docs/INSTALL-VPS.md.
  --no-dns, --without-dns, --without-bind9, --no-bind9
                       Do not install BIND9 (opt out of the default).
  --with-ftp           Install vsftpd FTP server. This is the DEFAULT.
  --no-ftp             Skip vsftpd (no FTP firewall ports).
  --with-webmail       Install webmail (Open WebMail) packages (opt-in;
                       default OFF). Honest note: webmail usually
                       still needs database + vhost configuration by
                       hand afterwards — the installer does not claim
                       a working webmail out of the box.
  --no-webmail         Do not install webmail (the default).
  --with-docker        Install Docker (Debian/Ubuntu: docker.io +
                       compose; EL: Docker CE repo docker-ce +
                       compose plugin)
                       for the Docker page and Compose stacks
                       (opt-in; default OFF). Containers are managed
                       with no-new-privileges + capabilities dropped;
                       stack YAML is validated (no privileged/host
                       network/host bind mounts).
                       Note: Docker publishes container ports via its
                       own iptables rules, bypassing UFW — only map
                       ports you intend to expose.
  --no-docker          Do not install Docker (the default).
  --with-node          Install Node.js + npm from the distro packages
                       (opt-in; default OFF) for Node.js apps.
                       Honest note: the distro nodejs version can lag
                       upstream Node LTS — check node --version.
                       App ports stay on 127.0.0.1 behind nginx and
                       are NOT opened in the firewall.
  --no-node            Do not install Node.js (the default).
  --with-python        Install python3-venv + python3-pip for Python
                       apps. This is the DEFAULT.
  --no-python          Skip Python venv support (Python apps will
                       not run until you install it).
  --with-redis         Install Redis (redis-server on Debian/Ubuntu,
                       redis on EL; opt-in; default
                       OFF) for the object cache. Bound to
                       127.0.0.1 only; port 6379 is NOT opened in
                       the firewall. WordPress still needs an
                       object-cache plugin activated in wp-admin.
  --no-redis           Do not install Redis (the default).
  --with-rclone        Install rclone (opt-in; default OFF) for S3
                       backup uploads. Without it, uploading a
                       backup to a destination fails honestly.
  --no-rclone          Do not install rclone (the default).
  --with-rspamd        Install Rspamd spam filtering (opt-in). Writes
                       Postfix milter wiring note; enabling the milter
                       in main.cf is a manual tested step (a broken
                       milter can stop all mail).
  --no-rspamd          Do not install Rspamd (the default).
  --with-fail2ban      Install + enable Fail2ban (bans IPs after
                       repeated failed SSH/panel logins; sshd jail).
                       This is the DEFAULT (rc23).
  --without-fail2ban, --no-fail2ban
                       Do not install/enable Fail2ban.
  --with-clamav        Install ClamAV antivirus + daemon for the panel
                       malware scans. This is the DEFAULT (rc23).
                       Honest cost: signature DB download is large
                       and the ClamAV daemon uses roughly 1 GB RAM.
  --without-clamav, --no-clamav
                       Do not install ClamAV.
  --with-modsecurity   Install ModSecurity nginx module + OWASP CRS
                       (opt-in), config in DetectionOnly mode.
                       Blocking mode can break uploads — test first.
  --no-modsecurity     Do not install ModSecurity (the default).
  --with-php82         Install PHP 8.2-FPM + extensions (mysql, curl,
                       gd, mbstring, xml, zip, intl, bcmath, imagick
                       if available) for per-website PHP switching.
                       Repo by OS (never a wrong-OS repo): Ubuntu adds
                       the ondrej/php PPA, Debian adds packages.sury.org,
                       Alma/CentOS use Remi (php82-*). Third-party PHP
                       repos are a trust decision — review first.
  --no-php82           Do not install PHP 8.2 (the default).
  --with-php83         Install PHP 8.3-FPM + the same extensions.
                       Ubuntu 24.04 ships it; other OSes use the
                       OS-correct repo above. The base install already
                       includes a default PHP-FPM.
  --no-php83           Do not add versioned PHP 8.3 packages (default).
  --with-php84         Install PHP 8.4-FPM + the same extensions.
                       Same OS-correct third-party repo warning as
                       --with-php82 where the distro lacks 8.4.
  --no-php84           Do not install PHP 8.4 (the default).
  --with-apache        Install Apache (apache2/httpd) + php-fpm proxy
                       (proxy, proxy_fcgi, setenvif) and write an
                       EXAMPLE vhost template. Honest limits: nginx
                       stays the live web server on port 80; Apache
                       is left STOPPED and DISABLED so it cannot
                       steal port 80, no Apache site is enabled, and
                       no ports are changed automatically. Switching
                       a site to Apache is a manual, planned step
                       (port 80 conflict — see docs/INSTALL-VPS.md).
  --no-apache          Do not install Apache (the default).
  --with-openlitespeed Record that you want OpenLiteSpeed and print the
                       manual install instructions. The installer
                       does NOT install OpenLiteSpeed itself (it
                       needs LiteSpeed's own repo) and does not
                       pretend otherwise; the panel web-server page
                       reports it as not installed until the real
                       binary exists. nginx is left untouched.
  --no-openlitespeed   Do not record OpenLiteSpeed (the default).
  --with-postgres      Install PostgreSQL (distro package) and use it
                       as the panel state store (opt-in; default OFF,
                       JSON state file otherwise). Creates database
                       and role "lirapanel" on 127.0.0.1:5432 with a
                       generated password stored ONLY in
                       /etc/lirapanel/lirapanel.env (0600) inside
                       DATABASE_URL — never printed, not even in
                       --dry-run. Port 5432 is NOT opened in the firewall.
                       The API runs its store migration on first
                       start. An existing DATABASE_URL is preserved
                       and never overwritten. See docs/POSTGRES-STORE.md.
  --no-postgres        Stop using PostgreSQL (removes DATABASE_URL from
                       the env file; the database itself is KEPT).
                       Panel falls back to the JSON state file.
  --with-mtls          Enforce mutual TLS for remote agents (opt-in;
                       default OFF). Generates a CA + server
                       certificate in /etc/lirapanel/certs (openssl)
                       ONLY if absent — an existing CA is never
                       overwritten on upgrade — sets
                       LIRA_MTLS_ENABLED=1, LIRA_MTLS_ADDR=:8443,
                       LIRA_TLS_CERT/LIRA_TLS_KEY/LIRA_CA_CERT, and
                       opens 8443/tcp in UFW. The API then serves a
                       separate :8443 listener that requires a
                       client certificate signed by that CA whose CN
                       matches the registered server (8443 opened in
                       ufw/firewalld). Enrollment
                       steps are printed at the end. See
                       docs/MTLS-REMOTE-AGENTS.md.
  --with-ruby          Install Ruby (distro ruby + bundler) for Ruby presets
                       (puma / ruby app.rb). Default OFF.
  --no-ruby            Do not install Ruby (the default).
  --with-golang        Install Go (golang-go/golang) for Go app presets.
                       Default OFF. Prebuilt ./app binaries need no Go.
  --no-golang          Do not install Go (the default).
  --with-bun           Record that you want Bun + print manual install
                       steps (no distro package; never auto-installed
                       from a third-party script). Default OFF.
  --no-bun             Do not record Bun (the default).
  --no-mtls            Disable the mTLS listener (LIRA_MTLS_ENABLED=0;
                       certificates in /etc/lirapanel/certs are KEPT).
  --help, -h           Show this help and exit.

Every feature has --with-<feature> and --without-<feature> flags
(the panel Platform > Install Command builder generates them).
What it installs: nginx (required), PHP-FPM, MariaDB, Certbot +
phpMyAdmin, File Manager + Backups (built in) — each core piece can
be turned off with its --without- flag above except nginx, which is
refused — plus firewall
(ufw on Debian/Ubuntu, firewalld on Alma/CentOS), Fail2ban
+ ClamAV (both default ON since rc23),
the LiraPanel API (127.0.0.1:8090) and agent (127.0.0.1:8091), and the
panel web UI behind nginx: HTTPS admin on port 2087, HTTPS
user/reseller on port 2083 (self-signed cert until a panel domain +
Let's Encrypt cert is issued), plain HTTP 8080 redirecting to 2087,
and a 127.0.0.1-only internal webmail bridge on 8081 (never opened
in the firewall). By default also Postfix +
Dovecot + OpenDKIM (email), vsftpd (FTP) and BIND9 (DNS, port 53
tcp+udp; --without-dns opts out); webmail only with
--with-webmail, Docker only with --with-docker,
Node.js only with --with-node, Redis only with --with-redis, rclone only with
--with-rclone; Python venv support is on by default (--no-python skips it).
Extra PHP versions only with --with-php82/--with-php83/--with-php84
(OS-correct repo: ondrej PPA on Ubuntu, sury on Debian, Remi on EL),
Apache only with --with-apache (left
stopped, template only), OpenLiteSpeed is never auto-installed
(--with-openlitespeed records the flag + prints manual steps).
PostgreSQL state store only with --with-postgres (DATABASE_URL in the
0600 env file, password never printed, 5432 not opened); mTLS agent
listener only with --with-mtls (CA/server certs in /etc/lirapanel/certs,
8443/tcp opened, existing CA never overwritten).
Safe to re-run (upgrade/repair, incl. rc4 -> rc5 user dashboard; preserves state/password/sites).
Upgrading rc1 (VeloPanel): state/config/certs/secret.key are backed up
first, then copied from /var/lib/velopanel + /etc/velopanel to the
lirapanel paths, VELO_* env keys are rewritten to LIRA_*, and the old
directories are kept for rollback. Admin password, DATABASE_URL and
certificates are preserved. See docs/UPGRADE-v1.0.0-rc1-to-v1.0.0-rc2.md.
Upgrading rc2 -> rc3: an existing /var/lib/lirapanel/state.json means the admin password is
NOT regenerated, and websites/accounts/mailboxes/zones are preserved.
State, /etc/lirapanel/lirapanel.env values (incl. DATABASE_URL and the
LIRA_MTLS_*/LIRA_TLS_*/LIRA_CA_CERT vars), secret.key and any existing
/etc/lirapanel/certs are backed up first and preserved; new LIRA_* vars
are added without overwriting existing values, and omitting
--with-postgres/--with-mtls on upgrade does not disable a store/listener
that is already configured. See docs/UPGRADE-v1.0.0-rc21-to-v1.0.0.md
(rc1 -> rc2 history: docs/UPGRADE-v1.0.0-rc1-to-v1.0.0-rc2.md).

Install log: /var/log/lirapanel-install.log
EOF
}

while [ "$#" -gt 0 ]; do
  arg="$1"; shift
  case "$arg" in
    --dry-run) DRY_RUN=1 ;;
    --force) FORCE=1 ;;
    --os-info) OS_INFO=1 ;;
    --admin-email=*) ADMIN_EMAIL="${arg#--admin-email=}"; ADMIN_EMAIL_SET=1 ;;
    --hostname=*|--panel-hostname=*) PANEL_HOSTNAME_INPUT="${arg#*=}"; PANEL_HOSTNAME_SET=1 ;;
    --hostname|--panel-hostname)
      if [ "$#" -lt 1 ] || [ -z "$1" ]; then
        echo "ERROR: $arg needs a value, e.g. $arg panel.example.com" >&2; exit 2
      fi
      PANEL_HOSTNAME_INPUT="$1"; PANEL_HOSTNAME_SET=1; shift ;;
    --non-interactive) NONINTERACTIVE=1 ;;
    --skip-dns-check) SKIP_DNS_CHECK=1 ;;
    --with-nginx) WITH_NGINX=1 ;;
    --no-nginx|--without-nginx) WITH_NGINX=0 ;;
    --with-mariadb|--with-mysql) WITH_MARIADB=1 ;;
    --no-mariadb|--without-mariadb|--no-mysql|--without-mysql) WITH_MARIADB=0 ;;
    --with-php) WITH_PHP=1 ;;
    --no-php|--without-php) WITH_PHP=0 ;;
    --with-ssl) WITH_SSL=1 ;;
    --no-ssl|--without-ssl) WITH_SSL=0 ;;
    --with-phpmyadmin) WITH_PHPMYADMIN=1 ;;
    --no-phpmyadmin|--without-phpmyadmin) WITH_PHPMYADMIN=0 ;;
    --with-filemanager) WITH_FILEMANAGER=1 ;;
    --no-filemanager|--without-filemanager) WITH_FILEMANAGER=0 ;;
    --with-backups) WITH_BACKUPS=1 ;;
    --no-backups|--without-backups) WITH_BACKUPS=0 ;;
    --with-email) WITH_EMAIL=1 ;;
    --no-email|--without-email) WITH_EMAIL=0 ;;
    --with-dns) WITH_DNS=1 ;;
    --no-dns|--without-dns|--no-bind9|--without-bind9) WITH_DNS=0 ;;
    --with-ftp) WITH_FTP=1 ;;
    --no-ftp|--without-ftp) WITH_FTP=0 ;;
    --with-webmail) WITH_WEBMAIL=1 ;;
    --no-webmail|--without-webmail) WITH_WEBMAIL=0 ;;
    --with-docker) WITH_DOCKER=1 ;;
    --no-docker|--without-docker) WITH_DOCKER=0 ;;
    --with-node) WITH_NODE=1 ;;
    --no-node|--without-node) WITH_NODE=0 ;;
    --with-python) WITH_PYTHON=1 ;;
    --no-python|--without-python) WITH_PYTHON=0 ;;
    --with-redis) WITH_REDIS=1 ;;
    --no-redis|--without-redis) WITH_REDIS=0 ;;
    --with-rclone) WITH_RCLONE=1 ;;
    --no-rclone|--without-rclone) WITH_RCLONE=0 ;;
    --with-rspamd) WITH_RSPAMD=1 ;;
    --no-rspamd|--without-rspamd) WITH_RSPAMD=0 ;;
    --with-fail2ban) WITH_FAIL2BAN=1 ;;
    --no-fail2ban|--without-fail2ban) WITH_FAIL2BAN=0 ;;
    --with-clamav) WITH_CLAMAV=1 ;;
    --no-clamav|--without-clamav) WITH_CLAMAV=0 ;;
    --with-modsecurity) WITH_MODSECURITY=1 ;;
    --no-modsecurity|--without-modsecurity) WITH_MODSECURITY=0 ;;
    --with-php82) WITH_PHP82=1 ;;
    --no-php82|--without-php82) WITH_PHP82=0 ;;
    --with-php83) WITH_PHP83=1 ;;
    --no-php83|--without-php83) WITH_PHP83=0 ;;
    --with-php84) WITH_PHP84=1 ;;
    --no-php84|--without-php84) WITH_PHP84=0 ;;
    --with-apache) WITH_APACHE=1 ;;
    --no-apache|--without-apache) WITH_APACHE=0 ;;
    --with-openlitespeed) WITH_OPENLITESPEED=1 ;;
    --no-openlitespeed|--without-openlitespeed) WITH_OPENLITESPEED=0 ;;
    --with-ruby) WITH_RUBY=1 ;;
    --no-ruby|--without-ruby) WITH_RUBY=0 ;;
    --with-golang) WITH_GOLANG=1 ;;
    --no-golang|--without-golang) WITH_GOLANG=0 ;;
    --with-bun) WITH_BUN=1 ;;
    --no-bun|--without-bun) WITH_BUN=0 ;;
    --with-postgres) WITH_POSTGRES=1; POSTGRES_FLAG_SET=1 ;;
    --no-postgres|--without-postgres) WITH_POSTGRES=0; POSTGRES_FLAG_SET=1 ;;
    --with-mtls) WITH_MTLS=1; MTLS_FLAG_SET=1 ;;
    --no-mtls|--without-mtls) WITH_MTLS=0; MTLS_FLAG_SET=1 ;;
    --help|-h) usage; exit 0 ;;
    *) echo "Unknown option: $arg" >&2; echo "Try: bash install.sh --help" >&2; exit 2 ;;
  esac
done

# nginx is not optional: refuse early, before changing anything
# (also in --dry-run, so command-builder previews show the refusal).
if [ "$WITH_NGINX" != "1" ]; then
  echo "ERROR: --without-nginx is not supported. nginx is required:" >&2
  echo "  the panel UI (2087/2083), websites, webmail/phpMyAdmin and" >&2
  echo "  app proxying are all served by nginx, and the LiraPanel API" >&2
  echo "  binds 127.0.0.1 only — without nginx there is no usable panel." >&2
  echo "  Re-run without --without-nginx (nginx is on by default)." >&2
  echo "  Nothing was installed or changed." >&2
  exit 2
fi

case "$ADMIN_EMAIL" in
  *@*.*) : ;;
  *) echo "Invalid --admin-email value: $ADMIN_EMAIL" >&2; exit 2 ;;
esac

# --- OS detection + mapping (v1.1.0 multi-OS) --------------------------------
# Detected from /etc/os-release (ID + VERSION_ID), parsed — never sourced,
# so a mocked file cannot execute code. LIRAPANEL_OS_RELEASE_FILE overrides
# the path for the mocked-OS tests (tests/os-matrix-test.sh); it is not a
# supported way to fake an OS on a real server.
#
# Support levels (honest, see docs/OS-SUPPORT.md):
#   proven  Ubuntu 24.04 — live-installed and acceptance-tested.
#   code    code-supported + dry-run/mocked tests; VM validation pending.
#   eol     CentOS 8 — end-of-life; vault.centos.org repos, warning shown.
#   future  Ubuntu 26.04 — best effort until it is released/tested.
OS_RELEASE_FILE="${LIRAPANEL_OS_RELEASE_FILE:-/etc/os-release}"
os_release_value() {
  # os_release_value KEY — print the unquoted value, or nothing.
  [ -r "$OS_RELEASE_FILE" ] || return 0
  sed -n "s/^$1=//p" "$OS_RELEASE_FILE" | tail -n 1 | sed -e 's/^"//' -e 's/"$//' -e "s/^'//" -e "s/'\$//"
}
OS_ID="$(os_release_value ID | tr '[:upper:]' '[:lower:]')"
OS_VERSION_ID="$(os_release_value VERSION_ID)"
OS_PRETTY="$(os_release_value PRETTY_NAME)"
OS_CODENAME="$(os_release_value VERSION_CODENAME)"
[ -n "$OS_ID" ] || OS_ID="unknown"
[ -n "$OS_PRETTY" ] || OS_PRETTY="unknown"
OS_MAJOR="${OS_VERSION_ID%%.*}"

OS_FAMILY="unknown"
case "$OS_ID" in
  ubuntu|debian) OS_FAMILY="debian" ;;
  almalinux|centos|rocky|rhel) OS_FAMILY="el" ;;
esac

OS_SUPPORTED=0
OS_SUPPORT_LEVEL="unsupported"
OS_LABEL="$OS_PRETTY"
case "$OS_ID:$OS_VERSION_ID" in
  ubuntu:24.04) OS_SUPPORTED=1; OS_SUPPORT_LEVEL="proven"; OS_LABEL="Ubuntu 24.04" ;;
  ubuntu:22.04) OS_SUPPORTED=1; OS_SUPPORT_LEVEL="code";   OS_LABEL="Ubuntu 22.04" ;;
  ubuntu:26.04) OS_SUPPORTED=1; OS_SUPPORT_LEVEL="future"; OS_LABEL="Ubuntu 26.04" ;;
  debian:11|debian:12|debian:13)
    OS_SUPPORTED=1; OS_SUPPORT_LEVEL="code"; OS_LABEL="Debian $OS_MAJOR" ;;
  almalinux:8*|almalinux:9*)
    OS_SUPPORTED=1; OS_SUPPORT_LEVEL="code"; OS_LABEL="AlmaLinux $OS_MAJOR" ;;
  centos:8*)
    OS_SUPPORTED=1; OS_SUPPORT_LEVEL="eol"; OS_LABEL="CentOS 8 (EOL)" ;;
  centos:9*)
    OS_SUPPORTED=1; OS_SUPPORT_LEVEL="code"; OS_LABEL="CentOS Stream 9" ;;
esac
# Debian point releases report VERSION_ID="12" (no minor); Alma/CentOS
# report "9.4"-style. The case patterns above cover both shapes.

# Per-family mapping: package manager, firewall, web user, service unit
# names, config paths. Everything OS-dependent below reads these vars —
# never hardcode a Debian name in a shared code path.
if [ "$OS_FAMILY" = "el" ]; then
  PKG_MANAGER="dnf"
  FIREWALL_TOOL="firewalld"
  WEB_USER="nginx"; WEB_GROUP="nginx"
  BIND_UNIT="named"; BIND_USER="named"
  BIND_CONF_FILE="/etc/named.conf"
  REDIS_UNIT="redis"
  if [ "$OS_MAJOR" = "8" ]; then REDIS_CONF="/etc/redis.conf"; else REDIS_CONF="/etc/redis/redis.conf"; fi
  CLAMAV_UNIT="clamd@scan"; CLAMAV_FRESHCLAM_UNIT="clamav-freshclam"
  APACHE_UNIT="httpd"; APACHE_CONF_DIR="/etc/httpd/conf.d"
  VSFTPD_CONF="/etc/vsftpd/vsftpd.conf"
  NGINX_VHOST_DIR="/etc/nginx/conf.d"
  PHP_DEFAULT_HINT="8.3"
  REPO_PLAN="EPEL + Remi (PHP); Docker CE repo only with --with-docker"
  MAC_PLAN="SELinux: booleans + port/file contexts (never silently disabled)"
else
  # Debian family — also the fallback mapping for an unknown OS forced
  # with --force only when the family is recognisable (checked below).
  PKG_MANAGER="apt"
  FIREWALL_TOOL="ufw"
  WEB_USER="www-data"; WEB_GROUP="www-data"
  BIND_UNIT="bind9"; BIND_USER="bind"
  BIND_CONF_FILE="/etc/bind/named.conf.local"
  REDIS_UNIT="redis-server"; REDIS_CONF="/etc/redis/redis.conf"
  CLAMAV_UNIT="clamav-daemon"; CLAMAV_FRESHCLAM_UNIT="clamav-freshclam"
  APACHE_UNIT="apache2"; APACHE_CONF_DIR="/etc/apache2/sites-available"
  VSFTPD_CONF="/etc/vsftpd.conf"
  NGINX_VHOST_DIR="/etc/nginx/sites-available"
  case "$OS_ID:$OS_VERSION_ID" in
    ubuntu:22.04) PHP_DEFAULT_HINT="8.1" ;;
    ubuntu:26.04) PHP_DEFAULT_HINT="distro-default" ;;
    debian:11)    PHP_DEFAULT_HINT="8.2" ;;
    debian:12)    PHP_DEFAULT_HINT="8.2" ;;
    debian:13)    PHP_DEFAULT_HINT="8.4" ;;
    *)            PHP_DEFAULT_HINT="8.3" ;;
  esac
  if [ "$OS_ID" = "debian" ]; then
    REPO_PLAN="distro repos; packages.sury.org only for extra PHP/Debian 11 default PHP"
  else
    REPO_PLAN="distro repos; ondrej/php PPA only for --with-php82/--with-php84"
  fi
  MAC_PLAN="AppArmor: distro profiles left enforcing; status reported, never weakened silently"
fi
if [ "$OS_ID" = "centos" ] && [ "$OS_MAJOR" = "8" ]; then
  REPO_PLAN="vault.centos.org (CentOS 8 EOL) + EPEL archive + Remi"
fi

# PHP naming per family. Debian/Ubuntu: php8.3-fpm, /run/php/php8.3-fpm.sock,
# /etc/php/8.3/fpm/pool.d. EL (Remi SCL): php83-php-fpm,
# /var/opt/remi/php83/run/php-fpm/www.sock, /etc/opt/remi/php83/php-fpm.d.
# The installer also creates /etc/php/<v> + socket compatibility symlinks
# on EL so the panel's version scan keeps one layout (see packages step).
php_service_name() { # $1 = 8.3
  if [ "$OS_FAMILY" = "el" ]; then printf 'php%s-php-fpm' "$(printf '%s' "$1" | tr -d .)"; else printf 'php%s-fpm' "$1"; fi
}
php_socket_path() { # $1 = 8.3
  if [ "$OS_FAMILY" = "el" ]; then printf '/var/opt/remi/php%s/run/php-fpm/www.sock' "$(printf '%s' "$1" | tr -d .)"; else printf '/run/php/php%s-fpm.sock' "$1"; fi
}
php_pool_dir() { # $1 = 8.3
  if [ "$OS_FAMILY" = "el" ]; then printf '/etc/opt/remi/php%s/php-fpm.d' "$(printf '%s' "$1" | tr -d .)"; else printf '/etc/php/%s/fpm/pool.d' "$1"; fi
}

print_os_info() {
  printf 'os_id=%s\n' "$OS_ID"
  printf 'os_version_id=%s\n' "$OS_VERSION_ID"
  printf 'os_label=%s\n' "$OS_LABEL"
  printf 'os_pretty=%s\n' "$OS_PRETTY"
  printf 'family=%s\n' "$OS_FAMILY"
  printf 'supported=%s\n' "$OS_SUPPORTED"
  printf 'support_level=%s\n' "$OS_SUPPORT_LEVEL"
  printf 'package_manager=%s\n' "$PKG_MANAGER"
  printf 'firewall=%s\n' "$FIREWALL_TOOL"
  printf 'web_user=%s\n' "$WEB_USER"
  printf 'bind_unit=%s\n' "$BIND_UNIT"
  printf 'bind_conf=%s\n' "$BIND_CONF_FILE"
  printf 'redis_unit=%s\n' "$REDIS_UNIT"
  printf 'clamav_unit=%s\n' "$CLAMAV_UNIT"
  printf 'apache_unit=%s\n' "$APACHE_UNIT"
  printf 'mariadb_unit=mariadb\n'
  printf 'nginx_vhost_dir=%s\n' "$NGINX_VHOST_DIR"
  printf 'vsftpd_conf=%s\n' "$VSFTPD_CONF"
  printf 'php_default=%s\n' "$PHP_DEFAULT_HINT"
  printf 'php83_service=%s\n' "$(php_service_name 8.3)"
  printf 'php83_socket=%s\n' "$(php_socket_path 8.3)"
  printf 'php83_pool_dir=%s\n' "$(php_pool_dir 8.3)"
  printf 'repos=%s\n' "$REPO_PLAN"
  printf 'mac=%s\n' "$MAC_PLAN"
}
if [ "$OS_INFO" = "1" ]; then
  print_os_info
  if [ "$OS_SUPPORTED" != "1" ]; then
    printf 'error=unsupported OS: %s. Supported: AlmaLinux 8/9, CentOS 8 (EOL)/Stream 9, Ubuntu 22.04/24.04/26.04, Debian 11/12/13.\n' "$OS_PRETTY" >&2
    exit 3
  fi
  exit 0
fi

# --- Paths -------------------------------------------------------------------
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RELEASE_DIR="${LIRAPANEL_RELEASE_DIR:-$SCRIPT_DIR}"
LOG_FILE="/var/log/lirapanel-install.log"
INSTALL_PREFIX="/opt/lirapanel"
STATE_DIR="/var/lib/lirapanel"
STATE_FILE="$STATE_DIR/state.json"
BACKUP_DIR="$STATE_DIR/backups"
CONFIG_DIR="/etc/lirapanel"
ENV_FILE="$CONFIG_DIR/lirapanel.env"
CERT_DIR="$CONFIG_DIR/certs"
AGENT_TOKEN_FILE="$CONFIG_DIR/agent.token"
WEB_ROOT="/var/www"
# Debian/Ubuntu: sites-available + sites-enabled symlink (unchanged).
# EL nginx only includes conf.d/*.conf, so both point at conf.d and the
# panel vhost is written there directly as lirapanel-panel.conf.
if [ "$OS_FAMILY" = "el" ]; then
  NGINX_AVAILABLE="/etc/nginx/conf.d"
  NGINX_ENABLED="/etc/nginx/conf.d"
else
  NGINX_AVAILABLE="/etc/nginx/sites-available"
  NGINX_ENABLED="/etc/nginx/sites-enabled"
fi
# rc1 (VeloPanel) paths, for migration only. Old dirs are kept after
# migration as a rollback copy; nothing is deleted from them.
OLD_INSTALL_PREFIX="/opt/velopanel"
OLD_STATE_DIR="/var/lib/velopanel"
OLD_CONFIG_DIR="/etc/velopanel"
OLD_ENV_FILE="$OLD_CONFIG_DIR/velopanel.env"

# Service paths (backend env vars). Defaults below; on upgrade an
# existing value in $ENV_FILE wins, so custom paths survive re-runs.
LIRA_MAIL_ROOT="/var/mail/lirapanel"
LIRA_POSTFIX_DIR="/etc/postfix/lirapanel"
LIRA_DOVECOT_DIR="/etc/dovecot/lirapanel"
LIRA_OPENDKIM_DIR="/etc/opendkim"
if [ "$OS_FAMILY" = "el" ]; then
  LIRA_BIND_DIR="/var/named/lirapanel"
else
  LIRA_BIND_DIR="/etc/bind/lirapanel"
fi
LIRA_VSFTPD_DIR="/etc/vsftpd/lirapanel"
LIRA_SSH_AUTHORIZED_KEYS="/root/.ssh/authorized_keys"
# v0.8.0 paths: Node/Python apps, app systemd units, plugins, FastCGI cache.
LIRA_APP_ROOT="/var/www/lirapanel-apps"
LIRA_SYSTEMD_DIR="/etc/systemd/system"
LIRA_PLUGIN_DIR="/var/lib/lirapanel/plugins"
LIRA_FASTCGI_CACHE_DIR="/var/cache/nginx/lirapanel-fastcgi"
# v0.8.0: root under which every installed PHP version lives
# (/etc/php/8.2, /etc/php/8.3, ...). The panel scans this directory to
# list switchable PHP versions; an existing env value wins on upgrade.
LIRA_PHP_ETC_ROOT="/etc/php"
# v0.9.0 mTLS paths/address. Defaults below; existing env values win.
LIRA_MTLS_ADDR=":8443"
LIRA_TLS_CERT="$CERT_DIR/server.crt"
LIRA_TLS_KEY="$CERT_DIR/server.key"
LIRA_CA_CERT="$CERT_DIR/ca.crt"
LIRA_CA_KEY="$CERT_DIR/ca.key"

# Read a value from the existing env file, if any (never printed).
# Defined early so upgrade-preserved LIRA_* paths apply everywhere below.
env_value() {
  # New env file wins; then the rc1 env file (VELO_*/VELOPANEL_* keys
  # map to LIRA_*/LIRAPANEL_*), so an rc1 install's preserved choices
  # are known before migration runs. Values are never printed.
  local key="$1" val="" old_key=""
  case "$key" in
    LIRAPANEL_*) old_key="VELOPANEL_${key#LIRAPANEL_}" ;;
    LIRA_*) old_key="VELO_${key#LIRA_}" ;;
  esac
  if [ -f "$ENV_FILE" ]; then
    val="$(sed -n "s/^${key}=//p" "$ENV_FILE" | tail -n 1)"
    if [ -z "$val" ] && [ -n "$old_key" ]; then
      val="$(sed -n "s/^${old_key}=//p" "$ENV_FILE" | tail -n 1)"
    fi
  fi
  if [ -z "$val" ] && [ -f "$OLD_ENV_FILE" ]; then
    val="$(sed -n "s/^${key}=//p" "$OLD_ENV_FILE" | tail -n 1)"
    if [ -z "$val" ] && [ -n "$old_key" ]; then
      val="$(sed -n "s/^${old_key}=//p" "$OLD_ENV_FILE" | tail -n 1)"
    fi
  fi
  # Core panel paths move with the rename; data paths (mail, zones,
  # apps under /var/www, ...) intentionally do NOT — existing data
  # stays where rc1 put it.
  case "$val" in
    /opt/velopanel|/opt/velopanel/*) val="/opt/lirapanel${val#/opt/velopanel}" ;;
    /etc/velopanel|/etc/velopanel/*) val="/etc/lirapanel${val#/etc/velopanel}" ;;
    /var/lib/velopanel|/var/lib/velopanel/*) val="/var/lib/lirapanel${val#/var/lib/velopanel}" ;;
  esac
  printf '%s' "$val"
}
for _k in LIRA_MAIL_ROOT LIRA_POSTFIX_DIR LIRA_DOVECOT_DIR LIRA_OPENDKIM_DIR \
          LIRA_BIND_DIR LIRA_VSFTPD_DIR LIRA_SSH_AUTHORIZED_KEYS \
          LIRA_APP_ROOT LIRA_SYSTEMD_DIR LIRA_PLUGIN_DIR LIRA_FASTCGI_CACHE_DIR \
          LIRA_PHP_ETC_ROOT LIRA_MTLS_ADDR LIRA_TLS_CERT LIRA_TLS_KEY LIRA_CA_CERT; do
  _v="$(env_value "$_k")"
  if [ -n "$_v" ]; then
    printf -v "$_k" '%s' "$_v"
  fi
done
unset _k _v

# Recorded web-server choices (v0.8.0). The flags above decide what THIS
# run installs; the recorded values written back to the env file also
# remember an earlier --with-apache / --with-openlitespeed run, so a
# later upgrade without the flag does not silently forget (or remove)
# them. Nothing is uninstalled by omitting a flag.
RECORDED_APACHE="$WITH_APACHE"
RECORDED_OPENLITESPEED="$WITH_OPENLITESPEED"
if [ "$(env_value LIRA_WITH_APACHE)" = "1" ]; then RECORDED_APACHE=1; fi
if [ "$(env_value LIRA_WITH_OPENLITESPEED)" = "1" ]; then RECORDED_OPENLITESPEED=1; fi

# Recorded v0.9.0 choices. An existing DATABASE_URL means the PostgreSQL
# store is already in use; LIRA_MTLS_ENABLED=1 means the mTLS listener
# is already configured. Omitting the flag on upgrade keeps both;
# explicit --no-postgres / --no-mtls turns them off (data/certs kept).
# The existing DATABASE_URL value itself is never printed anywhere.
EXISTING_DATABASE_URL="$(env_value DATABASE_URL)"
RECORDED_POSTGRES="$WITH_POSTGRES"
if [ "$POSTGRES_FLAG_SET" != "1" ] && [ -n "$EXISTING_DATABASE_URL" ]; then
  RECORDED_POSTGRES=1
fi
RECORDED_MTLS="$WITH_MTLS"
if [ "$MTLS_FLAG_SET" != "1" ] && [ "$(env_value LIRA_MTLS_ENABLED)" = "1" ]; then
  RECORDED_MTLS=1
fi

# Mail name for Postfix/Dovecot (preseeded so apt never prompts).
# LIRAPANEL_SYSTEM_HOSTNAME_OVERRIDE replaces detection for the
# mocked tests only (same spirit as LIRAPANEL_OS_RELEASE_FILE /
# LIRAPANEL_PANEL_DNS_IPS_OVERRIDE); set-but-empty simulates a server
# with no usable system hostname. It is not a supported way to fake
# a hostname on a real server — the DNS preflight still gates SSL.
if [ "${LIRAPANEL_SYSTEM_HOSTNAME_OVERRIDE+x}" = "x" ]; then
  MAILNAME="$LIRAPANEL_SYSTEM_HOSTNAME_OVERRIDE"
else
  MAILNAME="$(hostname -f 2>/dev/null || hostname 2>/dev/null || echo localhost)"
fi
[ -n "$MAILNAME" ] || MAILNAME="localhost"
case "$MAILNAME" in
  *.*) : ;;
  *) MAILNAME="${MAILNAME}.localdomain" ;;
esac

say()  { printf '%s\n' "$*"; }
warn() { printf 'WARNING: %s\n' "$*" >&2; }
step() { printf '\n==> %s\n' "$*"; }
# --- Panel hostname (v1.2.0) ---------------------------------------------------
# Order: --hostname flag > existing panel hostname (upgrade, kept
# without asking) > interactive prompt on /dev/tty (terminal installs
# only; reading /dev/tty, not stdin, so `curl ... | bash` still works;
# Enter adopts the public system hostname when there is one, typing
# "skip" is the explicit IP-fallback choice) > non-interactive
# adoption of the public system hostname > fallback to the server IP
# (only when no public system hostname is known). The chosen FQDN is
# stored as panel_hostname (env LIRA_PANEL_HOSTNAME, applied by the
# API on start), its nginx vhost is written below and free Let's
# Encrypt SSL is required for it. An IP fallback is only used for
# the final-box URLs — it is never stored as panel_hostname.
have_tty() {
  # [ -r /dev/tty ] is not enough: the device node is readable even
  # with no controlling terminal (setsid/cron/cloud-init), where
  # opening it fails. Actually open it (in a subshell) to know.
  ( exec 9<>/dev/tty ) 2>/dev/null
}
normalize_panel_hostname() {
  local h="$1"
  h="$(printf '%s' "$h" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' | tr '[:upper:]' '[:lower:]')"
  h="${h#https://}"; h="${h#http://}"
  h="${h%%/*}"; h="${h%%:*}"; h="${h%.}"
  printf '%s' "$h"
}
valid_ipv4() {
  local ip="$1" a b c d rest
  printf '%s' "$ip" | grep -Eq '^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}$' || return 1
  IFS=. read -r a b c d rest <<EOF_IP
$ip
EOF_IP
  [ -z "${rest:-}" ] || return 1
  for _oct in "$a" "$b" "$c" "$d"; do
    [ "$_oct" -le 255 ] 2>/dev/null || return 1
  done
  unset _oct
  return 0
}
valid_panel_hostname() {
  local h="$1" tld=""
  [ -n "$h" ] && [ "${#h}" -le 253 ] || return 1
  printf '%s' "$h" | grep -Eq '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$' || return 1
  tld="${h##*.}"
  printf '%s' "$tld" | grep -Eq '^[a-z]{2,}$'
}
reserved_panel_hostname() {
  case "$1" in
    localhost|*.localhost|*.local|*.localdomain|*.example|*.invalid|*.test|*.internal|*.lan|*.home|*.corp|*.intranet|example.com|example.net|example.org) return 0 ;;
    *) return 1 ;;
  esac
}
# system_panel_hostname_candidate: print the system hostname
# (MAILNAME, captured before any --hostname/prompt overwrite) when
# it is a valid PUBLIC FQDN — i.e. a name Let's Encrypt could issue
# for and the name a user will naturally open in the browser. A
# short hostname (MAILNAME gets .localdomain appended), a reserved/
# local name, or an IP is not a candidate.
system_panel_hostname_candidate() {
  local cand=""
  cand="$(normalize_panel_hostname "$MAILNAME")"
  if valid_panel_hostname "$cand" && ! reserved_panel_hostname "$cand"; then
    printf '%s' "$cand"
  fi
}
# known_public_panel_hostname: print the public hostname this
# install is answerable for — the chosen panel hostname, else the
# system-hostname candidate (known even when the user explicitly
# skipped it at the prompt). Empty when none is known, or when the
# chosen hostname is reserved/local (Let's Encrypt cannot issue
# for it, so it is never held to the verified-SSL success gate).
known_public_panel_hostname() {
  if [ -n "$INSTALL_PANEL_HOSTNAME" ]; then
    if valid_panel_hostname "$INSTALL_PANEL_HOSTNAME" && \
       ! reserved_panel_hostname "$INSTALL_PANEL_HOSTNAME"; then
      printf '%s' "$INSTALL_PANEL_HOSTNAME"
    fi
  elif [ -n "$SYSTEM_PANEL_HOSTNAME_CANDIDATE" ]; then
    printf '%s' "$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
  fi
}
# panel_ssl_explicitly_waived: the user said no to SSL in so many
# words (--without-ssl, "s" at the DNS preflight, or skip/IP at
# the hostname prompt). A waiver lets the install finish (exit 0)
# but the final box still says NOT complete when a public hostname
# is known — never plain self-signed success.
panel_ssl_explicitly_waived() {
  [ "$WITH_SSL" != "1" ] || [ "$PANEL_SSL_SKIPPED" = "1" ] || \
    [ "$PANEL_SSL_WAIVED" = "1" ]
}
existing_panel_hostname() {
  local cand=""
  if [ -f "$STATE_FILE" ]; then
    cand="$(sed -n 's/.*"panel_hostname"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$STATE_FILE" 2>/dev/null | head -n 1)"
    cand="$(normalize_panel_hostname "$cand")"
    if valid_panel_hostname "$cand"; then printf '%s' "$cand"; return 0; fi
  fi
  cand="$(normalize_panel_hostname "$(env_value LIRA_PANEL_HOSTNAME)")"
  if valid_panel_hostname "$cand"; then printf '%s' "$cand"; fi
}
detect_server_ip() {
  local ip=""
  if command -v hostname >/dev/null 2>&1; then
    ip="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
  fi
  if valid_ipv4 "$ip"; then printf '%s' "$ip"; fi
}
panel_hostname_fallback() {
  local ip=""
  ip="$(detect_server_ip)"
  if [ -n "$ip" ]; then
    PANEL_DISPLAY_HOST="$ip"; PANEL_HOSTNAME_SOURCE="fallback-ip"
  elif valid_panel_hostname "$MAILNAME"; then
    PANEL_DISPLAY_HOST="$MAILNAME"; PANEL_HOSTNAME_SOURCE="fallback-hostname"
  else
    PANEL_DISPLAY_HOST="localhost"; PANEL_HOSTNAME_SOURCE="fallback-hostname"
  fi
}
# --- Panel hostname DNS / SSL gate -------------------------------------------
# panel_server_ips: this server's IPv4 addresses (interface addresses
# plus the public IP, for NAT/floating-IP setups where the public IP
# is not on an interface). Test hooks (mocked tests only, same spirit
# as LIRAPANEL_OS_RELEASE_FILE): LIRAPANEL_SERVER_IPS_OVERRIDE and
# LIRAPANEL_PANEL_DNS_IPS_OVERRIDE replace detection/resolution.
panel_server_ips() {
  local ips="" pub=""
  if [ -n "${LIRAPANEL_SERVER_IPS_OVERRIDE:-}" ]; then
    printf '%s' "$LIRAPANEL_SERVER_IPS_OVERRIDE" | tr ',' ' '
    return 0
  fi
  if command -v hostname >/dev/null 2>&1; then
    ips="$(hostname -I 2>/dev/null | tr ' ' '\n' | grep -E '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$' | sort -u | tr '\n' ' ' || true)"
  fi
  if [ "$DRY_RUN" != "1" ] && command -v curl >/dev/null 2>&1; then
    pub="$(curl -fsS --max-time 5 https://ifconfig.me 2>/dev/null || true)"
    if printf '%s' "$pub" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$'; then
      case " $ips " in *" $pub "*) ips="$pub $(printf '%s' "$ips" | sed "s/\b$pub\b//")" ;; *) ips="$pub $ips" ;; esac
    fi
  fi
  printf '%s' "$ips" | sed -e 's/^ *//' -e 's/ *$//'
}

resolve_panel_dns_ips() { # $1 = hostname; prints space-separated A records
  local host="$1" ips=""
  if [ "${LIRAPANEL_PANEL_DNS_IPS_OVERRIDE+x}" = "x" ]; then
    printf '%s' "$LIRAPANEL_PANEL_DNS_IPS_OVERRIDE" | tr ',' ' '
    return 0
  fi
  if command -v getent >/dev/null 2>&1; then
    ips="$(getent ahostsv4 "$host" 2>/dev/null | awk '{print $1}' | sort -u | tr '\n' ' ' || true)"
  fi
  if [ -z "$(printf '%s' "$ips" | tr -d ' ')" ] && command -v dig >/dev/null 2>&1; then
    ips="$(dig +short A "$host" 2>/dev/null | grep -E '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$' | sort -u | tr '\n' ' ' || true)"
  fi
  printf '%s' "$ips" | sed -e 's/^ *//' -e 's/ *$//'
}

# check_panel_dns HOST: sets PANEL_DNS_STATUS (points|mismatch|
# unresolved), PANEL_DNS_IPS, PANEL_SERVER_IPS, PANEL_SSL_REASON.
# Returns 0 only when an A record points at this server.
check_panel_dns() {
  local host="$1" ip
  PANEL_SERVER_IPS="$(panel_server_ips)"
  PANEL_DNS_IPS="$(resolve_panel_dns_ips "$host")"
  if [ -z "$PANEL_DNS_IPS" ]; then
    PANEL_DNS_STATUS="unresolved"
    PANEL_SSL_REASON="DNS for $host does not resolve (no A record found yet)"
    return 1
  fi
  for ip in $PANEL_DNS_IPS; do
    case " $PANEL_SERVER_IPS " in
      *" $ip "*)
        PANEL_DNS_STATUS="points"
        PANEL_SSL_REASON=""
        return 0 ;;
    esac
  done
  PANEL_DNS_STATUS="mismatch"
  PANEL_SSL_REASON="DNS A record for $host points to $PANEL_DNS_IPS, but this server is ${PANEL_SERVER_IPS:-unknown}"
  return 1
}

panel_dns_fix_instructions() { # $1 = hostname; prints the exact fix
  local host="$1" name server_ip
  case "$host" in *.*.*) name="${host%%.*}" ;; *) name="@" ;; esac
  server_ip="${PANEL_SERVER_IPS%% *}"
  [ -n "$server_ip" ] || server_ip="${SERVER_IP:-<your-server-IP>}"
  say "Fix DNS first (at your DNS provider / registrar / Cloudflare):"
  say "  Type: A    Name/Host: $name    Value: $server_ip    TTL: 300"
  say "  (that makes $host point at this server; on Cloudflare set the"
  say "   record to DNS only / grey cloud while SSL is issued, and do"
  say "   not add an AAAA record unless this server really has IPv6.)"
  say "Then wait a few minutes for DNS to spread and retry. Also make"
  say "sure ports 80 and 443 are open in your provider firewall."
}

panel_ssl_retry_instructions() { # $1 = hostname (may be empty)
  local host="$1"
  if [ -n "$host" ]; then
    say "Retry SSL (either way):"
    say "  Panel: sign in, then Settings -> Panel Domain ->"
    say "         'Pre-check DNS & SSL readiness' -> 'Issue SSL & enable HTTPS'."
    say "  Or re-run: curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --hostname=$host --non-interactive"
    say "         (from an extracted package instead: sudo bash install.sh --hostname=$host --non-interactive)"
  else
    say "To get real SSL later: point a hostname's DNS A record at this"
    say "server, then sign in and use Settings -> Panel Domain ->"
    say "'Issue SSL & enable HTTPS', or re-run the installer with"
    say "--hostname=panel.example.com."
  fi
}

# panel_ssl_required: 0 when completion must wait for verified LE
# SSL (a chosen public panel hostname — flag, existing, prompt, or
# adopted system hostname — and no explicit SSL waiver).
panel_ssl_required() {
  [ -n "$INSTALL_PANEL_HOSTNAME" ] && [ "$WITH_SSL" = "1" ] && \
    [ "$PANEL_SSL_SKIPPED" != "1" ] && [ "$PANEL_SSL_WAIVED" != "1" ] && \
    ! reserved_panel_hostname "$INSTALL_PANEL_HOSTNAME"
}

# Preflight gate, run BEFORE anything is installed: with a panel
# hostname, verify DNS A points here. Interactive: fix/retry/skip/
# quit. Non-interactive: stop (exit 4) unless --skip-dns-check.
# Dry-run only reports what a real install would do.
panel_dns_preflight() {
  local host="$INSTALL_PANEL_HOSTNAME" ans="" tries=0
  panel_ssl_required || return 0
  if check_panel_dns "$host"; then
    say "DNS check OK: $host -> $PANEL_DNS_IPS (this server). Free Let's Encrypt SSL will be issued and verified before the install is reported successful."
    return 0
  fi
  warn "DNS check FAILED: $PANEL_SSL_REASON."
  panel_dns_fix_instructions "$host"
  if [ "$SKIP_DNS_CHECK" = "1" ]; then
    warn "--skip-dns-check given: continuing anyway. SSL is still attempted before completion and the install will only succeed if https://$host:2087 verifies."
    return 0
  fi
  if [ "$DRY_RUN" = "1" ] && [ "${LIRAPANEL_PROMPT_IN_DRY_RUN:-}" != "1" ]; then
    warn "[dry-run] A real non-interactive install would STOP here (exit 4) before installing anything; a terminal install would ask: fix DNS and retry / skip SSL / quit. Continuing the dry-run preview only."
    return 0
  fi
  if [ "$NONINTERACTIVE" = "1" ] || ! have_tty; then
    echo "STOPPED before installing: $PANEL_SSL_REASON." >&2
    echo "Fix the DNS A record above, wait for it to spread, then re-run:" >&2
    echo "  curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --hostname=$host --non-interactive" >&2
    echo "Or continue without waiting for DNS: add --skip-dns-check (SSL must still verify before success), or skip SSL entirely with --without-ssl (explicit skip; reported NOT complete)." >&2
    echo "Nothing was installed or changed." >&2
    exit 4
  fi
  while [ "$tries" -lt 10 ]; do
    tries=$((tries + 1))
    {
      printf '\nPanel hostname DNS is not pointing at this server yet.\n'
      printf 'Fix the A record above in another tab, then choose:\n'
      printf '  [Enter] Retry the DNS check\n'
      printf '  s       Skip SSL for now and continue installing\n'
      printf '       (reported NOT complete; panel stays on http://%s/ +\n' "$host"
      printf '        self-signed https://IP:2087; issue SSL later from\n'
      printf '        Settings -> Panel Domain)\n'
      printf '  q       Quit without installing anything\n'
      printf 'Choice [Enter/s/q]: '
    } > /dev/tty
    ans=""
    IFS= read -r ans < /dev/tty || ans="q"
    case "$(printf '%s' "$ans" | tr '[:upper:]' '[:lower:]' | tr -d ' ')" in
      "")
        if check_panel_dns "$host"; then
          say "DNS check OK now: $host -> $PANEL_DNS_IPS (this server). Continuing."
          return 0
        fi
        warn "Still not pointing here: $PANEL_SSL_REASON. DNS can take a few minutes to spread."
        panel_dns_fix_instructions "$host" ;;
      s|skip)
        PANEL_SSL_SKIPPED=1
        PANEL_SSL_RESULT="skipped by you at the DNS preflight (self-signed panel cert used; NOT complete)"
        warn "Skipping panel SSL for now — continuing the install, which will be reported NOT complete. The browser will warn on https://$host:2087 (self-signed; with prior HSTS it may offer no Proceed button — use https://IP:2087 or http://$host/ meanwhile) until you issue SSL from Settings -> Panel Domain."
        return 0 ;;
      q|quit)
        echo "Quit at the DNS preflight. Nothing was installed or changed." >&2
        echo "Fix DNS, then re-run the installer." >&2
        exit 4 ;;
      *) warn "Please press Enter to retry, or type s (skip SSL) or q (quit)." ;;
    esac
  done
  echo "STOPPED: DNS still not pointing here after $tries tries. Nothing was installed." >&2
  exit 4
}

resolve_panel_hostname() {
  local cand="" ans="" tries=0
  step "Panel hostname"
  # Capture the system-hostname candidate BEFORE --hostname/prompt
  # can overwrite MAILNAME below.
  SYSTEM_PANEL_HOSTNAME_CANDIDATE="$(system_panel_hostname_candidate)"
  if [ -n "$SYSTEM_PANEL_HOSTNAME_CANDIDATE" ]; then
    say "System hostname is a public FQDN: $SYSTEM_PANEL_HOSTNAME_CANDIDATE"
  fi
  if [ "$PANEL_HOSTNAME_SET" = "1" ]; then
    cand="$(normalize_panel_hostname "$PANEL_HOSTNAME_INPUT")"
    if valid_panel_hostname "$cand"; then
      INSTALL_PANEL_HOSTNAME="$cand"; PANEL_DISPLAY_HOST="$cand"
      PANEL_HOSTNAME_SOURCE="flag"
    elif valid_ipv4 "$cand"; then
      PANEL_DISPLAY_HOST="$cand"; PANEL_HOSTNAME_SOURCE="flag-ip"
      # An explicit IP is an explicit no-hostname choice; when a
      # public system hostname is also known the final box still
      # says NOT complete (that hostname would show a cert error).
      PANEL_SSL_WAIVED=1
      warn "--hostname $cand is an IP address: it is used for the panel URLs only; no panel hostname or Let's Encrypt SSL is set for an IP."
    else
      echo "ERROR: invalid --hostname value: $PANEL_HOSTNAME_INPUT" >&2
      echo "Use a hostname like panel.example.com (point its DNS A record at this server first)." >&2
      exit 2
    fi
  else
    cand="$(existing_panel_hostname)"
    if [ -n "$cand" ]; then
      INSTALL_PANEL_HOSTNAME="$cand"; PANEL_DISPLAY_HOST="$cand"
      PANEL_HOSTNAME_SOURCE="existing"
      say "Existing panel hostname kept: $cand (use --hostname=... to change it)."
    elif [ "$NONINTERACTIVE" != "1" ] && \
         { [ "$DRY_RUN" != "1" ] || [ "${LIRAPANEL_PROMPT_IN_DRY_RUN:-}" = "1" ]; } && \
         have_tty; then
      # Interactive terminal install with no --hostname: ask once.
      # (Dry-run only prompts when LIRAPANEL_PROMPT_IN_DRY_RUN=1, so
      # automated dry-run tests can never hang waiting for input.)
      # Default = the public system hostname when there is one:
      # Enter ADOPTS it (SSL required), typing "skip" is the only
      # way to choose the IP fallback. Without a candidate, Enter
      # keeps the old skip-to-IP behaviour.
      panel_hostname_fallback
      while [ "$tries" -lt 3 ]; do
        tries=$((tries + 1))
        if [ -n "$SYSTEM_PANEL_HOSTNAME_CANDIDATE" ]; then
          {
            printf '\nPanel hostname (e.g. panel.example.com)\n'
            printf 'This server'\''s system hostname is %s.\n' "$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
            printf 'Press Enter to use %s as the panel hostname.\n' "$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
            if [ "$WITH_SSL" = "1" ]; then
              printf 'Free Let'\''s Encrypt SSL is then required (its DNS A record\n'
              printf 'must point at this server) and the install is only reported\n'
              printf 'successful once https://%s:2087 verifies with no\n' "$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
              printf 'browser warning.\n'
            else
              printf '(--without-ssl given: SSL is explicitly skipped and the\n'
              printf 'install will be reported NOT complete.)\n'
            fi
            printf 'Or type a different panel hostname, or type skip to use\n'
            printf '%s instead (self-signed certificate, browser warning;\n' "$PANEL_DISPLAY_HOST"
            printf 'reported NOT complete — and if %s sent HSTS before,\n' "$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
            printf 'the browser may refuse https://%s:2087 with no\n' "$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
            printf 'Proceed button, so use the IP address meanwhile).\n'
            printf 'Panel hostname [%s]: ' "$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
          } > /dev/tty
        else
          {
            printf '\nPanel hostname (e.g. panel.example.com)\n'
            printf 'Point its DNS A record at this server first; free SSL will be attempted for it.\n'
            printf 'Press Enter to skip and use %s instead.\n' "$PANEL_DISPLAY_HOST"
            printf 'Panel hostname [%s]: ' "$PANEL_DISPLAY_HOST"
          } > /dev/tty
        fi
        ans=""
        IFS= read -r ans < /dev/tty || ans=""
        ans="$(normalize_panel_hostname "$ans")"
        if [ -z "$ans" ] && [ -n "$SYSTEM_PANEL_HOSTNAME_CANDIDATE" ]; then
          INSTALL_PANEL_HOSTNAME="$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
          PANEL_DISPLAY_HOST="$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
          PANEL_HOSTNAME_SOURCE="system-hostname-prompt"
          say "Using the system hostname as the panel hostname: $INSTALL_PANEL_HOSTNAME"
          break
        elif [ -z "$ans" ]; then
          say "No panel hostname entered — using $PANEL_DISPLAY_HOST (fallback)."
          break
        elif [ "$ans" = "skip" ] || [ "$ans" = "none" ] || [ "$ans" = "-" ]; then
          # Explicit skip: IP fallback, self-signed, NOT complete
          # when a public system hostname is known (see final box).
          PANEL_SSL_WAIVED=1
          PANEL_HOSTNAME_SOURCE="prompt-skip"
          say "Panel hostname skipped by your choice — using $PANEL_DISPLAY_HOST (fallback)."
          break
        elif valid_panel_hostname "$ans"; then
          INSTALL_PANEL_HOSTNAME="$ans"; PANEL_DISPLAY_HOST="$ans"
          PANEL_HOSTNAME_SOURCE="prompt"
          break
        elif valid_ipv4 "$ans"; then
          PANEL_DISPLAY_HOST="$ans"; PANEL_HOSTNAME_SOURCE="prompt-ip"
          PANEL_SSL_WAIVED=1
          warn "$ans is an IP address: used for the panel URLs only; no panel hostname or SSL is set for an IP."
          break
        else
          printf 'Not a valid hostname: %s (example: panel.example.com)\n' "$ans" > /dev/tty
          if [ "$tries" -ge 3 ]; then
            if [ -n "$SYSTEM_PANEL_HOSTNAME_CANDIDATE" ]; then
              # Never silently fall back to the IP when a public
              # system hostname is known: adopt it and let the DNS
              # preflight ask (retry / skip SSL / quit).
              INSTALL_PANEL_HOSTNAME="$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
              PANEL_DISPLAY_HOST="$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
              PANEL_HOSTNAME_SOURCE="system-hostname-prompt"
              warn "No valid panel hostname after 3 tries — using the system hostname $INSTALL_PANEL_HOSTNAME (SSL required; you can still skip SSL or quit at the DNS check)."
            else
              warn "No valid panel hostname after 3 tries — using $PANEL_DISPLAY_HOST (fallback)."
            fi
          fi
        fi
      done
    elif [ -n "$SYSTEM_PANEL_HOSTNAME_CANDIDATE" ]; then
      # Non-interactive / no tty (incl. curl | bash and cloud-init)
      # with a public system hostname: ADOPT it as the panel
      # hostname. The DNS preflight right after this then applies
      # exactly as for --hostname: DNS points here -> install +
      # verified Let's Encrypt required for success; DNS mismatch
      # -> STOP before installing anything (exit 4) with the exact
      # fix + retry command. That is the safe failure: no half
      # install, and never a self-signed "success" on the IP while
      # https://<system-hostname>:2087 is a dead certificate error.
      # --skip-dns-check / --without-ssl remain the explicit
      # automation escapes (the latter reported NOT complete).
      INSTALL_PANEL_HOSTNAME="$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
      PANEL_DISPLAY_HOST="$SYSTEM_PANEL_HOSTNAME_CANDIDATE"
      PANEL_HOSTNAME_SOURCE="system-hostname"
      if [ "$WITH_SSL" != "1" ]; then
        say "No --hostname given: adopting the public system hostname $INSTALL_PANEL_HOSTNAME as the panel hostname (--without-ssl given, so SSL is explicitly skipped and the install will be reported NOT complete)."
      elif [ "$DRY_RUN" = "1" ]; then
        say "[dry-run] No --hostname given: adopting the public system hostname"
        say "[dry-run]   $INSTALL_PANEL_HOSTNAME as the panel hostname. A real"
        say "[dry-run]   non-interactive install stops before installing (exit 4)"
        say "[dry-run]   if its DNS does not point here; success requires verified"
        say "[dry-run]   Let's Encrypt for https://$INSTALL_PANEL_HOSTNAME:2087."
      else
        say "No --hostname given: adopting the public system hostname $INSTALL_PANEL_HOSTNAME as the panel hostname (Let's Encrypt SSL required; the DNS check next stops the install before any change if it does not point here)."
      fi
    else
      panel_hostname_fallback
      if [ "$DRY_RUN" = "1" ]; then
        say "[dry-run] No --hostname given and no public system hostname: a terminal install would prompt for the panel hostname;"
        say "[dry-run] non-interactive installs fall back to the server IP/hostname: $PANEL_DISPLAY_HOST"
      else
        say "No --hostname given, no interactive terminal and no public system hostname — falling back to the server IP/hostname: $PANEL_DISPLAY_HOST"
      fi
    fi
  fi
  if [ -n "$INSTALL_PANEL_HOSTNAME" ]; then
    case "$PANEL_HOSTNAME_SOURCE" in
      flag|prompt|system-hostname|system-hostname-prompt)
        # A freshly chosen panel hostname is also the mail hostname.
        MAILNAME="$INSTALL_PANEL_HOSTNAME" ;;
    esac
    say "Panel hostname: $INSTALL_PANEL_HOSTNAME (source: $PANEL_HOSTNAME_SOURCE)"
    say "Panel URLs will be https://$INSTALL_PANEL_HOSTNAME:2087 (admin) and https://$INSTALL_PANEL_HOSTNAME:2083 (user/reseller)."
    if reserved_panel_hostname "$INSTALL_PANEL_HOSTNAME"; then
      PANEL_SSL_RESULT="skipped (reserved/local hostname — Let's Encrypt cannot issue for it; self-signed panel cert used)"
      warn "Panel hostname $INSTALL_PANEL_HOSTNAME is a reserved/local name — Let's Encrypt SSL cannot be issued for it; the self-signed panel certificate will be used."
    elif [ "$WITH_SSL" != "1" ]; then
      PANEL_SSL_RESULT="skipped (--without-ssl; self-signed panel cert used; NOT complete)"
      say "SSL attempt skipped (--without-ssl): the panel keeps its self-signed certificate and the install will be reported NOT complete."
    else
      PANEL_SSL_RESULT="will attempt Let's Encrypt for $INSTALL_PANEL_HOSTNAME"
      say "Free Let's Encrypt SSL is REQUIRED for $INSTALL_PANEL_HOSTNAME: the install is only reported successful after the certificate is issued and https://$INSTALL_PANEL_HOSTNAME:2087 verifies with no browser warning (failure = NOT complete + non-zero exit, unless you explicitly skip SSL at the DNS check)."
    fi
  elif [ -n "$SYSTEM_PANEL_HOSTNAME_CANDIDATE" ]; then
    PANEL_SSL_RESULT="skipped by your explicit choice although the system hostname $SYSTEM_PANEL_HOSTNAME_CANDIDATE is a public FQDN (self-signed panel cert used; NOT complete)"
    warn "Panel address: https://$PANEL_DISPLAY_HOST:2087 (admin) and https://$PANEL_DISPLAY_HOST:2083 (user/reseller) — self-signed certificate, browser warning expected."
    warn "The system hostname $SYSTEM_PANEL_HOSTNAME_CANDIDATE is a public FQDN with NO Let's Encrypt certificate: https://$SYSTEM_PANEL_HOSTNAME_CANDIDATE:2087 will show a certificate error (and no Proceed button if that name sent HSTS before). Use the IP address above, or re-run with --hostname=$SYSTEM_PANEL_HOSTNAME_CANDIDATE for free verified SSL."
  else
    PANEL_SSL_RESULT="skipped (no panel hostname — IP/hostname fallback; self-signed panel cert used)"
    say "Panel address: https://$PANEL_DISPLAY_HOST:2087 (admin) and https://$PANEL_DISPLAY_HOST:2083 (user/reseller) — self-signed certificate, browser warning expected."
    say "Set a panel hostname later in the panel (Settings) or re-run with --hostname=panel.example.com for free SSL."
  fi
}


# run CMD... — execute, or only print in dry-run mode.
run() {
  if [ "$DRY_RUN" = "1" ]; then
    printf '[dry-run] %s\n' "$*"
  else
    printf '+ %s\n' "$*"
    "$@"
  fi
}

# run_ok CMD... — like run(), but a failure is a warning, not a hard stop
# (e.g. restarting an optional mail/DNS/FTP service that failed to start;
# the panel itself must still finish installing so you can debug it).
run_ok() {
  if [ "$DRY_RUN" = "1" ]; then
    printf '[dry-run] %s\n' "$*"
  else
    printf '+ %s\n' "$*"
    "$@" || warn "command failed (continuing): $*"
  fi
}

# ensure_php_pool VERSION — repair a missing PHP-FPM pool on a fresh
# install. If the pool directory (or the default www pool that listens
# on the shared socket) is missing — e.g. the php-fpm package config
# was removed, or only per-site lirapanel-*.conf pools exist — php-fpm
# either refuses to start ("no pool defined") or starts without the
# shared socket phpMyAdmin/webmail use, and the plain
# `systemctl start php<v>-fpm` below would abort the whole install
# under set -e. Create the pool dir and a stock www pool ONLY when no
# existing pool already listens on the shared socket; never overwrite
# or duplicate an existing pool.
ensure_php_pool() { # $1 = 8.3
  local _v="$1" _dir _sock
  _dir="$(php_pool_dir "$_v")"
  _sock="$(php_socket_path "$_v")"
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would ensure PHP $_v pool dir $_dir exists with a www pool"
    say "[dry-run]   listening on $_sock (user $WEB_USER); created only if the"
    say "[dry-run]   pool dir/www pool is missing — existing pools are never overwritten."
    return 0
  fi
  mkdir -p "$_dir" "$(dirname "$_sock")"
  if grep -rqsE "^[[:space:]]*listen[[:space:]]*=[[:space:]]*${_sock}[[:space:]]*$" "$_dir" 2>/dev/null; then
    say "PHP $_v www pool already present in $_dir (shared socket $_sock)."
    return 0
  fi
  if [ -e "$_dir/www.conf" ]; then
    warn "PHP $_v $_dir/www.conf exists but does not listen on $_sock — leaving it untouched."
    warn "phpMyAdmin/webmail may 502 until a pool listens on $_sock."
    return 0
  fi
  cat > "$_dir/www.conf" <<EOF
; Managed by LiraPanel installer — recreated because the default
; PHP-FPM www pool was missing on this server. Safe to tune; the
; installer never overwrites this file once it exists.
[www]
user = $WEB_USER
group = $WEB_GROUP
listen = $_sock
listen.owner = $WEB_USER
listen.group = $WEB_GROUP
listen.mode = 0660
pm = dynamic
pm.max_children = 10
pm.start_servers = 2
pm.min_spare_servers = 1
pm.max_spare_servers = 3
EOF
  chmod 0644 "$_dir/www.conf"
  say "+ recreated missing PHP $_v www pool: $_dir/www.conf (socket $_sock, user $WEB_USER)"
}

# --- Banner ------------------------------------------------------------------
say "============================================================"
say " LiraPanel v$VERSION installer (single-server)"
say " Release folder: $RELEASE_DIR"
say " OS: $OS_LABEL ($OS_PRETTY) — family=$OS_FAMILY pkg=$PKG_MANAGER firewall=$FIREWALL_TOOL support=$OS_SUPPORT_LEVEL"
if [ "$DRY_RUN" = "1" ]; then
  say " Mode: DRY RUN — nothing on this machine will be changed."
fi
say " Core: nginx=on (required) mariadb=$([ "$WITH_MARIADB" = "1" ] && echo on || echo off) php=$([ "$WITH_PHP" = "1" ] && echo on || echo off) ssl=$([ "$WITH_SSL" = "1" ] && echo on || echo off) phpmyadmin=$([ "$WITH_PHPMYADMIN" = "1" ] && echo on || echo off) filemanager=$([ "$WITH_FILEMANAGER" = "1" ] && echo on || echo off) backups=$([ "$WITH_BACKUPS" = "1" ] && echo on || echo off)"
say " Features: email=$([ "$WITH_EMAIL" = "1" ] && echo on || echo off) dns=$([ "$WITH_DNS" = "1" ] && echo on || echo off) ftp=$([ "$WITH_FTP" = "1" ] && echo on || echo off) webmail=$([ "$WITH_WEBMAIL" = "1" ] && echo on || echo off) docker=$([ "$WITH_DOCKER" = "1" ] && echo on || echo off)"
say "           fail2ban=$([ "$WITH_FAIL2BAN" = "1" ] && echo on || echo off) clamav=$([ "$WITH_CLAMAV" = "1" ] && echo on || echo off) rspamd=$([ "$WITH_RSPAMD" = "1" ] && echo on || echo off) modsecurity=$([ "$WITH_MODSECURITY" = "1" ] && echo on || echo off)"
say "           node=$([ "$WITH_NODE" = "1" ] && echo on || echo off) python=$([ "$WITH_PYTHON" = "1" ] && echo on || echo off) redis=$([ "$WITH_REDIS" = "1" ] && echo on || echo off) rclone=$([ "$WITH_RCLONE" = "1" ] && echo on || echo off)"
say "           postgres=$([ "$RECORDED_POSTGRES" = "1" ] && echo 'on (JSONB state store, 127.0.0.1:5432, not opened in firewall)' || echo off) mtls=$([ "$RECORDED_MTLS" = "1" ] && echo "on (agent listener $LIRA_MTLS_ADDR, client cert required)" || echo off)"
say "           php82=$([ "$WITH_PHP82" = "1" ] && echo on || echo off) php83=$([ "$WITH_PHP83" = "1" ] && echo on || echo off) php84=$([ "$WITH_PHP84" = "1" ] && echo on || echo off) apache=$([ "$WITH_APACHE" = "1" ] && echo 'on (stopped, template only)' || echo off) openlitespeed=$([ "$WITH_OPENLITESPEED" = "1" ] && echo 'recorded (manual install)' || echo off)"
say " NOTE: The API runs as root in v$VERSION so it"
say " can provision nginx / PHP-FPM / MariaDB / mail / DNS / FTP."
say " Do not host real client websites on this version yet."
say "============================================================"

# --- Root check (skipped in dry-run) -----------------------------------------
if [ "$(id -u)" != "0" ]; then
  if [ "$DRY_RUN" = "1" ]; then
    warn "not running as root — fine for --dry-run; a real install needs: sudo bash install.sh"
  else
    echo "Please run as root:  sudo bash install.sh" >&2
    echo "(Or preview safely first:  bash install.sh --dry-run)" >&2
    exit 1
  fi
fi

# --- OS check ----------------------------------------------------------------
say "Detected OS: $OS_PRETTY"
if [ "$OS_SUPPORTED" = "1" ]; then
  case "$OS_SUPPORT_LEVEL" in
    proven)
      say "OS check: $OS_LABEL — Supported." ;;
    eol)
      warn "$OS_LABEL is END-OF-LIFE: no security updates from CentOS."
      warn "Installer will point base repos at vault.centos.org so packages"
      warn "still resolve, but you should plan a move to AlmaLinux 9 or"
      warn "CentOS Stream 9. Continuing because you chose this OS." ;;
    future)
      warn "$OS_LABEL is a future/best-effort target: code paths are the"
      warn "Ubuntu ones, but PHP/repo availability is not proven until the"
      warn "release exists and is VM-tested. Prefer Ubuntu 24.04 today." ;;
    *)
      say "OS check: $OS_LABEL — code-supported in v$VERSION."
      warn "$OS_LABEL has NOT been live-VM-tested yet (Ubuntu 24.04 is the"
      warn "proven path). Install on a test VPS first and report issues;"
      warn "see docs/OS-SUPPORT.md for the honest support matrix." ;;
  esac
else
  warn "unsupported OS: $OS_PRETTY"
  warn "Supported: AlmaLinux 8/9, CentOS 8 (EOL) / CentOS Stream 9,"
  warn "Ubuntu 22.04/24.04/26.04, Debian 11/12/13. See docs/OS-SUPPORT.md."
  if [ "$DRY_RUN" = "1" ]; then
    warn "[dry-run] a real install here would abort unless --force is given."
  elif [ "$FORCE" != "1" ]; then
    echo "Aborting. Use a supported OS (Ubuntu 24.04 is the proven path), or re-run with --force at your own risk." >&2
    exit 1
  elif [ "$OS_FAMILY" = "unknown" ]; then
    echo "Aborting even with --force: cannot recognise this OS family, so the package manager/firewall mapping would be a guess." >&2
    exit 1
  else
    warn "--force given: continuing on an unsupported $OS_FAMILY-family OS at your own risk."
  fi
fi

# Panel hostname: flag / existing / tty prompt / IP-hostname fallback.
# Asked before anything is installed or logged.
resolve_panel_hostname

# DNS/SSL gate before anything is installed (fix/retry/skip/quit on a
# terminal; non-interactive stops with the exact fix, exit 4).
panel_dns_preflight

# --- Release files check ------------------------------------------------------
step "Checking release files"
MISSING=0
for f in "bin/lirapanel-api" "bin/lirapanel-agent" "web/dist/index.html"; do
  if [ -f "$RELEASE_DIR/$f" ]; then
    say "  found: $f"
  else
    MISSING=1
    if [ "$DRY_RUN" = "1" ]; then
      warn "[dry-run] missing in this folder: $f (a real install must run from the extracted release folder)"
    else
      echo "Missing release file: $RELEASE_DIR/$f" >&2
    fi
  fi
done
for f in "systemd/lirapanel-api.service" "systemd/lirapanel-agent.service" "nginx/lirapanel-panel.conf"; do
  if [ -f "$RELEASE_DIR/$f" ]; then
    say "  found: $f"
  else
    say "  not in release folder: $f (built-in fallback will be used)"
  fi
done
if [ "$MISSING" = "1" ] && [ "$DRY_RUN" != "1" ]; then
  echo "Aborting: run install.sh from inside the extracted LiraPanel release folder." >&2
  exit 1
fi

# --- Logging (real installs only) --------------------------------------------
# Everything from here is copied to the install log, EXCEPT the final box
# with the one-time admin password, which is printed to the terminal only.
if [ "$DRY_RUN" != "1" ]; then
  touch "$LOG_FILE"
  chmod 0600 "$LOG_FILE" || true
  exec > >(tee -a "$LOG_FILE") 2>&1
  say "Install log: $LOG_FILE"
fi


# --- rc1 (VeloPanel) -> rc2 (LiraPanel) migration ------------------------------
# If rc1 state/config exists and no rc2 state does, back the old dirs up
# first, stop the old units, then COPY (never move/delete) state and
# config to the lirapanel paths. Admin password (in state.json),
# secret.key, agent token, mTLS certs and DATABASE_URL are preserved;
# VELO_* env keys are rewritten to LIRA_* and core paths updated.
# Mailboxes/zones/apps stay at their rc1 data paths (env values kept).
# Old directories are left in place for rollback.
MIGRATION_STAMP="$(date +%Y%m%d%H%M%S)"
if { [ -f "$OLD_STATE_DIR/state.json" ] || [ -f "$OLD_ENV_FILE" ]; } \
   && [ ! -f "$STATE_FILE" ] && [ ! -f "$ENV_FILE" ]; then
  step "Migrating rc1 (VeloPanel) install to LiraPanel paths"
  MIGRATION_BACKUP="/var/lib/lirapanel-migration-backup-$MIGRATION_STAMP"
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would back up $OLD_STATE_DIR and $OLD_CONFIG_DIR to"
    say "[dry-run] $MIGRATION_BACKUP (0700) before changing anything."
    say "[dry-run] Would stop/disable velopanel-api + velopanel-agent,"
    say "[dry-run] copy state (state.json, secret.key, backups, plugins,"
    say "[dry-run] docker-stacks) to $STATE_DIR and config (env, agent"
    say "[dry-run] token, certs) to $CONFIG_DIR, rename velopanel.env to"
    say "[dry-run] lirapanel.env rewriting VELO_* -> LIRA_* keys and"
    say "[dry-run] /opt|/etc|/var/lib/velopanel paths, rename generated"
    say "[dry-run] velopanel-* nginx vhosts/PHP pools/cron to lirapanel-*,"
    say "[dry-run] and keep the old directories for rollback. Admin"
    say "[dry-run] password, DATABASE_URL and certificates preserved."
  else
    mkdir -p "$MIGRATION_BACKUP"
    chmod 0700 "$MIGRATION_BACKUP"
    if [ -d "$OLD_STATE_DIR" ]; then cp -a "$OLD_STATE_DIR" "$MIGRATION_BACKUP/state"; fi
    if [ -d "$OLD_CONFIG_DIR" ]; then cp -a "$OLD_CONFIG_DIR" "$MIGRATION_BACKUP/config"; fi
    say "rc1 state/config backed up to $MIGRATION_BACKUP (0700)"
    if command -v systemctl >/dev/null 2>&1; then
      run_ok systemctl stop velopanel-api velopanel-agent
      run_ok systemctl disable velopanel-api velopanel-agent
    fi
    mkdir -p "$STATE_DIR" "$CONFIG_DIR"
    chmod 0750 "$STATE_DIR" "$CONFIG_DIR"
    if [ -d "$OLD_STATE_DIR" ]; then cp -a "$OLD_STATE_DIR/." "$STATE_DIR/"; fi
    if [ -d "$OLD_CONFIG_DIR" ]; then cp -a "$OLD_CONFIG_DIR/." "$CONFIG_DIR/"; fi
    if [ -f "$CONFIG_DIR/velopanel.env" ] && [ ! -f "$ENV_FILE" ]; then
      mv "$CONFIG_DIR/velopanel.env" "$ENV_FILE"
    fi
    if [ -f "$ENV_FILE" ]; then
      sed -i \
        -e 's/^VELOPANEL_/LIRAPANEL_/' \
        -e 's/^VELO_/LIRA_/' \
        -e 's|/opt/velopanel|/opt/lirapanel|g' \
        -e 's|/etc/velopanel|/etc/lirapanel|g' \
        -e 's|/var/lib/velopanel|/var/lib/lirapanel|g' \
        -e 's|/etc/cron.d/velopanel|/etc/cron.d/lirapanel|g' \
        "$ENV_FILE"
      chmod 0600 "$ENV_FILE"
    fi
    [ -f "$STATE_DIR/state.json" ] && chmod 0600 "$STATE_DIR/state.json"
    [ -f "$STATE_DIR/secret.key" ] && chmod 0600 "$STATE_DIR/secret.key"
    [ -f "$AGENT_TOKEN_FILE" ] && chmod 0600 "$AGENT_TOKEN_FILE"
    if [ -d "$CERT_DIR" ]; then
      chmod 0700 "$CERT_DIR"
      for _k in "$CERT_DIR"/*.key; do [ -f "$_k" ] && chmod 0600 "$_k"; done
      unset _k
    fi
    # Generated config filenames: rename velopanel-* -> lirapanel-* so
    # rc2 regeneration does not duplicate server_name/pool definitions.
    for _f in "$NGINX_AVAILABLE"/velopanel-*.conf "$NGINX_AVAILABLE"/velopanel-panel; do
      [ -e "$_f" ] || continue
      _n="$NGINX_AVAILABLE/lirapanel-$(basename "$_f" | sed 's/^velopanel-//')"
      [ -e "$_n" ] || mv "$_f" "$_n"
    done
    for _f in "$NGINX_ENABLED"/velopanel-*.conf "$NGINX_ENABLED"/velopanel-panel; do
      [ -L "$_f" ] || [ -e "$_f" ] || continue
      _base="lirapanel-$(basename "$_f" | sed 's/^velopanel-//')"
      rm -f "$_f"
      if [ -e "$NGINX_AVAILABLE/$_base" ]; then
        ln -sfn "$NGINX_AVAILABLE/$_base" "$NGINX_ENABLED/$_base"
      fi
    done
    unset _f _n _base
    for _pool in /etc/php/*/fpm/pool.d/velopanel-*.conf; do
      [ -e "$_pool" ] || continue
      _n="$(dirname "$_pool")/lirapanel-$(basename "$_pool" | sed 's/^velopanel-//')"
      [ -e "$_n" ] || mv "$_pool" "$_n"
    done
    unset _pool _n
    if [ -f /etc/cron.d/velopanel ] && [ ! -f /etc/cron.d/lirapanel ]; then
      cp -a /etc/cron.d/velopanel /etc/cron.d/lirapanel
      sed -i -e 's|/opt/velopanel|/opt/lirapanel|g' -e 's|/etc/velopanel|/etc/lirapanel|g' \
        -e 's|/var/lib/velopanel|/var/lib/lirapanel|g' /etc/cron.d/lirapanel
      chmod 0600 /etc/cron.d/lirapanel
    fi
    say "Migration copy complete. Old dirs kept for rollback:"
    say "  $OLD_STATE_DIR  $OLD_CONFIG_DIR  $OLD_INSTALL_PREFIX"
    say "Backup: $MIGRATION_BACKUP — delete both only after rc2 is proven."
  fi
elif [ -f "$OLD_ENV_FILE" ] && [ -f "$ENV_FILE" ]; then
  warn "Both rc1 ($OLD_ENV_FILE) and rc2 ($ENV_FILE) configs exist —"
  warn "using rc2 paths and NOT overwriting them. Old dirs left untouched."
fi

# --- Existing install? (upgrade path) ------------------------------------------
EXISTING_INSTALL=0
if [ -f "$STATE_FILE" ] || [ -d "$CONFIG_DIR" ]; then
  EXISTING_INSTALL=1
  say "Existing install detected — this is an UPGRADE."
  say "State, admin password, accounts and websites are preserved."
  UPGRADE_STAMP="$(date +%Y%m%d%H%M%S)"
  if [ -f "$STATE_FILE" ]; then
    STATE_BACKUP="$STATE_DIR/state.json.bak-$UPGRADE_STAMP"
    if [ "$DRY_RUN" = "1" ]; then
      say "[dry-run] Would back up state to $STATE_BACKUP before upgrading."
    else
      cp -a "$STATE_FILE" "$STATE_BACKUP" && chmod 0600 "$STATE_BACKUP"
      say "State backed up to $STATE_BACKUP"
    fi
  fi
  if [ -f "$ENV_FILE" ]; then
    ENV_BACKUP="$ENV_FILE.bak-$UPGRADE_STAMP"
    if [ "$DRY_RUN" = "1" ]; then
      say "[dry-run] Would back up env config to $ENV_BACKUP before upgrading"
      say "[dry-run] (new LIRA_* vars are added; every existing value is"
      say "[dry-run]  kept, incl. DATABASE_URL and LIRA_MTLS_*/LIRA_TLS_*/"
      say "[dry-run]  LIRA_CA_CERT — values/secrets are never printed)."
    else
      cp -a "$ENV_FILE" "$ENV_BACKUP" && chmod 0600 "$ENV_BACKUP"
      say "Env config backed up to $ENV_BACKUP"
    fi
  fi
  if [ -f "$STATE_DIR/secret.key" ]; then
    SECRET_BACKUP="$STATE_DIR/secret.key.bak-$UPGRADE_STAMP"
    if [ "$DRY_RUN" = "1" ]; then
      say "[dry-run] Would back up secret.key to $SECRET_BACKUP (0600)."
      say "[dry-run] secret.key itself is never regenerated or deleted:"
      say "[dry-run] without it, encrypted gateway/backup keys are lost."
    else
      cp -a "$STATE_DIR/secret.key" "$SECRET_BACKUP" && chmod 0600 "$SECRET_BACKUP"
      say "secret.key backed up to $SECRET_BACKUP (original kept in place)"
    fi
  fi
  if [ -d "$CERT_DIR" ]; then
    CERTS_BACKUP="$CERT_DIR.bak-$UPGRADE_STAMP"
    if [ "$DRY_RUN" = "1" ]; then
      say "[dry-run] Would back up mTLS certificates to $CERTS_BACKUP (0700)."
      say "[dry-run] The existing CA in $CERT_DIR is never overwritten:"
      say "[dry-run] replacing it would orphan every enrolled agent."
    else
      cp -a "$CERT_DIR" "$CERTS_BACKUP" && chmod 0700 "$CERTS_BACKUP"
      say "mTLS certificates backed up to $CERTS_BACKUP (originals kept in place)"
    fi
  fi
  if [ "$RECORDED_POSTGRES" = "1" ]; then
    PG_BACKUP="$STATE_DIR/lirapanel-pg-pre-upgrade-$UPGRADE_STAMP.sql"
    if [ "$DRY_RUN" = "1" ]; then
      say "[dry-run] Would pg_dump the lirapanel (or rc1 velopanel)"
      say "[dry-run] PostgreSQL database to"
      say "[dry-run] $PG_BACKUP (0600) before upgrading, if PostgreSQL is"
      say "[dry-run] already installed and the database exists."
    elif command -v pg_dump >/dev/null 2>&1 && command -v runuser >/dev/null 2>&1; then
      # Dump whichever local state database exists: fresh rc2 uses
      # "lirapanel"; an rc1 database keeps its name (DATABASE_URL is
      # preserved exactly — the API renames the TABLES inside it).
      PG_DB=""
      for _db in lirapanel velopanel; do
        if runuser -u postgres -- psql -tAc "SELECT 1 FROM pg_database WHERE datname='$_db'" 2>/dev/null | grep -q 1; then
          PG_DB="$_db"; break
        fi
      done
      unset _db
      if [ -n "$PG_DB" ]; then
        if runuser -u postgres -- pg_dump "$PG_DB" > "$PG_BACKUP"; then
          chmod 0600 "$PG_BACKUP"
          say "PostgreSQL state database '$PG_DB' dumped to $PG_BACKUP (0600)"
        else
          warn "pg_dump of the $PG_DB database failed — take a manual backup before relying on this upgrade (see docs/POSTGRES-STORE.md)."
        fi
      else
        say "PostgreSQL store configured but no local lirapanel/velopanel database to dump yet (first --with-postgres run, or external DATABASE_URL) — nothing to back up."
      fi
    else
      say "PostgreSQL store configured but pg_dump/runuser not available yet — nothing to back up."
    fi
  fi
  say "Preserved on upgrade: websites, accounts, databases, mailboxes"
  say "($LIRA_MAIL_ROOT), DKIM keys ($LIRA_OPENDKIM_DIR), DNS zones"
  say "($LIRA_BIND_DIR), FTP configs ($LIRA_VSFTPD_DIR), apps"
  say "($LIRA_APP_ROOT), plugins ($LIRA_PLUGIN_DIR), secret.key,"
  say "mTLS certificates ($CERT_DIR) and the PostgreSQL state database"
  say "(if configured; DATABASE_URL in the env file is kept as-is)."
  say "The installer never deletes mail, zones, apps, certs or keys on upgrade."
fi

# --- Packages ------------------------------------------------------------------
# Package-name mapping per OS family (docs/OS-SUPPORT.md has the table).
# Debian/Ubuntu list is the proven v1.0.1 list, unchanged for Ubuntu
# 24.04. EL names differ (bind vs bind9, httpd vs apache2, Remi
# php83-* vs php8.3-*, firewalld vs ufw, ...). Optional EL packages
# whose repo availability varies (rspamd, ModSecurity, webmail) are
# installed separately with run_ok so a missing optional package warns
# instead of aborting the whole install.
step "Installing system packages ($OS_LABEL, $PKG_MANAGER)"
PHPMYADMIN_INSTALLED=1
EL_OPTIONAL_PACKAGES=""
if [ "$OS_FAMILY" = "el" ]; then
  PHPMYADMIN_INSTALLED=0
  PACKAGES="nginx"
  [ "$WITH_PHP" = "1" ] && PACKAGES="$PACKAGES php83-php-fpm php83-php-cli php83-php-common php83-php-mysqlnd php83-php-gd php83-php-xml php83-php-mbstring php83-php-zip php83-php-intl php83-php-bcmath php83-php-opcache"
  [ "$WITH_MARIADB" = "1" ] && PACKAGES="$PACKAGES mariadb-server mariadb"
  [ "$WITH_SSL" = "1" ] && PACKAGES="$PACKAGES certbot python3-certbot-nginx"
  PACKAGES="$PACKAGES firewalld unzip curl ca-certificates openssl policycoreutils-python-utils dnf-plugins-core"
  [ "$WITH_FAIL2BAN" = "1" ] && PACKAGES="$PACKAGES fail2ban fail2ban-firewalld"
  [ "$WITH_EMAIL" = "1" ] && PACKAGES="$PACKAGES postfix dovecot opendkim"
  [ "$WITH_DNS" = "1" ] && PACKAGES="$PACKAGES bind bind-utils"
  [ "$WITH_FTP" = "1" ] && PACKAGES="$PACKAGES vsftpd"
  [ "$WITH_DOCKER" = "1" ] && PACKAGES="$PACKAGES docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin"
  [ "$WITH_NODE" = "1" ] && PACKAGES="$PACKAGES nodejs npm"
  [ "$WITH_PYTHON" = "1" ] && PACKAGES="$PACKAGES python3 python3-pip"
  [ "$WITH_RUBY" = "1" ] && PACKAGES="$PACKAGES ruby rubygems rubygem-bundler"
  [ "$WITH_GOLANG" = "1" ] && PACKAGES="$PACKAGES golang"
  [ "$WITH_REDIS" = "1" ] && PACKAGES="$PACKAGES redis"
  [ "$WITH_RCLONE" = "1" ] && PACKAGES="$PACKAGES rclone"
  [ "$WITH_RSPAMD" = "1" ] && EL_OPTIONAL_PACKAGES="$EL_OPTIONAL_PACKAGES rspamd"
  [ "$WITH_CLAMAV" = "1" ] && PACKAGES="$PACKAGES clamav clamav-update clamd"
  [ "$WITH_MODSECURITY" = "1" ] && EL_OPTIONAL_PACKAGES="$EL_OPTIONAL_PACKAGES mod_security mod_security_crs"
  [ "$WITH_APACHE" = "1" ] && PACKAGES="$PACKAGES httpd"
  [ "$RECORDED_POSTGRES" = "1" ] && PACKAGES="$PACKAGES postgresql-server postgresql"
else
  export DEBIAN_FRONTEND=noninteractive
  if [ "$OS_ID" = "debian" ] && [ "$OS_MAJOR" = "11" ]; then
    # Debian 11 distro PHP is 7.4 — too old for the panel/websites.
    # Default PHP comes from packages.sury.org as versioned 8.2, and
    # phpMyAdmin is skipped (its Debian 11 package pulls PHP 7.4).
    PHPMYADMIN_INSTALLED=0
    PACKAGES="nginx"
    [ "$WITH_PHP" = "1" ] && PACKAGES="$PACKAGES php8.2-fpm php8.2-mysql php8.2-sqlite3 php8.2-cli php8.2-gd php8.2-xml php8.2-mbstring php8.2-curl php8.2-zip php8.2-intl"
    [ "$WITH_MARIADB" = "1" ] && PACKAGES="$PACKAGES mariadb-server"
    [ "$WITH_SSL" = "1" ] && PACKAGES="$PACKAGES certbot python3-certbot-nginx"
    PACKAGES="$PACKAGES ufw unzip curl ca-certificates openssl"
  else
    PACKAGES="nginx"
    if [ "$WITH_PHP" = "1" ]; then
      PACKAGES="$PACKAGES php-fpm php-mysql php-sqlite3"
      [ "$WITH_PHPMYADMIN" = "1" ] && PACKAGES="$PACKAGES phpmyadmin"
      PACKAGES="$PACKAGES php-cli php-gd php-xml php-mbstring php-curl php-zip php-intl"
    fi
    [ "$WITH_MARIADB" = "1" ] && PACKAGES="$PACKAGES mariadb-server"
    [ "$WITH_SSL" = "1" ] && PACKAGES="$PACKAGES certbot python3-certbot-nginx"
    PACKAGES="$PACKAGES ufw unzip curl ca-certificates openssl"
  fi
  [ "$WITH_FAIL2BAN" = "1" ] && PACKAGES="$PACKAGES fail2ban"
  [ "$WITH_EMAIL" = "1" ] && PACKAGES="$PACKAGES postfix dovecot-imapd dovecot-pop3d opendkim opendkim-tools"
  [ "$WITH_DNS" = "1" ] && PACKAGES="$PACKAGES bind9 bind9-utils dnsutils"
  [ "$WITH_FTP" = "1" ] && PACKAGES="$PACKAGES vsftpd"
  if [ "$WITH_DOCKER" = "1" ]; then
    if [ "$OS_ID" = "debian" ]; then
      PACKAGES="$PACKAGES docker.io docker-compose"
    else
      PACKAGES="$PACKAGES docker.io docker-compose-v2"
    fi
  fi
  [ "$WITH_NODE" = "1" ] && PACKAGES="$PACKAGES nodejs npm"
  [ "$WITH_PYTHON" = "1" ] && PACKAGES="$PACKAGES python3-venv python3-pip"
  [ "$WITH_RUBY" = "1" ] && PACKAGES="$PACKAGES ruby-full bundler"
  [ "$WITH_GOLANG" = "1" ] && PACKAGES="$PACKAGES golang-go"
  [ "$WITH_REDIS" = "1" ] && PACKAGES="$PACKAGES redis-server"
  [ "$WITH_RCLONE" = "1" ] && PACKAGES="$PACKAGES rclone"
  [ "$WITH_RSPAMD" = "1" ] && PACKAGES="$PACKAGES rspamd"
  [ "$WITH_CLAMAV" = "1" ] && PACKAGES="$PACKAGES clamav clamav-daemon"
  [ "$WITH_MODSECURITY" = "1" ] && PACKAGES="$PACKAGES libnginx-mod-http-modsecurity modsecurity-crs"
  [ "$WITH_APACHE" = "1" ] && PACKAGES="$PACKAGES apache2"
  [ "$RECORDED_POSTGRES" = "1" ] && PACKAGES="$PACKAGES postgresql"
fi
# Multi-PHP: versioned FPM + CLI + common extensions per flag.
# imagick is attempted separately below (only "if available").
PHP_EXTRA_VERSIONS=""
[ "$WITH_PHP82" = "1" ] && PHP_EXTRA_VERSIONS="$PHP_EXTRA_VERSIONS 8.2"
[ "$WITH_PHP83" = "1" ] && PHP_EXTRA_VERSIONS="$PHP_EXTRA_VERSIONS 8.3"
[ "$WITH_PHP84" = "1" ] && PHP_EXTRA_VERSIONS="$PHP_EXTRA_VERSIONS 8.4"
for _phpv in $PHP_EXTRA_VERSIONS; do
  if [ "$OS_FAMILY" = "el" ]; then
    _p="php$(printf '%s' "$_phpv" | tr -d .)"
    PACKAGES="$PACKAGES ${_p}-php-fpm ${_p}-php-cli ${_p}-php-common ${_p}-php-mysqlnd ${_p}-php-gd ${_p}-php-xml ${_p}-php-mbstring ${_p}-php-zip ${_p}-php-intl ${_p}-php-bcmath ${_p}-php-opcache"
  else
    PACKAGES="$PACKAGES php${_phpv}-fpm php${_phpv}-cli php${_phpv}-common php${_phpv}-mysql php${_phpv}-curl php${_phpv}-gd php${_phpv}-mbstring php${_phpv}-xml php${_phpv}-zip php${_phpv}-intl php${_phpv}-bcmath"
  fi
done
unset _phpv _p
say "Packages: $PACKAGES"
[ -n "$EL_OPTIONAL_PACKAGES" ] && say "Optional EL packages (warn-only if unavailable):$EL_OPTIONAL_PACKAGES"
if [ -n "$PHP_EXTRA_VERSIONS" ]; then
  say "Extra PHP versions:$PHP_EXTRA_VERSIONS (per-website switching;"
  say "panel scans $LIRA_PHP_ETC_ROOT). imagick is attempted per version"
  say "after the main install and skipped honestly if unavailable."
fi
if [ "$WITH_APACHE" = "1" ]; then
  warn "--with-apache: Apache ($APACHE_UNIT) will be installed but left STOPPED and"
  warn "DISABLED with an example template only. nginx stays on port 80;"
  warn "the installer does not disable nginx or change any ports."
fi
if [ "$WITH_OPENLITESPEED" = "1" ]; then
  warn "--with-openlitespeed: OpenLiteSpeed is NOT installed by this"
  warn "script (needs LiteSpeed's own repo). The flag is recorded"
  warn "in the env file and manual steps are printed below."
fi
if [ "$RECORDED_POSTGRES" = "1" ]; then
  say "PostgreSQL: state store on 127.0.0.1:5432 (database/role lirapanel;"
  say "generated password stored only in $ENV_FILE 0600, never printed;"
  say "5432 NOT opened in $FIREWALL_TOOL; API runs the store migration on first start)."
fi
if [ "$RECORDED_MTLS" = "1" ]; then
  say "mTLS: agent listener $LIRA_MTLS_ADDR requires a client certificate"
  say "signed by the CA in $CERT_DIR (existing CA never overwritten);"
  say "8443/tcp will be opened in $FIREWALL_TOOL — restrict it to agent IPs in your"
  say "cloud provider firewall too (see docs/MTLS-REMOTE-AGENTS.md)."
fi
if [ "$WITH_WEBMAIL" = "1" ]; then
  say "Webmail (Open WebMail): installed separately so the package manager"
  say "does not pull in Apache next to nginx; DB/vhost config is"
  say "configured below where the distro layout allows (docs/OS-SUPPORT.md)."
fi
if [ "$WITH_PHPMYADMIN" != "1" ] || [ "$WITH_PHP" != "1" ]; then
  PHPMYADMIN_INSTALLED=0
fi
if [ "$WITH_MARIADB" != "1" ]; then
  warn "--without-mariadb: no local database server. Website database"
  warn "features and phpMyAdmin have nothing local to connect to until"
  warn "you install MariaDB/MySQL or use an external database."
fi
if [ "$WITH_PHP" != "1" ]; then
  warn "--without-php: no base PHP-FPM. PHP websites, webmail,"
  warn "phpMyAdmin (skipped) and WP-CLI will not work until PHP is"
  warn "installed (extra versions still install if requested)."
fi
if [ "$WITH_SSL" != "1" ]; then
  warn "--without-ssl: no Certbot. Panel stays on its self-signed"
  warn "certificate and Let's Encrypt issuance will fail until"
  warn "Certbot is installed (re-run with --with-ssl)."
fi
if [ "$WITH_PHPMYADMIN" != "1" ]; then
  say "phpMyAdmin: skipped (--without-phpmyadmin); /phpmyadmin/ will 404."
fi
if [ "$WITH_FILEMANAGER" != "1" ]; then
  warn "--without-filemanager: LIRA_FEATURE_FILEMANAGER=0 will be"
  warn "recorded and the API will refuse File Manager endpoints."
fi
if [ "$WITH_BACKUPS" != "1" ]; then
  warn "--without-backups: LIRA_FEATURE_BACKUPS=0 will be recorded;"
  warn "backup endpoints are refused and scheduled backups do not run."
  warn "Existing backup files are kept."
fi
if [ "$OS_FAMILY" = "el" ] && [ "$PHPMYADMIN_INSTALLED" != "1" ] && [ "$WITH_PHPMYADMIN" = "1" ] && [ "$WITH_PHP" = "1" ]; then
  say "phpMyAdmin: not auto-installed on EL (EPEL package pulls AppStream"
  say "PHP/httpd). Panel records LIRA_PHPMYADMIN_INSTALLED=0 honestly;"
  say "install it manually if you need it — see docs/OS-SUPPORT.md."
fi

# --- Repositories (OS-guarded: never add a wrong-OS repo) ----------------------
if [ "$OS_FAMILY" = "el" ]; then
  if [ "$OS_ID" = "centos" ] && [ "$OS_MAJOR" = "8" ]; then
    warn "CentOS 8 is EOL: switching base repos to vault.centos.org."
    if [ "$DRY_RUN" = "1" ]; then
      say "[dry-run] sed -i 's/mirrorlist/#mirrorlist/g' /etc/yum.repos.d/CentOS-*.repo"
      say "[dry-run] sed -i 's|#baseurl=http://mirror.centos.org|baseurl=http://vault.centos.org|g' /etc/yum.repos.d/CentOS-*.repo"
    else
      sed -i 's/mirrorlist/#mirrorlist/g' /etc/yum.repos.d/CentOS-*.repo || warn "vault mirrorlist edit failed (continuing)"
      sed -i 's|#baseurl=http://mirror.centos.org|baseurl=http://vault.centos.org|g' /etc/yum.repos.d/CentOS-*.repo || warn "vault baseurl edit failed (continuing)"
      say "+ CentOS 8 repos now point at vault.centos.org (EOL archive)"
    fi
  fi
  say "Enabling EPEL (fail2ban/clamav/certbot/opendkim/rclone live there on EL)."
  run dnf install -y epel-release
  run_ok dnf install -y dnf-plugins-core
  if [ "$OS_MAJOR" = "8" ]; then
    run_ok dnf config-manager --set-enabled powertools
  else
    run_ok dnf config-manager --set-enabled crb
  fi
  if [ "$WITH_PHP" = "1" ] || [ -n "$PHP_EXTRA_VERSIONS" ]; then
    say "Enabling Remi (multi-PHP php82/php83/php84 SCL packages on EL)."
    warn "Remi is a third-party repo — a trust decision, added because"
    warn "LiraPanel's EL PHP layout uses it. Review https://rpms.remirepo.net"
    run dnf install -y "https://rpms.remirepo.net/enterprise/remi-release-${OS_MAJOR}.rpm"
  else
    say "Remi repo skipped (--without-php and no extra PHP versions)."
  fi
  if [ "$WITH_DOCKER" = "1" ]; then
    say "Adding Docker CE repo (docker-ce + compose plugin on EL)."
    run dnf config-manager --add-repo https://download.docker.com/linux/centos/docker-ce.repo
  fi
  run dnf makecache
elif [ "$OS_ID" = "ubuntu" ] && { [ "$WITH_PHP82" = "1" ] || [ "$WITH_PHP84" = "1" ]; }; then
  # Ubuntu only: ondrej/php PPA. Never added on Debian or EL.
  warn "PHP 8.2/8.4 requested on Ubuntu: adding the third-party ondrej/php PPA"
  warn "(Ubuntu 24.04 only ships PHP 8.3). This is a trust decision —"
  warn "the PPA is only added because you passed --with-php82/--with-php84."
  run apt-get update
  run apt-get install -y software-properties-common ca-certificates
  if [ "$OS_VERSION_ID" = "26.04" ]; then
    warn "Ubuntu 26.04 is future/best-effort: the PPA may not publish for"
    warn "it yet. A failure here is a warning; extra PHP may be unavailable."
    run_ok add-apt-repository -y ppa:ondrej/php
  else
    run add-apt-repository -y ppa:ondrej/php
  fi
  say "ondrej/php PPA added. Note: it may also offer newer builds of"
  say "PHP 8.3 packages, and the default 'php' alternative can change;"
  say "the panel PHP-FPM is detected from installed versions below"
  say "(preferring 8.4, then 8.3, then 8.2), not from the 'php' alternative."
elif [ "$OS_ID" = "debian" ]; then
  # Debian only: packages.sury.org. Never added on Ubuntu or EL.
  # Needed for the Debian 11 default PHP and for extra versions the
  # distro does not ship (12 ships 8.2, 13 ships 8.4).
  NEED_SURY=0
  [ "$OS_MAJOR" = "11" ] && [ "$WITH_PHP" = "1" ] && NEED_SURY=1
  for _phpv in $PHP_EXTRA_VERSIONS; do
    [ "$_phpv" != "$PHP_DEFAULT_HINT" ] && NEED_SURY=1
  done
  unset _phpv
  if [ "$NEED_SURY" = "1" ]; then
    warn "Adding packages.sury.org PHP repo for Debian (third-party trust"
    warn "decision; only because the requested/default PHP is not in"
    warn "Debian $OS_MAJOR repos). Review https://packages.sury.org/php/"
    run apt-get update
    run apt-get install -y ca-certificates curl gnupg
    if [ "$DRY_RUN" = "1" ]; then
      say "[dry-run] curl -fsSL https://packages.sury.org/php/apt.gpg -o /usr/share/keyrings/deb.sury.org-php.gpg"
      say "[dry-run] echo 'deb [signed-by=/usr/share/keyrings/deb.sury.org-php.gpg] https://packages.sury.org/php/ ${OS_CODENAME:-<codename>} main' > /etc/apt/sources.list.d/php.list"
    else
      curl -fsSL https://packages.sury.org/php/apt.gpg -o /usr/share/keyrings/deb.sury.org-php.gpg
      printf 'deb [signed-by=/usr/share/keyrings/deb.sury.org-php.gpg] https://packages.sury.org/php/ %s main\n' "$OS_CODENAME" > /etc/apt/sources.list.d/php.list
      say "+ sury PHP repo added for Debian $OS_MAJOR (${OS_CODENAME})"
    fi
  fi
fi

if [ "$OS_FAMILY" = "el" ]; then
  # shellcheck disable=SC2086
  run dnf install -y $PACKAGES
  if [ -n "$EL_OPTIONAL_PACKAGES" ]; then
    # shellcheck disable=SC2086
    run_ok dnf install -y $EL_OPTIONAL_PACKAGES
    say "Optional EL packages attempted:$EL_OPTIONAL_PACKAGES (a warning above means that feature is unavailable from EL repos here — not faked)."
  fi
else
  run apt-get update
  if [ "$WITH_EMAIL" = "1" ]; then
    # Preseed Postfix so apt never stops at the interactive mail config
    # prompt: mail name = this host's FQDN, type = Internet Site.
    if [ "$DRY_RUN" = "1" ]; then
      say "[dry-run] echo \"postfix postfix/mailname string $MAILNAME\" | debconf-set-selections"
      say "[dry-run] echo \"postfix postfix/main_mailer_type select Internet Site\" | debconf-set-selections"
    else
      echo "postfix postfix/mailname string $MAILNAME" | debconf-set-selections || warn "postfix mailname preseed failed (continuing)"
      echo "postfix postfix/main_mailer_type select Internet Site" | debconf-set-selections || warn "postfix mailer-type preseed failed (continuing)"
      say "+ preseeded postfix debconf (mailname=$MAILNAME, type=Internet Site)"
    fi
  fi
  # shellcheck disable=SC2086
  run apt-get install -y $PACKAGES
fi
if [ "$WITH_WEBMAIL" = "1" ]; then
  if [ "$WITH_EMAIL" != "1" ]; then
    warn "--with-webmail without email: webmail will have no local IMAP/SMTP to talk to until you point it at a mail server."
  fi
  if [ "$WITH_PHP" != "1" ]; then
    warn "--with-webmail with --without-php: webmail is a PHP app, so"
    warn "the package manager will pull PHP libraries anyway and it"
    warn "still needs a running PHP-FPM to serve /webmail/."
  fi
  if [ "$OS_FAMILY" = "el" ]; then
    run_ok dnf install -y roundcube
    say "Webmail package attempted from EPEL; config below adapts to the EL layout or warns honestly."
  else
    run_ok apt-get install -y --no-install-recommends roundcube roundcube-sqlite3
    say "Webmail + SQLite installed; config below serves it at /webmail/ on the panel vhost."
  fi
fi

# EL PHP compatibility layout: Remi keeps PHP under /opt/remi + /etc/opt/remi,
# while the panel scans /etc/php/<version> and expects php<v>-fpm units and
# /run/php/php<v>-fpm.sock. Create symlinks (pool dir, extension ini dir,
# CLI/FPM binaries, unit alias, socket via tmpfiles) so one panel layout
# works on every OS. The real Remi paths stay authoritative.
el_php_compat() { # $1 = 8.3
  local _v="$1" _n
  _n="$(printf '%s' "$_v" | tr -d .)"
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] EL PHP $_v compat: mkdir -p /etc/php/$_v/fpm /run/php"
    say "[dry-run]   ln -sfn /etc/opt/remi/php$_n/php-fpm.d /etc/php/$_v/fpm/pool.d"
    say "[dry-run]   ln -sfn /etc/opt/remi/php$_n/php.d /etc/php/$_v/fpm/conf.d (if present)"
    say "[dry-run]   ln -sfn /opt/remi/php$_n/root/usr/bin/php /usr/local/bin/php$_v"
    say "[dry-run]   ln -sfn /usr/lib/systemd/system/php$_n-php-fpm.service /etc/systemd/system/php$_v-fpm.service"
    say "[dry-run]   tmpfiles: L+ /run/php/php$_v-fpm.sock -> /var/opt/remi/php$_n/run/php-fpm/www.sock"
    say "[dry-run]   set Remi www pool user/group/listen.owner to $WEB_USER"
    return 0
  fi
  mkdir -p "/etc/php/$_v/fpm" /run/php /etc/tmpfiles.d
  ln -sfn "/etc/opt/remi/php$_n/php-fpm.d" "/etc/php/$_v/fpm/pool.d"
  [ -d "/etc/opt/remi/php$_n/php.d" ] && ln -sfn "/etc/opt/remi/php$_n/php.d" "/etc/php/$_v/fpm/conf.d"
  [ -x "/opt/remi/php$_n/root/usr/bin/php" ] && ln -sfn "/opt/remi/php$_n/root/usr/bin/php" "/usr/local/bin/php$_v"
  [ -f "/usr/lib/systemd/system/php$_n-php-fpm.service" ] && ln -sfn "/usr/lib/systemd/system/php$_n-php-fpm.service" "/etc/systemd/system/php$_v-fpm.service"
  printf 'd /run/php 0755 root root -\nL+ /run/php/php%s-fpm.sock - - - - /var/opt/remi/php%s/run/php-fpm/www.sock\n' "$_v" "$_n" > "/etc/tmpfiles.d/lirapanel-php$_n.conf"
  systemd-tmpfiles --create "/etc/tmpfiles.d/lirapanel-php$_n.conf" 2>/dev/null || true
  # Remi www pool defaults to user apache; nginx workers are $WEB_USER.
  if [ -f "/etc/opt/remi/php$_n/php-fpm.d/www.conf" ]; then
    sed -i -E "s/^user = .*/user = $WEB_USER/; s/^group = .*/group = $WEB_GROUP/; s/^;?listen.owner = .*/listen.owner = $WEB_USER/; s/^;?listen.group = .*/listen.group = $WEB_GROUP/; s/^;?listen.mode = .*/listen.mode = 0660/" "/etc/opt/remi/php$_n/php-fpm.d/www.conf"
  fi
  say "+ EL PHP $_v compat layout ready (/etc/php/$_v, php$_v-fpm alias, socket symlink)"
}
if [ "$OS_FAMILY" = "el" ]; then
  [ "$WITH_PHP" = "1" ] && el_php_compat 8.3
  for _phpv in $PHP_EXTRA_VERSIONS; do
    [ "$_phpv" != "8.3" ] && el_php_compat "$_phpv"
  done
  unset _phpv
  run_ok systemctl daemon-reload
fi

# --- Detect PHP version ----------------------------------------------------------
step "Detecting PHP version"
# Is phpX.Y-fpm actually installed? A leftover /etc/php/X.Y directory
# is NOT proof (that mismatch pointed the panel vhost's
# phpmyadmin/webmail at a php8.3-fpm.sock that did not exist on a
# PHP-8.4-only VPS -> 502). Proof is any of: the FPM socket exists,
# dpkg says phpX.Y-fpm is installed, or systemd knows the unit.
# (Socket alone is not enough on a fresh install: FPM is started
# further below, after this detection.)
php_fpm_installed() {
  local _v="$1"
  [ -S "$(php_socket_path "$_v")" ] && return 0
  [ -S "/run/php/php${_v}-fpm.sock" ] && return 0
  if [ "$OS_FAMILY" = "el" ]; then
    if command -v rpm >/dev/null 2>&1; then
      rpm -q "php$(printf '%s' "$_v" | tr -d .)-php-fpm" >/dev/null 2>&1 && return 0
    fi
  elif command -v dpkg-query >/dev/null 2>&1; then
    [ "$(dpkg-query -W -f='${Status}' "php${_v}-fpm" 2>/dev/null || true)" = "install ok installed" ] && return 0
  fi
  if command -v systemctl >/dev/null 2>&1; then
    systemctl cat "$(php_service_name "$_v").service" >/dev/null 2>&1 && return 0
    systemctl cat "php${_v}-fpm.service" >/dev/null 2>&1 && return 0
  fi
  return 1
}
PHP_VERSION=""
# Mocked-OS dry-run (tests): do not probe this host's PHP at all — the
# plan is newest requested extra version, else the OS default hint.
if [ "$DRY_RUN" = "1" ] && [ "$OS_RELEASE_FILE" != "/etc/os-release" ]; then
  for _phpv in 8.4 8.3 8.2; do
    case " $PHP_EXTRA_VERSIONS " in
      *" $_phpv "*) PHP_VERSION="$_phpv"; break ;;
    esac
  done
  unset _phpv
  if [ -z "$PHP_VERSION" ]; then
    case "$PHP_DEFAULT_HINT" in
      [0-9].[0-9]) PHP_VERSION="$PHP_DEFAULT_HINT" ;;
      *) PHP_VERSION="8.3" ;;
    esac
  fi
  say "[dry-run] Mocked OS plan: panel default PHP $PHP_VERSION on $OS_LABEL."
fi
# Panel default PHP: newest installed FPM, preferring 8.4, then 8.3,
# then 8.2. Per-website versions are chosen in the panel from
# $LIRA_PHP_ETC_ROOT. In --dry-run nothing was apt-installed, so a
# requested --with-phpXX counts as would-be-installed for the preview.
for _phpv in 8.4 8.3 8.2; do
  [ -n "$PHP_VERSION" ] && break
  if php_fpm_installed "$_phpv"; then
    PHP_VERSION="$_phpv"; break
  fi
  if [ "$DRY_RUN" = "1" ]; then
    case "$_phpv" in
      8.4) [ "$WITH_PHP84" = "1" ] && { PHP_VERSION="8.4"; break; } ;;
      8.3) [ "$WITH_PHP83" = "1" ] && { PHP_VERSION="8.3"; break; } ;;
      8.2) [ "$WITH_PHP82" = "1" ] && { PHP_VERSION="8.2"; break; } ;;
    esac
  fi
done
unset _phpv
if [ -z "$PHP_VERSION" ] && command -v php >/dev/null 2>&1; then
  _php_cli="$(php -r 'echo PHP_MAJOR_VERSION.".".PHP_MINOR_VERSION;' 2>/dev/null || true)"
  # Only trust the CLI version if its FPM is really there too.
  if [ -n "$_php_cli" ] && { php_fpm_installed "$_php_cli" || [ -d "$LIRA_PHP_ETC_ROOT/$_php_cli/fpm" ]; }; then
    PHP_VERSION="$_php_cli"
  fi
  unset _php_cli
fi
if [ -z "$PHP_VERSION" ] && [ -d "$LIRA_PHP_ETC_ROOT" ]; then
  for _phpv in $(ls "$LIRA_PHP_ETC_ROOT" 2>/dev/null | sort -Vr); do
    if php_fpm_installed "$_phpv"; then
      PHP_VERSION="$_phpv"; break
    fi
  done
  unset _phpv
fi
if [ -z "$PHP_VERSION" ]; then
  case "$PHP_DEFAULT_HINT" in
    [0-9].[0-9]) PHP_VERSION="$PHP_DEFAULT_HINT" ;;
    *) PHP_VERSION="8.3" ;;
  esac
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] PHP-FPM not installed here yet; on $OS_LABEL the installer"
    say "[dry-run] would detect the installed PHP-FPM (preferring 8.4, then"
    say "[dry-run] 8.3, then 8.2) after $PKG_MANAGER. Assuming $PHP_VERSION for this preview."
  else
    warn "could not detect an installed PHP-FPM version; assuming $PHP_VERSION."
    warn "Check: systemctl list-units '*php*fpm*'; ls /etc/php"
  fi
fi
if [ "$WITH_PHP" != "1" ] && [ -z "$PHP_EXTRA_VERSIONS" ]; then
  warn "Base PHP skipped (--without-php): no PHP-FPM will be installed"
  warn "or started by this run; the PHP $PHP_VERSION paths recorded in"
  warn "the env file are placeholders until PHP is installed."
fi
PHP_FPM_SERVICE="$(php_service_name "$PHP_VERSION")"
PHP_FPM_SOCK="$(php_socket_path "$PHP_VERSION")"
PHP_POOL_DIR="$(php_pool_dir "$PHP_VERSION")"
say "PHP version: $PHP_VERSION (service $PHP_FPM_SERVICE, socket $PHP_FPM_SOCK)"

# --- System user -----------------------------------------------------------------
step "Creating lirapanel system user (if missing)"
if id lirapanel >/dev/null 2>&1; then
  say "User 'lirapanel' already exists — keeping it."
else
  run useradd --system --home-dir "$STATE_DIR" --shell "$(command -v nologin || echo /usr/sbin/nologin)" lirapanel
fi

if [ "$WITH_EMAIL" = "1" ]; then
  step "Creating vmail system user (uid/gid 5000, owns all mailboxes)"
  if id vmail >/dev/null 2>&1; then
    say "User 'vmail' already exists (uid $(id -u vmail), gid $(id -g vmail)) — keeping it."
    if [ "$(id -u vmail)" != "5000" ]; then
      warn "vmail uid is not 5000 but Postfix virtual_uid_maps is static:5000 — align them or mail delivery will fail."
    fi
  elif getent passwd 5000 >/dev/null 2>&1 || getent group 5000 >/dev/null 2>&1; then
    warn "uid/gid 5000 is already taken by another account — NOT creating vmail with a different id."
    warn "Create it yourself with matching ids, then re-run: groupadd -g 5000 vmail && useradd -u 5000 -g vmail -d $LIRA_MAIL_ROOT -s $(command -v nologin || echo /usr/sbin/nologin) vmail"
  else
    run groupadd -g 5000 vmail
    run useradd --system -u 5000 -g vmail --home-dir "$LIRA_MAIL_ROOT" --shell "$(command -v nologin || echo /usr/sbin/nologin)" vmail
  fi
fi

# --- Directories -------------------------------------------------------------------
step "Creating directories"
run mkdir -p "$INSTALL_PREFIX/bin" "$INSTALL_PREFIX/web" \
  "$BACKUP_DIR" "$CONFIG_DIR" "$WEB_ROOT" "$STATE_DIR/docker-stacks" \
  "$NGINX_AVAILABLE" "$NGINX_ENABLED" \
  "$LIRA_APP_ROOT" "$LIRA_PLUGIN_DIR" "$LIRA_FASTCGI_CACHE_DIR" "$LIRA_SYSTEMD_DIR"
run chmod 0755 "$LIRA_APP_ROOT"
run chmod 0750 "$LIRA_PLUGIN_DIR"
run chmod 0755 "$LIRA_FASTCGI_CACHE_DIR"
# nginx workers ($WEB_USER) write the FastCGI cache; the API (root) purges it.
if id "$WEB_USER" >/dev/null 2>&1 || [ "$DRY_RUN" = "1" ]; then
  run_ok chown "$WEB_USER:$WEB_GROUP" "$LIRA_FASTCGI_CACHE_DIR"
fi
run mkdir -p "$CERT_DIR"
run chmod 0700 "$CERT_DIR"
run chmod 0750 "$CONFIG_DIR"
run chmod 0750 "$STATE_DIR"
run chmod 0750 "$STATE_DIR/docker-stacks"
if [ "$DRY_RUN" != "1" ]; then
  chown lirapanel:lirapanel "$STATE_DIR" "$BACKUP_DIR" || true
else
  say "[dry-run] chown lirapanel:lirapanel $STATE_DIR $BACKUP_DIR"
fi

# --- Binaries + web UI ---------------------------------------------------------------
step "Installing LiraPanel binaries and web UI to $INSTALL_PREFIX"
run install -m 0755 "$RELEASE_DIR/bin/lirapanel-api" "$INSTALL_PREFIX/bin/lirapanel-api"
run install -m 0755 "$RELEASE_DIR/bin/lirapanel-agent" "$INSTALL_PREFIX/bin/lirapanel-agent"
if [ "$DRY_RUN" = "1" ]; then
  say "[dry-run] rm -rf $INSTALL_PREFIX/web/dist && cp -a $RELEASE_DIR/web/dist $INSTALL_PREFIX/web/dist"
else
  rm -rf "$INSTALL_PREFIX/web/dist"
  cp -a "$RELEASE_DIR/web/dist" "$INSTALL_PREFIX/web/dist"
  say "+ copied web UI to $INSTALL_PREFIX/web/dist"
fi

# --- Secrets: admin password + agent token --------------------------------------------
step "Writing configuration ($ENV_FILE, permissions 0600)"

gen_secret() {
  # $1 = length. Alphanumeric only, so it is safe in env files and shells.
  local len="$1" out=""
  if command -v openssl >/dev/null 2>&1; then
    out="$(openssl rand -base64 64 2>/dev/null | tr -dc 'A-Za-z0-9' | head -c "$len" || true)"
  fi
  if [ "${#out}" -lt "$len" ]; then
    out="$(tr -dc 'A-Za-z0-9' < /dev/urandom | head -c "$len")"
  fi
  printf '%s' "$out"
}

# env_value() is defined near the top (paths section).

ADMIN_PASSWORD=""
SHOW_PASSWORD=0
if [ "$EXISTING_INSTALL" = "1" ]; then
  # Never regenerate: the password only seeds the very first run, and the
  # real (possibly changed) password lives in state.json.
  ADMIN_PASSWORD="$(env_value LIRAPANEL_ADMIN_PASSWORD)"
  if [ -z "$ADMIN_PASSWORD" ]; then
    ADMIN_PASSWORD="unchanged-existing-install"
  fi
  EXISTING_EMAIL="$(env_value LIRAPANEL_ADMIN_EMAIL)"
  if [ -n "$EXISTING_EMAIL" ] && [ "$ADMIN_EMAIL_SET" != "1" ]; then
    ADMIN_EMAIL="$EXISTING_EMAIL"
  fi
  say "Existing install detected, admin password unchanged (not printed again)."
elif [ -f "$ENV_FILE" ] && [ -n "$(env_value LIRAPANEL_ADMIN_PASSWORD)" ]; then
  # Re-run before first successful start: reuse the already-generated
  # password instead of silently changing it.
  ADMIN_PASSWORD="$(env_value LIRAPANEL_ADMIN_PASSWORD)"
  EXISTING_EMAIL="$(env_value LIRAPANEL_ADMIN_EMAIL)"
  if [ -n "$EXISTING_EMAIL" ] && [ "$ADMIN_EMAIL_SET" != "1" ]; then
    ADMIN_EMAIL="$EXISTING_EMAIL"
  fi
  SHOW_PASSWORD=1
  say "Found a previous (not yet started) install config — reusing its admin password."
else
  if [ "$DRY_RUN" = "1" ]; then
    ADMIN_PASSWORD="(generated at install time — 20 characters, shown once)"
  else
    ADMIN_PASSWORD="$(gen_secret 20)"
  fi
  SHOW_PASSWORD=1
  say "Generated a new 20-character admin password (shown once at the end)."
fi

# v0.9.0: decide DATABASE_URL + mTLS env lines. Secrets are never
# printed: dry-run shows a redacted placeholder, and the real value
# goes only into the 0600 env file (not the terminal, not the log).
DATABASE_URL_TO_WRITE=""
DATABASE_URL_DISPLAY="(not set — JSON state file store)"
PG_LOCAL_PASSWORD=""
PG_CUSTOM_URL=0
if [ "$RECORDED_POSTGRES" = "1" ]; then
  if [ -n "$EXISTING_DATABASE_URL" ]; then
    # Preserve exactly; never overwrite or print an existing value.
    DATABASE_URL_TO_WRITE="$EXISTING_DATABASE_URL"
    DATABASE_URL_DISPLAY="<existing value preserved, not printed>"
    case "$EXISTING_DATABASE_URL" in
      postgres://lirapanel:*@127.0.0.1:5432/lirapanel*|postgresql://lirapanel:*@127.0.0.1:5432/lirapanel*)
        _pg_rest="${EXISTING_DATABASE_URL#*://lirapanel:}"
        PG_LOCAL_PASSWORD="${_pg_rest%%@*}"
        case "$PG_LOCAL_PASSWORD" in
          *[!A-Za-z0-9]*|"") PG_LOCAL_PASSWORD=""; PG_CUSTOM_URL=1 ;;
        esac
        unset _pg_rest ;;
      *) PG_CUSTOM_URL=1 ;;
    esac
  elif [ "$DRY_RUN" = "1" ]; then
    DATABASE_URL_DISPLAY="postgres://lirapanel:<generated-password-stored-only-in-env-file>@127.0.0.1:5432/lirapanel?sslmode=disable"
  else
    PG_LOCAL_PASSWORD="$(gen_secret 32)"
    DATABASE_URL_TO_WRITE="postgres://lirapanel:${PG_LOCAL_PASSWORD}@127.0.0.1:5432/lirapanel?sslmode=disable"
    DATABASE_URL_DISPLAY="postgres://lirapanel:<generated, stored only in $ENV_FILE>@127.0.0.1:5432/lirapanel?sslmode=disable"
  fi
fi
# v1.2.0: panel hostname chosen above is recorded in the env file;
# the API applies it to its panel_hostname setting on start (only
# when it changes, so a later in-panel change is never reverted).
# LIRA_PANEL_HTTPS=1 only when a Let's Encrypt cert for the hostname
# already exists here; a successful SSL attempt below updates it.
PANEL_HTTPS_ENV=0
if [ -n "$INSTALL_PANEL_HOSTNAME" ] && \
   [ -f "/etc/letsencrypt/live/$INSTALL_PANEL_HOSTNAME/fullchain.pem" ] && \
   [ -f "/etc/letsencrypt/live/$INSTALL_PANEL_HOSTNAME/privkey.pem" ]; then
  PANEL_HTTPS_ENV=1
fi
EXTRA_ENV_LINES="LIRA_MTLS_ENABLED=$RECORDED_MTLS
LIRA_MTLS_ADDR=$LIRA_MTLS_ADDR
LIRA_TLS_CERT=$LIRA_TLS_CERT
LIRA_TLS_KEY=$LIRA_TLS_KEY
LIRA_CA_CERT=$LIRA_CA_CERT"
if [ "$RECORDED_POSTGRES" = "1" ] && [ -n "$DATABASE_URL_TO_WRITE" ]; then
  EXTRA_ENV_LINES="DATABASE_URL=$DATABASE_URL_TO_WRITE
$EXTRA_ENV_LINES"
fi
# rc26: the Roundcube login bridge fetches webmail server-side over
# plain HTTP (default Go http.Client, no InsecureSkipVerify), so it
# uses the 127.0.0.1-only internal vhost on 8081 — the public panel
# ports are HTTPS (2087/2083) and 8080 is now just a redirect. An
# existing custom LIRA_ROUNDCUBE_INTERNAL_URL is kept; the old
# installer default (127.0.0.1:8080) is migrated to 8081.
LIRA_ROUNDCUBE_INTERNAL_URL="http://127.0.0.1:8081/webmail"
_existing_rc_url="$(env_value LIRA_ROUNDCUBE_INTERNAL_URL)"
case "$_existing_rc_url" in
  ""|http://127.0.0.1:8080/webmail|http://127.0.0.1:8080/webmail/)
    if [ -n "$_existing_rc_url" ]; then
      say "Migrating LIRA_ROUNDCUBE_INTERNAL_URL from the old 8080 panel port to the internal 8081 bridge vhost."
    fi
    ;;
  *)
    LIRA_ROUNDCUBE_INTERNAL_URL="$_existing_rc_url"
    say "Keeping existing custom LIRA_ROUNDCUBE_INTERNAL_URL (value not printed)."
    ;;
esac
unset _existing_rc_url
# Preserve any other KEY=value lines already in the env file (custom
# vars this installer does not manage). Names may be shown; values not.
# LIRA_ROUNDCUBE_INTERNAL_URL is installer-managed above and must not
# be preserved as a duplicate (systemd EnvironmentFile: last wins).
PRESERVED_ENV_LINES=""
PRESERVED_ENV_NAMES=""
if [ -f "$ENV_FILE" ]; then
  PRESERVED_ENV_LINES="$(grep -E '^[A-Za-z_][A-Za-z0-9_]*=' "$ENV_FILE" | grep -vE '^(LIRA_API_ADDR|LIRA_TRUST_PROXY|VELO_[A-Z_]*|VELOPANEL_[A-Z_]*|LIRAPANEL_STATE|LIRAPANEL_ADMIN_EMAIL|LIRAPANEL_ADMIN_PASSWORD|LIRA_WEB_DIST|LIRA_WEB_ROOT|LIRA_NGINX_SITES_AVAILABLE|LIRA_NGINX_SITES_ENABLED|LIRA_PHP_FPM_SOCK|LIRA_PHP_FPM_SERVICE|LIRA_PHP_POOL_DIR|LIRA_SYSTEMCTL_BIN|LIRA_BACKUP_DIR|LIRA_CRON_FILE|LIRA_AGENT_ADDR|LIRA_AGENT_TOKEN_FILE|LIRA_MAIL_ROOT|LIRA_POSTFIX_DIR|LIRA_DOVECOT_DIR|LIRA_OPENDKIM_DIR|LIRA_BIND_DIR|LIRA_VSFTPD_DIR|LIRA_SSH_AUTHORIZED_KEYS|LIRA_APP_ROOT|LIRA_SYSTEMD_DIR|LIRA_PLUGIN_DIR|LIRA_FASTCGI_CACHE_DIR|LIRA_PHP_ETC_ROOT|LIRA_WITH_APACHE|LIRA_WITH_OPENLITESPEED|LIRA_WITH_FAIL2BAN|LIRA_WITH_CLAMAV|LIRA_WITH_NGINX|LIRA_WITH_MARIADB|LIRA_WITH_PHPMYADMIN|LIRA_WITH_PHP|LIRA_WITH_SSL|LIRA_FEATURE_FILEMANAGER|LIRA_FEATURE_BACKUPS|LIRA_OS_ID|LIRA_OS_VERSION_ID|LIRA_OS_FAMILY|LIRA_PKG_MANAGER|LIRA_FIREWALL_TOOL|LIRA_WEB_USER|LIRA_WEB_GROUP|LIRA_BIND_UNIT|LIRA_BIND_CONF_DIR|LIRA_REDIS_UNIT|LIRA_CLAMAV_UNIT|LIRA_APACHE_UNIT|LIRA_PHPMYADMIN_INSTALLED|LIRA_WEBMAIL_INSTALLED|DATABASE_URL|LIRA_MTLS_ENABLED|LIRA_MTLS_ADDR|LIRA_TLS_CERT|LIRA_TLS_KEY|LIRA_CA_CERT|LIRA_ROUNDCUBE_INTERNAL_URL|LIRA_PANEL_HOSTNAME|LIRA_PANEL_HTTPS)=' || true)"
  if [ -n "$PRESERVED_ENV_LINES" ]; then
    PRESERVED_ENV_NAMES="$(printf '%s\n' "$PRESERVED_ENV_LINES" | cut -d= -f1 | tr '\n' ' ')"
  fi
fi

if [ "$DRY_RUN" = "1" ]; then
  cat <<EOF
[dry-run] Would write $ENV_FILE (0600) with:
  LIRA_API_ADDR=127.0.0.1:8090
  LIRA_TRUST_PROXY=1
  LIRAPANEL_STATE=$STATE_FILE
  LIRAPANEL_ADMIN_EMAIL=$ADMIN_EMAIL
  LIRAPANEL_ADMIN_PASSWORD=$ADMIN_PASSWORD
  LIRA_WEB_DIST=$INSTALL_PREFIX/web/dist
  LIRA_WEB_ROOT=$WEB_ROOT
  LIRA_NGINX_SITES_AVAILABLE=$NGINX_AVAILABLE
  LIRA_NGINX_SITES_ENABLED=$NGINX_ENABLED
  LIRA_PHP_FPM_SOCK=$PHP_FPM_SOCK
  LIRA_PHP_FPM_SERVICE=$PHP_FPM_SERVICE
  LIRA_PHP_POOL_DIR=$PHP_POOL_DIR
  LIRA_SYSTEMCTL_BIN=/usr/bin/systemctl
  LIRA_BACKUP_DIR=$BACKUP_DIR
  LIRA_CRON_FILE=/etc/cron.d/lirapanel
  LIRA_AGENT_ADDR=127.0.0.1:8091
  LIRA_AGENT_TOKEN_FILE=$AGENT_TOKEN_FILE
  LIRA_MAIL_ROOT=$LIRA_MAIL_ROOT
  LIRA_POSTFIX_DIR=$LIRA_POSTFIX_DIR
  LIRA_DOVECOT_DIR=$LIRA_DOVECOT_DIR
  LIRA_OPENDKIM_DIR=$LIRA_OPENDKIM_DIR
  LIRA_BIND_DIR=$LIRA_BIND_DIR
  LIRA_VSFTPD_DIR=$LIRA_VSFTPD_DIR
  LIRA_SSH_AUTHORIZED_KEYS=$LIRA_SSH_AUTHORIZED_KEYS
  LIRA_APP_ROOT=$LIRA_APP_ROOT
  LIRA_SYSTEMD_DIR=$LIRA_SYSTEMD_DIR
  LIRA_PLUGIN_DIR=$LIRA_PLUGIN_DIR
  LIRA_FASTCGI_CACHE_DIR=$LIRA_FASTCGI_CACHE_DIR
  LIRA_PHP_ETC_ROOT=$LIRA_PHP_ETC_ROOT
  LIRA_WITH_APACHE=$RECORDED_APACHE
  LIRA_WITH_OPENLITESPEED=$RECORDED_OPENLITESPEED
  LIRA_WITH_FAIL2BAN=$WITH_FAIL2BAN
  LIRA_WITH_CLAMAV=$WITH_CLAMAV
  LIRA_WITH_NGINX=$WITH_NGINX
  LIRA_WITH_MARIADB=$WITH_MARIADB
  LIRA_WITH_PHP=$WITH_PHP
  LIRA_WITH_SSL=$WITH_SSL
  LIRA_WITH_PHPMYADMIN=$WITH_PHPMYADMIN
  LIRA_FEATURE_FILEMANAGER=$WITH_FILEMANAGER
  LIRA_FEATURE_BACKUPS=$WITH_BACKUPS
  LIRA_OS_ID=$OS_ID
  LIRA_OS_VERSION_ID=$OS_VERSION_ID
  LIRA_OS_FAMILY=$OS_FAMILY
  LIRA_PKG_MANAGER=$PKG_MANAGER
  LIRA_FIREWALL_TOOL=$FIREWALL_TOOL
  LIRA_WEB_USER=$WEB_USER
  LIRA_WEB_GROUP=$WEB_GROUP
  LIRA_BIND_UNIT=$BIND_UNIT
  LIRA_BIND_CONF_DIR=$(dirname "$BIND_CONF_FILE")
  LIRA_REDIS_UNIT=$REDIS_UNIT
  LIRA_CLAMAV_UNIT=$CLAMAV_UNIT
  LIRA_APACHE_UNIT=$APACHE_UNIT
  LIRA_PHPMYADMIN_INSTALLED=$PHPMYADMIN_INSTALLED
  DATABASE_URL=$DATABASE_URL_DISPLAY
  LIRA_MTLS_ENABLED=$RECORDED_MTLS
  LIRA_MTLS_ADDR=$LIRA_MTLS_ADDR
  LIRA_TLS_CERT=$LIRA_TLS_CERT
  LIRA_TLS_KEY=$LIRA_TLS_KEY
  LIRA_CA_CERT=$LIRA_CA_CERT
  LIRA_PANEL_HOSTNAME=$INSTALL_PANEL_HOSTNAME
  LIRA_PANEL_HTTPS=$PANEL_HTTPS_ENV
  LIRA_WEBMAIL_URL=/webmail/
  LIRA_ROUNDCUBE_INTERNAL_URL=$LIRA_ROUNDCUBE_INTERNAL_URL
  LIRA_PHPMYADMIN_URL=/phpmyadmin/
[dry-run] (On upgrade, existing values above are preserved as-is,
[dry-run]  incl. DATABASE_URL/mTLS vars; secret values never printed.
[dry-run]  Other existing env vars preserved by name: ${PRESERVED_ENV_NAMES:-none})
[dry-run] Would create $AGENT_TOKEN_FILE (0600) with a random token if missing (kept if it already exists).
EOF
else
  umask 077
  cat > "$ENV_FILE" <<EOF
# LiraPanel v$VERSION configuration — written by install.sh. Keep private (0600).
# LIRAPANEL_ADMIN_PASSWORD only seeds the admin account on the very first run.
LIRA_API_ADDR=127.0.0.1:8090
# Panel nginx overwrites X-Forwarded-For with the real client IP, so
# the API may trust it. Remove/set 0 if you put another proxy/CDN in
# front that does not overwrite the header (see docs/SECURITY-HARDENING.md).
LIRA_TRUST_PROXY=1
LIRAPANEL_STATE=$STATE_FILE
LIRAPANEL_ADMIN_EMAIL=$ADMIN_EMAIL
LIRAPANEL_ADMIN_PASSWORD=$ADMIN_PASSWORD
LIRA_WEB_DIST=$INSTALL_PREFIX/web/dist
LIRA_WEB_ROOT=$WEB_ROOT
LIRA_NGINX_SITES_AVAILABLE=$NGINX_AVAILABLE
LIRA_NGINX_SITES_ENABLED=$NGINX_ENABLED
LIRA_PHP_FPM_SOCK=$PHP_FPM_SOCK
LIRA_PHP_FPM_SERVICE=$PHP_FPM_SERVICE
LIRA_PHP_POOL_DIR=$PHP_POOL_DIR
LIRA_SYSTEMCTL_BIN=/usr/bin/systemctl
LIRA_BACKUP_DIR=$BACKUP_DIR
LIRA_CRON_FILE=/etc/cron.d/lirapanel
LIRA_AGENT_ADDR=127.0.0.1:8091
LIRA_AGENT_TOKEN_FILE=$AGENT_TOKEN_FILE
LIRA_MAIL_ROOT=$LIRA_MAIL_ROOT
LIRA_POSTFIX_DIR=$LIRA_POSTFIX_DIR
LIRA_DOVECOT_DIR=$LIRA_DOVECOT_DIR
LIRA_OPENDKIM_DIR=$LIRA_OPENDKIM_DIR
LIRA_BIND_DIR=$LIRA_BIND_DIR
LIRA_VSFTPD_DIR=$LIRA_VSFTPD_DIR
LIRA_SSH_AUTHORIZED_KEYS=$LIRA_SSH_AUTHORIZED_KEYS
LIRA_APP_ROOT=$LIRA_APP_ROOT
LIRA_SYSTEMD_DIR=$LIRA_SYSTEMD_DIR
LIRA_PLUGIN_DIR=$LIRA_PLUGIN_DIR
LIRA_FASTCGI_CACHE_DIR=$LIRA_FASTCGI_CACHE_DIR
LIRA_PHP_ETC_ROOT=$LIRA_PHP_ETC_ROOT
LIRA_WITH_APACHE=$RECORDED_APACHE
LIRA_WITH_OPENLITESPEED=$RECORDED_OPENLITESPEED
LIRA_WITH_FAIL2BAN=$WITH_FAIL2BAN
LIRA_WITH_CLAMAV=$WITH_CLAMAV
LIRA_WITH_NGINX=$WITH_NGINX
LIRA_WITH_MARIADB=$WITH_MARIADB
LIRA_WITH_PHP=$WITH_PHP
LIRA_WITH_SSL=$WITH_SSL
LIRA_WITH_PHPMYADMIN=$WITH_PHPMYADMIN
LIRA_FEATURE_FILEMANAGER=$WITH_FILEMANAGER
LIRA_FEATURE_BACKUPS=$WITH_BACKUPS
LIRA_OS_ID=$OS_ID
LIRA_OS_VERSION_ID=$OS_VERSION_ID
LIRA_OS_FAMILY=$OS_FAMILY
LIRA_PKG_MANAGER=$PKG_MANAGER
LIRA_FIREWALL_TOOL=$FIREWALL_TOOL
LIRA_WEB_USER=$WEB_USER
LIRA_WEB_GROUP=$WEB_GROUP
LIRA_BIND_UNIT=$BIND_UNIT
LIRA_BIND_CONF_DIR=$(dirname "$BIND_CONF_FILE")
LIRA_REDIS_UNIT=$REDIS_UNIT
LIRA_CLAMAV_UNIT=$CLAMAV_UNIT
LIRA_APACHE_UNIT=$APACHE_UNIT
LIRA_WEBMAIL_INSTALLED=$WITH_WEBMAIL
LIRA_PANEL_HOSTNAME=$INSTALL_PANEL_HOSTNAME
LIRA_PANEL_HTTPS=$PANEL_HTTPS_ENV
LIRA_WEBMAIL_URL=/webmail/
LIRA_ROUNDCUBE_INTERNAL_URL=$LIRA_ROUNDCUBE_INTERNAL_URL
LIRA_PHPMYADMIN_INSTALLED=$PHPMYADMIN_INSTALLED
LIRA_PHPMYADMIN_URL=/phpmyadmin/
$EXTRA_ENV_LINES
EOF
  if [ -n "$PRESERVED_ENV_LINES" ]; then
    printf '# Preserved custom vars from the previous env file (upgrade).\n%s\n' "$PRESERVED_ENV_LINES" >> "$ENV_FILE"
    say "+ preserved existing custom env vars (names only): $PRESERVED_ENV_NAMES"
  fi
  chmod 0600 "$ENV_FILE"
  say "+ wrote $ENV_FILE (0600)"

  if [ -s "$AGENT_TOKEN_FILE" ]; then
    say "Agent token already exists — keeping it ($AGENT_TOKEN_FILE)."
  else
    gen_secret 48 > "$AGENT_TOKEN_FILE"
    printf '\n' >> "$AGENT_TOKEN_FILE"
    say "+ generated agent token ($AGENT_TOKEN_FILE, 0600, not printed)"
  fi
  chmod 0600 "$AGENT_TOKEN_FILE"
fi


# --- v0.9.0: PostgreSQL state store + mTLS agent listener --------------------
# Runs before the systemd units are (re)started, so on first start the
# API can run its PostgreSQL store migration and bind the mTLS listener.
step "State store + agent transport (PostgreSQL / mTLS)"

if [ "$RECORDED_POSTGRES" = "1" ]; then
  if [ "$PG_CUSTOM_URL" = "1" ]; then
    say "PostgreSQL: existing custom/external DATABASE_URL preserved untouched"
    say "(value not printed). Local role/database creation is skipped — make"
    say "sure that database is reachable from this server. The API runs its"
    say "store migration on first start. Port 5432 is NOT opened in UFW."
  elif [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would run: systemctl enable --now postgresql"
    say "[dry-run] Would create/alter PostgreSQL role 'lirapanel' with a"
    say "[dry-run] generated password passed via SQL on stdin (never printed,"
    say "[dry-run] never in argv, never in the install log), and create"
    say "[dry-run] database 'lirapanel' owned by that role if absent."
    say "[dry-run] DATABASE_URL (with that password) is stored only in"
    say "[dry-run] $ENV_FILE (0600). No password is printed in dry-run."
    say "[dry-run] The API runs its store migration on first start"
    say "[dry-run] (JSONB state table; see docs/POSTGRES-STORE.md)."
    say "[dry-run] Port 5432 would NOT be opened in $FIREWALL_TOOL (127.0.0.1 only)."
    [ "$OS_FAMILY" = "el" ] && say "[dry-run] EL: postgresql-setup --initdb first if the data dir is empty."
  else
    if [ "$OS_FAMILY" = "el" ] && [ ! -s /var/lib/pgsql/data/PG_VERSION ]; then
      # EL postgresql-server does not auto-initialise the cluster.
      run_ok postgresql-setup --initdb
    fi
    run systemctl enable --now postgresql
    if ! command -v runuser >/dev/null 2>&1 || ! command -v psql >/dev/null 2>&1; then
      echo "PostgreSQL client tools (runuser/psql) not found after $PKG_MANAGER install." >&2
      echo "Check: systemctl status postgresql" >&2
      exit 1
    fi
    # Password goes via stdin SQL only: not argv, not echoed, not logged.
    # It is alphanumeric (gen_secret / parsed installer URL), so quoting
    # it as a SQL string literal here is safe.
    runuser -u postgres -- psql -v ON_ERROR_STOP=1 -d postgres <<SQL
DO \$\$ BEGIN
  IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'lirapanel') THEN
    ALTER ROLE lirapanel LOGIN PASSWORD '$PG_LOCAL_PASSWORD';
  ELSE
    CREATE ROLE lirapanel LOGIN PASSWORD '$PG_LOCAL_PASSWORD';
  END IF;
END \$\$;
SELECT 'CREATE DATABASE lirapanel OWNER lirapanel'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'lirapanel')
\\gexec
ALTER DATABASE lirapanel OWNER TO lirapanel;
SQL
    say "+ PostgreSQL role/database 'lirapanel' ready on 127.0.0.1:5432"
    say "  (password stored only in $ENV_FILE, 0600, not printed;"
    say "   API runs the store migration on first start; 5432 not in $FIREWALL_TOOL)"
  fi
else
  say "PostgreSQL store: off (JSON state file $STATE_FILE)."
  say "Enable later with: sudo bash install.sh --with-postgres"
fi

LIRA_CA_KEY="$(dirname "$LIRA_CA_CERT")/ca.key"
if [ "$RECORDED_MTLS" = "1" ]; then
  if [ "$DRY_RUN" = "1" ]; then
    if [ -f "$LIRA_CA_CERT" ] && [ -f "$LIRA_CA_KEY" ]; then
      say "[dry-run] Existing CA found ($LIRA_CA_CERT + ca.key) — would REUSE"
      say "[dry-run] it. An existing CA is never overwritten on upgrade."
    elif [ -f "$LIRA_CA_CERT" ] || [ -f "$LIRA_CA_KEY" ]; then
      warn "[dry-run] Partial CA in $CERT_DIR (only one of ca.crt/ca.key)."
      warn "[dry-run] A real install would STOP here rather than overwrite:"
      warn "[dry-run] restore the missing file from backup, or move the"
      warn "[dry-run] partial CA aside yourself and re-run (agents must then"
      warn "[dry-run] be re-enrolled with certificates from the new CA)."
    else
      say "[dry-run] Would generate CA (EC P-256, 10 years, CA:TRUE"
      say "[dry-run] pathlen:0) with openssl into $CERT_DIR:"
      say "[dry-run]   openssl ecparam -genkey -name prime256v1 -out ca.key (0600)"
      say "[dry-run]   openssl req -x509 -key ca.key -days 3650 -out ca.crt"
      say "[dry-run]     -subj '/CN=LiraPanel Agent CA'"
    fi
    if [ -f "$LIRA_TLS_CERT" ] && [ -f "$LIRA_TLS_KEY" ]; then
      say "[dry-run] Existing server certificate ($LIRA_TLS_CERT) — would reuse."
    elif [ -f "$LIRA_TLS_CERT" ] || [ -f "$LIRA_TLS_KEY" ]; then
      warn "[dry-run] Partial server certificate in $CERT_DIR — a real"
      warn "[dry-run] install would STOP rather than overwrite either file."
    else
      say "[dry-run] Would generate server key + certificate (EC P-256,"
      say "[dry-run] 730 days, CN=$MAILNAME, SAN DNS:$MAILNAME + IP:127.0.0.1,"
      say "[dry-run] serverAuth) signed by the CA: $LIRA_TLS_CERT /"
      say "[dry-run] $LIRA_TLS_KEY (key 0600, $CERT_DIR 0700)."
    fi
    say "[dry-run] Env: LIRA_MTLS_ENABLED=1 LIRA_MTLS_ADDR=$LIRA_MTLS_ADDR"
    say "[dry-run]      LIRA_TLS_CERT=$LIRA_TLS_CERT"
    say "[dry-run]      LIRA_TLS_KEY=$LIRA_TLS_KEY LIRA_CA_CERT=$LIRA_CA_CERT"
    say "[dry-run] Would open 8443/tcp in $FIREWALL_TOOL (firewall step below)."
  else
    run mkdir -p "$CERT_DIR"
    run chmod 0700 "$CERT_DIR"
    if [ -f "$LIRA_CA_CERT" ] && [ -f "$LIRA_CA_KEY" ]; then
      say "Existing CA found — reusing it (never overwritten on upgrade):"
      say "  $LIRA_CA_CERT"
      chmod 0600 "$LIRA_CA_KEY"; chmod 0644 "$LIRA_CA_CERT"
    elif [ -f "$LIRA_CA_CERT" ] || [ -f "$LIRA_CA_KEY" ]; then
      echo "Partial CA in $CERT_DIR: only one of ca.crt / ca.key exists." >&2
      echo "Refusing to overwrite either file. Restore the missing file from" >&2
      echo "backup, or move the partial CA aside yourself and re-run — agents" >&2
      echo "must then be re-enrolled with certificates from the new CA." >&2
      exit 1
    else
      umask 077
      openssl ecparam -genkey -name prime256v1 -noout -out "$LIRA_CA_KEY"
      openssl req -x509 -new -key "$LIRA_CA_KEY" -sha256 -days 3650 \
        -subj "/CN=LiraPanel Agent CA" \
        -addext "basicConstraints=critical,CA:TRUE,pathlen:0" \
        -addext "keyUsage=critical,keyCertSign,cRLSign" \
        -out "$LIRA_CA_CERT"
      chmod 0600 "$LIRA_CA_KEY"; chmod 0644 "$LIRA_CA_CERT"
      say "+ generated mTLS CA: $LIRA_CA_CERT (key 0600, never printed)"
    fi
    if [ -f "$LIRA_TLS_CERT" ] && [ -f "$LIRA_TLS_KEY" ]; then
      say "Existing server certificate — reusing it: $LIRA_TLS_CERT"
      chmod 0600 "$LIRA_TLS_KEY"; chmod 0644 "$LIRA_TLS_CERT"
    elif [ -f "$LIRA_TLS_CERT" ] || [ -f "$LIRA_TLS_KEY" ]; then
      echo "Partial server certificate in $CERT_DIR (only one of" >&2
      echo "server.crt / server.key). Refusing to overwrite either file;" >&2
      echo "restore from backup or move both aside yourself and re-run." >&2
      exit 1
    else
      umask 077
      _csr_tmp="$(mktemp)"; _ext_tmp="$(mktemp)"
      openssl ecparam -genkey -name prime256v1 -noout -out "$LIRA_TLS_KEY"
      openssl req -new -key "$LIRA_TLS_KEY" -subj "/CN=$MAILNAME" -out "$_csr_tmp"
      printf 'basicConstraints=critical,CA:FALSE\nextendedKeyUsage=serverAuth\nsubjectAltName=DNS:%s,IP:127.0.0.1\n' "$MAILNAME" > "$_ext_tmp"
      openssl x509 -req -in "$_csr_tmp" -CA "$LIRA_CA_CERT" -CAkey "$LIRA_CA_KEY" \
        -CAcreateserial -days 730 -sha256 -extfile "$_ext_tmp" -out "$LIRA_TLS_CERT"
      rm -f "$_csr_tmp" "$_ext_tmp"
      unset _csr_tmp _ext_tmp
      chmod 0600 "$LIRA_TLS_KEY"; chmod 0644 "$LIRA_TLS_CERT"
      say "+ generated mTLS server certificate: $LIRA_TLS_CERT (CN=$MAILNAME)"
    fi
  fi
  say "mTLS agent enrollment (per remote server, after the panel restarts):"
  say "  1. Panel: register the server (name/hostname must match the agent"
  say "     certificate CN exactly) and save the one-time enrollment token."
  say "  2. Agent host: lirapanel-agent csr   (writes agent.key 0600 + agent.csr)"
  say "  3. Panel: issue the certificate from the CSR (Servers page /"
  say "     POST /api/v1/servers/{id}/certificate); save agent.crt + ca.crt."
  say "     Confirm the CA fingerprint matches $LIRA_CA_CERT."
  say "  4. Agent env: LIRA_PANEL_URL=https://$MAILNAME:8443"
  say "     LIRA_AGENT_TLS_CERT=/path/agent.crt LIRA_AGENT_TLS_KEY=/path/agent.key"
  say "     LIRA_AGENT_TLS_CA=/path/ca.crt LIRA_AGENT_TOKEN=<enrollment token>"
  say "  5. Restart the agent. No client certificate, a certificate from"
  say "     another CA, a revoked serial, or a CN mismatch = handshake refused."
  say "  Full guide: docs/MTLS-REMOTE-AGENTS.md"
else
  say "mTLS agent listener: off (enrollment token + job HMAC over HTTPS only)."
  say "Enable later with: sudo bash install.sh --with-mtls"
fi

# --- Services: email / DNS / FTP / webmail / SSH keys ---------------------------
# The panel provisioner generates per-domain/per-account config files under
# the LIRA_* dirs below and reloads each service when it is present. The
# installer only lays the foundation: packages, dirs, placeholder map/table
# files (never overwriting existing ones), base service config, firewall.
# Existing mailboxes, DKIM keys, DNS zones and FTP configs are preserved.

set_conf_key() {
  # set_conf_key FILE KEY VALUE — key=value files (vsftpd, /etc/default/*).
  local file="$1" key="$2" value="$3"
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] set $key=$value in $file"
    return 0
  fi
  touch "$file"
  if grep -q "^${key}=" "$file"; then
    sed -i "s|^${key}=.*|${key}=${value}|" "$file"
  else
    printf '%s=%s\n' "$key" "$value" >> "$file"
  fi
  say "+ $file: $key=$value"
}

ensure_placeholder() {
  # ensure_placeholder FILE MODE COMMENT — create only if missing.
  local file="$1" mode="$2" comment="$3"
  if [ -e "$file" ]; then
    say "Keeping existing $file"
  elif [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] create $file ($mode) placeholder: $comment"
  else
    printf '# %s\n' "$comment" > "$file"
    chmod "$mode" "$file"
    say "+ created $file ($mode)"
  fi
}

backup_once() {
  # backup_once FILE — keep the pre-LiraPanel original, once only.
  if [ -e "$1" ] && [ ! -e "$1.lirapanel.bak" ]; then
    run cp -a "$1" "$1.lirapanel.bak"
    say "Backed up original $1 to $1.lirapanel.bak (once; restore it to undo)"
  fi
}

# SSH authorized_keys (panel SSH-key management writes here; never clobbered).
step "Ensuring SSH authorized_keys file exists ($LIRA_SSH_AUTHORIZED_KEYS)"
SSH_KEYS_DIR="$(dirname "$LIRA_SSH_AUTHORIZED_KEYS")"
run mkdir -p "$SSH_KEYS_DIR"
case "$SSH_KEYS_DIR" in
  */.ssh) run chmod 0700 "$SSH_KEYS_DIR" ;;
  *) say "Custom SSH keys dir $SSH_KEYS_DIR — leaving its permissions alone." ;;
esac
ensure_placeholder "$LIRA_SSH_AUTHORIZED_KEYS" 0600 "Managed by LiraPanel (SSH keys). One key per line."

if [ "$WITH_EMAIL" = "1" ]; then
  step "Configuring email: Postfix + Dovecot + OpenDKIM"
  run mkdir -p "$LIRA_MAIL_ROOT" "$LIRA_POSTFIX_DIR" "$LIRA_DOVECOT_DIR" \
    "$LIRA_OPENDKIM_DIR/keys" /etc/dovecot/conf.d
  run chmod 0750 "$LIRA_MAIL_ROOT"
  run chmod 0755 "$LIRA_POSTFIX_DIR" "$LIRA_DOVECOT_DIR"
  if id vmail >/dev/null 2>&1 || [ "$DRY_RUN" = "1" ]; then
    run_ok chown vmail:vmail "$LIRA_MAIL_ROOT"
  else
    warn "vmail user missing — skipping chown of $LIRA_MAIL_ROOT (see vmail warning above)."
  fi

  # Placeholder maps/tables the provisioner fills in per domain/account.
  ensure_placeholder "$LIRA_POSTFIX_DIR/virtual_mailbox_domains" 0644 "LiraPanel: one virtual mailbox domain per line (provisioner-managed)."
  ensure_placeholder "$LIRA_POSTFIX_DIR/virtual_mailbox_maps" 0644 "LiraPanel: address -> domain/user/ mailbox path (provisioner-managed)."
  ensure_placeholder "$LIRA_POSTFIX_DIR/virtual_alias_maps" 0644 "LiraPanel: alias/forwarder -> destination(s) (provisioner-managed)."
  ensure_placeholder "$LIRA_DOVECOT_DIR/users" 0640 "LiraPanel: Dovecot passwd-file users (provisioner-managed). Keep private."
  ensure_placeholder "$LIRA_OPENDKIM_DIR/KeyTable" 0644 "LiraPanel: OpenDKIM key table (provisioner-managed)."
  ensure_placeholder "$LIRA_OPENDKIM_DIR/SigningTable" 0644 "LiraPanel: OpenDKIM signing table (provisioner-managed)."
  ensure_placeholder "$LIRA_OPENDKIM_DIR/TrustedHosts" 0644 "LiraPanel: OpenDKIM trusted hosts."
  if [ "$DRY_RUN" != "1" ] && [ ! -s "$LIRA_OPENDKIM_DIR/TrustedHosts" ]; then
    printf '127.0.0.1\nlocalhost\n%s\n' "$MAILNAME" >> "$LIRA_OPENDKIM_DIR/TrustedHosts"
  fi
  if id opendkim >/dev/null 2>&1 || [ "$DRY_RUN" = "1" ]; then
    run_ok chown -R opendkim:opendkim "$LIRA_OPENDKIM_DIR"
    run_ok chmod 0750 "$LIRA_OPENDKIM_DIR/keys"
  fi
  if getent group dovecot >/dev/null 2>&1 || [ "$DRY_RUN" = "1" ]; then
    run_ok chgrp dovecot "$LIRA_DOVECOT_DIR/users"
  fi

  # Postfix virtual-mailbox wiring.
  if [ "$DRY_RUN" = "1" ] || command -v postconf >/dev/null 2>&1; then
    run_ok postconf -e \
      "virtual_mailbox_domains=hash:$LIRA_POSTFIX_DIR/virtual_mailbox_domains" \
      "virtual_mailbox_maps=hash:$LIRA_POSTFIX_DIR/virtual_mailbox_maps" \
      "virtual_alias_maps=hash:$LIRA_POSTFIX_DIR/virtual_alias_maps" \
      "virtual_mailbox_base=$LIRA_MAIL_ROOT" \
      "virtual_uid_maps=static:5000" \
      "virtual_gid_maps=static:5000" \
      "virtual_minimum_uid=5000" \
      "smtpd_sasl_type=dovecot" \
      "smtpd_sasl_path=private/auth" \
      "smtpd_sasl_auth_enable=yes" \
      "smtpd_sasl_security_options=noanonymous" \
      "smtpd_recipient_restrictions=permit_mynetworks,permit_sasl_authenticated,reject_unauth_destination"
    # Submission port 587 (authenticated sending from mail apps).
    run_ok postconf -M "submission/inet=submission inet n - y - - smtpd"
    run_ok postconf -P "submission/inet/syslog_name=postfix/submission" \
      "submission/inet/smtpd_tls_security_level=may" \
      "submission/inet/smtpd_sasl_auth_enable=yes" \
      "submission/inet/smtpd_recipient_restrictions=permit_sasl_authenticated,reject"
    for _map in virtual_mailbox_domains virtual_mailbox_maps virtual_alias_maps; do
      run_ok postmap "hash:$LIRA_POSTFIX_DIR/$_map"
    done
    unset _map
  else
    warn "postconf not found — Postfix was not installed, skipping Postfix config. Re-run the installer after fixing $PKG_MANAGER."
  fi

  # OpenDKIM milter: wire into Postfix only when OpenDKIM is installed.
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] (only if opendkim is installed) postconf -e milter_default_action=accept smtpd_milters=inet:localhost:8891 non_smtpd_milters=inet:localhost:8891 milter_protocol=6"
  elif command -v opendkim >/dev/null 2>&1; then
    run_ok postconf -e \
      "milter_default_action=accept" \
      "smtpd_milters=inet:localhost:8891" \
      "non_smtpd_milters=inet:localhost:8891" \
      "milter_protocol=6"
  else
    warn "opendkim binary not found — NOT wiring the DKIM milter into Postfix."
  fi

  # OpenDKIM base config (socket + tables under $LIRA_OPENDKIM_DIR).
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would write /etc/opendkim.conf: Socket inet:8891@localhost,"
    say "[dry-run]   KeyTable file:$LIRA_OPENDKIM_DIR/KeyTable, SigningTable refile:$LIRA_OPENDKIM_DIR/SigningTable,"
    say "[dry-run]   ExternalIgnoreList/InternalHosts $LIRA_OPENDKIM_DIR/TrustedHosts, Mode sv"
    say "[dry-run]   (existing non-LiraPanel /etc/opendkim.conf is backed up once to .lirapanel.bak first)"
    if [ "$OS_FAMILY" = "el" ]; then
      say "[dry-run] set OPTIONS=-x /etc/opendkim.conf in /etc/sysconfig/opendkim (if present; socket is in opendkim.conf)"
    else
      say "[dry-run] set SOCKET=inet:8891@localhost in /etc/default/opendkim (if present)"
    fi
  else
    if [ -f /etc/opendkim.conf ] && ! grep -q "LiraPanel" /etc/opendkim.conf; then
      backup_once /etc/opendkim.conf
    fi
    cat > /etc/opendkim.conf <<EOF
# LiraPanel v$VERSION — OpenDKIM base config (installer-managed).
# Per-domain keys/tables are generated by the panel provisioner.
Syslog yes
UMask 002
Mode sv
Canonicalization relaxed/simple
Socket inet:8891@localhost
PidFile /run/opendkim/opendkim.pid
UserID opendkim:opendkim
KeyTable file:$LIRA_OPENDKIM_DIR/KeyTable
SigningTable refile:$LIRA_OPENDKIM_DIR/SigningTable
ExternalIgnoreList $LIRA_OPENDKIM_DIR/TrustedHosts
InternalHosts $LIRA_OPENDKIM_DIR/TrustedHosts
EOF
    say "+ wrote /etc/opendkim.conf (Socket inet:8891@localhost)"
    if [ "$OS_FAMILY" = "el" ]; then
      [ -f /etc/sysconfig/opendkim ] && set_conf_key /etc/sysconfig/opendkim OPTIONS '"-x /etc/opendkim.conf"'
      mkdir -p /run/opendkim && chown opendkim:opendkim /run/opendkim 2>/dev/null || true
    elif [ -f /etc/default/opendkim ]; then
      set_conf_key /etc/default/opendkim SOCKET "inet:8891@localhost"
    fi
  fi

  # Dovecot include: passwd-file users, static userdb, Maildir, IMAP+POP3.
  SSL_CERT=""; SSL_KEY=""
  if [ -f "/etc/letsencrypt/live/$MAILNAME/fullchain.pem" ] && [ -f "/etc/letsencrypt/live/$MAILNAME/privkey.pem" ]; then
    SSL_CERT="/etc/letsencrypt/live/$MAILNAME/fullchain.pem"
    SSL_KEY="/etc/letsencrypt/live/$MAILNAME/privkey.pem"
  elif [ -f /etc/ssl/certs/ssl-cert-snakeoil.pem ] && [ -f /etc/ssl/private/ssl-cert-snakeoil.key ]; then
    SSL_CERT="/etc/ssl/certs/ssl-cert-snakeoil.pem"
    SSL_KEY="/etc/ssl/private/ssl-cert-snakeoil.key"
  elif [ "$OS_FAMILY" = "el" ] && [ -f /etc/pki/dovecot/certs/dovecot.pem ] && [ -f /etc/pki/dovecot/private/dovecot.pem ]; then
    SSL_CERT="/etc/pki/dovecot/certs/dovecot.pem"
    SSL_KEY="/etc/pki/dovecot/private/dovecot.pem"
  fi
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would write /etc/dovecot/conf.d/99-lirapanel.conf:"
    say "[dry-run]   protocols = imap pop3; mail_location = maildir:~/Maildir"
    say "[dry-run]   passdb passwd-file scheme=SHA512-CRYPT $LIRA_DOVECOT_DIR/users"
    say "[dry-run]   userdb static uid=vmail gid=vmail home=$LIRA_MAIL_ROOT/%d/%n"
    say "[dry-run]   auth unix_listener /var/spool/postfix/private/auth (Postfix SASL)"
    if [ -n "$SSL_CERT" ]; then
      say "[dry-run]   ssl_cert = <$SSL_CERT ; ssl_key = <$SSL_KEY"
    else
      say "[dry-run]   no TLS cert found for $MAILNAME yet — plain-auth note only;"
      say "[dry-run]   issue a cert for the mail hostname, then re-run the installer."
    fi
  else
    {
      cat <<EOF
# LiraPanel v$VERSION — Dovecot config (installer-managed).
# Mailbox users are generated by the panel provisioner into
# $LIRA_DOVECOT_DIR/users (passwd-file, SHA512-CRYPT hashes).
protocols = imap pop3
listen = *
mail_location = maildir:~/Maildir
auth_mechanisms = plain login
disable_plaintext_auth = no
passdb {
  driver = passwd-file
  args = scheme=SHA512-CRYPT username_format=%u $LIRA_DOVECOT_DIR/users
}
userdb {
  driver = static
  args = uid=vmail gid=vmail home=$LIRA_MAIL_ROOT/%d/%n
}
service auth {
  unix_listener /var/spool/postfix/private/auth {
    mode = 0660
    user = postfix
    group = postfix
  }
}
EOF
      if [ -n "$SSL_CERT" ]; then
        printf 'ssl = yes\nssl_cert = <%s\nssl_key = <%s\n' "$SSL_CERT" "$SSL_KEY"
      else
        printf '# No TLS certificate found for %s at install time.\n' "$MAILNAME"
        printf '# IMAP/POP3 will use the Dovecot package default cert (or plain\n'
        printf '# auth on this test VPS). Issue a Let'\''s Encrypt cert for the mail\n'
        printf '# hostname, then re-run install.sh to wire ssl_cert/ssl_key here.\n'
        printf 'ssl = yes\n'
      fi
    } > /etc/dovecot/conf.d/99-lirapanel.conf
    chmod 0644 /etc/dovecot/conf.d/99-lirapanel.conf
    say "+ wrote /etc/dovecot/conf.d/99-lirapanel.conf"
    if [ -z "$SSL_CERT" ]; then
      warn "no TLS cert for $MAILNAME yet — mail clients will warn or use plain auth. Issue a cert for the mail hostname and re-run the installer."
    fi
  fi

  run_ok systemctl enable postfix dovecot opendkim
  run_ok systemctl restart opendkim
  run_ok systemctl restart dovecot
  run_ok systemctl restart postfix
  say "Email note: sending to the internet also needs PTR/rDNS at your VPS"
  say "provider, port 25 unblocked (many providers block it), and published"
  say "SPF/DKIM/DMARC DNS records. See docs/INSTALL-VPS.md — not automatic."
else
  say "Email disabled (--no-email): skipping Postfix/Dovecot/OpenDKIM and mail ports."
fi

if [ "$WITH_DNS" = "1" ]; then
  step "Configuring DNS: BIND ($BIND_UNIT, default on; --without-dns opts out)"
  run mkdir -p "$LIRA_BIND_DIR"
  run chmod 0755 "$LIRA_BIND_DIR"
  # Placeholder includes so BIND never fails on a missing file before
  # the first zone is created. named.conf.lirapanel is the file the
  # panel provisioner rewrites on every zone change; zones.conf is
  # the installer placeholder kept for older installs. Existing zone
  # files/includes are preserved, never truncated.
  ensure_placeholder "$LIRA_BIND_DIR/zones.conf" 0644 "LiraPanel: BIND zone includes (provisioner-managed)."
  ensure_placeholder "$LIRA_BIND_DIR/named.conf.lirapanel" 0644 "LiraPanel: BIND zone includes (provisioner-managed)."
  if id "$BIND_USER" >/dev/null 2>&1 || [ "$DRY_RUN" = "1" ]; then
    run_ok chown "$BIND_USER:$BIND_USER" "$LIRA_BIND_DIR"
  fi
  for _bind_inc in zones.conf named.conf.lirapanel; do
    BIND_INCLUDE="include \"$LIRA_BIND_DIR/$_bind_inc\";"
    if [ "$DRY_RUN" = "1" ]; then
      say "[dry-run] Would add to $BIND_CONF_FILE if missing: $BIND_INCLUDE"
    elif [ -f "$BIND_CONF_FILE" ]; then
      if grep -qF "$BIND_INCLUDE" "$BIND_CONF_FILE"; then
        say "BIND include already present in $BIND_CONF_FILE — keeping it: $_bind_inc"
      else
        printf '\n// LiraPanel zones (installer-managed include; zones themselves are provisioner-managed)\n%s\n' "$BIND_INCLUDE" >> "$BIND_CONF_FILE"
        say "+ added LiraPanel zones include to $BIND_CONF_FILE: $_bind_inc"
      fi
    elif [ "$OS_FAMILY" != "el" ] && [ -d /etc/bind ]; then
      printf '// Managed by LiraPanel — local zones.\n%s\n' "$BIND_INCLUDE" > "$BIND_CONF_FILE"
      say "+ created $BIND_CONF_FILE with LiraPanel zones include: $_bind_inc"
    else
      warn "$BIND_CONF_FILE not found — BIND was not installed correctly; skipping DNS config."
    fi
  done
  unset _bind_inc
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would check port 53 for a systemd-resolved stub listener"
    say "[dry-run] (127.0.0.53:53) and, only if present, disable the stub"
    say "[dry-run] listener so BIND9 can bind port 53 (see below)."
    say "[dry-run] named-checkconf (if present), then systemctl enable --now + restart $BIND_UNIT"
  else
    if command -v named-checkconf >/dev/null 2>&1; then
      run_ok named-checkconf
    fi
    # systemd-resolved's stub listener (127.0.0.53:53) can stop BIND9
    # from binding port 53. Only when that exact stub is present:
    # disable the stub listener and point resolv.conf at the uplink
    # resolver file, so the server keeps working DNS via its provider
    # (BIND9 itself also answers on 127.0.0.1 for local queries).
    if command -v ss >/dev/null 2>&1 && ss -lun 2>/dev/null | grep -q '127\.0\.0\.53:53'; then
      warn "systemd-resolved stub listener found on 127.0.0.53:53 — it conflicts with BIND9 on port 53."
      warn "Disabling the stub listener (DNSStubListener=no) so BIND9 can start;"
      warn "server DNS then uses the provider uplink resolvers, not the stub."
      run mkdir -p /etc/systemd/resolved.conf.d
      printf '[Resolve]\nDNSStubListener=no\n' > /etc/systemd/resolved.conf.d/lirapanel-bind9.conf
      chmod 0644 /etc/systemd/resolved.conf.d/lirapanel-bind9.conf
      say "+ wrote /etc/systemd/resolved.conf.d/lirapanel-bind9.conf (DNSStubListener=no)"
      if [ "$(readlink /etc/resolv.conf 2>/dev/null || true)" = "/run/systemd/resolve/stub-resolv.conf" ]; then
        run ln -sfn /run/systemd/resolve/resolv.conf /etc/resolv.conf
        say "+ /etc/resolv.conf now points at the uplink resolvers (was the stub file)"
      fi
      run_ok systemctl restart systemd-resolved
    elif command -v ss >/dev/null 2>&1 && ss -lun 2>/dev/null | grep -q ':53 '; then
      say "Port 53 already has a listener (not the resolved stub) — if BIND9"
      say "fails to start, check: ss -lunp | grep :53 ; journalctl -u $BIND_UNIT -n 50"
    fi
  fi
  run_ok systemctl enable --now "$BIND_UNIT"
  run_ok systemctl restart "$BIND_UNIT"
  if [ "$DRY_RUN" != "1" ] && command -v systemctl >/dev/null 2>&1; then
    if systemctl is-active --quiet "$BIND_UNIT"; then
      say "BIND is active (systemctl is-active $BIND_UNIT)."
    else
      warn "BIND is NOT active after restart — check: journalctl -u $BIND_UNIT -n 50 --no-pager ; ss -lunp | grep :53"
    fi
  fi
  say "DNS note: BIND only answers public queries once your registrar"
  say "delegates the domain (NS records + glue for ns1/ns2 hostnames"
  say "pointing at this server). Port 53 tcp+udp is opened in $FIREWALL_TOOL below;"
  say "open it in the provider firewall too. See docs/INSTALL-VPS.md."
else
  say "DNS disabled (--without-dns): skipping BIND and port 53."
fi

if [ "$WITH_FTP" = "1" ]; then
  step "Configuring FTP: vsftpd (passive 40000-40100)"
  run mkdir -p "$LIRA_VSFTPD_DIR/users"
  run chmod 0755 "$LIRA_VSFTPD_DIR" "$LIRA_VSFTPD_DIR/users"
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would write $LIRA_VSFTPD_DIR/lirapanel.conf (settings snippet;"
    say "[dry-run]   per-user files land in $LIRA_VSFTPD_DIR/users/<username>)"
    say "[dry-run] Would back up $VSFTPD_CONF once to $VSFTPD_CONF.lirapanel.bak"
  else
    cat > "$LIRA_VSFTPD_DIR/lirapanel.conf" <<EOF
# LiraPanel v$VERSION — vsftpd settings applied to $VSFTPD_CONF by
# the installer (kept here as a readable record). Per-account overrides
# (local_root etc.) are generated by the panel provisioner into
# $LIRA_VSFTPD_DIR/users/<username>.
user_config_dir=$LIRA_VSFTPD_DIR/users
chroot_local_user=YES
allow_writeable_chroot=YES
local_enable=YES
write_enable=YES
anonymous_enable=NO
pasv_enable=YES
pasv_min_port=40000
pasv_max_port=40100
check_shell=NO
EOF
    say "+ wrote $LIRA_VSFTPD_DIR/lirapanel.conf"
    backup_once $VSFTPD_CONF
  fi
  set_conf_key $VSFTPD_CONF user_config_dir "$LIRA_VSFTPD_DIR/users"
  set_conf_key $VSFTPD_CONF chroot_local_user YES
  set_conf_key $VSFTPD_CONF allow_writeable_chroot YES
  set_conf_key $VSFTPD_CONF local_enable YES
  set_conf_key $VSFTPD_CONF write_enable YES
  set_conf_key $VSFTPD_CONF anonymous_enable NO
  set_conf_key $VSFTPD_CONF pasv_enable YES
  set_conf_key $VSFTPD_CONF pasv_min_port 40000
  set_conf_key $VSFTPD_CONF pasv_max_port 40100
  # Panel FTP accounts may have a nologin shell; without this vsftpd
  # rejects them for not being in /etc/shells.
  set_conf_key $VSFTPD_CONF check_shell NO
  run_ok systemctl enable vsftpd
  run_ok systemctl restart vsftpd
  say "FTP note: plain FTP is not encrypted. Prefer SFTP (SSH) for real use;"
  say "FTP here is for hosting-panel compatibility on a test VPS."
else
  say "FTP disabled (--no-ftp): skipping vsftpd and FTP ports."
fi

# rc6: Roundcube + phpMyAdmin actually configured and served on the
# panel vhost at /webmail/ and /phpmyadmin/ (nginx locations below).
step "Webmail (Open WebMail) + phpMyAdmin configuration"
if [ "$DRY_RUN" = "1" ]; then
  say "[dry-run] Would configure webmail (SQLite DB, IMAP 127.0.0.1:143, SMTP 127.0.0.1:587) at /webmail/ if --with-webmail, and phpMyAdmin (cookie auth, 127.0.0.1 MariaDB) at /phpmyadmin/ where installed on $OS_LABEL."
  [ "$WITH_PHPMYADMIN" != "1" ] && say "[dry-run] phpMyAdmin skipped (--without-phpmyadmin): no package, no config, /phpmyadmin/ will 404."
  [ "$WITH_PHP" != "1" ] && say "[dry-run] phpMyAdmin skipped (--without-php: it needs PHP-FPM)."
  [ "$WITH_MARIADB" != "1" ] && say "[dry-run] MariaDB skipped (--without-mariadb): phpMyAdmin/website databases have no local server."
  true
else
  if [ "$WITH_WEBMAIL" = "1" ] && [ -d /usr/share/roundcube ]; then
    mkdir -p /etc/roundcube /var/lib/roundcube /var/log/roundcube
    RC_KEY="$(openssl rand -hex 12 2>/dev/null || echo lirapanel-change-me-24chars)"
    if [ ! -f /etc/roundcube/lirapanel.inc.php ]; then
      cat > /etc/roundcube/lirapanel.inc.php <<RCEOF
<?php
// Managed by LiraPanel v$VERSION — Open WebMail local config.
\$config['db_dsnw'] = 'sqlite:////var/lib/roundcube/roundcube.db?mode=0640';
\$config['imap_host'] = '127.0.0.1:143';
\$config['smtp_host'] = '127.0.0.1:587';
\$config['smtp_user'] = '%u';
\$config['smtp_pass'] = '%p';
\$config['product_name'] = 'LiraPanel Webmail';
\$config['des_key'] = '$RC_KEY';
\$config['plugins'] = ['archive','zipdownload'];
RCEOF
    fi
    [ -f /etc/roundcube/config.inc.php ] || printf '<?php\n' > /etc/roundcube/config.inc.php
    grep -q lirapanel.inc.php /etc/roundcube/config.inc.php 2>/dev/null || echo "include '/etc/roundcube/lirapanel.inc.php';" >> /etc/roundcube/config.inc.php
    touch /var/lib/roundcube/roundcube.db
    chown -R "$WEB_USER:$WEB_GROUP" /var/lib/roundcube /var/log/roundcube 2>/dev/null || true
    chmod 640 /var/lib/roundcube/roundcube.db 2>/dev/null || true
    unset RC_KEY
    say "+ Open WebMail configured (SQLite, local IMAP/SMTP), served at panel /webmail/"
  elif [ "$WITH_WEBMAIL" = "1" ]; then
    warn "Webmail files not found in /usr/share/roundcube — webmail NOT working, check $PKG_MANAGER install log."
  fi
  if [ "$PHPMYADMIN_INSTALLED" = "1" ] && [ -d /usr/share/phpmyadmin ]; then
    mkdir -p /etc/phpmyadmin/conf.d /var/lib/phpmyadmin/tmp
    if [ ! -f /etc/phpmyadmin/conf.d/lirapanel.php ]; then
      PMA_SECRET="$(gen_secret 32)"
      cat > /etc/phpmyadmin/conf.d/lirapanel.php <<PMAEOF
<?php
// Managed by LiraPanel v$VERSION — phpMyAdmin local config.
\$cfg['blowfish_secret'] = '$PMA_SECRET';
\$cfg['Servers'][1]['host'] = '127.0.0.1';
\$cfg['Servers'][1]['auth_type'] = 'cookie';
\$cfg['Servers'][1]['AllowNoPassword'] = false;
\$cfg['TempDir'] = '/var/lib/phpmyadmin/tmp';
PMAEOF
      unset PMA_SECRET
    fi
    chown -R "$WEB_USER:$WEB_GROUP" /var/lib/phpmyadmin 2>/dev/null || true
    say "+ phpMyAdmin configured (cookie login with database user), served at panel /phpmyadmin/"
  elif [ "$PHPMYADMIN_INSTALLED" = "1" ]; then
    warn "phpMyAdmin files not found in /usr/share/phpmyadmin — check $PKG_MANAGER install log."
  else
    if [ "$WITH_PHPMYADMIN" != "1" ]; then
      say "phpMyAdmin skipped (--without-phpmyadmin) — /phpmyadmin/ will 404."
    elif [ "$WITH_PHP" != "1" ]; then
      say "phpMyAdmin skipped (--without-php: it needs PHP-FPM) — /phpmyadmin/ will 404."
    else
      say "phpMyAdmin not installed on $OS_LABEL (see package note above) — /phpmyadmin/ will 404 until installed manually."
    fi
  fi
fi

# --- v0.8.0 services: Node / Python / Redis / rclone ---------------------------
# Apps run as systemd units (in $LIRA_SYSTEMD_DIR) listening on 127.0.0.1
# only; nginx reverse-proxies their domains. App ports and Redis (6379)
# are deliberately NOT opened in the firewall below.
step "Developer platform: Node.js / Python / Ruby / Go / Bun / Redis / rclone"
if [ "$WITH_RUBY" = "1" ]; then
  if [ "$DRY_RUN" = "1" ]; then say "[dry-run] Ruby from $OS_LABEL packages for Ruby app presets."
  elif command -v ruby >/dev/null 2>&1; then say "Ruby: $(ruby --version 2>/dev/null || echo unknown)"
  else warn "ruby binary not found after $PKG_MANAGER install — Ruby apps will fail until fixed."; fi
else
  say "Ruby not installed (default). Add it later: sudo bash install.sh --with-ruby"
fi
if [ "$WITH_GOLANG" = "1" ]; then
  if [ "$DRY_RUN" = "1" ]; then say "[dry-run] Go from $OS_LABEL packages for Go app presets."
  elif command -v go >/dev/null 2>&1; then say "Go: $(go version 2>/dev/null || echo unknown)"
  else warn "go binary not found after $PKG_MANAGER install — 'go run' presets will fail (prebuilt ./app still works)."; fi
else
  say "Go not installed (default). Add it later: sudo bash install.sh --with-golang (prebuilt ./app binaries work without it)"
fi
if [ "$WITH_BUN" = "1" ]; then
  say "Bun: no distro package, so LiraPanel does NOT auto-install it."
  say "Install Bun manually from https://bun.sh (review the script first),"
  say "then check: bun --version. Bun app presets work once bun is on PATH."
fi
if [ "$WITH_NODE" = "1" ]; then
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Node.js from $OS_LABEL packages (nodejs + npm). Version can"
    say "[dry-run] lag upstream Node LTS — the installer reports node --version."
  elif command -v node >/dev/null 2>&1; then
    say "Node.js: $(node --version 2>/dev/null || echo unknown) (distro package; may lag upstream LTS)"
    say "npm: $(npm --version 2>/dev/null || echo 'not found')"
  else
    warn "node binary not found after $PKG_MANAGER install — Node apps will fail until fixed."
  fi
else
  say "Node.js not installed (default). Add it later: sudo bash install.sh --with-node"
fi
if [ "$WITH_PYTHON" = "1" ]; then
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Python venv support (distro python3 + pip, default on)."
  elif python3 -c 'import venv' >/dev/null 2>&1; then
    say "Python: $(python3 --version 2>&1) with venv support"
  else
    warn "python3 venv module not available — Python apps will fail until fixed."
  fi
else
  say "Python venv support skipped (--no-python). Python apps will not run."
fi
if [ "$WITH_REDIS" = "1" ]; then
  step "Configuring Redis (localhost only, for the object cache)"
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would back up $REDIS_CONF once to .lirapanel.bak,"
    say "[dry-run] then set: bind 127.0.0.1 -::1 ; protected-mode yes ; port 6379"
    say "[dry-run] systemctl enable/restart $REDIS_UNIT. Port 6379 stays"
    say "[dry-run] CLOSED in $FIREWALL_TOOL — Redis is local-only, never public."
  elif [ -f $REDIS_CONF ]; then
    backup_once $REDIS_CONF
    if grep -q '^bind ' $REDIS_CONF; then
      sed -i 's/^bind .*/bind 127.0.0.1 -::1/' $REDIS_CONF
    else
      printf '\nbind 127.0.0.1 -::1\n' >> $REDIS_CONF
    fi
    if grep -q '^protected-mode ' $REDIS_CONF; then
      sed -i 's/^protected-mode .*/protected-mode yes/' $REDIS_CONF
    else
      printf 'protected-mode yes\n' >> $REDIS_CONF
    fi
    if grep -q '^port ' $REDIS_CONF; then
      sed -i 's/^port .*/port 6379/' $REDIS_CONF
    else
      printf 'port 6379\n' >> $REDIS_CONF
    fi
    say "+ $REDIS_CONF: bind 127.0.0.1 -::1, protected-mode yes, port 6379 (localhost only)"
  else
    warn "$REDIS_CONF not found — Redis was not installed correctly; skipping Redis config."
  fi
  run_ok systemctl enable "$REDIS_UNIT"
  run_ok systemctl restart "$REDIS_UNIT"
  say "Redis note: the object-cache toggle also needs a WordPress"
  say "object-cache plugin activated in wp-admin to do anything."
else
  say "Redis not installed (default). Add it later: sudo bash install.sh --with-redis"
fi
if [ "$WITH_RCLONE" = "1" ]; then
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] rclone for S3 backup uploads (destination keys are stored"
    say "[dry-run] encrypted by the panel; rclone config is per-upload)."
  elif command -v rclone >/dev/null 2>&1; then
    say "rclone: $(rclone --version 2>/dev/null | head -n 1 || echo installed)"
  else
    warn "rclone binary not found after $PKG_MANAGER install — S3 backup uploads will fail until fixed."
  fi
else
  say "rclone not installed (default). S3 backup uploads need: sudo bash install.sh --with-rclone"
fi
say "App root: $LIRA_APP_ROOT ; plugins: $LIRA_PLUGIN_DIR"
say "FastCGI cache dir: $LIRA_FASTCGI_CACHE_DIR ; app units: $LIRA_SYSTEMD_DIR"

# --- v0.8.0 optional: Rspamd / ClamAV / ModSecurity ---------------------------
step "Security/email extras (fail2ban/clamav default on; rspamd/modsecurity opt-in)"
if [ "$WITH_RSPAMD" = "1" ]; then
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would enable rspamd, write /etc/rspamd/lirapanel-README with"
    say "[dry-run] Postfix milter wiring (smtpd_milters=inet:127.0.0.1:11332)."
    say "[dry-run] Milter NOT auto-enabled in main.cf — test first."
  else
    mkdir -p /etc/rspamd
    cat > /etc/rspamd/lirapanel-README <<'RSPAMD_EOF'
LiraPanel Rspamd wiring (manual, tested step):
1. systemctl enable --now rspamd ; rspamadm configtest
2. Add to /etc/postfix/main.cf:
   smtpd_milters = inet:127.0.0.1:11332
   non_smtpd_milters = inet:127.0.0.1:11332
   milter_default_action = accept
3. postfix check && systemctl reload postfix
4. Send test mail in/out and watch /var/log/mail.log + rspamd log.
A broken milter with milter_default_action=reject stops ALL mail — keep accept.
RSPAMD_EOF
    run_ok systemctl enable rspamd
    run_ok systemctl restart rspamd
    say "Rspamd installed. Milter NOT auto-enabled: follow /etc/rspamd/lirapanel-README"
  fi
else
  say "Rspamd not installed (default). Add later: sudo bash install.sh --with-rspamd"
fi
if [ "$WITH_CLAMAV" = "1" ]; then
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would run freshclam (large signature download) + enable $CLAMAV_UNIT + $CLAMAV_FRESHCLAM_UNIT (daemon uses ~1 GB RAM)."
    [ "$OS_FAMILY" = "el" ] && say "[dry-run] EL: remove Example lines from /etc/freshclam.conf + /etc/clamd.d/scan.conf, uncomment LocalSocket, set SELinux antivirus_can_scan_system."
  else
    if [ "$OS_FAMILY" = "el" ]; then
      # EL clamav ships with Example lines that stop the daemon, and
      # the scan socket is commented out by default.
      [ -f /etc/freshclam.conf ] && sed -i 's/^Example/#Example/' /etc/freshclam.conf
      if [ -f /etc/clamd.d/scan.conf ]; then
        sed -i 's/^Example/#Example/' /etc/clamd.d/scan.conf
        sed -i 's|^#LocalSocket |LocalSocket |' /etc/clamd.d/scan.conf
      fi
      run_ok setsebool -P antivirus_can_scan_system on
    fi
    # freshclam service may hold the DB lock on upgrade; a failure
    # here is a warning — definitions still update via the service,
    # and the panel shows definition freshness honestly.
    run_ok freshclam
    run_ok systemctl enable --now "$CLAMAV_FRESHCLAM_UNIT"
    run_ok systemctl enable --now "$CLAMAV_UNIT"
    say "ClamAV installed + active — panel Security > Malware scans now work (daemon uses ~1 GB RAM)."
  fi
else
  say "ClamAV not installed (--without-clamav). Malware scan will say so honestly."
fi
if [ "$WITH_MODSECURITY" = "1" ]; then
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would write /etc/nginx/modsec/main.conf (DetectionOnly + CRS)"
    say "[dry-run] and note how to include it per-vhost. NOT auto-enabled."
    [ "$OS_FAMILY" = "el" ] && say "[dry-run] EL: mod_security is the Apache module; the nginx connector is not in EL repos — manual build, not faked."
  else
    mkdir -p /etc/nginx/modsec
    cat > /etc/nginx/modsec/main.conf <<'MODSEC_EOF'
# Managed by LiraPanel v0.8.0 — DetectionOnly first. Test, then switch
# SecRuleEngine On per site if uploads/WordPress still work.
SecRuleEngine DetectionOnly
SecRequestBodyAccess On
Include /etc/modsecurity/crs/crs-setup.conf
Include /etc/modsecurity/crs/rules/*.conf
MODSEC_EOF
    say "ModSecurity config written (DetectionOnly). Enable per-vhost with:"
    say "  modsecurity on; modsecurity_rules_file /etc/nginx/modsec/main.conf;"
    say "then nginx -t && reload. See docs/SECURITY-V2.md."
  fi
else
  say "ModSecurity not installed (default). Add later: --with-modsecurity"
fi

# --- v0.8.0 optional: multi-PHP / Apache / OpenLiteSpeed -----------------------
step "Optional web stack extras (multi-PHP/apache/openlitespeed)"
if [ -n "$PHP_EXTRA_VERSIONS" ]; then
  for _phpv in $PHP_EXTRA_VERSIONS; do
    say "PHP $_phpv: pool dir $(php_pool_dir "$_phpv"),"
    say "  socket $(php_socket_path "$_phpv"), service $(php_service_name "$_phpv")."
    # imagick "if available": a missing package for this version/repo
    # is a warning, never a failed install.
    if [ "$OS_FAMILY" = "el" ]; then
      _imagick="php$(printf '%s' "$_phpv" | tr -d .)-php-pecl-imagick"
    else
      _imagick="php${_phpv}-imagick"
    fi
    if [ "$DRY_RUN" = "1" ]; then
      say "[dry-run] $PKG_MANAGER install -y $_imagick (skipped with a"
      say "[dry-run] warning if that package is not available)"
    elif [ "$OS_FAMILY" = "el" ] && dnf install -y "$_imagick"; then
      say "+ $_imagick installed"
    elif [ "$OS_FAMILY" != "el" ] && apt-get install -y "$_imagick"; then
      say "+ $_imagick installed"
    else
      warn "$_imagick not available for PHP $_phpv here — continuing without it."
    fi
    unset _imagick
    ensure_php_pool "$_phpv"
    run_ok systemctl enable "$(php_service_name "$_phpv")"
    run_ok systemctl start "$(php_service_name "$_phpv")"
  done
  unset _phpv
  say "Switch a website's PHP version in the panel (Websites > PHP"
  say "version); versions not installed are shown honestly as missing."
else
  say "No extra PHP versions requested (panel default PHP $PHP_VERSION)."
  say "Add later: sudo bash install.sh --with-php82 --with-php84"
  say "(extra PHP uses the OS-correct repo — see --help warning)."
fi
if [ "$WITH_APACHE" = "1" ]; then
  say "Apache ($APACHE_UNIT): php-fpm proxy template only."
  if [ "$OS_FAMILY" != "el" ]; then
    run_ok a2enmod proxy proxy_fcgi setenvif
  else
    say "EL httpd ships mod_proxy_fcgi enabled via conf.modules.d — no a2enmod step."
  fi
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would write $APACHE_CONF_DIR/lirapanel-website.conf.example"
    say "[dry-run] (VirtualHost *:80 example proxying .php to the PHP-FPM"
    say "[dry-run] socket; NOT enabled with a2ensite, no site goes live)."
    say "[dry-run] Would then: systemctl stop $APACHE_UNIT; systemctl disable $APACHE_UNIT"
    say "[dry-run] so Apache cannot take port 80 from nginx, and make sure"
    say "[dry-run] nginx is started. No ports are changed automatically."
  else
    mkdir -p "$APACHE_CONF_DIR"
    cat > "$APACHE_CONF_DIR/lirapanel-website.conf.example" <<APACHE_EOF
# LiraPanel v$VERSION — EXAMPLE Apache vhost template. NOT enabled.
# nginx is the live web server on port 80. Before using Apache for a
# site you must plan the port-80 switch yourself (stop/move nginx, or
# change Apache's Listen port), replace the domain/docroot/socket,
# then: a2ensite <site> && apache2ctl configtest && systemctl start apache2
<VirtualHost *:80>
    ServerName example.com
    DocumentRoot /var/www/example.com/public_html
    <Directory /var/www/example.com/public_html>
        Options -Indexes +FollowSymLinks
        AllowOverride All
        Require all granted
    </Directory>
    <FilesMatch "\\.php$">
        SetHandler "proxy:unix:$PHP_FPM_SOCK|fcgi://localhost/"
    </FilesMatch>
    ErrorLog \${APACHE_LOG_DIR}/example.com-error.log
    CustomLog \${APACHE_LOG_DIR}/example.com-access.log combined
</VirtualHost>
APACHE_EOF
    say "+ wrote $APACHE_CONF_DIR/lirapanel-website.conf.example (not enabled)"
  fi
  # Port-80 honesty: never fight nginx for the port, never auto-switch.
  run_ok systemctl stop "$APACHE_UNIT"
  run_ok systemctl disable "$APACHE_UNIT"
  run_ok systemctl start nginx
  warn "Apache is installed but STOPPED and DISABLED. nginx still serves"
  warn "port 80. Starting Apache now would fail (address already in use)"
  warn "or, after a reboot, race nginx. Enable it only as a planned"
  warn "manual switch — see docs/INSTALL-VPS.md (web-server tests)."
elif [ "$RECORDED_APACHE" = "1" ]; then
  say "Apache was recorded by an earlier --with-apache run; not"
  say "reinstalling or removing it. nginx remains the live server."
else
  say "Apache not installed (default). Add later: sudo bash install.sh --with-apache"
fi
if [ "$WITH_OPENLITESPEED" = "1" ]; then
  warn "OpenLiteSpeed NOT installed by this installer — no fake success."
  say "Recorded LIRA_WITH_OPENLITESPEED=1 in $ENV_FILE. To install it"
  say "yourself (manual, test VPS, review vendor instructions first):"
  say "  1. Add LiteSpeed's repo for $OS_LABEL per https://openlitespeed.org"
  say "     (their repo setup script must be reviewed before running;"
  say "     do not pipe unknown scripts into a root shell blindly)."
  say "  2. Install openlitespeed + lsphp83 with $PKG_MANAGER from that repo"
  say "     (plus lsphp83-* extensions your sites need)."
  say "  3. OLS defaults: sites on :8088, admin console on :7080 —"
  say "     plan ports so OLS does not fight nginx on 80/443, set the"
  say "     admin password, and only then point a test domain at it."
  say "Until the real binary exists, the panel web-server page reports"
  say "OpenLiteSpeed as not installed and only previews templates."
elif [ "$RECORDED_OPENLITESPEED" = "1" ]; then
  say "OpenLiteSpeed was recorded by an earlier --with-openlitespeed"
  say "run; installer still does not install/remove it (manual only)."
else
  say "OpenLiteSpeed not recorded (default). See: bash install.sh --help"
fi

# --- WP-CLI (WordPress one-click) ----------------------------------------------
step "Installing WP-CLI (for WordPress one-click installs)"
if [ "$WITH_PHP" != "1" ] && [ -z "$PHP_EXTRA_VERSIONS" ]; then
  say "WP-CLI skipped (--without-php: WP-CLI is a PHP program and"
  say "WordPress one-click needs PHP-FPM). Re-run with --with-php."
elif command -v wp >/dev/null 2>&1; then
  say "WP-CLI already installed: $(wp --version --allow-root 2>/dev/null || echo wp)"
elif [ "$DRY_RUN" = "1" ]; then
  say "[dry-run] Would download https://raw.githubusercontent.com/wp-cli/builds/gh-pages/phar/wp-cli.phar to /usr/local/bin/wp"
else
  if curl -fsSL --max-time 120 -o /usr/local/bin/wp https://raw.githubusercontent.com/wp-cli/builds/gh-pages/phar/wp-cli.phar; then
    chmod 0755 /usr/local/bin/wp
    if php /usr/local/bin/wp --version --allow-root >/dev/null 2>&1; then
      say "+ WP-CLI installed: $(php /usr/local/bin/wp --version --allow-root)"
    else
      warn "WP-CLI downloaded but does not run — WordPress one-click will report this honestly. Check: php /usr/local/bin/wp --version"
    fi
  else
    warn "WP-CLI download failed (no internet?) — panel still installs; WordPress one-click needs WP-CLI. Retry later: curl -o /usr/local/bin/wp https://raw.githubusercontent.com/wp-cli/builds/gh-pages/phar/wp-cli.phar && chmod +x /usr/local/bin/wp"
  fi
fi

# --- systemd units ---------------------------------------------------------------------
step "Installing systemd services (lirapanel-api, lirapanel-agent)"

write_api_unit() {
  cat > /etc/systemd/system/lirapanel-api.service <<'EOF'
[Unit]
Description=LiraPanel API (control plane)
Documentation=file:/opt/lirapanel/docs/INSTALL-VPS.md
After=network.target mariadb.service
Wants=mariadb.service

[Service]
# v0.8.0: runs as root so it can provision nginx / PHP-FPM / MariaDB /
# Postfix / Dovecot / OpenDKIM / BIND9 / vsftpd.
# Test VPS only — do not host real client websites on this version yet.
Type=simple
ExecStart=/opt/lirapanel/bin/lirapanel-api
EnvironmentFile=/etc/lirapanel/lirapanel.env
WorkingDirectory=/opt/lirapanel
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF
}

write_agent_unit() {
  cat > /etc/systemd/system/lirapanel-agent.service <<'EOF'
[Unit]
Description=LiraPanel server agent
Documentation=file:/opt/lirapanel/docs/INSTALL-VPS.md
After=network.target

[Service]
# v0.8.0: runs as root (same reason as lirapanel-api). Listens on
# 127.0.0.1:8091 only and requires the X-Agent-Token header.
Type=simple
ExecStart=/opt/lirapanel/bin/lirapanel-agent serve
EnvironmentFile=/etc/lirapanel/lirapanel.env
WorkingDirectory=/opt/lirapanel
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF
}

if [ -f "$RELEASE_DIR/systemd/lirapanel-api.service" ]; then
  run install -m 0644 "$RELEASE_DIR/systemd/lirapanel-api.service" /etc/systemd/system/lirapanel-api.service
elif [ "$DRY_RUN" = "1" ]; then
  say "[dry-run] systemd/lirapanel-api.service not in release folder — would write built-in unit to /etc/systemd/system/lirapanel-api.service"
else
  write_api_unit
  say "+ wrote built-in /etc/systemd/system/lirapanel-api.service (release copy missing)"
fi

if [ -f "$RELEASE_DIR/systemd/lirapanel-agent.service" ]; then
  run install -m 0644 "$RELEASE_DIR/systemd/lirapanel-agent.service" /etc/systemd/system/lirapanel-agent.service
elif [ "$DRY_RUN" = "1" ]; then
  say "[dry-run] systemd/lirapanel-agent.service not in release folder — would write built-in unit to /etc/systemd/system/lirapanel-agent.service"
else
  write_agent_unit
  say "+ wrote built-in /etc/systemd/system/lirapanel-agent.service (release copy missing)"
fi

# Keep the docs next to the binaries for the systemd Documentation= links.
if [ -f "$RELEASE_DIR/docs/INSTALL-VPS.md" ]; then
  run mkdir -p "$INSTALL_PREFIX/docs"
  run install -m 0644 "$RELEASE_DIR/docs/INSTALL-VPS.md" "$INSTALL_PREFIX/docs/INSTALL-VPS.md"
fi

if [ "$WITH_MARIADB" != "1" ]; then
  # The shipped API unit Wants=mariadb.service; without MariaDB that
  # would log a failed unit on every start. Drop the dependency.
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would remove mariadb.service from lirapanel-api.service After=/Wants= (--without-mariadb)."
  else
    sed -i -e 's/^After=network.target mariadb.service$/After=network.target/' -e '/^Wants=mariadb.service$/d' /etc/systemd/system/lirapanel-api.service
    say "+ lirapanel-api.service: mariadb.service dependency removed (--without-mariadb)"
  fi
fi
run systemctl daemon-reload
ENABLE_UNITS=""
[ "$WITH_MARIADB" = "1" ] && ENABLE_UNITS="$ENABLE_UNITS mariadb"
[ "$WITH_PHP" = "1" ] && ENABLE_UNITS="$ENABLE_UNITS $PHP_FPM_SERVICE"
ENABLE_UNITS="$ENABLE_UNITS nginx lirapanel-api lirapanel-agent"
# shellcheck disable=SC2086
run systemctl enable $ENABLE_UNITS
unset ENABLE_UNITS
if [ "$WITH_DOCKER" = "1" ]; then
  run_ok systemctl enable docker
  run_ok systemctl start docker
  say "Docker enabled. Panel containers run with no-new-privileges + cap-drop ALL."
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would check: docker compose version (stacks need the Compose plugin)"
  elif docker compose version >/dev/null 2>&1; then
    say "Docker Compose plugin OK: $(docker compose version --short 2>/dev/null || echo present)"
  else
    warn "Docker Compose plugin not found — single containers work, but"
    warn "Compose stacks will refuse until you install the compose plugin"
    warn "for $OS_LABEL (see docs/OS-SUPPORT.md)."
  fi
  say "WARNING: Docker port publishing bypasses $FIREWALL_TOOL (its own iptables chains)."
  say "Only map container ports you intend to expose to the internet."
else
  say "Docker not installed (default). Add it later: sudo bash install.sh --with-docker"
fi
if [ "$WITH_MARIADB" = "1" ]; then
  run systemctl start mariadb
else
  say "MariaDB not started (--without-mariadb: not installed by this run)."
fi
if [ "$WITH_PHP" = "1" ]; then
  ensure_php_pool "$PHP_VERSION"
  run systemctl start "$PHP_FPM_SERVICE"
else
  say "Base PHP-FPM not started (--without-php: not installed by this run)."
fi
# rc6 repair: websites may use another installed PHP version whose FPM
# is inactive (live audit: site php8.3, php8.3-fpm inactive, 8.4 active).
for _v in 8.1 8.2 8.3 8.4 8.5; do
  if [ -d "$LIRA_PHP_ETC_ROOT/$_v" ]; then
    # Only repair pools for versions whose FPM is really installed;
    # a leftover /etc/php/<v> directory alone is not proof.
    if [ "$DRY_RUN" = "1" ] || php_fpm_installed "$_v"; then
      ensure_php_pool "$_v"
    fi
    run_ok systemctl enable --now "$(php_service_name "$_v")"
  fi
done
unset _v
# Restart (not just start) the LiraPanel services so upgrades pick up new
# binaries and the new env file. Safe on first install too.
run systemctl restart lirapanel-api
run systemctl restart lirapanel-agent

# --- Panel nginx vhost (rc26 ports) ---------------------------------------------------
# 2087 HTTPS admin, 2083 HTTPS user/reseller, 8080 HTTP -> 301 to
# 2087, 127.0.0.1:8081 internal webmail/phpMyAdmin bridge only.
# The API itself stays on 127.0.0.1:8090; nginx passes the arrival
# port as X-Lira-Panel-Port and the API enforces role-per-port login.
step "Installing panel nginx site (2087 admin + 2083 user/reseller HTTPS -> 127.0.0.1:8090; 8080 redirects to 2087; 127.0.0.1:8081 internal bridge)"
# EL nginx includes conf.d/*.conf only, so the panel vhost needs the
# .conf suffix there; Debian/Ubuntu keep the sites-available name.
if [ "$OS_FAMILY" = "el" ]; then
  PANEL_VHOST_PATH="$NGINX_AVAILABLE/lirapanel-panel.conf"
else
  PANEL_VHOST_PATH="$NGINX_AVAILABLE/lirapanel-panel"
fi

# Panel TLS certificate for 2087/2083, in order:
#   1. Let's Encrypt cert for the panel hostname (state.json
#      panel_hostname, else LIRA_PANEL_HOSTNAME env, else the system
#      hostname $MAILNAME) when /etc/letsencrypt/live/<host>/ exists.
#   2. Self-signed cert in $CONFIG_DIR/panel-tls/ (SAN: panel
#      hostname + system hostname + server IP + 127.0.0.1, 825 days,
#      key 0600), generated once and reused on upgrade; regenerated
#      only if missing/incomplete/expired. Delete the directory and
#      re-run to force a fresh one (e.g. after the server IP changes).
# Browsers warn on the self-signed cert (and on the LE cert when the
# panel is opened by IP instead of by its domain) — that is expected
# until the panel domain + SSL are set up in the panel, after which
# re-running the installer picks the LE cert up automatically.
PANEL_TLS_DIR="$CONFIG_DIR/panel-tls"
PANEL_TLS_CERT=""
PANEL_TLS_KEY=""
PANEL_TLS_SOURCE=""
PANEL_TLS_HOST=""
PANEL_HOSTNAME=""

# valid_panel_hostname() is defined with the v1.2.0 hostname helpers.
detect_panel_hostname() {
  local cand=""
  # The hostname chosen this run (flag/prompt/existing) wins.
  if valid_panel_hostname "$INSTALL_PANEL_HOSTNAME"; then
    PANEL_HOSTNAME="$INSTALL_PANEL_HOSTNAME"
    return 0
  fi
  # JSON state store only; with the PostgreSQL store the setting is
  # not in state.json, so fall through to env / system hostname.
  if [ -f "$STATE_FILE" ]; then
    cand="$(sed -n 's/.*"panel_hostname"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$STATE_FILE" 2>/dev/null | head -n 1)"
    cand="$(printf '%s' "$cand" | tr '[:upper:]' '[:lower:]')"
    if valid_panel_hostname "$cand"; then
      PANEL_HOSTNAME="$cand"
      return 0
    fi
  fi
  cand="$(env_value LIRA_PANEL_HOSTNAME | tr '[:upper:]' '[:lower:]')"
  if valid_panel_hostname "$cand"; then
    PANEL_HOSTNAME="$cand"
  fi
}

select_panel_tls_cert() {
  local host san ip cn
  detect_panel_hostname
  for host in "$PANEL_HOSTNAME" "$MAILNAME"; do
    [ -n "$host" ] || continue
    if [ -f "/etc/letsencrypt/live/$host/fullchain.pem" ] && \
       [ -f "/etc/letsencrypt/live/$host/privkey.pem" ]; then
      PANEL_TLS_CERT="/etc/letsencrypt/live/$host/fullchain.pem"
      PANEL_TLS_KEY="/etc/letsencrypt/live/$host/privkey.pem"
      PANEL_TLS_SOURCE="Let's Encrypt cert for $host"
      PANEL_TLS_HOST="$host"
      say "Panel TLS (2087/2083): using existing $PANEL_TLS_SOURCE."
      say "Opening the panel by IP will still warn (name mismatch);"
      say "open https://$host:2087 / :2083 for a clean certificate."
      return 0
    fi
  done

  PANEL_TLS_CERT="$PANEL_TLS_DIR/fullchain.pem"
  PANEL_TLS_KEY="$PANEL_TLS_DIR/privkey.pem"
  PANEL_TLS_SOURCE="self-signed cert in $PANEL_TLS_DIR"
  if [ -s "$PANEL_TLS_CERT" ] && [ -s "$PANEL_TLS_KEY" ]; then
    if command -v openssl >/dev/null 2>&1 && \
       ! openssl x509 -in "$PANEL_TLS_CERT" -noout -checkend 0 >/dev/null 2>&1; then
      warn "existing panel self-signed cert is expired/unreadable — regenerating it."
    elif [ -n "$PANEL_HOSTNAME" ] && command -v openssl >/dev/null 2>&1 && \
       ! openssl x509 -in "$PANEL_TLS_CERT" -noout -text 2>/dev/null | grep -q "DNS:$PANEL_HOSTNAME"; then
      warn "existing panel self-signed cert does not cover $PANEL_HOSTNAME — regenerating it with the new hostname."
    else
      say "Panel TLS (2087/2083): reusing existing $PANEL_TLS_SOURCE."
      if [ "$DRY_RUN" != "1" ]; then
        chmod 0600 "$PANEL_TLS_KEY" || true
        chmod 0644 "$PANEL_TLS_CERT" || true
      fi
      return 0
    fi
  fi

  cn="${PANEL_HOSTNAME:-$MAILNAME}"
  san="DNS:$MAILNAME,IP:127.0.0.1"
  if [ -n "$PANEL_HOSTNAME" ] && [ "$PANEL_HOSTNAME" != "$MAILNAME" ]; then
    san="DNS:$PANEL_HOSTNAME,$san"
  fi
  ip=""
  if command -v hostname >/dev/null 2>&1; then
    ip="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
  fi
  if printf '%s' "$ip" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$'; then
    san="$san,IP:$ip"
  fi
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would generate panel self-signed TLS cert (825 days):"
    say "[dry-run]   mkdir -p $PANEL_TLS_DIR (0700)"
    say "[dry-run]   openssl req -x509 -newkey rsa:2048 -nodes -days 825 \\"
    say "[dry-run]     -keyout $PANEL_TLS_KEY -out $PANEL_TLS_CERT \\"
    say "[dry-run]     -subj /CN=$cn -addext subjectAltName=$san"
    say "[dry-run]   chmod 0600 $PANEL_TLS_KEY; chmod 0644 $PANEL_TLS_CERT"
    say "[dry-run] (Skipped if a Let's Encrypt panel-domain cert exists"
    say "[dry-run]  at install time, or the self-signed cert already does.)"
    return 0
  fi
  if ! command -v openssl >/dev/null 2>&1; then
    echo "openssl not found — cannot generate the panel TLS certificate." >&2
    echo "Install openssl with $PKG_MANAGER and re-run the installer." >&2
    exit 1
  fi
  mkdir -p "$PANEL_TLS_DIR"
  chmod 0700 "$PANEL_TLS_DIR"
  # Write to temp files first so a failed openssl run never leaves a
  # half-written cert/key pair for nginx to choke on.
  if ! openssl req -x509 -newkey rsa:2048 -nodes -days 825 \
      -keyout "$PANEL_TLS_KEY.tmp" -out "$PANEL_TLS_CERT.tmp" \
      -subj "/CN=$cn" -addext "subjectAltName=$san" >/dev/null 2>&1; then
    rm -f "$PANEL_TLS_KEY.tmp" "$PANEL_TLS_CERT.tmp"
    echo "openssl failed to generate the panel TLS certificate." >&2
    exit 1
  fi
  chmod 0600 "$PANEL_TLS_KEY.tmp"
  chmod 0644 "$PANEL_TLS_CERT.tmp"
  mv "$PANEL_TLS_KEY.tmp" "$PANEL_TLS_KEY"
  mv "$PANEL_TLS_CERT.tmp" "$PANEL_TLS_CERT"
  say "+ generated panel self-signed TLS cert: $PANEL_TLS_CERT (SAN: $san, 825 days, key 0600)"
  say "Browsers will warn about this certificate until a panel domain"
  say "+ Let's Encrypt SSL is set up in the panel (then re-run install.sh)."
}

select_panel_tls_cert

# --- Panel hostname vhost + SSL attempt (v1.2.0) -------------------------------
# Mirrors the panel's own panel-domain vhost (handlers_rc6.go): HTTP
# serves the ACME webroot challenge and proxies to the API; HTTPS adds
# the 443 server + redirect. The 2087/2083 IP vhost is never removed,
# so it stays as a fallback whatever happens here.
PANEL_HOSTNAME_VHOST_PATH="$NGINX_AVAILABLE/lirapanel-panel-hostname.conf"
ACME_WEBROOT="$(env_value LIRA_ACME_WEBROOT)"
[ -n "$ACME_WEBROOT" ] || ACME_WEBROOT="/var/www/lirapanel-acme"

write_panel_hostname_vhost() { # $1 = http|https
  local mode="$1" host="$INSTALL_PANEL_HOSTNAME"
  [ -n "$host" ] || return 0
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would write panel hostname vhost ($mode) for $host to $PANEL_HOSTNAME_VHOST_PATH"
    say "[dry-run]   (server_name $host; ACME webroot $ACME_WEBROOT; proxy to 127.0.0.1:8090;"
    if [ "$mode" = "https" ]; then
      say "[dry-run]    443 ssl with /etc/letsencrypt/live/$host/ cert + HTTP->HTTPS redirect;"
      say "[dry-run]    NO HSTS header — installer vhosts never send one, so a later"
      say "[dry-run]    certificate problem can never lock the browser out)"
    else
      say "[dry-run]    port 80 only until SSL is issued)"
    fi
    return 0
  fi
  mkdir -p "$ACME_WEBROOT/.well-known/acme-challenge"
  chmod 0755 "$ACME_WEBROOT" "$ACME_WEBROOT/.well-known" "$ACME_WEBROOT/.well-known/acme-challenge" || true
  if [ "$mode" = "https" ]; then
    cat > "$PANEL_HOSTNAME_VHOST_PATH" <<EOF
# Managed by LiraPanel — panel hostname (HTTPS). IP:2087/IP:2083 stay as fallback.
server {
    listen 80;
    listen [::]:80;
    server_name $host;
    client_max_body_size 2048m;
    location ^~ /.well-known/acme-challenge/ {
        root $ACME_WEBROOT;
        default_type "text/plain";
        try_files \$uri =404;
    }
    location / {
        return 301 https://\$host\$request_uri;
    }
}
server {
    listen 443 ssl http2;
    listen [::]:443 ssl http2;
    server_name $host;
    client_max_body_size 2048m;
    ssl_certificate /etc/letsencrypt/live/$host/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/$host/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_prefer_server_ciphers off;
    # Deliberately NO HSTS header here (or in any installer vhost):
    # if this certificate ever expires or is replaced by a
    # self-signed one, HSTS would make the browser refuse the panel
    # with ERR_CERT_AUTHORITY_INVALID and no Proceed button.
    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_set_header Host \$host;
        proxy_set_header X-Lira-Panel-Port \$server_port;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$remote_addr;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_http_version 1.1;
        proxy_set_header Upgrade \$http_upgrade;
        proxy_set_header Connection "upgrade";
    }
}
EOF
  else
    cat > "$PANEL_HOSTNAME_VHOST_PATH" <<EOF
# Managed by LiraPanel — panel hostname (HTTP). IP:2087/IP:2083 stay as fallback.
server {
    listen 80;
    listen [::]:80;
    server_name $host;
    client_max_body_size 2048m;
    location ^~ /.well-known/acme-challenge/ {
        root $ACME_WEBROOT;
        default_type "text/plain";
        try_files \$uri =404;
    }
    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_set_header Host \$host;
        proxy_set_header X-Lira-Panel-Port \$server_port;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$remote_addr;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_http_version 1.1;
        proxy_set_header Upgrade \$http_upgrade;
        proxy_set_header Connection "upgrade";
    }
}
EOF
  fi
  chmod 0644 "$PANEL_HOSTNAME_VHOST_PATH"
  if [ "$NGINX_ENABLED" != "$NGINX_AVAILABLE" ]; then
    ln -sfn "$PANEL_HOSTNAME_VHOST_PATH" "$NGINX_ENABLED/lirapanel-panel-hostname.conf"
  fi
  say "+ wrote panel hostname vhost ($mode) for $host: $PANEL_HOSTNAME_VHOST_PATH"
}


# nginx -t with capture + auto-fix common EL failures, retry.
# AlmaLinux 9 ships nginx 1.20: the standalone http2 directive is unknown there.
nginx_test_autofix() {
  local out rc
  out="$(nginx -t 2>&1)"; rc=$?
  printf '%s\n' "$out" >> "${LOG_FILE:-/var/log/lirapanel-install.log}" 2>/dev/null || true
  [ $rc -eq 0 ] && { printf '%s\n' "$out"; return 0; }
  warn "nginx -t failed: $out"
  warn "Auto-fixing common causes and retrying..."
  # 1. http2 directive unsupported on nginx <1.25.1
  for f in "$PANEL_VHOST_PATH" "$PANEL_HOSTNAME_VHOST_PATH" /etc/nginx/nginx.conf /etc/nginx/conf.d/*.conf /etc/nginx/sites-available/* /etc/nginx/snippets/*.conf /etc/nginx/snippets/lirapanel-apps/*.conf; do
    [ -f "$f" ] || continue
    sed -i --follow-symlinks -E 's/^[[:space:]]*http2[[:space:]]+on;[[:space:]]*$//' "$f" 2>/dev/null || true
    sed -i --follow-symlinks -E 's/(listen[[:space:]]+[^;]*ssl)([[:space:]]+http2)*;/\1 http2;/' "$f" 2>/dev/null || true
    # dedupe http2 http2
    sed -i --follow-symlinks -E 's/http2[[:space:]]+http2/http2/g' "$f"; [ -f /proc/net/if_inet6 ] || sed -i --follow-symlinks -E '/listen[[:space:]]+\[::\]:/d' "$f" 2>/dev/null || true 2>/dev/null || true
  done
  # 2. cert perms + SELinux context
  if command -v restorecon >/dev/null 2>&1; then
    restorecon -R /etc/letsencrypt /etc/nginx 2>/dev/null || true
  fi
  if command -v setsebool >/dev/null 2>&1; then
    setsebool -P httpd_can_network_connect on 2>/dev/null || true
  fi
  out="$(nginx -t 2>&1)"; rc=$?
  printf '%s\n' "$out" >> "${LOG_FILE:-/var/log/lirapanel-install.log}" 2>/dev/null || true
  printf '%s\n' "$out"
  if [ $rc -ne 0 ]; then
    NGINX_TEST_ERROR="$(printf '%s' "$out" | tail -n 3 | tr '\n' ' ')"
    return 1
  fi
  say "nginx -t OK after auto-fix."
  return 0
}



# Certbot validates --deploy-hook BEFORE issuing: the hook file must
# exist and be executable at certbot invocation time, or certbot
# aborts with "Unable to find deploy-hook command ... in the PATH"
# (v1.2.7 bug: hook was only created after certbot succeeded, in
# activate_panel_https). Create+chmod it before every certbot call;
# if that fails, omit --deploy-hook entirely rather than fail SSL.
CERTBOT_DEPLOY_HOOK="${CERTBOT_DEPLOY_HOOK:-/etc/letsencrypt/renewal-hooks/deploy/lirapanel-reload-nginx}"
ensure_certbot_deploy_hook() {
  mkdir -p "$(dirname "$CERTBOT_DEPLOY_HOOK")" 2>/dev/null || return 1
  printf '#!/bin/sh\nnginx -t && systemctl reload-or-restart nginx\n' > "$CERTBOT_DEPLOY_HOOK" 2>/dev/null || return 1
  chmod 0755 "$CERTBOT_DEPLOY_HOOK" 2>/dev/null || return 1
  [ -x "$CERTBOT_DEPLOY_HOOK" ]
}
certbot_hook_args() {
  if ensure_certbot_deploy_hook; then
    printf '%s' "--deploy-hook $CERTBOT_DEPLOY_HOOK"
  else
    printf '%s' ""
  fi
}

# v1.2.7 cross-OS: certbot renewal, MAC contexts, stock default server.
setup_certbot_renewal_and_mac() {
  if [ "$DRY_RUN" = "1" ]; then say "[dry-run] Would enable certbot renewal timer + deploy hook, SELinux/AppArmor allowances, neutralise stock default_server"; return 0; fi
  ensure_certbot_deploy_hook || true
  systemctl enable --now certbot-renew.timer 2>/dev/null || systemctl enable --now certbot.timer 2>/dev/null || true
  if command -v semanage >/dev/null 2>&1; then
    semanage fcontext -a -t cert_t '/etc/letsencrypt(/.*)?' 2>/dev/null || semanage fcontext -m -t cert_t '/etc/letsencrypt(/.*)?' 2>/dev/null || true
    semanage fcontext -a -t cert_t '/etc/lirapanel/panel-tls(/.*)?' 2>/dev/null || semanage fcontext -m -t cert_t '/etc/lirapanel/panel-tls(/.*)?' 2>/dev/null || true
    restorecon -R /etc/letsencrypt /etc/lirapanel/panel-tls 2>/dev/null || true
  fi
  if grep -q '/usr/sbin/nginx (enforce)' /sys/kernel/security/apparmor/profiles 2>/dev/null; then
    mkdir -p /etc/apparmor.d/local
    printf '/etc/letsencrypt/** r,\n/etc/lirapanel/panel-tls/** r,\n/usr/share/phpmyadmin/** r,\n/usr/share/roundcube/** r,\n/run/php/*.sock rw,\n' >> /etc/apparmor.d/local/usr.sbin.nginx
    apparmor_parser -r /etc/apparmor.d/usr.sbin.nginx 2>/dev/null || true
  fi
  sed -i -E 's/listen([[:space:]]+\[::\])?:80 default_server;/listen\1:80;/' /etc/nginx/nginx.conf /etc/nginx/conf.d/default.conf 2>/dev/null || true
}

# Activate HTTPS for the panel hostname after a certificate exists:
# HTTPS hostname vhost + 2087/2083 pointed at the LE cert + nginx
# reload-or-restart + env flag + API restart. Returns 1 if nginx -t
# fails (nothing reloaded).
activate_panel_https() { # $1 = hostname
  local host="$1"
  setup_certbot_renewal_and_mac
  write_panel_hostname_vhost https
  select_panel_tls_cert
  repair_panel_vhost_placeholders
  ensure_apps_include "$PANEL_VHOST_PATH"
  ensure_apps_include "$PANEL_HOSTNAME_VHOST_PATH"
  if ! nginx_test_autofix; then
    PANEL_SSL_REASON="certificate exists for $host but nginx -t failed: ${NGINX_TEST_ERROR:-unknown nginx error} (full log: $LOG_FILE)"
    return 1
  fi
  run_ok systemctl reload-or-restart nginx
  if grep -q '^LIRA_PANEL_HTTPS=' "$ENV_FILE" 2>/dev/null; then
    sed -i 's/^LIRA_PANEL_HTTPS=.*/LIRA_PANEL_HTTPS=1/' "$ENV_FILE"
  else
    printf 'LIRA_PANEL_HTTPS=1
' >> "$ENV_FILE"
  fi
  chmod 0600 "$ENV_FILE" || true
  run_ok systemctl restart lirapanel-api
  return 0
}

# Verify https://HOST:2087 with NO -k: this is exactly the browser
# check (trusted chain + hostname match + not expired). Success here
# is what "no SSL warning" means; anything else is not complete.
verify_panel_https() { # $1 = hostname
  local host="$1" i err=""
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would verify: curl -fsS https://$host:2087/ (no -k; must pass with no certificate warning)"
    return 0
  fi
  for i in 1 2 3 4 5; do
    if err="$(curl -fsS --max-time 10 -o /dev/null "https://$host:2087/" 2>&1)"; then
      PANEL_SSL_VERIFIED=1
      say "Panel SSL verified: https://$host:2087 answers with a trusted certificate (no browser warning)."
      return 0
    fi
    sleep 2
  done
  PANEL_SSL_REASON="https://$host:2087 did not verify: ${err:-curl failed}"
  return 1
}

# Classify a certbot failure into the exact root cause + fix, from
# certbot's own output. Prints the cause; never guesses beyond it.
classify_certbot_failure() { # $1 = log file, $2 = hostname
  local log="$1" host="$2"
  if grep -qiE 'rate.?limit|too many (certificates|failed validations|requests)' "$log"; then
    say "Root cause: Let's Encrypt RATE LIMIT for $host. Do NOT keep retrying —"
    say "  failed-validation limits reset after about an hour, certificate"
    say "  limits after about a week. Fix DNS/port 80 first, wait, then retry once."
  elif grep -qiE 'CAA|caa' "$log"; then
    say "Root cause: a DNS CAA record forbids Let's Encrypt for $host."
    say "  Fix: remove the CAA record or add: 0 issue \"letsencrypt.org\"  then retry."
  elif grep -qiE 'NXDOMAIN|no valid A records|DNS problem|Name or service not known|Could not resolve' "$log"; then
    say "Root cause: DNS for $host does not resolve to this server yet."
    panel_dns_fix_instructions "$host"
  elif grep -qiE 'unauthorized|Invalid response|404|403' "$log"; then
    say "Root cause: Let's Encrypt reached a web server for $host but the ACME"
    say "  challenge file was not served (nginx vhost / webroot problem, or DNS"
    say "  points at a different server / a proxy such as Cloudflare orange-cloud)."
    say "  Check: the panel hostname vhost is enabled, $ACME_WEBROOT is readable,"
    say "  and DNS is DNS-only (grey cloud). The installer self-test below shows"
    say "  whether this server serves the challenge path locally."
  elif grep -qiE 'Connection refused|connection reset|timed out|timeout|Timeout during connect|Network is unreachable' "$log"; then
    say "Root cause: Let's Encrypt could not connect to $host on port 80"
    say "  (connection refused / timed out). Usually the provider firewall or"
    say "  security group blocks port 80, or nginx is not listening on 80."
    say "  Fix: open 80/tcp (and 443/tcp) in the provider firewall AND this"
    say "  server's firewall, check 'ss -ltn | grep :80', then retry."
  else
    say "Root cause: certbot failed — its exact error is in the log lines above"
    say "  and in $log (full log: /var/log/letsencrypt/letsencrypt.log)."
  fi
}

# Local ACME webroot self-test: prove this server's nginx serves the
# challenge path for the panel hostname before blaming DNS/firewall.
acme_webroot_selftest() { # $1 = hostname; 0 = served correctly
  local host="$1" token="lirapanel-selftest-$$" got=""
  mkdir -p "$ACME_WEBROOT/.well-known/acme-challenge" 2>/dev/null || return 1
  printf '%s' "$token" > "$ACME_WEBROOT/.well-known/acme-challenge/$token" || return 1
  chmod 0644 "$ACME_WEBROOT/.well-known/acme-challenge/$token" 2>/dev/null || true
  got="$(curl -fsS --max-time 5 -H "Host: $host" \
    "http://127.0.0.1/.well-known/acme-challenge/$token" 2>/dev/null || true)"
  rm -f "$ACME_WEBROOT/.well-known/acme-challenge/$token"
  [ "$got" = "$token" ]
}

# certbot_failure_no_retry LOG: 0 when retrying (webroot again or
# standalone) cannot help and may make it worse — Let's Encrypt
# rate limits, a CAA record forbidding issuance, or DNS that does
# not resolve. Everything else (webroot/vhost not serving the
# challenge, unauthorized/404, connection refused/timeout) gets the
# standalone fallback below, which bypasses nginx entirely.
certbot_failure_no_retry() { # $1 = log file
  grep -qiE 'rate.?limit|too many (certificates|failed validations|requests)|CAA|NXDOMAIN|no valid A records|DNS problem' "$1"
}

# run_certbot_webroot HOST EMAIL_DESC LOG — first attempt, through
# the nginx ACME webroot vhost. Appends to LOG; returns certbot's
# exit code.
run_certbot_webroot() {
  local host="$1" email_desc="$2" log="$3" rc=0 hook_args
  hook_args="$(certbot_hook_args)"
  printf '\n=== certbot webroot attempt for %s ===\n' "$host" >> "$log"
  # shellcheck disable=SC2086 # email_desc/hook_args are fixed words
  certbot certonly --webroot -w "$ACME_WEBROOT" -d "$host" \
       --non-interactive --agree-tos --keep-until-expiring --cert-name "$host" $hook_args $email_desc \
       >> "$log" 2>&1 || rc=$?
  if [ "$rc" -ne 0 ] && [ -n "$hook_args" ] && grep -qi 'deploy-hook' "$log"; then
    printf '\n=== certbot webroot retry without deploy-hook for %s ===\n' "$host" >> "$log"
    rc=0
    # shellcheck disable=SC2086
    certbot certonly --webroot -w "$ACME_WEBROOT" -d "$host" \
         --non-interactive --agree-tos --keep-until-expiring --cert-name "$host" --disable-hook-validation $email_desc \
         >> "$log" 2>&1 || rc=$?
  fi
  return "$rc"
}

# run_certbot_standalone HOST EMAIL_DESC LOG — fallback attempt:
# stop nginx so certbot's own temporary server can bind port 80,
# run certbot --standalone, then ALWAYS restart nginx (success,
# failure, or interrupt) before returning certbot's exit code.
# This bypasses a broken nginx vhost/webroot, which is the usual
# reason the webroot attempt fails on a fresh install.
run_certbot_standalone() {
  local host="$1" email_desc="$2" log="$3" rc=0 hook_args
  hook_args="$(certbot_hook_args)"
  say "Certbot standalone fallback for $host: stopping nginx briefly so certbot can bind port 80 itself (nginx is restarted immediately afterwards, whatever happens)."
  printf '\n=== certbot standalone fallback for %s ===\n' "$host" >> "$log"
  if ! systemctl stop nginx >> "$log" 2>&1; then
    warn "could not stop nginx (see $log) — standalone certbot may fail if port 80 is still busy; nginx restart will still be attempted."
  fi
  # If the installer is interrupted while nginx is stopped, bring
  # nginx back before anything else.
  trap 'systemctl restart nginx >/dev/null 2>&1 || true' INT TERM
  # shellcheck disable=SC2086 # email_desc is one or two fixed words
  certbot certonly --standalone -d "$host" \
       --non-interactive --agree-tos --keep-until-expiring --cert-name "$host" $hook_args $email_desc \
       >> "$log" 2>&1 || rc=$?
  if [ "$rc" -ne 0 ] && [ -n "$hook_args" ] && grep -qi 'deploy-hook' "$log"; then
    printf '\n=== certbot standalone retry without deploy-hook for %s ===\n' "$host" >> "$log"
    rc=0
    # shellcheck disable=SC2086
    certbot certonly --standalone -d "$host" \
         --non-interactive --agree-tos --keep-until-expiring --cert-name "$host" --disable-hook-validation $email_desc \
         >> "$log" 2>&1 || rc=$?
  fi
  trap - INT TERM
  if systemctl restart nginx >> "$log" 2>&1; then
    say "nginx restarted after the certbot standalone attempt."
  else
    warn "FAILED to restart nginx after certbot standalone — check: systemctl status nginx; nginx -t; journalctl -u nginx -n 50 --no-pager"
  fi
  return "$rc"
}

# activate_and_verify_panel_ssl HOST METHOD — after certbot says a
# certificate exists: point nginx at it and verify https://HOST:2087
# with no -k. PANEL_SSL_ISSUED is set ONLY here, after verification,
# so "issued" in the final box always means verified-no-warning.
activate_and_verify_panel_ssl() {
  local host="$1" method="$2"
  if activate_panel_https "$host" && verify_panel_https "$host"; then
    PANEL_SSL_ISSUED=1
    PANEL_SSL_RESULT="Let's Encrypt SSL issued ($method) and verified for $host"
    say "Panel SSL: $PANEL_SSL_RESULT. https://$host:2087 has no browser warning."
    return 0
  fi
  PANEL_SSL_RESULT="certificate issued for $host ($method) but activation/verification failed"
  warn "Panel SSL FAILED: $PANEL_SSL_REASON"
  panel_ssl_retry_instructions "$host"
  return 1
}

# Attempt free Let's Encrypt SSL for the panel hostname, after nginx
# and the firewall are up. Order: existing cert reuse; DNS re-check;
# ACME webroot self-test; certbot --webroot; on failure (except
# rate-limit/CAA/DNS, where retrying cannot help) certbot
# --standalone with nginx stopped and always restarted. A failed
# webroot self-test goes straight to standalone (webroot would
# predictably fail and burn a Let's Encrypt validation). When SSL
# is required (known public hostname, not explicitly skipped),
# failure is NOT a fake success: PANEL_SSL_ISSUED stays 0, the exact
# reason + retry command are printed, and the final box/exit code
# report the install as incomplete (panel still reachable over
# http://HOST/ and self-signed https://IP:2087 so it can be fixed).
attempt_panel_ssl() {
  local host="$INSTALL_PANEL_HOSTNAME" email_desc="" log rc=0 selftest_ok=0
  if [ -z "$host" ] || reserved_panel_hostname "$host" || [ "$WITH_SSL" != "1" ] || [ "$PANEL_SSL_SKIPPED" = "1" ] || [ "$PANEL_SSL_WAIVED" = "1" ]; then
    say "Panel SSL: $PANEL_SSL_RESULT."
    return 0
  fi
  case "$ADMIN_EMAIL" in
    *@example.*|*@*.local|*@*.localdomain|admin@example.com)
      email_desc="--register-unsafely-without-email" ;;
    *) email_desc="-m $ADMIN_EMAIL" ;;
  esac
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would re-check DNS for $host, self-test the ACME webroot"
    say "[dry-run]   (http://127.0.0.1/.well-known/acme-challenge/ with Host: $host), then run:"
    say "[dry-run]   certbot certonly --webroot -w $ACME_WEBROOT -d $host --non-interactive --agree-tos --keep-until-expiring --cert-name "$host" --deploy-hook /etc/letsencrypt/renewal-hooks/deploy/lirapanel-reload-nginx $email_desc"
    say "[dry-run]   If webroot fails (or the self-test fails), the standalone"
    say "[dry-run]   fallback runs: systemctl stop nginx; certbot certonly"
    say "[dry-run]   --standalone -d $host --non-interactive --agree-tos"
    say "[dry-run]   --keep-until-expiring --cert-name "$host" --deploy-hook /etc/letsencrypt/renewal-hooks/deploy/lirapanel-reload-nginx $email_desc; systemctl restart nginx"
    say "[dry-run]   (nginx restarted ALWAYS, even if certbot fails or is"
    say "[dry-run]   interrupted). No retry/standalone for rate-limit, CAA or"
    say "[dry-run]   DNS failures — those cannot be fixed by retrying."
    say "[dry-run]   The HTTPS vhost sends NO HSTS header (installer vhosts"
    say "[dry-run]   never do), so a later certificate problem cannot lock"
    say "[dry-run]   the browser out with no Proceed button."
    say "[dry-run]   (log: /var/log/lirapanel-certbot.log)"
    if [ "$PANEL_DNS_STATUS" = "points" ]; then
      say "[dry-run] DNS points here, so a real install would issue the certificate,"
      say "[dry-run]   switch https://$host:2087 to it, and verify with curl (no -k)"
      say "[dry-run]   before reporting success. Box preview below shows that state."
      PANEL_SSL_ISSUED=1; PANEL_SSL_VERIFIED=1
      PANEL_SSL_RESULT="dry-run: DNS points here; would issue + verify Let's Encrypt for $host"
    elif [ "$PANEL_DNS_STATUS" = "mismatch" ] || [ "$PANEL_DNS_STATUS" = "unresolved" ]; then
      say "[dry-run] DNS does not point here ($PANEL_SSL_REASON), so a real install"
      say "[dry-run]   would NOT call certbot and would NOT report success until SSL"
      say "[dry-run]   is issued. Box preview below shows that incomplete state."
      PANEL_SSL_RESULT="dry-run: would not issue SSL ($PANEL_SSL_REASON)"
    else
      PANEL_SSL_RESULT="dry-run: would attempt Let's Encrypt for $host after the DNS check"
    fi
    return 0
  fi
  # Existing, unexpired certificate: reuse + activate + verify.
  if [ -f "/etc/letsencrypt/live/$host/fullchain.pem" ] && \
     [ -f "/etc/letsencrypt/live/$host/privkey.pem" ] && \
     openssl x509 -in "/etc/letsencrypt/live/$host/fullchain.pem" -noout -checkend 0 >/dev/null 2>&1; then
    if activate_panel_https "$host" && verify_panel_https "$host"; then
      PANEL_SSL_ISSUED=1
      PANEL_SSL_RESULT="existing Let's Encrypt cert for $host (reused and verified)"
      say "Panel SSL: $PANEL_SSL_RESULT."
    else
      PANEL_SSL_RESULT="existing Let's Encrypt cert for $host could not be activated/verified"
      warn "Panel SSL FAILED: $PANEL_SSL_REASON"
      panel_ssl_retry_instructions "$host"
    fi
    return 0
  fi
  if ! command -v certbot >/dev/null 2>&1; then
    PANEL_SSL_REASON="certbot is not installed, so no Let's Encrypt certificate could be issued"
    PANEL_SSL_RESULT="FAILED (certbot not found)"
    warn "Panel SSL FAILED: $PANEL_SSL_REASON. Re-run the installer with --with-ssl, or install certbot, then retry."
    panel_ssl_retry_instructions "$host"
    return 0
  fi
  # DNS may have been fixed (or broken) since the preflight; check
  # again so certbot is only called when it can succeed.
  if ! check_panel_dns "$host"; then
    PANEL_SSL_RESULT="FAILED (DNS does not point to this server)"
    warn "Panel SSL FAILED: $PANEL_SSL_REASON. Certbot was not called (it cannot succeed until DNS points here)."
    panel_dns_fix_instructions "$host"
    panel_ssl_retry_instructions "$host"
    return 0
  fi
  say "DNS check OK: $host -> $PANEL_DNS_IPS (this server)."
  step "Issuing free Let's Encrypt SSL for $host"
  log="/var/log/lirapanel-certbot.log"
  if ! : > "$log" 2>/dev/null; then
    log="/tmp/lirapanel-certbot.log"
    : > "$log" 2>/dev/null || true
  fi
  # Port 80 / nginx vhost / webroot self-test before certbot.
  run_ok systemctl reload-or-restart nginx
  if acme_webroot_selftest "$host"; then
    selftest_ok=1
    say "ACME webroot self-test OK: nginx serves /.well-known/acme-challenge/ for $host on port 80."
  else
    warn "ACME webroot self-test FAILED: nginx on this server did not serve http://$host/.well-known/acme-challenge/ from $ACME_WEBROOT (nginx vhost/webroot problem, or port 80 is taken by another service). Skipping the webroot attempt and using the certbot standalone fallback instead."
    warn "Check afterwards: nginx -t; ss -ltn | grep ':80 '; ls -la $ACME_WEBROOT/.well-known/acme-challenge/; journalctl -u nginx -n 50 --no-pager"
  fi
  if [ "$selftest_ok" = "1" ]; then
    rc=0
    run_certbot_webroot "$host" "$email_desc" "$log" || rc=$?
    if [ "$rc" = "0" ]; then
      cat "$log"
      activate_and_verify_panel_ssl "$host" "webroot" || true
      return 0
    fi
    cat "$log" >&2
    if certbot_failure_no_retry "$log"; then
      PANEL_SSL_REASON="certbot webroot failed for $host (exit $rc) with an error retrying cannot fix (rate limit, CAA, or DNS — see below); standalone fallback not attempted; see $log and /var/log/letsencrypt/letsencrypt.log"
      PANEL_SSL_RESULT="FAILED (certbot webroot; no-retry error; see $log)"
      warn "Panel SSL FAILED: $PANEL_SSL_REASON"
      classify_certbot_failure "$log" "$host"
      panel_ssl_retry_instructions "$host"
      return 0
    fi
    warn "Certbot webroot attempt failed (exit $rc) — retrying once with the standalone fallback (nginx stopped, then always restarted). Log: $log"
    sleep 2
  fi
  # Standalone fallback (also the first certbot attempt when the
  # webroot self-test failed). nginx is restarted inside, always.
  rc=0
  run_certbot_standalone "$host" "$email_desc" "$log" || rc=$?
  if [ "$rc" = "0" ]; then
    cat "$log"
    activate_and_verify_panel_ssl "$host" "standalone fallback" || true
    return 0
  fi
  cat "$log" >&2
  if [ "$selftest_ok" = "1" ]; then
    PANEL_SSL_REASON="certbot failed for $host by BOTH methods (webroot, then standalone fallback; last exit $rc); see $log and /var/log/letsencrypt/letsencrypt.log"
  else
    PANEL_SSL_REASON="ACME webroot self-test failed and certbot standalone fallback also failed for $host (exit $rc); see $log and /var/log/letsencrypt/letsencrypt.log"
  fi
  PANEL_SSL_RESULT="FAILED (certbot webroot + standalone; see $log)"
  warn "Panel SSL FAILED: $PANEL_SSL_REASON"
  classify_certbot_failure "$log" "$host"
  panel_ssl_retry_instructions "$host"
  return 0
}
write_panel_vhost() {
  # Built-in fallback, an exact mirror of the release
  # nginx/lirapanel-panel.conf. __LIRA_PHP_FPM_SOCK__ and
  # __LIRA_PANEL_TLS_CERT__/__LIRA_PANEL_TLS_KEY__ are replaced by
  # repair_panel_vhost_placeholders below — never hardcode a PHP
  # version or cert path here.
  cat > "$PANEL_VHOST_PATH" <<'EOF'
# LiraPanel panel site — installed by install.sh as
# /etc/nginx/sites-available/lirapanel-panel (symlinked into sites-enabled).
# In the release zip this file ships as nginx/lirapanel-panel.conf
# (lirapanel.conf in the source tree is an exact mirror, kept as the
# installer's fallback source name).
#
# rc26 port layout (the panel API itself stays on 127.0.0.1:8090):
#   2087/tcp  HTTPS admin panel         (super admin login only)
#   2083/tcp  HTTPS user/reseller panel (customer/reseller login only)
#   8080/tcp  plain HTTP, 301-redirects to https://<host>:2087
#   8081/tcp  127.0.0.1 ONLY, internal webmail/phpMyAdmin bridge
#             (LIRA_ROUNDCUBE_INTERNAL_URL=http://127.0.0.1:8081/webmail;
#             never opened in the firewall, no panel UI here)
# Website vhosts created by the panel are separate files
# (lirapanel-<domain>.conf) on ports 80/443; the panel-domain vhost
# (lirapanel-panel-hostname.conf) is separate too.
#
# __LIRA_PANEL_TLS_CERT__ / __LIRA_PANEL_TLS_KEY__ and
# __LIRA_PHP_FPM_SOCK__ are replaced by install.sh with the real
# certificate paths (Let's Encrypt panel-domain cert when present,
# else the self-signed /etc/lirapanel/panel-tls/ cert) and the
# detected PHP-FPM socket. Do not enable this file by hand without
# replacing those placeholders first.

server {
    listen 2087 ssl;
    listen [::]:2087 ssl;
    server_name _;

    # rc26: Admin panel port. The API (127.0.0.1:8090) enforces
    # which roles may log in on which port via X-Lira-Panel-Port
    # below; nginx serves the same UI/webmail/phpMyAdmin/apps on both.
    ssl_certificate __LIRA_PANEL_TLS_CERT__;
    ssl_certificate_key __LIRA_PANEL_TLS_KEY__;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_prefer_server_ciphers off;
    ssl_session_cache shared:LiraPanelSSL:10m;
    ssl_session_timeout 1d;
    # No HSTS here, and none in any installer vhost: these ports
    # are usually reached by IP with a self-signed cert until a
    # panel domain + Let's Encrypt cert is issued, and HSTS would
    # turn that warning into a hard block with no Proceed button.

    client_max_body_size 2048m; # rc27: panel DB import/file uploads; panel setting enforces the real limit

    # rc17: compress text responses (panel JS/CSS via the API, webmail,
    # phpMyAdmin). Everything is self-hosted; no CDN is involved. The API
    # already gzips its own assets and nginx never re-compresses those.
    gzip on;
    gzip_proxied any;
    gzip_comp_level 6;
    gzip_min_length 1024;
    gzip_types text/plain text/css application/javascript application/json
               image/svg+xml application/xml text/xml;

    # Roundcube webmail + phpMyAdmin on the panel vhost.
    location /webmail/ {
        alias /usr/share/roundcube/;
        index index.php;
        location ~ ^/webmail/(.+\.php)$ {
            alias /usr/share/roundcube/$1;
            include fastcgi_params;
            fastcgi_param SCRIPT_FILENAME /usr/share/roundcube/$1;
            fastcgi_param HTTPS on;
            fastcgi_pass unix:__LIRA_PHP_FPM_SOCK__;
        }
    }
    location /phpmyadmin/ {
        alias /usr/share/phpmyadmin/;
        index index.php;
        location ~ ^/phpmyadmin/(.+\.php)$ {
            alias /usr/share/phpmyadmin/$1;
            include fastcgi_params;
            fastcgi_param SCRIPT_FILENAME /usr/share/phpmyadmin/$1;
            fastcgi_param HTTPS on;
            fastcgi_pass unix:__LIRA_PHP_FPM_SOCK__;
        }
    }

    # rc8: Docker app reverse proxies (/apps/<stack>/). Per-stack
    # snippets are written by the panel; the include must exist in
    # BOTH panel port blocks (2087 and 2083).
    include /etc/nginx/snippets/lirapanel-apps/*.conf;

    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        # Overwrite (not append) so clients cannot spoof their IP in
        # audit/login history; API honours it only with LIRA_TRUST_PROXY=1.
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto https;
        # rc26: which panel port this request arrived on (2087 admin,
        # 2083 user/reseller). Overwritten here, never client-supplied.
        proxy_set_header X-Lira-Panel-Port $server_port;
        proxy_set_header Accept-Encoding $http_accept_encoding;
    }
}

server {
    listen 2083 ssl;
    listen [::]:2083 ssl;
    server_name _;

    # rc26: User/reseller panel port. The API (127.0.0.1:8090) enforces
    # which roles may log in on which port via X-Lira-Panel-Port
    # below; nginx serves the same UI/webmail/phpMyAdmin/apps on both.
    ssl_certificate __LIRA_PANEL_TLS_CERT__;
    ssl_certificate_key __LIRA_PANEL_TLS_KEY__;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_prefer_server_ciphers off;
    ssl_session_cache shared:LiraPanelSSL:10m;
    ssl_session_timeout 1d;
    # No HSTS here, and none in any installer vhost: these ports
    # are usually reached by IP with a self-signed cert until a
    # panel domain + Let's Encrypt cert is issued, and HSTS would
    # turn that warning into a hard block with no Proceed button.

    client_max_body_size 2048m; # rc27: panel DB import/file uploads; panel setting enforces the real limit

    # rc17: compress text responses (panel JS/CSS via the API, webmail,
    # phpMyAdmin). Everything is self-hosted; no CDN is involved. The API
    # already gzips its own assets and nginx never re-compresses those.
    gzip on;
    gzip_proxied any;
    gzip_comp_level 6;
    gzip_min_length 1024;
    gzip_types text/plain text/css application/javascript application/json
               image/svg+xml application/xml text/xml;

    # Roundcube webmail + phpMyAdmin on the panel vhost.
    location /webmail/ {
        alias /usr/share/roundcube/;
        index index.php;
        location ~ ^/webmail/(.+\.php)$ {
            alias /usr/share/roundcube/$1;
            include fastcgi_params;
            fastcgi_param SCRIPT_FILENAME /usr/share/roundcube/$1;
            fastcgi_param HTTPS on;
            fastcgi_pass unix:__LIRA_PHP_FPM_SOCK__;
        }
    }
    location /phpmyadmin/ {
        alias /usr/share/phpmyadmin/;
        index index.php;
        location ~ ^/phpmyadmin/(.+\.php)$ {
            alias /usr/share/phpmyadmin/$1;
            include fastcgi_params;
            fastcgi_param SCRIPT_FILENAME /usr/share/phpmyadmin/$1;
            fastcgi_param HTTPS on;
            fastcgi_pass unix:__LIRA_PHP_FPM_SOCK__;
        }
    }

    # rc8: Docker app reverse proxies (/apps/<stack>/). Per-stack
    # snippets are written by the panel; the include must exist in
    # BOTH panel port blocks (2087 and 2083).
    include /etc/nginx/snippets/lirapanel-apps/*.conf;

    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        # Overwrite (not append) so clients cannot spoof their IP in
        # audit/login history; API honours it only with LIRA_TRUST_PROXY=1.
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto https;
        # rc26: which panel port this request arrived on (2087 admin,
        # 2083 user/reseller). Overwritten here, never client-supplied.
        proxy_set_header X-Lira-Panel-Port $server_port;
        proxy_set_header Accept-Encoding $http_accept_encoding;
    }
}

# rc26: old plain-HTTP panel port. Redirect only — the panel itself
# is HTTPS on 2087 (admin) / 2083 (user+reseller) now. Kept open in
# the firewall so old bookmarks land on the admin login instead of timing out.
server {
    listen 8080;
    listen [::]:8080;
    server_name _;

    location / {
        return 301 https://$host:2087$request_uri;
    }
}

# rc26: internal-only bridge vhost. The panel API logs users into
# Roundcube server-side (handlers_rc21.go) over plain HTTP with a
# default Go http.Client (no InsecureSkipVerify), so it cannot use
# the self-signed https://127.0.0.1:2087/webmail. This localhost-only
# listener serves webmail/phpMyAdmin to the API bridge and nothing
# else: no panel proxy, no Docker apps, root is 404. 8081 must never
# be opened in the firewall / provider firewall.
server {
    listen 127.0.0.1:8081;
    server_name _;

    client_max_body_size 2048m; # rc27: panel DB import/file uploads; panel setting enforces the real limit

    location /webmail/ {
        alias /usr/share/roundcube/;
        index index.php;
        location ~ ^/webmail/(.+\.php)$ {
            alias /usr/share/roundcube/$1;
            include fastcgi_params;
            fastcgi_param SCRIPT_FILENAME /usr/share/roundcube/$1;
            # Plain HTTP on purpose (see above): no HTTPS fastcgi
            # param, so Roundcube does not set Secure cookies that
            # the bridge would forward to the browser.
            fastcgi_pass unix:__LIRA_PHP_FPM_SOCK__;
        }
    }
    location /phpmyadmin/ {
        alias /usr/share/phpmyadmin/;
        index index.php;
        location ~ ^/phpmyadmin/(.+\.php)$ {
            alias /usr/share/phpmyadmin/$1;
            include fastcgi_params;
            fastcgi_param SCRIPT_FILENAME /usr/share/phpmyadmin/$1;
            fastcgi_pass unix:__LIRA_PHP_FPM_SOCK__;
        }
    }

    location / {
        return 404;
    }
}
EOF
}

# Replace the placeholders in the installed panel vhost with the
# detected PHP-FPM socket and the selected panel TLS cert paths.
# The release conf ships placeholders, and an upgrade can inherit a
# vhost naming a PHP version that is no longer (or never was)
# installed — both would 502/break nginx, so repair in place,
# whatever the source was.
repair_panel_vhost_placeholders() {
  local _vhost="$PANEL_VHOST_PATH" _old=""
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would point panel vhost phpmyadmin/webmail fastcgi_pass"
    say "[dry-run] at the detected PHP $PHP_VERSION socket: unix:$PHP_FPM_SOCK"
    say "[dry-run] and set ssl_certificate to $PANEL_TLS_CERT"
    say "[dry-run] ($PANEL_TLS_SOURCE; key $PANEL_TLS_KEY) in $_vhost."
    return 0
  fi
  if [ ! -f "$_vhost" ]; then
    warn "panel vhost $_vhost missing — cannot check its placeholders."
    return 0
  fi
  _old="$(grep -oE '(/run/php/php[0-9]+\.[0-9]+-fpm\.sock|/var/opt/remi/php[0-9]+/run/php-fpm/www\.sock)' "$_vhost" | sort -u | tr '\n' ' ' || true)"
  sed -i -E \
    -e "s#__LIRA_PHP_FPM_SOCK__#$PHP_FPM_SOCK#g" \
    -e "s#unix:/run/php/php[0-9]+\.[0-9]+-fpm\.sock#unix:$PHP_FPM_SOCK#g" \
    -e "s#unix:/var/opt/remi/php[0-9]+/run/php-fpm/www\.sock#unix:$PHP_FPM_SOCK#g" \
    -e "s#__LIRA_PANEL_TLS_CERT__#$PANEL_TLS_CERT#g" \
    -e "s#__LIRA_PANEL_TLS_KEY__#$PANEL_TLS_KEY#g" \
    -e "s#^([[:space:]]*ssl_certificate_key[[:space:]]+)[^;]+;#\1$PANEL_TLS_KEY;#g" \
    -e "s#^([[:space:]]*ssl_certificate[[:space:]]+)[^;]+;#\1$PANEL_TLS_CERT;#g" \
    "$_vhost"
  if [ -n "$_old" ] && [ "$_old" != "$PHP_FPM_SOCK " ]; then
    say "+ repaired panel vhost PHP-FPM socket: ${_old}-> $PHP_FPM_SOCK (detected PHP $PHP_VERSION)"
  else
    say "+ panel vhost PHP-FPM socket set to $PHP_FPM_SOCK (detected PHP $PHP_VERSION)"
  fi
  say "+ panel vhost TLS cert set to $PANEL_TLS_CERT ($PANEL_TLS_SOURCE)"
  if grep -q '__LIRA_' "$_vhost"; then
    echo "Panel vhost $_vhost still contains unreplaced __LIRA_ placeholders:" >&2
    grep -n '__LIRA_' "$_vhost" >&2 || true
    echo "Refusing to reload nginx with a broken panel vhost." >&2
    exit 1
  fi
  if [ ! -S "$PHP_FPM_SOCK" ]; then
    warn "detected PHP-FPM socket $PHP_FPM_SOCK does not exist yet —"
    warn "phpmyadmin/webmail will 502 until $PHP_FPM_SERVICE is running."
    warn "Check: systemctl status $PHP_FPM_SERVICE"
  fi
}

PANEL_VHOST_SRC=""
if [ -f "$RELEASE_DIR/nginx/lirapanel-panel.conf" ]; then
  PANEL_VHOST_SRC="$RELEASE_DIR/nginx/lirapanel-panel.conf"
elif [ -f "$RELEASE_DIR/nginx/lirapanel.conf" ]; then
  PANEL_VHOST_SRC="$RELEASE_DIR/nginx/lirapanel.conf"
fi
# An old release conf (single plain-HTTP 8080 block) must never
# downgrade the rc26 port layout: if the shipped file has no 2087
# listener, ignore it and write the built-in vhost instead.
if [ -n "$PANEL_VHOST_SRC" ] && ! grep -q 'listen 2087' "$PANEL_VHOST_SRC"; then
  warn "$PANEL_VHOST_SRC has no 'listen 2087' (old port layout) — ignoring it and writing the built-in rc26 panel vhost."
  PANEL_VHOST_SRC=""
fi

# Upgrade repair note: if the EXISTING vhost names a PHP version whose
# FPM is not installed, say so before it is replaced/repaired below.
if [ -f "$PANEL_VHOST_PATH" ]; then
  for _oldv in $(grep -oE 'php[0-9]+\.[0-9]+-fpm\.sock' "$PANEL_VHOST_PATH" 2>/dev/null | sed -E 's/^php([0-9]+\.[0-9]+)-fpm\.sock$/\1/' | sort -u); do
    if ! php_fpm_installed "$_oldv"; then
      say "Existing panel vhost uses php${_oldv}-fpm.sock but php${_oldv}-fpm is not installed — it will be repaired to $PHP_FPM_SOCK."
    fi
  done
  unset _oldv
fi

# Keep the previous panel vhost so a failed nginx -t below can roll
# back instead of leaving a broken config on disk (the running nginx
# keeps serving the old config until a successful reload either way).
PANEL_VHOST_PREV=""
if [ "$DRY_RUN" != "1" ] && [ -f "$PANEL_VHOST_PATH" ]; then
  cp -a "$PANEL_VHOST_PATH" "$PANEL_VHOST_PATH.lirapanel-prev"
  PANEL_VHOST_PREV="$PANEL_VHOST_PATH.lirapanel-prev"
fi

if [ -n "$PANEL_VHOST_SRC" ]; then
  run install -m 0644 "$PANEL_VHOST_SRC" "$PANEL_VHOST_PATH"
elif [ "$DRY_RUN" = "1" ]; then
  say "[dry-run] nginx/lirapanel-panel.conf not in release folder (or old layout) — would write built-in rc26 panel vhost (2087/2083 HTTPS, 8080 redirect, 127.0.0.1:8081 internal) to $PANEL_VHOST_PATH"
else
  write_panel_vhost
  say "+ wrote built-in $PANEL_VHOST_PATH (release copy missing or old layout)"
fi
repair_panel_vhost_placeholders
if [ "$OS_FAMILY" = "el" ]; then
  say "EL nginx: panel vhost lives directly in conf.d (no sites-enabled symlink)."
else
  run ln -sfn "$PANEL_VHOST_PATH" "$NGINX_ENABLED/lirapanel-panel"
fi

# rc8 Docker app public access: per-stack reverse-proxy snippets live
# in /etc/nginx/snippets/lirapanel-apps/<stack>.conf and are included
# by the panel vhosts, so catalog apps open at /apps/<stack>/ on the
# panel address while containers stay bound to 127.0.0.1. Existing
# snippets/htpasswd files and existing stacks (including any public
# container bind fixed by hand) are preserved — only directories and
# a missing include line are added.
run mkdir -p /etc/nginx/snippets/lirapanel-apps /etc/nginx/lirapanel-apps-auth
if [ "$OS_FAMILY" = "el" ]; then
  # Website vhosts include snippets/fastcgi-php.conf (Debian/Ubuntu
  # ship it; EL nginx does not). Create the equivalent snippet so
  # panel-generated vhosts pass nginx -t on EL.
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would write /etc/nginx/snippets/fastcgi-php.conf (EL equivalent of the Debian snippet) if missing."
  elif [ ! -f /etc/nginx/snippets/fastcgi-php.conf ]; then
    cat > /etc/nginx/snippets/fastcgi-php.conf <<'SNIPPET_EOF'
try_files $fastcgi_script_name =404;
# Managed by LiraPanel — EL equivalent of Debian's fastcgi-php snippet.
fastcgi_split_path_info ^(.+\.php)(/.+)$;
fastcgi_index index.php;
include fastcgi_params;
fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
fastcgi_param PATH_INFO $fastcgi_path_info;
SNIPPET_EOF
    chmod 0644 /etc/nginx/snippets/fastcgi-php.conf
    say "+ wrote /etc/nginx/snippets/fastcgi-php.conf (EL)"
  fi
fi
ensure_apps_include() {
  # rc26: the panel vhost has several server blocks and the include
  # is needed in EACH HTTPS panel block (2087 + 2083; the panel-
  # domain vhost's 443 block too) — but never in the 8080 redirect,
  # the 127.0.0.1:8081 internal bridge, or an HTTP redirect block.
  # The shipped template already carries the include in both panel
  # blocks; this repairs files that lost it, per server block, and
  # is idempotent. (The old logic inserted before the LAST
  # 'location / {' only, which with the rc26 layout would land in
  # the internal 8081 block and miss 2083 entirely.)
  local _f="$1" _tmp=""
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would ensure 'include /etc/nginx/snippets/lirapanel-apps/*.conf;'"
    say "[dry-run] inside every HTTPS server block of $_f that lacks it (if it exists)."
    return 0
  fi
  [ -f "$_f" ] || return 0
  _tmp="$_f.lirapanel-tmp"
  awk '
    function flush(   i, want, has, done) {
      if (n == 0) return
      want = 0; has = 0
      for (i = 1; i <= n; i++) {
        if (buf[i] ~ /^[[:space:]]*listen[[:space:]]+.*ssl/) want = 1
        if (buf[i] ~ /snippets\/lirapanel-apps/) has = 1
      }
      done = 0
      for (i = 1; i <= n; i++) {
        if (want && !has && !done && buf[i] ~ /^    location \/ \{/) {
          print "    # LiraPanel rc8: Docker app reverse proxies (/apps/<stack>/)"
          print "    include /etc/nginx/snippets/lirapanel-apps/*.conf;"
          print ""
          done = 1; added++
        }
        print buf[i]
      }
      if (want && !has && !done) missing++
      n = 0
    }
    {
      if (!inblock && $0 ~ /^server[[:space:]]*\{/) {
        inblock = 1; depth = 0; n = 0
      }
      if (inblock) {
        buf[++n] = $0
        tmp = $0; depth += gsub(/\{/, "{", tmp)
        tmp = $0; depth -= gsub(/\}/, "}", tmp)
        if (depth <= 0) { inblock = 0; flush() }
      } else {
        print
      }
    }
    END {
      flush()
      if (added > 0) print "added:" added > "/dev/stderr"
      if (missing > 0) print "missing:" missing > "/dev/stderr"
    }
  ' "$_f" > "$_tmp" 2> "$_tmp.log"
  if grep -q '^missing:' "$_tmp.log"; then
    warn "an HTTPS server block in $_f has no 'location / {' — cannot add the Docker app proxy include there; /apps/<stack>/ will not work on that port until it is added by hand."
  fi
  if grep -q '^added:' "$_tmp.log"; then
    mv "$_tmp" "$_f" && chmod 0644 "$_f"
    say "+ added Docker app proxy include to HTTPS block(s) of $_f (/apps/<stack>/ -> localhost container ports)"
  else
    rm -f "$_tmp"
    say "Docker app proxy include already present in every HTTPS block of $_f — keeping it."
  fi
  rm -f "$_tmp.log"
}
# v1.2.0: panel hostname vhost (HTTP until SSL succeeds below, HTTPS
# when a Let's Encrypt cert already exists for the hostname).
if [ -n "$INSTALL_PANEL_HOSTNAME" ]; then
  if [ "$PANEL_HTTPS_ENV" = "1" ]; then
    write_panel_hostname_vhost https
  else
    write_panel_hostname_vhost http
  fi
fi
ensure_apps_include "$PANEL_VHOST_PATH"
ensure_apps_include "$NGINX_AVAILABLE/lirapanel-panel-hostname.conf"

# Remove the stock nginx welcome site, but only if it is exactly the
# default symlink shipped by Ubuntu (never delete a custom site).
if [ -L "$NGINX_ENABLED/default" ]; then
  DEFAULT_TARGET="$(readlink "$NGINX_ENABLED/default" || true)"
  case "$DEFAULT_TARGET" in
    *sites-available/default)
      say "Removing the stock nginx default site symlink ($NGINX_ENABLED/default -> $DEFAULT_TARGET)."
      say "Note: the file $NGINX_AVAILABLE/default is kept; only the enabled symlink is removed."
      run rm -f "$NGINX_ENABLED/default"
      ;;
    *)
      warn "$NGINX_ENABLED/default points to '$DEFAULT_TARGET' (not the stock default) — leaving it alone."
      ;;
  esac
else
  say "No stock nginx default site symlink found — nothing to remove."
fi

if [ "$DRY_RUN" = "1" ]; then
  say "[dry-run] nginx -t && systemctl reload-or-restart nginx (reload-or-restart, not reload: on a fresh install nginx may be inactive, and plain reload fails on an inactive unit; previous panel vhost kept as lirapanel-panel.lirapanel-prev for rollback)"
elif nginx -t; then
  # reload-or-restart, not reload: fresh installs can have nginx
  # installed+enabled but not yet active, and `systemctl reload
  # nginx` fails on an inactive unit — under set -e that aborted the
  # install here, before firewall/health/final box, even though the
  # vhost was valid. reload-or-restart reloads when running and
  # starts nginx when it is not (same fix as API provisioning).
  run systemctl reload-or-restart nginx
  say "nginx reloaded/started: panel on https://<server-IP>:2087 (admin) and :2083 (user/reseller), 8080 redirects to 2087."
else
  warn "nginx -t FAILED with the new panel vhost — NOT reloading nginx."
  if [ -n "$PANEL_VHOST_PREV" ] && [ -f "$PANEL_VHOST_PREV" ]; then
    cp -a "$PANEL_VHOST_PREV" "$PANEL_VHOST_PATH"
    warn "Restored the previous panel vhost from $PANEL_VHOST_PREV."
    if nginx -t; then
      run_ok systemctl reload-or-restart nginx
      warn "Previous panel vhost is live again. Fix the error above, then re-run install.sh."
    else
      warn "nginx -t still fails with the previous vhost — another site config is broken; nginx was not reloaded."
    fi
  fi
  echo "Panel nginx vhost failed validation; install aborted before firewall/health steps." >&2
  exit 1
fi

# --- SELinux (EL) / AppArmor (Debian/Ubuntu) -----------------------------------
step "Mandatory access control ($([ "$OS_FAMILY" = "el" ] && echo SELinux || echo AppArmor))"
if [ "$OS_FAMILY" = "el" ]; then
  # Never disable SELinux silently. Set the booleans/contexts the panel
  # stack needs; every step is warn-only so a missing tool is reported,
  # and the mode is printed at the end for the operator to verify.
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] SELinux: getenforce; setsebool -P httpd_can_network_connect on httpd_can_network_connect_db on httpd_can_sendmail on named_write_master_zones on antivirus_can_scan_system on"
    say "[dry-run] SELinux ports: semanage port -a/-m -t http_port_t -p tcp 2087 2083 8080 8081"
    say "[dry-run] SELinux contexts: semanage fcontext httpd_sys_rw_content_t for $WEB_ROOT(/.*)? + $LIRA_APP_ROOT(/.*)?, restorecon -R"
    say "[dry-run] SELinux is NOT disabled or set permissive by this installer."
  else
    say "SELinux mode: $(getenforce 2>/dev/null || echo 'getenforce not found')"
    for _bool in httpd_can_network_connect httpd_can_network_connect_db httpd_can_sendmail named_write_master_zones antivirus_can_scan_system; do
      run_ok setsebool -P "$_bool" on
    done
    unset _bool
    if command -v semanage >/dev/null 2>&1; then
      for _port in 2087 2083 8080 8081; do
        semanage port -a -t http_port_t -p tcp "$_port" 2>/dev/null || \
          run_ok semanage port -m -t http_port_t -p tcp "$_port"
      done
      unset _port
      run_ok semanage fcontext -a -t httpd_sys_rw_content_t "$WEB_ROOT(/.*)?"
      run_ok semanage fcontext -a -t httpd_sys_rw_content_t "$LIRA_APP_ROOT(/.*)?"
      run_ok restorecon -R "$WEB_ROOT" "$LIRA_APP_ROOT"
    else
      warn "semanage not found (policycoreutils-python-utils) — SELinux port/file contexts NOT set; nginx may fail to bind 2087/2083 under enforcing mode."
    fi
    say "SELinux left as-is (not disabled/permissive). If a service is denied,"
    say "check: ausearch -m avc -ts recent ; see docs/OS-SUPPORT.md."
  fi
else
  if [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] AppArmor: report aa-status if present; distro profiles stay enforcing, nothing weakened."
  elif command -v aa-status >/dev/null 2>&1; then
    say "AppArmor: $(aa-status --enabled 2>/dev/null && echo enabled || echo 'present (check aa-status)')"
    say "Distro profiles left enforcing. If nginx/PHP is denied, check"
    say "journalctl -k | grep -i apparmor and docs/OS-SUPPORT.md."
  else
    say "AppArmor tools not found — nothing changed. (Debian/Ubuntu usually ship it; check: aa-status)"
  fi
fi

# --- Firewall ------------------------------------------------------------------------------
step "Configuring firewall ($FIREWALL_TOOL)"
SSH_PORT=""
if [ -r /etc/ssh/sshd_config ]; then
  SSH_PORT="$(sed -n 's/^[[:space:]]*Port[[:space:]]\+\([0-9]\+\).*/\1/p' /etc/ssh/sshd_config | tail -n 1 || true)"
fi
# Same port set on every OS; only the tool differs.
FW_PORTS_TCP="22 80 443 2087 2083 8080"
[ "$WITH_EMAIL" = "1" ] && FW_PORTS_TCP="$FW_PORTS_TCP 25 587 993 995 110 143"
[ "$WITH_DNS" = "1" ] && FW_PORTS_TCP="$FW_PORTS_TCP 53"
[ "$WITH_FTP" = "1" ] && FW_PORTS_TCP="$FW_PORTS_TCP 21"
[ "$RECORDED_MTLS" = "1" ] && FW_PORTS_TCP="$FW_PORTS_TCP 8443"
if [ -n "$SSH_PORT" ] && [ "$SSH_PORT" != "22" ]; then
  warn "SSH appears to listen on port $SSH_PORT, not 22. Allowing $SSH_PORT/tcp too so you are not locked out."
else
  say "SSH port: 22 (default). If your provider moved SSH to another port, allow it before enabling the firewall."
fi
if [ "$OS_FAMILY" = "el" ]; then
  run systemctl enable --now firewalld
  [ -n "$SSH_PORT" ] && [ "$SSH_PORT" != "22" ] && run firewall-cmd --permanent --add-port="$SSH_PORT/tcp"
  for _port in $FW_PORTS_TCP; do
    run firewall-cmd --permanent --add-port="$_port/tcp"
  done
  unset _port
  [ "$WITH_DNS" = "1" ] && run firewall-cmd --permanent --add-port=53/udp
  [ "$WITH_FTP" = "1" ] && run firewall-cmd --permanent --add-port=40000-40100/tcp
  run firewall-cmd --reload
  if [ "$DRY_RUN" != "1" ]; then
    firewall-cmd --list-ports || true
  fi
  say "firewalld: permanent ports added + reloaded (default zone). Note the"
  say "default zone may also allow ssh/dhcpv6-client services from the distro."
else
  [ -n "$SSH_PORT" ] && [ "$SSH_PORT" != "22" ] && run ufw allow "$SSH_PORT/tcp"
  for _port in $FW_PORTS_TCP; do
    run ufw allow "$_port/tcp"
  done
  unset _port
  [ "$WITH_DNS" = "1" ] && run ufw allow 53/udp
  [ "$WITH_FTP" = "1" ] && run ufw allow 40000:40100/tcp
  run ufw default deny incoming
  run ufw default allow outgoing
  run ufw --force enable
  if [ "$DRY_RUN" != "1" ]; then
    ufw status || true
  fi
fi
# fail2ban (default ON since rc23): enable with its default sshd
# jail; never overwrite a custom jail config. Verify with:
# fail2ban-client status sshd
if [ "$WITH_FAIL2BAN" = "1" ]; then
  if [ "$OS_FAMILY" = "el" ] && [ "$DRY_RUN" != "1" ] && [ ! -f /etc/fail2ban/jail.d/lirapanel-sshd.local ]; then
    mkdir -p /etc/fail2ban/jail.d
    cat > /etc/fail2ban/jail.d/lirapanel-sshd.local <<'F2BEOF'
# Managed by LiraPanel — EL fail2ban must ban via firewalld and read
# the systemd journal (no /var/log/secure auth lines by default).
[sshd]
enabled = true
backend = systemd
banaction = firewallcmd-rich-rules
F2BEOF
    say "+ wrote /etc/fail2ban/jail.d/lirapanel-sshd.local (firewalld banaction)"
  elif [ "$OS_FAMILY" = "el" ] && [ "$DRY_RUN" = "1" ]; then
    say "[dry-run] Would write /etc/fail2ban/jail.d/lirapanel-sshd.local (backend=systemd, banaction=firewallcmd-rich-rules) if absent."
  fi
  run_ok systemctl enable --now fail2ban
  say "fail2ban enabled (sshd jail). Check: fail2ban-client status sshd"
else
  say "fail2ban not installed/enabled (--without-fail2ban)."
fi
say "Note: also open the same ports in your cloud provider's firewall/security group if it has one"
say "(80, 443, 2087, 2083 and 8080-redirect always; 25/587/993/995/110/143 for email; 53 tcp+udp for DNS; 21 + 40000:40100 for FTP; 8443 for mTLS agents)."
say "Do NOT open 8081 (internal webmail bridge), 8090 (panel API) or"
say "8091 (agent) in the provider firewall — they are 127.0.0.1-only."
if [ "$RECORDED_MTLS" = "1" ]; then
  say "mTLS: restrict 8443/tcp to your remote-agent IPs in the provider firewall."
fi
say "Many VPS providers block outbound port 25 by default — ask them to unblock it for real mail sending."
say "NOT opened on purpose: 8081 internal webmail bridge, 8090 panel"
say "API, 8091 agent, Node/Python app ports, Redis 6379 and"
say "PostgreSQL 5432. Those listen on 127.0.0.1 only; nginx proxies"
say "the panel (2087/2083) and app domains publicly."

# Panel SSL, only now that nginx serves the hostname HTTP vhost +
# ACME challenge AND the firewall step has opened 80/443 (attempting
# it before the firewall step failed on servers where ufw/firewalld
# was already active). Completion is gated on verified SSL below.
attempt_panel_ssl

# --- Health checks ----------------------------------------------------------------------------
step "Health checks"
HEALTH_OK=1
if [ "$DRY_RUN" = "1" ]; then
  say "[dry-run] Would retry: curl -fsS http://127.0.0.1:8090/health  (up to ~60 seconds)"
  say "[dry-run] Would check:  curl -kfsS https://127.0.0.1:2087/    (admin panel through nginx; -k = self-signed ok)"
  say "[dry-run] Would check:  curl -kfsS https://127.0.0.1:2083/    (user/reseller panel through nginx)"
  say "[dry-run] Would check:  curl -sI http://127.0.0.1:8080/        (301 redirect to https://<host>:2087/)"
  [ "$WITH_MARIADB" = "1" ] && say "[dry-run] Would check:  systemctl is-active mariadb"
  [ "$WITH_MARIADB" != "1" ] && say "[dry-run] MariaDB check skipped (--without-mariadb)."
  [ "$WITH_PHP" = "1" ] && say "[dry-run] Would check:  systemctl is-active $PHP_FPM_SERVICE"
  [ "$WITH_PHP" != "1" ] && say "[dry-run] Base PHP-FPM check skipped (--without-php)."
  [ "$WITH_SSL" = "1" ] && say "[dry-run] Would check:  certbot --version (Let's Encrypt)"
  [ "$WITH_SSL" != "1" ] && say "[dry-run] Certbot check skipped (--without-ssl); panel keeps self-signed cert."
  [ "$WITH_FILEMANAGER" != "1" ] && say "[dry-run] File Manager disabled (LIRA_FEATURE_FILEMANAGER=0): API refuses its endpoints."
  [ "$WITH_BACKUPS" != "1" ] && say "[dry-run] Backups disabled (LIRA_FEATURE_BACKUPS=0): API refuses backup endpoints, schedules do not run."
  [ "$WITH_EMAIL" = "1" ] && say "[dry-run] Would check:  systemctl is-active postfix dovecot opendkim"
  [ "$WITH_DNS" = "1" ] && say "[dry-run] Would check:  systemctl is-active $BIND_UNIT"
  [ "$WITH_FTP" = "1" ] && say "[dry-run] Would check:  systemctl is-active vsftpd"
  [ "$WITH_REDIS" = "1" ] && say "[dry-run] Would check:  systemctl is-active $REDIS_UNIT (127.0.0.1:6379 only)"
  [ "$WITH_NODE" = "1" ] && say "[dry-run] Would check:  node --version"
  [ "$WITH_RCLONE" = "1" ] && say "[dry-run] Would check:  rclone --version"
  for _phpv in $PHP_EXTRA_VERSIONS; do
    say "[dry-run] Would check:  systemctl is-active $(php_service_name "$_phpv"); ls $LIRA_PHP_ETC_ROOT/$_phpv"
  done
  unset _phpv
  [ "$WITH_APACHE" = "1" ] && say "[dry-run] Would check:  systemctl is-enabled $APACHE_UNIT (expect disabled); nginx still on :80"
  [ "$WITH_OPENLITESPEED" = "1" ] && say "[dry-run] Would check:  command -v openlitespeed (expect absent until manual install — honest)"
  [ "$RECORDED_POSTGRES" = "1" ] && say "[dry-run] Would check:  systemctl is-active postgresql; API store migration on first start (panel System > Store)"
  [ "$RECORDED_MTLS" = "1" ] && say "[dry-run] Would check:  mTLS listener $LIRA_MTLS_ADDR is listening (ss -ltn); no-cert handshake must be refused"
  true
else
  HEALTH_OK=0
  for i in $(seq 1 30); do
    if curl -fsS --max-time 3 http://127.0.0.1:8090/health >/dev/null 2>&1; then
      say "API health OK: http://127.0.0.1:8090/health (attempt $i)"
      HEALTH_OK=1
      break
    fi
    sleep 2
  done
  if [ "$HEALTH_OK" != "1" ]; then
    warn "API did not answer http://127.0.0.1:8090/health after ~60 seconds."
    warn "Check:  journalctl -u lirapanel-api -n 100 --no-pager"
  fi
  # -k: the panel cert may be self-signed (or an LE cert for the
  # panel domain, which does not match 127.0.0.1) — this checks that
  # nginx + API answer, not certificate validity.
  for _panel_port in 2087 2083; do
    if curl -kfsS --max-time 5 -o /dev/null "https://127.0.0.1:$_panel_port/"; then
      say "Panel OK through nginx: https://127.0.0.1:$_panel_port/"
    else
      warn "Panel did not answer on https://127.0.0.1:$_panel_port/ — check: nginx -t && journalctl -u nginx -n 50 --no-pager"
      HEALTH_OK=0
    fi
  done
  unset _panel_port
  _redir="$(curl -s --max-time 5 -o /dev/null -w '%{http_code} %{redirect_url}' http://127.0.0.1:8080/ 2>/dev/null || true)"
  case "$_redir" in
    "301 https://127.0.0.1:2087/"*)
      say "Old panel port OK: http://127.0.0.1:8080/ redirects to https://127.0.0.1:2087/" ;;
    *)
      warn "http://127.0.0.1:8080/ did not 301-redirect to :2087 (got: ${_redir:-no answer}) — check the panel nginx vhost." ;;
  esac
  unset _redir
  # Optional services: report honestly, but a mail/DNS/FTP/Redis failure
  # does not fail the whole install (the panel must stay up to debug it).
  for _svc in postfix dovecot opendkim "$BIND_UNIT" vsftpd "$REDIS_UNIT"; do
    case "$_svc" in
      postfix|dovecot|opendkim) [ "$WITH_EMAIL" = "1" ] || continue ;;
      "$BIND_UNIT") [ "$WITH_DNS" = "1" ] || continue ;;
      vsftpd) [ "$WITH_FTP" = "1" ] || continue ;;
      "$REDIS_UNIT") [ "$WITH_REDIS" = "1" ] || continue ;;
    esac
    if systemctl is-active --quiet "$_svc"; then
      say "Service OK: $_svc is active"
    else
      warn "Service NOT active: $_svc — check: journalctl -u $_svc -n 50 --no-pager"
    fi
  done
  unset _svc
  if [ "$WITH_MARIADB" = "1" ]; then
    if systemctl is-active --quiet mariadb; then
      say "Service OK: mariadb is active"
    else
      warn "Service NOT active: mariadb — check: journalctl -u mariadb -n 50 --no-pager"
    fi
  fi
  if [ "$WITH_PHP" = "1" ]; then
    if systemctl is-active --quiet "$PHP_FPM_SERVICE"; then
      say "Service OK: $PHP_FPM_SERVICE is active"
    else
      warn "Service NOT active: $PHP_FPM_SERVICE — check: journalctl -u $PHP_FPM_SERVICE -n 50 --no-pager"
    fi
  fi
  if [ "$RECORDED_POSTGRES" = "1" ] && [ "$PG_CUSTOM_URL" != "1" ]; then
    if systemctl is-active --quiet postgresql; then
      say "Service OK: postgresql is active (state store; migration runs in the API)"
    else
      warn "Service NOT active: postgresql — check: journalctl -u postgresql -n 50 --no-pager"
    fi
  fi
  if [ "$RECORDED_MTLS" = "1" ]; then
    _mtls_port="${LIRA_MTLS_ADDR##*:}"
    if command -v ss >/dev/null 2>&1 && ss -ltn 2>/dev/null | grep -q ":${_mtls_port} "; then
      say "mTLS listener OK: port $_mtls_port is listening (client certificate required)"
    else
      warn "mTLS listener port $_mtls_port not seen listening — check: journalctl -u lirapanel-api -n 50 --no-pager"
    fi
    unset _mtls_port
  fi
fi

# --- Public IP -----------------------------------------------------------------------------------
step "Detecting server IP address"
SERVER_IP=""
if command -v hostname >/dev/null 2>&1; then
  SERVER_IP="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
fi
if [ -z "$SERVER_IP" ] && command -v curl >/dev/null 2>&1 && [ "$DRY_RUN" != "1" ]; then
  SERVER_IP="$(curl -fsS --max-time 5 https://ifconfig.me 2>/dev/null || true)"
fi
if [ -z "$SERVER_IP" ]; then
  SERVER_IP="<your-server-IP>"
  warn "could not detect the server IP automatically — use the IP from your VPS provider panel."
fi
say "Server IP: $SERVER_IP"

# --- Final box -------------------------------------------------------------------------------------
# Printed to the terminal only (not the log) so the one-time password is
# never written to /var/log/lirapanel-install.log.
# v1.2.0 success box: Admin/User/WebMail URLs on the chosen panel
# hostname (or IP/hostname fallback), Username: admin, and the random
# generated password shown once (terminal only, never the log). In
# --dry-run it renders with a clearly-marked mock password.
print_success_box() {
  local host="${PANEL_DISPLAY_HOST:-$SERVER_IP}" pw="" webmail_note=""
  local title="" ssl_lines=""
  case "$host" in ""|"<your-server-IP>") host="$SERVER_IP" ;; esac
  if [ "$DRY_RUN" = "1" ]; then
    pw="<mock-password: a real install shows the generated password here, once>"
  elif [ "$SHOW_PASSWORD" = "1" ]; then
    pw="$ADMIN_PASSWORD"
  else
    pw="(unchanged — existing install, use your current password)"
  fi
  [ "$WITH_WEBMAIL" = "1" ] || webmail_note="  (enable with --with-webmail)"
  # Success gate: with a known PUBLIC hostname (chosen panel
  # hostname, or the system-hostname candidate), "installed
  # successfully" is printed ONLY after Let's Encrypt was issued
  # AND verified (https://HOST:2087, no -k). SSL failure = FAILED
  # NOT complete (non-zero exit below); an explicit SSL skip =
  # NOT complete wording too, never plain self-signed success.
  # Plain success with a self-signed cert remains only when no
  # public hostname is known at all (IP fallback), or the chosen
  # hostname is reserved/local (Let's Encrypt cannot issue for it).
  local known_host="" dns_target="${PANEL_SERVER_IPS%% *}"
  known_host="$(known_public_panel_hostname)"
  [ -n "$dns_target" ] || dns_target="$SERVER_IP"
  if [ -n "$known_host" ] && { [ "$PANEL_SSL_ISSUED" != "1" ] || [ "$PANEL_SSL_VERIFIED" != "1" ]; }; then
    if panel_ssl_explicitly_waived; then
      title="⚠ LiraPanel v$VERSION installed, but panel SSL was skipped — NOT complete"
      ssl_lines="║  SSL skipped for $known_host — browser will warn. Fix: Settings -> Panel Domain -> Issue SSL."
    else
      title="⚠ LiraPanel v$VERSION installed, but panel SSL FAILED — NOT complete"
      ssl_lines="║  SSL FAILED: ${PANEL_SSL_REASON:-certificate was not issued}"
    fi
  elif [ "$PANEL_SSL_ISSUED" = "1" ] && [ "$PANEL_SSL_VERIFIED" = "1" ]; then
    title="✓ LiraPanel v$VERSION installed successfully"
    ssl_lines="║  SSL: Let's Encrypt active and verified — no browser warning."
  else
    title="✓ LiraPanel v$VERSION installed successfully"
    ssl_lines="║  SSL: self-signed — browser will warn (Advanced -> Proceed)."
  fi
  cat <<EOF

╔══════════════════════════════════════════════════════════════════
║  $title
║
║  Admin URL:    https://$host:2087
║  User URL:     https://$host:2083
║  Username:     admin
║  Password:     $pw
║  WebMail URL:  https://$host:2083/webmail/$webmail_note
║
║  Admin email (also works for sign-in): $ADMIN_EMAIL
║
$ssl_lines
╚══════════════════════════════════════════════════════════════════
More info or Troubleshooting visit https://lirapanel.com
EOF
  if [ "$DRY_RUN" != "1" ] && [ "$SHOW_PASSWORD" = "1" ]; then
    cat <<EOF

 ^^^ SAVE THIS PASSWORD NOW. It is shown only once and is
     NOT written to the install log. Change it after login:
     Settings -> Change password.
EOF
  fi
}

print_final_box() {
  print_success_box
  # Full install details go to the log file only, not the terminal.
  {
    echo "LiraPanel v$VERSION install details"
    echo "OS: $OS_LABEL — Supported (firewall: $FIREWALL_TOOL)"
    echo "Panel hostname: ${INSTALL_PANEL_HOSTNAME:-none}"
    echo "Panel SSL: $PANEL_SSL_RESULT"
    echo "Install log: $LOG_FILE"
    echo "Docs: docs/INSTALL-VPS.md — More info or Troubleshooting visit https://lirapanel.com"
  } >> "$LOG_FILE" 2>/dev/null || true
}

if [ "$DRY_RUN" = "1" ]; then
  say ""
  say "[dry-run] Final box preview (mock password — a real first install"
  say "[dry-run] shows the generated password once, terminal only):"
  print_success_box
  say ""
  say "[dry-run] Would then print install details, the panel TLS/SSL note"
  say "[dry-run] ($PANEL_TLS_SOURCE), features and next steps. Nothing was changed."
  [ "$RECORDED_POSTGRES" = "1" ] && say "[dry-run] PostgreSQL password would be generated and stored only in $ENV_FILE (0600) — not printed here."
  [ "$RECORDED_MTLS" = "1" ] && say "[dry-run] mTLS enrollment instructions would be printed (docs/MTLS-REMOTE-AGENTS.md)."
  true
  exit 0
fi

# Let the tee logger flush before writing straight to the terminal.
sleep 1
if have_tty; then
  print_final_box > /dev/tty
else
  warn "no terminal detected — printing the final box to stdout (it may land in the log; remove the password from $LOG_FILE afterwards)."
  print_final_box
fi

if [ "$HEALTH_OK" != "1" ]; then
  echo "Install finished, but a health check failed. See warnings above and: journalctl -u lirapanel-api -n 100 --no-pager" >&2
  exit 1
fi
if panel_ssl_required && { [ "$PANEL_SSL_ISSUED" != "1" ] || [ "$PANEL_SSL_VERIFIED" != "1" ]; }; then
  echo "Install is NOT complete: panel SSL was not issued/verified for $INSTALL_PANEL_HOSTNAME." >&2
  echo "Exact reason: ${PANEL_SSL_REASON:-unknown (see /var/log/lirapanel-certbot.log)}" >&2
  echo "The panel is reachable at http://$INSTALL_PANEL_HOSTNAME/ (temporary, not encrypted) and https://$SERVER_IP:2087 (self-signed; Advanced -> Proceed) so you can fix it." >&2
  panel_ssl_retry_instructions "$INSTALL_PANEL_HOSTNAME" >&2
  exit 1
fi
exit 0
