# Upgrade LiraPanel v1.0.0-rc21 → v1.0.0-rc22

Release candidate, test VPS only — not production-ready.

## What changed

- **No demo preview on the login page** (the project owner): the "View demo
  (API offline)" section and Demo admin/customer/reseller buttons are
  removed completely. No demo preview entry anywhere visible. If the
  panel API is offline, sign-in shows an honest connection error
  ("Could not reach the panel API…") and nothing else. A leftover demo
  token stored by an older version is cleared on load, so demo mode
  can never activate again.
- **Open WebMail wording** (the project owner): every user-visible label now says
  WebMail / Open WebMail — panel login button, WebMail login page,
  mailbox access cards, email menus and API messages. No Roundcube
  label in the UI; Roundcube remains only the internal technical
  webmail engine (installer flag `--with-webmail` unchanged).

Login stays clean: email + password + Open WebMail only, no
forgot-password link, no 2FA field (2FA step only after credentials
when enabled inside the panel).

## Upgrade (data preserved)

```bash
sudo tar -czf /root/lirapanel-rc21-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc22-vps-test.zip && cd lirapanel-v1.0.0-rc22
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Then Ctrl+F5 and verify: login page has no demo section, Open WebMail
button present, WebMail login page shows no Roundcube wording.
