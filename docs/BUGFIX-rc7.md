# LiraPanel v1.0.0-rc7 — bug fixes

## 1. Acceptance test DNS 409 (live rc6: PASS=30 FAIL=1)
Website creation auto-creates a default DNS zone + mail domain (rc6),
but the acceptance script then tried to create the zone again and
failed with HTTP 409, and cleanup left the auto zone/mail domain
behind so every re-run failed the same way.

Fix (`scripts/acceptance-test.sh`): snapshot zone/mail-domain
existence **before** creating the website; afterwards adopt the
auto-created zone (`PASS default DNS zone auto-created`), only create
a zone when absent, treat a 409 as "adopt the existing zone", and
delete the auto zone + auto mail domain in cleanup. A zone/mail
domain that existed before the run is never deleted. Verified against
a stateful mock API: two consecutive `--create-test-records` runs,
PASS with FAIL=0, no duplicate-zone POST, empty state afterwards.

## 2. phpMyAdmin / Webmail 502 (php-fpm socket mismatch)
The panel vhost hardcoded `php8.3-fpm.sock`; the project owner's VPS has only
PHP 8.4 installed, so `/phpmyadmin/` and `/webmail/` returned 502
(parent repaired the live vhost by hand).

Fix (`apps/installer/install.sh` + `infrastructure/nginx/lirapanel-panel.conf`):
- Installed-FPM detection now requires real proof (socket, dpkg
  status, or systemd unit) — a leftover `/etc/php/X.Y` directory no
  longer counts. Preference order 8.4 → 8.3 → 8.2.
- The shipped panel vhost uses a `__LIRA_PHP_FPM_SOCK__` placeholder;
  the installer replaces it (and any stale `phpX.Y-fpm.sock`) with the
  detected socket after copying the vhost, before `nginx -t`. This
  repairs existing installs on upgrade and logs old → new socket.
- The installer's built-in fallback vhost now also contains the
  `/webmail/` and `/phpmyadmin/` locations with the same placeholder.

## 3. File Manager delete was permanent
Delete removed files immediately. rc7 delete moves items to a
per-website Trash (`.lira-trash/`, hidden from listings) with
restore, permanent delete and empty-trash. See MENU-AUDIT-rc7.md.

## 4. Frontend/backend route audit
Every frontend API path was checked against registered backend routes
(334 routes). No dead paths; backup schedule/destination aliases are
registered in a loop and verified present.
