<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Upgrade VeloPanel v0.9.0 → v1.0.0-rc1

Test VPS only. v1.0.0-rc1 is a **release candidate**, **not** a
production release: it is the first build meant to be proven end to
end on a real test VPS (see `docs/PRD-COVERAGE.md` for the honest
module-by-module status). Do not upgrade a server that hosts real
clients. Your websites, accounts, mailboxes, apps, plugins, state and
secrets are preserved by the upgrade. "VeloPanel" is the working name
(final name TBD); Community edition is AGPL-3.0-only.

What rc1 changes (fixes, not new modules):

- **SSO callback verifies the id-token against the provider JWKS**
  (signature + issuer/audience/expiry) during login, instead of
  relying on the userinfo response alone. The
  `POST /api/v1/sso/verify-id-token` endpoint from v0.9.0 stays.
  Still keep admin password login working — test SSO with your real
  IdP before trusting it.
- **Remote `website.create` finishes the job**: the agent now enables
  the vhost, reloads nginx and creates the PHP-FPM pool on the remote
  server, instead of leaving a docroot + disabled vhost behind.
- **FastCGI cache include persists**: regenerating a website vhost no
  longer silently drops the FastCGI cache include for sites that have
  the cache toggle on.
- **Queue workers**: `/api/v1/workers` endpoints for background queue
  workers alongside Node/Python apps.
- **Ruby / Go / Bun app presets** join Node/Python in Modern
  Application Hosting (same validated-preset, no-free-shell model).
- **MediaWiki + OpenCart marketplace recipes** (download + database +
  config, like the existing WordPress/Joomla/Matomo recipes).
- **Acceptance test + coverage audit**: `scripts/acceptance-test.sh`
  (run it after upgrading, send the log back) and
  `docs/PRD-COVERAGE.md` (31 modules + 18 acceptance criteria, honest
  Done/Partial/Later).

None of the rc1 fixes have live-VPS proof yet — your upgrade + test
run is that proof. That is the point of an rc.

## Before you start: back up

The installer backs up state/env/`secret.key`/certs automatically
(and `pg_dump`s the state database if PostgreSQL is already in use),
but take your own copy first so rollback does not depend on one disk:

```bash
ssh root@YOUR_VPS_IP
mkdir -p /root/velopanel-backup-v0.9
cp -a /var/lib/velopanel/state.json /root/velopanel-backup-v0.9/
cp -a /var/lib/velopanel/secret.key /root/velopanel-backup-v0.9/    # private, 0600
cp -a /etc/velopanel/velopanel.env  /root/velopanel-backup-v0.9/    # private, 0600
cp -a /etc/velopanel/certs          /root/velopanel-backup-v0.9/ 2>/dev/null || true
chmod 700 /root/velopanel-backup-v0.9
# Only if you already use the PostgreSQL store:
# sudo -u postgres pg_dump velopanel > /root/velopanel-backup-v0.9/velopanel-pg.sql
# Optional: website files + MariaDB dump
# tar czf /root/velopanel-backup-v0.9/websites.tar.gz /var/www
# mysqldump --all-databases > /root/velopanel-backup-v0.9/all-databases.sql
```

Never share `secret.key`, `velopanel.env`, the agent token, the mTLS
CA key (`/etc/velopanel/certs/ca.key`) or a `pg_dump` with anyone.
Without `secret.key`, panel-encrypted secrets (gateway/AI/cloud/SSO
keys, job secrets) cannot be decrypted; without the CA key, enrolled
agents cannot be re-issued certificates from the same CA.

## Upgrade steps

```bash
# 1. Upload + unzip the new release next to the old one
scp velopanel-v1.0.0-rc1-vps-test.zip root@YOUR_VPS_IP:/root/
ssh root@YOUR_VPS_IP
cd /root && unzip velopanel-v1.0.0-rc1-vps-test.zip && cd velopanel-v1.0.0-rc1

# 2. Preview, then upgrade with the SAME flags you installed with
sudo bash install.sh --dry-run
sudo bash install.sh            # + your original flags, e.g. --with-docker
```

Use the same feature flags as your v0.9.0 install (docker, dns,
postgres, mtls, php versions, etc.). Omitting an opt-in flag does not
uninstall or disable a configured feature, but passing your original
flags keeps the installer's picture of the box exact. Dry-run prints
every step and never prints a generated password; read it before the
real run. There are no new required flags in rc1, and no database
migration to run by hand — if you use the PostgreSQL store, the API
applies its store migration on first start as before.

## What the installer preserves

- Detects the existing install (`/var/lib/velopanel/state.json` /
  `/etc/velopanel`) and **backs up first**, before changing anything
  (timestamped `.bak-…`, 0600/0700): `state.json`,
  `/etc/velopanel/velopanel.env`, `secret.key`, and
  `/etc/velopanel/certs` if present. If the PostgreSQL store is
  configured, it also `pg_dump`s to
  `/var/lib/velopanel/velopanel-pg-pre-upgrade-<timestamp>.sql`.
- Does **not** regenerate the admin password; does not delete
  websites, accounts, databases, mailboxes, DNS zones, FTP configs,
  apps, plugins, certificates or keys.
- Preserves every existing env value — including `DATABASE_URL`,
  mTLS vars (`VELO_MTLS_ENABLED`/`VELO_MTLS_ADDR`/`VELO_TLS_CERT`/
  `VELO_TLS_KEY`/`VELO_CA_CERT`), custom `VELO_*` paths and any other
  custom `KEY=value` lines. **Never overwrites an existing CA**; a
  partial CA stops the installer instead of overwriting either file.
- Replaces panel binaries + web UI and restarts panel services.
  rc1 state additions (queue workers, new app presets, marketplace
  recipes) are additive: a v0.9.0 state file loads unchanged with
  safe defaults, and existing websites/apps keep running as before.
- Existing websites keep their vhosts; the FastCGI-cache fix only
  matters the next time a cached site's vhost is regenerated (the
  include now survives instead of dropping).

## After upgrade: verify

```bash
# 1. Version + health (should report 1.0.0-rc1)
curl -s http://127.0.0.1:8080/health; echo

# 2. Acceptance test — read-only first, then the full create/cleanup run
cd /root/velopanel-v1.0.0-rc1
bash scripts/acceptance-test.sh
bash scripts/acceptance-test.sh --create-test-records
```

Then hard-refresh the panel (Ctrl+Shift+R), confirm the version shows
v1.0.0-rc1 (footer/sidebar and System → Versions), log in with your
existing password, check an existing website still loads, and run the
checklist in `docs/INSTALL-VPS.md`. Send back the acceptance log file
(`velopanel-acceptance-*.log` — it contains no passwords/tokens) plus
any FAIL lines exactly as printed. The acceptance script creates its
test records under `accept-test.example.com` and deletes them again
unless you pass `--keep`; it never requests a real SSL certificate
unless you pass `--ssl-domain`.

Things worth a manual look after this specific upgrade:

- A website with the FastCGI cache toggle on: edit/regenerate it and
  confirm the cache include is still in
  `/etc/nginx/sites-available/velopanel-<domain>.conf`.
- If you use SSO: one full login through your IdP (callback JWKS
  verification is new). If it fails, password login still works —
  report the exact error.
- If you have a remote agent: queue a `website.create` job and confirm
  the site actually serves (vhost enabled + nginx reloaded + PHP pool)
  on the remote box, not just that files exist.

## Honest limits of rc1

- **Release candidate, test VPS only.** Not production-ready; the
  PRD acceptance criteria are 1 Met / 16 Partial / 1 Not yet
  (`docs/PRD-COVERAGE.md`). No real clients, no live domains you care
  about.
- The rc1 fixes (SSO callback JWKS, remote website enable/reload,
  FastCGI persistence, workers, Ruby/Go/Bun presets,
  MediaWiki/OpenCart recipes) are code-complete and unit/stub-tested,
  but **not live-proven** until this test run.
- Everything from v0.9.0's honest limits still applies: API runs as
  root, panel HTTP until domain+SSL, JSON/JSONB state store (not the
  normalized PRD schema), NATS not wired, Ubuntu 24.04 only, billing
  makes no live gateway charges, email needs PTR/port 25/DNS.

## Rollback

1. Reinstall the v0.9.0 package the same way
   (`cd velopanel-v0.9.0 && sudo bash install.sh` with your original
   flags). rc1 state additions are additive, so v0.9.0 should load
   the state and ignore new fields (workers/new presets simply stop
   being manageable until you upgrade again; app systemd units keep
   running). Note: websites created remotely with the rc1 agent flow
   keep serving — rollback does not un-enable their vhosts.
2. If state was damaged, restore your backup first, then reinstall:

   ```bash
   systemctl stop velopanel-api velopanel-agent
   cp -a /root/velopanel-backup-v0.9/state.json /var/lib/velopanel/state.json
   cp -a /root/velopanel-backup-v0.9/secret.key /var/lib/velopanel/secret.key
   cp -a /root/velopanel-backup-v0.9/velopanel.env /etc/velopanel/velopanel.env
   cp -a /root/velopanel-backup-v0.9/certs /etc/velopanel/certs 2>/dev/null || true
   chmod 600 /var/lib/velopanel/state.json /var/lib/velopanel/secret.key /etc/velopanel/velopanel.env
   systemctl start velopanel-api velopanel-agent
   ```

   Restore `state.json` and `secret.key` **together**. If you use
   PostgreSQL, restore the `pg_dump` as in `docs/POSTGRES-STORE.md`
   instead of guessing which store is current.
3. PostgreSQL and certificates are not removed by rollback; they are
   harmless while disabled. The uninstaller never drops the
   `velopanel` database; `--purge` removes `/etc/velopanel` including
   certs — back up the CA first.
