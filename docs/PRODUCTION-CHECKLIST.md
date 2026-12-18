# LiraPanel — Production Checklist

Complete every item before placing a server into service. Security is provided as defence in depth; keep the server updated and verify the features you intend to offer.

## Server

- [ ] Supported operating system (Ubuntu 22.04, Ubuntu 24.04, Ubuntu 26.04, Debian 11, Debian 12, Debian 13, AlmaLinux 8, AlmaLinux 9, CentOS 8 or CentOS Stream 9 — each Supported), 4 GB+ RAM (ClamAV uses approximately 1 GB), SSD storage, and a provider firewall allowing 22, 80, 443, 2087, 2083, 25, 465, 587, 993, 995, 53 and, if FTP is required, 21 + 40000-40100. Open Docker application ports only as required.
- [ ] Hostname FQDN and DNS A/AAAA and PTR/rDNS records match; SPF, DKIM, DMARC and MX records are published, and NS glue is delegated if BIND is authoritative.
- [ ] Panel domain with Let's Encrypt SSL (2087 administrator / 2083 user); HSTS enabled after SSL is working.
- [ ] Administrator email changed from admin@example.com, a strong unique password set by the owner, two-factor authentication enabled, and recovery codes saved offline.
- [ ] SSH key-only access, root login reviewed, Fail2ban and ClamAV active, and unattended security updates enabled.
- [ ] Temporary access (Tailscale device / SSH keys) revoked once setup is complete.

## Data safety

- [ ] Backup schedule enabled with an off-server destination; restore tested on a test site and database export tested.
- [ ] Updates applied only through `scripts/update.sh` (backup, checksum, dry run and health check); previous zip retained.
- [ ] Acceptance test passed: `bash scripts/acceptance-test.sh --create-test-records`, then test records deleted.

## Operational considerations

- The API and agent run as root for provisioning. Apply least-privilege controls and keep panel ports firewalled or behind a VPN where possible.
- The default state store is JSON; PostgreSQL with JSONB is available as an optional store.
- Test each feature you intend to offer (CMS/Docker installations, mail delivery, SSL and restore) on your server first.
- For Docker HTTP applications on public ports, use HTTPS with your own credentials and create the application administrator immediately.
- Email deliverability depends on PTR, IP reputation, port 25 and DNS; inbox placement cannot be guaranteed.
