# Upgrading VeloPanel v0.5.0 → v0.6.0

v0.6.0 adds the Developer page (Node.js/Python apps behind nginx + Git
deployments with rollback), the Cache & Backups page (Redis object
cache + nginx FastCGI cache per website, backup schedules, S3 backup
destinations, backup upload/encrypt), and the Plugins & Remote page
(signed plugin manifests, remote jobs with per-server job secrets, CSR
certificate helper for upcoming mTLS). **Test VPS only — still not
production-ready, and the new modules are not yet live-proven.**

> "VeloPanel" is the **working name** (final name still to be decided).
> VeloPanel Community is licensed **AGPL-3.0-only** (see `LICENSE`).

## Before you start

- Make sure you can SSH into the VPS as root.
- Optional but wise: take a provider snapshot first.
- Your admin password, websites, customers, databases, mailboxes, DNS
  zones, FTP accounts, Docker containers, invoices, tickets and 2FA
  settings are preserved. The installer backs up state, env and
  `secret.key` before touching anything.
- Decide which new extras you want (all can also be added later by
  re-running the installer — it is always an upgrade/repair):
  - `--with-node` — Ubuntu `nodejs` + `npm` for Node.js apps. Honest
    note: Ubuntu's Node version can lag upstream Node LTS.
  - Python venv support (`python3-venv` + `python3-pip`) is **on by
    default**; `--no-python` skips it.
  - `--with-redis` — Redis for the object cache, bound to 127.0.0.1
    only (port 6379 is never opened in the firewall). WordPress still
    needs an object-cache plugin activated in wp-admin.
  - `--with-rclone` — rclone for S3 backup uploads. Without it,
    uploading a backup to a destination fails with an honest error.
  - Keep your previous flags too (for example `--with-docker`,
    `--with-dns`, `--no-email`): re-running without a flag does not
    uninstall that service, but the final feature summary reflects
    the flags you pass this time.

## Back up these three things yourself (2 minutes, worth it)

The installer makes its own timestamped backups, but keep your own
copies off the VPS as well:

```bash
sudo cp /var/lib/velopanel/state.json /root/state.json.pre-v0.6
sudo cp /etc/velopanel/velopanel.env /root/velopanel.env.pre-v0.6
sudo cp /var/lib/velopanel/secret.key /root/secret.key.pre-v0.6 2>/dev/null || echo "no secret.key yet (fine)"
sudo chmod 600 /root/state.json.pre-v0.6 /root/velopanel.env.pre-v0.6 /root/secret.key.pre-v0.6 2>/dev/null
```

- `state.json` — all panel data (accounts, websites, settings…).
- `velopanel.env` — paths, admin seed email/password, agent settings.
- `secret.key` (0600, next to the state file) — encrypts saved
  gateway/backup-destination keys at rest. **Without it, those saved
  keys cannot be decrypted** and must be re-entered. The installer
  never regenerates or deletes it; it backs it up on upgrade.

Never send these files (or their contents) to anyone, including Muse.

## Upgrade steps

```bash
# 1. Upload the new package to the VPS (from your computer)
scp velopanel-v0.6.0-vps-test.zip root@YOUR_VPS_IP:/root/

# 2. On the VPS
cd /root
unzip velopanel-v0.6.0-vps-test.zip
cd velopanel-v0.6.0

# 3. Preview (changes nothing) — use the flags you plan to install with
sudo bash install.sh --dry-run --with-node --with-redis --with-rclone

# 4. Real upgrade (drop flags you do not want; add your old ones,
#    e.g. --with-docker / --with-dns, if you used them before)
sudo bash install.sh --with-node --with-redis --with-rclone
```

The installer detects the existing install and prints lines like:

```
Existing install detected — this is an UPGRADE.
State backed up to /var/lib/velopanel/state.json.bak-YYYYMMDDHHMMSS
Env config backed up to /etc/velopanel/velopanel.env.bak-YYYYMMDDHHMMSS
secret.key backed up to /var/lib/velopanel/secret.key.bak-YYYYMMDDHHMMSS
Existing install detected, admin password unchanged (not printed again).
```

Keep those backup paths. If anything looks wrong afterwards, send
Muse the installer output + `journalctl -u velopanel-api -n 100
--no-pager` (never the env file or secret.key contents).

## What changes

- Binaries + web UI replaced; services restarted. Panel stays on
  `http://YOUR_VPS_IP:8080` with the **same admin password**.
- State file migrates in place (additive). Old backups
  (`state.json.bak-*`) remain valid restore points for v0.5.0.
- New env vars are **added** to `/etc/velopanel/velopanel.env`;
  every existing value is preserved as-is:
  `VELO_APP_ROOT=/var/www/velopanel-apps`,
  `VELO_SYSTEMD_DIR=/etc/systemd/system`,
  `VELO_PLUGIN_DIR=/var/lib/velopanel/plugins`,
  `VELO_FASTCGI_CACHE_DIR=/var/cache/nginx/velopanel-fastcgi`.
  Those directories are created (FastCGI cache dir owned by
  `www-data` so nginx workers can write it).
- Node/Python apps listen on 127.0.0.1 only and are reverse-proxied
  by nginx; app ports and Redis 6379 are deliberately **not** opened
  in UFW. Do not open them in your provider firewall either.
- Nothing is installed for Node/Redis/rclone unless you pass the
  flags. Python venv support installs by default (`--no-python`
  skips). Existing mail/DNS/FTP/Docker setups are untouched.
- New pages appear in the panel: **Developer**, **Cache & Backups**,
  **Plugins & Remote**. Private Git repos need a read-only deploy
  key; plugins install only from signed manifests and start disabled;
  remote jobs use allow-listed commands + per-server job secrets
  (mTLS is prepared via the CSR helper, not yet enforced).

## Verify after upgrade

Run tests 47–54 in `docs/INSTALL-VPS.md` (Node app, Python app +
rollback, cache toggles/purge, backup schedule, S3 upload, backup
encrypt, plugin manifest, remote job/secret/CSR), and spot-check that
your old website, mailbox, customer login and Docker page still work.
Mark flag-dependent tests N/A honestly if you skipped that flag — the
pages must say the feature is not installed, never fake it.

## Rollback

Re-run the v0.5.0 installer from its package (with the flags you used
for v0.5.0), then restore the state backup the v0.6.0 installer
printed, plus env/secret.key if you changed them:

```bash
sudo systemctl stop velopanel-api
sudo cp /var/lib/velopanel/state.json.bak-YYYYMMDDHHMMSS /var/lib/velopanel/state.json
# Only if needed (normally untouched):
sudo cp /etc/velopanel/velopanel.env.bak-YYYYMMDDHHMMSS /etc/velopanel/velopanel.env
sudo cp /var/lib/velopanel/secret.key.bak-YYYYMMDDHHMMSS /var/lib/velopanel/secret.key
sudo chmod 600 /var/lib/velopanel/secret.key
sudo systemctl start velopanel-api
```

Notes: anything created in v0.6.0-only modules (apps, deployments,
cache settings, backup schedules/destinations, plugins, remote jobs)
will not be visible in v0.5.0. Node/Python app systemd units and files
under `/var/www/velopanel-apps` keep running without the panel —
stop/remove them by hand if you roll back for good. Redis/rclone/
Node/Python packages stay installed; remove them yourself only if you
are sure nothing else uses them.
