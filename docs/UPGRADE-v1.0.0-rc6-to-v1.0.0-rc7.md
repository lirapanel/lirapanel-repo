# Upgrade LiraPanel v1.0.0-rc6 → v1.0.0-rc7

Preserves state, secrets, admin password, websites, databases,
mailboxes and accounts. Only binaries + UI are replaced; the
installer also repairs the panel vhost php-fpm socket (phpMyAdmin /
Webmail 502 fix) — watch for the "panel vhost php-fpm socket" log line.

```bash
sudo tar -czf /root/lirapanel-rc6-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc7-vps-test.zip && cd lirapanel-v1.0.0-rc7
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Then hard-refresh the browser (Ctrl+F5) and log in with the same
admin password.

## What is new
- **Professional File Manager**: sidebar with websites/shortcuts/
  bookmarks/Trash, toolbar, breadcrumb + typed path, recursive
  search, list/grid, sortable columns (name/size/type/modified/
  permissions/owner), multi-select (shift/ctrl), right-click menu,
  keyboard shortcuts (Ctrl+C/X/V, Delete = Trash, F2 rename),
  copy/cut/paste, Trash with restore, upload queue with progress,
  code editor with line numbers, syntax colours, find, Ctrl+S and
  unsaved-changes warning, image preview, properties panel, disk bar.
- **Bug fixes**: acceptance-test DNS 409; phpMyAdmin/Webmail 502
  php-fpm socket detection + vhost repair. See `docs/BUGFIX-rc7.md`.
- Deep modern polish: loading skeletons, modal/toast animation,
  consistent cards/tables/forms in light (default) and dark
  (only when the user selects Dark).

Test VPS only — not production-ready.
