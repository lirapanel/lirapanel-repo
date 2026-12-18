#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# LiraPanel v1.2.8 installer hostname test (dry-run only, mocked OS).
#
# Verifies: --hostname=HOST and --hostname HOST, normalisation,
# invalid-hostname refusal, IP hostname handling, non-interactive
# IP/hostname fallback, the interactive /dev/tty prompt (via a pty:
# typed hostname, Enter-to-skip, invalid-then-valid), no prompt
# without a tty (setsid), the Let's Encrypt attempt plan, and the
# success-box rendering with a mock password (never a real one).
# SSL fix cases: a public system hostname is the default panel
# hostname (prompt Enter adopts it; non-interactive adopts it and
# stops before installing when DNS does not point here), explicit
# SSL skips are NOT complete (never plain self-signed success), no
# HSTS header in installer vhosts, and the certbot webroot ->
# standalone fallback (stubbed systemctl/certbot, nginx always
# restarted).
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
# No public system hostname by default, whatever machine runs this;
# candidate cases below override it per run.
export LIRAPANEL_SYSTEM_HOSTNAME_OVERRIDE=""

# dry NAME [flags...] — non-interactive dry-run, stdin closed.
dry() {
  local name="$1"; shift
  bash "$INSTALL_SH" --dry-run "$@" < /dev/null > "$TMP/$name.txt" 2>&1
  echo "exit=$?" >> "$TMP/$name.txt"
  printf '%s' "$TMP/$name.txt"
}

# dry_sys NAME SYSTEM_HOSTNAME DNS_IPS [flags...] — dry-run with a
# simulated system hostname + DNS answer.
dry_sys() {
  local name="$1" sys="$2" dns="$3"; shift 3
  LIRAPANEL_SYSTEM_HOSTNAME_OVERRIDE="$sys" \
  LIRAPANEL_PANEL_DNS_IPS_OVERRIDE="$dns" \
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
check "box more-info" "$D" "More info or Troubleshooting visit https://lirapanel.com"
checknt "box no old credit" "$D" "Thank you for choosing LiraPanel"
check "box version" "$D" "LiraPanel v1.2.8 installed successfully"
check "box ssl verified" "$D" "SSL: Let's Encrypt active and verified — no browser warning."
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
check "without-ssl known hostname NOT complete" "$D" "panel SSL was skipped — NOT complete"
checknt "without-ssl no plain success" "$D" "installed successfully"

D="$(dry flag_reserved --hostname=panel.local)"
check "reserved hostname ssl skipped" "$D" "reserved/local name"
checknt "reserved hostname no certbot plan" "$D" "certbot certonly"

# --- Non-interactive fallback ------------------------------------------
D="$(dry fallback --non-interactive)"
check "fallback exit 0" "$D" "exit=0"
check "fallback noted" "$D" "fall back to the server IP/hostname"
check "fallback box username" "$D" "Username:     admin"
check "fallback box more-info" "$D" "More info or Troubleshooting visit https://lirapanel.com"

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

# --- Public system hostname = default panel hostname (SSL fix) -------
# The bug: fresh install, no --hostname / Enter / non-interactive,
# fell back to the IP with a self-signed "success", while opening
# https://<system-hostname>:2087 was ERR_CERT_AUTHORITY_INVALID
# with no Proceed button (prior HSTS). Now the candidate is adopted
# and verified Let's Encrypt is required for success.
CAND="panel.example.com"
D="$(dry_sys cand_ok "$CAND" 203.0.113.10 --non-interactive)"
check "candidate adopted non-interactive" "$D" "Panel hostname: $CAND (source: system-hostname)"
check "candidate env recorded" "$D" "LIRA_PANEL_HOSTNAME=$CAND"
check "candidate dns ok" "$D" "DNS check OK: $CAND -> 203.0.113.10"
check "candidate webroot plan" "$D" "certbot certonly --webroot -w /var/www/lirapanel-acme -d $CAND"
check "candidate standalone fallback plan" "$D" "certbot certonly"
check "candidate standalone stop/restart plan" "$D" "systemctl stop nginx"
check "candidate standalone restart always plan" "$D" "nginx restarted ALWAYS"
check "candidate no HSTS plan" "$D" "NO HSTS header"
check "candidate box admin url" "$D" "Admin URL:    https://$CAND:2087"
check "candidate box ssl verified" "$D" "SSL: Let's Encrypt active and verified — no browser warning."
check "candidate box success" "$D" "installed successfully"

D="$(dry_sys cand_mismatch "$CAND" 198.51.100.9 --non-interactive)"
check "candidate mismatch adopted" "$D" "Panel hostname: $CAND (source: system-hostname)"
check "candidate mismatch would stop exit 4" "$D" "would STOP here (exit 4) before installing anything"
check "candidate mismatch no certbot" "$D" "would NOT call certbot"
check "candidate mismatch box NOT complete" "$D" "panel SSL FAILED — NOT complete"
checknt "candidate mismatch no plain success" "$D" "installed successfully"
check "candidate mismatch box more-info" "$D" "More info or Troubleshooting visit https://lirapanel.com"

# Real (non-dry) non-interactive candidate + DNS mismatch must stop
# BEFORE installing anything (exit 4). Root-only: root check first.
if [ "$(id -u)" = "0" ]; then
  LIRAPANEL_SYSTEM_HOSTNAME_OVERRIDE="$CAND" \
  LIRAPANEL_SERVER_IPS_OVERRIDE="203.0.113.10" \
  LIRAPANEL_PANEL_DNS_IPS_OVERRIDE="198.51.100.9" \
    bash "$INSTALL_SH" --non-interactive \
    < /dev/null > "$TMP/cand_stop.txt" 2>&1
  echo "exit=$?" >> "$TMP/cand_stop.txt"
  check "candidate mismatch real exit 4" "$TMP/cand_stop.txt" "exit=4"
  check "candidate mismatch real stopped" "$TMP/cand_stop.txt" "STOPPED before installing"
  check "candidate mismatch real retry" "$TMP/cand_stop.txt" "--hostname=$CAND --non-interactive"
  checknt "candidate mismatch installs nothing" "$TMP/cand_stop.txt" "apt-get install"
else
  printf 'SKIP candidate preflight stop test (needs root)\n'
fi

D="$(dry_sys cand_nossl "$CAND" 203.0.113.10 --non-interactive --without-ssl)"
check "candidate without-ssl adopted" "$D" "Panel hostname: $CAND (source: system-hostname)"
check "candidate without-ssl NOT complete" "$D" "panel SSL was skipped — NOT complete"
checknt "candidate without-ssl no plain success" "$D" "installed successfully"
checknt "candidate without-ssl no certbot plan" "$D" "certbot certonly"

# Reserved/local system hostname is NOT a candidate: old IP fallback.
D="$(dry_sys cand_reserved "srv.local" 203.0.113.10 --non-interactive)"
check "reserved system hostname fallback" "$D" "no public system hostname"
checknt "reserved system hostname not adopted" "$D" "source: system-hostname"
check "reserved system hostname box success" "$D" "installed successfully"

# No HSTS header anywhere in the installer vhosts.
checknt "no HSTS header in installer" "$INSTALL_SH" "add_header Strict-Transport-Security"

# Prompt with a candidate: Enter adopts it; typing skip is the
# explicit IP-fallback choice and is reported NOT complete.
if command -v script >/dev/null 2>&1; then
  pty_sys() { # name, input, system-hostname, dns-ips
    printf '%s' "$2" | LIRAPANEL_PROMPT_IN_DRY_RUN=1 \
      LIRAPANEL_SYSTEM_HOSTNAME_OVERRIDE="$3" \
      LIRAPANEL_PANEL_DNS_IPS_OVERRIDE="$4" \
      script -qec "bash '$INSTALL_SH' --dry-run" /dev/null \
      > "$TMP/$1.txt" 2>&1
    echo "exit=$?" >> "$TMP/$1.txt"
    printf '%s' "$TMP/$1.txt"
  }
  D="$(pty_sys cand_prompt_enter '
' "$CAND" 203.0.113.10)"
  check "candidate prompt default shown" "$D" "Press Enter to use $CAND as the panel hostname"
  check "candidate prompt enter adopts" "$D" "Panel hostname: $CAND (source: system-hostname-prompt)"
  check "candidate prompt box admin url" "$D" "Admin URL:    https://$CAND:2087"
  check "candidate prompt box success" "$D" "installed successfully"

  D="$(pty_sys cand_prompt_skip 'skip
' "$CAND" 203.0.113.10)"
  check "candidate prompt skip noted" "$D" "Panel hostname skipped by your choice"
  check "candidate prompt skip NOT complete" "$D" "panel SSL was skipped — NOT complete"
  checknt "candidate prompt skip no plain success" "$D" "installed successfully"
  check "candidate prompt skip box more-info" "$D" "More info or Troubleshooting visit https://lirapanel.com"

  D="$(pty_sys cand_prompt_invalid 'bad host!
bad host!
bad host!
' "$CAND" 203.0.113.10)"
  check "candidate prompt invalid x3 adopts candidate" "$D" "Panel hostname: $CAND (source: system-hostname-prompt)"
  checknt "candidate prompt invalid x3 no IP fallback" "$D" "using $CAND (fallback)"
else
  printf 'SKIP candidate prompt tests (script/pty not found)\n'
fi

# --- Certbot webroot -> standalone fallback (stubbed) -----------------
# Extract the helpers and stub systemctl/certbot: standalone must
# stop nginx, run certbot --standalone, and ALWAYS restart nginx
# (certbot success, certbot failure, and nginx-stop failure alike).
{
  printf 'say() { printf "%%s\\n" "$*"; }\n'
  printf 'warn() { printf "WARNING: %%s\\n" "$*" >&2; }\n'
  printf 'ACME_WEBROOT=/var/www/lirapanel-acme\n'
  printf 'systemctl() { printf "systemctl %%s\\n" "$*" >> "$CALLS"; if [ "$1" = "stop" ]; then return "${STOP_RC:-0}"; fi; return 0; }\n'
  printf 'CERTBOT_DEPLOY_HOOK=%s/renewal-hooks/deploy/lirapanel-reload-nginx\n' "$TMP"
  printf 'certbot() { printf "certbot %%s\\n" "$*" >> "$CALLS"; case " $* " in *" --deploy-hook "*) [ -x "$CERTBOT_DEPLOY_HOOK" ] || { printf "Unable to find deploy-hook command\\n"; return 1; };; esac; if [ "${CERTBOT_HOOK_FAIL:-0}" = "1" ]; then case " $* " in *" --deploy-hook "*) printf "Unable to find deploy-hook command\\n"; return 1;; esac; fi; printf "fake certbot output\\n"; return "${CERTBOT_RC:-0}"; }\n'
  awk '/^ensure_certbot_deploy_hook\(\)/,/^}/' "$INSTALL_SH"
  awk '/^certbot_hook_args\(\)/,/^}/' "$INSTALL_SH"
  awk '/^certbot_failure_no_retry\(\)/,/^}/' "$INSTALL_SH"
  awk '/^run_certbot_webroot\(\)/,/^}/' "$INSTALL_SH"
  awk '/^run_certbot_standalone\(\)/,/^}/' "$INSTALL_SH"
} > "$TMP/certbot-helpers.sh"

CALLS="$TMP/calls_ok.txt"; : > "$CALLS"
CALLS="$CALLS" CERTBOT_RC=0 STOP_RC=0 bash -c \
  '. "$1"; run_certbot_standalone panel.example.com --register-unsafely-without-email "$2"; echo "rc=$?"' \
  _ "$TMP/certbot-helpers.sh" "$TMP/certbot_ok.log" > "$TMP/standalone_ok.txt" 2>&1
check "standalone success rc" "$TMP/standalone_ok.txt" "rc=0"
check "standalone nginx restarted msg" "$TMP/standalone_ok.txt" "nginx restarted after the certbot standalone attempt"
SEQ="$(tr '\n' ';' < "$CALLS")"
case "$SEQ" in
  "systemctl stop nginx;certbot certonly --standalone -d panel.example.com --non-interactive --agree-tos --keep-until-expiring --cert-name panel.example.com --deploy-hook $TMP/renewal-hooks/deploy/lirapanel-reload-nginx --register-unsafely-without-email;systemctl restart nginx;")
    ok "standalone order stop->certbot->restart" ;;
  *) bad "standalone order stop->certbot->restart (got: $SEQ)" ;;
esac

CALLS="$TMP/calls_fail.txt"; : > "$CALLS"
CALLS="$CALLS" CERTBOT_RC=7 STOP_RC=0 bash -c \
  '. "$1"; run_certbot_standalone panel.example.com --register-unsafely-without-email "$2"; echo "rc=$?"' \
  _ "$TMP/certbot-helpers.sh" "$TMP/certbot_fail.log" > "$TMP/standalone_fail.txt" 2>&1
check "standalone certbot failure rc kept" "$TMP/standalone_fail.txt" "rc=7"
check "standalone failure still restarts nginx" "$CALLS" "systemctl restart nginx"

CALLS="$TMP/calls_stop.txt"; : > "$CALLS"
CALLS="$CALLS" CERTBOT_RC=0 STOP_RC=5 bash -c \
  '. "$1"; run_certbot_standalone panel.example.com --register-unsafely-without-email "$2"; echo "rc=$?"' \
  _ "$TMP/certbot-helpers.sh" "$TMP/certbot_stop.log" > "$TMP/standalone_stop.txt" 2>&1
check "standalone stop-failure still runs certbot" "$CALLS" "certbot certonly --standalone"
check "standalone stop-failure still restarts nginx" "$CALLS" "systemctl restart nginx"

CALLS="$TMP/calls_web.txt"; : > "$CALLS"
CALLS="$CALLS" CERTBOT_RC=0 bash -c \
  '. "$1"; run_certbot_webroot panel.example.com --register-unsafely-without-email "$2"; echo "rc=$?"' \
  _ "$TMP/certbot-helpers.sh" "$TMP/certbot_web.log" > "$TMP/webroot.txt" 2>&1
check "webroot args" "$CALLS" "certbot certonly --webroot -w /var/www/lirapanel-acme -d panel.example.com"

printf 'too many certificates already issued\n' > "$TMP/noretry.log"
if bash -c '. "$1"; certbot_failure_no_retry "$2"' _ "$TMP/certbot-helpers.sh" "$TMP/noretry.log"; then
  ok "no-retry on rate limit"
else
  bad "no-retry on rate limit"
fi
printf 'unauthorized: Invalid response [404]\n' > "$TMP/retry.log"
if bash -c '. "$1"; certbot_failure_no_retry "$2"' _ "$TMP/certbot-helpers.sh" "$TMP/retry.log"; then
  bad "standalone retry allowed on unauthorized/webroot failure"
else
  ok "standalone retry allowed on unauthorized/webroot failure"
fi

CALLS="$TMP/calls_hookretry.txt"; : > "$CALLS"
CALLS="$CALLS" CERTBOT_HOOK_FAIL=1 bash -c \
  '. "$1"; run_certbot_webroot panel.example.com --register-unsafely-without-email "$2"; echo "rc=$?"' \
  _ "$TMP/certbot-helpers.sh" "$TMP/certbot_hookretry.log" > "$TMP/hookretry.txt" 2>&1
check "deploy-hook error retries without hook" "$TMP/hookretry.txt" "rc=0"
check "retry uses disable-hook-validation" "$CALLS" "--disable-hook-validation"
if [ -x "$TMP/renewal-hooks/deploy/lirapanel-reload-nginx" ]; then ok "deploy hook created executable before certbot"; else bad "deploy hook created executable before certbot"; fi

printf '\nInstaller hostname: %s passed, %s failed\n' "$PASS" "$FAIL"
[ "$FAIL" = "0" ]
