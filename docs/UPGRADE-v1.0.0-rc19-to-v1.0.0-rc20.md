# Upgrade rc19 → rc20

Upgrade in place (data, websites, Docker stacks and SOLOKIT preserved):

```bash
sudo tar -czf /root/lirapanel-rc19-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc20-vps-test.zip && cd lirapanel-v1.0.0-rc20
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Then Ctrl+F5 once.

## What is new

- **IP Management** (Platform/Settings → IP Management, dashboard tile):
  server IPs are auto-detected from the network interfaces; admin can
  add more IPs, edit label/rDNS/mode, delete unused IPs, and assign
  dedicated or shared IPs to users/resellers (multiple IPs per account,
  shared IPs to many accounts, dedicated IP to one account only).
  Add Website can select an assigned IP. Honest limit: adding an IP
  record does not configure the OS interface/netplan — the IP must
  already be routed to the server by the provider; detected IPs are
  marked "detected/configured", others "not configured on interface".
  Website vhosts are not yet pinned per-IP (stored + shown).
- **PHP for every role**: Account & Tools → PHP Manager now opens the
  PHP page (wrong-page bug fixed) for admin, reseller and customer.
  Everyone can switch their website's PHP version (8.1–8.5) and
  enable/disable extensions; the full 46-extension catalogue is shown
  with search + categories. Installing versions/extensions and
  rebuilding PHP-FPM stays admin-only.
- **Add Website**: stylish page with PHP version select, IP select,
  SSL, and application cards (None, WordPress, Drupal, Joomla,
  Nextcloud, Ghost, Matomo, OpenCart, MediaWiki). CMS installs run
  with live progress (stage, %, log), then land on Websites → All
  Sites with a stylish access card (site/admin URL, admin login,
  database name/user/password/host/port).
- **CMS Catalog** installs use the same async progress + access card.
- Acceptance script: rc18/rc19 checks fixed (they grepped a filename
  and unescaped JSON), new section 19 for IPs/PHP/CMS jobs.

Release candidate, test VPS only — not production-ready.
