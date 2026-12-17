# Upgrade LiraPanel v1.0.0-rc16 → v1.0.0-rc17

Release candidate, test VPS only. rc17 is the full-offline-package /
instant-icons release (see docs/OFFLINE-FULL-PACKAGE.md): one preloaded
icon sprite instead of 105 icon requests, immutable cache headers,
gzip, self-only CSP. No data model changes; an in-place upgrade
preserves state, secrets, websites, mailboxes, zones and Docker stacks
exactly like earlier rc upgrades. A fresh install is equally supported.

```bash
sudo tar -czf /root/lirapanel-rc16-backup-$(date +%F-%H%M).tgz \
  /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc17-vps-test.zip && cd lirapanel-v1.0.0-rc17
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Then hard-refresh the panel (Ctrl+F5) once so the browser drops the
old per-icon PNGs. After that, dashboard icons paint instantly from
the cached sprite, including on later logins.

Verify: `/health` reports `1.0.0-rc17`; acceptance section 16 passes
(sprite + immutable cache + gzip + self-only CSP + no external URL in
index); dashboard tiles show all icons immediately after login.
