# Upgrade LiraPanel v1.0.0-rc4 → v1.0.0-rc5 (user dashboard)

Release candidate for the test VPS only — not production-ready.
State, secrets, admin password, websites and customer accounts are
preserved; only binaries + UI are replaced. No database migration:
announcements, cron ownership and impersonation use existing storage.

## Steps

```bash
# 1. Backup first (keep this file safe)
sudo tar -czf /root/lirapanel-rc4-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel

# 2. Upload lirapanel-v1.0.0-rc5-vps-test.zip to /root, then:
cd /root && unzip lirapanel-v1.0.0-rc5-vps-test.zip && cd lirapanel-v1.0.0-rc5
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
```

Then hard-refresh the browser (`Ctrl+F5`) and login with the same
admin password. Upgrading from rc2/rc3 directly also works the same way.

## What is new in rc5

- Dedicated **customer (user) dashboard**: welcome, plan, usage quota
  bars (disk/websites/databases/email; bandwidth honestly shown as
  "not reported yet"), own websites, invoices due, open tickets,
  announcements, quick actions and 28 cPanel-style feature tiles in
  merged groups, every desktop line exactly 7, real stock icons.
- **User-only sidebar** for customers (no servers/customers/system/
  Docker/monitoring menus), light/day default, dark only on select.
- **Reseller dashboard**: own customers table + totals, login-as own
  customers only.
- Admin **Login as user** with banner, 2-hour session and audit log;
  password/2FA/API-token changes blocked while impersonating.
- **Announcements** (admin: Settings → Announcements) shown on user
  dashboards.
- Isolation hardening: customers get 403 on server/system/Docker/
  monitoring/jobs endpoints; cron jobs are now owner-scoped so
  customers can use Cron safely; customers see only their own plan.
- Test instructions: docs/USER-DASHBOARD.md ("Test it yourself").

## Rollback

Re-run the rc4 installer from the rc4 zip the same way, or restore the
backup tarball over `/var/lib/lirapanel /etc/lirapanel /opt/lirapanel`
and restart `lirapanel-api`. Customer accounts created on rc5 remain in
state either way.
