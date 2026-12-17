<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# PostgreSQL state store (v0.9.0, opt-in)

LiraPanel v0.9.0 can store panel state in PostgreSQL instead of the
JSON file. It is **opt-in** (`--with-postgres`); without it, nothing
changes and state stays in `/var/lib/lirapanel/state.json`.

> **Honest status:** this design is new in v0.9.0 and has **not** had a
> live PostgreSQL / real-VPS proof in this build environment. Treat it
> as a test-VPS feature: enable it on a throwaway VPS, run checklist
> test 78 in `docs/INSTALL-VPS.md` (restart persistence), and keep
> backups before trusting it with anything you cannot recreate.
> LiraPanel is not production-ready yet. "LiraPanel" is the working
> name; Community edition is AGPL-3.0-only.

## Design: JSONB state v1 (and its limits)

Store v1 is deliberately simple — it is a **single-row JSONB mirror of
the existing state document**, not a normalized relational schema:

```sql
CREATE TABLE lirapanel_state (
    id             SMALLINT PRIMARY KEY CHECK (id = 1),
    schema_version INTEGER  NOT NULL DEFAULT 1,
    state          JSONB    NOT NULL DEFAULT '{}'::jsonb,
    revision       BIGINT   NOT NULL DEFAULT 0,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE lirapanel_schema_migrations (
    version    TEXT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

(Reference copy: `database/migrations/0002_lirapanel_state_jsonb.sql`.
rc2 rename: an rc1 database keeps its name/role and `DATABASE_URL`
exactly; on first rc2 start, store migration 3 renames the tables
inside it (`velopanel_state` → `lirapanel_state`, `velopanel_audit`
→ `lirapanel_audit`). Fresh installs create `lirapanel` directly.
The API applies the equivalent migration itself on first start when
`DATABASE_URL` is set — you do not run SQL by hand. The older
`database/migrations/0001_init.sql` is the PRD's normalized
multi-server schema for the roadmap; store v1 does **not** apply it.)

What this buys you over the JSON file:

- Transactional, atomic state writes with a `revision` counter
  (optimistic concurrency: a stale writer can be detected instead of
  silently overwriting).
- State survives in a real database you can back up with `pg_dump`,
  inspect with `psql`, and later migrate to normalized tables.
- A first step toward multi-instance control planes.

Honest limits of v1:

- **Still one document.** Every write rewrites the whole JSONB state;
  there are no per-table queries, no row-level tenancy, no indexes
  that help panel queries. Large installs will feel this.
- **Single writer assumption.** One API instance should write state.
  The revision check detects conflicts; it does not make concurrent
  multi-instance writes safe or merged.
- **No automatic JSON → PostgreSQL data import promise beyond first
  start:** on first start with an empty database the API seeds the
  store (from the existing state document when present). Verify your
  accounts/websites are all there after switching (checklist test 78)
  before deleting anything. Keep the old `state.json` — it is your
  fallback snapshot.
- Secrets inside state remain encrypted with
  `/var/lib/lirapanel/secret.key` exactly as with the JSON store.
  PostgreSQL does not replace that key: back up **both**.

## Enabling it

Fresh install or upgrade, same flag:

```bash
curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --dry-run --with-postgres   # preview, no password printed
curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-postgres
```

The installer:

1. Adds the Ubuntu `postgresql` package (no third-party repo).
2. Starts/enables PostgreSQL (Ubuntu default: listens on
   `127.0.0.1:5432` only; **port 5432 is never opened in UFW**).
3. Creates role + database `lirapanel` (idempotent) with a generated
   32-character password. The password is passed to `psql` via stdin
   SQL only — never in argv, never printed, never in the install log.
4. Stores it only inside `DATABASE_URL` in
   `/etc/lirapanel/lirapanel.env` (mode `0600`):

   ```ini
   DATABASE_URL=postgres://lirapanel:<generated>@127.0.0.1:5432/lirapanel?sslmode=disable
   ```

   `sslmode=disable` is for the loopback connection only. If you point
   `DATABASE_URL` at a remote PostgreSQL yourself, use
   `sslmode=require` (or stricter) and your own credentials.
5. Restarts the API; **the API runs the store migration on first
   start** (creates `lirapanel_state` /
   `lirapanel_schema_migrations`, seeds state) and then reads/writes
   state from PostgreSQL.

Check it worked: panel **System → Store** (or
`GET /api/v1/system/store`) reports the active store type, database
name, schema version and revision — never the password or full
`DATABASE_URL`.

### Existing / custom DATABASE_URL

If `DATABASE_URL` already exists in the env file, the installer
**preserves it exactly and never prints it**. A local
`postgres://lirapanel:…@127.0.0.1:5432/lirapanel` URL (the shape the
installer itself writes) is re-applied to the local role so upgrades
keep working. Any other shape is treated as custom/external: local
role/database creation is skipped and reachability is your
responsibility. Omitting `--with-postgres` on a later upgrade does
**not** disable a configured store; only explicit `--no-postgres`
does.

## Fallback to the JSON store

```bash
curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --no-postgres
```

This removes `DATABASE_URL` from the env file and restarts the API on
the JSON file store. The PostgreSQL database is **kept**, untouched.

⚠️ **Split-brain warning:** while PostgreSQL was active, changes went
to PostgreSQL, not to `state.json`. Falling back therefore returns to
the state as of the last JSON write — accounts/websites created since
the switch will appear to vanish (they still exist in PostgreSQL).
There is no automatic PostgreSQL → JSON export in v0.9.0 and no
silent auto-fallback when PostgreSQL is unreachable: if
`DATABASE_URL` is set but the database is down, the API must fail
loudly rather than quietly write to JSON and diverge. Plan switches
deliberately, on a test VPS, with backups of both stores.

## Backup and restore

Back up state database + secret key + env together:

```bash
# Database (run as the postgres OS user; no password needed locally)
sudo -u postgres pg_dump lirapanel > /root/lirapanel-pg-$(date +%F).sql
chmod 600 /root/lirapanel-pg-*.sql

# The other two pieces that make the dump usable
cp -a /var/lib/lirapanel/secret.key /root/   # 0600, keep private
cp -a /etc/lirapanel/lirapanel.env  /root/   # 0600, contains DATABASE_URL
```

The installer also takes a pre-upgrade `pg_dump` to
`/var/lib/lirapanel/lirapanel-pg-pre-upgrade-<timestamp>.sql` (0600)
when upgrading an install that already uses the local database.

Restore (test VPS / disaster recovery):

```bash
systemctl stop lirapanel-api lirapanel-agent
sudo -u postgres psql -c "DROP DATABASE IF EXISTS lirapanel;"
sudo -u postgres psql -c "CREATE DATABASE lirapanel OWNER lirapanel;"
sudo -u postgres psql -d lirapanel < /root/lirapanel-pg-YYYY-MM-DD.sql
# restore secret.key + lirapanel.env from the same backup set, 0600
systemctl start lirapanel-api lirapanel-agent
```

Never share a dump, `secret.key`, or `lirapanel.env` in support
messages — together they contain your panel state and encrypted
secrets. The uninstaller never drops the `lirapanel` database, even
with `--purge`; remove it by hand only after a verified `pg_dump`.

## Troubleshooting

| Symptom | Check |
|---|---|
| API fails to start after `--with-postgres` | `systemctl status postgresql`; `journalctl -u lirapanel-api -n 100 --no-pager`; is `DATABASE_URL` present in the env file (do not paste it anywhere)? |
| `password authentication failed for user "lirapanel"` | Env file and role password diverged (hand-edited env?). Re-run `curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-postgres` — for a local installer-shaped URL it re-applies the password to the role. |
| Store page still says JSON | `DATABASE_URL` missing from `/etc/lirapanel/lirapanel.env`, or `--no-postgres` was run last. Re-run with `--with-postgres` and restart. |
| Data "missing" after switching back to JSON | Expected split-brain (above): data is in PostgreSQL. Switch back with `--with-postgres`; do not delete either store. |
