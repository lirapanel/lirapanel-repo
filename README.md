<div align="center">

<img src="assets/lirapanel-logo-full-transparent.png" alt="LiraPanel — Web Control" width="420">

# LiraPanel

### The Most Secure Free & Open-Source Web Hosting Control Panel

**Run your servers. Own your panel.**

Websites · Email · Databases · Docker · DNS · Security — everything in one clean, modern dashboard.  
No licence fees. No lock-in. No phone-home. Your server, your data, your control.

[![Website](https://img.shields.io/badge/Website-lirapanel.com-0E7C86?style=for-the-badge&logo=googlechrome&logoColor=white)](https://lirapanel.com)
[![Install Free](https://img.shields.io/badge/Install-Free-D97742?style=for-the-badge&logo=linux&logoColor=white)](https://lirapanel.com/install)
[![Documentation](https://img.shields.io/badge/Docs-lirapanel.com%2Fdocs-14532D?style=for-the-badge&logo=readthedocs&logoColor=white)](https://lirapanel.com/docs)
[![License: AGPL-3.0](https://img.shields.io/badge/License-AGPL--3.0-blue?style=for-the-badge)](LICENSE)
[![GitHub](https://img.shields.io/badge/GitHub-lirapanel%2Flirapanel--repo-181717?style=for-the-badge&logo=github&logoColor=white)](https://github.com/lirapanel/lirapanel-repo)

[![Version](https://img.shields.io/badge/version-1.2.8-0E7C86?style=flat-square)](https://lirapanel.com/release/)
[![Multi-OS](https://img.shields.io/badge/OS-Ubuntu%20%7C%20Debian%20%7C%20AlmaLinux%20%7C%20CentOS-334155?style=flat-square)](#supported-operating-systems)
[![Security](https://img.shields.io/badge/Security-Fail2ban%20%2B%20ClamAV%20%2B%202FA-B91C1C?style=flat-square)](#security-built-in-not-bolted-on)
[![Languages](https://img.shields.io/badge/Languages-50%2B-7C3AED?style=flat-square)](#features)
[![Self-Hosted](https://img.shields.io/badge/Self--Hosted-100%25-15803D?style=flat-square)](#why-lirapanel)

**[🌐 Website](https://lirapanel.com)** · **[🚀 Install Free](https://lirapanel.com/install)** · **[✨ Features](https://lirapanel.com/features)** · **[🛡️ Security](https://lirapanel.com/security)** · **[📖 Docs](https://lirapanel.com/docs)** · **[⬇️ Download](https://lirapanel.com/download)** · **[✉️ Contact](https://lirapanel.com/contact)** · **[🐙 GitHub](https://github.com/lirapanel/lirapanel-repo)**

</div>

---

## What is LiraPanel?

**LiraPanel** is a free, open-source (AGPL-3.0), self-hosted hosting control panel for VPS and dedicated servers. It gives hosting providers, agencies, developers, resellers and communities a familiar cPanel-style experience — icon tiles, categories, every tool where you expect it — rebuilt as modern, secure, open software you fully own.

One command installs the complete stack: **Nginx, Apache, MariaDB/MySQL, phpMyAdmin, PHP-FPM, email server, WebMail, FTP, File Manager, DNS, SSL, Docker, Fail2ban and ClamAV** — you choose the features, LiraPanel builds the command.

> **100% free, forever.** No paid edition, no licence key, no per-account fees. You pay only for your own server.

<div align="center">

![LiraPanel Dashboard](docs/screenshots/dashboard.jpg)

*The LiraPanel dashboard — clean, fast, light by default, dark when you select it.*

</div>

---

## ⚡ Quick Install

On a fresh supported server, as root:

```bash
curl -fsSL https://lirapanel.com/release/install.sh | sudo bash
```

With your panel hostname (recommended for HTTPS):

```bash
curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --hostname panel.yourdomain.com
```

> 💡 **Tip:** Use the visual **[Install Command Builder](https://lirapanel.com/install)** — tick the features you want (Nginx, MariaDB, Email, Docker, Fail2ban, ClamAV…), paste your panel hostname, and copy your personal one-line command. If you don't give a hostname, the installer asks during install.

When installation finishes, you will see:

```text
✓ LiraPanel installed successfully
Admin URL:    https://panel.yourdomain.com:2087
User URL:     https://panel.yourdomain.com:2083
Username:     admin
Password:     <random password — shown once, save it now>
WebMail URL:  https://panel.yourdomain.com:2083/webmail/
Admin email:  admin@example.com
More info or Troubleshooting visit https://lirapanel.com

Thank you for choosing LiraPanel — Free & Open Source Web Control | https://lirapanel.com
```

| Who | Port | Example |
|---|---|---|
| **Admin** | `2087` | `https://panel.yourdomain.com:2087` |
| **Users & Resellers** | `2083` | `https://panel.yourdomain.com:2083` |

Full step-by-step guide: **[lirapanel.com/install](https://lirapanel.com/install)** · **[INSTALL.md](INSTALL.md)** · **[docs/INSTALL-VPS.md](docs/INSTALL-VPS.md)**

---

## 🖥️ Supported Operating Systems

| Operating System | Packages | Status | Notes |
|---|---|---|---|
| **Ubuntu 24.04 LTS** | apt | ✅ Supported | Recommended for new servers — perfect balance of speed, security and long-term support. |
| **Ubuntu 22.04 LTS** | apt | ✅ Supported | Rock-solid LTS, trusted for production hosting worldwide. |
| **Ubuntu 26.04 LTS** | apt | ✅ Supported | Ready for the next generation of Ubuntu. |
| **Debian 12** | apt | ✅ Supported | Famous for stability and reliability. |
| **Debian 13** | apt | ✅ Supported | Newest release — fresh packages, stronger security. |
| **Debian 11** | apt | ✅ Supported | Dependable and trusted, runs smoothly. |
| **AlmaLinux 9** | dnf | ✅ Supported | Enterprise-grade RHEL compatibility — ideal for hosting providers. |
| **AlmaLinux 8** | dnf | ✅ Supported | Stable, secure and business-ready. |
| **CentOS Stream 9** | dnf | ✅ Supported | Modern RHEL-family platform, strong for growing businesses. |
| **CentOS 8** | dnf (vault) | ✅ Supported | Supported via vault repositories — run with confidence. |

**Server requirements:** fresh VPS/dedicated server with root access · 2 CPU · 4 GB RAM · 40 GB disk comfortable start (ClamAV uses ~1 GB RAM — untick it on very small servers) · a hostname pointed at the server for HTTPS · ports 2087/2083 open.

---

## ✨ Features

### 🌐 Websites & Applications
- Add websites with PHP version, IP and SSL selection — land straight on **All Sites** with a stylish access card
- One-click CMS installs (WordPress and more) with **live progress** and real app logos
- Docker applications & Compose stacks with **your own username/password**, over **HTTPS on your panel hostname**
- Node.js, Python and Redis runtimes

### 📧 Email & WebMail
- Modern mailbox creation with quotas and strong-password tools
- **Open WebMail** in one click, clean stylish login
- DKIM, SPF and DMARC records generated for your domains
- Change mailbox passwords anytime

### 🗄️ Databases
- MariaDB/MySQL databases & users with phpMyAdmin built in
- **Export & import** `.sql` / `.sql.gz` with progress and validation
- Change database passwords, extendable upload limits

### 📁 File Manager
- Professional file manager — folders, upload, edit, rename, zip/unzip, trash
- Normal folder icons everywhere, fast and user-friendly

### 🐘 PHP Manager
- PHP **8.1 – 8.5**, 46 extensions with search and descriptions
- Per-website PHP version, upload/post/memory limits you control

### 🌍 DNS & IP Management
- BIND9 DNS with full zone management
- Dedicated / shared / multiple IPs per user and reseller, rDNS/PTR

### 👥 Multi-Tenant
- **Admin, reseller and customer** accounts with their own dashboards, plans and limits
- Login-as-user support, fully audit-logged
- Tenant isolation enforced at the API level

### 🎨 Experience
- cPanel-style icon tiles, exactly 7 per line, right-side live stats rail
- **Light theme by default** on every page — dark only when you select it
- **50+ interface languages**, including Arabic (RTL)
- Command palette, notifications, activity timeline, health & security scores
- Install Command builder — choose features, copy one command
- **No external CDNs or third-party trackers** — fully self-hosted package

---

## 🛡️ Security — Built In, Not Bolted On

LiraPanel is built to be **the most secure panel you can self-host**. A hosting panel holds every customer's keys — it should be protected like it.

| Layer | Protection |
|---|---|
| **Brute-force defence** | Fail2ban bans attackers automatically; firewall controls; admin/user ports separated (2087/2083) |
| **Antivirus** | ClamAV malware scanning for websites and the whole server, definitions updated in-panel |
| **Account security** | Two-factor authentication (2FA) for every role, Argon2id password hashing, plaintext never stored |
| **Tenant isolation** | RBAC keeps admin, reseller and customer data apart at the API level |
| **Audit everything** | Audit log + login history for account changes, support logins and security events |
| **Encryption** | Free Let's Encrypt SSL for panel, websites and Docker apps; DKIM/SPF/DMARC for email |
| **Open & auditable** | AGPL-3.0 source — read every line, no phone-home, no hidden licence checks |
| **Recovery** | Built-in backups, export/import and verified updates |


---

## 📸 Screenshots

| Dashboard | Login |
|---|---|
| ![Dashboard](docs/screenshots/dashboard.jpg) | ![Login](docs/screenshots/login.jpg) |

| File Manager | Docker |
|---|---|
| ![File Manager](docs/screenshots/file-manager.jpg) | ![Docker](docs/screenshots/docker.jpg) |

| Create Email | Create Database |
|---|---|
| ![Email](docs/screenshots/email.jpg) | ![Database](docs/screenshots/database.jpg) |

| Service Monitor | Install Command Builder |
|---|---|
| ![Service Monitor](docs/screenshots/monitor.jpg) | ![Install Builder](docs/screenshots/install-command-builder.png) |

More pictures: **[lirapanel.com](https://lirapanel.com)**

---

## 🚀 Why LiraPanel?

|  | **LiraPanel** | Typical licence panel |
|---|---|---|
| **Price** | ✅ Free forever — AGPL-3.0 | Monthly per-server / per-account fees |
| **Security tools** | ✅ Fail2ban, ClamAV, 2FA included | Often paid add-ons |
| **Source code** | ✅ Open — audit every line | Closed; trust the vendor |
| **Your data** | ✅ Self-hosted, no phone-home | Licence server checks in |
| **Docker apps** | ✅ Built in, HTTPS + your credentials | Separate tooling |
| **Languages** | ✅ 50+ incl. Arabic RTL | Core languages only |
| **Lock-in** | ✅ None — fork it, keep it | Panel stops when licence stops |

**Built for:** hosting providers · agencies & freelancers · developers & self-hosters · resellers · email-focused teams · communities & learners.

---

## 📖 Documentation

- 🌐 **Website:** [lirapanel.com](https://lirapanel.com)
- 🚀 **Install guide:** [lirapanel.com/install](https://lirapanel.com/install)
- 📚 **Full documentation:** [lirapanel.com/docs](https://lirapanel.com/docs)
- 🛡️ **Security:** [lirapanel.com/security](https://lirapanel.com/security)
- ✨ **Features:** [lirapanel.com/features](https://lirapanel.com/features)
- ⬇️ **Download / releases:** [lirapanel.com/download](https://lirapanel.com/download) · [lirapanel.com/release](https://lirapanel.com/release/)
- 📄 **In this repo:** [INSTALL.md](INSTALL.md) · [docs/INSTALL-VPS.md](docs/INSTALL-VPS.md) · [docs/OS-SUPPORT.md](docs/OS-SUPPORT.md) · [docs/SECURITY-HARDENING.md](docs/SECURITY-HARDENING.md) · [CHANGELOG.md](CHANGELOG.md)

## 🏗️ Source Layout

```text
apps/api/        Go control-plane API (auth, RBAC, provisioning, audit)
apps/web/        React + TypeScript panel UI (self-hosted, no CDN)
agents/          Go server agent (typed, allowlisted commands only)
apps/installer/  One-command multi-OS installer
docs/            Install, OS support, security and architecture guides
assets/          LiraPanel logo, icon and favicon
```

## 🤝 Contributing

Contributions are welcome — bug reports, fixes, translations, documentation and new features.

1. Fork this repository
2. Create a branch: `git checkout -b feature/my-improvement`
3. Make your change and test it
4. Open a pull request with a clear description

Please read [CONTRIBUTING.md](CONTRIBUTING.md) and our [Code of Conduct](CODE_OF_CONDUCT.md). Found a security issue? Please report it privately — see [SECURITY.md](SECURITY.md).

## 💬 Support

- ✉️ Email: **[contact@lirapanel.com](mailto:contact@lirapanel.com)**
- 🌐 Website: **[lirapanel.com/contact](https://lirapanel.com/contact)**
- 🐛 Issues: open an issue in this repository

## 📜 License

LiraPanel is free and open-source software licensed under the **[GNU AGPL-3.0](LICENSE)**. The LiraPanel name and logo are project trademarks.

---

<div align="center">

<img src="assets/lirapanel-icon-transparent.png" alt="LiraPanel icon" width="72">

**LiraPanel — Web Control**

Free & Open Source · [lirapanel.com](https://lirapanel.com) · [Install Free](https://lirapanel.com/install)

*Thank you for choosing LiraPanel. Run your servers. Own your panel.*

</div>
