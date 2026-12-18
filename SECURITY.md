# Security Policy

## Reporting a vulnerability
Please report security issues privately to the maintainers (security
contact to be published with the public repository) rather than opening a
public issue. Include reproduction steps and impact. We aim to acknowledge
within 72 hours and coordinate disclosure.

## Supported versions
| Version | Supported |
|---------|-----------|
| Latest release | Supported |
| Earlier releases | Unsupported — upgrade to the latest release |

## Security model (summary)
The full security controls list and VPS checklist are available in `docs/SECURITY-HARDENING.md`. Security is provided as defence in depth; keep the server updated and complete the production checklist before placing it into service.
- Argon2id password hashing; bearer sessions; RBAC + tenant isolation.
- Agents execute only typed, allowlisted commands — never arbitrary shell.
- mTLS agent transport (v0.9.0, opt-in `--with-mtls`): separate
  `:8443` listener, client certificate required, CN must match the
  registered server, serial revocation; enrollment token + per-job
  HMAC-SHA256 + nonce replay protection still apply. See
  `docs/MTLS-REMOTE-AGENTS.md`.
- Rate limits (429), security headers/CSP, CORS default-deny, SSRF
  guard on outbound URLs, login-timing equalisation (rc2).
- Plugin publisher signing (v0.9.0): require-signed setting blocks
  unsigned plugins; a signature proves publisher-key origin, not safety.
- Secrets at rest: AES-256-GCM via `/var/lib/lirapanel/secret.key`;
  PostgreSQL store password only in `DATABASE_URL` in the 0600 env
  file; config exports are passphrase-encrypted and contain secrets.
- Seeded demo accounts (`admin@lirapanel.local` etc.) must be removed or
  re-passworded before any real deployment.
