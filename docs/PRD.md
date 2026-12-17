# LiraPanel — Product Requirements Document & Technical Architecture

> Product name is **LiraPanel** everywhere (final name, decided for rc2; rc1 was VeloPanel, renamed by the
> project owner; branding centralised for a cheap rename — see README): LiraPanel Community / Pro /
> Enterprise editions, `lirapanel-agent`, `lirapanel/` monorepo, installer
> at `get.lirapanel.com` (placeholder domain, to confirm ownership).
> This document is the renamed, canonical PRD for the project.

- **Product:** LiraPanel
- **Category:** Open-source Hosting Control Panel & Infrastructure Management Platform
- **Type:** Multi-server, multi-tenant
- **Audience:** Hosting providers, developers, agencies, VPS providers, resellers, enterprise infrastructure teams
- **Architecture:** Central Control Plane + Distributed Server Agents
- **Frontend:** React + TypeScript · **Backend/Agent:** Go
- **Database:** PostgreSQL · **Cache:** Redis · **Messaging:** NATS JetStream
- **License:** AGPL-3.0 (Community); trademarks separate; Pro/Enterprise as separate works

## 1. Product Vision
LiraPanel combines traditional hosting control panels with modern
application deployment and enterprise server management: shared/reseller
hosting, VPS + dedicated servers, WordPress/PHP/Node.js/Python apps,
Docker, email, DNS, multi-server infrastructure and hosting business
automation. Principles: one dashboard for many servers, lightweight
agents, secure remote management, modular architecture, API-first,
automated provisioning, strong customer isolation, open-source Community
edition, enterprise-grade security, no proprietary lock-in.

## 2. Editions
- **LiraPanel Community** — open source (AGPL-3.0): server/website/domain/
  DNS/PHP/database/email/SSL/file/FTP/SSH/backup/security/WordPress/app/
  Docker/API/CLI/multi-server/user/reseller/monitoring/plugins.
  Independently useful and fully functional.
- **LiraPanel Pro** — optional paid extensions: advanced automation,
  premium support, advanced WordPress toolkit/reporting/security/backup,
  commercial extensions, advanced reseller branding.
- **LiraPanel Enterprise** — SSO, advanced RBAC, multi-region
  orchestration, HA, audit/compliance, cluster management, SLA support.

## 3. System Architecture
Central control plane (auth, organizations, server registry, agent
communication, provisioning, DNS, SSL, databases, users/resellers,
monitoring, jobs, API, notifications, audit) + a lightweight
`lirapanel-agent` per managed server (typed jobs only, no unrestricted
shell, command registry with strict validation). Communication: HTTPS,
mutual TLS, outbound agent connections, short-lived tokens, signed jobs,
acknowledgements, retry with backoff, heartbeat, certificate rotation,
replay protection. No inbound public SSH required. See ARCHITECTURE.md.

## 4. Technology Stack
React, TypeScript, Vite, Tailwind CSS, shadcn/ui, TanStack Query, React
Router, React Hook Form, Zod, Recharts, Monaco Editor. Go REST/WebSocket,
OpenAPI 3.1, structured logging, background jobs. PostgreSQL, Redis, NATS
JetStream, S3-compatible backup storage. Nginx, Apache, OpenLiteSpeed,
PHP-FPM, MariaDB, PowerDNS, Postfix, Dovecot, Rspamd, Roundcube, Docker,
Restic, Prometheus, Grafana, Loki, ModSecurity, Fail2ban. Agent: Go +
systemd + OS adapters.

## 5. Functional Modules (31)
| # | Module | Status |
|---|--------|--------|
| 01 | Server Management | Planned — M2 |
| 02 | Website Management | Planned — M3 |
| 03 | Web Server Management | Planned — M3 |
| 04 | PHP Management | Planned — M3 |
| 05 | Database Management | Planned — M3 |
| 06 | Email Management | Planned — M4 |
| 07 | DNS Management | Planned — M3 |
| 08 | SSL Management | Planned — M3 |
| 09 | File Management | Planned — M3 |
| 10 | FTP and SSH | Planned — M3 |
| 11 | Backup and Recovery | Planned — M4 |
| 12 | WordPress Toolkit | Planned — M5 |
| 13 | Application Marketplace | Planned — M5 |
| 14 | Modern Application Hosting | Planned — M5 |
| 15 | Docker Management | Planned — M5 |
| 16 | Git and Deployment | Planned — M5 |
| 17 | Cron and Background Jobs | Planned — M5 |
| 18 | Resource Management | Planned — M6 |
| 19 | Cache and CDN | Planned — M6 |
| 20 | Security Center | Planned — M6 |
| 21 | Monitoring | Planned — M6 |
| 22 | Reseller Hosting | Planned — M4 |
| 23 | User Management | Planned — M4 (RBAC core in M1) |
| 24 | API and Automation | Planned — M1 core, SDKs M6 |
| 25 | Cloud Integrations | Planned — M6 |
| 26 | Billing Integration | Planned — M6 |
| 27 | Support System | Planned — M6 |
| 28 | Branding | Planned — M4 |
| 29 | Plugin Marketplace | Planned — M6 |
| 30 | AI Assistant | Planned — M6+ |
| 31 | Enterprise Infrastructure | Planned — M6/M7 |

(Full per-module feature lists are tracked in the project issue tracker
against these module numbers; summaries live in ROADMAP.md.)

## 6. Database Architecture
PostgreSQL authoritative store; organization/ownership boundaries on every
customer record. Table groups: Identity, Infrastructure, Hosting,
Database, Email, DNS/SSL, Files/Applications, Containers, Backup,
Monitoring, Automation, Security, Extensions, Commercial Integrations —
implemented in `database/migrations/0001_init.sql`. Rules: organization_id
on tenant entities, UUID PKs, timestamps, FKs, indexes, soft deletion,
Row Level Security, no plaintext secrets, encrypted secret storage,
append-only audit logs, migrations, transactions for provisioning.

## 7. API Specification
Base `/api/v1`, bearer-token auth. Resource groups: auth, organizations,
servers (+install/reboot/maintenance/metrics/services/agent certificate
rotation), websites (+suspend/activate/clone/backup/restore), domains,
SSL, databases, email, DNS, backups, Docker, monitoring, jobs.
Standards: JSON, OpenAPI (`docs/openapi.yaml`), consistent errors,
pagination/filtering/sorting, rate limiting, request IDs, idempotency keys
for provisioning, versioned APIs, webhook signatures, audit events.
Long operations return a job ID.

## 8. Security Architecture
Argon2id, MFA/TOTP/WebAuthn/passkeys, secure sessions, refresh rotation,
brute-force protection. RBAC + fine-grained permissions + organization/
server/website boundaries + API scopes. Agent: mTLS, per-agent identity,
certificate rotation, signed jobs, replay prevention, command allowlists,
strict validation, restricted filesystem, audited privileged operations.
App: CSRF/XSS/SQLi/SSRF protection, secure headers/CSP, rate limiting,
upload validation, path-traversal protection, secret encryption,
dependency scanning. **Critical rule: never arbitrary root commands from
the API or customer UI.**

## 9. Installation
Official installer (`apps/installer/install.sh`): download, review, then
run — never blind curl-pipe. Detects OS, verifies support/resources/
network, installs dependencies, configures PostgreSQL/Redis/NATS/API/
frontend/reverse proxy, generates credentials, initializes DB, systemd
units, firewall, health checks, prints dashboard URL. Modes:
control-plane, agent, all-in-one, development. Installer host
`get.lirapanel.com` is a placeholder until the domain is confirmed.

## 10. Operating Systems
Ubuntu 24.04 LTS, Debian 12/13, AlmaLinux 9/10, Rocky Linux 9/10, via
OS-specific adapters (package managers, services, firewalls, layouts differ).

## 11. Repository Structure
Monorepo `lirapanel/` with apps (web/api/installer/cli/documentation),
agents (lirapanel-agent, metrics-agent, backup-worker), services,
packages (ui, sdk-go/php/python/node, api-types, shared-config), plugins
(official/community), infrastructure (docker/systemd/nginx/postgres/
redis/nats/monitoring), database (migrations/seeds/schema), tests
(unit/integration/e2e/security/performance), scripts, .github, Makefile,
README/CONTRIBUTING/SECURITY/LICENSE/CODE_OF_CONDUCT/CHANGELOG.

## 12. UI/UX
Premium commercial-panel look. Navigation: Overview, Servers, Websites,
Domains, DNS, Email, Databases, Applications, WordPress, Docker, Backups,
Security, Monitoring, Users, Resellers, Marketplace, API, Settings.
Dashboard: server/website/domain/database/email counts, CPU/RAM/storage/
bandwidth, security alerts, recent activity, background jobs, server
health. Dark/light, responsive, global search, command palette, custom
widgets, real-time updates, charts, keyboard shortcuts, accessibility,
multi-language.

## 13. Testing & QA
Unit tests per module; integration (PostgreSQL/Redis/NATS/agent/SSL/DNS/
database/website/backup-restore); end-to-end hosting workflows; security
tests (auth, authorization, tenant isolation, API abuse, agent privilege,
file permissions, SSRF, path traversal, dependency scans); performance
tests (concurrency, large inventories, monitoring ingestion, job
throughput, agent reconnection, query performance).

## 14. Roadmap
Seven milestones: 1 Foundation, 2 Infrastructure Core, 3 Hosting Core,
4 Hosting Business, 5 Developer Platform, 6 Advanced Platform,
7 Production Release. Detail in ROADMAP.md.

## 15. Release Acceptance Criteria
Not production-ready until: install works on every supported OS;
multi-server registration; authenticated encrypted agent communication;
automatic website provisioning; reliable DNS/SSL; database + email
provisioning; tested customer isolation; tested backup/restore; safe
recovery from failed provisioning; config validation before apply;
complete API docs; passing security tests; documented upgrade/rollback;
working monitoring/alerting; audit logs for sensitive operations;
documented disaster recovery; automated tests or documented verification
for every advertised feature.

## 16. Performance Targets
Central server recommended 4 vCPU / 16 GB / 160 GB NVMe; minimum
2 vCPU / 4 GB / 40 GB. Managed node recommended 8 vCPU / 16 GB /
250 GB NVMe. Planning targets, not universal requirements.

## 17. Open Source Governance
Public GitHub repo, semantic versioning, signed releases, protected main,
required reviews, automated CI, security disclosure + vulnerability
response, contributor guidelines, roadmap discussions, public issues,
release notes, community docs. **License: AGPL-3.0** (chosen 2026-12-15
for stronger source-sharing protection over Apache-2.0). Trademarks and
branding policy stay separate from the software license.

## 18. Success Metrics
Install/registration/provisioning/SSL/backup/restore success rates, agent
uptime, API response time, job latency, resource consumption, upgrade
success, security incidents, contributors, GitHub adoption, active
managed servers.

## 19. Positioning
Not merely another hosting control panel:
**LiraPanel — The Open-Source Hosting & Infrastructure Platform.**
Manage every server from one dashboard; host traditional websites and
modern applications; automate hosting operations; manage customers and
resellers; secure and monitor infrastructure; expand from one server to
many; keep infrastructure under your control.
