<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# LiraPanel — PRD Coverage Audit (v1.0.0-rc5)

How far LiraPanel actually is against its own PRD (`docs/PRD.md`),
written for the **v1.0.0-rc5 test-VPS release**. Read this before
believing any feature list, including ours.

> **rc4 note:** dashboard categories merged so every desktop row is exactly 7 tiles (105 tiles, 8 groups); every menu page style pass; rc3 frontend redesign (full-height sidebar, dashboard
> 8 tiles/row, redesigned Websites + File Manager) + backend file
> operations (rename/move/copy/zip/unzip/chmod/create). Module and
> acceptance counts below are unchanged from rc2 — rc4 is a UI +
> file-manager release, not a claim of new module completeness.
>
> **Honest headline:** v1.0.0-rc5 is a **release candidate for a test
> VPS only**. It is **not production-ready**, not for real clients, and
> most of it has **never run on a real server** — development testing
> used stubbed/simulated server tools (fake nginx/MariaDB/Postfix etc.)
> plus unit tests. The first real proof is the test-VPS run:
> `docs/INSTALL-VPS.md` checklist + `scripts/acceptance-test.sh`.
> "LiraPanel" is the **final name** (rc2; rc1 was VeloPanel, migrated
> by the installer). Community edition is AGPL-3.0-only.

## How to read the statuses

- **Done** — the module's core workflow is implemented in code and
  covered by automated/stub tests. It still needs the real-VPS proof
  before anyone should trust it with real sites.
- **Partial** — real code exists and does useful work, but important
  PRD depth is missing, manual, opt-in-only, or unproven. The Gap
  column says what.
- **Later** — essentially not built yet.

No module is untouched, so there are no "Later" rows — that is breadth,
not depth. 22 of 31 modules are Partial; do not read "Done" as
"production-proven".

**Summary (31 modules): Done 9 · Partial 22 · Later 0.**
**Acceptance criteria (§15, 18 items): Met 1 · Partial 16 · Not yet 1.**
That is why this is an rc4, not a 1.0.0 final.

Evidence shorthand: endpoints are under `/api/v1`; test files are in
`apps/api/` (105 test functions) and `agents/lirapanel-agent/`
(18 test functions) at the time of writing.

Items marked **rc1** landed in rc1 (SSO callback JWKS, remote
`website.create` enable/reload/pool, queue workers, Ruby/Go/Bun
presets, MediaWiki/OpenCart recipes).

**rc2 additions:** rename VeloPanel → **LiraPanel** (binaries, units,
paths, env `LIRA_*` with `VELO_*` fallback, installer migration with
backup), security hardening pass (`docs/SECURITY-HARDENING.md`: SSRF
guard, login timing, CORS default-deny, XFF trust model, symlink/
restore confinement, token scopes), and new UI + backend:
cPanel-style dashboard (section icon tiles), **Service Monitor**
(network throughput, disk I/O, HTTP status counts from nginx logs,
per-runtime stats — `network_in_mbps`/`network_out_mbps`/
`disk_io_mbps`/`requests_2xx..5xx`/`runtimes` on metrics + history),
and **Docker Compose stacks** (`GET/POST /docker/stacks`,
`POST /docker/stacks/from-git`, start/stop/restart/remove; containers
enriched with compose project/service labels, CPU/memory, IP/network,
disk size). Dashboard/monitor/docker **UI is done as UI** and the
backends are stub-tested; that does **not** change module statuses
below — real-VPS proof is still pending for all of it.

## 1. The 31 PRD modules (§5)

| # | Module | Status | Evidence | Gap / next step |
|---|--------|--------|----------|-----------------|
| 01 | Server Management | Partial | `/servers` CRUD, `/servers/{id}/metrics|services`, reboot/maintenance, `/servers/remote` + enrollment token + `/agent/heartbeat`, signed remote jobs (`/servers/{id}/remote-jobs`, agent poll/result), mTLS listener opt-in `--with-mtls`; `v6_remote_test.go`, `v9_test.go` | Remote provisioning is a small allowlist (website.create/metrics/service.status; rc1 adds enable+reload+PHP pool). No remote email/DB/DNS provisioning, no server groups/regions, reboot is queued not proven. Needs two-VPS proof. |
| 02 | Website Management | Done | `/websites` CRUD, suspend/activate, subdomains/addon/alias/redirect vhosts, logs/usage, PHP settings; installer nginx+PHP-FPM; `provision_test.go`, `v3_test.go` | Core local workflow complete in code. Clone/staging not built. Real-VPS proof pending (acceptance script creates + verifies docroot/vhost). |
| 03 | Web Server Management | Partial | nginx live (vhosts, `nginx -t` rollback); `/webserver` status + template preview; installer `--with-apache` (installed stopped, template only), `--with-openlitespeed` (flag + manual instructions only) | Only nginx serves sites. Apache/OpenLiteSpeed are templates/status, not switchable live servers. |
| 04 | PHP Management | Done | Per-site PHP-FPM pools + settings, `/php/versions`, `/websites/{id}/php-version` switching 8.2/8.3/8.4 (`--with-php82/83/84`), phpinfo toggle | 8.2/8.4 need the third-party ondrej/php PPA on Ubuntu 24.04. Per-extension toggles are limited. VPS proof pending. |
| 05 | Database Management | Partial | `/databases` create/delete real MariaDB DB+user, credentials shown once; backups can include a DB dump | MariaDB only — no PostgreSQL/MySQL-8 provisioning for customers, no phpMyAdmin/Adminer integration, no remote DB users/hosts UI, no DB size/usage reporting. |
| 06 | Email Management | Partial | Postfix/Dovecot/OpenDKIM (`--with-email` default on): `/mail/domains`, `/mailboxes`, `/mail/aliases`, DKIM/SPF/DMARC records, queue, logs, deliverability DNS checks, rate-limit record; Rspamd opt-in `--with-rspamd`; Roundcube `--with-webmail` | Rspamd milter wiring and Roundcube DB/vhost are manual steps. Real delivery unproven: needs PTR/rDNS, outbound port 25, published MX/SPF/DKIM/DMARC. No per-mailbox policyd quota enforcement. |
| 07 | DNS Management | Partial | `/dns/zones` + records CRUD, templates, zone export, propagation check; BIND9 opt-in `--with-dns`; Cloudflare sync `/cloud/cloudflare/dns-sync` | BIND only answers publicly after registrar NS/glue delegation (manual, outside the panel). No secondary/anycast DNS, no DNSSEC. |
| 08 | SSL Management | Partial | `/websites/{id}/ssl` Let's Encrypt via certbot with DNS pre-check, panel hostname + panel SSL | HTTP-01 only: no wildcard/DNS-01, no custom-certificate upload UI, no expiry dashboard/alerting proven. Real issuance needs public DNS + port 80 (acceptance `--ssl-domain`). |
| 09 | File Management | Done | `/websites/{id}/files` list/read/save/upload/download/delete/mkdir, sandboxed to `public_html`, traversal + symlink escapes rejected | No archive extract/compress, no permissions editor. VPS proof pending. |
| 10 | FTP and SSH | Partial | vsftpd chroot accounts `/ftp/accounts` (`--with-ftp`, passive 40000–40100), SSH authorized-keys `/security/ssh-keys` | Plain FTP is unencrypted (prefer SFTP). No jailed per-customer SSH/SFTP shell accounts. |
| 11 | Backup and Recovery | Done | `/backups` create/restore/delete (tar.gz + optional MariaDB dump), schedules + retention, S3 destinations via rclone/aws (`--with-rclone`), openssl encryption, upload/encrypt endpoints; `v6_test.go` | Restore is whole-site to the same domain; no incremental/snapshot engine (Restic not wired), no per-file restore. Restore-to-test-site is in the acceptance script; VPS proof pending. |
| 12 | WordPress Toolkit | Partial | One-click WordPress (download, DB, wp-config+salts, WP-CLI admin) `/websites/{id}/wordpress`; Redis object-cache constants | Install only: no staging/clone, updates, plugin/theme management, security scan or multisite toolkit. |
| 13 | Application Marketplace | Partial | `/marketplace` catalog + install; recipes: WordPress, Joomla, Matomo, Drupal, Nextcloud, Ghost (Docker); rc1 adds MediaWiki + OpenCart recipes | PrestaShop/Moodle still honest "recipe coming" cards. Recipes download from the internet at install time; none VPS-proven. |
| 14 | Modern Application Hosting | Partial | `/apps` Node/Python: validated presets (no free shell), systemd units + CPU/memory/task limits, encrypted env, nginx reverse proxy, logs/restart/rollback; rc1 adds Ruby/Go/Bun presets | Preset-only runtimes (no custom commands — by design), single-server, app ports localhost-only. rc1 presets unproven on a VPS. |
| 15 | Docker Management | Partial | Opt-in `--with-docker` (docker.io + docker-compose-v2): `/docker` + `/containers` create (validated, cap-drop ALL, no-new-privileges), start/stop/restart/remove/logs; rc2 Compose stacks `/docker/stacks` (list grouped by compose label + stats/IPs, create from validated YAML, from-git public repos, start/stop/restart/remove) + stacks UI (done as UI) | Stacks are stub-docker tested only — no real-daemon proof yet. Image/volume management UI is basic, published ports bypass UFW (documented). Docker itself is a big trust decision on a hosting box. |
| 16 | Git and Deployment | Partial | `/deployments`: public GitHub/GitLab/Bitbucket HTTPS repos, branch validation, allowlisted build presets, release dirs + `current` symlink, history + rollback | Public repos only (no deploy keys/private repos), synchronous deploys, no webhooks/auto-deploy on push. |
| 17 | Cron and Background Jobs | Partial | `/cron` + `/system/cron` (`/etc/cron.d/lirapanel`), `/jobs` list/get/cancel/logs, scheduled backups ticker; rc1 adds queue workers `/api/v1/workers` | Cron runs as one system user (no per-customer crontab isolation proven). rc1 workers are new and VPS-unproven. |
| 18 | Resource Management | Partial | Plans with enforced website/database/email count quotas, `/resources/usage`, disk-usage vs plan 80%/100% warnings, systemd limits for apps | No hard filesystem quotas, no bandwidth enforcement, no CPU/RAM limits for PHP sites. Counts are enforced; bytes mostly reported. |
| 19 | Cache and CDN | Partial | Redis opt-in `--with-redis` (localhost), WordPress object-cache constants, nginx FastCGI cache toggle + purge (`/websites/{id}/cache`); rc1 makes the FastCGI include survive vhost regeneration | No CDN integration at all. Redis purge flushes shared DB 0. rc1 persistence fix needs VPS proof. |
| 20 | Security Center | Partial | fail2ban status, UFW rules CRUD, SSH keys, audit + login history, TOTP 2FA + recovery codes, rate limits + CSP/headers, ModSecurity DetectionOnly opt-in, ClamAV scan opt-in, binary integrity check, session revoke | ModSecurity blocking and Rspamd are manual; malware scan never auto-deletes (by design); no WAF rule management UI, no WebAuthn/passkeys. API runs as root (see deviations). |
| 21 | Monitoring | Done | `/system/metrics` real `/proc` data; rc2 Service Monitor UI (done as UI) + network throughput, disk I/O rate, HTTP 2xx/3xx/4xx/5xx counts from nginx access logs, per-runtime process/memory/CPU; `/monitoring/overview|history` (1-min, 24h ring + chart), alert rules/events, webhook + sendmail notifications + test, uptime checks | Core in-panel monitoring complete in code. Rates need two samples and request counts need a readable nginx log (fields omitted honestly until then). No Prometheus/Grafana/Loki stack, history is 24h only, no multi-server aggregation view. VPS proof pending. |
| 22 | Reseller Hosting | Done | Reseller + customer accounts, plans/quotas, own-data-only isolation (tested), suspend cascade, reseller branding override | No reseller billing/white-label domain automation beyond branding. VPS proof pending. |
| 23 | User Management | Done | Argon2id auth, roles, custom RBAC roles + permission catalogue (`/rbac/*`, denied = 403), 2FA, sessions, API tokens; SSO settings/login/callback with rc1 JWKS verification in the callback + `/sso/verify-id-token` | No WebAuthn/passkeys. SSO must not be the only login yet — keep admin password login and test with a real IdP. |
| 24 | API and Automation | Partial | REST `/api/v1` everywhere, scoped API tokens (hashed, shown once, revoke), `lirapanel` CLI (status/websites/servers/backup), `docs/openapi.yaml` | No SDKs (Go/PHP/Python/Node are roadmap), no outbound webhooks, no idempotency keys, pagination/filtering is basic. OpenAPI coverage vs the real route list is not machine-verified. |
| 25 | Cloud Integrations | Partial | `/cloud/providers` encrypted tokens, Hetzner/DigitalOcean/Vultr server list + create, Cloudflare DNS sync with preview | Three providers + Cloudflare only; no AWS/GCP/Azure, no snapshot/backup orchestration, tokens are real credentials (least-privilege required). |
| 26 | Billing Integration | Partial | `/billing` invoices, subscriptions, manual mark-paid, overdue sweep + auto-suspend/reactivate, Stripe/PayPal settings encrypted at rest | **No live gateway charges** — checkout is an honest not-enabled state until keys are verified end to end. No tax, dunning emails, or client-area ordering flow. |
| 27 | Support System | Done | `/tickets` create/reply/status/priority, tenant-isolated, admin/reseller replies | Core tickets complete in code. No knowledge base, email piping, or SLA timers. |
| 28 | Branding | Done | `/branding` admin name/logo text/colours/login message/support email + reseller override, applied in UI/login; centralised brand config; final name LiraPanel in rc2 | Logo is text/config-based, not a full theme system. |
| 29 | Plugin Marketplace | Partial | `/plugins` manifest/zip install with checksum + traversal rejection, enable/disable, scoped plugin API tokens, ed25519 publisher signing + require-signed, sample `hello-status` plugin | No marketplace/store, no plugin code execution (widget/manifest level only). Signing proves publisher origin, not safety. |
| 30 | AI Assistant | Partial | `/ai/settings|chat|actions`, bring-your-own-key only (encrypted, masked, never returned), proposed actions require explicit confirmation, honest not-configured state | No bundled key/model; provider bills the key owner. Action catalogue is small; quality depends entirely on the chosen provider. |
| 31 | Enterprise Infrastructure | Partial | Enforced agent mTLS (opt-in, CN match, revocation/rotation), custom RBAC, SSO (rc1 callback JWKS), audit logs, encrypted config export/import, PostgreSQL store option | No HA, clustering, multi-region orchestration, compliance reporting or SLA tooling. Pro/Enterprise editions do not exist as products yet (see deviations). |

## 2. Release acceptance criteria (PRD §15)

PRD §15 says "not production-ready until" all of these hold. They do
not all hold. "What the VPS test proves" is the evidence the project owner's
test-VPS run (INSTALL-VPS checklist + `scripts/acceptance-test.sh`)
can actually add — one VPS cannot prove multi-OS or multi-region
claims.

| # | Criterion | Status | Evidence today | What the VPS test proves |
|---|-----------|--------|----------------|--------------------------|
| 1 | Install works on every supported OS | Not yet | Installer targets Ubuntu 24.04 only; Debian/Alma/Rocky adapters do not exist | Nothing about other OSes. Proves the Ubuntu 24.04 path only. |
| 2 | Multi-server registration | Partial | Registry + enrollment tokens + heartbeat + signed job queue; stubbed two-process E2E in development | Only if a second VPS/agent is enrolled: heartbeat online, job round-trip. One VPS proves registration UI only. |
| 3 | Authenticated encrypted agent communication | Partial | HMAC-signed jobs + expiry/nonce; enforced mTLS `:8443` opt-in `--with-mtls`, CN match, revocation; `v9_test.go`, agent `mtls_test.go` | With `--with-mtls` + a real agent: handshake accepted with cert, refused without/wrong-CA/revoked. |
| 4 | Automatic website provisioning | Partial | nginx vhost + PHP-FPM pool + docroot code, `nginx -t` rollback; stub-tested | Acceptance script: website created, docroot + vhost on disk, site loads. This is the core rc2 proof. |
| 5 | Reliable DNS | Partial | Zones/records/templates/export, BIND9 opt-in, Cloudflare sync | Zone/record create-list-delete via API. Public resolution only if BIND + registrar NS/glue are set up by hand. |
| 6 | Reliable SSL | Partial | certbot HTTP-01 with DNS pre-check, panel SSL | Only with `--ssl-domain` + real DNS/port 80: certificate issued and HTTPS loads. Otherwise unproven. |
| 7 | Database + email provisioning | Partial | MariaDB create/delete; Postfix/Dovecot/OpenDKIM mailboxes/aliases/DKIM | Acceptance: DB + mailbox create/delete on the real stack. Sending/receiving real mail also needs PTR/port 25/DNS — test separately. |
| 8 | Tested customer isolation | Partial | Own-data-only checks in code + unit tests (`v3_test.go` etc.) | Acceptance: unauthenticated 401; test customer gets 403/404 for admin's website and cannot see it in lists. |
| 9 | Tested backup/restore | Partial | tar.gz + optional DB dump, schedules, S3, encryption; stub-tested | Acceptance: backup of the test site created and restored onto it. Proves the happy path, not disaster recovery. |
| 10 | Safe recovery from failed provisioning | Partial | Honest error jobs, vhost rollback on `nginx -t` failure, pool rollback, installer backups before upgrade | Deliberately break something (bad domain, duplicate, stopped service) and confirm a clear error + no half-created site. |
| 11 | Config validation before apply | Partial | `nginx -t` before reload, input validation everywhere, web-server template preview, Cloudflare sync preview | A bad vhost/PHP setting is rejected with the old config still serving. |
| 12 | Complete API docs | Partial | `docs/openapi.yaml` (~950 lines) + README endpoint notes | Nothing directly. Gap: OpenAPI is hand-maintained and not diffed against the route table in CI. |
| 13 | Passing security tests | Partial | 105 API + 18 agent test functions incl. isolation/auth and rc2 SSRF/CORS/XFF/symlink/restore/token-scope tests; rate limits, CSP, 2FA, audit; `docs/SECURITY-HARDENING.md` | Checklist security items on the real box (2FA, firewall, sessions). No independent pen-test has happened. |
| 14 | Documented upgrade/rollback | Met | `docs/UPGRADE-v*.md` for every release incl. `UPGRADE-v1.0.0-rc1-to-v1.0.0-rc2.md` (rename migration with backup + rollback), installer state/env/secret/certs backups | The criterion is documentation, which exists. Actually upgrading the test VPS rc1 → rc2 would prove the procedure, not just the doc. |
| 15 | Working monitoring/alerting | Partial | Metrics/history/alerts/webhook+email/uptime in code | Real CPU/RAM/disk values, a fired + resolved alert, a received test notification. |
| 16 | Audit logs for sensitive operations | Partial | Audit + login-history endpoints, mutating requests recorded (never bodies/secrets) | Actions from the acceptance run appear in Security → Audit with actor/IP. |
| 17 | Documented disaster recovery | Partial | Backups, encrypted config export/import, upgrade rollback docs, uninstaller data-preservation rules | Gap: no single DR runbook (rebuild-from-zero: state + secret.key + certs + sites + DBs). VPS test can rehearse restore of one site only. |
| 18 | Automated tests or documented verification for every advertised feature | Partial | 123 test functions (105 API + 18 agent), 86+ item INSTALL-VPS checklist, acceptance script with PASS/FAIL/SKIP log | The returned acceptance log + checklist results become the documented verification for the core flows. Features not exercised stay unverified. |

**Counts: Met 1 · Partial 16 · Not yet 1.** Production-ready would
need 18/18 Met on real servers. We are not there, and rc2 does not
claim to be.

## 3. Editions, architecture and stack — honest deviations

The PRD describes the target. The code today deviates in these known
ways; none of them are hidden in the UI, but they belong in one place:

- **Editions:** only **Community** exists (this repo, AGPL-3.0-only).
  Pro/Enterprise are roadmap text, not products. Some PRD-Enterprise
  features (SSO, custom RBAC, mTLS, audit) are in Community because
  there is no separate edition to put them in. Proprietary add-ons
  would need separate-work/dual-license care and legal review.
- **State store:** default is a **JSON file**
  (`/var/lib/lirapanel/state.json`, atomic, 0600). Opt-in
  `--with-postgres` uses PostgreSQL as a **single-row JSONB document**
  (whole-document writes, single-writer assumption,
  `database/migrations/0002_lirapanel_state_jsonb.sql`). The PRD's
  normalized schema (`0001_init.sql`, FKs, row-level security) is
  **not applied**. Falling back from PostgreSQL to JSON can split-brain
  (documented in `docs/POSTGRES-STORE.md`).
- **Redis / NATS:** Redis is an **optional website cache only**
  (`--with-redis`, localhost), not the panel's cache/queue backbone.
  **NATS JetStream is not wired into the panel at all** — it appears
  only in the dev `infrastructure/docker-compose.yml`. Jobs are
  in-process tickers + the signed remote-job queue in state.
- **Single binary, not microservices:** one Go API binary
  (`lirapanel-api`) + one agent binary + the React UI. The PRD's
  service boundaries (`services/`, metrics/backup workers, SDK
  packages) are placeholders. This is deliberate for a testable rc2,
  but it is not the PRD architecture.
- **API runs as root** on the VPS so it can provision nginx/PHP/
  MariaDB/mail/DNS/FTP. The PRD's least-privilege agent model is only
  partly realised (typed allowlist, no arbitrary shell — but the local
  provisioner is root). Test VPS only.
- **OS support:** **Ubuntu 24.04 LTS is the only tested install path.**
  Debian 12/13 and Alma/Rocky 9/10 (PRD §10) have no adapters and no
  installer support yet.
- **Web stack:** nginx + PHP-FPM + MariaDB are live. Apache is
  template-only (stopped), OpenLiteSpeed is manual-install notes,
  PowerDNS is not used (BIND9 instead), Restic/Prometheus/Grafana/Loki
  are not wired. Frontend is React+TypeScript+Vite+Tailwind; some PRD
  libraries (shadcn/ui, TanStack Query, Monaco, Recharts) are not all
  in use.
- **Panel transport:** HTTP on `:8080` until a panel domain + SSL are
  configured. Agent mTLS is opt-in and separate (`:8443`).
- **Installer host:** `get.lirapanel.com` is a placeholder domain
  (ownership unconfirmed); installs are from the release zip.
- **Name:** "LiraPanel" is the final name (rc2). rc1 was VeloPanel;
  the installer migrates rc1 paths/state with a backup first and
  `VELO_*` env / `vpat_` tokens / rc1-signed plugins keep working
  (`docs/UPGRADE-v1.0.0-rc1-to-v1.0.0-rc2.md`).

## 4. What would make this a real 1.0.0

1. The rc2 VPS run passing: acceptance log with no FAILs + the
   INSTALL-VPS checklist, on a fresh Ubuntu 24.04 VPS, including real
   SSL, real mail send/receive, and a second agent over mTLS.
2. Fixes for whatever that run breaks, then a repeat run (rc3/final).
3. A disaster-recovery runbook + rehearsal (criterion 17), OpenAPI
   diffed against routes in CI (12), and at least Debian 12 support
   or an explicit PRD scope cut (1).
4. Only then: remove "test VPS only", and only for the configurations
   actually proven.
