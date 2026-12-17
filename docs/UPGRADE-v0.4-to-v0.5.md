# Upgrading VeloPanel v0.4.0 → v0.5.0

v0.5.0 adds Docker (opt-in), monitoring history + alerts + notifications
+ uptime checks, the app marketplace (WordPress/Joomla/Matomo recipes),
billing basics, the multi-server registry with agent heartbeat, and
support tickets. **Test VPS only — still not production-ready.**

## Before you start

- Make sure you can SSH into the VPS as root.
- Optional but wise: take a provider snapshot first.
- Your admin password, websites, customers, databases, mailboxes, DNS
  zones, FTP accounts and 2FA settings are preserved. The installer
  backs up state + env before touching anything.

## Upgrade steps

```bash
# 1. Upload the new package to the VPS (from your computer)
scp velopanel-v0.5.0-vps-test.zip root@YOUR_VPS_IP:/root/

# 2. On the VPS
cd /root
unzip velopanel-v0.5.0-vps-test.zip
cd velopanel-v0.5.0

# 3. Preview (changes nothing)
sudo bash install.sh --dry-run

# 4. Real upgrade (add --with-docker if you want the Docker page)
sudo bash install.sh --with-docker
```

The installer detects the existing install and prints lines like:

```
Existing install detected — this is an UPGRADE.
State backup: /var/lib/velopanel/state.json.bak-YYYYMMDDHHMMSS
Env backup:   /etc/velopanel/velopanel.env.bak-YYYYMMDDHHMMSS
```

Keep those backup paths. If anything looks wrong afterwards, send Muse
the installer output + `journalctl -u velopanel-api -n 100 --no-pager`.

## What changes

- Binaries + web UI replaced; services restarted. Panel stays on
  `http://YOUR_VPS_IP:8080` with the **same admin password**.
- State file migrates in place (version 4 → 5, additive). Old backups
  (`state.json.bak-*`) remain valid restore points for v0.4.0.
- New background work: metrics sampled every minute, uptime checks +
  billing overdue sweep every 5 minutes. Negligible load.
- A `secret.key` file (0600) is created next to the state file the
  first time you save billing gateway keys — it encrypts them at rest.
  **Back it up with your state file**; without it, saved gateway keys
  cannot be decrypted (you would re-enter them).
- Docker is **not** installed unless you pass `--with-docker`.
  Warning: Docker published ports bypass UFW.

## Verify after upgrade

Run tests 38–46 in `docs/INSTALL-VPS.md` (Docker, monitoring/alerts,
uptime, marketplace, billing, remote registry, tickets, reboot), and
spot-check that your old website, mailbox and customer login still work.

## Rollback

Re-run the v0.4.0 installer from its package, then restore the state
backup it printed above:

```bash
sudo systemctl stop velopanel-api
sudo cp /var/lib/velopanel/state.json.bak-YYYYMMDDHHMMSS /var/lib/velopanel/state.json
sudo systemctl start velopanel-api
```

Note: anything created in v0.5.0-only modules (invoices, tickets, alert
rules, remote servers) will not be visible in v0.4.0.
