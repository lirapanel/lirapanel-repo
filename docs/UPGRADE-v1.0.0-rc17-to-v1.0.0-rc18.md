# Upgrade LiraPanel v1.0.0-rc17 → v1.0.0-rc18

Release candidate, test VPS only. rc18 fixes the project owner's live rc17 report:
Add Website stayed on the blank Add Website page after creating a site.
Now a successful create always lands on Websites > All Sites with the
new site highlighted at the top and a success access card (URL, PHP,
SSL status, document root). A React error boundary means no page can
ever go blank again (error + Reload / Go to Dashboard instead), and
CMS/Docker catalog icons are complete: Nextcloud, n8n, Vaultwarden,
Uptime Kuma, Moodle, MediaWiki, phpMyAdmin and MariaDB logos added
(116 icons, icons-sprite-v18). No data model changes; an in-place
upgrade preserves state, secrets, websites, mailboxes, zones and
Docker stacks exactly like earlier rc upgrades. A fresh install is
equally supported.

```bash
sudo tar -czf /root/lirapanel-rc17-backup-$(date +%F-%H%M).tgz \
  /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc18-vps-test.zip && cd lirapanel-v1.0.0-rc18
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Then hard-refresh the panel (Ctrl+F5) once so the browser loads the
rc18 bundle and the v18 icon sprite.

Verify: `/health` reports `1.0.0-rc18`; acceptance sections 16-17 pass;
Add Website -> Create lands on All Sites with the new site highlighted
and the success card (also when SSL fails — the card says how to
retry); Applications > CMS Catalog and Docker > Catalog show a real
logo on every card.
