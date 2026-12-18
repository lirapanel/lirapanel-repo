# Installing LiraPanel

LiraPanel is free and open source (AGPL-3.0). This guide installs it on a
fresh server.

## Requirements

- Fresh server or VPS with root SSH access, running one of the supported operating systems below.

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

- A domain/hostname pointed at the server (recommended for HTTPS)
- Open ports: **2087** (admin), **2083** (user/reseller), 80/443 (websites),
  plus 25/587/993 if you run email
- Enough disk for websites, email and backups

## Install command

Choose optional components and run one command as root. The builder at
https://lirapanel.com/install generates the exact command:

```bash
curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- \
  --with-docker --with-webmail --with-fail2ban --with-clamav
```

| Flag | Component |
| --- | --- |
| `--with-docker` | Docker apps & Compose stacks |
| `--with-node` | Node.js runtime |
| `--with-redis` | Redis cache/queue |
| `--with-rclone` | rclone remote backup storage |
| `--with-webmail` | Browser WebMail for mailboxes |
| `--with-php84` | PHP 8.4 (in addition to other versions) |
| `--with-bind9` | BIND9 DNS nameserver |
| `--with-fail2ban` | Fail2ban brute-force protection (recommended) |
| `--with-clamav` | ClamAV antivirus (recommended) |

> Review any install script before running it as root. The source is in
> this repository: https://github.com/lirapanel/lirapanel-repo

## First login

| Role | URL |
| --- | --- |
| Admin | `https://your-server:2087` |
| User / reseller | `https://your-server:2083` |

1. Sign in as admin with the account created by the installer.
2. Change the admin email and password immediately.
3. Enable two-factor authentication inside the panel.
4. Add your first website: **Websites → Add Website**, choose PHP/IP/app;
   you land on **Websites → All Sites** with the site ready.

## Updating

Back up first, then use the panel upgrade option or re-run the installer
with the upgrade option for your release. Check
[Releases](https://github.com/lirapanel/lirapanel-repo/releases) for notes.

## Further guidance

See `docs/OS-SUPPORT.md` for platform details and `docs/INSTALL-VPS.md` for the full VPS installation guide.
