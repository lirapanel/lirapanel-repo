<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Upgrade VeloPanel v1.0.0-rc1 → LiraPanel v1.0.0-rc2

Test VPS only. v1.0.0-rc2 is a **release candidate**, **not** a
production release. rc2 is the rename release: **LiraPanel is the
final name** (rc1 was VeloPanel), plus security hardening, a new
dashboard/Service Monitor/Docker Compose stacks UI with backend, and
richer metrics. License: AGPL-3.0-only.

## What changes

- Binaries `lirapanel-api`, `lirapanel-agent`, `lirapanel` (CLI);
  systemd units `lirapanel-api.service`, `lirapanel-agent.service`.
- Paths `/opt/lirapanel`, `/etc/lirapanel`
  (`/etc/lirapanel/lirapanel.env`), `/var/lib/lirapanel`
  (state, `secret.key`, backups, plugins, `docker-stacks/`).
- Env vars `LIRA_*` / `LIRAPANEL_*` are primary. **rc1 `VELO_*` /
  `VELOPANEL_*` values still work** as a fallback everywhere
  (API, agent, CLI), so custom env files do not break.
- New API tokens use `lpat_`; existing `vpat_` tokens keep working.
  New enrollment tokens use `le_`; existing ones keep verifying.
  Plugins signed with the rc1 tag still verify.
- PostgreSQL: your existing database/role and `DATABASE_URL` are
  preserved exactly (never renamed). On first rc2 start the API
  renames the tables inside it (`velopanel_state` →
  `lirapanel_state`, same for audit) via store migration 3. Fresh
  `--with-postgres` installs create database/role `lirapanel`.
- Security fixes: SSRF guard on webhooks/uptime/cloud/AI/SSO URLs
  (metadata/private blocked, see `docs/SECURITY-HARDENING.md`),
  login timing equalisation, CORS default-deny (set
  `LIRA_CORS_ORIGINS` if you relied on wildcard CORS — you should
  not have), `X-Forwarded-For` only trusted with
  `LIRA_TRUST_PROXY=1` (installer sets it; panel nginx overwrites
  the header), file-manager/restore symlink confinement, tighter
  API-token scopes, password minimum 12 for new/changed passwords.
- Docker Compose stacks API + UI (`GET/POST /api/v1/docker/stacks`,
  `.../from-git`, start/stop/restart/remove) and Service Monitor
  metrics (network throughput, disk I/O, HTTP status counts from
  nginx logs, per-runtime stats). `--with-docker` now also installs
  `docker-compose-v2`.

## How the installer migrates you

Run the rc2 installer from the extracted release folder, same flags
as your rc1 install:

```bash
unzip lirapanel-v1.0.0-rc2-vps-test.zip
cd lirapanel-v1.0.0-rc2
sudo bash install.sh --dry-run   # preview; changes nothing
sudo bash install.sh --with-docker --with-node --with-redis \
  --with-rclone --with-webmail --with-php84   # your rc1 flags
```

If rc1 state/config exists and no rc2 state does, the installer:

1. **Backs up first**: copies `/var/lib/velopanel` and
   `/etc/velopanel` to
   `/var/lib/lirapanel-migration-backup-<timestamp>/` (0700).
2. Stops/disables `velopanel-api` / `velopanel-agent`.
3. **Copies** (never moves/deletes) state and config to
   `/var/lib/lirapanel` and `/etc/lirapanel` — `state.json`
   (admin password unchanged), `secret.key`, backups, plugins,
   agent token and mTLS certificates all carry over, permissions
   re-tightened (0600 files, 0700 cert dir).
4. Renames `velopanel.env` → `lirapanel.env`, rewriting `VELO_*` →
   `LIRA_*` keys and `/opt|/etc|/var/lib/velopanel` paths.
   `DATABASE_URL` is preserved byte-for-byte. Data paths (mailboxes
   `/var/mail/velopanel`, zones, apps) are **not** moved — existing
   data stays where rc1 put it and env values keep pointing there.
5. Renames generated `velopanel-*` nginx vhosts, PHP-FPM pools and
   the cron file to `lirapanel-*` so regeneration cannot duplicate
   `server_name`/pool definitions.
6. Keeps the old directories (`/opt/velopanel`, `/etc/velopanel`,
   `/var/lib/velopanel`) untouched for rollback.

If both rc1 and rc2 configs already exist, the installer uses the
rc2 paths and does not overwrite them.

## Verify after upgrading

- Panel loads on `http://YOUR_VPS_IP:8080`, version shows
  **1.0.0-rc2**, your rc1 admin password still logs in.
- `systemctl status lirapanel-api lirapanel-agent` — both active;
  old `velopanel-*` units stopped/disabled.
- Websites, mailboxes, databases, DNS zones and backups are listed;
  one test site loads; `nginx -t` passes.
- If you use PostgreSQL: panel works after restart (table rename
  migration ran); if mTLS: an enrolled agent still connects
  (certificates were copied, CA unchanged).
- Run `bash scripts/acceptance-test.sh --create-test-records` and
  keep the log. Check Docker stacks page if you use `--with-docker`
  (`docker compose version` must work).

## Rollback

Stop rc2 (`systemctl stop lirapanel-api lirapanel-agent`), restore
from `/var/lib/lirapanel-migration-backup-<timestamp>/` or simply
re-enable the rc1 units from the untouched old directories
(`systemctl enable --now velopanel-api velopanel-agent`) with the
rc1 binaries in `/opt/velopanel`. Note: if rc2 already renamed the
PostgreSQL tables, rc1 code will not find `velopanel_state` — restore
the pre-upgrade `pg_dump` the installer took
(`/var/lib/lirapanel/lirapanel-pg-pre-upgrade-*.sql`) before rolling
back a PostgreSQL install. Delete the old directories and migration
backup only after rc2 has run cleanly for a while.

## Honest limits

rc2 is stub/unit-tested (API/agent test suites, stub-docker stack
tests, installer `--dry-run` + `bash -n`); the rc1→rc2 migration,
Docker stacks against a real daemon, metrics on a loaded server and
the PostgreSQL table rename have **no live-VPS proof yet** — your
test-VPS upgrade is that proof. API still runs as root; panel HTTP
:8080 until domain + SSL; Community edition only; Ubuntu 24.04 is
the only tested path. See `docs/SECURITY-HARDENING.md` and
`docs/PRD-COVERAGE.md`.
