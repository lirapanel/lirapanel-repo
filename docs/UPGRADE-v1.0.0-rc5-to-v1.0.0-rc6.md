# Upgrade LiraPanel rc5 → rc6

Preserves state, secrets, admin password, websites, databases, mail.

```bash
sudo tar -czf /root/lirapanel-rc5-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc6-vps-test.zip && cd lirapanel-v1.0.0-rc6
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Then Ctrl+F5. On startup rc6 repairs existing websites: mail domain,
DNS zone with default records, WordPress installed-app record.

## Panel domain (example panel.example.com)
1. DNS: A record `lirapanel` → your VPS IP, TTL 300. If Cloudflare, DNS-only (grey cloud). Remove wrong AAAA.
2. Wait until it resolves to the VPS IP.
3. Panel → Settings → Panel domain: enter domain + email, Pre-check, Save, Issue SSL.
4. Open https://panel.example.com — IP:8080 keeps working as fallback.
Note: if that domain is also added as a Website, remove/keep only one use:
panel domain should not also be a hosted website with WordPress.

## After upgrade check
Change admin email/password + 2FA when prompted; Websites success access;
Email → Webmail; Databases → phpMyAdmin; Docker catalog one-click;
DNS default records. See docs/MENU-AUDIT-rc6.md.
