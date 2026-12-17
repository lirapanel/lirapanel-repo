<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Upgrade LiraPanel v1.0.0-rc2 → v1.0.0-rc3

Test VPS only. v1.0.0-rc3 is a **release candidate**, **not** a
production release. rc3 is a frontend-redesign + file-manager
release: full-height sidebar, dashboard 8 tiles per row, redesigned
Websites and File Manager pages, and backend file operations
(rename / move / copy / zip / unzip / chmod / create). No path,
unit, env-var or database renames — rc2 paths stay exactly as they
are. License: AGPL-3.0-only.

## What is preserved

Running the rc3 installer over a live rc2 install is an in-place
upgrade/repair, **not** a fresh install:

- **State** (`/var/lib/lirapanel/state.json`, or your PostgreSQL
  store): accounts, websites, mailboxes, DNS zones, databases and
  backups are kept. An existing `state.json` means the **admin
  password is NOT regenerated** — your current password keeps
  working, and no new password is printed.
- **Secrets**: `secret.key` is backed up first
  (`secret.key.bak-<stamp>`, 0600) and kept in place — never
  regenerated or deleted. State is likewise backed up
  (`state.json.bak-<stamp>`).
- **Config**: existing `/etc/lirapanel/lirapanel.env` values
  (including `DATABASE_URL` and mTLS vars) win; new vars are added
  without overwriting. Omitting `--with-postgres` / `--with-mtls`
  does not disable a store/listener already configured. An existing
  mTLS CA in `/etc/lirapanel/certs` is never overwritten.
- **Sites on disk**: website files, vhosts, PHP-FPM pools, mail
  data and Docker stacks are not moved or deleted. Only the panel
  binaries (`/opt/lirapanel/bin/…`) and web UI
  (`/opt/lirapanel/web/dist`) are replaced, and the
  `lirapanel-api` / `lirapanel-agent` services are restarted.

## Backup first (do this before upgrading)

```bash
sudo tar -czf /root/lirapanel-rc2-backup-$(date +%F-%H%M).tgz \
  /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
# If you use the PostgreSQL store, also take a database dump:
# sudo -u postgres pg_dump lirapanel > /root/lirapanel-rc2-pg.sql
```

Keep the backup (and the rc2 zip) until rc3 has run cleanly.

## Upgrade commands (live rc2, e.g. panel.example.com)

Upload `lirapanel-v1.0.0-rc3-vps-test.zip` to the server, then:

```bash
cd /root
unzip lirapanel-v1.0.0-rc3-vps-test.zip
cd lirapanel-v1.0.0-rc3
sudo bash install.sh --dry-run   # preview; changes nothing
# Re-run with the SAME feature flags as your rc2 install, e.g.:
sudo bash install.sh --with-docker --with-node --with-redis \
  --with-rclone --with-webmail --with-php84
```

Use your own rc2 flags if they differed. Do **not** delete
`/var/lib/lirapanel`, `/etc/lirapanel` or `/opt/lirapanel` first —
deleting state would turn this into a fresh install with a new
admin password and no websites.

## Verify after upgrading

- Panel loads (e.g. https://panel.example.com or
  `http://YOUR_VPS_IP:8080`), version shows **1.0.0-rc3**, and your
  **rc2 admin password still logs in**.
- `systemctl status lirapanel-api lirapanel-agent` — both active;
  `curl -s http://127.0.0.1:8080/health` reports version 1.0.0-rc3.
- Websites, mailboxes, databases, DNS zones and backups are still
  listed; one existing site still loads; `nginx -t` passes.
- Dashboard shows 8 tiles per row with the full-height sidebar;
  Websites and File Manager pages load; try rename / copy / zip /
  unzip / chmod on a throwaway file in a test site first.
- Run `bash scripts/acceptance-test.sh --create-test-records` and
  keep the log.

## Rollback

Stop rc3 (`systemctl stop lirapanel-api lirapanel-agent`), restore
the pre-upgrade backup over `/var/lib/lirapanel`,
`/etc/lirapanel` and `/opt/lirapanel`, then
`systemctl start lirapanel-api lirapanel-agent`. Or simply re-run
the rc2 installer from the rc2 zip with the same flags — it
preserves state/password/sites the same way. rc3 makes no state
format change, so rc2 code can read rc3-era state; still, restore
the backup if anything looks wrong.

## Honest limits

rc3 is unit/stub-tested plus a local demo-mode UI check; the rc2 →
rc3 in-place upgrade on a real host, the new file operations
against real site ownership/permissions, and the redesigned pages
on your exact browser/phone are proven by your upgrade, not by the
build environment. API still runs as root; Community edition only;
Ubuntu 24.04 is the only tested path. See `docs/PRD-COVERAGE.md`
and `docs/SECURITY-HARDENING.md`.
