# User dashboard API (rc5)

Backend contract for the customer/reseller dashboard. Roles are
`super_admin`, `reseller`, `customer`. Isolation follows the existing
owner model: a customer sees only resources with `owner_id` = themselves
(legacy no-owner resources never belong to a customer), a reseller sees
themselves + their own customers (+ legacy no-owner org resources), and
`super_admin` sees everything.

## `GET /api/v1/me/dashboard` (any signed-in role)

Returns `{data: {...}}`:

| Field | Meaning |
|---|---|
| `user` | `publicUser` of the caller |
| `plan` | Caller's `Plan` object, or `null` when no plan is assigned |
| `usage` | See below |
| `websites` | Visible websites, sorted by domain |
| `invoices_due` | Visible `unpaid`/`overdue` invoices, `due_date` ascending (undated last) |
| `invoices_due_total` | Sum of `invoices_due` amounts, rounded to 2dp |
| `currency` | Billing currency setting (default `USD`) |
| `tickets_open` | Visible `open`/`answered` tickets, newest update first |
| `tickets_open_count` | Length of `tickets_open` |
| `announcements` | All announcements, newest first (shape below) |
| `customers` | Reseller: own customers. Admin: all customer accounts. Customer: `[]`. Each entry is `publicUser` + `websites_count`, `databases_count`, `email_count`, `disk_mb`, `plan_name` |
| `impersonation` | `{active, actor_id, actor_email, actor_name}` for the current session |

`usage` fields: `disk_mb`, `disk_limit_mb`, `bandwidth_mb`,
`bandwidth_reported`, `bandwidth_limit_mb`, `websites`, `websites_limit`,
`databases`, `databases_limit`, `email_accounts`, `email_limit`,
`ftp_accounts`, `backups`, `domains`, `cron_jobs`.

Rules the frontend must honour:

- **Bandwidth is not measured.** `bandwidth_mb` is always `null` and
  `bandwidth_reported` is `false`. Show "not reported", never a number.
  `bandwidth_limit_mb` is the plan quota.
- **Limit `0` means unlimited** (existing plan semantics), including when
  `plan` is `null` (all limits `0`).
- `disk_mb` = sum of visible-scope website `disk_mb` + database
  `size_mb` + mailbox `used_mb`. It is the recorded figure, not a live
  filesystem measurement.
- Usage scope: customer = self only; **reseller = self + own customers**
  (totals count against the reseller's plan); admin = panel-wide.
- `websites` counts every visible website including subdomains/addons
  (matches the `websites` list length). Plan quota *enforcement* still
  excludes subdomains/redirects, as before.
- `domains` = visible websites + their aliases (domains are website
  records in this panel; the legacy `domains` collection is not used).

## Announcements

Panel-wide notices: every role in every organization sees them.

- `GET /api/v1/announcements` (auth) → `{data: [{id, fields: {title, body, level}, created_at}]}` newest first.
- `POST /api/v1/announcements` (**super_admin only**) `{title, body, level}`
  where `level` is `info` | `warning` | `maintenance` (default `info`).
  Title ≤ 200 chars, body ≤ 5000. Returns `201 {data: announcement}`.
- `DELETE /api/v1/announcements/{id}` (**super_admin only**) → `{ok: true}`,
  `404` when missing.

## Impersonation ("login as customer")

- `POST /api/v1/accounts/{id}/impersonate` (super_admin or reseller).
  Rules: target must exist (`404`), must not be the caller (`400`), must
  not be `super_admin` (`403`), must not be suspended (`400`); a reseller
  may only impersonate their own customers (`403` otherwise). Requires a
  real session — **API tokens cannot impersonate**, and impersonation
  cannot be chained. Returns
  `{data: {token, user, expires_in: 7200, impersonator: {id, email, name}}}`.
  The impersonation session lasts **2 hours** (normal sessions: 12).
- `POST /api/v1/auth/stop-impersonation` (auth): ends the impersonation
  session and returns `{ok: true}`; `400` when the session is not
  impersonating. The frontend should then restore the actor's own token
  (keep it client-side; the actor's session is untouched).
- `GET /api/v1/auth/me` returns `publicUser` plus
  `impersonation: {active, actor_id, actor_email, actor_name}`; the
  dashboard carries the same object. Show a persistent banner while
  `active` is true.
- While impersonating, account-takeover actions are blocked with `403
  impersonation_restricted`: change-password, 2FA enrol/confirm/disable,
  and creating API tokens.
- Audit: `account.impersonate.start` (target = target email, detail names
  the actor) and `account.impersonate.stop` are written to the audit log.

## Cron (owner-scoped)

`GET|POST /api/v1/cron` and `GET|POST /api/v1/system/cron` (same handlers),
`DELETE …/{id}` — now available to customers, not just admins.

- Entries are stored as `cron_jobs` records owned by the creating account
  (admin/reseller may pass `owner_id` to create for a customer).
  List/delete follow the normal owner visibility; deleting another
  customer's job returns `404`.
- Body `{schedule, command}`; schedule is 5-field crontab or
  `@hourly|@daily|@weekly|@monthly|@reboot`; command ≤ 500 chars, no
  newlines. Max 50 jobs per owner (`403 quota_exceeded`).
- Response entry: `{id, schedule, command, owner_id, created_at}`.
- On a real install the job is also written to the managed crontab and
  runs as `www-data` (unchanged from before). In demo mode the record is
  stored only and nothing executes.
- Pre-rc5 crontab lines have no owner record: only `super_admin` sees
  them in the list (marked `"legacy": true`, id = crontab line id) and
  only `super_admin` can delete them.

## Isolation hardening (rc5)

Customers share the admin's organization in real installs, so these reads
are now **super_admin/reseller only** (`403` for customers):
`GET /servers`, `/servers/{id}`, `/servers/{id}/metrics`,
`/servers/{id}/services`, `/system/metrics`, `/system/services`,
`/system/firewall`, `/docker`, `/containers`, `/docker/stacks`,
`/docker/containers/{id}/logs`, `/monitoring/overview`,
`/monitoring/history`, `/monitoring/alert-rules`,
`/monitoring/alert-events`, `/monitoring/uptime`, `/jobs`, `/jobs/{id}`,
`/jobs/{id}/logs`, and `POST /jobs/{id}/cancel`.

Customer-needed endpoints stay available: websites/files, databases,
backups, domains, mail, DNS, FTP, SSL, marketplace, billing invoices,
tickets, cron, announcements, and the dashboard. Creating a website does
not need the server list — an empty `server_id` defaults to the local
server.

`GET /api/v1/plans`: customers now see only their own plan; resellers and
admins keep the full list.

## Demo seed

Demo resources carry `owner_id` (org_demo → demo reseller, org_acme → demo
customer) and one demo announcement is seeded, so both demo dashboards
show real usage. No demo invoice/ticket/reseller-customer was seeded:
existing tests assert exact invoice/ticket/account counts for the demo
accounts, so richer demo billing data needs those assertions updated
first.

## Test it yourself (the project owner, step by step)

On your live panel after upgrading to rc5:

1. Login as **admin** (same password as before).
2. Go to **Customers** → check a hosting plan exists (Starter/Growth/
   Business/Unlimited are created automatically; edit limits if you want).
3. **Add customer**: name, email, choose plan, set a password of at
   least 12 characters (or leave blank — the panel generates one and
   shows it once; copy it immediately).
4. Logout, then login with the **customer email + password**. You land
   on the **user dashboard**: welcome, plan, usage bars, own websites,
   invoices due, tickets, announcements and 28 feature tiles (7 per
   line). There are no server/admin menus.
5. Faster check without logging out: as admin go to **Customers** →
   **Login as user** on the customer row. A yellow banner shows you are
   viewing as that customer (audit-logged); **Return to admin** in the
   banner takes you back. While viewing as the customer you cannot
   change their password or 2FA.
6. Reseller test: create a **Reseller** account (Customers page, role
   Reseller), login as them — their dashboard shows their own customers
   table and totals; they can create customers and login-as only their
   own customers.
7. Announcements: as admin, **Settings → Announcements** → add a notice;
   it appears on every customer/reseller dashboard.

Demo mode (API offline) also has **Demo customer** and **Demo reseller**
buttons on the login screen, with clearly labelled demo data.
