# Install Command Builder

In the panel: **Platform → Install Command** (also **Settings →
Install Command**, super admin). Tick the features this server should
install, untick the ones it should not, then **Copy command** and
paste it on a fresh VPS (or an existing LiraPanel server to
upgrade). Every generated command starts with
`curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s --`
— no upload or extracted folder needed. Preview with the same
command plus `--dry-run`, or check the detected OS with `--os-info`. The builder
emits explicit `--with-<feature>` / `--without-<feature>` flags for
every feature, so the command means exactly what the checkboxes show,
on a fresh install and on upgrade. Tick *Preview first* to append
`--dry-run` (prints every step, changes nothing).

Panel hostname (v1.2.0) is not a checkbox: append
`--hostname=panel.yourdomain.com` to the copied command, or just run
it in a terminal and answer the installer's panel-hostname prompt
(Enter skips; non-interactive runs fall back to the server
IP/hostname). See `docs/INSTALL-VPS.md`.

API equivalent: `GET /api/v1/platform/install-command` (defaults) or
`POST /api/v1/platform/install-command` with
`{"features":{"docker":true,"clamav":false}}`.

## Features and defaults

| Feature | Flag | Default | Notes |
| --- | --- | --- | --- |
| Nginx web server | `--with-nginx` | ON (required) | Panel UI + websites; installer **refuses** `--without-nginx` |
| MariaDB database | `--with-mariadb` | ON | Website databases; alias `--with-mysql` |
| PHP-FPM (base) | `--with-php` | ON | Default PHP; off also skips phpMyAdmin + WP-CLI |
| SSL (Certbot) | `--with-ssl` | ON | Let's Encrypt; off = self-signed panel cert only |
| phpMyAdmin | `--with-phpmyadmin` | ON | /phpmyadmin (Debian/Ubuntu; not auto on EL/Debian 11) |
| File Manager | `--with-filemanager` | ON | Built in; off = API refuses File Manager endpoints |
| Backups | `--with-backups` | ON | Built in; off = API refuses backups, schedules don't run, files kept |
| Email server | `--with-email` | ON | Postfix + Dovecot + OpenDKIM |
| DNS server (BIND9) | `--with-dns` | ON | 53/tcp+udp; delegate NS/glue at registrar |
| FTP server | `--with-ftp` | ON | vsftpd |
| WebMail | `--with-webmail` | OFF | Browser webmail at /webmail |
| Docker | `--with-docker` | OFF | Docker + Compose one-click apps |
| Node.js | `--with-node` | OFF | Ubuntu nodejs + npm |
| Python | `--with-python` | ON | python3-venv + pip |
| Redis | `--with-redis` | OFF | 127.0.0.1 only, 6379 not opened |
| rclone | `--with-rclone` | OFF | S3 backup uploads |
| Ruby | `--with-ruby` | OFF | ruby-full + bundler |
| Go | `--with-golang` | OFF | golang-go |
| Bun | `--with-bun` | OFF | Recorded + manual steps (no Ubuntu package) |
| Fail2ban | `--with-fail2ban` | **ON** | Bans IPs after repeated failed logins |
| ClamAV | `--with-clamav` | **ON** | Antivirus scans; daemon ~1 GB RAM |
| Rspamd | `--with-rspamd` | OFF | Spam filter; milter wiring is manual |
| ModSecurity | `--with-modsecurity` | OFF | WAF, DetectionOnly first |
| PHP 8.4 | `--with-php84` | OFF | ondrej/php PPA on Ubuntu 24.04 |
| PHP 8.3 | `--with-php83` | OFF | Ubuntu packages |
| PHP 8.2 | `--with-php82` | OFF | ondrej/php PPA on Ubuntu 24.04 |
| Apache | `--with-apache` | OFF | Installed stopped, template only |
| OpenLiteSpeed | `--with-openlitespeed` | OFF | Recorded + manual steps |
| PostgreSQL store | `--with-postgres` | OFF | JSONB state store |
| mTLS agents | `--with-mtls` | OFF | Remote-agent listener :8443 |

Every `--with-<feature>` has a matching `--without-<feature>`
(`--no-<feature>` also works; `--without-bind9` aliases
`--without-dns`, `--without-mysql` aliases `--without-mariadb`).
Core flags are real: `--without-mariadb/php/ssl/phpmyadmin` drop
those packages and services, `--without-filemanager/backups` are
recorded as `LIRA_FEATURE_*=0` and enforced by the API, and
`--without-nginx` is refused before anything changes (the panel UI
and websites are served by nginx; the API is loopback-only).
Turning a flag off never uninstalls existing software on upgrade. Fail2ban and ClamAV are ON by default
since rc23 — a plain one-command install includes and enables
both. On a small VPS (≤2 GB RAM) consider `--without-clamav`.

Example — typical full test VPS:

```bash
curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
```

(Fail2ban + ClamAV + email + DNS + FTP + Python are already on by
default in that command.)


## Operating systems (v1.2.7)

The generated command is the same on every supported OS — the
installer detects the OS from /etc/os-release and maps packages,
services, repos and firewall itself: AlmaLinux 8/9, CentOS 8 (EOL) /
Stream 9, Ubuntu 22.04/24.04/26.04, Debian 11/12/13. Ubuntu 24.04 is
the proven path; see docs/OS-SUPPORT.md. Flags such as --with-docker,
--with-node, --with-redis, --with-rclone, --with-webmail,
--with-php84, --without-fail2ban and --without-clamav work on all of
them (Fail2ban + ClamAV stay default-on).
