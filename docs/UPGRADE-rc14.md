# Upgrade LiraPanel v1.0.0-rc13 → v1.0.0-rc14

Powerful / modern / professional upgrade. Preserves state, secrets,
password, websites, databases, mail, DNS, Docker stacks (incl. public
ports). Test VPS only, not production-ready.

```bash
sudo tar -czf /root/lirapanel-rc13-backup-$(date +%F-%H%M).tgz /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc14-vps-test.zip && cd lirapanel-v1.0.0-rc14
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Then hard-refresh the browser (Ctrl+F5).

## What is new

- **Command palette (Ctrl/⌘+K)** — global search across websites,
  databases, mailboxes, DNS zones, tickets, accounts plus quick actions.
- **Notifications centre** — bell with unread badge, derived from
  announcements, open tickets, websites without SSL, suspended sites
  and security prompts; mark-read is stored per user.
- **Onboarding checklist, activity timeline** on the dashboard.
- **Security score + server health score** with checks and
  recommendations (honest unknown states in demo).
- **Website health panel** — DNS/SSL/mail/PHP checks and score,
  **clone to staging** (new domain, files copied), **cache purge**.
- **Customer 360** API, **audit log CSV export**, **cron presets**,
  **database optimize** (honest not-run in demo).
- **Language selector** in the top bar: 63 world languages, searchable,
  native names, persisted per browser/user, RTL for Arabic/Urdu/
  Persian/Hebrew. UI chrome/menus/dashboard translated for 20 major
  languages; other languages honestly fall back to English (labelled
  in the dropdown) until dictionaries are added.
- **Invoice/Billing menu removed** (the project owner): no Billing menu, submenu
  or dashboard tile for any role; billing API remains internal only.
  Dashboard tile replaced, still exactly 7 tiles per line.
- Accessibility/print polish: focus-visible rings, reduced motion,
  print stylesheet, keyboard shortcuts help (`?`).

See `docs/POWERFUL-UPGRADE.md` for the roadmap of what remains.
