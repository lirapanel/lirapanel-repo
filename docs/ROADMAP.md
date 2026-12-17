# LiraPanel Roadmap

Product target: a feature-complete first public release, built in controlled
milestones — not every module at once.

> "LiraPanel" is the **final name** (rc2; rc1 was VeloPanel); Community edition
> is **AGPL-3.0-only**. Current release: **v0.8.0** (single-server VPS
> test: multi-PHP, AI bring-your-own-key, cloud tokens, custom roles,
> SSO skeleton, Apache/OpenLiteSpeed templates). Production-ready only
> when the PRD acceptance criteria pass on real servers — email/DNS/
> FTP, developer/cache/backup/plugin modules and all v0.8.0 features
> are implemented but **not yet live-proven** (74-test checklist in
> `docs/INSTALL-VPS.md`).

## Milestones

### Milestone 1 — Foundation ✅ v0.1.0
Monorepo, frontend shell, backend architecture, database schema,
authentication, organization management, RBAC, API conventions,
installer framework, CI/CD.

### Milestone 2 — Infrastructure Core (partial: registry/heartbeat/jobs)
Server registration, agent installation, secure mTLS communication,
PostgreSQL store, Redis cache, NATS JetStream job scheduler, real metrics
ingestion, service management, OS adapters, server configuration.
Done so far: remote registry + heartbeat (v0.5.0), allow-listed remote
jobs with per-server job secrets + CSR certificate helper (v0.6.0).
Still open: mTLS enforcement (CSR issuing is preparation, not yet
enforced), PostgreSQL store (JSON state today), NATS JetStream, OS
adapters, remote provisioning. Redis exists as a per-site object cache
(v0.6.0, opt-in), not as control-plane infrastructure.

### Milestone 3 — Hosting Core (single-server core in v0.2.0–v0.8.0)
Website provisioning, Nginx/Apache/OpenLiteSpeed, PHP-FPM multi-version,
domain management, PowerDNS, Let's Encrypt SSL, MariaDB/PostgreSQL
provisioning, file manager, FTP/SFTP/SSH.
Done so far (single server): Nginx vhosts + PHP-FPM pools, domains/
subdomains/aliases/redirects, Let's Encrypt, MariaDB, file manager,
vsftpd FTP + SSH keys (v0.4.0), BIND9 DNS (v0.4.0, opt-in; PRD named
PowerDNS — BIND9 is the v0.4.0 implementation, revisit for multi-server),
per-website PHP 8.2/8.3/8.4 switching (v0.8.0; 8.2/8.4 via ondrej/php
PPA), Apache install + template and OpenLiteSpeed status/template
preview (v0.8.0 — nginx still serves all sites).
Still open: Apache/OpenLiteSpeed actually serving sites (planned
port switch), PostgreSQL provisioning, live-VPS proof of DNS/FTP
and multi-PHP switching.

### Milestone 4 — Hosting Business (single-server core in v0.3.0–v0.4.0)
Email (Postfix/Dovecot/Rspamd/Roundcube), customer + reseller management,
hosting plans and quotas, account suspension, backup/restore (Restic, S3),
white labeling/branding.
Done so far (single server): customers/resellers/plans/quotas/suspension
(v0.3.0), Postfix + Dovecot + OpenDKIM email and Roundcube packages
(opt-in, manual config) (v0.4.0), tar.gz backups, backup schedules +
S3 destinations via rclone + passphrase-encrypted backups (v0.6.0),
email v2 (Rspamd opt-in, Roundcube config generator, deliverability
checklist) + white-label branding (v0.7.0).
Still open: Rspamd milter auto-enable, one-click webmail,
Restic/incremental backups, live-VPS proof of real mail delivery
(PTR/rDNS, port 25, SPF/DKIM/DMARC) and of S3 upload/encrypt/restore.

### Milestone 5 — Developer Platform (core in v0.5.0–v0.6.0)
WordPress toolkit, application marketplace, Node.js/Python/Ruby/Go/Bun
hosting, Git deployment, Docker management, cron/queue workers,
deployment history and rollback.
Done so far: Docker management (opt-in), marketplace with
WordPress/Joomla/Matomo/Drupal/Nextcloud recipes + Ghost via Docker
(v0.7.0), cron (v0.2.0), Node.js (Ubuntu packages, opt-in) + Python
(venv, default) apps behind nginx with systemd resource limits
(v0.7.0), Git deployments with history + rollback (v0.6.0, private
repos via deploy key).
Still open: Ruby/Go/Bun hosting, queue workers, more recipes, Compose
stacks, live-VPS proof of app deploy/rollback.

### Milestone 6 — Advanced Platform (basics in v0.5.0–v0.8.0)
Security center, monitoring/alerting, notifications, multi-server
orchestration, cluster integrations, plugin marketplace, API SDKs + full
CLI, billing integrations (Stripe/PayPal/WHMCS/Blesta), support system,
AI assistant with restricted permissions.
Done so far: monitoring history/alerts/notifications/uptime, billing
basics (no gateway charges yet), multi-server registry + heartbeat +
allow-listed remote jobs (no remote provisioning yet), support
tickets, security/2FA (v0.4.0) + security v2 (v0.7.0), Redis/FastCGI
cache toggles + purge and signed-manifest plugins with scoped tokens
(v0.6.0), scoped API tokens + CLI (v0.7.0), AI assistant
bring-your-own-key with confirmation-gated actions, cloud provider
tokens + server list + Cloudflare DNS sync, custom RBAC roles and
SSO skeleton (v0.8.0).
Still open: mTLS enforcement + remote provisioning, live gateway
checkout, public plugin marketplace (admin-pasted manifests only),
SDKs, production SSO, cluster/HA, CDN, live-VPS proof of AI/cloud/
RBAC/SSO.

### Milestone 7 — Production Release
Full QA, security audit, performance testing, migration + installer +
upgrade/rollback testing, documentation, release candidates, public
stable release. Production-ready only when every PRD section 15 acceptance
criterion passes on real servers.

## Module checklist (PRD section 5)

| # | Module | Status |
|---|--------|--------|
| 01 | Server Management | Local + remote registry/heartbeat ✅ v0.5.0, remote jobs/job secrets/CSR ✅ v0.6.0; mTLS enforcement + remote provisioning planned — M2/M6 |
| 02 | Website Management | Single-server core ✅ v0.2.0–v0.4.0 (M3) |
| 03 | Web Server Management | Nginx live ✅ v0.2.0; Apache install+template / OLS status+template preview ✅ v0.8.0 (nginx still serves); Apache/OLS serving sites planned — M3 |
| 04 | PHP Management | Per-site settings ✅ v0.3.0; multi-version 8.2/8.3/8.4 switch ✅ v0.8.0 (8.2/8.4 via ondrej/php PPA) — M3 |
| 05 | Database Management | MariaDB ✅ v0.2.0; PostgreSQL planned — M3 |
| 06 | Email Management | Postfix/Dovecot/OpenDKIM ✅ v0.4.0 (not live-proven); Rspamd opt-in + Roundcube config gen ✅ v0.7.0 (milter manual) — M4 |
| 07 | DNS Management | BIND9 opt-in ✅ v0.4.0 (needs NS/glue delegation); PowerDNS revisit — M3 |
| 08 | SSL Management | Let's Encrypt ✅ v0.2.0–v0.3.0 (M3) |
| 09 | File Management | Single-server core ✅ v0.2.0 (M3) |
| 10 | FTP and SSH | vsftpd + SSH keys ✅ v0.4.0 (not live-proven) (M3) |
| 11 | Backup and Recovery | tar.gz ✅ v0.2.0; schedules + S3 upload (rclone) + encrypt ✅ v0.6.0; Restic/incremental planned — M4 |
| 12 | WordPress Toolkit | One-click install ✅ v0.3.0; full toolkit planned — M5 |
| 13 | Application Marketplace | WP/Joomla/Matomo ✅ v0.5.0, Drupal/Nextcloud/Ghost ✅ v0.7.0; more planned — M5 |
| 14 | Modern Application Hosting | Node.js (opt-in) + Python venv apps ✅ v0.6.0; Ruby/Go/Bun planned — M5 |
| 15 | Docker Management | Containers/images/volumes ✅ v0.5.0 (opt-in); Compose planned — M5 |
| 16 | Git and Deployment | Git deploy + history + rollback ✅ v0.6.0 (deploy key for private repos) — M5 |
| 17 | Cron and Background Jobs | Cron ✅ v0.2.0; queue workers planned — M5 |
| 18 | Resource Management | App systemd limits + disk-vs-plan warnings ✅ v0.7.0; hard FS quotas planned — M6 |
| 19 | Cache and CDN | Redis object cache + FastCGI cache/purge ✅ v0.6.0 (opt-in Redis); CDN planned — M6 |
| 20 | Security Center | 2FA/SSH keys/firewall ✅ v0.4.0, ModSecurity/ClamAV/integrity/sessions ✅ v0.7.0 (partial); full center planned — M6 |
| 21 | Monitoring | History/alerts/notifications/uptime ✅ v0.5.0 (M6) |
| 22 | Reseller Hosting | Single-server core ✅ v0.3.0 (M4) |
| 23 | User Management | Customers/resellers/RBAC ✅ v0.3.0, custom roles + assignment ✅ v0.8.0 (M4/M6) |
| 24 | API and Automation | REST API + scoped tokens + CLI ✅ v0.7.0; SDKs planned — M6 |
| 25 | Cloud Integrations | Provider tokens + server list + Cloudflare DNS sync ✅ v0.8.0 (test accounts first); provisioning planned — M6 |
| 26 | Billing Integration | Invoices/subscriptions/manual pay ✅ v0.5.0; live gateway checkout planned — M6 |
| 27 | Support System | Tickets ✅ v0.5.0; KB/live chat planned — M6 |
| 28 | Branding | White-label admin + reseller override ✅ v0.7.0 — M4 |
| 29 | Plugin Marketplace | Signed-manifest install/enable/token ✅ v0.6.0 (admin-pasted); public marketplace planned — M6 |
| 30 | AI Assistant | Bring-your-own-key chat + confirmation-gated actions ✅ v0.8.0; restricted-permission hardening — M6+ |
| 31 | Enterprise Infrastructure | SSO skeleton ✅ v0.8.0; HA/cluster/production SSO planned — M6/M7 |

API records + tenant isolation for domains, databases, mailboxes, DNS,
SSL, backups and containers already exist in Milestone 1; "Planned" above
means the real provisioning/UI for that module lands in the named milestone.
"✅ v0.x" means implemented for the single-server test release — it does
not mean production-proven. In particular email/DNS/FTP still need
a real-VPS pass (mail delivery with PTR/rDNS + port 25 + SPF/DKIM/DMARC,
DNS delegation, FTP passive mode), apps/deployments, cache, S3 backup
upload/encrypt, plugins and remote jobs need their checklist tests,
and v0.8.0 multi-PHP switching, AI bring-your-own-key, cloud tokens,
Cloudflare sync, custom roles, SSO skeleton and Apache/OLS templates
need docs/INSTALL-VPS.md tests 63–74 on a real VPS, before any
production claim.
