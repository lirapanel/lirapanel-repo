# Upgrade LiraPanel v1.0.0-rc22 → v1.0.0-rc23

Release candidate, test VPS only — not production-ready.

## What changed

- **Docker install: HTTP/HTTPS choice that really works** (the project owner).
  The install form now has an Access choice. **HTTPS** publishes the
  app at `https://<panel-hostname>:<port>/` through a dedicated nginx
  reverse-proxy port that preserves the root path (Uptime Kuma, n8n
  etc. break under `/apps/<stack>/` sub-paths). Certificate: the panel
  hostname's Let's Encrypt certificate when present or issuable
  (needs the hostname DNS A record pointing at this server + port 80
  reachable), otherwise a clearly labelled **self-signed** certificate
  (browser warns once — the access card says so). **HTTP** keeps the
  direct public port `http://<panel-hostname-or-IP>:<port>/`.
- **Pasted username/password are used exactly.** Paste both in the
  install form and that pair is your access — no second system
  password is created, and the access card shows exactly the pasted
  pair. Per app, honestly: Nextcloud/MySQL/PostgreSQL/Redis get the
  pair as the real admin/database login; Vaultwarden uses the pasted
  password as `ADMIN_TOKEN`; first-run-wizard apps (Uptime Kuma, n8n,
  WordPress, Ghost, Matomo) and no-login apps (phpMyAdmin, Nginx) get
  the pair as a basic-auth browser prompt in front of the app (app
  bound to 127.0.0.1 so it cannot be bypassed) — then create the app
  admin with the same pair. Leave both blank = generated password,
  shown once, as before.
- **Hostname access URLs.** Docker access URLs use the panel hostname
  (e.g. `panel.example.com`) when one is set or detected (saved
  panel hostname, machine FQDN, or the hostname you browse the panel
  on when its DNS points here); the server IP is only the fallback.
  Re-clicking Install on an existing stack with HTTPS/pasted
  credentials applies that access in place (data preserved); the same
  switch is available via `POST /api/v1/docker/stacks/{name}/access`
  with `{scheme, username, password}`.
- **File Manager folder icons.** `wp-content` (and Uploads,
  public_html, Backups shortcuts) now show a normal folder icon, not
  the WordPress logo. All directories show folder icons.
- **Fail2ban + ClamAV included and active by default.** The installer
  installs and enables both unless `--without-fail2ban` /
  `--without-clamav` is given. Security page: Fail2ban jails with
  banned IPs and per-IP **Unban**; ClamAV status (installed, daemon,
  version, definitions freshness, last scan), scan one website or all
  websites (web home), and **Update definitions** (freshclam).
  Honest cost: `clamav-daemon` uses roughly 1 GB RAM for signatures —
  untick it on a small VPS.
- **Install Command builder.** Platform → Install Command (also
  Settings → Install Command): checkboxes for every feature
  (docker/node/redis/rclone/webmail/php84/php83/php82/bind9-DNS/
  fail2ban/clamav/…), live copy-paste command with a Copy button and
  optional `--dry-run` preview. Every feature has installer flags
  `--with-<feature>` / `--without-<feature>`; API:
  `GET|POST /api/v1/platform/install-command`. See
  `docs/INSTALL-COMMAND-BUILDER.md`.

## Fresh install (the project owner's path)

```bash
unzip lirapanel-v1.0.0-rc23-vps-test.zip && cd lirapanel-v1.0.0-rc23
sudo bash install.sh --dry-run --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Fail2ban + ClamAV come along by default in that command. Verify:
`systemctl is-active fail2ban clamav-daemon`, then in the panel
install Uptime Kuma with **HTTPS** selected and your own
username/password pasted — the access card must show
`https://<panel-hostname>:<port>/` and exactly your pasted pair, and
the browser must ask for that pair before Uptime Kuma opens.

## Upgrade (data preserved)

Same command over an existing install (back up first):
`sudo tar -czf /root/lirapanel-rc22-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel`.
Existing Docker stacks keep their data/ports; HTTP stacks now show
hostname URLs, and HTTPS/pasted-credential access can be applied per
stack as described above.
