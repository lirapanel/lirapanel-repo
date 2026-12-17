# LiraPanel Security v2 (v0.7.0)

All of these are **opt-in** and **test-VPS first**. Nothing here is
auto-enabled in a mode that can break mail or websites silently.

## Rspamd (spam filtering)
`curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-rspamd` installs Rspamd and writes
`/etc/rspamd/lirapanel-README`. The Postfix milter is **not**
auto-enabled: follow the README, keep
`milter_default_action = accept`, test mail in/out, watch
`/var/log/mail.log`. A broken milter with `reject` stops all mail.

## ModSecurity (WAF)
`curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-modsecurity` installs the nginx module +
OWASP CRS and writes `/etc/nginx/modsec/main.conf` in
**DetectionOnly** mode. Enable per vhost:
`modsecurity on; modsecurity_rules_file /etc/nginx/modsec/main.conf;`
then `nginx -t && systemctl reload nginx`. Test WordPress admin,
uploads and checkout flows before switching `SecRuleEngine On` —
CRS blocking commonly breaks legitimate admin/upload requests.

## ClamAV malware scan
`curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-clamav` (signature download is large).
Panel → API & Branding → Security v2 → scan a website. Without
ClamAV the button returns an honest "not installed" error. Infected
files are reported only — never auto-deleted; review, back up, then
clean manually.

## Binary integrity
Release packages ship `SHA256SUMS`. Panel → Security v2 computes live
SHA-256 of `/opt/lirapanel/bin/*`. A mismatch vs the release file
means a binary changed after install — investigate before trusting
the panel (could be your own rebuild, or tampering).

## Sessions + API tokens
Sessions list shows IP + browser; revoke one or all others.
API tokens are scoped (read/websites/servers/backups/monitoring),
hashed at rest, shown once, revocable instantly. Tokens cannot do
account/branding/security writes.
