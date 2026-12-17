<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Remote agents, enforced mTLS, signed jobs and plugins (v0.9.0)

This document describes what v0.9.0 actually implements, how to
operate it, and — just as importantly — what it does **not** do yet.
"LiraPanel" is the final name (rc2; rc1 was VeloPanel); Community edition is AGPL-3.0-only.

## The honest summary first

- **mTLS transport enforcement is active in v0.9.0 when enabled**
  (installer `--with-mtls`, or `LIRA_MTLS_ENABLED=1` in
  `/etc/lirapanel/lirapanel.env`). The API serves a **separate TLS
  listener** (`LIRA_MTLS_ADDR`, default `:8443`) for agent traffic,
  distinct from the panel listener (nginx `:8080` → API
  `127.0.0.1:8090`). On `:8443` a **client certificate is required**:
  it must chain to the panel CA (`LIRA_CA_CERT`), its **CN must match
  the registered server** (name/hostname on the server record), and
  its serial must not be revoked. No certificate, a certificate from
  another CA, an expired/revoked certificate, or a CN mismatch =
  handshake refused, before any HTTP handler runs.
- **Defence in depth, not replacement:** the enrollment token
  (Bearer) and per-job HMAC-SHA256 still apply on top of mTLS.
  mTLS proves *which machine* is connecting; the token/HMAC prove
  *enrollment and job integrity*. Rotate all three if a server is
  compromised. With mTLS disabled (default), agent authentication is
  token + HMAC over HTTPS as before — HTTPS is then mandatory, since
  over plain HTTP the enrollment token travels in clear text (the
  agent warns loudly).
- Jobs are **allowlisted typed commands only** (`website.create`,
  `metrics.collect`, `service.status`). There is no shell anywhere in
  the path: the panel validates arguments, the agent re-validates them,
  and the only external programs the agent runs are `systemctl
  is-active <allowlisted-service>` and `nginx -t`, both as argument
  arrays.
- Plugins run **no code** in the panel. A plugin is a manifest, a static
  `widget.html` and an optional scoped API token. Since v0.9.0
  manifests can be **publisher-signed** and unsigned plugins can be
  blocked (see Plugins below).
- **Honest limit:** mTLS enforcement is new in v0.9.0 and has **not**
  had a live multi-VPS proof in the build environment. Run checklist
  tests 75–77 (`docs/INSTALL-VPS.md`) on test servers before trusting
  it, and keep token+HMAC enabled. Not production-ready yet.

## Enabling mTLS (panel side)

```bash
curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --dry-run --with-mtls   # preview first
curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-mtls
```

The installer (details in `docs/UPGRADE-v0.8-to-v0.9.md`):

- Generates a CA + server certificate with openssl in
  `/etc/lirapanel/certs` (`ca.crt`/`ca.key`, `server.crt`/`server.key`,
  EC P-256; CA 10 years `CA:TRUE pathlen:0`, server 730 days,
  CN = panel hostname, SAN hostname + `127.0.0.1`) **only if absent**.
  An existing CA is **never overwritten on upgrade**; a partial CA
  (only one of `ca.crt`/`ca.key`) stops the installer rather than
  overwriting either file. Certs are backed up before upgrade.
  Keys are `0600`, the certs directory `0700`.
- Writes to `/etc/lirapanel/lirapanel.env` (0600):

  ```ini
  LIRA_MTLS_ENABLED=1
  LIRA_MTLS_ADDR=:8443
  LIRA_TLS_CERT=/etc/lirapanel/certs/server.crt
  LIRA_TLS_KEY=/etc/lirapanel/certs/server.key
  LIRA_CA_CERT=/etc/lirapanel/certs/ca.crt
  ```

  Existing values win on upgrade; omitting `--with-mtls` later does
  not disable a configured listener (`--no-mtls` does, keeping certs).
- Opens `8443/tcp` in UFW. **Also restrict 8443 to your agent IPs in
  the cloud provider firewall** — client certificates are required,
  but there is no reason to expose the port to the whole internet.
- Prints the enrollment steps below.

Status is visible in the panel / `GET /api/v1/system/mtls` (enabled,
listen address, CA + server-certificate fingerprints and expiry,
revoked-serial count — never private keys). If the listener fails to
bind (port in use, missing cert files), check
`journalctl -u lirapanel-api -n 100 --no-pager`; the panel listener
must keep working so you can debug.

### Agent side environment

```ini
LIRA_PANEL_URL=https://panel.example.com:8443
LIRA_AGENT_TLS_CERT=/etc/lirapanel-agent/agent.crt
LIRA_AGENT_TLS_KEY=/etc/lirapanel-agent/agent.key
LIRA_AGENT_TLS_CA=/etc/lirapanel-agent/ca.crt
LIRA_AGENT_TOKEN=<one-time enrollment token from the panel>
LIRA_JOB_SECRET=<per-server job secret from the panel>
```

The agent presents `LIRA_AGENT_TLS_CERT`/`KEY` in the handshake and
verifies the panel server certificate against `LIRA_AGENT_TLS_CA`
(the panel CA — the server certificate is signed by the same CA, so
use a panel hostname that matches the server certificate CN/SAN).
Keep `agent.key` `0600` and never send it anywhere; only the CSR and
certificates travel.

## Remote job queue

### Setup per remote server

1. Register the server (`POST /api/v1/servers/remote`) and start the
   agent heartbeat with the one-time enrollment token
   (`LIRA_PANEL_URL`, `LIRA_AGENT_TOKEN`). Jobs can only be queued for
   servers that have enrolled (first heartbeat received).
2. Generate the server's **job secret**:
   `POST /api/v1/servers/{id}/job-secret` (super admin). The secret is
   returned **once**; the panel stores only an AES-256-GCM-encrypted
   copy (`server_secrets` collection, encrypted with the panel secret
   key) so it can sign jobs. Put the secret in the agent environment as
   `LIRA_JOB_SECRET` and restart the agent. (If you queue a job before
   generating one, the panel generates it lazily and returns it once in
   the job-creation response.)
3. Run the agent poller: `lirapanel-agent poll --loop`
   (`LIRA_POLL_INTERVAL_SECONDS`, default 15; `--once` is the default
   single poll).

Why a separate job secret? The enrollment token is stored only as a
hash, so the panel cannot use it as an HMAC key. The job secret is the
signing key both sides share; the enrollment token authenticates the
agent to the panel, the HMAC authenticates each job to the agent.

### Flow

| Step | Call | Auth |
| --- | --- | --- |
| Queue a job | `POST /api/v1/servers/{id}/remote-jobs` `{command, args}` | super admin |
| List jobs | `GET /api/v1/servers/{id}/remote-jobs` | super admin |
| Read one job | `GET /api/v1/remote-jobs/{id}` | super admin |
| Rotate job secret | `POST /api/v1/servers/{id}/job-secret` | super admin |
| Poll for work | `POST /api/v1/agent/jobs/poll` | enrollment token |
| Report result | `POST /api/v1/agent/jobs/{id}/result` `{nonce, status, message, result}` | enrollment token |

Job record (`remote_jobs` collection): `server_id`, `command`, `args`,
`status` (`queued → dispatched → running → succeeded|failed`, or
`expired`), `nonce` (128-bit random), `expires_at` (**10 minutes** from
creation), `result`, `message`, `created_by`, timestamps.

- Poll returns the oldest queued, unexpired job for that server, marks
  it `dispatched`, and signs it at dispatch time (so a job-secret
  rotation applies to still-queued jobs — update the agent env before
  it polls again). No job ⇒ `{"data": null}`.
- Expired jobs are marked `expired` and are **never dispatched**; a late
  result gets `410`.
- A result is accepted only for a dispatched/running job owned by the
  authenticated server, before expiry, with the exact nonce echoed.
  A second final result (replay) gets `409`.

### Signature

HMAC-SHA256, hex-encoded, keyed by the job secret, over this exact
canonical payload (UTF-8, `\n`-joined, args JSON with sorted keys):

```
lirapanel-job-v1
<job id>
<command>
<args JSON>
<nonce>
<expires_at RFC3339 UTC>
```

The agent verifies the signature, the expiry and a **persistent
seen-nonce cache** (`$LIRA_AGENT_DIR/seen-nonces.json`, default
`/var/lib/lirapanel-agent/`, mode 0600) before executing. The nonce is
claimed before execution, so a duplicated delivery or a crash cannot
run the same job twice. Verification failures run nothing and are
reported back as a `failed` result so the job does not hang.

### Commands and arguments

| Command | Args | Agent behaviour |
| --- | --- | --- |
| `metrics.collect` | none | Returns real local metrics (`CollectMetrics`) |
| `service.status` | `service` ∈ nginx, apache2, php-fpm, mariadb, mysql, postgresql, postfix, dovecot, docker, redis, lirapanel-agent, lirapanel-api | `systemctl is-active <service>` (`LIRA_SYSTEMCTL_BIN` overrides the binary, mainly for tests) |
| `website.create` | `domain` (valid hostname) | Creates `$LIRA_WEB_ROOT/<domain>/public_html` (default `/var/www`) with a placeholder `index.html` if absent, writes an Nginx vhost to `$LIRA_NGINX_SITES_AVAILABLE/<domain>` (default `/etc/nginx/sites-available`), runs `nginx -t` if an nginx binary is present (`LIRA_NGINX_BIN`) and reports the outcome |

`website.create` limits, deliberately: it does **not** enable the site
(no `sites-enabled` symlink), does **not** reload Nginx, does not create
system users, PHP pools or TLS certificates, and the vhost's PHP-FPM
socket is `LIRA_PHP_FPM_SOCK` (default `/run/php/php-fpm.sock`) — set it
to your distro's socket (e.g. `/run/php/php8.3-fpm.sock`). Existing
`index.html` files are never overwritten; the vhost file is rewritten.

### Rotating credentials

- **Enrollment token**: `POST /api/v1/servers/{id}/enrollment-token`
  (existing endpoint). The old token stops working immediately; update
  `LIRA_AGENT_TOKEN`.
- **Job secret**: `POST /api/v1/servers/{id}/job-secret`. Update
  `LIRA_JOB_SECRET` before the agent's next poll; jobs signed with the
  new secret are rejected by an agent still holding the old one (and
  reported back as failed signature checks).
- Rotate both if a remote server is compromised, and treat the server
  record itself as untrusted until re-enrolled.

## Agent client certificates (panel CA)

### Issuance

On the agent host:

```sh
LIRA_AGENT_DIR=/var/lib/lirapanel-agent lirapanel-agent csr
# writes agent.key (ECDSA P-256, 0600) and agent.csr (CN=hostname;
# LIRA_AGENT_HOSTNAME overrides). Refuses to overwrite an existing key
# unless --force — re-keying orphans any issued certificate.
```

The CSR **CN must exactly match the registered server's
name/hostname** — that CN is what the `:8443` listener checks against
the server record at handshake time. A certificate issued for a
different CN will be refused even though it chains to the CA.

Send `agent.csr` to the panel admin, who issues the certificate:

```http
POST /api/v1/servers/{id}/certificate
{"csr_pem": "-----BEGIN CERTIFICATE REQUEST-----\n..."}
```

(A raw PEM body is also accepted.) The response contains
`certificate_pem` (save as `agent.crt`), `ca_certificate_pem` (save as
`ca.crt`), the serial and expiry. Certificates are ECDSA P-256 (or
whatever key the CSR carries), client-auth only, valid **1 year**, with
the CSR subject and the server hostname as a DNS SAN. The panel records
serial/expiry/SHA-256 fingerprint per server for audit.

With `--with-mtls`, the listener trusts the installer CA at
`LIRA_CA_CERT` (`/etc/lirapanel/certs/ca.crt`): agent certificates
must chain to **that** CA, so confirm the `ca_certificate_pem`
returned at issuance has the same SHA-256 fingerprint as
`LIRA_CA_CERT` (`openssl x509 -in /etc/lirapanel/certs/ca.crt
-noout -fingerprint -sha256`) before deploying it to agents. If they
differ (for example certificates issued before mTLS was enabled),
re-issue the agent certificate after enabling mTLS and restarting
the API, and replace `ca.crt` on the agent.

The panel issuance CA is generated on first issuance: self-signed ECDSA P-256,
`CN=<AppName> Agent CA`, 10-year validity, path-length zero (it can
sign end-entity agent certificates only). The CA certificate is stored
in panel settings; the **CA private key is stored only encrypted**
(AES-256-GCM via the panel secret key, same mechanism as gateway
secrets) and is never returned by any endpoint.

### Revocation

Revoking is by **certificate serial deny-list**, checked at handshake
time on the `:8443` listener:

1. Panel: open the server's certificate details (serial/fingerprint
   are recorded at issuance) and revoke the certificate, or use the
   mTLS admin endpoint (`/api/v1/system/mtls`). The serial is added
   to the deny-list in panel state.
2. The agent's next connection with that certificate is refused at
   the TLS handshake — no HTTP request reaches the API. Existing
   connections are not retroactively killed; restart the API if you
   need an immediate cut of a live connection.
3. Also rotate the enrollment token and job secret for that server:
   revocation stops the certificate, rotation stops the other two
   credentials if the host itself is compromised.
4. To bring the server back, issue a **new** certificate from a new
   CSR (new keypair) — never un-revoke a leaked serial.

There is no CRL/OCSP responder in v0.9.0; the deny-list is panel-local
state, which is sufficient because the panel listener is the only
verifier. Back up panel state (and `secret.key`) so revocations
survive a restore — restoring an old state backup also restores the
old deny-list.

### Rotation

- **Agent certificate rotation (routine, before the 1-year expiry):**
  generate a new key + CSR on the agent (`lirapanel-agent csr
  --force` writes a new key — the old certificate is orphaned, so
  plan the swap), issue a new certificate in the panel, deploy
  `agent.crt`/`agent.key`, restart the agent, confirm heartbeat/jobs,
  then revoke the old serial. Overlap is safe: both certificates are
  valid until you revoke the old one.
- **Server certificate rotation:** replace `server.crt`/`server.key`
  in `/etc/lirapanel/certs` with a new pair signed by the same CA
  (same CN/SAN), restart `lirapanel-api`. Agents need no change.
  The installer reuses existing files, so rotation is this manual,
  deliberate step — it will not happen silently on upgrade.
- **CA rotation (rare, disruptive):** replacing the CA invalidates
  every issued agent certificate, and the installer will never do it
  for you. Plan it as a maintenance window: back up
  `/etc/lirapanel/certs`, generate the new CA, re-issue **every**
  agent certificate, deploy new `ca.crt` + agent certs everywhere,
  swap `LIRA_CA_CERT` (and the server certificate, re-signed by the
  new CA), restart the API, verify each agent, then retire the old
  CA key. There is no automated dual-trust rollover in v0.9.0.
  Losing `ca.key` (or the panel `secret.key` for the encrypted
  issuance CA) means re-issuing everything — back both up, `0600`,
  off-server.

### Troubleshooting the handshake

```bash
# No client certificate: must be refused (alert / handshake failure)
openssl s_client -connect panel.example.com:8443 -CAfile ca.crt </dev/null
# With the agent certificate: must connect and show Verify return code: 0
openssl s_client -connect panel.example.com:8443 -CAfile ca.crt \
  -cert agent.crt -key agent.key </dev/null
# Certificate details the panel checks:
openssl x509 -in agent.crt -noout -subject -serial -enddate -fingerprint -sha256
```

| Symptom | Likely cause |
|---|---|
| Handshake refused, no cert presented | Agent env `LIRA_AGENT_TLS_CERT/KEY` unset or unreadable; agent still pointing at the panel URL without `:8443` |
| `unknown ca` / verify failure | Agent cert signed by a different CA than `LIRA_CA_CERT` (re-issue after enabling mTLS; compare fingerprints) |
| Connects with curl/openssl but agent rejected | CN does not match the registered server name/hostname, or serial revoked |
| Agent cannot verify panel | `LIRA_AGENT_TLS_CA` is not the panel CA, or panel hostname ≠ server cert CN/SAN |
| Listener not up | `LIRA_MTLS_ENABLED` not `1`, cert files missing, or 8443 already in use — `journalctl -u lirapanel-api` |

## Plugins

### Package and manifest

A plugin is three files at most, flat: `plugin.json`, `widget.html`,
`README.md`. The manifest:

```json
{
  "name": "Hello Status",
  "slug": "hello-status",
  "version": "1.0.0",
  "description": "…",
  "permissions": ["read:status"],
  "checksum": "<lowercase hex SHA-256 of widget.html>",
  "signature": ""
}
```

- `checksum` is defined over **`widget.html`** so the same value works
  for a bundled directory (`plugins/official/hello-status/`) and a zip
  upload. On zip install the panel recomputes it and refuses mismatches
  (`checksum_mismatch`). Manifest-only installs (no zip) record the
  checksum as declared with `checksum_verified: false`.
- `signature` is a **publisher signature** over the manifest (v0.9.0):
  publishers are registered with their public key
  (`/api/v1/plugins/publishers`), a keypair can be generated in the
  panel (`POST /api/v1/plugins/keypair`, private key shown **once** —
  store it offline), and manifests are signed with
  `POST /api/v1/plugins/sign`. Signing settings
  (`/api/v1/plugins/signing-settings`) can **require signed plugins**:
  with that on, an unsigned manifest or a signature from an
  unregistered/wrong key is refused at install. With it off, unsigned
  plugins install as before (checksum still enforced). A valid
  signature proves the manifest came from the holder of a publisher
  key you chose to trust — it does **not** prove the plugin is safe.
  Only register publishers you know; remove a publisher to stop
  trusting future installs signed by that key.
- Permissions are allowlisted: `read:status`, `read:websites`,
  `write:websites` (reserved — no write endpoint exists yet),
  `read:monitoring`.
- Zip rules: ≤ 5 MB decoded, ≤ 1 MB per file, only the three allowed
  root file names; path traversal, absolute paths, subdirectories,
  symlinks and duplicates are rejected. Files land in
  `$LIRA_PLUGIN_DIR/<slug>` (default `/var/lib/lirapanel/plugins`) via a
  temp directory + rename. One version per slug: delete before
  reinstalling (no in-place upgrade yet).
- Plugins install **disabled**; `POST /api/v1/plugins/{id}/enable` is
  an explicit admin decision. `source` is `official` or `upload` as
  declared by the installing admin.

### Plugin API tokens

`POST /api/v1/plugins/{id}/token` (super admin) returns a token **once**
(`vp_…`); only its SHA-256 hash is stored (`plugin_tokens` collection).
Scopes are exactly the plugin's manifest permissions.

| Endpoint | Required scope | Returns |
| --- | --- | --- |
| `GET /api/v1/plugin-api/status` | `read:status` | app name/version, server + website counts, enabled plugins |
| `GET /api/v1/plugin-api/websites` | `read:websites` | domain/status/server/SSL per website |
| `GET /api/v1/plugin-api/monitoring` | `read:monitoring` | per-server status and CPU/memory/disk percentages |

Wrong scope ⇒ `403`; unknown token ⇒ `401`; disabled plugin ⇒ `403`
immediately; deleting a plugin revokes its tokens and removes its
files. Tokens have no expiry yet — delete the plugin (or rotate by
issuing a new token and deleting the plugin record's old tokens via a
future endpoint) if one leaks. There is no per-token revocation
endpoint yet.

### Endpoints

```
GET    /api/v1/system/mtls                  (super admin; status, fingerprints, revoked count)
GET    /api/v1/plugins                      (super admin)
POST   /api/v1/plugins/install              (super admin) {manifest, zip_base64?, source?}
POST   /api/v1/plugins/{id}/enable          (super admin)
POST   /api/v1/plugins/{id}/disable         (super admin)
DELETE /api/v1/plugins/{id}                 (super admin)
POST   /api/v1/plugins/{id}/token           (super admin)
GET    /api/v1/plugin-api/status            (plugin token, read:status)
GET    /api/v1/plugin-api/websites          (plugin token, read:websites)
GET    /api/v1/plugin-api/monitoring        (plugin token, read:monitoring)
GET    /api/v1/plugins/publishers           (super admin)
POST   /api/v1/plugins/publishers           (super admin; register publisher public key)
GET    /api/v1/plugins/signing-settings     (super admin)
PUT    /api/v1/plugins/signing-settings     (super admin; require_signed on/off)
POST   /api/v1/plugins/keypair              (super admin; private key shown once)
POST   /api/v1/plugins/sign                 (super admin; sign a manifest)
```

The bundled sample is `plugins/official/hello-status/` — its manifest
checksum is the real SHA-256 of its `widget.html`, verified by tests.
