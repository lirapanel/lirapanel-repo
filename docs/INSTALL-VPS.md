# LiraPanel — Install on a VPS

> **Supported operating systems:** Ubuntu 22.04, Ubuntu 24.04, Ubuntu 26.04, Debian 11, Debian 12, Debian 13, AlmaLinux 8, AlmaLinux 9, CentOS 8 and CentOS Stream 9 are all supported. See `docs/OS-SUPPORT.md` for platform details.

## One-command installation

On a fresh supported VPS, as root:

```bash
curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --hostname=panel.yourdomain.com
```

Preview the installation first with `--os-info` or `--dry-run`, and add the feature flags you need. The manual steps below remain available for offline installations. This guide uses Ubuntu 24.04 as its example; on other supported operating systems, the installer selects the appropriate package manager, firewall and service names automatically.

Before placing a server into service, complete `docs/PRODUCTION-CHECKLIST.md` and verify the features you intend to offer.

| Operating system | Status |
| --- | --- |
| Ubuntu 22.04 | Supported |
| Ubuntu 24.04 | Supported |
| Ubuntu 26.04 | Supported |
| Debian 11 | Supported |
| Debian 12 | Supported |
| Debian 13 | Supported |
| AlmaLinux 8 | Supported |
| AlmaLinux 9 | Supported |
| CentOS 8 | Supported |
| CentOS Stream 9 | Supported |

## Current limitations

- **Billing:** Payment gateways do not process live charges in this release. Configure and verify your chosen provider before accepting payments.
- **Single sign-on:** Single sign-on is available as an additional sign-in method and should not be used as the sole login method.
- **Web servers:** Nginx serves websites by default. Apache and OpenLiteSpeed are available as status and template options; Apache remains stopped on port 80, and OpenLiteSpeed requires separate installation.
- **Email and DNS:** Deliverability and public DNS depend on correct PTR/rDNS, provider port policies, MX, SPF, DKIM, DMARC, NS and glue records.
- **Optional services:** Redis object caching requires a WordPress plugin, S3 backups require rclone and your own bucket, webmail configuration is manual, and plain FTP is unencrypted, so SFTP is preferred.

---

## 1. What VPS to buy

Buy (or create) a VPS with:

| Item | What you need |
|---|---|
| Operating system | A supported operating system (64-bit); see the table above |
| CPU | 2 vCPU or more |
| RAM | 4 GB or more |
| Disk | 40 GB or more |
| State | **Fresh and empty** — nothing else installed, no websites on it |

Any provider is fine (Hetzner, DigitalOcean, Vultr, Contabo, etc.).
**If you want to test email sending**, choose a provider that lets you
set **PTR/rDNS** for the IP and does **not block outbound port 25**
(or will unblock it on request) — ask before buying if unsure. Without
those two, receiving mail and IMAP can still work, but sending to
Gmail/Outlook will fail or land in spam. That is a provider limit, not
a panel bug.
When the VPS is ready, the provider shows you:

- the server **IP address** (example: `203.0.113.10`), and
- a **root password** (or an SSH key).

Write the IP address down. You will use it many times below.
In the examples below, replace `YOUR_VPS_IP` with your real IP address.

---

## 2. Point a test domain to the VPS (DNS)

Use a **test domain or subdomain** you own, for example
`test1.yourdomain.com`. Do not use a live client domain.

1. Open your domain's DNS settings (where you bought the domain,
   or Cloudflare if you use it).
2. Add an **A record**:
   - **Name / Host:** `test1` (for `test1.yourdomain.com`)
   - **Value / Points to:** your VPS IP address
   - **TTL:** leave the default (or 300 if you can choose)
3. If you use Cloudflare, set the cloud icon to **grey (DNS only)**,
   not orange, for this test record.
4. Save, then **wait**. DNS can take 5 minutes to a few hours to update.
   SSL (step 12 in the checklist) will fail until DNS is ready — that is
   normal, just wait and try again.

You can install LiraPanel while DNS is updating. You only need DNS ready
before you test the website and SSL.

---

## 3. Upload the LiraPanel zip to the VPS

You have a file like `lirapanel-v1.2.3-node.zip` on your computer.

**Option A — from your computer's terminal (Mac / Linux / Windows PowerShell):**

```bash
scp lirapanel-v1.2.3-node.zip root@YOUR_VPS_IP:/root/
```

It will ask for the root password. Type it and press Enter
(the password does not show while you type — that is normal).

**Option B — SFTP program:** connect with FileZilla / WinSCP to
`YOUR_VPS_IP` as user `root`, and upload `lirapanel-v1.2.3-node.zip` to `/root/`.

---

## 4. Log in to the VPS and unzip

```bash
ssh root@YOUR_VPS_IP
```

Then, on the VPS:

```bash
cd /root
apt-get update && apt-get install -y unzip
unzip lirapanel-v1.2.3-node.zip
cd lirapanel-v1.2.3
ls
```

You should see files like `install.sh`, `uninstall.sh`, `bin`, `web`,
`systemd`, `nginx`, `docs`, `LICENSE`, `README.md`, `VERSION`.

---

## 5. Preview first (dry run — changes nothing)

```bash
bash install.sh --dry-run
```

Read the output. It prints every step the real install will do,
but changes **nothing** on the server. If it looks fine, continue.

Preview with the optional features too, if you plan to use them:

```bash
bash install.sh --dry-run --with-dns --with-webmail
bash install.sh --dry-run --no-email --no-ftp   # websites only, no mail/FTP
bash install.sh --dry-run --with-node --with-redis --with-rclone  # developer/cache extras
bash install.sh --dry-run --with-php82 --with-php84 --with-apache  # v0.8.0: multi-PHP (PPA warning) + Apache template
bash install.sh --dry-run --with-php83 --with-openlitespeed        # v0.8.0: PHP 8.3 (no PPA) + OLS recorded only
bash install.sh --dry-run --with-postgres --with-mtls              # v0.9.0: PostgreSQL store (no password printed) + mTLS :8443
```

---

## 6. Run the real install

```bash
sudo bash install.sh
```

(If you logged in as `root`, `bash install.sh` also works.)

Optional: use your own admin login email instead of the default:

```bash
sudo bash install.sh --admin-email=you@yourdomain.com
```

### Panel hostname (v1.2.0)

Give the panel its own hostname — first point a DNS **A record** for
it (for example `panel.yourdomain.com`) at this server's IP, then:

```bash
sudo bash install.sh --hostname=panel.yourdomain.com
```

The installer stores the panel hostname, writes its nginx vhost and
issues free Let's Encrypt SSL for it. **Before installing anything**
it verifies the hostname's DNS A record points at this server: in a
terminal you can fix DNS and retry, skip SSL, or quit;
non-interactive runs stop (exit 4) with the exact A record to add
(`--skip-dns-check` continues anyway, `--without-ssl` skips SSL).
The install is only reported successful after
`https://panel.yourdomain.com:2087` verifies with the real
certificate (no browser warning). If SSL fails, the final box says
**NOT complete** with the exact reason (DNS, port 80/provider
firewall, nginx vhost/webroot, CAA or Let's Encrypt rate limit;
certbot log: `/var/log/lirapanel-certbot.log`) and retry steps, and
the installer exits non-zero. You can still enter the panel to fix
it: temporary `http://panel.yourdomain.com/` (no warning, not
encrypted — sign in only to fix SSL) or
`https://YOUR_VPS_IP:2087` (self-signed: browser warns "not secure",
click **Advanced → Proceed**), then **Settings → Panel Domain →
Issue SSL & enable HTTPS**, or re-run the installer with
`--hostname=panel.yourdomain.com`.

If you run the installer in a terminal **without** `--hostname`, it
asks for the panel hostname (press **Enter** to skip and use the
server IP). Automation / non-interactive runs never prompt: they
fall back to the server IP/hostname (add `--non-interactive` to make
that explicit). On upgrade, an existing panel hostname is kept
without asking; pass `--hostname=...` to change it.

### Feature flags (v1.0.0-rc5)

| Flag | Default | What it does |
|---|---|---|
| `--with-email` / `--no-email` | **email ON** | Postfix + Dovecot (IMAP/POP3) + OpenDKIM; opens 25, 587, 993, 995, 110, 143 |
| `--with-ftp` / `--no-ftp` | **FTP ON** | vsftpd, passive ports 40000–40100; opens 21 + 40000:40100 |
| `--with-dns` / `--no-dns` | DNS **OFF** | BIND9; opens 53 tcp+udp. Only useful after registrar NS/glue delegation |
| `--with-webmail` / `--no-webmail` | webmail **OFF** | Roundcube packages only; DB + vhost config still manual (below) |
| `--with-docker` / `--no-docker` | Docker **OFF** | docker.io for the Docker page. Warning: Docker published ports bypass UFW |
| `--with-node` / `--no-node` | Node **OFF** | Ubuntu `nodejs` + `npm` for Node.js apps (version may lag upstream LTS). App ports stay on 127.0.0.1 behind nginx — **not** opened in UFW |
| `--with-python` / `--no-python` | **Python ON** | `python3-venv` + `python3-pip` for Python apps (per-app venv) |
| `--with-redis` / `--no-redis` | Redis **OFF** | `redis-server` bound to 127.0.0.1 only; port 6379 **not** opened in UFW. WordPress needs an object-cache plugin too |
| `--with-rclone` / `--no-rclone` | rclone **OFF** | `rclone` for S3 backup uploads. Without it, backup upload to a destination fails clearly |
| `--with-rspamd` / `--no-rspamd` | Rspamd **OFF** | Spam filtering; Postfix milter wiring is a manual tested step (not auto-enabled) |
| `--with-clamav` / `--without-clamav` | ClamAV **ON** (rc23) | Malware scans; daemon ~1 GB RAM, large signature download |
| `--with-fail2ban` / `--without-fail2ban` | Fail2ban **ON** (rc23) | Bans IPs after repeated failed logins; jails + unban in Security |
| `--with-modsecurity` / `--no-modsecurity` | ModSecurity **OFF** | nginx WAF module + OWASP CRS, DetectionOnly config, not auto-enabled per site |
| `--with-php82` / `--no-php82` | PHP 8.2 **OFF** | `php8.2-fpm` + mysql/curl/gd/mbstring/xml/zip/intl/bcmath (+ imagick if available). ⚠️ Adds the third-party **ondrej/php PPA** — Ubuntu 24.04 only ships PHP 8.3 |
| `--with-php83` / `--no-php83` | PHP 8.3 pkgs **OFF** | Versioned `php8.3-fpm` + same extensions from Ubuntu repos (no PPA). Base install already includes PHP-FPM |
| `--with-php84` / `--no-php84` | PHP 8.4 **OFF** | `php8.4-fpm` + same extensions. ⚠️ Same **ondrej/php PPA** warning as PHP 8.2 |
| `--with-apache` / `--no-apache` | Apache **OFF** | `apache2` + php-fpm proxy modules + example template at `/etc/apache2/sites-available/lirapanel-website.conf.example`. Left **stopped/disabled**; nginx keeps port 80, no ports changed, no site enabled |
| `--with-openlitespeed` / `--no-openlitespeed` | OLS **OFF** | Records `LIRA_WITH_OPENLITESPEED=1` + prints manual install steps. Does **not** install OpenLiteSpeed (needs LiteSpeed's own apt repo) |
| `--with-postgres` / `--no-postgres` | PostgreSQL **OFF** | Installs `postgresql`, creates role/database `lirapanel` on 127.0.0.1:5432, generated password only inside `DATABASE_URL` in the 0600 env file (never printed, incl. dry-run). 5432 **not** opened in UFW. API migrates the JSONB store on first start. `--no-postgres` falls back to JSON, database kept. See `docs/POSTGRES-STORE.md` |
| `--with-mtls` / `--no-mtls` | mTLS **OFF** | Generates CA + server cert in `/etc/lirapanel/certs` only if absent (existing CA **never** overwritten), sets `LIRA_MTLS_ENABLED=1`/`LIRA_MTLS_ADDR=:8443`/`LIRA_TLS_CERT`/`LIRA_TLS_KEY`/`LIRA_CA_CERT`, opens 8443/tcp. Agents need a CA-signed client cert with CN matching the registered server. `--no-mtls` disables, certs kept. See `docs/MTLS-REMOTE-AGENTS.md` |

Examples:

```bash
sudo bash install.sh                          # websites + email + FTP (default)
sudo bash install.sh --with-dns               # + BIND9 DNS server
sudo bash install.sh --no-email --no-ftp      # websites only
sudo bash install.sh --with-webmail           # + Roundcube packages (manual config)
sudo bash install.sh --with-node --with-redis --with-rclone   # developer/cache/S3 extras
sudo bash install.sh --no-python              # skip Python venv support
sudo bash install.sh --with-php82 --with-php84  # multi-PHP (adds ondrej/php PPA — read warning first)
sudo bash install.sh --with-apache            # Apache stopped + template only (nginx keeps :80)
sudo bash install.sh --with-openlitespeed     # record flag + manual OLS steps (not installed)
sudo bash install.sh --with-postgres          # PostgreSQL JSONB state store (password only in env file)
sudo bash install.sh --with-mtls              # enforced agent mTLS on :8443 (enroll agents after)
sudo bash install.sh --with-postgres --with-mtls  # both v0.9.0 opt-ins
```

The installer will:

- install nginx, PHP-FPM, MariaDB, Certbot, UFW firewall and Fail2ban,
- by default also install Postfix, Dovecot, OpenDKIM and vsftpd
  (Postfix is preseeded so apt never stops at an interactive prompt),
- by default also install Python venv support; Node.js, Redis and
  rclone only with their `--with-*` flags (app ports and Redis 6379
  are never opened in the firewall — nginx proxies apps, Redis is
  localhost-only),
- create the app/plugin/cache directories (`/var/www/lirapanel-apps`,
  `/var/lib/lirapanel/plugins`, `/var/cache/nginx/lirapanel-fastcgi`)
  and write the env file, including `LIRA_PHP_ETC_ROOT=/etc/php`
  (where the panel looks for installed PHP versions) and the
  `LIRA_WITH_APACHE` / `LIRA_WITH_OPENLITESPEED` recording vars —
  existing env values are always kept on upgrade,
- only with `--with-php82`/`--with-php84`, add the ondrej/php PPA
  first (with a loud warning), then install each requested PHP
  version's FPM + extensions and start its `phpX.Y-fpm` service;
  only with `--with-apache`, install Apache, enable the php-fpm
  proxy modules, write the example template, then stop/disable
  Apache so it cannot take port 80 from nginx;
  `--with-openlitespeed` installs nothing — it records the flag and
  prints manual steps,
- only with `--with-postgres`, install PostgreSQL and create the
  `lirapanel` role/database (password only in the 0600 env file,
  5432 not opened; API runs the store migration on first start);
  only with `--with-mtls`, generate the CA/server certificate in
  `/etc/lirapanel/certs` if absent (never overwriting an existing
  CA), set the `LIRA_MTLS_*`/`LIRA_TLS_*`/`LIRA_CA_CERT` env vars,
  open 8443/tcp and print agent enrollment steps,
- create the `vmail` system user (uid/gid 5000) that owns all mailboxes,
- install LiraPanel to `/opt/lirapanel`,
- create the admin account and a secret agent token,
- start everything, open the firewall ports for the features you chose,
- check that the panel (and mail/DNS/FTP services) answer, and
- print a final box with your panel address, features and password.

### If you used `--with-webmail` (manual steps, clear)

Roundcube is **not** configured automatically. To finish it by hand:

1. `sudo dpkg-reconfigure roundcube-core` — create its database.
2. Edit `/etc/roundcube/config.inc.php`: IMAP `localhost:143`,
   SMTP `localhost:587`, login with the full mailbox address.
3. Add an nginx + PHP-FPM vhost for `/usr/share/roundcube`
   (for example `webmail.yourdomain.com`), point its DNS to the VPS,
   and issue SSL for it.
4. Open the webmail address and log in with a mailbox you created
   in the panel. If any step fails, send to support the exact error —
   do not guess-edit config files.

It takes a few minutes. Do not close the window while it runs.

### ⚠️ Save the printed password immediately

At the end you will see a box like:

```
╔══════════════════════════════════════════════════════════════════
║  ✓ LiraPanel v1.2.3 installed successfully
║
║  Admin URL:    https://panel.yourdomain.com:2087
║  User URL:     https://panel.yourdomain.com:2083
║  Username:     admin
║  Password:     XxXxXxXxXxXxXxXxXxXx
║  WebMail URL:  https://panel.yourdomain.com:2083/webmail/
║
║  Admin email (also works for sign-in): admin@example.com
╚══════════════════════════════════════════════════════════════════
Thank you for choosing LiraPanel — Free & Open Source Web Control | https://lirapanel.com
```

(Without a panel hostname the same box shows your server IP instead.
Sign in with **Username: `admin`** and the printed password — the
admin email works too.)

**Copy the admin password into a safe place right now** (password manager
or a private note). It is shown **only once** and is not written to the
install log. Change it after login: Settings -> Change password. If you
lose it, tell Muse — do not delete anything.

If you run the installer again later (upgrade or repair), it detects the
existing install and keeps your password: it prints
"existing install detected, admin password unchanged".

---

## 7. Open the panel and log in

1. In your browser, open: `https://YOUR_VPS_IP:2087`
2. Log in with the admin email and the password you saved.

> The panel address starts with `http://` (not `https://`) for now.
> That is expected in v0.9.0 until a domain + SSL is set up for the panel
> itself. One more reason this is test-only: do not reuse an important
> password here, and keep the generated password safe.

---

## 8. Test checklist (do these 94 tests in order)

Write down ✅ pass or ❌ fail for each one, plus any error message you see.
Send the list back to Muse when you finish.

1. **Login** — You can log in at `https://YOUR_VPS_IP:2087` with the admin
   email and saved password, and the dashboard opens.
2. **Real metrics** — The dashboard CPU / RAM / disk numbers look real
   for your VPS (not zero, not fake), and they change a little when you
   reload the page.
3. **Add a website** — Add a website using your test domain from step 2
   (example `test1.yourdomain.com`). It finishes without an error.
4. **Open the domain** — Open `http://test1.yourdomain.com` in your
   browser. You see the new website's default page (not an nginx error).
   *If you see an old page or nothing, DNS may still be updating — wait
   and try again.*
5. **Edit the home page** — In the panel's file manager (or editor), open
   the website's `index` file, change some text, save, then reload the
   domain in your browser. Your new text shows.
6. **PHP test** — Create a file named `info.php` in the website with this
   one line: `<?php phpinfo(); ?>` — then open
   `http://test1.yourdomain.com/info.php`. You see the purple PHP info
   page. (Delete `info.php` after the test.)
7. **Create a database** — In the panel, create a database and a database
   user for the website. It finishes without an error and shows the
   database name, user and password.
8. **Backup** — Run a backup of the website from the panel. It finishes
   and the backup appears in the backup list with a size and date.
9. **Restore** — Change the home page text again, then restore the backup
   from test 8. Reload the domain: the text is back to what it was at
   backup time.
10. **Suspend / activate** — Suspend the website in the panel, then open
    the domain: it should show a suspended page (or stop loading).
    Activate it again and confirm the website comes back.
11. **SSL certificate** — *Only after DNS is ready (step 2).* In the
    panel, issue an SSL certificate for the test domain. Then open
    `https://test1.yourdomain.com` — it loads with a padlock and no
    browser warning. *If SSL fails, DNS is probably not ready yet: wait
    30–60 minutes and try again.*
12. **Restart nginx from the panel** — Use the panel's service controls
    to restart nginx. The panel and the test website still load after.
13. **Cron job** — Add a simple cron job in the panel (for example, run
    every hour). It saves and appears in the cron list without an error.
14. **Firewall page** — Open the firewall page in the panel. It loads and
    shows the current rules (22, 80, 443, 2087, 2083, 8080-redirect, plus mail ports
    25/587/993/995/110/143 and FTP 21 + 40000:40100 if enabled;
    53 only with `--with-dns`).
15. **Change admin password** — Settings: change the admin password,
    log out, log in with the new password. (Keep it saved safely.)
16. **Add a customer** — Users page: add a customer on the Starter plan
    (leave password blank, save the generated password). Log out, log in
    as the customer: you should see only their data (no websites yet),
    and be asked to change the password (Settings).
17. **Plan limit** — As admin, add 1 website assigned to that customer,
    then try a 2nd: the panel should refuse (Starter = 1 website).
18. **Suspend customer** — Suspend the customer: their website shows the
    suspended page and the customer cannot log in. Activate again.
19. **Subdomain** — Domains page: add subdomain `blog` under your test
    domain, add its DNS A record, open it: separate default page.
20. **Alias + redirect** — Add an alias domain (same site) and a redirect
    domain (301 to your test domain); open both after DNS updates.
21. **WordPress one-click** — WordPress page: install on a fresh website.
    Open the site and `/wp-admin`, log in with the shown credentials.
22. **PHP settings** — Settings page: set memory 512 MB, turn phpinfo on,
    save, open `http://yourdomain/lira-phpinfo.php` (memory_limit 512M),
    then turn phpinfo OFF again.
23. **Logs + usage** — Settings page: view error/access logs and check
    usage; numbers should look real.
24. **Panel domain + SSL** (optional) — Point `panel.yourdomain.com` DNS
    to the VPS, set it in Settings, issue panel SSL, open
    `https://panel.yourdomain.com`.
25. **Mail/DNS/FTP services running** — In SSH run:
    `systemctl is-active postfix dovecot opendkim vsftpd`
    (add `bind9` if you used `--with-dns`). All should print `active`.
    If one prints `failed`, run `journalctl -u <name> -n 50 --no-pager`
    and send to support the output. *(Skip if you installed `--no-email
    --no-ftp` and without `--with-dns` — mark N/A.)*
26. **Create a mailbox** — In the panel's Email page, create a mailbox
    on your test domain (example `hello@test1.yourdomain.com` or your
    domain), save the shown password. Also create an alias/forwarder
    (example `info@...` → the mailbox) if the panel offers it.
    Try creating one more mailbox than your plan allows: the panel
    should refuse with a clear quota message.
27. **Publish mail DNS records** — In your DNS (registrar/Cloudflare,
    or the panel DNS page if delegated), add the records the panel
    shows for the domain: **MX** → mail hostname, **SPF** TXT,
    **DKIM** TXT (the panel generates the key), **DMARC** TXT.
    Wait for DNS, then check in SSH, for example:
    `dig +short MX yourdomain.com` and
    `dig +short TXT yourdomain.com`. *Without these records, sending
    will land in spam — that is expected, not a panel bug.*
28. **PTR/rDNS + port 25** — In your VPS provider panel, set the
    reverse DNS (PTR) of the server IP to your mail hostname
    (example `mail.yourdomain.com`, which must itself resolve back
    to the IP). Confirm outbound port 25 is allowed (ask the
    provider if mail will not leave). Write down what the provider
    allows — Muse needs this to judge test 29 fairly.
29. **Send email out** — Log in to the mailbox with a mail app
    (Thunderbird/phone): IMAP `mail.yourdomain.com` port **993** SSL,
    SMTP port **587** STARTTLS, username = full mailbox address.
    Send a message to an outside address you own (Gmail etc.).
    Check: does it arrive? Inbox or spam? Open "Show original" in
    Gmail: SPF/DKIM/DMARC should say **PASS**. Report exactly what
    you see — spam-folder delivery on a brand-new IP is common.
30. **Receive email in** — Reply from the outside address to your
    mailbox, and also send to the alias from test 26. Both should
    arrive in the mailbox (check IMAP in the mail app; POP3 port
    **995** SSL / **110** plain is optional to test). Wrong mailbox
    password must be rejected by IMAP and SMTP.
31. **FTP account** — In the panel, create an FTP account for a
    website, save the password. Connect with FileZilla: host = server
    IP or domain, port **21**, passive mode. Upload a small file,
    confirm it appears in the website (file manager / browser), and
    confirm you **cannot** browse above the website folder (chroot).
    Wrong FTP password must fail. *(N/A if `--no-ftp`.)*
32. **DNS server** — *Only if you installed `--with-dns`; else mark
    N/A.* In the panel DNS page, create/edit a zone for a test domain
    and add an A record. Check BIND answers directly:
    `dig @YOUR_VPS_IP test1.yourdomain.com`. Note clearly: the
    public internet will only use this DNS after you set **NS + glue
    records at the registrar** — do that only for a throwaway domain,
    and expect hours for delegation to spread.
33. **Security basics** — Firewall page shows only the expected ports
    open. Add an SSH public key in the panel (Security/SSH page),
    confirm you can SSH in with that key, then remove the key and
    confirm it no longer works. Suspend the test customer from
    test 18 again briefly: note what happens to their panel login,
    website, mailbox and FTP login, then activate them again.
    Report exactly what you observed.
34. **Two-factor authentication (2FA)** — In Settings/Security,
    enable 2FA for the admin, scan the QR code with an authenticator
    app, and **save any recovery codes** the panel shows. Log out,
    log in: password alone must NOT be enough — the 6-digit code is
    required. A wrong code must be rejected; the correct code logs
    you in. Then decide: keep 2FA on (recommended) and keep the
    recovery codes safe, or disable it in Settings with your password.
35. **Webmail** — *Only if you installed `--with-webmail` and did the
    manual steps in section 6; else mark N/A.* Open the webmail
    address, log in with the mailbox from test 26, send and receive
    one message. Report any database/vhost error exactly as shown.
36. **Mailbox survives panel restart** — In SSH:
    `systemctl restart lirapanel-api postfix dovecot`. Wait a minute,
    log in to the panel and the mailbox again; old mail is still there.
37. **Upgrade safety (optional, if upgrading)** — If this was a
    v0.5.0 → v0.7.0 upgrade, confirm old websites, customers,
    databases and the admin password still work, and that the
    installer printed the state + env (+ secret.key) backup paths.
    See `docs/UPGRADE-v0.5-to-v0.6.md`.
38. **Docker** — *Only if you installed `--with-docker`; else open the
    Docker page and confirm it clearly says Docker is not installed
    with the install command, then mark N/A.* Create container
    `test-nginx`, image `nginx:alpine`, port `8081:80`. Open
    `http://YOUR_VPS_IP:8081` — nginx welcome page. View logs, stop,
    start, restart, then remove the container. Note: Docker ports
    bypass UFW — remove the test container when done.
39. **Monitoring history + alerts** — Monitoring page: after a few
    minutes the CPU/RAM/disk history chart has data. Add alert rule
    "CPU above 1%" — within ~1 minute an alert event fires; delete the
    rule. Set a webhook (e.g. a webhook.site URL) + your email in
    Notifications, click **Send test**, confirm both arrive (email
    needs the mail stack + working outbound mail).
40. **Uptime check** — Monitoring page: add an uptime check for your
    test website — status **up**. Add one for `http://127.0.0.1:1/` —
    status **down**. Delete the down check.
41. **Marketplace Joomla** — Marketplace page: install Joomla into a
    fresh test website, save the shown database credentials, open the
    site + `/installation/`, create the admin, delete the
    `installation` folder. Try installing Ghost — the panel must
    clearly say the recipe is coming, not fake it.
42. **Billing invoice** — Billing page: create an invoice for the test
    customer (amount 9.99, due yesterday). Click **Checkout** with no
    gateway keys — it must say no gateway configured, no fake charge.
    Mark it paid manually. Create a subscription for the customer on
    their plan; pause and resume it.
43. **Billing auto-suspend (optional)** — Turn auto-suspend ON with
    grace 0 days, create another invoice due yesterday, wait ~5
    minutes: invoice becomes **overdue** and the customer is
    suspended. Mark paid: customer is active again. Turn
    auto-suspend back OFF if you do not want it.
44. **Remote server registry** — Servers page: register a fake remote
    server, copy the one-time token. From any machine run:
    `LIRA_PANEL_URL=https://YOUR_VPS_IP:2087 LIRA_AGENT_TOKEN=<token> ./lirapanel-agent heartbeat`
    (agent binary is in the release `bin/` folder). The server flips
    to **online** with metrics. Wait 4 minutes without heartbeats: it
    shows **offline**. Rotate the token: the old token must fail.
    (Use HTTPS panel URL in real use — HTTP sends the token in clear.)
45. **Support ticket** — Log in as the test customer, create a ticket.
    Log in as admin, reply, close it. Customer sees the reply and
    closed status, and cannot see other customers' tickets.
46. **Reboot test** — Restart the whole VPS from your provider's control
    panel (or run `reboot` in SSH). Wait 2–3 minutes, then open
    `https://YOUR_VPS_IP:2087` again and log in. The panel, your test
    website, mailbox (IMAP) and FTP come back by themselves, with no
    manual fixing.
47. **Node app** — *Only if you installed `--with-node`; else open the
    Developer page, create a Node app, and confirm it fails clearly
    (no fake running state), then mark N/A.* In SSH run
    `node --version` and write it down. Developer page: create app
    `hello-node`, runtime Node, domain `app.yourdomain.com` (DNS A
    record to the VPS first), port 3000. Deploy a small public Git
    repo with an `npm start` server that listens on `PORT`, or use
    the start preset your repo needs. Open `https://app.yourdomain.com`
    (issue SSL if offered) — your app answers through nginx. Confirm
    `http://YOUR_VPS_IP:3000` does **not** answer from outside (app
    ports are localhost-only). View logs, restart the app, confirm it
    comes back.
48. **Python app + deployment rollback** — Developer page: create a
    Python app on another subdomain (port 8000), deploy a small public
    repo (gunicorn/uvicorn preset), open the domain. Then deploy a
    second commit/branch that changes the page text, confirm the new
    text, click **Rollback to this** on the first deployment, and
    confirm the old text returns. For a private repo, confirm it
    fails without a deploy key and works after adding the server's
    read-only deploy key in GitHub/GitLab.
49. **Cache toggles + purge** — *Redis part only with `--with-redis`;
    else confirm Cache & Backups clearly says Redis is not installed
    with the install command.* Cache & Backups page: status shows
    Redis running (localhost only — `redis-cli -h YOUR_VPS_IP ping`
    from your computer must **fail**). For your WordPress test site,
    enable Redis object cache + FastCGI cache, save, activate an
    object-cache plugin in wp-admin, load the site twice. Change a
    page title, click **Purge cache now**, reload: new title shows.
50. **Backup schedule** — Cache & Backups: add a daily schedule for
    the test website, retention 3, enabled. Click **Run now**: a new
    backup appears in the Backups list. Delete the schedule; the
    backup itself stays.
51. **S3 destination + upload** — *Only with `--with-rclone` and a
    real S3-compatible bucket you own; else confirm upload fails
    clearly without rclone and mark N/A.* Add the destination
    (bucket-scoped keys, never root cloud keys), upload the backup
    from test 50, and confirm the object exists in the bucket.
    Wrong secret key must produce a clear error, not fake success.
52. **Backup encrypt** — Encrypt a throwaway backup with a long
    passphrase (save it in your password manager). Confirm the panel
    marks it encrypted. Note clearly: without that passphrase the
    backup cannot be restored — there is no recovery.
53. **Plugin manifest** — Plugins & Remote: paste a test plugin
    manifest JSON, fill fields, install. It must start **disabled**.
    Enable it, issue a token (shown once — save it), disable it,
    remove it. A manifest with a wrong checksum/signature must be
    refused with a clear error.
54. **Remote job + job secret + CSR** — *Needs the remote server from
    test 44 online; else mark N/A.* Generate/rotate the job secret
    (shown once), queue an allow-listed job (for example the
    service-restart command the panel offers) and watch it complete
    in the jobs list; a non-allow-listed command must be refused.
    On the remote machine create a CSR
    (`openssl req -new -newkey rsa:2048 -nodes -keyout agent.key -out agent.csr -subj "/CN=agent"`),
    paste it into the CSR helper, and save the returned certificate
    next to `agent.key`. Note: mTLS is prepared, not yet enforced —
    HTTPS + job secret are today's protection.

55. **White-label** — API & Branding > White-label: change panel name +
    colours + login message, save, refresh: sidebar/login show your
    brand. Change back to LiraPanel if you prefer.
56. **API token + CLI** — API Tokens: create token (read+websites),
    copy it (shown once). On your computer/VPS run
    `LIRAPANEL_URL=https://SERVER_IP:2087 LIRAPANEL_TOKEN=vpat_... lirapanel status`
    and `lirapanel websites list`. Revoke the token: CLI must fail 401.
57. **Sessions** — API & Branding > Sessions: your session is listed
    with IP/browser. Sign in from a second browser, then
    "Sign out other sessions": second browser must be logged out.
58. **Deliverability** — Email Tools: check your mail domain. MX/SPF/
    DKIM/DMARC/PTR results must match reality (fix DNS as shown).
59. **Mail logs + rate limit** — Load mail log (or clear "not
    readable" note). Set outbound limit 100/hour, save.
60. **Marketplace Drupal/Nextcloud/Ghost** — Install Drupal into a
    test subdomain, finish its web installer. Same for Nextcloud
    (needs more RAM). Ghost needs `--with-docker`: install into a
    test subdomain, open `/ghost/` admin setup.
61. **Security v2** — Compute integrity checksums and compare with
    `SHA256SUMS` in the release folder. Malware scan: without
    `--with-clamav` it must say ClamAV not installed (clear 501);
    with it, scan a test site and confirm clean/infected report.
62. **Resource usage** — API & Branding > Resource Usage: disk used
    vs plan per website, warning badges at 80%/100%.
63. **Multi-PHP versions list** — Re-run the installer with the PHP
    versions you want (for example
    `sudo bash install.sh --with-php82 --with-php84`; note the
    ondrej/php PPA warning, or use `--with-php83` for no PPA). In
    the panel, open the PHP versions page/list: installed versions
    show as available with their FPM service/socket, and a version
    you did **not** install shows clearly as not installed (with
    the installer flag to add it) — never as fake-available. Check
    on the VPS: `ls /etc/php` matches what the panel shows.
64. **Switch a website's PHP version** — Pick a test website, note
    its current PHP version, switch it to another installed version
    (for example 8.3 → 8.2), save, and open the site: it must still
    load. Confirm the real version with a temporary `phpinfo()` page
    or the panel's PHP info, then switch back to 8.3 and confirm
    again. Delete the phpinfo page afterwards. Switching to a
    version that is not installed must be refused clearly.
65. **AI not configured (clear state)** — Before adding any key,
    open the AI assistant page: it must clearly say AI is not
    configured / bring your own key, and must **not** invent an
    answer. Sending a chat message in this state gives a clear
    "not configured" error, not a fake reply.
66. **AI bring-your-own-key** — Paste **your own** AI provider key
    in AI settings (test key/limits if your provider offers them),
    save: the key is shown masked/never returned in full. Ask a
    simple question (for example "how do I add a website?") and
    confirm a real answer arrives. Wrong/revoked key must give an
    clear provider error. Remove the key afterwards if this is a
    throwaway test; remember usage is billed to your provider account.
67. **AI actions need confirmation** — Ask the AI for something that
    proposes an action (for example restarting a service or creating
    a backup, if offered): the panel must show the proposed action
    and wait for your explicit confirmation — nothing runs by
    itself. Cancel once (nothing happens), then confirm once on a
    harmless action and check the result. A destructive request must
    be refused or require clear confirmation, never run silently.
68. **Cloud provider token** — Open Cloud: providers list loads.
    Add a **least-privilege, scoped** token from a test account
    (read-only if possible): it is stored masked and never shown in
    full again. A deliberately wrong token must give an clear
    provider/auth error, not a fake success. Delete the token after
    the test if it was only for testing.
69. **Cloud servers list** — With the token from test 68, list the
    provider's servers: real servers (or an clear empty list)
    appear, read-only. Without any token, the page must say no
    provider is connected instead of inventing servers. Do not
    create/delete real cloud servers for this test unless you mean
    to pay for them.
70. **Cloudflare DNS sync** — Connect a Cloudflare token scoped to
    a **test zone only**. Run DNS sync in preview/diff mode first:
    review exactly which records would be added/changed/removed.
    Apply only if the diff is exactly what you expect, then check
    the records in Cloudflare and with `dig`. Never test this on a
    live client zone.
71. **Custom roles (RBAC)** — Create a custom role with only a small
    permission subset (for example websites read-only), assign it to
    a test user, and log in as that user: allowed pages work, and a
    denied action (for example deleting a website or opening admin
    settings) is refused with a clear permission error (403), not
    just hidden in the menu. Remove the role assignment afterwards.
72. **SSO skeleton** — Open SSO settings: save your identity
    provider's test settings (or dummy values), run the connection
    test, and confirm the result is clear (success only with real
    reachable settings; a clear error with dummy values). If you
    have a real test IdP, try the SSO login/callback flow in a
    private browser window. **Keep admin password login working** —
    SSO (now with JWKS id-token verification) is still not your only way in.
73. **Apache template preview** — Install with
    `sudo bash install.sh --with-apache` (or mark N/A): Apache is
    installed but `systemctl is-enabled apache2` shows disabled and
    it is not running; your websites still load through nginx on
    port 80. In the panel web-server page, preview the Apache
    config template for a test website: it shows a VirtualHost with
    the PHP-FPM proxy socket and the port-80 conflict warning, and
    previewing changes nothing live. Do not start Apache while
    nginx owns port 80.
74. **OpenLiteSpeed template/status** — Run
    `sudo bash install.sh --with-openlitespeed` (or mark N/A): the
    installer records the flag and prints manual steps but does
    **not** claim OLS is installed. The panel web-server page shows
    OpenLiteSpeed as not installed (until you install it manually
    from LiteSpeed's repo) and can preview an OLS template;
    websites keep loading through nginx unchanged.

75. **mTLS handshake (enforced)** — *Only with `--with-mtls` (else
    N/A).* Enroll a test remote server exactly as in
    `docs/MTLS-REMOTE-AGENTS.md`: CSR CN must match the registered
    server name/hostname, issue the certificate, set agent env
    `LIRA_PANEL_URL=https://YOUR_PANEL_HOST:8443`,
    `LIRA_AGENT_TLS_CERT` / `LIRA_AGENT_TLS_KEY` / `LIRA_AGENT_TLS_CA`,
    restart the agent: heartbeat/jobs work over `:8443`. Then prove
    enforcement: `openssl s_client -connect YOUR_PANEL_HOST:8443
    -CAfile ca.crt` **without** a client certificate must be refused,
    and the same command **with** `-cert agent.crt -key agent.key`
    must connect. A certificate with a wrong CN must also be refused.
76. **mTLS revocation** — *Only with `--with-mtls`.* Revoke the test
    agent certificate by serial in the panel (System → mTLS /
    server certificate details). The agent's next connection must be
    refused at the handshake and heartbeat must stop; the panel
    itself (`:2087` admin / `:2083` user) keeps working; old `:8080` redirects to `:2087`. Also rotate the enrollment token
    + job secret. Do not un-revoke: re-issue from a new CSR to bring
    the server back (that is test 77).
77. **mTLS rotation** — *Only with `--with-mtls`.* Generate a new
    agent key + CSR, issue a new certificate, deploy it, restart the
    agent: heartbeat/jobs work again on the new certificate. Revoke
    the old serial and confirm the old certificate is refused.
    Also re-run `sudo bash install.sh --with-mtls` once and confirm
    the existing CA in `/etc/lirapanel/certs` is **reused, not
    overwritten** (same CA fingerprint before/after:
    `openssl x509 -in /etc/lirapanel/certs/ca.crt -noout -fingerprint -sha256`).
78. **PostgreSQL store restart persistence** — *Only with
    `--with-postgres` (else N/A).* Panel System → Store shows
    PostgreSQL (JSONB), schema version and revision (never a
    password). Create a marker (for example a test customer or
    website), then `systemctl restart lirapanel-api`, log in again:
    the marker and your existing accounts/websites are still there.
    Reboot the VPS if you can and check once more. Confirm
    `systemctl is-active postgresql` is active and port 5432 is
    **not** open in `ufw status`. Never paste `DATABASE_URL` anywhere.
79. **SSO JWKS id-token verify** — With your real test identity
    provider configured in SSO settings, run the id-token
    verification (`POST /api/v1/sso/verify-id-token` via the panel
    SSO test flow): a genuine token verifies (signature via JWKS +
    issuer/audience/expiry), and a tampered/expired token or dummy
    settings give an clear failure, never a fake success. Without a
    real IdP, mark N/A and confirm dummy values fail clearly.
    **Keep admin password login working** either way.
80. **Plugin signing + unsigned block** — Generate a publisher
    keypair in the panel (private key shown **once** — save it in a
    password manager, never send it to Muse), register the
    publisher, sign a test plugin manifest, and install the signed
    plugin: it installs (disabled, as always). Then turn on
    **require signed plugins** in signing settings and try installing
    the same plugin **unsigned** (or signed by an unregistered key):
    it must be refused with a clear error. Turn the setting back off
    only if you understand the risk; delete the test plugin/publisher.
81. **Rate limit 429** — Trigger the login/API rate limit safely on
    your own test panel (for example repeated wrong-password logins
    for a throwaway test user, not your real admin): after the limit
    you must get an clear **429** response (not a crash, not a
    silent lockout forever), and normal login must work again after
    the window passes. Note how many attempts it took and the exact
    message. Do not rate-limit-test anyone else's server.
82. **Security headers / CSP** — Load the panel and check response
    headers (browser dev tools → Network → the panel document, or
    `curl -sI https://YOUR_VPS_IP:2087/`): security headers and a
    Content-Security-Policy are present, and the panel still works
    normally (login, dashboard, file manager, plugin widget if any).
    Report any page that breaks with the exact console error —
    do not disable CSP blindly.
83. **Versions page** — Open System → Versions: panel/API/agent show
    **0.9.0**, and nginx/PHP/MariaDB (and PostgreSQL if installed)
    versions look real for your VPS — components you did not install
    are shown clearly as absent, not invented. Compare one value
    with SSH (for example `nginx -v` or `php --version`).
84. **Manual update check** — Run System → Check for updates: it
    reports clearly whether a newer release exists (or that you are
    current / the feed is unreachable). Confirm nothing was
    downloaded or installed automatically — the check is manual and
    check-only; upgrading stays the zip + `install.sh` flow.
85. **Config export (encrypted)** — Export the panel config with a
    strong test passphrase: you get an encrypted bundle file. Open
    it in a text editor: it must **not** contain readable secrets,
    passwords or keys. Store the bundle + passphrase like
    `secret.key`; never send either to Muse. Note: there is no
    recovery if you forget the passphrase.
86. **Config import** — Import the bundle from test 85 with the
    **wrong** passphrase first: it must be refused clearly and
    change nothing. Then import with the correct passphrase
    (preview/dry-run first if offered): it succeeds and the panel
    still logs in and shows your data. If you changed a setting
    between export and import, confirm the imported value wins as
    documented. Delete the test bundle afterwards if it was only
    for testing.
87. **Acceptance script (read-only)** — Run
    `bash scripts/acceptance-test.sh` on the VPS: health/version
    (must say 1.0.0-rc3), login, metrics, services and isolation
    checks print PASS, summary FAIL=0. Send the log file back.
88. **Acceptance script (full)** — Run it again with
    `--create-test-records`: test website + docroot/vhost, DNS,
    database, mailbox (or clear SKIP), backup + restore and
    cross-account isolation PASS, records cleaned up afterwards.
89. **Queue worker** — Developer page > Queue workers: create a
    `laravel-queue` (or node/python) worker pointing at a real
    site/app folder. It shows running, Logs work, Restart works,
    Delete removes the unit but not your files. A working
    directory outside the web/app roots must be refused.
90. **Ruby/Go/Bun presets** — If you installed `--with-ruby` /
    `--with-golang`, create a small app with each runtime preset;
    without the runtime installed the app must fail clearly in
    logs, not fake-run. Bun only after manual Bun install.
91. **FastCGI cache survives** — Enable FastCGI cache on a PHP
    site, then change its PHP settings (or suspend + activate):
    the site still works and the cache toggle still shows on —
    no need to toggle off/on any more. Purge still works.
92. **Marketplace MediaWiki/OpenCart** — Install each onto a test
    domain: files + database + config are created and the web
    installer/setup page opens. PrestaShop/Moodle still say
    "recipe coming" clearly.
93. **SSO id_token** — Only if you configured SSO: login via the
    provider succeeds for an existing panel user; a user whose
    provider email has no panel account is refused. Keep local
    admin login working either way.
94. **Remote website create** — Only with a second enrolled
    server/agent: queue `website.create` for a test domain; on
    the agent the site is enabled and nginx reloaded, so the
    domain answers (DNS pointing there) without manual steps.

---

## 8A. Acceptance test script (run this, send the log back)

Alongside the manual checklist above, run the automated acceptance
test **on the VPS itself** (from the unzipped release folder). It
checks the panel API end to end and writes a log file you send back —
the log contains **no passwords or tokens**.

```bash
cd ~/lirapanel-v1.0.0-rc5   # the folder you unzipped
bash scripts/acceptance-test.sh                        # read-only checks
bash scripts/acceptance-test.sh --create-test-records  # full test
```

- It asks for the admin password (or set `LIRA_ACCEPT_PASSWORD=...`
  in front of the command). The password is never printed or logged.
- **Read-only mode** (no flag) creates nothing: health/version, login,
  metrics, services, websites list, unauthenticated-isolation and the
  SSL-endpoint check.
- **`--create-test-records`** additionally creates and then cleans up:
  a test website (`accept-test.example.com`, docroot + nginx vhost
  verified on disk), a DNS zone + record, a database, a mailbox
  (SKIP with a note if email is disabled), a backup + restore onto
  the test site, and a test customer account for the cross-account
  isolation check. Add `--keep` to leave the records in place.
- It refuses real domains by default; `--allow-real-domain` overrides
  that. It **never requests a real SSL certificate** unless you pass
  `--ssl-domain YOUR.DOMAIN` (DNS must point at this VPS and port 80
  must be open — see section 2).
- Every check prints `PASS`, `FAIL` or `SKIP`, then a summary like
  `SUMMARY: PASS=22 FAIL=0 SKIP=4`. Exit code is non-zero if anything
  FAILs. Send back the whole log file it names
  (`lirapanel-acceptance-*.log`, or your `--log FILE`), especially any
  FAIL lines exactly as printed. `bash scripts/acceptance-test.sh
  --help` lists all options (`--panel-url`, `--email`, `--domain`, …).

How complete the panel clearly is, module by module:
`docs/PRD-COVERAGE.md`.

---

## 9. Troubleshooting

| Problem | Likely cause | What to do |
|---|---|---|
| Panel page `https://YOUR_VPS_IP:2087` does not open | Your cloud provider has its own firewall blocking port 2087 | In the provider's control panel, open **TCP ports 80, 443, 2087 and 2083** (8080 optional, redirect only) in the firewall / security group. The installer already opened them inside the VPS (UFW), but the provider firewall is separate. |
| Test domain does not open, or SSL fails | DNS has not updated yet, or the A record points to the wrong IP | Check the A record value is exactly your VPS IP, Cloudflare cloud is grey (DNS only), then wait 30–60 minutes and try again. Do not keep retrying SSL every minute — Let's Encrypt has rate limits. |
| Installer stops with an OS error | The VPS is not Ubuntu 24.04 | Rebuild the VPS with **Ubuntu 24.04**. (Debian 12 can be forced with `sudo bash install.sh --force`, but it is not fully tested.) |
| Installer health check fails / panel not answering | The API service did not start | Run: `journalctl -u lirapanel-api -n 100 --no-pager` and send the output to Muse. Also check the agent: `journalctl -u lirapanel-agent -n 50 --no-pager` |
| Website shows an nginx error page | nginx config problem | Run: `nginx -t` — it prints the file and line with the problem. Send that output to Muse. Do not edit the files by hand unless Muse asks. |
| You lost the admin password | It is only shown once, on purpose | Do not reinstall or delete anything. Tell Muse — the password can be reset from the server. |
| SSH stopped working after install | Your SSH uses a non-standard port and the firewall closed it | Use your provider's web console to log in, then run: `sudo ufw allow YOUR_SSH_PORT/tcp` |
| Mail sends but lands in spam / is rejected | Missing PTR/rDNS, SPF, DKIM or DMARC, or a brand-new IP with no reputation | Set PTR at the provider, publish MX/SPF/DKIM/DMARC exactly as the panel shows, wait for DNS, check "Show original" in Gmail for PASS/FAIL. New IPs often need warm-up — report the exact result to Muse. |
| Mail never leaves the server | Provider blocks outbound port 25 (very common) | Ask the provider to unblock port 25, or note it as a provider limit. Check the queue: `mailq` and `journalctl -u postfix -n 50 --no-pager`. |
| Cannot log in to IMAP/SMTP | Wrong username (must be the full mailbox address), wrong port/SSL setting, or Dovecot down | IMAP 993 SSL, SMTP 587 STARTTLS, username = full address. Check: `systemctl is-active dovecot postfix`. |
| FTP connects but listing/upload fails | Passive ports blocked | Open **21 and 40000:40100/tcp** in the provider firewall too (UFW alone is not enough), use passive mode in FileZilla. |
| DNS zone exists but the internet ignores it | Domain not delegated to this server | Set NS + glue records at the registrar (throwaway domain only) and wait hours. `dig @YOUR_VPS_IP domain` tests BIND directly meanwhile. |
| Webmail page errors after `--with-webmail` | Roundcube DB/vhost not configured yet (expected — it is manual) | Follow the manual steps in section 6; send to support the exact error. |
| Node app will not start / wrong Node version | `--with-node` not installed, or Ubuntu's nodejs is older than the app needs | Check `node --version` and the app logs in the panel. Re-run `sudo bash install.sh --with-node` if missing; if the version is too old, report it — do not hand-install NodeSource without asking. |
| App domain shows nginx 502 | App not running, wrong port, or DNS not pointing here | Check app status + logs on the Developer page, confirm the port matches what the app listens on (`PORT` env), and the DNS A record points to the VPS. |
| Redis toggle does nothing in WordPress | No object-cache plugin active in wp-admin (expected) | Install/activate a Redis object-cache plugin in WordPress; Redis itself is localhost-only by design. |
| Backup upload fails | rclone missing (`--with-rclone`), wrong bucket/keys/endpoint | Re-run installer with `--with-rclone`; re-check bucket, region, endpoint and bucket-scoped keys. send to support the exact error (never the secret key). |
| Private Git deploy fails | No deploy key on the repo | Add the server's SSH public key as a read-only deploy key in GitHub/GitLab and use the SSH clone URL. |
| Plugin install refused | Checksum/signature mismatch (by design) | Get a fresh manifest from the plugin author; never edit checksum/signature by hand to force it. |
| Remote job stays queued | Agent offline (no recent heartbeat) or wrong job secret | Check the server shows online (test 44), rotate the job secret and update the agent config. |
| Locked out by 2FA | Lost authenticator / wrong time on phone | Use a saved recovery code; check phone time is automatic. If still locked out, tell Muse — do not reinstall or delete state. |
| PHP version missing in panel | That version was never installed, or its FPM service is down | Check `ls /etc/php` and `systemctl status php8.2-fpm` (your version). Install it with `sudo bash install.sh --with-php82` (8.2/8.4 add the ondrej/php PPA). The panel only lists versions really present under `LIRA_PHP_ETC_ROOT` (`/etc/php`) |
| Website breaks after PHP switch | Site/code needs another PHP version or a missing extension | Switch the website back to PHP 8.3 in the panel; check the site error log and which extension is missing. Do not edit pool files by hand — report the exact error |
| Apache will not start / "address already in use" | nginx already owns port 80 (expected: Apache is template-only) | This is by design: Apache is template-only and left stopped/disabled. Do not stop nginx to "fix" it unless you planned a full web-server switch. send to support the exact message |
| OpenLiteSpeed shows "not installed" | The installer never installs OLS (manual repo install) | Expected until you follow the printed manual steps from LiteSpeed's repo. The panel previewing a template does not mean OLS is running |
| AI page says not configured / provider error | No key saved yet, or wrong/revoked key, or provider quota | Paste your own provider key in AI settings; check the key, model name and billing/quota at your provider. Never send to support your AI key |
| Cloud token rejected / empty server list | Wrong token, missing permissions, or wrong account/region | Use a least-privilege token with the read permissions the page asks for, from a test account. Never send to support the token — send only the error message |
| Cloudflare sync diff looks wrong | Wrong zone/token scope, or records managed elsewhere | Do **not** apply. Screenshot the preview diff (hide the token), check the zone, and tell Muse before applying anything |
| Custom-role user can/cannot do too much | Role permissions or assignment not what you expected | Check the role's permission list and the user's assigned role; test the denied action directly (must return 403). Report the exact action + result |
| SSO test/login fails | Skeleton flow, wrong IdP settings, or redirect/callback URL mismatch | Keep using admin password login. Copy the exact test error and the callback URL you registered at the IdP (never the client secret) and send those to Muse |

| Agent cannot connect on :8443 / handshake refused | mTLS: no client cert, wrong CA, CN mismatch, or revoked serial | Follow `docs/MTLS-REMOTE-AGENTS.md` troubleshooting (`openssl s_client` with/without `-cert`); check CN = registered server name, CA fingerprint = `/etc/lirapanel/certs/ca.crt`, serial not revoked. Never send to support `agent.key`/`ca.key` |
| Panel store still JSON / API fails after `--with-postgres` | PostgreSQL down, or `DATABASE_URL` missing/diverged | `systemctl status postgresql`; `journalctl -u lirapanel-api -n 100 --no-pager`; re-run `sudo bash install.sh --with-postgres`. Never paste `DATABASE_URL` — it contains the password |
| Data missing after `--no-postgres` | Expected split-brain: changes under PostgreSQL stayed in PostgreSQL | Switch back with `--with-postgres`; keep both stores + `pg_dump` backups. See `docs/POSTGRES-STORE.md` |
| Plugin install refused as unsigned | Require-signed is on and manifest is unsigned/wrong key (by design) | Install a properly signed manifest from a registered publisher, or turn require-signed off only if you accept the risk |
| Login/API returns 429 | Rate limit hit (by design) | Wait for the window, then retry. Report false positives with the exact message + attempt count |
| Panel page broken / blank widget after upgrade | CSP blocking inline scripts/embeds | Screenshot + exact browser console error; do not disable CSP blindly |
| Config import refused | Wrong passphrase or corrupted bundle (by design) | Retry with the exact export passphrase; there is no recovery for a lost passphrase |

Useful commands (safe, read-only):

```bash
systemctl status lirapanel-api lirapanel-agent nginx
journalctl -u lirapanel-api -n 100 --no-pager
nginx -t
cat /var/log/lirapanel-install.log
```

---

## 10. How to send logs back to Muse

After testing, send to support:

1. Your **94-item checklist** with ✅ / ❌ / N/A and any error messages
   (screenshots are perfect).
2. If something failed, the install log. On the VPS run:

   ```bash
   cat /var/log/lirapanel-install.log
   ```

   Copy the output and share it with support. (Your admin password is
   **not** in this log — the installer prints it to the screen only.)
3. If the panel itself failed, also:

   ```bash
   journalctl -u lirapanel-api -n 100 --no-pager
   journalctl -u lirapanel-agent -n 50 --no-pager
   ```

   For mail/DNS/FTP problems, also (only the failing one):

   ```bash
   journalctl -u postfix -n 50 --no-pager
   journalctl -u dovecot -n 50 --no-pager
   journalctl -u opendkim -n 50 --no-pager
   journalctl -u bind9 -n 50 --no-pager
   journalctl -u vsftpd -n 50 --no-pager
   journalctl -u redis-server -n 50 --no-pager   # only with --with-redis
   ls /etc/php; systemctl status php8.2-fpm php8.3-fpm php8.4-fpm  # versions you installed
   systemctl is-enabled apache2; command -v openlitespeed || echo "OLS not installed"
   systemctl is-active postgresql   # only with --with-postgres
   ss -ltn | grep 8443              # only with --with-mtls (listener up)
   openssl x509 -in /etc/lirapanel/certs/ca.crt -noout -fingerprint -sha256  # mTLS CA fingerprint (safe to send)
   node --version; python3 --version; rclone --version   # whichever you installed
   mailq
   ```

Never send to support your admin password, root password, mailbox/FTP
passwords, 2FA secrets/recovery codes, DKIM **private** keys, S3 secret
keys, plugin tokens, job secrets, backup passphrases, agent private
keys, AI provider keys, cloud provider tokens, Cloudflare tokens, SSO
client secrets, plugin publisher **private** keys, config-export
bundles or their passphrase, `pg_dump` files, `DATABASE_URL`, the mTLS
CA/server private keys (`/etc/lirapanel/certs/ca.key`, `server.key`),
or the contents of `/etc/lirapanel/lirapanel.env` /
`/etc/lirapanel/agent.token` / `/var/lib/lirapanel/secret.key`.
(CA/server/agent **certificates** and fingerprints are safe to send.)
(DKIM **public** TXT records and SPF/DMARC records are safe to send.)

---

## 11. Security guidance

- **Complete the production checklist** before placing a server into service, and verify the features you intend to offer.
- **The API runs as root** so it can configure Nginx, PHP, databases, mail, DNS and FTP. Protect root and administrator access accordingly.
- **Email, DNS and FTP** depend on correct PTR/rDNS, provider port policies and DNS records. Test with your own addresses and never send bulk mail from a new server.
- **Apps and Redis are localhost-only by design.** Never open app ports or 6379 in UFW or your provider firewall; Nginx proxies app domains, and Redis must never be public.
- **Plugin tokens, job secrets and S3 keys are real credentials.** Treat them like passwords, rotate a job secret if it leaks, and only install signed plugin manifests from sources you trust.
- **AI keys, cloud tokens, Cloudflare tokens and SSO secrets are real credentials too.** Use least-privilege scoped tokens, review Cloudflare synchronisation previews before applying them, confirm AI actions before they run, and keep administrator password login working. The ondrej/php PPA is a third-party repository, and Apache must stay stopped while Nginx owns port 80.
- **mTLS and PostgreSQL secrets:** Back up `/etc/lirapanel/certs` (especially `ca.key`), `secret.key`, the environment file and a `pg_dump` together, off-server, with `0600` permissions. Restrict port 8443 to agent IP addresses in the provider firewall and never open PostgreSQL port 5432 publicly. Revoke a leaked agent certificate immediately and rotate its token and job secret.
- **Plain FTP is unencrypted.** Use SFTP with SSH keys wherever possible.
