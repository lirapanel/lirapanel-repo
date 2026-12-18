# LiraPanel

**The Open-Source Hosting & Infrastructure Platform.**

🌐 Website: https://lirapanel.com · 🐙 GitHub: https://github.com/lirapanel/lirapanel-repo · 🚀 Install: https://lirapanel.com/install

Manage every server from one dashboard: traditional websites, WordPress,
modern applications, email, DNS, databases and Docker — for hosting
providers, developers, agencies, VPS providers, resellers and enterprise
infrastructure teams.

> **Status: v1.2.3.** LiraPanel provides a one-command installation, a supported multi-OS installer, a core-flag system, hostname and IP fallback, SSL provisioning, and administrator sign-in using the `admin` username.
>
> Before placing a server into service, complete `docs/PRODUCTION-CHECKLIST.md` and verify the features you intend to offer. Installation guidance is available in `docs/INSTALL-VPS.md`. For safe updates, use `scripts/update.sh`; for automated verification, run `scripts/acceptance-test.sh`.

## Supported operating systems

| OS | Status |
|---|---|
| Ubuntu 22.04 | Supported |
| Ubuntu 24.04 | Supported |
| Debian 11 | Supported |
| Debian 12 | Supported |
| Debian 13 | Supported |
| AlmaLinux 8 | Supported |
| AlmaLinux 9 | Supported |
| CentOS 8 | Supported |
| CentOS Stream 9 | Supported |
| Ubuntu 26.04 | Supported |

The same panel ports are used on every supported operating system: administrator port 2087 and user/reseller port 2083. Fail2ban and ClamAV are enabled by default. UFW is used on Debian and Ubuntu, firewalld is used on AlmaLinux and CentOS, and SELinux is configured on Enterprise Linux. See `docs/OS-SUPPORT.md` for the full platform mapping and repository details. To preview the installation plan for a specific operating system, run `curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --os-info` or `curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --dry-run`.

## Quick install (one command)

On a fresh supported VPS, as root:

```bash
curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --hostname=panel.yourdomain.com
```

Point the hostname's DNS **A record** at the server before installation. The installer verifies the record, provides guided recovery options if a check requires attention, issues a free Let's Encrypt certificate, and reports success only after `https://panel.yourdomain.com:2087` has been verified without a browser warning. The release package is `lirapanel-v1.2.3-node.zip`.

Preview first (changes nothing): `curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --dry-run`.
Pick features with the Install Command builder in the panel
(Platform → Install Command) or at https://lirapanel.com/install —
every generated command starts with
`curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s --`
followed by explicit `--with-…` / `--without-…` flags. Full guide:
`docs/INSTALL-VPS.md`.

## Features

- **Modern interface** — full-height sidebar, dashboard tiles
  8 per row on desktop, redesigned Websites page and File Manager
  (grid/list, multi-select, context menu, properties); light/day
  theme by default on every page, dark only when selected.
- **File operations** — rename, move, copy, zip, unzip, chmod
  (octal 000–777 only) and create-file under
  `/api/v1/websites/{id}/files/…`, all sandboxed to the site docroot
  (traversal/symlink-escape/zip-slip rejected, destinations never
  overwritten, entry/size caps).

- **One-command installer** (`install.sh` in the release package) — installs
  Nginx, PHP-FPM, MariaDB, certbot, ufw, fail2ban, and by default Postfix +
  Dovecot + OpenDKIM (email) and vsftpd (FTP); BIND9 DNS (`--with-dns`) and
  Roundcube webmail (`--with-webmail`, manual DB/vhost config) are opt-in,
  `--no-email` / `--no-ftp` opt out. Creates systemd services
  `lirapanel-api` + `lirapanel-agent`; panel at `https://SERVER_IP:2087`;
  prints the generated admin password **once**. `--dry-run` previews all.
- **Real server metrics** — CPU/RAM/disk/load/uptime from `/proc`, services
  status + restart (Nginx, PHP-FPM, MariaDB, fail2ban) from the panel,
  firewall (ufw) status page.
- **Websites** — add domain → real Nginx vhost + per-site PHP-FPM pool +
  document root with starter page; suspend (503 page) / activate / delete.
- **SSL** — one-click Let's Encrypt via certbot when DNS points to the VPS,
  with a clear error when it does not.
- **Databases** — real MariaDB database + user creation, credentials shown
  once, delete drops both.
- **File manager** — list/upload/download/edit/delete/mkdir, sandboxed to
  the website's `public_html` (path traversal + symlink escapes rejected).
- **Backups** — tar.gz of site files (+ optional MariaDB dump), restore,
  delete. Stored in `/var/lib/lirapanel/backups`.
- **Cron** — list/add/delete entries in `/etc/cron.d/lirapanel` (www-data).
- **Persistent state** — JSON store at `/var/lib/lirapanel/state.json`
  (atomic writes, 0600, lock file); data survives restarts/reboots.
- **Auth/RBAC** — Argon2id passwords, bearer sessions, roles, tenant
  isolation. Agent daemon on 127.0.0.1:8091 with token auth; typed command
  allowlist, **no arbitrary shell anywhere**.
- **Accounts & plans (v0.3.0, kept in v0.4.0)** — customers + resellers with own-data-only
  isolation, hosting plans (Starter/Growth/Business/Unlimited + custom)
  with enforced website/database/email count quotas, assign websites/
  databases to customers, suspend customer (suspends their sites, blocks
  login), generated passwords shown once + forced change at first login.
- **Domains (v0.3.0, kept in v0.4.0)** — subdomains (own docroot), addon domains, aliases
  (parked) and 301/302 redirects as real Nginx vhosts.
- **WordPress one-click (v0.3.0, kept in v0.4.0)** — downloads latest WordPress, creates
  MariaDB DB+user, wp-config with salts, admin via WP-CLI (installer
  fetches the phar); credentials shown once; clear errors.
- **PHP settings, logs, usage (v0.3.0, kept in v0.4.0)** — per-site memory/upload/execution
  limits via PHP-FPM pool, phpinfo toggle, access/error log viewer,
  disk usage + bandwidth approximated from the access log.
- **Password change + panel domain/SSL (v0.3.0, kept in v0.4.0)** — Settings page;
  panel hostname vhost + Let's Encrypt for the panel itself.
- **Email (v0.4.0)** — Postfix virtual mailboxes + Dovecot IMAP/POP3
  (passwd-file users, Maildir under `/var/mail/lirapanel`, `vmail`
  uid/gid 5000) + OpenDKIM signing (milter `inet:localhost:8891`);
  mailboxes/aliases with plan quotas; provisioner generates the
  Postfix/Dovecot/OpenDKIM config files and reloads services when present.
  Sending still needs PTR/rDNS, unblocked port 25 and published
  MX/SPF/DKIM/DMARC — see clear limits below.
- **FTP + SSH keys (v0.4.0)** — vsftpd per-account config
  (`/etc/vsftpd/lirapanel/users`, chroot, passive 40000–40100);
  SSH authorized-keys management. Plain FTP is unencrypted — prefer SFTP.
- **DNS (v0.4.0, opt-in)** — BIND9 zones/records under
  `/etc/bind/lirapanel` with a guarded `named.conf.local` include.
  Public use still needs registrar NS/glue delegation.
- **Security/2FA (v0.4.0)** — TOTP two-factor authentication, SSH keys,
  firewall/service pages covering the new mail/DNS/FTP ports/services.
- **Upgrade from v0.3.0** — installer detects the existing install, backs
  up `state.json` **and** `/etc/lirapanel/lirapanel.env`, preserves
  password/accounts/websites (and mailboxes/zones/keys on later upgrades),
  adds the new `LIRA_MAIL_ROOT` / `LIRA_POSTFIX_DIR` / `LIRA_DOVECOT_DIR` /
  `LIRA_OPENDKIM_DIR` / `LIRA_BIND_DIR` / `LIRA_VSFTPD_DIR` /
  `LIRA_SSH_AUTHORIZED_KEYS` env vars. See `docs/UPGRADE-v0.3-to-v0.4.md`.
  (v0.2.0 → v0.3.0: `docs/UPGRADE-v0.2-to-v0.3.md`.)
- **Docker (v0.5.0, opt-in `--with-docker`)** — containers/images/volumes
  via the docker CLI (arg arrays, never a shell); create with name/image/
  ports/env/restart policy, start/stop/restart/remove/logs. Safety:
  `no-new-privileges` + `--cap-drop ALL`; privileged, host-network and
  bind mounts are not offered. clear "not installed" state otherwise.
  Note: Docker port publishing bypasses UFW.
- **Monitoring + alerts (v0.5.0)** — 1-minute metrics history (24h ring,
  persisted, chart), alert rules (CPU/RAM/disk thresholds, service down)
  with fire/resolve events, webhook + local-sendmail notifications with
  test button, website uptime checks every 5 minutes.
- **Marketplace (v0.5.0)** — one-click WordPress (existing), Joomla and
  Matomo recipes (official download + MariaDB + config; Joomla
  `configuration.php` written, Matomo wizard finishes setup), installed
  apps list. Drupal/Nextcloud/Ghost/PrestaShop/OpenCart/Moodle/MediaWiki
  are clear "recipe coming" cards.
- **Billing basics (v0.5.0)** — invoices CRUD + manual mark-paid,
  subscriptions per customer/plan, Stripe/PayPal settings with keys
  encrypted at rest (AES-256-GCM, never returned by the API), clear
  checkout state (no fake charges; live checkout sessions not enabled
  until keys are verified), overdue sweep + optional auto-suspend with
  grace days (reactivates on payment).
- **Multi-server registry (v0.5.0)** — register remote servers
  (name/IP/SSH user), one-time enrollment token (hash stored only),
  `POST /api/v1/agent/heartbeat` token auth, last-seen/online-offline
  status + remote metrics, token rotation. Agent:
  `LIRA_PANEL_URL=… LIRA_AGENT_TOKEN=… lirapanel-agent heartbeat [--loop]`.
  Remote provisioning jobs arrive in v0.6.0 (below).
- **Support tickets (v0.5.0)** — customers create/reply, admin/reseller
  reply + status (open/answered/closed) + priority, tenant-isolated.
- **Developer platform (v0.6.0)** — Node.js + Python apps (installer
  `--with-node` opt-in Ubuntu nodejs/npm, `--with-python` default on):
  validated start presets only (never free shell), per-app systemd unit,
  encrypted env vars (keys only shown), nginx reverse-proxy vhost
  (app ports localhost-only, not opened in UFW), logs + restart.
  Git deployment from public GitHub/GitLab/Bitbucket HTTPS repos,
  allowlisted build presets (npm-ci/npm-install/pip/composer), release
  dirs + `current` symlink, history + rollback. Private repos need a
  deploy key — not in this release; never put tokens in repo URLs.
- **Remote provisioning channel v1 (v0.6.0)** — admin queues allowlisted
  jobs (`website.create`, `metrics.collect`, `service.status`) for an
  enrolled remote server; agent `poll [--loop]` pulls over HTTPS with
  enrollment token, verifies HMAC-SHA256 signature (per-server job
  secret shown once), 10-minute expiry and nonce replay cache, executes
  typed commands only and reports results. Panel CA + agent CSR helper
  (`lirapanel-agent csr`, `POST /servers/{id}/certificate`) prepare
  mTLS — transport enforcement landed in v0.9.0 (`--with-mtls`),
  see `docs/MTLS-REMOTE-AGENTS.md`.
- **Plugins (v0.6.0)** — manifest (name/version/permissions/checksum),
  install from manifest or zip (SHA-256 of widget.html verified, path
  traversal rejected, installs disabled), enable/disable/delete, scoped
  plugin API tokens (`read:status|websites|monitoring`), sample official
  `hello-status` plugin. No marketplace, no plugin code execution yet;
  publisher signing + unsigned-block landed in v0.9.0.
- **Cache (v0.6.0)** — optional Redis (`--with-redis`, localhost only),
  per-website WordPress Redis object-cache constants (WP plugin still
  required) and nginx FastCGI cache toggle + purge button. Redis purge
  flushes shared DB 0; FastCGI include drops if the vhost is regenerated.
- **Backups v2 (v0.6.0)** — daily/weekly schedules with retention prune,
  S3-compatible destinations (keys encrypted, upload via rclone
  `--with-rclone` or aws CLI, clear 501 if neither installed), optional
  openssl AES-256 passphrase encryption of a backup.
- **Email v2 + white-label + API/CLI + security v2 (v0.7.0)** — Rspamd
  opt-in (`--with-rspamd`, milter wiring note, not auto-enabled),
  Roundcube config/vhost generator (`--with-webmail`), mail log viewer,
  outbound rate-limit record + Postfix anvil snippet (per-mailbox
  policyd quota not installed), deliverability checklist (real DNS:
  MX/SPF/DKIM/DMARC/PTR). White-label branding (admin + reseller
  override, applied in UI/login). Scoped API tokens (hashed, shown
  once) + `lirapanel` CLI (status/websites/servers/backup). Marketplace
  adds Drupal + Nextcloud recipes and Ghost via Docker. Node/Python
  apps get systemd CPU/memory/task limits; disk-usage vs plan warnings
  at 80%/100% (hard FS quotas not enabled). Security v2: ModSecurity
  opt-in DetectionOnly (`--with-modsecurity`), ClamAV malware scan
  (`--with-clamav`, clear 501 when absent), binary SHA-256 integrity,
  session list/revoke.
- **Multi-PHP + AI + cloud + RBAC/SSO + web-server templates
  (v0.8.0)** — per-website PHP version switching across installed
  PHP 8.2/8.3/8.4 (installer `--with-php82/--with-php83/--with-php84`;
  8.2/8.4 add the third-party ondrej/php PPA on Ubuntu 24.04, which
  only ships 8.3; `LIRA_PHP_ETC_ROOT=/etc/php`). AI assistant with
  **bring-your-own-key** only: clear not-configured state, key
  encrypted/masked, proposed actions require confirmation. Cloud
  provider tokens (encrypted/masked, least-privilege) + server list
  + Cloudflare DNS sync with preview before apply. Custom RBAC
  roles with permission subsets + assignment (denied actions 403).
  SSO settings/connection-test/login-callback **skeleton** (keep
  password login). Apache (`--with-apache`: installed stopped/
  disabled, php-fpm proxy modules, example template only — nginx
  keeps port 80) and OpenLiteSpeed (`--with-openlitespeed`: flag
  recorded + manual instructions, never fake-installed) status +
  config-template preview. Upgrade v0.7.0 → v0.8.0 preserves
  state/env/`secret.key`: `docs/UPGRADE-v0.7-to-v0.8.md`.
- **mTLS + PostgreSQL + hardening (v0.9.0)** — enforced mutual TLS for
  remote agents, opt-in installer `--with-mtls`: CA + server cert in
  `/etc/lirapanel/certs` (generated only if absent, existing CA never
  overwritten), separate `:8443` listener requiring a client
  certificate chaining to the CA with **CN matching the registered
  server**, serial revocation, cert/CA rotation procedures; agent env
  `LIRA_AGENT_TLS_CERT`/`LIRA_AGENT_TLS_KEY`/`LIRA_AGENT_TLS_CA`;
  enrollment token + job HMAC still apply. PostgreSQL state store,
  opt-in `--with-postgres`: Ubuntu `postgresql`, role/database
  `lirapanel` on 127.0.0.1:5432 (never opened in UFW), generated
  password only inside `DATABASE_URL` in the 0600 env file (never
  printed), single-row **JSONB state v1** with revision counter, API
  migration on first start, JSON file default + manual fallback
  (split-brain warning). SSO **JWKS id-token verification**
  (`POST /api/v1/sso/verify-id-token`: signature + issuer/audience/
  expiry). **Plugin signing**: publisher registry, signing settings
  (require signed → unsigned blocked), keypair generation (private
  key shown once), manifest signing. **Rate limits** (429) +
  **security headers/CSP**, **versions page**
  (`GET /api/v1/system/versions`), **manual update check**
  (`POST /api/v1/system/update-check`, check-only, never
  auto-installs), **encrypted config export/import** (passphrase;
  no recovery if lost). Upgrade v0.8.0 → v0.9.0 preserves
  state/env/`secret.key`/certs with backups first:
  `docs/UPGRADE-v0.8-to-v0.9.md`, `docs/MTLS-REMOTE-AGENTS.md`,
  `docs/POSTGRES-STORE.md`. Checklist 86 tests (75–86 = v0.9.0).
- **Release candidate 1 (v1.0.0-rc2)** — full PRD gap audit
  (`docs/PRD-COVERAGE.md`: every module + acceptance criterion with
  evidence, no inflated claims); automated acceptance test
  (`scripts/acceptance-test.sh`: read-only by default,
  `--create-test-records` creates/cleans a test website, DNS zone,
  database, mailbox, backup/restore and isolation account, prints
  PASS/FAIL/SKIP + log to send back, never logs passwords/tokens);
  SSO callback now verifies the OIDC **id_token via JWKS** and
  requires its email to match userinfo (userinfo-only only via
  explicit opt-in setting, default off); remote-agent
  `website.create` now writes a per-site PHP-FPM pool, **enables**
  the vhost (sites-enabled symlink), runs `nginx -t` and **reloads**
  nginx, rolling back on failure; FastCGI cache include **survives
  vhost regeneration** (PHP settings/suspend/SSL); **queue workers**
  (`/api/v1/workers`: Laravel/Node/Python presets only, systemd
  `Restart=always`, limits, logs/restart/delete, Developer page UI);
  **Ruby/Go/Bun app presets** (installer `--with-ruby`/`--with-golang`
  opt-in Ubuntu packages, `--with-bun` manual steps only);
  **MediaWiki + OpenCart** marketplace recipes (PrestaShop/Moodle
  still clearly "coming"). Checklist 94 tests (87–94 = rc1).
  Upgrade v0.9.0 → v1.0.0-rc2 preserves state/env/`secret.key`/certs:
  `docs/UPGRADE-v1.0.0-rc1-to-v1.0.0-rc2.md`.
- Demo mode (`LIRAPANEL_DEMO=1`) keeps the labelled demo seed for UI review.

## Current limitations

- **Billing:** Payment gateways do not process live charges in this release. Configure and verify your chosen provider before accepting payments.
- **Single sign-on:** Single sign-on is available as an additional sign-in method and should not be used as the sole login method.
- **Web servers:** Nginx serves websites by default. Apache and OpenLiteSpeed are available as status and template options; Apache remains stopped on port 80, and OpenLiteSpeed requires separate installation.
- **Email and DNS:** Deliverability depends on correct DNS records, PTR/rDNS, provider port policies and sending reputation. Verify SPF, DKIM, DMARC, MX and reverse DNS for each domain.
- **Remote servers:** Remote-agent features require the agent to be installed and reachable on each managed server. Review cloud and Cloudflare tokens and apply the principle of least privilege before synchronisation.
- **Data store:** The default state store is JSON. PostgreSQL is available as an optional store; complete the production checklist and verify backups before changing stores.
- **Security operations:** Keep rate limiting and Content Security Policy settings enabled, protect configuration exports with a strong passphrase, and review update notifications before applying updates.

## Run locally

You need Go 1.24+ and Node 20+.

```bash
# 1. Start the API (terminal 1)
cd apps/api
LIRAPANEL_DEMO=1 go run .   # demo mode on :8080 (no provisioning)

# 2. Start the web UI (terminal 2)
cd apps/web
npm install
npm run dev         # http://localhost:5173
```

Open http://localhost:5173 and sign in with the demo account (prefilled):

- Email: `admin@lirapanel.local`
- Password: `LiraDemo!2026`

Also seeded: `reseller@lirapanel.local` and `customer@lirapanel.local`
(same demo password) so you can see RBAC and tenant isolation.
**Remove/change seeded accounts before any real deployment.**

Try the API directly:

```bash
curl http://localhost:8080/health
TOKEN=$(curl -s -X POST http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"admin@lirapanel.local","password":"LiraDemo!2026"}' | ...)
curl http://localhost:8080/api/v1/monitoring/overview -H "Authorization: Bearer $TOKEN"
```

Agent and CLI:

```bash
cd agents/lirapanel-agent && go run . metrics
cd apps/cli && go run . health
```

Full stack with Docker (PostgreSQL/Redis/NATS/API/web):

```bash
docker compose -f infrastructure/docker-compose.yml up -d --build
```

## Repository layout

```
lirapanel/
├── apps/            web (React), api (Go), cli, installer, documentation
├── agents/          lirapanel-agent (+ future metrics/backup workers)
├── services/        service boundaries (extracted only when needed)
├── packages/        UI kit + SDKs (Go/PHP/Python/Node) — Milestone 6
├── plugins/         official + community extensions
├── infrastructure/  docker, systemd, nginx, postgres, redis, nats, monitoring
├── database/        migrations, seeds, schema
├── docs/            PRD.md, ARCHITECTURE.md, ROADMAP.md, openapi.yaml
├── tests/           unit, integration, e2e, security, performance
└── scripts/
```

## Editions

- **LiraPanel Community** — the open-source edition in this repository;
  independently useful and fully functional.
- **LiraPanel Pro / Enterprise** — optional future commercial add-ons
  (advanced automation, SSO, HA, SLA support). They must be built as
  separate works / under dual licensing so they do not violate the
  Community edition's AGPL-3.0 terms — get legal review before selling them.

## License

LiraPanel Community is licensed under the **GNU Affero General Public
License v3.0** (AGPL-3.0-only) — see [LICENSE](LICENSE). If you run a
modified version as a network service, you must offer its source to users
of that service. The LiraPanel name and logo are trademarks of the project
and are **not** granted by the software license; keep branding/trademark
policy separate. Pro/Enterprise proprietary add-ons need separate-work /
dual-license care (above).

## Roadmap

LiraPanel is developed across seven milestones, from foundation to production release. See `docs/ROADMAP.md` for the full plan. Current development covers the single-server core, hosting, email, DNS, FTP, the developer platform, Docker, marketplace and billing foundations, monitoring, multi-PHP, AI bring-your-own-key support, cloud tokens, custom roles, single sign-on with JWKS verification, Apache and OpenLiteSpeed templates, enforced mTLS agents, PostgreSQL and JSONB storage, plugin signing, and rate limiting with Content Security Policy controls. Subsequent work includes NATS, a normalised PostgreSQL schema and further production hardening, with acceptance criteria verified on real servers.

## Branding and white-label deployments

"LiraPanel" is the product name. For white-label deployments:

1. **Web UI:** set `VITE_APP_NAME` / `VITE_APP_TAGLINE` at build time, or
   edit the defaults in `apps/web/src/config/brand.ts` (single brand config).
2. **API / agent:** set the `APP_NAME` environment variable (default
   `LiraPanel`).
3. **Docs & strings:** a full rebrand is a search-and-replace of
   `LiraPanel` / `lirapanel` across the repo (module paths, binary/unit
   names `lirapanel-api` / `lirapanel-agent`, demo emails, favicon/logo)
   plus an installer migration like the rc1→rc2 one — do not rename
   paths on a live server by hand.
4. Re-run `make test && make build`, update screenshots, then tag a release.

Security guidance and the VPS checklist are available in `docs/SECURITY-HARDENING.md`.
