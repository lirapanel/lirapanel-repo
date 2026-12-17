# Upgrade LiraPanel v1.0.0-rc11 → v1.0.0-rc12

Preserves state, secrets, admin password, websites, mail, DNS,
databases and Docker stacks (including public-port stacks).

```bash
sudo tar -czf /root/lirapanel-rc11-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc12-vps-test.zip && cd lirapanel-v1.0.0-rc12
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Fixes the rc11 live acceptance glue FAIL (PASS43/FAIL1): the script
grepped the response filename instead of its contents, so ns1/ns2
glue present in the records list still reported missing. The check
is now JSON-aware (jq/python3, `fields.name/type`, FQDN tolerant)
and requests `?limit=200`. Verify: acceptance "DNS ns1/ns2 glue A
records present", FAIL=0, then Ctrl+F5.
