#!/usr/bin/env bash
# LiraPanel safe update: backup state, verify package, run installer, health check.
set -euo pipefail
ZIP="${1:-}"; [ -n "$ZIP" ] && [ -f "$ZIP" ] || { echo "Usage: sudo bash scripts/update.sh lirapanel-vX.Y.Z-node.zip"; exit 2; }
[ "$(id -u)" = 0 ] || { echo "Run as root"; exit 2; }
STAMP=$(date +%F-%H%M%S); BACKUP="/root/lirapanel-before-update-$STAMP.tgz"
BACKUP_PATHS=""; for d in /var/lib/lirapanel /etc/lirapanel /opt/lirapanel /etc/nginx/sites-available /etc/php /etc/letsencrypt; do [ -e "$d" ] && BACKUP_PATHS="$BACKUP_PATHS $d"; done
# shellcheck disable=SC2086
tar -czf "$BACKUP" $BACKUP_PATHS || { echo "Backup FAILED - update aborted"; rm -f "$BACKUP"; exit 1; }
tar -tzf "$BACKUP" >/dev/null || { echo "Backup verify FAILED - update aborted"; exit 1; }
echo "Backup: $BACKUP"
DIR=$(mktemp -d); trap 'rm -rf "$DIR"' EXIT; unzip -q "$ZIP" -d "$DIR"
ROOT=$(find "$DIR" -maxdepth 2 -name install.sh -print -quit); [ -n "$ROOT" ] || { echo "install.sh not found in zip"; exit 1; }; cd "$(dirname "$ROOT")"
[ -f SHA256SUMS ] || { echo "SHA256SUMS missing - update aborted"; exit 1; }
sha256sum -c SHA256SUMS >/dev/null || { echo "SHA256 FAILED - update aborted"; exit 1; }; echo "SHA256 OK"
bash install.sh --dry-run --non-interactive
bash install.sh --non-interactive
for i in $(seq 1 30); do curl -kfsS https://127.0.0.1:2087/health && break; sleep 2; [ "$i" = 30 ] && { echo "Health check FAILED"; exit 1; }; done; echo
echo "Update done. Rollback: restore $BACKUP and reinstall previous zip."
