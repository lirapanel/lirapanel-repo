# Upgrade LiraPanel v1.0.0-rc10 → v1.0.0-rc11

Preserves state, secrets, admin password, websites, mail, DNS,
databases and Docker stacks (including public-port stacks).

```bash
sudo tar -czf /root/lirapanel-rc10-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc11-vps-test.zip && cd lirapanel-v1.0.0-rc11
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Fixes the rc10 live acceptance glue FAIL (PASS43/FAIL1): ns1/ns2
glue now exists as real store records for every auto/manual zone,
not only synthesised in the zone file. Glue repair runs on zone
list, records list, zone sync (even without provisioning) and
domain-services creation, with IPv4-only server-IP detection and
fallback to existing A records. Existing zones are repaired on
startup/read. Verify: acceptance "DNS ns1/ns2 glue A records
present", FAIL=0, then Ctrl+F5.
