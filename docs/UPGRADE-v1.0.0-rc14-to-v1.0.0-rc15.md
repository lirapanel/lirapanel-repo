# Upgrade: LiraPanel v1.0.0-rc14 → v1.0.0-rc15

Release candidate for a test VPS only — not production-ready.

## What changed (the project owner, 2026-12-16)

Dashboard layout: the feature tiles stay in the middle and a
cPanel-style **right-side stats rail** (~330 px, sticky on desktop)
shows storage, health, email and more:

- **Storage** — disk used/total/free bar + top 5 websites by disk.
- **Health** — CPU, memory (RAM), bandwidth (only when the API
  reports throughput; otherwise "not reported yet"), load, uptime,
  server health score + security score.
- **Services** — status dots for Nginx/PHP-FPM/MariaDB/Postfix/…
  from `/api/v1/system/services`.
- **Email** — mailboxes, mail domains, mail queue, DKIM-ready
  domains, Postfix/Dovecot/OpenDKIM/Webmail status, quick links.
- **At a glance** — websites/domains/databases/backups counts,
  Docker containers running/total, servers online, notifications,
  SSL HTTPS coverage (+ expiring certificates when the API reports
  expiry dates; otherwise it says expiry is not reported yet).
- **Quick actions** — website/mailbox/database/backup/files/Docker/
  monitor/security shortcuts.

Data is real API data, auto-refreshed every 30 seconds with a manual
refresh button and an "updated" time. If a stat source fails, that
section says unavailable and keeps the last known value — numbers are
never invented. Demo mode shows clearly labelled sample data.

Customer/reseller dashboards get the same right rail with their own
plan quotas as usage bars (disk, bandwidth, websites, databases,
email), top websites by disk, counts, SSL coverage and quick actions
— no admin endpoints are called for those roles.

Responsive: tiles stay exactly 7 per desktop line in the centre
column; on tablet/mobile the rail stacks below the tiles with no
horizontal overflow. Light/day theme by default, dark only when the
user selects it. Main content max width widened to 1680 px so the
centre tiles + rail fit comfortably; tile category labels move above
the tiles between 1280–1499 px so 7 tiles still fit per line.

Acceptance script: version check updated to rc15 and section 15
checks the rail data endpoints (metrics, services, mail
status/domains/mailboxes/queue, Docker).

## Upgrade steps

Same as previous upgrades — state, secrets, password, websites and
Docker stacks are preserved:

```bash
sudo tar -czf /root/lirapanel-rc14-backup-$(date +%F-%H%M).tgz \
  /var/lib/lirapanel /etc/lirapanel /opt/lirapanel
cd /root && unzip lirapanel-v1.0.0-rc15-vps-test.zip
cd lirapanel-v1.0.0-rc15
sudo bash install.sh --dry-run
sudo bash install.sh --with-docker --with-node --with-redis \
  --with-rclone --with-webmail --with-php84
bash scripts/acceptance-test.sh --create-test-records
```

Then hard-refresh the panel (Ctrl+F5) and check the dashboard:
tiles in the middle (7 per line), stats rail on the right.
