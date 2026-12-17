#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# LiraPanel v1.2.3 installer hostname test (dry-run only, mocked OS).
#
# Verifies: --hostname=HOST and --hostname HOST, normalisation,
# invalid-hostname refusal, IP hostname handling, non-interactive
# IP/hostname fallback, the interactive /dev/tty prompt (via a pty:
# typed hostname, Enter-to-skip, invalid-then-valid), no prompt
# without a tty (setsid), the Let's Encrypt attempt plan, and the
# success-box rendering with a mock password (never a real one).
# Nothing is installed and no system state is changed.
#
# Usage: bash scripts/installer-hostname-test.sh [path-to-install.sh]
set -u
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INSTALL_SH="${1:-$HERE/../apps/installer/install.sh}"
[ -f "$INSTALL_SH" ] || INSTALL_SH="$HERE/../install.sh"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
PASS=0; FAIL=0
ok()   { PASS=$((PASS+1)); printf 'PASS %s\n' "$1"; }
bad()  { FAIL=$((FAIL+1)); printf 'FAIL %s\n' "$1"; }
check(){ if grep -qF -- "$3" "$2"; then ok "$1"; else bad "$1 (missing: $3)"; fi; }
checknt(){ if grep -qF -- "$3" "$2"; then bad "$1 (unexpected: $3)"; else ok "$1"; fi; }

printf 'ID="ubuntu"\nVERSION_ID="24.04"\nPRETTY_NAME="Ubuntu 24.04.5 LTS"\nVERSION_CODENAME=noble\n' > "$TMP/ubuntu.os-release"
export LIRAPANEL_OS_RELEASE_FILE="$TMP/ubuntu.os-release"

# dry NAME [flags...] — non-interactive dry-run, stdin closed.
dry() {
  local name="$1"; shift
  bash "$INSTALL_SH" --dry-run "$@" < /dev/null > "$TMP/$name.txt" 2>&1
  echo "exit=$?" >> "$TMP/$name.txt"
  printf '%s' "$TMP/$name.txt"
}

# --- --hostname flag ---------------------------------------------------
# Simulate DNS A pointing at this server, so the SSL gate previews a
# verified Let's Encrypt success box (mismatch cases are in
# installer-fresh-test.sh).
export LIRAPANEL_SERVER_IPS_OVERRIDE="203.0.113.10"
export LIRAPANEL_PANEL_DNS_IPS_OVERRIDE="203.0.113.10"
D="$(dry flag_eq --hostname=panel.example.com --with-webmail)"
check "flag= exit 0" "$D" "exit=0"
check "flag= hostname source" "$D" "Panel hostname: panel.example.com (source: flag)"
check "flag= env recorded" "$D" "LIRA_PANEL_HOSTNAME=panel.example.com"
check "flag= ssl attempt plan" "$D" "certbot certonly --webroot -w /var/www/lirapanel-acme -d panel.example.com"
check "flag= hostname vhost plan" "$D" "Would write panel hostname vhost (http) for panel.example.com"
check "box admin url" "$D" "Admin URL:    https://panel.example.com:2087"
check "box user url" "$D" "User URL:     https://panel.example.com:2083"
check "box username admin" "$D" "Username:     admin"
check "box webmail url" "$D" "WebMail URL:  https://panel.example.com:2083/webmail/"
check "box mock password" "$D" "Password:     <mock-password:"
check "box credit" "$D" "Thank you for choosing LiraPanel — Free & Open Source Web Control | https://lirapanel.com"
check "box version" "$D" "LiraPanel v1.2.3 installed successfully"
check "box ssl verified" "$D" "SSL: Let's Encrypt active and verified for panel.example.com"
check "dns preflight ok" "$D" "DNS check OK: panel.example.com -> 203.0.113.10"

D="$(dry flag_space --hostname panel2.example.com)"
check "flag space form" "$D" "Panel hostname: panel2.example.com (source: flag)"

D="$(dry flag_norm --hostname=https://Panel.Example.COM/)"
check "flag normalised" "$D" "Panel hostname: panel.example.com (source: flag)"

D="$(dry flag_bad --hostname='bad host!')"
check "invalid hostname exit 2" "$D" "exit=2"
check "invalid hostname error" "$D" "ERROR: invalid --hostname value"
checknt "invalid hostname installs nothing" "$D" "apt-get install"

D="$(dry flag_missing --hostname)"
check "missing hostname value exit 2" "$D" "exit=2"

D="$(dry flag_ip --hostname=203.0.113.10)"
check "ip hostname urls" "$D" "Admin URL:    https://203.0.113.10:2087"
check "ip hostname ssl skipped" "$D" "no panel hostname or Let's Encrypt SSL is set for an IP"
checknt "ip hostname not stored" "$D" "LIRA_PANEL_HOSTNAME=203.0.113.10"

D="$(dry flag_nossl --hostname=panel.example.com --without-ssl)"
check "without-ssl attempt skipped" "$D" "SSL attempt skipped (--without-ssl)"
checknt "without-ssl no certbot plan" "$D" "certbot certonly"

D="$(dry flag_reserved --hostname=panel.local)"
check "reserved hostname ssl skipped" "$D" "reserved/local name"
checknt "reserved hostname no certbot plan" "$D" "certbot certonly"

# --- Non-interactive fallback ------------------------------------------
D="$(dry fallback --non-interactive)"
check "fallback exit 0" "$D" "exit=0"
check "fallback noted" "$D" "fall back to the server IP/hostname"
check "fallback box username" "$D" "Username:     admin"
check "fallback box credit" "$D" "Thank you for choosing LiraPanel"

# No tty at all (setsid detaches the controlling terminal): even with
# the dry-run prompt test hook on, it must fall back, never hang.
if command -v setsid >/dev/null 2>&1; then
  LIRAPANEL_PROMPT_IN_DRY_RUN=1 setsid bash "$INSTALL_SH" --dry-run \
    < /dev/null > "$TMP/notty.txt" 2>&1
  echo "exit=$?" >> "$TMP/notty.txt"
  check "no-tty fallback exit 0" "$TMP/notty.txt" "exit=0"
  check "no-tty fallback noted" "$TMP/notty.txt" "fall back to the server IP/hostname"
  checknt "no-tty no prompt" "$TMP/notty.txt" "Press Enter to skip"
else
  printf 'SKIP no-tty tests (setsid not found)\n'
fi

# --- Interactive prompt (pty) ------------------------------------------
# LIRAPANEL_PROMPT_IN_DRY_RUN=1 enables the prompt in dry-run so the
# exact prompt logic can be tested without a real install.
if command -v script >/dev/null 2>&1; then
  pty() { # name, input
    printf '%s' "$2" | LIRAPANEL_PROMPT_IN_DRY_RUN=1 \
      script -qec "bash '$INSTALL_SH' --dry-run" /dev/null \
      > "$TMP/$1.txt" 2>&1
    echo "exit=$?" >> "$TMP/$1.txt"
    printf '%s' "$TMP/$1.txt"
  }
  D="$(pty prompt_typed 'panel.example.com
')"
  check "prompt shown" "$D" "Panel hostname (e.g. panel.example.com)"
  check "prompt typed hostname" "$D" "Panel hostname: panel.example.com (source: prompt)"
  check "prompt box admin url" "$D" "Admin URL:    https://panel.example.com:2087"

  D="$(pty prompt_skip '
')"
  check "prompt enter skips" "$D" "No panel hostname entered"
  check "prompt skip box username" "$D" "Username:     admin"

  D="$(pty prompt_retry 'bad host!
panel.example.com
')"
  check "prompt invalid retry" "$D" "Not a valid hostname"
  check "prompt retry then valid" "$D" "Panel hostname: panel.example.com (source: prompt)"
else
  printf 'SKIP prompt tests (script/pty not found)\n'
fi

printf '\nInstaller hostname: %s passed, %s failed\n' "$PASS" "$FAIL"
[ "$FAIL" = "0" ]
