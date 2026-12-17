# Upgrade LiraPanel v1.0.0-rc23 → v1.0.0-rc24

Release candidate, test VPS only — not production-ready.

## What changed

### Panel ports: admin 2087, user/reseller 2083 (HTTPS)
- Admin sign-in: `https://<server-IP-or-hostname>:2087/`
- Customer/reseller sign-in: `https://<server-IP-or-hostname>:2083/`
- Both ports are HTTPS. If a Let's Encrypt certificate for the
  panel hostname exists it is used; otherwise the installer
  generates a self-signed certificate (`/etc/lirapanel/panel-tls/`,
  reused on upgrade) and the browser warns once — expected until
  panel domain + SSL is set up inside the panel.
- Old `http://<host>:8080/` now redirects to
  `https://<host>:2087/`. Port 8080 stays open in UFW for that
  redirect only. Open **2087 + 2083** in your cloud provider
  firewall too.
- Wrong port = clear message with the correct sign-in link
  (admin on 2083 is sent to 2087, customer/reseller on 2087 is
  sent to 2083). Browser sessions are also checked per port;
  login-as (impersonation) follows the impersonator's port;
  scoped API tokens (CLI/automation) work on either port.
- WebMail/phpMyAdmin work on both 2087 and 2083. The internal
  webmail sign-in bridge moved to localhost-only
  `127.0.0.1:8081` (never opened in the firewall).
- The previous panel vhost is kept as
  `lirapanel-panel.lirapanel-prev` and restored automatically if
  `nginx -t` fails, so an upgrade cannot lock you out.

### IP Management: public IPs only
- Detection now lists only **public** addresses on real network
  interfaces (e.g. `93.184.216.34`, `93.184.216.34` on `ens3`).
- Hidden: Tailscale (`100.64.0.0/10`, `tailscale0`), Docker
  (`172.17.0.1`, `docker0`, bridges/veth), private RFC1918,
  loopback, link-local, ULA and documentation ranges.
- On upgrade, stale detected records for such addresses are
  removed automatically — unless assigned to a user or used by a
  website, in which case they stay until unassigned/moved or
  deleted by the admin. Manually added records are never
  auto-removed, but new manual adds must be public IPs.

### Large CMS downloads (Nextcloud)
Nextcloud's official package (~283 MiB) exceeded the old 200 MiB
download cap and could never install. Downloads now stream to a
partial file with a 2 GiB cap (`LIRA_CMS_MAX_DOWNLOAD_MB`
overrides), resume after interruptions (retry the install to
continue), retry automatically on network/5xx errors, check free
disk before accepting the download, and show real %/MiB progress
in the install modal. Catalog sizes audited: Nextcloud ~283 MiB,
MediaWiki ~102 MiB, WordPress/Joomla/Matomo/Drupal/OpenCart
all under 45 MiB.

## Upgrade
```bash
sudo tar -czf /root/lirapanel-rc23-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc24-vps-test.zip && cd lirapanel-v1.0.0-rc24
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```
Data, websites, Docker stacks, SOLOKIT/LeaviQ routes are
preserved on upgrade. After upgrading, bookmark the new
2087 (admin) / 2083 (user) addresses and press Ctrl+F5 once.

## Honest limits
PRD still 9 Done / 22 Partial; API runs as root; JSON default
store; Ubuntu 24.04 only tested path; Community only; test VPS
only. Self-signed certificate warning until panel domain +
Let's Encrypt. Panel-domain (443) sign-in accepts every role.
