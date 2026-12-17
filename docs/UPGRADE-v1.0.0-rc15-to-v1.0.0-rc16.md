# Upgrade: LiraPanel v1.0.0-rc15 → v1.0.0-rc16

Release candidate for a test VPS only — not production-ready.

## What changed (the project owner, 2026-12-16)

Dashboard category layout: the left category label column
("DOMAINS, WEBSITES & SSL — 14 features" etc.) wasted space, so it
is removed. All categories now live inside ONE box/card; each
category is separated by a thin divider line (chikon dag) with a
small category title + feature count + collapse chevron sitting on
the line, and the tiles run full width below it — exactly 7 tiles
per desktop line, no empty column. Collapse/expand per category and
Expand all / Collapse all still work; search still filters tiles.
The rc15 right-side stats rail (storage, health, email, …) is
unchanged. Customer/reseller dashboard gets the same one-box thin
divider layout. Light/day theme by default, dark only when the
user selects it.

## Upgrade steps

Same as previous upgrades — state, secrets, password, websites and
Docker stacks are preserved:

```bash
sudo tar -czf /root/lirapanel-rc15-backup-$(date +%F-%H%M).tgz \
  /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc16-vps-test.zip
cd lirapanel-v1.0.0-rc16
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis \
  --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Then hard-refresh the panel (Ctrl+F5) and check the dashboard:
one box, thin line per category, tiles 7 per line, rail on right.
