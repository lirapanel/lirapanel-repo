# Upgrade VeloPanel v0.7.0 → v0.8.0

Test VPS only. v0.8.0 is **not** a production release and is not yet
live-proven on a real VPS. Your websites, accounts, mailboxes, apps,
plugins, state and secrets are preserved by the upgrade.

New in v0.8.0: multi-PHP (per-website PHP 8.2/8.3/8.4 switching),
AI assistant with bring-your-own-key, cloud provider tokens +
Cloudflare DNS sync, custom RBAC roles, SSO settings/test skeleton,
and Apache/OpenLiteSpeed status + config-template preview (nginx
remains the live web server — see honest limits below).

## Before you start: back up

The installer backs up state/env/`secret.key` automatically (below),
but take your own copy first so rollback does not depend on one disk:

```bash
ssh root@YOUR_VPS_IP
mkdir -p /root/velopanel-backup-v0.7
cp -a /var/lib/velopanel/state.json /root/velopanel-backup-v0.7/
cp -a /var/lib/velopanel/secret.key /root/velopanel-backup-v0.7/   # keep private, 0600
cp -a /etc/velopanel/velopanel.env /root/velopanel-backup-v0.7/    # keep private, 0600
chmod 700 /root/velopanel-backup-v0.7
# Optional but recommended: website files + a database dump
# tar czf /root/velopanel-backup-v0.7/websites.tar.gz /var/www
# mysqldump --all-databases > /root/velopanel-backup-v0.7/all-databases.sql
```

Never share `secret.key`, `velopanel.env` or the agent token with
anyone (including in support messages/logs). Without `secret.key`,
secrets encrypted by the panel (gateway keys, backup-destination keys,
and new in v0.8.0: AI/cloud/SSO credentials) cannot be decrypted.

## Upgrade steps

```bash
# 1. Upload + unzip the new release next to the old one
scp velopanel-v0.8.0-vps-test.zip root@YOUR_VPS_IP:/root/
ssh root@YOUR_VPS_IP
cd /root && unzip velopanel-v0.8.0-vps-test.zip && cd velopanel-v0.8.0

# 2. Preview, then upgrade (same flags you installed with, plus any
#    new opt-ins you actually want)
sudo bash install.sh --dry-run
sudo bash install.sh
# optional new extras, only if you want them:
# sudo bash install.sh --with-php82 --with-php84   # adds ondrej/php PPA, see below
# sudo bash install.sh --with-apache               # stopped + template only
# sudo bash install.sh --with-openlitespeed        # records flag + manual steps
```

## What the installer does on upgrade

- Detects the existing install (`/var/lib/velopanel/state.json`).
- Backs up `state.json`, `/etc/velopanel/velopanel.env` and
  `secret.key` (0600, timestamped `.bak-…` copies) before changing
  anything.
- Does **not** regenerate the admin password; does not delete
  websites, accounts, databases, mailboxes, DNS zones, FTP configs,
  apps, plugins or keys.
- Preserves every existing `VELO_*` env value, and adds the new
  `VELO_PHP_ETC_ROOT=/etc/php` (the directory the panel scans for
  installed PHP versions) plus `VELO_WITH_APACHE` /
  `VELO_WITH_OPENLITESPEED` recording vars. If you set a custom
  `VELO_PHP_ETC_ROOT` earlier, your value wins — it is not reset.
- Replaces panel binaries + web UI and restarts panel services.
- New v0.8.0 state (AI settings, cloud tokens, custom roles, SSO
  settings, per-website PHP version) is additive: an old state file
  loads unchanged, with safe defaults (AI not configured, no cloud
  tokens, built-in roles only, SSO off, websites on the panel-default
  PHP).

## New flags — read before using

- `--with-php82` / `--with-php84`: Ubuntu 24.04's own repositories
  only ship PHP 8.3, so these flags add the **third-party
  `ondrej/php` PPA** (`add-apt-repository ppa:ondrej/php`) — only when
  the flag is given, never by default. That is a trust decision: a PPA
  can ship any package. Review it first and test on a throwaway VPS.
  `--with-php83` needs no PPA. Each flag installs `phpX.Y-fpm` +
  CLI/common + mysql/curl/gd/mbstring/xml/zip/intl/bcmath, and
  `phpX.Y-imagick` if available for that version (a miss is a warning,
  not a failed install). The panel default stays PHP 8.3 even if the
  PPA moves the `php` alternative (`update-alternatives --display php`).
- `--with-apache`: installs `apache2` + php-fpm proxy modules
  (`proxy`, `proxy_fcgi`, `setenvif`) and writes an **example**
  template at
  `/etc/apache2/sites-available/velopanel-website.conf.example`.
  Apache is left **stopped and disabled**, no site is enabled, nginx
  is **not** disabled and **no ports are changed**. nginx keeps
  port 80; starting Apache before a planned port switch will fail
  with "address already in use". Config templates only in v0.8.0.
- `--with-openlitespeed`: the installer does **not** install
  OpenLiteSpeed (it needs LiteSpeed's own apt repository) and does
  not pretend otherwise. It records `VELO_WITH_OPENLITESPEED=1` and
  prints manual steps. Until the real binary exists, the panel
  web-server page reports OpenLiteSpeed as not installed and only
  previews templates.

## Honest limits of the new features

- **AI is bring-your-own-key.** No key is bundled and no AI works
  until you paste your own provider key in the panel; usage is billed
  by your provider to you. The key is stored encrypted and never
  returned by the API. AI-proposed actions require your confirmation;
  do not approve an action you do not understand.
- **Cloud tokens are real credentials.** Use least-privilege,
  scoped tokens (read-only where possible), on test accounts first.
  Tokens are stored encrypted and masked, never shown again.
  Cloudflare DNS sync: always review the preview/diff before applying,
  and only on a test zone.
- **SSO is a skeleton.** Settings + connection test + login/callback
  flow are present for testing; do not make SSO your only way in.
  Keep the admin password login working until SSO is live-proven with
  your identity provider.
- **Apache/OpenLiteSpeed are templates/status only.** nginx still
  serves every website in v0.8.0.

## After upgrade

Hard-refresh the panel (Ctrl+Shift+R), confirm the footer/sidebar
shows v0.8.0, log in with your existing password, check an existing
website still loads, then run checklist tests **63–74** in
`docs/INSTALL-VPS.md` (multi-PHP switch, AI not-configured +
bring-your-own-key, cloud tokens, Cloudflare sync, custom roles, SSO
skeleton, Apache/OpenLiteSpeed templates).

## Rollback

1. Reinstall the v0.7.0 package the same way (`cd velopanel-v0.7.0 &&
   sudo bash install.sh` with your original flags). State written by
   v0.8.0 is additive, so v0.7.0 should load it and ignore new fields.
2. If state was damaged, restore your backup first, then reinstall:

   ```bash
   systemctl stop velopanel-api velopanel-agent
   cp -a /root/velopanel-backup-v0.7/state.json /var/lib/velopanel/state.json
   cp -a /root/velopanel-backup-v0.7/secret.key /var/lib/velopanel/secret.key
   cp -a /root/velopanel-backup-v0.7/velopanel.env /etc/velopanel/velopanel.env
   chmod 600 /var/lib/velopanel/state.json /var/lib/velopanel/secret.key /etc/velopanel/velopanel.env
   systemctl start velopanel-api velopanel-agent
   ```

   Restore `state.json` and `secret.key` **together** — a state file
   paired with the wrong `secret.key` cannot decrypt stored secrets.
3. Extra PHP versions / Apache installed by the new flags are not
   removed by rollback; they are harmless while nginx + PHP 8.3 serve
   sites (Apache stays stopped/disabled). Remove them by hand with
   `apt-get remove` only if you are sure nothing uses them. The
   `ondrej/php` PPA, if added, also stays until you remove it
   (`add-apt-repository --remove ppa:ondrej/php`).
