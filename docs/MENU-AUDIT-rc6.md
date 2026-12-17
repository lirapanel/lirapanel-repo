# LiraPanel rc6 — full menu/tool audit (admin + user)

Method: every admin nav page (29), customer menu (16), reseller menu (17),
dashboard tiles (admin 105 = 15 lines of 7; user 28 = 4 lines of 7), every
button/form/link in the web source, and 107 frontend API calls checked
against 373 backend routes. Live rc5 VPS findings included. Rule: no dead
button, create/edit/delete refreshes without manual reload, success shows
access/details, errors are clear, no limited page.

| Menu / tool | Status in rc5 | Fixed in rc6 |
|---|---|---|
| Dashboard tiles (admin/user) | OK, 7/line | Verified, no dead tiles |
| Panel domain + SSL (Settings) | Domain added, https did not work, no DNS guidance | DNS A-record steps, pre-check with exact IPs, nginx proxy vhost, certbot webroot, http→https redirect, IP:8080 fallback, status button |
| First-login security | admin@example.com, must_change_password false | Prompt to change email/password/enable 2FA until fixed |
| Websites add | Stayed on same place, manual reload | Auto-refresh + success access panel, no reload |
| WordPress install | Installed files, no access shown, marketplace empty | Real install, wp-admin/username/password-once copy panel, retry, marketplace backfill |
| Domains | No mail/DNS created | Auto mail domain + DNS zone/default records |
| DNS | Zones [] after domain add | Zone + A/www/mail/ftp/MX/SPF/DKIM/DMARC auto-created, auto-selected, refresh |
| Email | Domain not in email, no webmail | Mail domain auto-shown, mailbox success panel, Webmail button prefilled |
| Webmail | Packages only, not configured despite --with-webmail | Roundcube+SQLite configured, served /webmail/ on panel vhost |
| Databases | Create/delete only | phpMyAdmin button/token, change password, privileges, rename, import, export, delete |
| phpMyAdmin | Missing | Installed+configured by installer, served /phpmyadmin/, cookie login |
| Docker Stacks | Empty, no default apps | One-click catalog 12 apps, credentials once, owner-scoped stacks for users |
| Docker containers | OK | Verified refresh/actions |
| Monitoring | domains_total 0 with 1 website | Counts website domains+aliases, owner-scoped |
| Marketplace | installed [] despite WP site | Backfills WordPress installed apps |
| File Manager | OK rc3 | Verified all ops refresh |
| FTP / Backups / Cron | OK | Verified refresh; cron owner-scoped |
| Security (2FA/firewall/SSH/fail2ban) | OK | Verified; change-email endpoint added (was missing) |
| Customers/Plans | OK | Verified, password once, login-as |
| Billing / Support / Announcements | OK | Verified refresh + errors |
| Servers/Remote/Plugins/API/Branding/Platform | OK | Verified, token once, disabled reasons |
| Developer/Cache/Apps/WordPress page | Limited access info | Access panel + retry added |
| Settings logs/usage, disabled buttons | No reason | Disabled-reason titles added |

Remaining honest limits: real Let's Encrypt, WordPress download, Docker
catalog pull, MariaDB import/export and Roundcube/phpMyAdmin login are
stub/demo-verified here; the project owner's VPS upgrade is the live proof. Catalog
apps bind 127.0.0.1 ports (reverse-proxy/SSH tunnel to expose). phpMyAdmin
may ask the database password (panel never stores it).
