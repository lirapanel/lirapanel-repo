# Changelog

## v1.2.8 — 2026-12-18 — Certbot deploy-hook SSL fix
- Fixed panel SSL failing on fresh installs with certbot's
  "Unable to find deploy-hook command
  /etc/letsencrypt/renewal-hooks/deploy/lirapanel-reload-nginx in
  the PATH": the hook file was only created after certbot
  succeeded, but certbot validates it before issuing. The
  installer and the panel API now create the hook executable
  before every certbot call (webroot, standalone, website SSL,
  panel domain SSL, Docker app HTTPS), omit --deploy-hook if the
  hook cannot be created, and retry once without the hook
  (--disable-hook-validation) on a hook validation error.
- Version bumped to 1.2.8 everywhere; package
  `lirapanel-v1.2.8-node.zip`.

## v1.2.7 — Cross-OS SSL/nginx compatibility fix
- AlmaLinux 9 ships nginx 1.20, which rejects the standalone
  http2 directive (unknown directive, added in nginx 1.25.1) and
  failed the panel hostname HTTPS vhost. The installer and the
  API now write the compatible listen form
  (`listen 443 ssl http2;`) in the panel hostname vhost, so
  HTTP/2 works on old and new nginx alike.
- Installer: new `nginx_test_autofix()` — when `nginx -t` fails
  while activating panel HTTPS, it strips any standalone http2
  directive left in LiraPanel vhosts, converts `ssl` listen lines
  to the compatible form (de-duplicated), fixes Let's Encrypt
  certificate permissions and SELinux context
  (`restorecon`, `httpd_can_network_connect`), then retries
  `nginx -t` and reports the real error if it still fails.
- Installer final output simplified: only the box (Admin/User
  URLs, Username, Password, WebMail URL, Admin email), one SSL
  line, and "More info or Troubleshooting visit
  https://lirapanel.com". Full install details go to the log
  file only.
- Version bumped to 1.2.7 everywhere; package
  `lirapanel-v1.2.7-node.zip`.

## v1.2.6 — AlmaLinux nginx http2 compatibility fix
- Compatible `listen 443 ssl http2;` form in panel hostname vhosts
  for older and newer nginx alike; `nginx_test_autofix()` repairs
  certificate permissions and SELinux context, then retries reload.
- Installer final output simplified to the access box plus
  "More info or Troubleshooting visit https://lirapanel.com".

## v1.2.5 — SSL/HSTS lockout fix + A-to-Z bug hunt
- Panel SSL/HSTS lockout fixed (the v1.2.4 fresh-install failure:
  self-signed certificate + HSTS left Chrome with no "Proceed"
  button on the panel hostname): HSTS is now sent only for the
  exact panel hostname over HTTPS after a verified Let's Encrypt
  certificate is installed — never from the self-signed
  hostname:2087/:2083 or IP fallback, never with
  includeSubDomains. An unverified panel hostname gets
  `max-age=0` to clear any stale policy. Installer and API nginx
  vhosts carry no HSTS header at all; the API emits it
  conditionally.
- Panel SSL issuing is more robust: certbot webroot failure falls
  back to `--standalone` (nginx stopped and always restarted),
  except for errors standalone cannot fix (e.g. rate limits);
  missing certificate files never enable panel HTTPS; re-issuing
  SSL for a hostname with verified HTTPS never downgrades the
  vhost/status on failure. The installer warns clearly when a
  public system hostname has no Let's Encrypt certificate and
  reports the install NOT complete in that case, with the IP /
  plain-HTTP ways back in.
- A-to-Z backend bug hunt: database import validator bypasses
  closed (comment-obfuscated and cross-database statements are
  rejected, legitimate imports still pass); website PATCH
  mass-assignment blocked (owner/status/SSL/PHP/IP/domain cannot
  be smuggled by customers); alias and `www.` name conflicts now
  return 409 instead of duplicating a site; email domain hijack
  blocked (mailboxes/aliases/mail domains for another tenant's
  website domain are refused, own and unclaimed domains still
  work); Docker Compose pasted passwords containing `$` are
  escaped so they are not mangled by interpolation; seed/demo
  agent version matches the panel version; global search covers
  FTP accounts and cron jobs with tenant isolation; file-manager
  `..` substring and editor size-cap bugs fixed. Frontend
  fixes from the same click-through are included.
- Version bumped to 1.2.5 everywhere; package
  `lirapanel-v1.2.5-node.zip`.

## v1.2.4 — Full recheck, CI + update/acceptance fixes
- Full code recheck after v1.2.1 field reports (website-create 502,
  version/CPU inconsistency, Ctrl+K missing Versions, SSL warning
  with connected hostname, sidebar/header, navigation): v1.2.2/v1.2.3
  fixes re-verified in code and tests.
- CI isolation: Go tests no longer touch /var/lib/lirapanel or
  auto-detect the runner's real public IP (fixes IP 409, website-IP
  403-vs-400 and mTLS mkdir permission failures on GitHub runners).
- scripts/update.sh: SHA256 failure/missing SHA256SUMS now ABORTS
  the update (was silently continuing); backup failure aborts;
  backup covers nginx/PHP/Let's Encrypt; health check retries.
- Acceptance test: strict TLS check (no -k) for panel hostnames,
  real HTTP request to the created website (502-class check),
  nginx -t, and missing option values no longer hang the script.
- Installer: reserved hostnames (.internal/.lan/.home/.corp/
  etc.) skip Let's Encrypt cleanly.
- Docker dev stack: web image serves the built UI + proxies API;
  compose binds localhost only, Postgres password from env.
- Version bumped to 1.2.4 everywhere; package
  `lirapanel-v1.2.4-node.zip`.

## v1.2.3 — A-to-Z fixes, node package
- A-to-Z backend fixes found by driving the real API with stubbed
  system binaries: website creation now honours the selected PHP
  version (pool + service) and validates it (unknown/malformed
  versions are rejected before anything is created); a failed
  site apply (e.g. PHP switch with a broken nginx config) no
  longer deletes the existing site's vhost/pool on rollback; DNS
  zone/record creation rolls back cleanly when zone validation
  fails, so a retry does not conflict or duplicate; Docker image
  validation no longer lowercases before checking (uppercase tags
  are rejected up front) and registry host:port images are
  accepted; agent metrics report real sampled CPU/disk percents
  (not load-average / truncated-GB approximations) and the
  heartbeat carries the same figures.
- Frontend consistency from the A-to-Z click-through: one version
  (v1.2.3) everywhere, unified CPU figures, deep-link navigation
  and Ctrl+K landing on the correct tab/section.
- Installer: hostname DNS verification + real Let's Encrypt gate
  before "install complete", fresh-install nginx/PHP-FPM repairs,
  and the release package is `lirapanel-v1.2.3-node.zip`
  (node, not vps). The bootstrap installer keeps the old `-vps`
  asset name only when an older version (up to v1.2.1) is pinned.
- Version bumped to 1.2.3 everywhere (API, agent, CLI, web,
  installer, docs, website, GitHub README).

## v1.2.2 — Frontend consistency: version, CPU, navigation
- One version everywhere: sidebar, footer, login and Versions &
  Updates all show v1.2.2 from a single source (API `panel_version`
  on `/api/v1/branding` + `/api/v1/system/versions`, validated in the
  UI with the build-time `brand.version` fallback). Fixed the
  Versions page reading `panel`/`go` instead of the API's
  `panel_version`/`go_version` (it showed "not reported"), and the
  update check reading `current`/`latest` instead of
  `current_version`/`latest_version`. Removed stale v1.0.0/RC27 and
  Platform v0.8/v0.9 labels.
- CPU stats unified: `cpu_percent` is now one shared sample (average
  over a >=2s window, cached) returned identically to every caller,
  instead of each endpoint consuming the /proc/stat delta since the
  previous caller. Dashboard header, stats rail (now sharing the
  same metrics object, refreshed together every 30s), Server Health
  and the health score agree; widgets are labelled "CPU avg".
- Navigation: deep-link hash routing (`#websites:add`,
  `#platform-v9/versions`, `#api/tokens`, `#cache-backups/schedules`)
  with back/forward support, scroll-to-top on page change, and
  feature tiles / Ctrl+K entries landing on the correct tab/section
  (highlighted). Ctrl+K index rebuilt from feature tiles + sidebar
  submenus + tabbed pages (incl. Versions & Updates), role-filtered,
  multi-word ranked search. Customer tiles now target explicit
  subpages instead of the parent default.
- Desktop sidebar expanded/visible by default (stale collapsed
  preference reset); header is a single non-wrapping row at all
  widths. Version bumped to 1.2.2 everywhere.
- Website creation no longer 502s on a fresh manual install:
  provisioning uses `systemctl reload-or-restart` for nginx and
  PHP-FPM (plain `reload` fails when the service is not active yet),
  a configured PHP pool dir that does not exist (PHP not installed /
  placeholder env) falls back to the shared PHP socket instead of
  failing, file writes force their requested mode despite the
  unit's UMask=0077, and a genuine provisioning failure now returns
  a clear 500 naming the cause with pool/vhost/enabled-link fully
  rolled back (retry the same domain after fixing the cause).
- Installer fresh-install repairs: the panel vhost step now uses
  `systemctl reload-or-restart nginx` (plain `reload` failed fatally
  when nginx was installed+enabled but not yet active), and a missing
  PHP-FPM pool directory / default `www` pool is recreated (only when
  no existing pool listens on the shared socket; existing pools are
  never overwritten) before PHP-FPM is started.
- Panel SSL gate: with `--hostname`, the installer verifies the DNS
  A record points at this server BEFORE installing (terminal:
  fix/retry/skip/quit; non-interactive: stops, exit 4, exact fix;
  `--skip-dns-check` to continue anyway). Let's Encrypt is issued
  after nginx + firewall are up, with an ACME webroot self-test,
  certbot log at `/var/log/lirapanel-certbot.log`, root-cause
  classification (DNS / port 80 firewall / nginx vhost-webroot /
  CAA / rate limit) and one retry only for transient connection
  failures. Success is only reported after `https://<hostname>:2087`
  verifies with the real certificate (no browser warning); on SSL
  failure the final box says NOT complete with the exact reason,
  temporary `http://<hostname>/` access, self-signed warning
  explanation (Advanced -> Proceed) and retry steps, and the
  installer exits non-zero.
- Release package renamed: `lirapanel-v1.2.2-node.zip` (was
  `lirapanel-v<version>-vps.zip` up to v1.2.1; the release bootstrap
  keeps the old asset name when an older version is pinned).

## v1.2.1 — Release-directory one-command install
- All install commands now use the release directory:
  `curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s --` followed by the same explicit
  `--with-<feature>` / `--without-<feature>` flags. The panel Install
  Command builder (frontend + `GET|POST /api/v1/platform/install-command`
  API) emits this form, and its copy now says run it on a fresh VPS —
  no upload or extracted folder needed. Preview with `--dry-run`,
  check the detected OS with `--os-info`.
- README quick install, `docs/INSTALL-VPS.md` and
  `docs/INSTALL-COMMAND-BUILDER.md` document the one-command install;
  user-facing "install it with…" hints in the panel/API use the same
  release URL. No installer behaviour, flag or default changes.
  Version bumped to 1.2.1 everywhere.

## v1.2.0 — Panel hostname installer flow + success box
- Installer `--hostname=panel.example.com` (or `--hostname HOST`,
  alias `--panel-hostname`): stores the panel hostname
  (`LIRA_PANEL_HOSTNAME` env, applied by the API to its
  `panel_hostname` setting on start; a later in-panel change is never
  reverted by the stale env value), writes the panel-hostname nginx
  vhost and attempts free Let's Encrypt SSL (certbot webroot;
  failure — e.g. DNS not pointing here yet — is a warning, never
  fatal, and the self-signed https://IP:2087 admin address keeps
  working). On success 2087/2083 are pointed at the LE cert.
- No `--hostname`: an interactive terminal install prompts for the
  panel hostname on /dev/tty (Enter skips; 3 tries); non-interactive
  installs (`--non-interactive`, no tty, automation) fall back to the
  server IP/hostname. An existing panel hostname is kept on upgrade
  without asking. Reserved/local names and IPs skip the SSL attempt.
- Final success box: Admin URL https://<hostname>:2087, User URL
  https://<hostname>:2083, Username: admin, the random generated
  password shown once (terminal only, never the log; unchanged note
  on upgrade), WebMail URL, then the credit line
  "Thank you for choosing LiraPanel — Free & Open Source Web
  Control | https://lirapanel.com".
- Sign-in with the bare username `admin` now works (maps to the
  super-admin account; the admin email keeps working; no other bare
  username maps). Login form label is "Username or email".
- New `scripts/installer-hostname-test.sh` (flag/prompt/fallback/
  SSL-plan/success-box dry-run tests with a mock password).
  Version bumped to 1.2.0 everywhere.

## v1.1.1 — Core installer feature flags
- New default-ON core installer flags, each with `--with-` /
  `--without-` / `--no-`: `--with-nginx` (required — the installer
  refuses `--without-nginx` before changing anything, because the
  panel UI/websites are served by nginx and the API is loopback-only),
  `--with-mariadb` (alias `--with-mysql`), `--with-php` (base
  PHP-FPM; off also skips phpMyAdmin + WP-CLI), `--with-ssl`
  (Certbot/Let's Encrypt), `--with-phpmyadmin`,
  `--with-filemanager` and `--with-backups` (built in; recorded as
  `LIRA_FEATURE_FILEMANAGER` / `LIRA_FEATURE_BACKUPS` and enforced by
  the API — endpoints refused, scheduled backups don't run, existing
  files kept). `--without-bind9` now aliases `--without-dns`.
  Package/service steps are really gated; the all-defaults package
  list is unchanged from v1.1.0. Turning a flag off never uninstalls
  existing software on upgrade.
- Panel Install Command builder (API catalog + web UI) lists the new
  core features, default on, emitting `--without-<id>` when unticked.
- New `scripts/installer-flags-test.sh` (mocked-OS dry-run matrix for
  the core flags). Version bumped to 1.1.1 everywhere.

## v1.1.0 — Multi-OS support
- Installer + panel now support AlmaLinux 8/9, CentOS 8 (EOL, vault
  repos + warning) / CentOS Stream 9, Ubuntu 22.04/24.04/26.04
  (26.04 future/best-effort) and Debian 11/12/13, detected from
  /etc/os-release with a clear unsupported-OS error. Ubuntu 24.04
  behaviour unchanged (proven path); other OSes are code-supported
  with mocked-OS dry-run tests (`scripts/os-matrix-test.sh`) and
  still need VM validation — see docs/OS-SUPPORT.md.
- Package-manager abstraction (apt vs dnf) with per-OS package,
  service-unit, path, web-user and firewall mapping (ufw vs
  firewalld, bind9 vs named, clamav-daemon vs clamd@scan,
  apache2 vs httpd, php8.3-fpm vs Remi php83-php-fpm, www-data vs
  nginx). OS-guarded repos: ondrej PPA Ubuntu-only, sury
  Debian-only, EPEL+Remi EL-only, Docker CE EL-only, CentOS 8 vault.
- SELinux booleans/port/file contexts on EL (never silently
  disabled); AppArmor left enforcing on Debian/Ubuntu.
- New `install.sh --os-info`; panel records LIRA_OS_* env and adapts
  PHP manager, firewall, BIND/Redis/ClamAV/Apache units and pool
  user per OS. Uninstaller is OS-aware too.
- Release zip entries forced to dirs 755 / files 644.


## v1.0.1
- Tagline final: LiraPanel / WEB CONTROL (logo, sidebar, login, website, GitHub).


All notable changes to LiraPanel (rc1 and earlier: VeloPanel) are documented here (Keep a Changelog +
Semantic Versioning).

## [1.0.0] — Production release
- Version 1.0.0; acceptance script customer-port + catalog wording fixes.
- systemd hardening (UMask 0077, PrivateTmp, ProtectHome/Kernel, LockPersonality, RestrictSUIDSGID, LimitNOFILE).
- Safe update script `scripts/update.sh` (backup, SHA256, dry-run, health, rollback note).
- Production checklist + upgrade doc; installer production wording. Honest risks remain in checklist (API root, PRD partials).

## [1.0.0-rc27] — Email/Database create, change password, export/import, upload limits (VPS test)

Salman rc27 requests, backend + frontend:

- **Rich create flows**: Email Accounts and Databases create are now
  modern cards — header icon/description, context stat cards, domain
  select, quota slider + MB/GB presets, password strength meter with
  Generate / Show / Hide / Copy, inline validation and a summary
  strip, then the stylish access card (copy/download) on success.
  Database create adds name-prefix preview, charset/collation select,
  host (localhost), privileges summary and a phpMyAdmin link.
  Blank mailbox password now really generates one (shown once).
- **Change Password** for email accounts and databases: row action
  in both lists (and Database Users), modal with
  generate/strength/confirm, backend actually changes the
  Dovecot/Postfix mailbox hash / MariaDB user password, access card
  shown once, audit-logged, owner/reseller/admin isolation enforced,
  plaintext never stored. New endpoint
  `POST /api/v1/mailboxes/{id}/password`.
- **Database export/import**: Export `.sql` and `.sql.gz` (streaming
  mysqldump; honest error in demo or when mysqldump is missing).
  Import `.sql`/`.sql.gz` with upload progress bar, extension +
  gzip-magic validation, dangerous-statement rejection, result panel
  with statement/table/insert counts, streaming to a private temp
  file (no whole-dump memory load, traversal-safe), owner isolation
  and audit. Size limit is the panel setting (default 256 MiB).
- **Upload limits**: PHP Manager gains an Upload limits panel —
  per-website `upload_max_filesize` / `post_max_size` /
  `memory_limit` / `max_execution_time` / `max_input_time` for every
  role, per-PHP-version defaults and panel limits (DB import max,
  file-manager max, customer cap) for the admin. Values persist,
  render into the php-fpm pool (`php_admin_value`) and the site
  vhost (`client_max_body_size`), and php-fpm reloads via the
  existing provisioner. Ranges: upload/post 1–2048 MB (post
  auto-raised to >= upload with a note), memory 32–8192 MB
  (warning when memory < post), execution/input 30–3600 s.
  Customers/resellers are held to the admin cap (default 512 MB).
  Panel nginx `client_max_body_size` is installed at 2048m; the
  panel setting enforces the real limit.
- Agent version aligned to 1.0.0-rc27.

Still a release candidate for the test VPS only — not
production-ready. Real-VPS proof still owed: mysqldump/mysql
streaming against live MariaDB, php-fpm pool reload with the new
limits, and a large import through the panel nginx vhost.

## [1.0.0-rc26] — "LiraPanel / Web Panel" logo text (VPS test)

Salman: beside the logo write "LiraPanel" with "Web Panel"
underneath. The "Community edition" text is removed from the
logo, sidebar and login branding — the sidebar/loading logo and
the login BrandMark now show the fox icon with "LiraPanel" and
"WEB PANEL" underneath, and the login/sidebar footers read
"LiraPanel Web Panel". Edition information stays available for
Settings/About and the docs. See
docs/UPGRADE-v1.0.0-rc25-to-v1.0.0-rc26.md.

## [1.0.0-rc25] — Final LiraPanel fox logo (VPS test)

Salman finalised the LiraPanel logo: geometric fox forming the
letter L in teal/copper, with "LiraPanel / WEB PANEL" in the full
lockup. In the installed web panel only the icon mark is used by
default (login, sidebar, topbar) and the favicon is icon-only
(favicon.ico + 16/32/180/192/512 PNG, self-hosted, no CDN). The
full lockup (transparent + white PNG, SVG wrapper, icon and
favicon set) is reserved for the lirapanel.com website and ships
in docs/assets/website-logo/. See
docs/UPGRADE-v1.0.0-rc24-to-v1.0.0-rc25.md.

## [1.0.0-rc24] — Admin port 2087 / user port 2083 HTTPS, IP Management public IPs only (VPS test)

Salman: only 2087 for admin and only 2083 for user/reseller; and
IP Management showed 100.86.167.3 (tailscale0), 172.17.0.1
(docker0) and a Tailscale IPv6 when the server's real public IPs
are 93.184.216.41/.8 on ens3. rc24: panel nginx vhosts on
2087 (admin) + 2083 (customer/reseller), both HTTPS
(Let's Encrypt panel-hostname certificate when present, otherwise
a clearly labelled self-signed certificate generated by the
installer), old :8080 redirects to https://<host>:2087, internal
webmail bridge moved to localhost-only 127.0.0.1:8081. Login and
browser sessions are role-checked per port (wrong port shows the
correct sign-in link; impersonation judged by the impersonator;
API tokens exempt). IP detection now lists only public addresses
on real interfaces — private, CGNAT/Tailscale, Docker/bridge,
loopback, link-local and documentation ranges are excluded,
stale detected records are cleaned up on upgrade (assigned or
website-used records are kept until moved), and manually added
IPs must be public. Also fixed (Salman live): Nextcloud install
failed with "download larger than 200 MiB limit" — the official
package is ~283 MiB (MediaWiki ~102 MiB, all other catalog
packages <45 MiB, audited). CMS downloads now stream with a
2 GiB cap, Range resume across retries/install attempts, retry
with backoff, free-disk check, and real download %/MiB progress
in the install job. See
docs/UPGRADE-v1.0.0-rc23-to-v1.0.0-rc24.md.

## [1.0.0-rc23] — Docker HTTPS + pasted credentials, Fail2ban/ClamAV default, install builder (VPS test)

Salman: Docker app install (Uptime Kuma) with HTTPS selected and his
own username/password pasted showed another system-created access and
an HTTP URL that did not visit over HTTPS; hostname installs showed
only the IP; wp-content showed the WordPress logo in File Manager;
Fail2ban/ClamAV must be included/active; and he wants an install
command builder (tick features, copy the command). rc23: real HTTPS
dedicated proxy port (Let's Encrypt for the panel hostname or clearly
labelled self-signed for an IP, root path preserved), pasted
credentials used exactly (app admin where supported, otherwise
basic-auth gate, never a second system password), hostname-first
access URLs, normal folder icons for all directories, Fail2ban +
ClamAV installed/enabled by default with jails/banned-IP unban and
ClamAV status/scan/update in Security, and Platform/Settings Install
Command builder with --with-/--without- flags for every feature.
See docs/UPGRADE-v1.0.0-rc22-to-v1.0.0-rc23.md and
docs/INSTALL-COMMAND-BUILDER.md.

## [1.0.0-rc22] — Clean login: no demo preview, Open WebMail (VPS test)

Salman: the "View demo (API offline)" section with Demo
admin/customer/reseller buttons on the login page is not needed —
removed completely, no demo preview entry anywhere visible; if the
API is offline, sign-in shows an honest connection error only, and a
leftover demo token from an older version is cleared on load so demo
mode can never activate. Also: "Open WebMail" wording everywhere
user-visible (login, webmail login page, mailbox access cards, email
menus, API messages) — no Roundcube label in the UI; Roundcube stays
only as the internal technical webmail engine. See
docs/UPGRADE-v1.0.0-rc21-to-v1.0.0-rc22.md.

## [1.0.0-rc21] — Stylish panel + webmail login pages (VPS test)

Salman: LiraPanel login page more stylish/modern with a Webmail Login
link, webmail login page stylish like the hosting panel; correction —
no forgot-password link and no 2FA field on the clean login page
(email + password + Webmail link only), 2FA code step appears only
after credentials submit if 2FA was enabled inside the panel. rc21:
split-hero login, language selector, light default/dark on select,
matching `#webmail-login` page, and a real Roundcube sign-in bridge
(token fetch, credential POST, cookie forwarding, rate limit, honest
401/503). See docs/UPGRADE-v1.0.0-rc20-to-v1.0.0-rc21.md.

## [1.0.0-rc20] — IP Management, PHP for every role, Add Website app select + CMS live progress (VPS test)

Salman: IP Management for multi-IP VPS/dedicated servers (detect at
setup, admin adds IPs later, assign dedicated/shared/multiple IPs to
user/reseller, stylish page); PHP version + all extensions selectable
by admin/user/reseller with admin rebuild, fixing Account & Tools >
PHP Setting opening the wrong page; Add Domain/Website selects PHP
version and application (WordPress/other), stylish page, CMS install
shows live progress then a stylish access card with login + database
info. rc20 ships all of it: auto-detected interface IPs, assign/
unassign with dedicated-conflict protection, rDNS/label/mode editing,
website IP selection; 46-extension PHP catalogue with categories,
enable/disable for every role, install/rebuild admin-only; async CMS
install jobs with stage/percent/log and owner-only credentials.
Honest limits: an added IP record does not configure netplan/OS
(provider must route the IP), website vhosts are not pinned per-IP
yet. See docs/UPGRADE-v1.0.0-rc19-to-v1.0.0-rc20.md.

## [1.0.0-rc19] — Docker apps open on a direct public port, no blank app links (VPS test)

Salman live: installed n8n, clicked http://<server>:8080/apps/n8n/ and
nothing/blank came. n8n (like Uptime Kuma, WordPress, Nextcloud,
Vaultwarden, Ghost, Matomo, phpMyAdmin) serves absolute asset paths
(/static/...) that break under a /apps/<stack>/ sub-path proxy. rc19:
all 9 HTTP Docker catalog apps publish a direct public port
(http://<server-ip>:<port>/, UFW opened for the port, per-app public
URL env for n8n/Ghost/Nextcloud/Vaultwarden); MySQL/PostgreSQL/Redis
stay localhost-only. Existing localhost-bound catalog stacks are
repaired automatically on the stack list after upgrade (compose bind
rewritten, containers recreated, data/volumes kept) — Salman's n8n
fixes itself without reinstall. Access cards show the public URL
with a create-admin-immediately warning, Open App stays disabled
"Starting… wait" until the app health check answers, and CMS
site/admin links were audited (absolute, SSL-aware, no /apps/ or
127.0.0.1). Basic auth now honestly states it protects only the
secondary proxy URL; the direct port bypasses it. Acceptance section
18 checks the public-port wording and that no stack reports /apps/
as access_url. See docs/UPGRADE-v1.0.0-rc18-to-v1.0.0-rc19.md.

## [1.0.0-rc18] — Add Website lands on All Sites, catalog logos, no blank pages (VPS test)

Salman live on rc17: Add Website, add a website, then the same blank
Add Website page — by default it should go to Websites > All Sites.
rc18 makes a successful create ALWAYS redirect to All Sites (even when
the follow-up SSL request or list refresh fails), with the new site
highlighted at the top (New badge) and a stylish success access card
there (URL, PHP, SSL status, document root, next step). A React error
boundary (root + per-page) means a render problem can never blank the
panel again — it shows the error with Reload / Go to Dashboard, and
list API responses are normalised so a non-array can never crash a
page. Salman also reported CMS Catalog and Docker catalog icons
missing: Nextcloud, n8n, Vaultwarden, Uptime Kuma, Moodle, MediaWiki,
phpMyAdmin and MariaDB real product logos were added (116 icons,
icons-sprite-v18), catalog icon slugs are validated against the sprite
with a product-logo fallback (never blank/generic), and every
tile/menu/catalog slug was audited against the atlas. CMS install
success now offers View Installed Apps. Acceptance section 17 checks
catalog icon slugs and the redirect/sprite markers in the bundle. See
docs/UPGRADE-v1.0.0-rc17-to-v1.0.0-rc18.md.

## [1.0.0-rc17] — Full offline package, instant icons (VPS test)

Salman: after login the folder icons arrived with some delay — is an
external CDN or third party used? He needs the full package. Answer:
no CDN was ever used (icons were self-hosted PNGs), but 105 tiles meant
105 separate icon requests with no cache headers and no compression.
rc17 packs all 108 icons into ONE preloaded sprite atlas
(icons-sprite-v17.webp 422 KB, PNG fallback), serves hashed assets and
the sprite with immutable year-long cache headers, gzips JS/CSS/HTML,
tightens the CSP to self-only images, and removes the unused web-font
name from the CSS. The panel now makes zero third-party requests: no
CDN, no web fonts, no external scripts or images — everything is in
the package and works fully offline on the LAN. Acceptance section 16
verifies sprite/cache/gzip/CSP/no-external-URL. See
docs/OFFLINE-FULL-PACKAGE.md and
docs/UPGRADE-v1.0.0-rc16-to-v1.0.0-rc17.md.

## [1.0.0-rc16] — Dashboard one box, thin category lines (VPS test)

Salman: the left category label column on the dashboard is not
needed; instead put all categories in one box separated by a thin
line. Removed the 188px left category column (admin + customer/
reseller dashboards); all categories now sit in ONE card, each
separated by a thin divider line with a small category title,
feature count and collapse chevron on the line, tiles full width
below at exactly 7 per desktop line. Right stats rail unchanged,
light default, dark on select. See
docs/UPGRADE-v1.0.0-rc15-to-v1.0.0-rc16.md.

## [1.0.0-rc15] — Dashboard right stats rail (VPS test)

Salman: feature tiles stay in the middle, add a bar on the right
showing storage, health, email and other things. Admin dashboard now
has a sticky ~330px right rail (storage used/total/free + top
websites by disk, CPU/RAM/bandwidth, server health + security
scores, services status dots, email mailboxes/domains/queue/DKIM +
mail server status, websites/domains/databases/backups/Docker/
servers/notifications counts, SSL coverage, quick actions) with
real API data auto-refreshed every 30s and honest unavailable
states (bandwidth throughput and SSL expiry only when the API
reports them). Customer/reseller rail shows own plan quotas as
usage bars. Tiles remain exactly 7 per desktop line in the centre;
rail stacks below tiles on tablet/mobile, no horizontal overflow;
light default, dark on select. Acceptance section 15 checks rail
endpoints. See docs/UPGRADE-v1.0.0-rc14-to-v1.0.0-rc15.md.

## [1.0.0-rc14] — Powerful / modern / professional (VPS test)

Salman: make it more powerful, upgraded, modern and professional;
delete Invoice/Billing menu; add language selector with 50+ world
languages. Command palette Ctrl+K global search, notifications
centre, onboarding checklist, activity timeline, security score +
server health score, website health + clone/staging + cache purge,
customer 360 API, audit CSV export, cron presets, database optimize.
Language selector top bar: 63 languages searchable native names,
persisted, RTL ar/ur/fa/he, 20 translated UI-chrome dictionaries,
honest English fallback for others. Billing menu/submenu/tile removed
all roles (tile replaced, still 7 per line; API internal only).
Accessibility/print polish. See docs/POWERFUL-UPGRADE.md roadmap.

## [1.0.0-rc13] — Marketplace menu removed (VPS test)

Salman: Marketplace and Applications both in menu — no need
Marketplace. Removed Marketplace top-level sidebar menu (admin,
customer, reseller) and dashboard tile; installs live only under
Applications with submenus Installed / WordPress / CMS Catalog.
Admin dashboard tile replaced with CMS Catalog (still 105 tiles,
15 lines of exactly 7; user dashboard 28 tiles, 4 lines of 7).
Old "marketplace" links alias to Applications > CMS Catalog.
Backend /api/v1/marketplace endpoints unchanged (internal API).

## [1.0.0-rc12] — Acceptance glue-check fix (VPS test)

Acceptance script only: the ns1/ns2 glue check grepped the response
*filename* (`printf '%s' "$BODY" | grep ...`) instead of its
contents, so it FAILed even when glue records were present (rc11
live PASS43/FAIL1; manual records list had ns1/ns2 A). Replaced
with a JSON-aware `jhas_dns_record` helper (jq or python3, live
`fields.name/type` shape, FQDN/case tolerant, type-checked) and
records list now requests `?limit=200` so pagination cannot hide
glue. Verified against live-shaped fixtures on both jq and python3
paths. Product code unchanged apart from version bump; all rc11
glue repairs kept.

## [1.0.0-rc11] — DNS glue store records (VPS test)

ns1/ns2 glue now exists as real store records for every auto/manual
zone, not only synthesised in the zone file (rc10 live acceptance
PASS43/FAIL1: auto-created test zone records list missing ns1/ns2).
Glue repair runs on zone list, records list, zone sync (even
without provisioning) and domain-services creation; server-IP
detection is IPv4-only with fallback to existing A records.
Existing zones repaired on startup/read, idempotently.

## [1.0.0-rc10] — BIND ns1/ns2 glue fix (VPS test)

Default DNS records now include ns1/ns2 A glue (server IP) alongside
@ / www / mail / ftp. Zone files declare ns1/ns2.<zone> as NS, so
without in-zone glue named-checkzone rejected the zone and DNS
record creates returned 502 (rc9 live acceptance PASS40/FAIL1).
Existing zones are repaired: syncZone adds missing glue before
rendering/reloading (first record create after repair no longer
502s once), startup repair re-syncs every zone, and ZoneFile
synthesises glue from the apex A as a fallback. Acceptance now
checks ns1/ns2 glue records are present. All rc9 fixes kept
(DKIM TXT chunking, CMS/Docker install audit); stale Joomla DB-name
test expectation updated to the rc9 full-domain name.

## [1.0.0-rc9] — BIND DKIM TXT fix + CMS/Docker install audit (VPS test)

BIND zone files now split long TXT values (DKIM/SPF/DMARC) into
255-char quoted chunks — rc8 wrote DKIM as one >255-char string and
named-checkzone rejected the whole zone (acceptance DNS FAIL).
Repair/startup always re-syncs zone files so existing broken zones
are rewritten on upgrade. Acceptance DNS check now creates a
DKIM-length TXT record. Marketplace/Docker audit fixes: Ghost vhost
enabled under the real lirapanel-<domain>.conf name, Docker basic-auth
UI now calls the real /access endpoint, marketplace DB names use the
full domain (no cross-TLD collision/password reset), Ghost skips DB
quota/credentials, installed apps record site/admin URL with
pending_setup status until the web wizard is finished, archive
extraction errors on zero files or >100MiB truncation instead of
reporting success.

## [1.0.0-rc8] — Submenus, Docker live install, BIND9, PHP Manager (VPS test)

Sidebar dropdown submenus with focused split pages (DNS, Email, Websites,
Databases, Docker, Security, Monitoring, Billing, Settings, Applications);
Marketplace as its own menu for all roles. Docker catalog install shows live
progress/log and gives public access via /apps/<stack>/ reverse proxy (or
preserved public port), Open App + login/setup hint + optional basic auth.
BIND9 installed/enabled by default with zone serving fixed and UI controls.
PHP Manager: install PHP 8.1-8.5, extensions install/enable/disable, rebuild
with live job log. Acceptance extended to all install flows.

## [1.0.0-rc7] — Professional File Manager + deep polish (VPS test)

File Manager rebuilt to cPanel/Plesk/Filebrowser standard: sidebar
(websites/shortcuts/bookmarks/Trash), toolbar, breadcrumb + typed
path, recursive search, list/grid, sortable columns, multi-select,
right-click menu, keyboard shortcuts, copy/cut/paste, Trash with
restore/permanent-delete/empty, upload queue with progress, code
editor (line numbers, syntax colours, find, Ctrl+S, unsaved warning),
image preview, properties panel, disk-usage bar. New sandboxed
backend ops: trash/restore, recursive search, properties, batch paste.
Bug fixes: acceptance-test DNS 409, phpMyAdmin/Webmail 502 php-fpm
socket detection + panel-vhost repair. Deep modern polish: loading
skeletons, modal/toast animation, consistent design system.
Docs: MENU-AUDIT-rc7.md, BUGFIX-rc7.md.

## [1.0.0-rc6] — Live-feedback fixes + full menu audit (VPS test)

Panel domain+SSL flow with DNS pre-check; WordPress install access panel
(password once) + retry; add-domain auto-refresh/success, auto mail domain
and DNS default records; Docker one-click catalog (12 apps); Databases
phpMyAdmin/password/privileges/rename/import/export; Roundcube webmail
configured at /webmail/, phpMyAdmin at /phpmyadmin/; monitoring/marketplace
counts fixed; existing-site repair on startup; first-login security prompt;
full menu audit docs/MENU-AUDIT-rc6.md.

## [1.0.0-rc5] — Customer (user) dashboard + reseller dashboard (VPS test)

### Added
- **Dedicated customer dashboard**: customer login lands on their own
  dashboard — welcome, plan, usage quota progress bars
  (disk/websites/databases/email; bandwidth honestly "not reported
  yet"), own website cards, invoices due, open tickets, announcements,
  quick actions and **28 cPanel-style feature tiles in merged groups,
  every desktop line exactly 7**, real stock icons, light/day default
  (dark only on select, all pages).
- **User-only sidebar** for customers (16 menus, no servers/customers/
  system/Docker/monitoring/platform); inner pages cleaned of admin
  sections for customer/reseller roles.
- **Reseller dashboard variant**: own customers table with per-customer
  usage + totals; reseller sidebar without platform/server menus.
- **Login as user** (admin/reseller): 2-hour impersonation session,
  persistent banner, audit-logged start/stop, password/2FA/API-token
  changes blocked while impersonating; resellers only their own
  customers; API tokens cannot impersonate.
- **Announcements**: admin creates in Settings → Announcements; shown
  on customer/reseller dashboards.
- `GET /api/v1/me/dashboard` contract: docs/USER-DASHBOARD.md
  (includes step-by-step customer test instructions).
- Demo login gains Demo customer / Demo reseller (labelled demo data).

### Security
- Customers now get **403** on server/system-metrics/Docker/monitoring/
  jobs endpoints (previously org-visible); **cron jobs owner-scoped**
  so customers can use Cron without seeing others' jobs; customers see
  only their own plan in `GET /plans`.

### Upgrade
- rc4 (or rc2/rc3) -> rc5 in place, preserving state/secrets/password/
  sites/accounts: `docs/UPGRADE-v1.0.0-rc4-to-v1.0.0-rc5.md`.
  Acceptance script gains user-dashboard/isolation/login-as checks.

## [1.0.0-rc4] — 7-per-line dashboard + style pass (VPS test)

### Changed
- **Dashboard merged categories**: the 23 small categories (some rows
  had only 3/4/5 tiles with empty space) are merged into 8 logical
  groups — Domains/Websites/SSL, Email/FTP, Files/Databases/Backups,
  Applications/PHP/Developer, Docker/Git/Cron/Monitoring, Security,
  Business/API/Support, Server/Access/Settings — so **every desktop
  row is exactly 7 tiles** (105 tiles = 15 full lines). All 99 rc3
  tiles kept, plus 6 genuine action tiles linking to the real page
  that implements them: Create Mailbox, Create Forwarder,
  Autoresponders, Webmail, Upload Files, Restore Backup. Search and
  collapse kept; light/day default, dark only on user select.
- **Every menu page more stylish** (gradient-free): page-shell accent
  bar + richer icon tile, stat cards with accent edge and hover lift,
  zebra tables with hover rail, code chips, consistent form controls,
  dashed empty states, stronger buttons/badges. Real stock icons
  unchanged.

### Upgrade
- rc2/rc3 -> rc4 in place, preserving state/secrets/password/sites:
  `docs/UPGRADE-v1.0.0-rc3-to-v1.0.0-rc4.md`.

## [1.0.0-rc3] — Frontend redesign + file-manager operations (VPS test)

### Changed
- **Frontend redesign**: full-height sidebar; dashboard tiles
  8 per row on desktop; redesigned Websites page and File Manager
  (grid/list views, multi-select, context menu, properties panel).
  Light/day theme remains the default on every page; dark applies
  to all pages only when the user/admin selects it.

### Added
- **File-manager operations** (backend + UI), all sandboxed to the
  website docroot with tenant/website ownership checks:
  `POST /api/v1/websites/{id}/files/rename` (`path`, `new_name`),
  `.../files/move` and `.../files/copy` (`path`, `dest_dir`),
  `.../files/zip` (`paths[]`, `name`), `.../files/unzip`
  (`path`, optional `dest_dir`), `.../files/chmod`
  (`path`, octal `mode` 000-777 only — setuid/setgid/sticky can
  never be set) and `.../files/create` (`path`, `content`).
  Destinations are never overwritten (409); the docroot itself
  cannot be renamed/moved/copied/chmodded; traversal, symlink
  escapes and zip-slip entries are rejected; symlinks are never
  followed by copy/zip/unzip/chmod; copy/zip/unzip are bounded by
  entry-count (10,000) and total-size (512 MiB) caps.

### Upgrade
- rc2 -> rc3 is an in-place upgrade: run the rc3 installer with the
  same feature flags. State, `secret.key`, env/`DATABASE_URL`,
  certificates, admin password and websites are preserved (state
  and secret backed up first). Guide:
  `docs/UPGRADE-v1.0.0-rc2-to-v1.0.0-rc3.md`.

### Honest limits
- **Release candidate, not production.** Unit/stub-tested (API and
  agent suites incl. new rc3 file-op tests) plus local demo-mode
  UI screenshots; no live rc2->rc3 upgrade proof yet — that is the
  test-VPS run. Module/acceptance counts unchanged from rc2
  (9 Done / 22 Partial; 1 Met / 16 Partial / 1 Not yet). API runs
  as root; Ubuntu 24.04 only tested path.

## [1.0.0-rc2] — LiraPanel rename, security hardening, dashboard/monitor/Docker stacks (VPS test)

### Changed
- **Final name: LiraPanel** (rc1 was VeloPanel). Binaries
  `lirapanel-api`/`lirapanel-agent`/`lirapanel`, units
  `lirapanel-api`/`lirapanel-agent`, paths `/opt/lirapanel`,
  `/etc/lirapanel`, `/var/lib/lirapanel`, Go module
  `github.com/lirapanel/lirapanel`, env `LIRA_*`/`LIRAPANEL_*`.
  Installer migrates rc1 installs: backup first
  (`/var/lib/lirapanel-migration-backup-<stamp>/`), copy state/config/
  certs/`secret.key`, rewrite env keys/paths, rename generated
  vhosts/pools/cron, keep old dirs for rollback; admin password and
  `DATABASE_URL` preserved. Compatibility: `VELO_*` env fallback,
  `vpat_` API tokens, rc1 enrollment tokens, rc1-signed plugins and
  rc1 service names all keep working; PostgreSQL tables renamed
  in-place by store migration 3 (database name unchanged).
  Guide: `docs/UPGRADE-v1.0.0-rc1-to-v1.0.0-rc2.md`.

### Added
- **Docker Compose stacks**: `GET/POST /api/v1/docker/stacks`,
  `POST /api/v1/docker/stacks/from-git` (public GitHub/GitLab/
  Bitbucket repos), `POST /api/v1/docker/stacks/{name}/start|stop|
  restart|remove` (+ DELETE). List groups containers by compose
  project label; `GET /docker` containers now include
  `compose_project`/`compose_service`/`labels`, `cpu_percent`/
  `memory_mb` (docker stats), `network`/`ip` (docker inspect) and
  `disk_mb` when Docker reports them, honest `installed:false`
  otherwise. Compose YAML validated (no privileged/host network/
  host bind mounts/devices/cap_add, no privileged or panel ports);
  named volumes kept on remove. `--with-docker` also installs
  `docker-compose-v2`. Stacks UI + cPanel-style dashboard +
  Service Monitor UI in the frontend.
- **Metrics**: network throughput (`network_in_mbps`/
  `network_out_mbps`), disk I/O (`disk_io_mbps`, read/write split),
  HTTP status counts (`requests_2xx..5xx` from nginx access logs)
  and per-runtime stats (`runtimes`; also on `/system/services`).
  Fields omitted until measurable (rates need two samples).
- `docs/SECURITY-HARDENING.md`: enforced controls, honest limits,
  VPS checklist (panel SSL, SSH keys, updates, backups,
  least-privilege tokens).

### Fixed (security)
- SSRF guard for webhooks/uptime (private/metadata blocked) and
  operator endpoints (metadata/link-local always blocked), checked
  at dial time against DNS rebinding.
- Login timing/account-enumeration oracle removed (one Argon2id
  verify on every path, same error).
- CORS wildcard removed (default-deny, `LIRA_CORS_ORIGINS` exact
  origins only); `X-Forwarded-For` ignored unless
  `LIRA_TRUST_PROXY=1` (panel nginx now overwrites it).
- File-manager symlink-ancestor escape and backup-restore
  cross-site/symlink/mode escapes closed; SPA fallback confined.
- API-token scopes least-privilege (`read` only general read);
  password minimum 12; `secret.key`/state re-tightened to 0600.
- Installer: UFW default deny-in/allow-out, fail2ban enabled,
  Docker Compose plugin installed + verified.

### Honest limits
- **Release candidate, not production.** Stub/unit-tested (API 105
  test funcs, agent 18; stub-docker stack tests; installer
  `bash -n` + `--dry-run`); no live-VPS, real-Docker-daemon,
  live-PostgreSQL or live-mTLS proof yet, and the rc1→rc2 migration
  itself is unproven on a real rc1 host. `govulncheck` not available
  in the build environment (not run); `go vet` clean. 22/31 modules
  Partial; API runs as root; panel HTTP :8080 until domain + SSL.

## [1.0.0-rc1] — Release candidate: PRD audit, acceptance test, gap fixes (VPS test)

### Added
- **PRD coverage audit** (`docs/PRD-COVERAGE.md`): all 31 modules
  mapped to Done/Partial/Later with endpoint/page/flag/test evidence
  (**9 Done / 22 Partial / 0 Later**) and acceptance criteria 1–18
  (**1 Met / 16 Partial / 1 Not yet**), plus honest architecture
  deviations (JSON/PG-JSONB store vs normalized schema, Redis
  cache-only, NATS not wired, single binary, API as root, Ubuntu
  24.04 only tested path). No inflated claims.
- **Automated acceptance test** (`scripts/acceptance-test.sh`):
  read-only by default; `--create-test-records` creates/cleans a
  test website (docroot+vhost verified), DNS zone/record, database,
  mailbox (honest SKIP if email off), backup+restore and a
  cross-account isolation customer. PASS/FAIL/SKIP summary + log
  file to send back; passwords/tokens never printed or logged;
  refuses real domains without `--allow-real-domain`; never
  requests a real SSL cert unless `--ssl-domain` is given.
  Local demo-mode proof: PASS=22 FAIL=0 SKIP=4 (jq and python3
  fallback paths); real provisioning proof is the VPS run.
- **Queue workers**: `POST/GET/DELETE /api/v1/workers`,
  `POST /api/v1/workers/{id}/restart`, `GET /api/v1/workers/{id}/logs`.
  Presets only (`laravel-queue`, `node-worker`, `python-worker`),
  working_dir validated under web/app roots, systemd unit
  `velopanel-worker-<slug>` with `Restart=always` + resource
  limits, encrypted env, Developer-page UI with empty state.
- **Ruby/Go/Bun app presets**: `ruby-puma`, `ruby-app`, `go-app`,
  `go-run`, `bun-start`, `bun-index` + runtime validation/UI.
  Installer `--with-ruby` (ruby-full) / `--with-golang` (golang-go)
  opt-in; `--with-bun` records + manual steps (no Ubuntu package,
  never auto-installed from a third-party script).
- **Marketplace**: MediaWiki + OpenCart recipes (download, extract,
  database, config where safe, finish web installer). PrestaShop /
  Moodle remain honest "recipe coming" with blockers.
- Bangla quick-start in README; upgrade guide
  `docs/UPGRADE-v0.9-to-v1.0.0-rc1.md`; checklist now **94 tests**
  (87–94 = rc1). Agent/CLI version strings aligned to 1.0.0-rc1.

### Fixed
- **SSO callback** now verifies the OIDC **id_token via JWKS**
  (signature, issuer, audience, expiry) and requires its email to
  match userinfo; missing id_token is rejected unless the explicit
  `sso.allow_userinfo_only` opt-in is set (default off).
- **Remote `website.create`** writes a per-site PHP-FPM pool,
  enables the vhost (sites-enabled symlink), runs `nginx -t` and
  reloads nginx (`VELO_AGENT_NO_RELOAD=1` to skip); rolls back
  symlink/vhost/pool on config failure. Idempotent.
- **FastCGI cache** include is re-applied after vhost regeneration
  (PHP settings, suspend/activate, SSL) when the cache snippet
  exists — no more toggle off/on dance.

### Honest limits
- **Release candidate, not production.** Stub/unit/demo-tested in
  the build environment (API 85 test funcs, agent 17, acceptance
  script demo PASS=22); no live-VPS, live-PostgreSQL or live-mTLS
  proof yet — Salman's test-VPS run + acceptance log is that proof.
  22/31 modules Partial; API still runs as root; panel HTTP :8080
  until a domain + SSL; working name, final name TBD.

## [0.9.0] — Enforced mTLS, PostgreSQL store, SSO JWKS, plugin signing, hardening (VPS test)

### Added
- Enforced mTLS for remote agents (opt-in installer `--with-mtls`):
  CA + server certificate generated with openssl in
  `/etc/velopanel/certs` only if absent (existing CA never
  overwritten on upgrade; partial CA stops the installer), env
  `VELO_MTLS_ENABLED=1`, `VELO_MTLS_ADDR=:8443`, `VELO_TLS_CERT`,
  `VELO_TLS_KEY`, `VELO_CA_CERT`, UFW `8443/tcp`. The API serves a
  separate `:8443` listener requiring a client certificate chaining
  to the CA whose CN matches the registered server; revoked serials
  are refused at handshake. Agent env `VELO_AGENT_TLS_CERT` /
  `VELO_AGENT_TLS_KEY` / `VELO_AGENT_TLS_CA`; enrollment token + job
  HMAC still apply. Revocation/rotation guide:
  `docs/MTLS-REMOTE-AGENTS.md`. Status: `GET /api/v1/system/mtls`.
- PostgreSQL state store (opt-in installer `--with-postgres`):
  Ubuntu `postgresql`, role/database `velopanel` on
  127.0.0.1:5432 (5432 never opened in UFW), generated password
  stored only inside `DATABASE_URL` in `/etc/velopanel/velopanel.env`
  (0600, never printed incl. dry-run/log). Single-row JSONB state
  v1 with revision counter (`database/migrations/0002_velopanel_state_jsonb.sql`);
  API runs the migration on first start. JSON file stays the
  default; `--no-postgres` is the manual fallback (database kept,
  split-brain warning). Status: `GET /api/v1/system/store`.
  Guide: `docs/POSTGRES-STORE.md`.
- SSO JWKS id-token verification:
  `POST /api/v1/sso/verify-id-token` verifies signature against the
  provider JWKS plus issuer/audience/expiry. Keep password login.
- Plugin signing: publisher registry
  (`/api/v1/plugins/publishers`), signing settings
  (`/api/v1/plugins/signing-settings`, require-signed blocks
  unsigned/wrong-key installs), keypair generation
  (`POST /api/v1/plugins/keypair`, private key shown once),
  manifest signing (`POST /api/v1/plugins/sign`).
- Rate limits (429) and security headers/CSP on panel/API;
  versions page (`GET /api/v1/system/versions`); manual update
  check (`POST /api/v1/system/update-check`, check-only, never
  auto-installs); encrypted config export/import
  (`POST /api/v1/system/config/export` / `.../import`,
  passphrase-protected, no recovery if the passphrase is lost).
- Installer `VERSION` 0.9.0; `--no-postgres` / `--no-mtls` disable
  without deleting data/certs; omitting the flags on upgrade keeps
  a configured store/listener. Upgrade v0.8.0 → v0.9.0 backs up
  state/env/`secret.key`/certs first (plus pre-upgrade `pg_dump`
  when PostgreSQL is in use) and preserves every existing env
  value incl. `DATABASE_URL` and mTLS vars. Guide:
  `docs/UPGRADE-v0.8-to-v0.9.md`. Checklist now 86 tests
  (75–86 cover the v0.9.0 features). OpenAPI updated.
- Uninstaller: PostgreSQL `velopanel` database is never dropped
  (even with `--purge`); mTLS certs kept unless `--purge`;
  `postgresql` removed only with `--remove-service-packages`.

### Honest limits
- Not production-ready; **no live PostgreSQL or mTLS-VPS proof** in
  this build — checklist tests 75–78 on a test VPS are that proof.
  JSONB store v1 is whole-document/single-writer (normalized schema
  still roadmap); SSO is not a sole login method; plugin signing
  proves publisher origin, not safety; rate limits can 429 bursts;
  CSP can break inline-script embeds; config export contains
  secrets and dies with its passphrase; update check never installs.

## [0.8.0] — Multi-PHP, AI (bring-your-own-key), cloud, custom roles, SSO skeleton, Apache/OLS templates (VPS test)

### Added
- Multi-PHP: per-website PHP version switching across installed
  PHP 8.2/8.3/8.4. Installer `--with-php82` / `--with-php83` /
  `--with-php84` (opt-in): `phpX.Y-fpm` + CLI/common +
  mysql/curl/gd/mbstring/xml/zip/intl/bcmath, imagick if available.
  Ubuntu 24.04 only ships PHP 8.3, so 8.2/8.4 add the third-party
  ondrej/php PPA via `add-apt-repository` — only when the flag is
  given, with a clear trust warning; dry-run prints every step.
  New env var `VELO_PHP_ETC_ROOT=/etc/php` (existing value preserved
  on upgrade); panel default PHP stays 8.3.
- AI assistant, bring-your-own-key only: honest not-configured
  state, provider key stored encrypted and masked (never returned),
  chat, and proposed actions that require explicit confirmation.
  No bundled key; provider usage is billed to the key owner.
- Cloud integrations: provider tokens (encrypted/masked,
  least-privilege), provider server list, Cloudflare DNS sync (create/update, never deletes CF-only records) with
  counts reported after apply.
- Custom RBAC roles: permission catalogue, custom roles with
  permission subsets, role assignment; denied actions return 403.
- SSO skeleton: settings, connection test, login/callback flow.
  Not a sole login method yet — keep admin password login.
- Web-server status + template preview: nginx (live), Apache
  (`--with-apache`: apache2 + proxy/proxy_fcgi/setenvif modules,
  example vhost template, left stopped/disabled — nginx keeps
  port 80, no ports changed automatically) and OpenLiteSpeed
  (`--with-openlitespeed`: flag recorded in env + manual install
  instructions only, never fake-installed).
- Installer `VERSION` fixed to 0.8.0 (was still 0.6.0 in v0.7.0).
- Upgrade v0.7.0 → v0.8.0 preserves state/env/secret.key with
  backups. Guide: `docs/UPGRADE-v0.7-to-v0.8.md`. Checklist now
  74 tests (63–74 cover the v0.8.0 features). OpenAPI updated.

### Honest limits
- Not production-ready; not live-VPS proven. AI needs your own key,
  SSO is a skeleton, Apache/OpenLiteSpeed serve no sites yet
  (templates/status only, nginx live), PHP 8.2/8.4 require trusting
  the ondrej/php PPA, cloud/Cloudflare tokens are real credentials.

## [0.7.0] — Email v2, white-label, API tokens/CLI, security v2 (VPS test)

### Added
- Email v2: Rspamd opt-in (`--with-rspamd`, milter note not auto-enabled),
  Roundcube config + nginx vhost generator, mail log viewer, outbound
  rate limit (record + Postfix anvil snippet; policyd quota not
  installed), deliverability checklist with real DNS lookups
  (MX/SPF/DKIM/DMARC/PTR).
- White-label branding: admin panel name/logo text/colours/login
  message/support email + reseller override for their customers,
  applied in UI and login via public branding API.
- Scoped API tokens (read/websites/servers/backups/monitoring,
  SHA-256 hashed, shown once, revoke) enforced in auth middleware;
  `velopanel` CLI: status, websites list/create, servers list,
  backup create. OpenAPI updated.
- Marketplace: Drupal (tarball + settings.php) and Nextcloud (zip +
  config.php, data dir outside public_html) recipes; Ghost via Docker
  (localhost-bound container + nginx proxy, previous vhost backed up).
- Resource limits: systemd CPUQuota/MemoryMax/TasksMax for Node/Python
  apps (defaults 100%/512M/128), disk-usage vs plan reporting with
  80%/100% warnings. Hard filesystem quotas not enabled.
- Security v2: ModSecurity opt-in DetectionOnly (`--with-modsecurity`),
  ClamAV malware scan button (`--with-clamav`, honest 501 when absent,
  never auto-deletes), panel binary SHA-256 integrity vs SHA256SUMS,
  session list/revoke/revoke-others with IP + user agent.
- Upgrade v0.6.0 → v0.7.0 preserves state/env/secret.key with backups.
  Guide: `docs/UPGRADE-v0.6-to-v0.7.md`. Checklist now 62 tests.

### Honest limits
- Not production-ready; stub/fixture-tested here, not live-VPS proven.
  Rspamd milter and ModSecurity blocking are manual tested steps;
  Ghost data lives in Docker volume (not website backups).

## [0.6.0] — Developer platform, remote jobs, plugins, cache, backups v2 (VPS test)

### Added
- Node/Python app hosting: validated start presets (no free shell),
  per-app systemd units, encrypted env vars, nginx reverse proxy
  (localhost app ports), logs/restart/delete. Installer `--with-node`
  (opt-in), `--with-python` (default on).
- Git deployment: public HTTPS repos (GitHub/GitLab/Bitbucket), branch
  validation, allowlisted build presets, release dirs + current symlink,
  history + rollback (deterministic previous-release rollback).
- Remote provisioning channel v1: signed job queue (HMAC-SHA256,
  10-min expiry, nonce replay cache), agent `poll`, allowlisted
  website.create/metrics.collect/service.status, panel CA + agent CSR
  helper. mTLS enforcement next — see docs/MTLS-REMOTE-AGENTS.md.
- Plugins: manifest + zip install with checksum verification and
  traversal rejection, enable/disable, scoped plugin API tokens,
  official hello-status sample. No marketplace/code execution yet.
- Cache: optional Redis (`--with-redis`, localhost), WordPress Redis
  object-cache constants, nginx FastCGI cache toggle + purge.
- Backups v2: schedules + retention, S3 destinations (encrypted keys,
  rclone/aws upload, honest 501 when absent), openssl encryption.
- Upgrade v0.5.0 → v0.6.0 preserves state/env/secret.key with backups.
  Guide: `docs/UPGRADE-v0.5-to-v0.6.md`. Checklist now 54 tests.

### Honest limits
- Not production-ready; stub-tested here, not live-VPS proven. Private
  git repos unsupported; deployments synchronous; plugin signatures not
  publisher-verified; Redis purge flushes shared DB 0.

## [0.5.0] — Docker, monitoring/alerts, marketplace, billing, multi-server registry, tickets (VPS test)

### Added
- Docker (installer `--with-docker`/`--no-docker`, opt-in docker.io):
  containers/images/volumes, create (validated name/image/ports/env/
  restart; `no-new-privileges`, `--cap-drop ALL`, no privileged/host
  network/bind mounts), start/stop/restart/remove, logs. Clear
  not-installed state with install hint.
- Monitoring: persisted 1-minute metrics history (24h ring) + chart,
  alert rules (CPU/memory/disk/service-down) with fire/resolve events,
  webhook + sendmail notifications (+ test), website uptime checks.
- Marketplace: catalog + installed list; WordPress, Joomla and Matomo
  one-click recipes (download + DB + config); other apps honest
  "recipe coming".
- Billing: invoices, subscriptions, manual payments, Stripe/PayPal
  settings (AES-256-GCM encrypted at rest, never returned), honest
  checkout (no fake charges), overdue sweep + auto-suspend/reactivate.
- Multi-server registry: remote server records, one-time enrollment
  tokens (SHA-256 hash stored), agent heartbeat endpoint + agent
  `heartbeat [--loop]` command, online/offline freshness, rotation.
- Support tickets with replies, status and priority, tenant-isolated.
- Upgrade v0.4.0 → v0.5.0 preserves state/password/sites/accounts/
  mailboxes with state+env backup. Guide: `docs/UPGRADE-v0.4-to-v0.5.md`.
  INSTALL-VPS checklist now 46 tests.

### Honest limits
- Not production-ready; not live-VPS proven yet. No gateway charges,
  no remote provisioning (mTLS next), Docker ports bypass UFW.

## [0.4.0] — Email, DNS, FTP, security/2FA (VPS test)

### Added
- Email server: Postfix virtual mailboxes + Dovecot IMAP/POP3
  (passwd-file users, Maildir, `vmail` uid/gid 5000) + OpenDKIM
  signing via milter `inet:localhost:8891`; mailboxes/aliases with
  plan quotas; provisioner generates config under `VELO_POSTFIX_DIR`,
  `VELO_DOVECOT_DIR`, `VELO_OPENDKIM_DIR`, `VELO_MAIL_ROOT` and reloads
  services when present.
- FTP: vsftpd per-account config (`VELO_VSFTPD_DIR`), chroot, passive
  40000–40100. SSH authorized-keys management
  (`VELO_SSH_AUTHORIZED_KEYS`). TOTP 2FA + security pages.
- DNS (opt-in): BIND9 zones/records under `VELO_BIND_DIR`, guarded
  `named.conf.local` include.
- Installer flags: `--with-email` (default on) / `--no-email`,
  `--with-ftp` (default on) / `--no-ftp`, `--with-dns` (default off),
  `--with-webmail` (default off; Roundcube packages only, manual
  DB/vhost config, installed `--no-install-recommends` so Apache is
  not pulled in). Postfix debconf preseed (mailname + Internet Site),
  conditional UFW ports (mail 25/587/993/995/110/143, DNS 53 tcp+udp,
  FTP 21 + 40000:40100), dry-run prints every step.
- Upgrade v0.3.0 → v0.4.0: state + env backups, password/accounts/
  websites preserved, new `VELO_*` env vars added with existing values
  kept, mailboxes/zones/keys never deleted. Guide:
  `docs/UPGRADE-v0.3-to-v0.4.md`. INSTALL-VPS checklist now 38 tests
  (email/DNS/FTP/security/2FA).
- Uninstaller: opt-in `--remove-mail-config`, `--remove-dns-config`,
  `--remove-ftp-config`, `--remove-service-packages`; mailboxes, DKIM
  keys and DNS zones are never auto-deleted, not even with `--purge`.

### Honest limits
- Email/DNS/FTP are new and **not live-proven** on a real VPS yet.
  Sending needs PTR/rDNS, unblocked outbound port 25 (many providers
  block it) and published MX/SPF/DKIM/DMARC. BIND9 needs registrar
  NS/glue delegation. Webmail needs manual Roundcube configuration.
  Plain FTP is unencrypted (prefer SFTP). Still single-server test
  release, API as root, JSON state store, AGPL-3.0-only, "VeloPanel"
  is the working name.

## [0.3.0] — Accounts, domains, WordPress (VPS test)

### Added
- Customers + resellers CRUD, hosting plans with enforced count quotas,
  owner assignment, suspend cascade, own-data-only isolation (tested).
- Subdomains, addon domains, aliases, 301/302 redirects (real vhosts).
- WordPress one-click (download, DB+user, wp-config+salts, WP-CLI admin).
- Per-site PHP settings + phpinfo toggle, log viewer, disk/bandwidth usage.
- Password change UI + forced-change flag; panel hostname + panel SSL.
- Installer: v0.2.0 upgrade path (state backup, preserve everything),
  WP-CLI phar + PHP extensions for WordPress.

### Honest limits
- Still single-server test release, API as root, JSON state store.
  Email/DNS-server/Docker/billing/multi-server remain roadmap.

## [0.2.0] — VPS test release (single server)

### Added
- Real provisioning: Nginx vhosts + per-site PHP-FPM pools, MariaDB
  database/user create+delete, certbot Let's Encrypt with DNS pre-check,
  sandboxed file manager, tar.gz backups + restore, cron management,
  service status/restart, ufw status, real /proc metrics.
- Persistent JSON state store (atomic, 0600, locked) with first-install
  admin seeding from installer-generated credentials.
- Full VPS installer + uninstaller, systemd units, panel vhost on :8080,
  docs/INSTALL-VPS.md with 15-step test checklist.
- Frontend: working Websites/Databases/Files/Backups/Monitoring/Security/
  Cron pages wired to the API with honest error reporting.
- Agent localhost daemon (`serve`, token auth) + real service.status probe.

### Honest limits
- Single-server, test VPS only, API runs as root, panel HTTP until domain
  + SSL added. Email/DNS/reseller/billing/Docker/WordPress/multi-server
  remain roadmap placeholders.

## [0.1.0] — Milestone 1: Foundation

### Added
- Monorepo: apps (web/api/cli/installer), agents/velopanel-agent,
  database migrations, infrastructure, docs, CI.
- Go control-plane API: auth (Argon2id + bearer sessions), organizations,
  servers, websites, domains, databases, mailboxes, DNS, SSL, backups,
  containers, jobs, monitoring overview; RBAC + tenant isolation.
- React + TypeScript + Tailwind frontend: login, PRD navigation, overview
  dashboard, servers/websites pages, dark/light, mobile menu, demo fallback.
- velopanel-agent: real /proc metrics, heartbeat payload, typed command
  allowlist rejecting arbitrary shell.
- PostgreSQL core schema (PRD section 6), docker-compose stack, systemd
  units, nginx example, installer framework with --dry-run.
- Licensed AGPL-3.0-only.
