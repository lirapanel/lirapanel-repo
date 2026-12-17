# Upgrade LiraPanel v1.0.0-rc8 → v1.0.0-rc9

Preserves state, secrets, admin password, websites, mail, DNS,
databases and Docker stacks (including public-port stacks).

```bash
sudo tar -czf /root/lirapanel-rc8-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc9-vps-test.zip && cd lirapanel-v1.0.0-rc9
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

On first start the panel re-syncs every DNS zone file, rewriting
rc8 zone files whose DKIM TXT was a single >255-char string that
named-checkzone rejected. Verify: `named-checkzone <domain>
/etc/bind/lirapanel/db.<domain>` (path per your BIND dir) passes,
acceptance shows no DNS FAIL, then Ctrl+F5 in the browser.
