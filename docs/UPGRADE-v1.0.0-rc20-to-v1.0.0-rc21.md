# Upgrade LiraPanel v1.0.0-rc20 → v1.0.0-rc21

the project owner: login page more stylish/modern, Webmail Login link on the login
page, webmail login page stylish like the hosting panel. Correction:
no forgot-password link, no 2FA field on the clean login page
(email + password + Webmail link only). 2FA is enabled inside the
panel; only after credentials are submitted, if the account has 2FA
on, the next step asks for the code.

## What changed
- Modern split-hero panel login: brand, features, honest security
  badges, language selector, light default / dark on select,
  show/hide password, remember email, demo buttons (API offline only).
- Prominent Webmail Login button → `#webmail-login`, a matching
  stylish webmail login page (full mailbox address + mailbox password).
- Real Roundcube bridge: `POST /api/v1/public/webmail/login` fetches
  the Roundcube login form, extracts `_token`, posts credentials,
  forwards session cookies and redirects to `/webmail/?_task=mail`.
  Wrong password = honest 401; not installed/demo = honest 503 with
  direct-Roundcube fallback. Rate limited 10/10min per IP+mailbox.
  Passwords are never logged or stored.
- `GET /api/v1/public/webmail` public status for the login page.
- Installer writes `LIRA_ROUNDCUBE_INTERNAL_URL=http://127.0.0.1:8080/webmail`
  so the bridge does not hairpin the public URL.

## Upgrade
```bash
sudo tar -czf /root/lirapanel-rc20-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc21-vps-test.zip && cd lirapanel-v1.0.0-rc21
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```
Data, websites, mailboxes and Docker stacks are preserved on upgrade.
Then Ctrl+F5 and check: clean login page (no forgot/2FA), Webmail
Login page, mailbox sign-in lands in Roundcube.

## Honest limits
Release candidate, test VPS only, not production-ready. If Roundcube
`ip_check` is enabled its session may re-prompt in the browser;
Roundcube 2FA-plugin logins are not bridged. Real Roundcube login
must be verified live on the VPS (acceptance section 20 + one real
mailbox).
