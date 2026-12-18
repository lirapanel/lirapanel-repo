# LiraPanel v1.0.0 — Production Checklist
Complete ALL before real clients. No software is unhackable.
## Server
- [ ] Fresh Ubuntu 24.04, 4GB+ RAM (ClamAV ~1GB), SSD, provider firewall: 22,80,443,2087,2083,25,465,587,993,995,53,21+40000-40100 if FTP; Docker app ports only as needed
- [ ] Hostname FQDN, DNS A/AAAA, PTR/rDNS matches hostname, SPF/DKIM/DMARC/MX published, NS glue delegated if BIND authoritative
- [ ] Panel domain + Let's Encrypt SSL (2087 admin / 2083 user), HSTS after SSL works
- [ ] Admin email changed from admin@example.com, strong unique password set by owner, 2FA on, recovery codes saved offline
- [ ] SSH key-only, root login reviewed, Fail2ban + ClamAV active, unattended security updates
- [ ] Revoke temporary access (Tailscale device / SSH keys) when setup done
## Data safety
- [ ] Backup schedule on + off-server destination, test restore on a test site, database export test
- [ ] Update only via scripts/update.sh (backup+SHA+dry-run+health), keep previous zip
- [ ] Acceptance: `bash scripts/acceptance-test.sh --create-test-records` PASS, then delete test records
## Known risks (honest)
- API/agent run as root (provisioning); systemd hardening applied, least-privilege split is future work — keep panel ports firewalled/VPN where possible
- JSON state store default (PostgreSQL option is JSONB document store); single-server proven path Ubuntu 24.04
- PRD: 9 Done / 22 Partial, acceptance 1 Met / 16 Partial / 1 Not yet — breadth is wide, depth varies; test each feature you sell (CMS/Docker installs, mail delivery, SSL, restore) on your server first
- Docker HTTP apps on public ports: use HTTPS + own credentials, create app admin immediately
- Email deliverability depends on PTR, IP reputation, port 25, DNS — panel cannot guarantee inbox
