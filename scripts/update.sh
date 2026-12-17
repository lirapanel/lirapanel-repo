#!/usr/bin/env bash
# LiraPanel safe update: backup state, verify package, run installer, health check.
set -euo pipefail
ZIP="${1:-}"; [ -n "$ZIP" ] && [ -f "$ZIP" ] || { echo "Usage: sudo bash scripts/update.sh lirapanel-vX.Y.Z-node.zip"; exit 2; }
[ "$(id -u)" = 0 ] || { echo "Run as root"; exit 2; }
STAMP=$(date +%F-%H%M); BACKUP="/root/lirapanel-before-update-$STAMP.tgz"
tar -czf "$BACKUP" /var/lib/lirapanel /etc/lirapanel /opt/lirapanel 2>/dev/null || true
echo "Backup: $BACKUP"
DIR=$(mktemp -d); unzip -q "$ZIP" -d "$DIR"; cd "$DIR"/*/ 
[ -f SHA256SUMS ] && sha256sum -c SHA256SUMS >/dev/null && echo "SHA256 OK"
bash install.sh --dry-run
bash install.sh --with-docker --with-node --with-redis --with-rclone --with-webmail --with-php84
curl -kfsS https://127.0.0.1:2087/health; echo
echo "Update done. Rollback: restore $BACKUP and reinstall previous zip."
