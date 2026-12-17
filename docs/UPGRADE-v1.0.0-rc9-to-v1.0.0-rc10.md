# Upgrade LiraPanel v1.0.0-rc9 → v1.0.0-rc10

Preserves state, secrets, admin password, websites, mail, DNS,
databases and Docker stacks (including public-port stacks).

```bash
sudo tar -czf /root/lirapanel-rc9-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc10-vps-test.zip && cd lirapanel-v1.0.0-rc10
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Fixes the rc9 live DNS FAIL: default records now include ns1/ns2 A
glue, existing zones are repaired on startup/first sync (glue added
before the zone file is rendered and BIND reloaded), so creating a
DNS record no longer returns 502. Verify: acceptance shows
"DNS ns1/ns2 glue A records present" and no DNS FAIL, then Ctrl+F5.
