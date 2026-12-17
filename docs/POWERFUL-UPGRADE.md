# LiraPanel powerful upgrade — rc14 and roadmap

the project owner asked how LiraPanel can be made more powerful, upgraded, modern
and professional. rc14 implements the highest-impact wired subset;
this file records what remains so nothing is silently claimed.

## Shipped in rc14 (wired backend + frontend + tests)

Professional UX: command palette Ctrl+K global search/actions,
notifications centre with stored read state, onboarding checklist,
activity timeline, keyboard shortcuts help, focus/aria polish,
reduced-motion and print styles, language selector (63 languages,
20 translated UI-chrome dictionaries, RTL, honest English fallback).

Powerful hosting: website clone/staging with file copy, website
health check (DNS/SSL expiry/mail/PHP/disk) with score, cache purge,
cron presets, database optimize endpoint, server health score with
recommendations.

Security professional: security score dashboard (2FA, default admin
email, SSL coverage, backups, sessions, honest unknown for
firewall/Fail2ban/ModSecurity in demo), audit log CSV export.

Admin/business: customer 360 API, activity timeline. Invoice/Billing
menu removed per the project owner (API internal only, no invoice PDF).

## Roadmap remaining (not claimed as done)

- Full translation dictionaries for the other 50 listed languages and
  translating every inner-page string (rc14 covers chrome/menus/
  dashboard/common actions for 20 languages).
- Passkeys/WebAuthn, IP allowlist UI, Fail2ban bans management UI,
  ModSecurity rules UI, malware scan scheduling/results history.
- Live log tail streaming (SSE), Docker terminal, per-container
  resource limits editor, Git deploy timeline.
- Backup restore-point timeline UI, SSL auto-renew calendar,
  email deliverability live test (send + score), database size
  history/optimize scheduling.
- Frontend code-splitting (bundle is ~973 kB JS before gzip),
  pagination/search on every long list, API ETag caching.
- Support ticket attachments, announcement targeting by plan/role,
  plan usage alert emails.
- Production gates unchanged: PRD 9 Done / 22 Partial, API runs as
  root, JSON default store, NATS not wired into panel core, Ubuntu
  24.04 only tested path, Community edition only. Test VPS only.
