#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# LiraPanel v1.2.7 simulated-fresh-install test (dry-run only).
#
# Covers the fresh-manual-install failures: nginx installed+enabled
# but NOT active yet (plain `systemctl reload nginx` fails on an
# inactive unit and aborted the installer under set -e), and a
# missing PHP-FPM pool directory / default www pool (php-fpm refuses
# to start, or starts without the shared socket). The installer must
# plan `reload-or-restart` and a pool repair that never overwrites an
# existing pool. Also checks the final success box (Username: admin,
# mock password in dry-run, website credit) and the final package
# name lirapanel-v<version>-node.zip (release bootstrap keeps the old
# -vps.zip asset name only for pinned releases up to v1.2.1).
# Nothing is installed and no system state is changed.
#
# Usage: bash scripts/installer-fresh-test.sh [path-to-install.sh]
set -u
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INSTALL_SH="${1:-$HERE/../apps/installer/install.sh}"
[ -f "$INSTALL_SH" ] || INSTALL_SH="$HERE/../install.sh"
UNINSTALL_SH="$(dirname "$INSTALL_SH")/uninstall.sh"
RELEASE_SH="$HERE/../../lirapanel-website/release/install.sh"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
export LIRAPANEL_SYSTEM_HOSTNAME_OVERRIDE="" # deterministic: no public system hostname
PASS=0; FAIL=0
ok()   { PASS=$((PASS+1)); printf 'PASS %s\n' "$1"; }
bad()  { FAIL=$((FAIL+1)); printf 'FAIL %s\n' "$1"; }
check(){ if grep -qF -- "$3" "$2"; then ok "$1"; else bad "$1 (missing: $3)"; fi; }
checknt(){ if grep -qF -- "$3" "$2"; then bad "$1 (unexpected: $3)"; else ok "$1"; fi; }

printf 'ID="ubuntu"\nVERSION_ID="24.04"\nPRETTY_NAME="Ubuntu 24.04.5 LTS"\nVERSION_CODENAME=noble\n' > "$TMP/ubuntu.os-release"
printf 'ID="almalinux"\nVERSION_ID="9.4"\nPRETTY_NAME="AlmaLinux 9.4"\n' > "$TMP/alma.os-release"

for os in ubuntu alma; do
  # ubuntu: DNS points here (SSL success preview). alma: DNS points
  # elsewhere (SSL FAILED / not-complete preview, never fake success).
  if [ "$os" = "ubuntu" ]; then dns_ips="203.0.113.10"; else dns_ips="198.51.100.9"; fi
  LIRAPANEL_OS_RELEASE_FILE="$TMP/$os.os-release" \
  LIRAPANEL_SERVER_IPS_OVERRIDE="203.0.113.10" \
  LIRAPANEL_PANEL_DNS_IPS_OVERRIDE="$dns_ips" \
    bash "$INSTALL_SH" --dry-run --non-interactive \
    --hostname=panel.example.com < /dev/null > "$TMP/$os.txt" 2>&1
  echo "exit=$?" >> "$TMP/$os.txt"
  check "$os dry exit 0" "$TMP/$os.txt" "exit=0"
  # nginx inactive on fresh install: reload-or-restart, never plain reload.
  check "$os nginx reload-or-restart" "$TMP/$os.txt" "systemctl reload-or-restart nginx"
  checknt "$os no plain nginx reload" "$TMP/$os.txt" "systemctl reload nginx"
  # PHP pool missing: repair planned before FPM start.
  check "$os php pool repair plan" "$TMP/$os.txt" "Would ensure PHP"
  check "$os php pool no overwrite" "$TMP/$os.txt" "existing pools are never overwritten"
  # Final box (simplified): admin username, mock (not real) password,
  # one SSL line, More info / Troubleshooting line.
  check "$os box username admin" "$TMP/$os.txt" "Username:     admin"
  check "$os box mock password" "$TMP/$os.txt" "Password:     <mock-password:"
  check "$os box admin url" "$TMP/$os.txt" "Admin URL:    https://panel.example.com:2087"
  check "$os box more-info" "$TMP/$os.txt" "More info or Troubleshooting visit https://lirapanel.com"
  checknt "$os box no old credit" "$TMP/$os.txt" "Thank you for choosing LiraPanel"
done
check "ubuntu box success title" "$TMP/ubuntu.txt" "LiraPanel v1.2.7 installed successfully"
check "ubuntu box ssl verified" "$TMP/ubuntu.txt" "SSL: Let's Encrypt active and verified — no browser warning."
check "ubuntu dns preflight ok" "$TMP/ubuntu.txt" "DNS check OK: panel.example.com -> 203.0.113.10"
check "alma box ssl failed title" "$TMP/alma.txt" "panel SSL FAILED — NOT complete"
checknt "alma box no fake success" "$TMP/alma.txt" "installed successfully"
check "alma ssl exact reason" "$TMP/alma.txt" "DNS A record for panel.example.com points to 198.51.100.9, but this server is 203.0.113.10"
check "alma dns fix record" "$TMP/alma.txt" "Type: A    Name/Host: panel    Value: 203.0.113.10"
check "alma box ssl failed line" "$TMP/alma.txt" "SSL FAILED:"
check "alma box more-info" "$TMP/alma.txt" "More info or Troubleshooting visit https://lirapanel.com"
check "alma box admin email" "$TMP/alma.txt" "Admin email (also works for sign-in):"
check "alma certbot log path" "$TMP/alma.txt" "/var/log/lirapanel-certbot.log"
check "alma would stop noninteractive" "$TMP/alma.txt" "would STOP here (exit 4)"
check "ubuntu pool dir" "$TMP/ubuntu.txt" "pool dir /etc/php/8.3/fpm/pool.d"
check "ubuntu pool socket" "$TMP/ubuntu.txt" "listening on /run/php/php8.3-fpm.sock (user www-data)"
check "alma pool dir" "$TMP/alma.txt" "pool dir /etc/opt/remi/php83/php-fpm.d"
check "alma pool socket" "$TMP/alma.txt" "listening on /var/opt/remi/php83/run/php-fpm/www.sock (user nginx)"

# No plain nginx reload anywhere in installer/uninstaller code.
if grep -qF "systemctl reload nginx" "$INSTALL_SH"; then
  bad "installer has no plain systemctl reload nginx"
else ok "installer has no plain systemctl reload nginx"; fi
if [ -f "$UNINSTALL_SH" ]; then
  if grep -qF "systemctl reload nginx" "$UNINSTALL_SH"; then
    bad "uninstaller has no plain systemctl reload nginx"
  else ok "uninstaller has no plain systemctl reload nginx"; fi
fi

# Bad flag values refuse early, install nothing.
LIRAPANEL_OS_RELEASE_FILE="$TMP/ubuntu.os-release" \
  bash "$INSTALL_SH" --dry-run --hostname --with-docker < /dev/null > "$TMP/badhost.txt" 2>&1
echo "exit=$?" >> "$TMP/badhost.txt"
check "flag-like hostname refused" "$TMP/badhost.txt" "exit=2"
checknt "flag-like hostname installs nothing" "$TMP/badhost.txt" "apt-get install"
bash "$INSTALL_SH" --dry-run --admin-email=not-an-email < /dev/null > "$TMP/badmail.txt" 2>&1
echo "exit=$?" >> "$TMP/badmail.txt"
check "invalid admin email refused" "$TMP/badmail.txt" "exit=2"

# Final package name: lirapanel-v<version>-node.zip.
check "installer header node package" "$INSTALL_SH" "lirapanel-v1.2.7-node.zip"
if [ -f "$HERE/package-release.py" ]; then
  check "package-release node zip" "$HERE/package-release.py" 'lirapanel-v{VERSION}-node.zip'
  checknt "package-release no vps zip" "$HERE/package-release.py" "-vps.zip"
fi
if [ -f "$HERE/update.sh" ]; then
  check "update usage node zip" "$HERE/update.sh" "lirapanel-vX.Y.Z-node.zip"
fi

# Release bootstrap logic (skipped in the packaged zip, where the
# website tree is not present).
if [ -f "$RELEASE_SH" ]; then
  LIRAPANEL_DRY_RUN=1 bash "$RELEASE_SH" > "$TMP/rel-default.txt" 2>&1
  echo "exit=$?" >> "$TMP/rel-default.txt"
  check "release default v1.2.7 node" "$TMP/rel-default.txt" \
    "primary:  https://lirapanel.com/release/lirapanel-v1.2.7-node.zip"
  check "release fallback node" "$TMP/rel-default.txt" \
    "fallback: https://github.com/lirapanel/lirapanel-repo/releases/download/v1.2.7/lirapanel-v1.2.7-node.zip"
  LIRAPANEL_DRY_RUN=1 LIRAPANEL_VERSION=v1.2.1 bash "$RELEASE_SH" > "$TMP/rel-old.txt" 2>&1
  check "release pin v1.2.1 keeps vps name" "$TMP/rel-old.txt" \
    "primary:  https://lirapanel.com/release/lirapanel-v1.2.1-vps.zip"
  LIRAPANEL_DRY_RUN=1 LIRAPANEL_VERSION=1.3.0 bash "$RELEASE_SH" > "$TMP/rel-new.txt" 2>&1
  check "release pin 1.3.0 node name" "$TMP/rel-new.txt" \
    "primary:  https://lirapanel.com/release/lirapanel-v1.3.0-node.zip"
  LIRAPANEL_DRY_RUN=1 LIRAPANEL_RELEASE_URL="https://example.com/custom.zip" \
    bash "$RELEASE_SH" > "$TMP/rel-explicit.txt" 2>&1
  check "release explicit url" "$TMP/rel-explicit.txt" "primary:  https://example.com/custom.zip"
  checknt "release explicit url no fallback" "$TMP/rel-explicit.txt" "fallback:"
  # Dry-run prints the URL only: it must work without root.
  if command -v runuser >/dev/null 2>&1 && id nobody >/dev/null 2>&1; then
    cp "$RELEASE_SH" "$TMP/release-install.sh"; chmod 755 "$TMP" "$TMP/release-install.sh"
    runuser -u nobody -- env LIRAPANEL_DRY_RUN=1 bash "$TMP/release-install.sh" \
      > "$TMP/rel-nobody.txt" 2>&1
    echo "exit=$?" >> "$TMP/rel-nobody.txt"
    check "release dry-run without root" "$TMP/rel-nobody.txt" "lirapanel-v1.2.7-node.zip"
    check "release dry-run nobody exit 0" "$TMP/rel-nobody.txt" "exit=0"
  else
    printf 'SKIP release non-root dry-run (runuser/nobody not available)\n'
  fi
else
  printf 'SKIP release bootstrap tests (website tree not present)\n'
fi

# --- SSL gate: preflight stop / skip / quit, certbot root causes ----
# Non-interactive real run with DNS mismatch must stop BEFORE
# installing anything (exit 4). Root-only: the root check runs first.
if [ "$(id -u)" = "0" ]; then
  LIRAPANEL_OS_RELEASE_FILE="$TMP/ubuntu.os-release" \
  LIRAPANEL_SERVER_IPS_OVERRIDE="203.0.113.10" \
  LIRAPANEL_PANEL_DNS_IPS_OVERRIDE="198.51.100.9" \
    bash "$INSTALL_SH" --non-interactive --hostname=panel.example.com \
    < /dev/null > "$TMP/preflight-stop.txt" 2>&1
  echo "exit=$?" >> "$TMP/preflight-stop.txt"
  check "preflight mismatch exit 4" "$TMP/preflight-stop.txt" "exit=4"
  check "preflight stop reason" "$TMP/preflight-stop.txt" "STOPPED before installing"
  checknt "preflight installs nothing" "$TMP/preflight-stop.txt" "apt-get install"
  check "preflight retry command" "$TMP/preflight-stop.txt" "--hostname=panel.example.com --non-interactive"
else
  printf 'SKIP preflight stop test (needs root)\n'
fi

# Interactive preflight via pty (dry-run prompt hook): skip, quit,
# and retry-then-skip.
if command -v script >/dev/null 2>&1; then
  sslpty() { # name, input
    printf '%b' "$2" | LIRAPANEL_PROMPT_IN_DRY_RUN=1 \
      LIRAPANEL_OS_RELEASE_FILE="$TMP/ubuntu.os-release" \
      LIRAPANEL_SERVER_IPS_OVERRIDE="203.0.113.10" \
      LIRAPANEL_PANEL_DNS_IPS_OVERRIDE="198.51.100.9" \
      timeout 60 script -qec "bash '$INSTALL_SH' --dry-run --hostname=panel.example.com" /dev/null \
      > "$TMP/$1.txt" 2>&1
    echo "exit=$?" >> "$TMP/$1.txt"
    printf '%s' "$TMP/$1.txt"
  }
  D="$(sslpty ssl_skip 's\n')"
  check "preflight skip continues" "$D" "Skipping panel SSL for now"
  check "preflight skip box NOT complete" "$D" "panel SSL was skipped — NOT complete"
  checknt "preflight skip no plain success" "$D" "installed successfully"
  D="$(sslpty ssl_quit 'q\n')"
  check "preflight quit exit 4" "$D" "exit=4"
  check "preflight quit installs nothing" "$D" "Quit at the DNS preflight. Nothing was installed"
  D="$(sslpty ssl_retry_skip '\ns\n')"
  check "preflight retry rechecks" "$D" "Still not pointing here"
  check "preflight retry then skip" "$D" "Skipping panel SSL for now"
else
  printf 'SKIP ssl preflight pty tests (script/pty not found)\n'
fi

# Certbot failure classification (extracted function, fake logs):
# rate-limit, CAA, DNS, unauthorized/vhost-webroot, port-80 firewall.
{
  printf 'say() { printf "%%s\\n" "$*"; }\n'
  printf 'ACME_WEBROOT=/var/www/lirapanel-acme\n'
  printf 'PANEL_SERVER_IPS="203.0.113.10"\n'
  awk '/^panel_dns_fix_instructions\(\)/,/^}/' "$INSTALL_SH"
  awk '/^classify_certbot_failure\(\)/,/^}/' "$INSTALL_SH"
} > "$TMP/classify.sh"
classify() { # name, logtext, expected
  printf '%s\n' "$2" > "$TMP/$1.log"
  bash -c '. "$1"; classify_certbot_failure "$2" panel.example.com' _ \
    "$TMP/classify.sh" "$TMP/$1.log" > "$TMP/$1.txt" 2>&1
  check "certbot cause $1" "$TMP/$1.txt" "$3"
}
classify ratelimit "too many certificates already issued" "RATE LIMIT"
classify caa "CAA record does not permit issuance" "CAA record forbids"
classify dnsfail "DNS problem: NXDOMAIN looking up A" "does not resolve to this server"
classify unauth "unauthorized: Invalid response from http://panel.example.com/.well-known/acme-challenge/x [404]" "nginx vhost / webroot problem"
classify port80 "Timeout during connect (likely firewall problem)" "could not connect to panel.example.com on port 80"
check "certbot standalone fallback present" "$INSTALL_SH" "certbot certonly --standalone"
check "certbot standalone restarts nginx always" "$INSTALL_SH" "nginx restarted after the certbot standalone attempt"
check "certbot no-retry classifier present" "$INSTALL_SH" "certbot_failure_no_retry"
checknt "no HSTS header in installer" "$INSTALL_SH" "add_header Strict-Transport-Security"
check "acme selftest present" "$INSTALL_SH" "ACME webroot self-test OK"
check "https verify no -k" "$INSTALL_SH" 'curl -fsS --max-time 10 -o /dev/null "https://$host:2087/"'

printf '\nInstaller fresh: %s passed, %s failed\n' "$PASS" "$FAIL"
[ "$FAIL" = "0" ]
