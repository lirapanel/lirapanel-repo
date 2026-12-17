# Upgrade LiraPanel v1.0.0-rc12 → v1.0.0-rc13

Marketplace top-level menu/tile removed; app installs are under
Applications (Installed / WordPress / CMS Catalog). No data change.

```bash
sudo tar -czf /root/lirapanel-rc12-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc13-vps-test.zip && cd lirapanel-v1.0.0-rc13
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Preserves state/secrets/password/sites/stacks. Then Ctrl+F5.
Verify: no Marketplace in sidebar/dashboard, Applications submenus
Installed/WordPress/CMS Catalog work, acceptance FAIL=0.
