# Upgrade VeloPanel v0.6.0 → v0.7.0

Test VPS only. Your websites, accounts, mailboxes, apps, plugins,
state and secrets are preserved.

```bash
# 1. Upload + unzip the new release next to the old one
scp velopanel-v0.7.0-vps-test.zip root@YOUR_VPS_IP:/root/
ssh root@YOUR_VPS_IP
cd /root && unzip velopanel-v0.7.0-vps-test.zip && cd velopanel-v0.7.0

# 2. Preview, then upgrade (same flags you installed with, plus any new opt-ins)
sudo bash install.sh --dry-run
sudo bash install.sh
# optional new extras:
# sudo bash install.sh --with-rspamd --with-clamav --with-modsecurity
```

What the installer does on upgrade:

- Detects the existing install (`/var/lib/velopanel/state.json`).
- Backs up `state.json`, `/etc/velopanel/velopanel.env` and
  `secret.key` (0600) before changing anything.
- Does **not** regenerate the admin password; does not delete
  websites, mail, DNS zones, apps, plugins or keys.
- Replaces panel binaries + web UI, restarts panel services.
- Branding/API tokens/sessions settings are additive state — old
  state files load unchanged (defaults: VeloPanel branding, no tokens).

After upgrade: hard-refresh the panel (Ctrl+Shift+R), confirm the
footer/sidebar shows v0.7.0, then run checklist tests 55–62 in
`docs/INSTALL-VPS.md`.

Rollback: reinstall the v0.6.0 package the same way; if state was
damaged, restore the backed-up `state.json` + `secret.key` first
(stop `velopanel-api`, copy files back, start it).
