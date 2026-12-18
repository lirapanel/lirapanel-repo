<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# LiraPanel — Security Hardening

This guide describes the security controls enforced by LiraPanel, the operational considerations that remain the server owner's responsibility, and the checklist to run on your VPS. Security is provided as defence in depth; keep the server updated and complete the production checklist before placing it into service.

## Security controls enforced by the panel

### Authentication, sessions, 2FA
- Passwords hashed with **Argon2id** (t=3, m=64 MiB, p=2, 16-byte
  salt), constant-time comparison. Minimum password length **12**
  for panel accounts and WordPress admin passwords.
- **Login timing equalised**: unknown email, wrong password and
  suspended accounts all run exactly one Argon2id verification and
  return the same generic error — no account-enumeration oracle.
- Login rate limit (default 10/min/IP) and API rate limit
  (default 300/min/IP), HTTP 429 when exceeded.
- Sessions: 32 random bytes, 12-hour expiry, list/revoke in the UI;
  changing your password revokes other sessions; password reset,
  suspension and account deletion revoke sessions.
- TOTP 2FA (±1 time step, constant-time code check) with single-use
  hashed recovery codes.
- SSO (OIDC) verifies the id_token via JWKS (RS256, issuer,
  audience, expiry, email match). Keep local admin login enabled as
  a fallback — do not make SSO your only way in.

### API tokens (least privilege)
- New tokens use the `lpat_` prefix (rc1 `vpat_` tokens still work).
  Only a SHA-256 hash is stored; the token is shown once; revoking
  deletes it immediately; a suspended owner's tokens stop working.
- Scopes are least-privilege: `read` is the only general read scope.
  `websites`/`backups`/`servers`/`monitoring` read only their own
  areas. Create narrow tokens per integration, never one admin token
  for everything.

### Authorization and tenant isolation
- Role-based access (admin / reseller / customer) plus custom RBAC
  roles; denied permissions return 403.
- Tenant isolation helpers gate every website/database/mailbox/file
  operation by owner/organisation; cross-account access is covered
  by automated tests and the acceptance script.

### Command execution
- No shell interpolation: provisioning and the agent run **typed,
  allowlisted operations with argument arrays** (`exec.Command`),
  never `sh -c` with user input. Shell metacharacters in job
  parameters are rejected.
- Service control is an allowlist (nginx, mariadb, php-fpm, postfix,
  dovecot, bind9, vsftpd, docker, lirapanel-api/agent; rc1 unit
  names map to the new ones).

### Path traversal and symlinks
- File manager is confined to the site's `public_html`; traversal
  and symlink escapes are rejected, including creating a new file
  under a symlinked directory that points outside the docroot.
- Backup restore is confined to the target site's directory,
  symlink-checked, and file modes are capped (no setuid/world-
  writable bits from a crafted archive).
- The SPA static fallback cannot serve files outside the web dist.

### SSRF (outbound URLs)
- Tenant-influenced URLs (webhooks, uptime checks) may not point at
  loopback, private, CGNAT, link-local or cloud-metadata addresses
  (`169.254.169.254`, `fd00:ec2::254`, `metadata.google.internal`,
  …). The check runs again **at dial time on the resolved IP**, so
  DNS rebinding does not bypass it. Redirects are capped and
  revalidated; embedded URL credentials are rejected.
- Operator-configured endpoints (AI base URL, cloud APIs, SSO
  issuer, update check, recipe downloads) may use private/loopback
  addresses (self-hosted AI/IdP), but metadata/link-local targets
  are **always** blocked.
- If a webhook/uptime receiver legitimately lives on your LAN, set
  `LIRA_ALLOW_PRIVATE_OUTBOUND=1` in `/etc/lirapanel/lirapanel.env`
  (metadata stays blocked). Leave it off otherwise.

### Browser-facing protections
- Security headers on panel/API: CSP (`default-src 'self'`,
  `frame-ancestors 'none'`, `object-src 'none'`), `nosniff`,
  frame-deny, `Referrer-Policy: no-referrer`, Permissions-Policy,
  COOP, and HSTS when served over TLS.
- **CORS is default-deny**: no wildcard. Only exact origins listed
  in `LIRA_CORS_ORIGINS` (comma-separated) are echoed.
- CSRF: the API is bearer-token based; cookie-bearing mutating
  requests without a bearer/agent token must send
  `X-Requested-With`, so cross-site form posts are refused.
- Client IP: `X-Forwarded-For` is ignored unless
  `LIRA_TRUST_PROXY=1`. The installer sets it because the panel
  nginx vhost **overwrites** the header with the real client IP.
  If you put a CDN/another proxy in front that does not overwrite
  it, set `LIRA_TRUST_PROXY=0` or audit/rate-limit IPs can be spoofed.

### Secrets and file permissions
- Stored secrets (gateway keys, cloud tokens, app env) are encrypted
  with **AES-256-GCM**; the key is `LIRA_SECRET_KEY` or
  `/var/lib/lirapanel/secret.key` (0600, created with `O_EXCL` so it
  is never silently replaced — losing it loses the encrypted data).
- State file, env file (`/etc/lirapanel/lirapanel.env`), agent token
  and install log are **0600**; cert directory 0700, private keys
  0600. Existing files are re-tightened to 0600 on startup/upgrade.
- The installer-generated admin password is shown once, on the
  terminal only, never written to the install log.
- Plugin publisher signatures are verified (new
  `lirapanel-plugin-v1` tag; rc1-signed plugins still verify). A
  signature proves publisher-key origin, not safety.

### Docker
- Single containers: `--security-opt no-new-privileges`,
  `--cap-drop ALL`, no privileged/host-network/volumes, strict
  port/env validation.
- Compose stacks: YAML is validated before anything runs — no
  `privileged`, no host/container network namespace, no host
  PID/IPC, no `devices`/`cap_add`/`security_opt`, no host bind
  mounts (named volumes and stack-relative `./paths` only), no
  privileged host ports and no panel ports (8080/8090/8091/8443).
  From-git stacks clone **public** HTTPS repos on
  github.com/gitlab.com/bitbucket.org only; credentials in the URL
  are refused. Stack actions are typed `docker compose` argument
  arrays. Removing a stack keeps its named volumes.
- Docker port publishing bypasses UFW (Docker's own iptables
  chains) — only publish ports you intend to expose.

### Installer defaults
- UFW: default deny incoming / allow outgoing; SSH (detected port
  + 22) allowed **before** enabling, then 80/443/8080 and only the
  ports for enabled features (mail/DNS/FTP/mTLS). PostgreSQL 5432,
  Redis 6379 and app ports are never opened.
- fail2ban installed and enabled with its default sshd jail
  (custom jail config is never overwritten).
- The installer does **not** disable SSH password authentication —
  doing that automatically risks locking you out. See the checklist.

## Operational considerations

- **The API runs as root** so it can provision nginx/PHP/MariaDB/
  mail/DNS/FTP. A panel compromise is a server compromise. Test VPS
  only until the least-privilege agent model covers provisioning.
- Panel is **plain HTTP on :8080** until you add a domain + SSL.
- Plain FTP is unencrypted; prefer SFTP.
- ModSecurity/Rspamd are opt-in and need manual testing before
  blocking/milter enforcement.
- No independent penetration test has been done. `govulncheck` was
  not available in the build environment for rc2 (not run — check
  again before any production claim); `go vet` is clean and the
  full test suites pass.
- Docker daemon access is root-equivalent; stack validation reduces
  accidents, it does not sandbox a determined admin.

## VPS checklist (do these, in order)

1. **Fresh test VPS** (Ubuntu 24.04), snapshot before installing or
   upgrading. No real clients on rc2.
2. **Panel SSL**: point a domain at the server, issue a certificate
   for the panel, and restrict port 8080 (and 8443 if mTLS) in the
   cloud provider firewall to your IP/VPN where possible.
3. **SSH keys**: install your public key, open a **second** SSH
   session to prove key login works, then set
   `PasswordAuthentication no` and
   `PermitRootLogin prohibit-password` in sshd config and restart
   SSH. Keep the first session open until the second succeeds.
4. **Firewall/fail2ban**: `ufw status verbose` shows default deny
   incoming and only intended ports; `fail2ban-client status sshd`
   shows the jail running.
5. **Updates**: enable Ubuntu automatic security updates
   (`unattended-upgrades`) and reboot when the kernel updates.
6. **Admin account**: change the installer password, enable 2FA,
   save recovery codes offline, remove/re-password any demo
   accounts.
7. **Tokens**: least-privilege API/cloud tokens per integration;
   rotate anything that was ever pasted into a ticket/chat.
8. **Backups**: back up `/var/lib/lirapanel/state.json`,
   `secret.key`, `/etc/lirapanel/` (env + certs) and site/DB
   backups **off-server**, and test a restore. secret.key and state
   must be backed up together.
9. **Before upgrading**: snapshot + read the upgrade doc
   (`docs/UPGRADE-v1.0.0-rc1-to-v1.0.0-rc2.md`); keep the installer's
   migration backup and old rc1 directories until rc2 is proven.
10. **Watch**: check panel audit log and `journalctl -u
    lirapanel-api` after install/upgrade; run
    `scripts/acceptance-test.sh` and keep the log.
