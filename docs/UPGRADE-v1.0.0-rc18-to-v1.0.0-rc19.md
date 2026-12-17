# Upgrade LiraPanel v1.0.0-rc18 → v1.0.0-rc19 (Docker catalog public-port access)

## The bug

Docker catalog HTTP apps (n8n, Uptime Kuma, WordPress, Nextcloud,
Vaultwarden, Ghost, Matomo, phpMyAdmin, Nginx) were bound to
`127.0.0.1` and exposed only through the panel sub-path proxy
`http://<server-ip>:8080/apps/<stack>/`. Those apps serve absolute
asset/API paths (n8n: `/static/...`), which escape the sub-path and
return 404 — the app page loaded blank.

## What changed

- **New installs** of the 9 HTTP catalog apps publish their port on
  all interfaces (`"<port>:<container>"`, no `127.0.0.1` bind), the
  port is opened with `ufw allow <port>/tcp`, and `access_url` is
  the direct `http://<server-ip>:<port>/` everywhere (install
  response, install job, stack list, access endpoint).
  `/apps/<stack>/` remains as a secondary `proxy_url` only.
- **Per-app public-URL env** is set at install: n8n
  (`WEBHOOK_URL`, `N8N_EDITOR_BASE_URL`, `N8N_HOST`, `N8N_PROTOCOL`,
  `N8N_SECURE_COOKIE=false`), Ghost (`url`), Nextcloud
  (`NEXTCLOUD_TRUSTED_DOMAINS`, `OVERWRITEHOST`, `OVERWRITEPROTOCOL`,
  `OVERWRITECLIURL`), Vaultwarden (`DOMAIN`). WordPress/Matomo record
  the address in their setup wizards; Uptime Kuma/phpMyAdmin/Nginx
  are host-relative.
- **Existing stacks repair themselves** — no reinstall. When the
  stack list, a stack's access endpoint, or an install re-click is
  hit, a localhost-bound HTTP catalog stack has its compose bind
  rewritten to public, the public-URL env inserted/updated,
  `docker compose up -d` run (volumes/data preserved, no `-v`), UFW
  opened, and `access_url` updated. It is idempotent, skips demo
  mode, TCP apps, custom/unknown stacks, installing/failed stacks,
  and deleted stacks (never resurrects them), does not restart a
  deliberately stopped stack (compose is migrated, health reports
  `stopped`), and restores the previous compose file if
  `compose up` fails.
- **Health**: install jobs and stack info carry `health`
  (`starting|ok|timeout|failed|stopped`) and `access_ready`. An
  install job is `done` only after its health check passes; after a
  repair the panel waits (bounded, 60s) for the app to answer before
  reporting `access_ready: true`.
- **TCP apps unchanged**: MySQL, PostgreSQL and Redis stay bound to
  `127.0.0.1` only — no public port, no UFW rule.

## Security notes (read this)

- The app port is now **public**. For apps whose first visitor
  creates the admin/owner account (n8n, Uptime Kuma, WordPress,
  Ghost, Matomo), create that account **immediately** after install
  — until you do, anyone who finds the port could claim the app.
  The catalog notes and login hints say this in the panel.
- **Basic auth protects only the secondary `/apps/<stack>/` proxy
  URL.** The direct public port bypasses basic auth; the app's own
  login still applies there. To hide the direct port, block it in
  your cloud provider firewall and put a domain + HTTPS reverse
  proxy in front instead.
- UFW opening is best-effort: if `ufw allow` fails, the install /
  repair still succeeds and the warning is shown (`ufw_error` /
  job log). Docker manages its own iptables chains for published
  ports, and a **cloud provider firewall** (if any) must also allow
  the port — the panel cannot open that for you.
- The direct port is plain HTTP. Put HTTPS in front (domain +
  reverse proxy) before real use, especially for Vaultwarden.

## After upgrading

1. Open **Docker → Stacks** once. Existing HTTP catalog stacks
   (e.g. an n8n installed under rc18) migrate automatically; the
   first list may take a few seconds while the app restarts.
2. Open each app from its new `http://<server-ip>:<port>/` URL and
   finish/create the admin account if you have not yet.
3. If a URL does not load, allow that port in your cloud provider
   firewall, and check the stack's `ufw_error` / `repair_error`
   fields in the access info.
