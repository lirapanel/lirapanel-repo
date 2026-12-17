<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Upgrade VeloPanel v0.8.0 → v0.9.0

Test VPS only. v0.9.0 is **not** a production release and is not yet
live-proven on a real VPS — in particular there is **no live
PostgreSQL or mTLS-VPS proof** from the build environment yet; your
test run (checklist tests 75–86) is that proof. Your websites,
accounts, mailboxes, apps, plugins, state and secrets are preserved
by the upgrade. "VeloPanel" is the working name (final name TBD);
Community edition is AGPL-3.0-only.

New in v0.9.0:

- **Enforced mTLS for remote agents** (opt-in `--with-mtls`): separate
  `:8443` listener, client certificate required, CN must match the
  registered server, serial revocation and rotation. See
  `docs/MTLS-REMOTE-AGENTS.md`.
- **PostgreSQL JSONB state store** (opt-in `--with-postgres`):
  `DATABASE_URL` in the 0600 env file, API-run migration on first
  start, JSON file remains the default and the manual fallback. See
  `docs/POSTGRES-STORE.md`.
- **SSO JWKS id-token verification** (`POST /api/v1/sso/verify-id-token`):
  signature verified against the provider's JWKS plus issuer/audience/
  expiry checks. Keep admin password login working — SSO is still not
  your only way in.
- **Plugin signing**: publisher keys, signing settings (require signed
  plugins), keypair generation and manifest signing; unsigned plugins
  are blocked when signing is required.
- **Rate limits + security headers/CSP** on the panel/API (429 with
  honest errors), **versions page** (`GET /api/v1/system/versions`),
  **manual update check** (`POST /api/v1/system/update-check` — checks
  only, never auto-installs), and **encrypted config export/import**
  (passphrase-protected; lose the passphrase, lose the export).

## Before you start: back up

The installer backs up state/env/`secret.key`/certs automatically
(and `pg_dump`s the state database if PostgreSQL is already in use),
but take your own copy first so rollback does not depend on one disk:

```bash
ssh root@YOUR_VPS_IP
mkdir -p /root/velopanel-backup-v0.8
cp -a /var/lib/velopanel/state.json /root/velopanel-backup-v0.8/
cp -a /var/lib/velopanel/secret.key /root/velopanel-backup-v0.8/    # private, 0600
cp -a /etc/velopanel/velopanel.env  /root/velopanel-backup-v0.8/    # private, 0600
cp -a /etc/velopanel/certs          /root/velopanel-backup-v0.8/ 2>/dev/null || true
chmod 700 /root/velopanel-backup-v0.8
# Only if you already use the PostgreSQL store:
# sudo -u postgres pg_dump velopanel > /root/velopanel-backup-v0.8/velopanel-pg.sql
# Optional: website files + MariaDB dump
# tar czf /root/velopanel-backup-v0.8/websites.tar.gz /var/www
# mysqldump --all-databases > /root/velopanel-backup-v0.8/all-databases.sql
```

Never share `secret.key`, `velopanel.env`, the agent token, the mTLS
CA key (`/etc/velopanel/certs/ca.key`) or a `pg_dump` with anyone.
Without `secret.key`, panel-encrypted secrets (gateway/AI/cloud/SSO
keys, job secrets) cannot be decrypted; without the CA key, enrolled
agents cannot be re-issued certificates from the same CA.

## Upgrade steps

```bash
# 1. Upload + unzip the new release next to the old one
scp velopanel-v0.9.0-vps-test.zip root@YOUR_VPS_IP:/root/
ssh root@YOUR_VPS_IP
cd /root && unzip velopanel-v0.9.0-vps-test.zip && cd velopanel-v0.9.0

# 2. Preview, then upgrade (same flags you installed with, plus any
#    new opt-ins you actually want)
sudo bash install.sh --dry-run
sudo bash install.sh
# optional new extras, only if you want them:
# sudo bash install.sh --with-postgres            # PostgreSQL JSONB store
# sudo bash install.sh --with-mtls                # enforced agent mTLS :8443
# sudo bash install.sh --with-postgres --with-mtls
```

Dry-run prints every step and **never prints a generated password**
(the PostgreSQL password exists only inside `DATABASE_URL` in the
0600 env file). Read the dry-run output before the real run.

## What the installer does on upgrade

- Detects the existing install (`/var/lib/velopanel/state.json` /
  `/etc/velopanel`).
- Backs up first, before changing anything (timestamped `.bak-…`,
  0600/0700): `state.json`, `/etc/velopanel/velopanel.env`,
  `secret.key`, and `/etc/velopanel/certs` if present. If the
  PostgreSQL store is already configured locally, it also `pg_dump`s
  to `/var/lib/velopanel/velopanel-pg-pre-upgrade-<timestamp>.sql`.
- Does **not** regenerate the admin password; does not delete
  websites, accounts, databases, mailboxes, DNS zones, FTP configs,
  apps, plugins, certificates or keys.
- Preserves every existing env value — including `DATABASE_URL`,
  `VELO_MTLS_ENABLED`/`VELO_MTLS_ADDR`/`VELO_TLS_CERT`/`VELO_TLS_KEY`/
  `VELO_CA_CERT`, custom `VELO_*` paths, and any other custom
  `KEY=value` lines — and adds the new v0.9.0 vars with safe defaults
  (`VELO_MTLS_ENABLED=0` unless mTLS was already on or `--with-mtls`
  is given; no `DATABASE_URL` unless PostgreSQL was already on or
  `--with-postgres` is given).
- **Omitting `--with-postgres` / `--with-mtls` does not disable** a
  store/listener that is already configured. Explicit
  `--no-postgres` / `--no-mtls` disables without deleting the
  database or certificates.
- **Never overwrites an existing CA.** With `--with-mtls`, a CA +
  server certificate are generated in `/etc/velopanel/certs` only if
  absent. A partial CA (only `ca.crt` or only `ca.key`) stops the
  installer with instructions instead of overwriting either file.
- Replaces panel binaries + web UI and restarts panel services. On
  first start with `DATABASE_URL` set, the API runs its store
  migration; with mTLS enabled it binds the separate `:8443`
  listener (UFW `8443/tcp` opened; PostgreSQL `5432` never opened).
- New v0.9.0 state (revoked certificate serials, plugin publishers/
  signing settings, rate-limit counters) is additive: a v0.8.0 state
  file loads unchanged with safe defaults (no revocations, signing
  not required until you enable it, SSO unchanged).

## New flags — read before using

- `--with-postgres`: installs Ubuntu `postgresql`, creates
  role/database `velopanel` on `127.0.0.1:5432` with a generated
  password stored only in `/etc/velopanel/velopanel.env` (0600) inside
  `DATABASE_URL` — never printed, not in dry-run, not in the install
  log. Store v1 is a single-row JSONB mirror of state (whole-document
  writes, single-writer assumption — see `docs/POSTGRES-STORE.md`).
  Falling back (`--no-postgres`) returns to the JSON file **as of the
  last JSON write**: changes made while PostgreSQL was active stay in
  PostgreSQL (split-brain warning in the store doc). Keep both stores
  and `pg_dump` backups until test 78 passes.
- `--with-mtls`: generates CA + server certificate in
  `/etc/velopanel/certs` (openssl, EC P-256) only if absent, sets
  `VELO_MTLS_ENABLED=1`, `VELO_MTLS_ADDR=:8443`, `VELO_TLS_CERT`,
  `VELO_TLS_KEY`, `VELO_CA_CERT`, opens `8443/tcp` in UFW, and prints
  agent enrollment steps. Agents then need a client certificate
  signed by that CA whose **CN matches the registered server**;
  no certificate / wrong CA / revoked serial / CN mismatch = handshake
  refused. Restrict 8443 to agent IPs in your provider firewall too.
  Enrollment token + job HMAC still apply (defence in depth). Full
  guide, revocation and rotation: `docs/MTLS-REMOTE-AGENTS.md`.

## Honest limits of the new features

- **No live proof yet.** mTLS enforcement and the PostgreSQL store
  have not passed a real-VPS run in this build; checklist tests
  75–78 are exactly that proof. Test VPS only, no real clients.
- **SSO JWKS verification** checks the id-token signature/claims; it
  does not make SSO a sole login method. Keep password login, test
  with your real IdP, and never send anyone the client secret.
- **Plugin signing** proves a manifest was signed by a publisher key
  you trusted; it does not make a plugin safe. Only trust publishers
  you know, and note a generated private key is shown once — losing
  it means generating a new publisher keypair.
- **Rate limits** can lock out legitimate bursts (429): wait and
  retry; report false positives with the exact message. **CSP/
  security headers** can break embedded/plugin content that relied on
  inline scripts — report breakage, do not disable blindly.
- **Update check is manual and check-only**: it reports whether a
  newer release exists; it never downloads or installs anything.
  Upgrading stays the zip + `install.sh` flow above.
- **Config export is encrypted with your passphrase** (export/import
  endpoints). There is no recovery if you forget it, and an export
  contains secrets — store it like `secret.key`, never share it.

## After upgrade

Hard-refresh the panel (Ctrl+Shift+R), confirm the version shows
v0.9.0 (footer/sidebar and System → Versions), log in with your
existing password, check an existing website still loads, then run
checklist tests **75–86** in `docs/INSTALL-VPS.md` (mTLS handshake/
revoke/rotate, PostgreSQL restart persistence, SSO JWKS, plugin
signing + unsigned block, rate limit 429, security headers, versions
page, update check, config export/import). Mark tests for features
you did not enable as N/A with the flag you omitted.

## Rollback

1. Reinstall the v0.8.0 package the same way
   (`cd velopanel-v0.8.0 && sudo bash install.sh` with your original
   flags). v0.9.0 state additions are additive, so v0.8.0 should load
   the JSON state and ignore new fields. Note: v0.8.0 has no
   PostgreSQL store or mTLS listener — if you enabled either, first
   run the v0.9.0 installer with `--no-postgres --no-mtls` (data and
   certs are kept), and accept the JSON split-brain warning above.
2. If state was damaged, restore your backup first, then reinstall:

   ```bash
   systemctl stop velopanel-api velopanel-agent
   cp -a /root/velopanel-backup-v0.8/state.json /var/lib/velopanel/state.json
   cp -a /root/velopanel-backup-v0.8/secret.key /var/lib/velopanel/secret.key
   cp -a /root/velopanel-backup-v0.8/velopanel.env /etc/velopanel/velopanel.env
   cp -a /root/velopanel-backup-v0.8/certs /etc/velopanel/certs 2>/dev/null || true
   chmod 600 /var/lib/velopanel/state.json /var/lib/velopanel/secret.key /etc/velopanel/velopanel.env
   systemctl start velopanel-api velopanel-agent
   ```

   Restore `state.json` and `secret.key` **together**. If you used
   PostgreSQL, restore the `pg_dump` as in `docs/POSTGRES-STORE.md`
   instead of (not as well as) guessing which store is current.
3. PostgreSQL and certificates installed by the new flags are not
   removed by rollback; they are harmless while disabled. The
   uninstaller never drops the `velopanel` database; `--purge`
   removes `/etc/velopanel` including certs — back up the CA first.
