# Upgrade VeloPanel v0.2.0 → v0.3.0

Your websites, databases, admin password and panel data are **kept**.
The installer detects the existing install, backs up the state file,
and only replaces the panel software.

## Steps

1. Upload `velopanel-v0.3.0-vps-test.zip` to the VPS (same way as the
   first install, e.g. `scp velopanel-v0.3.0-vps-test.zip root@YOUR_VPS_IP:/root/`).
2. In SSH:

   ```bash
   cd /root
   unzip -o velopanel-v0.3.0-vps-test.zip
   cd velopanel-v0.3.0
   sudo bash install.sh --dry-run   # preview (optional, changes nothing)
   sudo bash install.sh
   ```

3. The installer prints **"Existing install detected — this is an
   UPGRADE"** and backs up your data to
   `/var/lib/velopanel/state.json.bak-YYYYMMDDHHMMSS`.
   Your admin password is **not** changed and not printed again.
4. Open `http://YOUR_VPS_IP:8080` and log in with your existing
   password. Your websites from v0.2.0 are still there.
5. New in v0.3.0: **Users / Resellers** (accounts + plans), **Domains**
   (subdomain/addon/alias/redirect), **WordPress** one-click, and
   **Settings** (change password, panel domain + SSL, PHP settings,
   logs, usage). Run tests 16–25 in `INSTALL-VPS.md`.

## What the upgrade does

- Installs extra PHP extensions (gd, xml, mbstring, curl, zip, intl)
  and WP-CLI (`/usr/local/bin/wp`) for WordPress one-click.
- Replaces `/opt/velopanel` binaries + web UI, restarts the panel
  services. Nginx/PHP/MariaDB and your website files are untouched.
- State file migrates itself (v2 → v3): default hosting plans are
  added; existing websites keep working (they belong to the admin
  until you assign them to customers).

## If something goes wrong

- Panel not opening: `journalctl -u velopanel-api -n 100 --no-pager`
- Roll back data: stop the API, restore the backup, start again:

  ```bash
  sudo systemctl stop velopanel-api
  sudo cp /var/lib/velopanel/state.json.bak-YYYYMMDDHHMMSS /var/lib/velopanel/state.json
  sudo systemctl start velopanel-api
  ```

  (Use your actual backup filename: `ls /var/lib/velopanel/state.json.bak-*`)
- Never send your admin password or `/etc/velopanel/velopanel.env`
  contents to anyone.
