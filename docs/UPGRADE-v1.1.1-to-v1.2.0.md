# Upgrade LiraPanel v1.1.1 -> v1.2.0

Safe re-run upgrade: state, admin password, accounts, websites,
mailboxes, zones, certificates and env values are preserved (backed
up first by the installer, as before).

```bash
unzip lirapanel-v1.2.0-vps.zip && cd lirapanel-v1.2.0
bash install.sh --dry-run                 # preview, changes nothing
sudo bash install.sh                      # upgrade
# optional, set/change the panel hostname + attempt free SSL:
sudo bash install.sh --hostname=panel.yourdomain.com
```

What changes in v1.2.0:

- `--hostname` installer flag (interactive /dev/tty prompt when
  missing on a terminal install, server IP/hostname fallback when
  non-interactive; an existing panel hostname is kept without
  asking). The hostname is stored as the panel hostname, its nginx
  vhost is written and free Let's Encrypt SSL is attempted
  (warning-only on failure; self-signed https://IP:2087 keeps
  working).
- Final success box with Admin/User/WebMail URLs, Username: admin,
  the one-time password (first install only; on upgrade it says
  "unchanged") and the LiraPanel credit line.
- Sign in with the bare username `admin` (admin email still works).

After upgrading, verify: open the Admin URL from the success box,
sign in as `admin`, and run `bash scripts/acceptance-test.sh`.
