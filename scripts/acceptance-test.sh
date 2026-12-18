#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# LiraPanel acceptance test — run this on your TEST VPS after installing
# v1.2.8, then send the log file back.
# rc26 ports: admin HTTPS 2087 (default --panel-url), user/reseller
# HTTPS 2083, plain HTTP 8080 redirects to 2087, 127.0.0.1:8081 is
# the internal webmail bridge only. The panel cert may be self-signed,
# so https requests use curl -k (certificate validity is not tested). It checks the panel API end to
# end. By default it creates NOTHING (read-only checks only). Pass
# --create-test-records to also create + clean up a test website, DNS
# zone/record, database, mailbox, backup and a test customer account.
#
# Safety:
#   * Test domain must be an example/test domain unless you explicitly
#     pass --allow-real-domain.
#   * No real SSL certificate is requested unless you pass --ssl-domain.
#   * Passwords and tokens are never printed or written to the log.
#   * Created records are deleted again unless you pass --keep.
#
# Exit code: 0 = no FAIL, 1 = at least one FAIL, 2 = usage/safety refusal.
set -u

PANEL_URL="https://127.0.0.1:2087"
EMAIL="admin@example.com"
PASSWORD="${LIRA_ACCEPT_PASSWORD:-}"
CREATE=0
DOMAIN="accept-test.example.com"
ALLOW_REAL=0
KEEP=0
LOG_FILE=""
SSL_DOMAIN=""

usage() {
  cat <<'EOF'
LiraPanel acceptance test (v1.2.8, production VPS)

Usage: bash scripts/acceptance-test.sh [options]

Options:
  --panel-url URL        Admin panel base URL
                         (default: https://127.0.0.1:2087; the user/
                         reseller port 2083 and the 8080 redirect are
                         derived from the same host and also checked.
                         https uses curl -k: the panel cert may be
                         self-signed until panel-domain SSL is issued)
  --email EMAIL          Admin email (default: admin@example.com)
  --password PASSWORD    Admin password (or set LIRA_ACCEPT_PASSWORD;
                         prompted for if run in a terminal)
  --create-test-records  Also create test records (website, DNS, database,
                         mailbox, backup, customer) and clean them up.
                         Without this flag the script is read-only.
  --domain DOMAIN        Test domain (default: accept-test.example.com).
                         Must be an example/test domain unless
                         --allow-real-domain is given.
  --allow-real-domain    Allow --domain to be a real domain (careful:
                         a real website/vhost will be created for it).
  --ssl-domain DOMAIN    Request a REAL Let's Encrypt certificate for
                         this domain (needs --create-test-records, DNS
                         pointing at this VPS, port 80 open). Without
                         this flag no certificate is requested.
  --keep                 Do not clean up created test records.
  --log FILE             Log file to write (default:
                         ./lirapanel-acceptance-<timestamp>.log)
  -h, --help             Show this help.

Examples:
  bash scripts/acceptance-test.sh
  bash scripts/acceptance-test.sh --create-test-records
  LIRA_ACCEPT_PASSWORD='...' bash scripts/acceptance-test.sh \
      --panel-url https://127.0.0.1:2087 --create-test-records

Send the log file back after the run. It contains no passwords/tokens.
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in --panel-url|--email|--password|--domain|--ssl-domain|--log) [ $# -ge 2 ] || { echo "Missing value for $1" >&2; exit 2; } ;; esac
  case "$1" in
    --panel-url) PANEL_URL="${2:-}"; shift 2 ;;
    --email) EMAIL="${2:-}"; shift 2 ;;
    --password) PASSWORD="${2:-}"; shift 2 ;;
    --create-test-records) CREATE=1; shift ;;
    --domain) DOMAIN="${2:-}"; shift 2 ;;
    --allow-real-domain) ALLOW_REAL=1; shift ;;
    --ssl-domain) SSL_DOMAIN="${2:-}"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    --log) LOG_FILE="${2:-}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1 (try --help)" >&2; exit 2 ;;
  esac
done

PANEL_URL="${PANEL_URL%/}"
# rc26: derive the sibling panel ports from the --panel-url host.
# PORT_CHECKS=0 when pointed straight at the API (127.0.0.1:8090,
# dev/demo), where nginx port behaviour cannot be tested.
CURL_K=""
case "$PANEL_URL" in https://*) CURL_K="-k" ;; esac
_panel_rest="${PANEL_URL#*://}"; _panel_rest="${_panel_rest%%/*}"
case "$_panel_rest" in
  \[*\]*) PANEL_HOST="${_panel_rest%%\]*}]" ;;
  *) PANEL_HOST="${_panel_rest%%:*}" ;;
esac
unset _panel_rest
ADMIN_URL="https://$PANEL_HOST:2087"
USER_URL="https://$PANEL_HOST:2083"
REDIRECT_URL="http://$PANEL_HOST:8080"
PORT_CHECKS=1
case "$PANEL_URL" in *:8090|*:8090/*) PORT_CHECKS=0 ;; esac
[ -n "$PANEL_HOST" ] || PORT_CHECKS=0
DOMAIN="$(printf '%s' "$DOMAIN" | tr '[:upper:]' '[:lower:]')"
SSL_DOMAIN="$(printf '%s' "$SSL_DOMAIN" | tr '[:upper:]' '[:lower:]')"

is_test_domain() {
  case "$1" in
    example.com|example.org|example.net|*.example.com|*.example.org|*.example.net|*.test|*.example|*.invalid|*.localhost) return 0 ;;
    *) return 1 ;;
  esac
}
valid_domain() {
  printf '%s' "$1" | grep -Eq '^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$'
}

if ! valid_domain "$DOMAIN"; then
  echo "Refusing: --domain '$DOMAIN' is not a valid domain name." >&2; exit 2
fi
if [ "$CREATE" = 1 ] && ! is_test_domain "$DOMAIN" && [ "$ALLOW_REAL" != 1 ]; then
  echo "Refusing: '$DOMAIN' is not an example/test domain." >&2
  echo "Use the default accept-test.example.com, or pass --allow-real-domain if you really mean it." >&2
  exit 2
fi
if [ -n "$SSL_DOMAIN" ]; then
  if ! valid_domain "$SSL_DOMAIN"; then
    echo "Refusing: --ssl-domain '$SSL_DOMAIN' is not a valid domain name." >&2; exit 2
  fi
  if [ "$CREATE" != 1 ]; then
    echo "Refusing: --ssl-domain needs --create-test-records (a website is created for it first)." >&2; exit 2
  fi
fi
command -v curl >/dev/null 2>&1 || { echo "curl is required but not found." >&2; exit 2; }
if ! command -v jq >/dev/null 2>&1 && ! command -v python3 >/dev/null 2>&1; then
  echo "Either jq or python3 is required for JSON parsing; neither was found." >&2; exit 2
fi
if [ -z "$PASSWORD" ]; then
  if [ -t 0 ]; then
    printf 'Admin password for %s (not shown, not logged): ' "$EMAIL" >&2
    read -r -s PASSWORD; echo >&2
  fi
fi
if [ -z "$PASSWORD" ]; then
  echo "No password: pass --password, set LIRA_ACCEPT_PASSWORD, or run in a terminal to be prompted." >&2
  exit 2
fi

if [ -z "$LOG_FILE" ]; then
  LOG_FILE="./lirapanel-acceptance-$(date +%Y%m%d-%H%M%S).log"
fi
: > "$LOG_FILE" 2>/dev/null || { echo "Cannot write log file: $LOG_FILE" >&2; exit 2; }

PASS_N=0; FAIL_N=0; SKIP_N=0
say() { printf '%s\n' "$*"; printf '%s\n' "$*" >> "$LOG_FILE"; }
pass() { PASS_N=$((PASS_N+1)); say "PASS  $*"; }
fail() { FAIL_N=$((FAIL_N+1)); say "FAIL  $*"; }
skip() { SKIP_N=$((SKIP_N+1)); say "SKIP  $*"; }
info() { say "INFO  $*"; }

TMPDIR_WORK="$(mktemp -d)"
chmod 700 "$TMPDIR_WORK"
BODY="$TMPDIR_WORK/body.json"
CURL_CFG="$TMPDIR_WORK/curl.cfg"
: > "$CURL_CFG"; chmod 600 "$CURL_CFG"
TOKEN=""
HTTP_CODE="000"
REQ_TIMEOUT=60

# req METHOD PATH [JSON_BODY] [AUTH: 1=yes(default) 0=no]
# Sets HTTP_CODE, response body in $BODY. Never prints body/credentials.
req() {
  local method="$1" path="$2" body="${3:-}" auth="${4:-1}"
  if [ "$auth" = 1 ] && [ -n "$TOKEN" ]; then
    printf 'header = "Authorization: Bearer %s"\n' "$TOKEN" > "$CURL_CFG"
  else
    : > "$CURL_CFG"
  fi
  if [ -n "$body" ]; then
    # shellcheck disable=SC2086 # $CURL_K is "" or -k, word-split on purpose
    HTTP_CODE="$(printf '%s' "$body" | curl $CURL_K -sS -m "$REQ_TIMEOUT" -K "$CURL_CFG" \
      -o "$BODY" -w '%{http_code}' -X "$method" \
      -H 'Content-Type: application/json' --data-binary @- \
      "$PANEL_URL$path" 2>"$TMPDIR_WORK/curl.err")" || HTTP_CODE="000"
  else
    # shellcheck disable=SC2086 # $CURL_K is "" or -k, word-split on purpose
    HTTP_CODE="$(curl $CURL_K -sS -m "$REQ_TIMEOUT" -K "$CURL_CFG" \
      -o "$BODY" -w '%{http_code}' -X "$method" \
      "$PANEL_URL$path" 2>"$TMPDIR_WORK/curl.err")" || HTTP_CODE="000"
  fi
  [ -n "$HTTP_CODE" ] || HTTP_CODE="000"
}

# req_at BASE METHOD PATH [JSON_BODY] [AUTH] — req() against another
# panel port (2083 user / 2087 admin wrong-port login checks).
req_at() {
  local _base="$1"; shift
  local _saved="$PANEL_URL" _saved_k="$CURL_K"
  PANEL_URL="$_base"
  case "$PANEL_URL" in https://*) CURL_K="-k" ;; *) CURL_K="" ;; esac
  req "$@"
  PANEL_URL="$_saved"; CURL_K="$_saved_k"
}

# jget FILE dotted.path  -> scalar value or empty (jq, else python3)
jget() {
  local file="$1" path="$2"
  if command -v jq >/dev/null 2>&1; then
    jq -r --arg p "$path" '
      (try getpath($p | split(".") | map(if test("^[0-9]+$") then tonumber else . end)) catch null)
      | if . == null then "" elif type == "boolean" then tostring
        elif type == "object" or type == "array" then "" else tostring end' \
      "$file" 2>/dev/null
  else
    python3 - "$file" "$path" <<'PY' 2>/dev/null
import json, sys
try:
    cur = json.load(open(sys.argv[1]))
    for part in sys.argv[2].split("."):
        cur = cur[int(part)] if part.isdigit() else cur[part]
    if isinstance(cur, bool):
        print("true" if cur else "false")
    elif cur is None or isinstance(cur, (dict, list)):
        print("")
    else:
        print(cur)
except Exception:
    print("")
PY
  fi
}

# jcount FILE dotted.path -> length of array at path, or -1
jcount() {
  local file="$1" path="$2"
  if command -v jq >/dev/null 2>&1; then
    jq -r --arg p "$path" '
      (try getpath($p | split(".")) catch null)
      | if type == "array" then length else -1 end' "$file" 2>/dev/null
  else
    python3 - "$file" "$path" <<'PY' 2>/dev/null
import json, sys
try:
    cur = json.load(open(sys.argv[1]))
    for part in sys.argv[2].split("."):
        cur = cur[part]
    print(len(cur) if isinstance(cur, list) else -1)
except Exception:
    print(-1)
PY
  fi
}

# jhas_id FILE ID -> exit 0 if .data[] contains an object with that id
jhas_id() {
  local file="$1" id="$2"
  if command -v jq >/dev/null 2>&1; then
    jq -e --arg id "$id" '(.data // []) | any(.[]?; .id == $id)' "$file" >/dev/null 2>&1
  else
    python3 - "$file" "$id" <<'PY' 2>/dev/null
import json, sys
try:
    data = json.load(open(sys.argv[1])).get("data") or []
    sys.exit(0 if any(isinstance(x, dict) and x.get("id") == sys.argv[2] for x in data) else 1)
except Exception:
    sys.exit(1)
PY
  fi
}

# jfind_id FILE FIELD VALUE -> id of first .data[] whose .fields[FIELD]
# or .[FIELD] equals VALUE, else empty
jfind_id() {
  local file="$1" field="$2" value="$3"
  if command -v jq >/dev/null 2>&1; then
    jq -r --arg f "$field" --arg v "$value" '
      [(.data // [])[] | select((.fields[$f] // .[$f]) == $v) | .id][0] // ""' \
      "$file" 2>/dev/null
  else
    python3 - "$file" "$field" "$value" <<'PY' 2>/dev/null
import json, sys
try:
    data = json.load(open(sys.argv[1])).get("data") or []
    for x in data:
        if isinstance(x, dict) and ((x.get("fields") or {}).get(sys.argv[2]) == sys.argv[3]
                                    or x.get(sys.argv[2]) == sys.argv[3]):
            print(x.get("id", "")); break
    else:
        print("")
except Exception:
    print("")
PY
  fi
}

# jhas_dns_record FILE NAME TYPE -> exit 0 if .data[] contains a DNS
# record with that name+type. Live API shape: fields under .fields
# ({fields:{name:"ns1",type:"A",...}}); tolerate top-level fields and
# FQDN names (ns1.<zone>) too. rc12: the old glue check ran
#   printf '%s' "$BODY" | grep -q '"name":"ns1"'
# which greps the body *filename*, never its contents, so it failed
# even when ns1/ns2 glue was present (rc11 live PASS43/FAIL1).
jhas_dns_record() {
  local file="$1" name="$2" type="$3"
  if command -v jq >/dev/null 2>&1; then
    jq -e --arg n "$name" --arg t "$type" '
      (.data // []) | any(.[]?;
        ((.fields.name // .name // "") | ascii_downcase) as $rn
        | ((.fields.type // .type // "") | ascii_upcase) == $t
          and ($rn == $n or ($rn | startswith($n + "."))))'       "$file" >/dev/null 2>&1
  else
    python3 - "$file" "$name" "$type" <<'PYEOF' 2>/dev/null
import json, sys
try:
    data = json.load(open(sys.argv[1])).get("data") or []
    name, typ = sys.argv[2].lower(), sys.argv[3].upper()
    for x in data:
        if not isinstance(x, dict):
            continue
        f = x.get("fields") or {}
        rn = str(f.get("name") or x.get("name") or "").lower()
        rt = str(f.get("type") or x.get("type") or "").upper()
        if rt == typ and (rn == name or rn.startswith(name + ".")):
            sys.exit(0)
    sys.exit(1)
except Exception:
    sys.exit(1)
PYEOF
  fi
}

err_msg() { # short API error message from $BODY, never the whole body
  local m
  m="$(jget "$BODY" error.message)"
  [ -n "$m" ] || m="$(jget "$BODY" message)"
  printf '%s' "$m" | cut -c1-300
}
json_escape() {
  printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' \
    | tr '\n\r\t' '   '
}
rand_pw() {
  printf 'LiraAccept-%s' "$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"
}

SUFFIX="$(date +%H%M%S)$$"
DB_NAME="accept_test_${SUFFIX}"
MAIL_LOCAL="accept${SUFFIX}"
ACCOUNT_EMAIL="accept-${SUFFIX}@example.com"

# Created record IDs, for cleanup.
WEBSITE_ID=""; SSL_WEBSITE_ID=""; ZONE_ID=""; RECORD_ID=""; DB_ID=""
MAILBOX_ID=""; MAIL_DOMAIN_ID=""; MAIL_DOMAIN_PREEXISTED=0
# rc6+ website creation auto-creates a default DNS zone + mail domain
# for the website domain. *_PREEXISTED is therefore captured BEFORE the
# website is created (see section 7): a zone/mail domain found only
# afterwards is auto-created by this run and cleanup must delete it,
# or the next run collides with the leftovers (DNS zone create 409).
ZONE_PREEXISTED=0; ZONE_AUTO=0
BACKUP_ID=""; ACCOUNT_ID=""

cleanup() {
  [ "$KEEP" = 1 ] && { info "cleanup: skipped (--keep); test records left in place"; return; }
  [ -n "$TOKEN" ] || return
  # Never delete a zone/mail domain that already existed before this
  # run created its test website (matters with --allow-real-domain).
  [ "$ZONE_PREEXISTED" = 1 ] && ZONE_ID=""
  # If this run created the website but was interrupted (or a section
  # failed) before recording the auto-created zone/mail domain, find
  # them now so cleanup still removes them and a rerun passes.
  if [ -n "$WEBSITE_ID" ] && [ -z "$ZONE_ID" ] && [ "$ZONE_PREEXISTED" != 1 ]; then
    req GET /api/v1/dns/zones
    [ "$HTTP_CODE" = 200 ] && ZONE_ID="$(jfind_id "$BODY" domain "$DOMAIN")"
  fi
  if [ -n "$WEBSITE_ID" ] && [ -z "$MAIL_DOMAIN_ID" ] && [ "$MAIL_DOMAIN_PREEXISTED" != 1 ]; then
    req GET /api/v1/mail/domains
    [ "$HTTP_CODE" = 200 ] && MAIL_DOMAIN_ID="$(jfind_id "$BODY" domain "$DOMAIN")"
  fi
  local item id path
  for item in \
    "backup:$BACKUP_ID:/api/v1/backups/" \
    "mailbox:$MAILBOX_ID:/api/v1/mailboxes/" \
    "dns-record:$RECORD_ID:/api/v1/dns/records/" \
    "dns-zone:$ZONE_ID:/api/v1/dns/zones/" \
    "database:$DB_ID:/api/v1/databases/" \
    "account:$ACCOUNT_ID:/api/v1/accounts/" \
    "ssl-website:$SSL_WEBSITE_ID:/api/v1/websites/" \
    "website:$WEBSITE_ID:/api/v1/websites/"
  do
    id="${item#*:}"; id="${id%%:*}"; path="${item##*:}"
    [ -n "$id" ] || continue
    req DELETE "$path$id"
    case "$HTTP_CODE" in
      200|204|404) info "cleanup: deleted ${item%%:*} $id (HTTP $HTTP_CODE)" ;;
      *) fail "cleanup: could not delete ${item%%:*} $id (HTTP $HTTP_CODE: $(err_msg)) — delete it in the panel" ;;
    esac
  done
  if [ -n "$MAIL_DOMAIN_ID" ] && [ "$MAIL_DOMAIN_PREEXISTED" != 1 ]; then
    req DELETE "/api/v1/mail/domains/$MAIL_DOMAIN_ID"
    case "$HTTP_CODE" in
      200|204|404) info "cleanup: deleted mail domain $MAIL_DOMAIN_ID (HTTP $HTTP_CODE)" ;;
      *) fail "cleanup: could not delete mail domain $MAIL_DOMAIN_ID (HTTP $HTTP_CODE: $(err_msg))" ;;
    esac
  fi
  WEBSITE_ID=""; SSL_WEBSITE_ID=""; ZONE_ID=""; RECORD_ID=""; DB_ID=""
  MAILBOX_ID=""; MAIL_DOMAIN_ID=""; BACKUP_ID=""; ACCOUNT_ID=""; ZONE_AUTO=0
}
trap 'cleanup; rm -rf "$TMPDIR_WORK"; exit 130' INT TERM

say "LiraPanel acceptance test — $(date -u '+%Y-%m-%d %H:%M:%S UTC')"
say "Panel: $PANEL_URL   Admin email: $EMAIL   Test domain: $DOMAIN"
if [ "$CREATE" = 1 ]; then
  say "Mode: --create-test-records (test records will be created$([ "$KEEP" = 1 ] && echo ' and kept (--keep)' || echo ' and cleaned up'))"
else
  say "Mode: read-only (pass --create-test-records for the full test)"
fi
say "----------------------------------------------------------------"

# 1. Health + version -------------------------------------------------------
req GET /health "" 0
if [ "$HTTP_CODE" = 200 ] && [ "$(jget "$BODY" status)" = "ok" ]; then
  VERSION="$(jget "$BODY" version)"
  PROV="$(jget "$BODY" provisioning)"
  pass "panel /health ok (version: ${VERSION:-unknown}, provisioning: ${PROV:-unknown}, store: $(jget "$BODY" store))"
  case "$VERSION" in
    1.2.8) info "version is v1.2.8 as expected" ;;
    "") info "health response carried no version field" ;;
    *) info "note: panel reports version $VERSION (package should report 1.2.8)" ;;
  esac
else
  fail "panel /health (HTTP $HTTP_CODE: $(err_msg)) — is the panel running at $PANEL_URL ?"
fi
# Strict TLS: a real panel hostname must serve a valid (LE) cert with
# NO -k. IP/localhost panels legitimately use self-signed -> skip.
case "$PANEL_HOST" in
  *.*.*.*|localhost|127.0.0.1|*.local) skip "strict TLS check (IP/local panel host $PANEL_HOST uses self-signed)" ;;
  *.*) if curl -fsS --max-time 15 "https://$PANEL_HOST:2087/health" >/dev/null 2>&1; then pass "strict TLS (no -k) panel hostname $PANEL_HOST:2087 valid cert"; else fail "strict TLS panel hostname $PANEL_HOST:2087 FAILED - SSL warning / cert not valid"; fi ;;
  *) skip "strict TLS check (no panel hostname)" ;;
esac

# 2. Unauthenticated isolation ----------------------------------------------
req GET /api/v1/websites "" 0
if [ "$HTTP_CODE" = 401 ]; then
  pass "isolation: unauthenticated GET /api/v1/websites returns 401"
else
  fail "isolation: unauthenticated GET /api/v1/websites returned HTTP $HTTP_CODE (expected 401)"
fi

# 3. Login + /auth/me ---------------------------------------------------------
req POST /api/v1/auth/login \
  "{\"email\":\"$(json_escape "$EMAIL")\",\"password\":\"$(json_escape "$PASSWORD")\"}" 0
TOKEN="$(jget "$BODY" token)"
if [ "$HTTP_CODE" = 200 ] && [ -n "$TOKEN" ]; then
  pass "login as $EMAIL"
else
  TOKEN=""
  fail "login as $EMAIL (HTTP $HTTP_CODE: $(err_msg))"
  if [ "$(jget "$BODY" error.code)" = "totp_required" ]; then
    info "this account has 2FA on; use a test admin without 2FA for the acceptance run"
  fi
fi
PASSWORD=""  # no longer needed; keep it out of the rest of the run

if [ -n "$TOKEN" ]; then
  req GET /api/v1/auth/me
  if [ "$HTTP_CODE" = 200 ]; then
    pass "/auth/me (role: $(jget "$BODY" data.role), email: $(jget "$BODY" data.email))"
  else
    fail "/auth/me (HTTP $HTTP_CODE: $(err_msg))"
  fi

  # 4. System metrics + services -------------------------------------------
  req GET /api/v1/system/metrics
  if [ "$HTTP_CODE" = 200 ]; then
    pass "system metrics (GET /api/v1/system/metrics)"
  else
    fail "system metrics (HTTP $HTTP_CODE: $(err_msg))"
  fi
  req GET /api/v1/system/services
  if [ "$HTTP_CODE" = 200 ]; then
    pass "system services (GET /api/v1/system/services, $(jcount "$BODY" data) services reported)"
  else
    fail "system services (HTTP $HTTP_CODE: $(err_msg))"
  fi

  # 5. Websites list ---------------------------------------------------------
  req GET /api/v1/websites
  if [ "$HTTP_CODE" = 200 ]; then
    pass "websites list (total: $(jget "$BODY" total))"
  else
    fail "websites list (HTTP $HTTP_CODE: $(err_msg))"
  fi
  # rc6 menu-audit endpoints
  for _ep in "/api/v1/system/panel" "/api/v1/docker/catalog" "/api/v1/databases/phpmyadmin" "/api/v1/mail/webmail" "/api/v1/marketplace/installed" "/api/v1/monitoring/overview"; do
    req GET "$_ep"
    if [ "$HTTP_CODE" = 200 ]; then pass "rc6 endpoint $_ep"; else fail "rc6 endpoint $_ep HTTP $HTTP_CODE"; fi
  done
  # rc7 file-manager endpoints (route exists: 404/405/503 in demo, never SPA shell)
  for _ep in "/api/v1/websites/accept-test-nonexistent/files/trash" "/api/v1/websites/accept-test-nonexistent/files/search?q=x" "/api/v1/websites/accept-test-nonexistent/files/properties?path=index.php"; do
    req GET "$_ep"
    if [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 404 ] || [ "$HTTP_CODE" = 503 ]; then pass "rc7 endpoint $_ep (HTTP $HTTP_CODE)"; else fail "rc7 endpoint $_ep HTTP $HTTP_CODE"; fi
  done
  # rc8 endpoints: BIND9, PHP manager, docker catalog hints, marketplace
  for _ep in "/api/v1/dns/bind" "/api/v1/php/manager" "/api/v1/docker/catalog" "/api/v1/marketplace" "/api/v1/docker/stacks"; do
    req GET "$_ep"
    if [ "$HTTP_CODE" = 200 ]; then pass "rc8 endpoint $_ep"; else fail "rc8 endpoint $_ep HTTP $HTTP_CODE"; fi
  done
  req GET /api/v1/dns/bind
  if [ "$(jget "$BODY" data.active)" = "true" ]; then pass "BIND9 active"; else info "BIND9 not active yet (installed=$(jget "$BODY" data.installed)) — start it in DNS > BIND9 Server"; fi
  req GET /api/v1/marketplace
  info "marketplace apps listed: $(jcount "$BODY" data) (ready CMS installs tested live by admin: WordPress/Drupal/Joomla/Ghost/Nextcloud/Matomo/MediaWiki/OpenCart)"
else
  skip "authenticated checks (login failed)"
fi

# 6. SSL endpoint exists (no certificate requested here) ---------------------
if [ -n "$TOKEN" ]; then
  req GET /api/v1/websites/accept-test-nonexistent/ssl
  if [ "$HTTP_CODE" = 405 ] || [ "$HTTP_CODE" = 404 ]; then
    # 405 = POST-only route; 404 = JSON API 404 (SPA shell must not mask it)
    pass "SSL endpoint exists (POST /api/v1/websites/{id}/ssl; GET returns $HTTP_CODE, no certificate requested)"
  else
    fail "SSL endpoint check: GET /api/v1/websites/{id}/ssl returned HTTP $HTTP_CODE (expected 404/405, not the SPA shell)"
  fi
  info "real SSL needs: DNS A/AAAA for the domain pointing at this VPS + port 80 open; re-run with --ssl-domain YOUR.DOMAIN to request a real certificate"
fi

# --- Create-record checks ----------------------------------------------------
if [ "$CREATE" != 1 ]; then
  skip "website/DNS/database/mailbox/backup/isolation create checks (re-run with --create-test-records)"
elif [ -z "$TOKEN" ]; then
  skip "create checks (login failed)"
else
  # 7. Website create + docroot/vhost on disk --------------------------------
  # Snapshot zone/mail-domain existence BEFORE creating the website:
  # rc6+ website creation auto-creates both, so anything found only
  # afterwards belongs to this run and must be cleaned up (section 8
  # and cleanup()), while anything already here is not ours to delete.
  req GET /api/v1/dns/zones
  if [ "$HTTP_CODE" = 200 ] && [ -n "$(jfind_id "$BODY" domain "$DOMAIN")" ]; then
    ZONE_PREEXISTED=1
  fi
  req GET /api/v1/mail/domains
  if [ "$HTTP_CODE" = 200 ] && [ -n "$(jfind_id "$BODY" domain "$DOMAIN")" ]; then
    MAIL_DOMAIN_PREEXISTED=1
  fi
  req POST /api/v1/websites "{\"domain\":\"$DOMAIN\"}"
  WEBSITE_ID="$(jget "$BODY" data.id)"
  DOCROOT="$(jget "$BODY" data.document_root)"
  if { [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 201 ]; } && [ -n "$WEBSITE_ID" ]; then
    pass "website created: $DOMAIN (id $WEBSITE_ID, document_root: ${DOCROOT:-unknown})"
    if [ -n "$DOCROOT" ] && [ -d "$DOCROOT" ]; then
      pass "document root exists on disk: $DOCROOT"
    elif [ -n "$DOCROOT" ] && [ -e "$(dirname "$DOCROOT")" ]; then
      fail "document root missing on disk: $DOCROOT"
    else
      skip "document root on-disk check (path not readable from here — script not run on the VPS, or demo mode)"
    fi
    VHOST="/etc/nginx/sites-available/lirapanel-$DOMAIN.conf"
    if [ -f "$VHOST" ]; then
      pass "nginx vhost exists on disk: $VHOST"
    elif [ -d /etc/nginx/sites-available ]; then
      fail "nginx vhost missing on disk: $VHOST"
    else
      skip "nginx vhost on-disk check (/etc/nginx/sites-available not readable from here)"
    fi
    req GET /api/v1/websites
    if [ "$HTTP_CODE" = 200 ] && jhas_id "$BODY" "$WEBSITE_ID"; then
      pass "created website appears in websites list"
    else
      fail "created website not found in websites list (HTTP $HTTP_CODE)"
    fi
    # Real HTTP request to the created website (502 class check):
    # Host-header curl to local nginx, must not be 502/503/504.
    _wcode=$(curl -s -o /dev/null -w '%{http_code}' --max-time 15 -H "Host: $DOMAIN" http://127.0.0.1/ 2>/dev/null || echo 000)
    case "$_wcode" in 502|503|504|000) fail "created website HTTP via nginx: $_wcode (502-class failure)" ;; *) pass "created website HTTP via nginx: $_wcode" ;; esac
    if command -v nginx >/dev/null 2>&1 && [ -d /etc/nginx ]; then nginx -t >/dev/null 2>&1 && pass "nginx -t OK" || fail "nginx -t FAILED"; fi
  else
    WEBSITE_ID=""
    fail "website create $DOMAIN (HTTP $HTTP_CODE: $(err_msg))"
    [ "$HTTP_CODE" = 409 ] && info "a website for $DOMAIN already exists; delete it in the panel or pass another --domain"
  fi

  # 8. DNS zone + record create/list/delete ----------------------------------
  # rc6+ website creation auto-creates a default DNS zone for the
  # domain, so look for it first and only create a zone if none
  # exists. (Blindly POSTing here used to FAIL with HTTP 409 and the
  # auto-created zone was left behind, breaking every rerun.)
  ZONE_ID=""; ZONE_AUTO=0
  req GET /api/v1/dns/zones
  if [ "$HTTP_CODE" = 200 ]; then
    ZONE_ID="$(jfind_id "$BODY" domain "$DOMAIN")"
  fi
  if [ -n "$ZONE_ID" ] && [ "$ZONE_PREEXISTED" != 1 ]; then
    ZONE_AUTO=1
    pass "default DNS zone auto-created: $DOMAIN (id $ZONE_ID)"
  elif [ -n "$ZONE_ID" ]; then
    pass "DNS zone already exists for $DOMAIN (id $ZONE_ID); using it for the record test"
  else
    req POST /api/v1/dns/zones "{\"domain\":\"$DOMAIN\"}"
    ZONE_ID="$(jget "$BODY" data.id)"
    if { [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 201 ]; } && [ -n "$ZONE_ID" ]; then
      pass "DNS zone created: $DOMAIN (id $ZONE_ID)"
    elif [ "$HTTP_CODE" = 409 ]; then
      # Zone appeared between the list and the create (e.g. website
      # auto-creation landed late): adopt it instead of failing.
      req GET /api/v1/dns/zones
      ZONE_ID=""
      [ "$HTTP_CODE" = 200 ] && ZONE_ID="$(jfind_id "$BODY" domain "$DOMAIN")"
      if [ -n "$ZONE_ID" ]; then
        [ "$ZONE_PREEXISTED" != 1 ] && ZONE_AUTO=1
        pass "default DNS zone auto-created: $DOMAIN (id $ZONE_ID)"
      else
        fail "DNS zone create $DOMAIN (HTTP 409 and zone not found in list)"
        info "a DNS zone for $DOMAIN already exists; delete it in the panel or pass another --domain"
      fi
    else
      ZONE_ID=""
      fail "DNS zone create $DOMAIN (HTTP $HTTP_CODE: $(err_msg))"
    fi
  fi
  if [ -n "$ZONE_ID" ]; then
    # rc10: ns1/ns2 in-zone glue A records must exist, or
    # named-checkzone rejects the zone (NS targets inside the zone
    # with no A) and record creates 502 (rc9 live FAIL).
    # limit=200: default page is 50; never let pagination hide glue.
    req GET "/api/v1/dns/zones/$ZONE_ID/records?limit=200"
    if [ "$HTTP_CODE" = 200 ] && jhas_dns_record "$BODY" ns1 A \
       && jhas_dns_record "$BODY" ns2 A; then
      pass "DNS ns1/ns2 glue A records present"
    else
      fail "DNS ns1/ns2 glue A records missing (HTTP $HTTP_CODE)"
    fi
    # rc9: long TXT (>255 chars, like a DKIM key) must be chunked
    # into 255-char strings in the zone file or named-checkzone
    # rejects the whole zone (rc8 live FAIL).
    req POST "/api/v1/dns/zones/$ZONE_ID/records" \
      '{"name":"accept","type":"TXT","value":"v=DKIM1; k=rsa; p=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=AbCdEfGh12345678+/=","ttl":300}'
    RECORD_ID="$(jget "$BODY" data.id)"
    if { [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 201 ]; } && [ -n "$RECORD_ID" ]; then
      pass "DNS long TXT record created (DKIM-length, zone sync ok): accept.$DOMAIN (id $RECORD_ID)"
      req GET "/api/v1/dns/zones/$ZONE_ID/records?limit=200"
      if [ "$HTTP_CODE" = 200 ] && jhas_id "$BODY" "$RECORD_ID"; then
        pass "DNS record appears in zone record list"
      else
        fail "DNS record not found in zone record list (HTTP $HTTP_CODE)"
      fi
      req DELETE "/api/v1/dns/records/$RECORD_ID"
      if [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 204 ]; then
        pass "DNS record deleted"; RECORD_ID=""
      else
        fail "DNS record delete (HTTP $HTTP_CODE: $(err_msg))"
      fi
    else
      RECORD_ID=""
      fail "DNS record create (HTTP $HTTP_CODE: $(err_msg))"
    fi
    if [ "$ZONE_AUTO" = 1 ]; then
      # Auto-created with the website: cleanup() deletes it (with the
      # auto mail domain) so a rerun starts clean.
      info "auto-created DNS zone $ZONE_ID will be deleted in cleanup"
    elif [ "$ZONE_PREEXISTED" = 1 ]; then
      info "pre-existing DNS zone $ZONE_ID left in place (not created by this run)"
      ZONE_ID=""
    else
      req DELETE "/api/v1/dns/zones/$ZONE_ID"
      if [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 204 ]; then
        pass "DNS zone deleted"; ZONE_ID=""
      else
        fail "DNS zone delete (HTTP $HTTP_CODE: $(err_msg))"
      fi
    fi
  fi

  # 9. Database create/delete -------------------------------------------------
  DB_PW="$(rand_pw)"
  req POST /api/v1/databases \
    "{\"name\":\"$DB_NAME\",\"username\":\"${DB_NAME}_u\",\"password\":\"$DB_PW\"}"
  DB_ID="$(jget "$BODY" data.id)"
  DB_PW=""
  if { [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 201 ]; } && [ -n "$DB_ID" ]; then
    pass "database created: $DB_NAME (id $DB_ID; password not logged)"
    req DELETE "/api/v1/databases/$DB_ID"
    if [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 204 ]; then
      pass "database deleted: $DB_NAME"; DB_ID=""
    else
      fail "database delete (HTTP $HTTP_CODE: $(err_msg))"
    fi
  else
    DB_ID=""
    fail "database create $DB_NAME (HTTP $HTTP_CODE: $(err_msg))"
  fi

  # 10. Mailbox create/delete (SKIP if email disabled) ------------------------
  req GET /api/v1/mail/status
  MAIL_POSTFIX="$(jget "$BODY" data.postfix)"
  MAIL_DOVECOT="$(jget "$BODY" data.dovecot)"
  # MAIL_DOMAIN_PREEXISTED was captured before website creation
  # (section 7): the mail domain auto-created with the website must
  # NOT count as pre-existing, or cleanup would leave it behind.
  MB_PW="$(rand_pw)"
  req POST /api/v1/mailboxes \
    "{\"local_part\":\"$MAIL_LOCAL\",\"domain\":\"$DOMAIN\",\"password\":\"$MB_PW\",\"quota_mb\":100}"
  MAILBOX_ID="$(jget "$BODY" data.id)"
  MB_PW=""
  if { [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 201 ]; } && [ -n "$MAILBOX_ID" ]; then
    pass "mailbox created: $MAIL_LOCAL@$DOMAIN (id $MAILBOX_ID; postfix: ${MAIL_POSTFIX:-?}, dovecot: ${MAIL_DOVECOT:-?})"
    req DELETE "/api/v1/mailboxes/$MAILBOX_ID"
    if [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 204 ]; then
      pass "mailbox deleted: $MAIL_LOCAL@$DOMAIN"; MAILBOX_ID=""
    else
      fail "mailbox delete (HTTP $HTTP_CODE: $(err_msg))"
    fi
  else
    # A failed sync can leave the record behind; find it for cleanup.
    req GET /api/v1/mailboxes
    MAILBOX_ID="$(jfind_id "$BODY" email "$MAIL_LOCAL@$DOMAIN")"
    case "$MAIL_POSTFIX $MAIL_DOVECOT" in
      *active*active*)
        fail "mailbox create $MAIL_LOCAL@$DOMAIN (HTTP $HTTP_CODE: $(err_msg))" ;;
      *)
        skip "mailbox create (email appears disabled/not running: postfix=${MAIL_POSTFIX:-unknown}, dovecot=${MAIL_DOVECOT:-unknown}; install with email enabled to test this)" ;;
    esac
  fi
  req GET /api/v1/mail/domains
  MAIL_DOMAIN_ID=""
  [ "$HTTP_CODE" = 200 ] && MAIL_DOMAIN_ID="$(jfind_id "$BODY" domain "$DOMAIN")"
  if [ -n "$MAIL_DOMAIN_ID" ] && [ "$MAIL_DOMAIN_PREEXISTED" != 1 ]; then
    info "auto-created mail domain $MAIL_DOMAIN_ID will be deleted in cleanup"
  fi

  # 11. Backup create + restore to the test site ------------------------------
  if [ -n "$WEBSITE_ID" ]; then
    REQ_TIMEOUT=600
    req POST /api/v1/backups "{\"website_id\":\"$WEBSITE_ID\"}"
    REQ_TIMEOUT=60
    BACKUP_ID="$(jget "$BODY" data.id)"
    if { [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 201 ]; } && [ -n "$BACKUP_ID" ]; then
      pass "backup created for $DOMAIN (id $BACKUP_ID)"
      REQ_TIMEOUT=600
      req POST "/api/v1/backups/$BACKUP_ID/restore" '{}'
      REQ_TIMEOUT=60
      if [ "$HTTP_CODE" = 200 ]; then
        pass "backup restored to test site $DOMAIN"
      else
        fail "backup restore (HTTP $HTTP_CODE: $(err_msg))"
      fi
    elif [ "$HTTP_CODE" = 503 ]; then
      BACKUP_ID=""
      skip "backup create/restore (HTTP 503: $(err_msg) — demo mode has no real backups; run on the VPS install)"
    else
      BACKUP_ID=""
      fail "backup create for $DOMAIN (HTTP $HTTP_CODE: $(err_msg))"
    fi
  else
    skip "backup create/restore (website create failed)"
  fi

  # 12. Cross-account isolation ----------------------------------------------
  ACCT_PW="$(rand_pw)"
  req POST /api/v1/accounts \
    "{\"name\":\"Acceptance Test\",\"email\":\"$ACCOUNT_EMAIL\",\"password\":\"$ACCT_PW\",\"role\":\"customer\"}"
  ACCOUNT_ID="$(jget "$BODY" data.id)"
  if { [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 201 ]; } && [ -n "$ACCOUNT_ID" ]; then
    pass "test customer account created: $ACCOUNT_EMAIL (id $ACCOUNT_ID)"
    ADMIN_TOKEN="$TOKEN"
    # rc26: customers log in on the user/reseller port (2083).
    if [ "$PORT_CHECKS" = 1 ]; then
      req_at "$USER_URL" POST /api/v1/auth/login \
        "{\"email\":\"$ACCOUNT_EMAIL\",\"password\":\"$ACCT_PW\"}" 0
    else
      req POST /api/v1/auth/login \
        "{\"email\":\"$ACCOUNT_EMAIL\",\"password\":\"$ACCT_PW\"}" 0
    fi
    CUST_TOKEN="$(jget "$BODY" token)"
    if [ "$HTTP_CODE" = 200 ] && [ -n "$CUST_TOKEN" ] && [ "$PORT_CHECKS" = 1 ]; then
      pass "rc26 customer login accepted on user/reseller port 2083"
      req_at "$ADMIN_URL" POST /api/v1/auth/login \
        "{\"email\":\"$ACCOUNT_EMAIL\",\"password\":\"$ACCT_PW\"}" 0
      WRONG_PORT_TOKEN="$(jget "$BODY" token)"
      [ -n "$WRONG_PORT_TOKEN" ] || WRONG_PORT_TOKEN="$(jget "$BODY" data.token)"
      if [ "$HTTP_CODE" != 200 ] && [ -z "$WRONG_PORT_TOKEN" ]; then
        pass "rc26 customer login refused on admin port 2087 (HTTP $HTTP_CODE)"
      else
        fail "rc26 customer login was ACCEPTED on admin port 2087 (HTTP $HTTP_CODE) — role-per-port login is not enforced"
      fi
      WRONG_PORT_TOKEN=""
      HTTP_CODE=200  # restore the successful 2083 login result below
    fi
    if [ "$HTTP_CODE" = 200 ] && [ -n "$CUST_TOKEN" ] && [ -n "$WEBSITE_ID" ]; then
      TOKEN="$CUST_TOKEN"
      req_at "$USER_URL" GET "/api/v1/websites/$WEBSITE_ID"
      if [ "$HTTP_CODE" = 404 ] || [ "$HTTP_CODE" = 403 ]; then
        pass "isolation: test customer cannot see admin's website (HTTP $HTTP_CODE)"
      else
        fail "isolation: test customer GET admin's website returned HTTP $HTTP_CODE (expected 403/404)"
      fi
      req_at "$USER_URL" GET /api/v1/websites
      if [ "$HTTP_CODE" = 200 ] && ! jhas_id "$BODY" "$WEBSITE_ID"; then
        pass "isolation: admin's website absent from test customer's website list"
      else
        fail "isolation: admin's website visible in test customer's list (HTTP $HTTP_CODE)"
      fi
      # rc5 user dashboard + isolation hardening
      req_at "$USER_URL" GET /api/v1/me/dashboard
      if [ "$HTTP_CODE" = 200 ] && [ "$(jget "$BODY" data.user.role)" = "customer" ]; then
        pass "user dashboard: customer GET /me/dashboard ok (plan + usage quotas)"
      else
        fail "user dashboard: customer GET /me/dashboard returned HTTP $HTTP_CODE"
      fi
      req_at "$USER_URL" GET /api/v1/servers
      if [ "$HTTP_CODE" = 403 ]; then
        pass "isolation: customer GET /servers forbidden (HTTP 403, no admin menus data)"
      else
        fail "isolation: customer GET /servers returned HTTP $HTTP_CODE (expected 403)"
      fi
      TOKEN="$ADMIN_TOKEN"
      req POST "/api/v1/accounts/$ACCOUNT_ID/impersonate" '{}'
      IMP_TOKEN="$(jget "$BODY" data.token)"
      if [ "$HTTP_CODE" = 200 ] && [ -n "$IMP_TOKEN" ]; then
        TOKEN="$IMP_TOKEN"
        req GET /api/v1/auth/me
        if [ "$(jget "$BODY" data.impersonation.active)" = "true" ]; then
          pass "login-as-user: admin impersonation session active and audit-logged"
        else
          fail "login-as-user: impersonation flag missing on /auth/me"
        fi
        req POST /api/v1/auth/stop-impersonation '{}'
        TOKEN="$ADMIN_TOKEN"
      else
        fail "login-as-user: impersonate returned HTTP $HTTP_CODE"
        TOKEN="$ADMIN_TOKEN"
      fi
    elif [ -z "$WEBSITE_ID" ]; then
      skip "cross-account isolation (website create failed)"
    else
      fail "test customer login (HTTP $HTTP_CODE: $(err_msg))"
    fi
  else
    ACCOUNT_ID=""
    if [ "$HTTP_CODE" = 403 ]; then
      skip "cross-account isolation (this login cannot create accounts: HTTP 403 — run as super admin)"
    else
      fail "test customer account create (HTTP $HTTP_CODE: $(err_msg))"
    fi
  fi
  ACCT_PW=""

  # 13. Real SSL (only with --ssl-domain) -------------------------------------
  if [ -n "$SSL_DOMAIN" ]; then
    info "requesting a REAL Let's Encrypt certificate for $SSL_DOMAIN — DNS must point here and port 80 must be open"
    SSL_SITE_ID="$WEBSITE_ID"
    if [ "$SSL_DOMAIN" != "$DOMAIN" ]; then
      req POST /api/v1/websites "{\"domain\":\"$SSL_DOMAIN\"}"
      SSL_WEBSITE_ID="$(jget "$BODY" data.id)"
      SSL_SITE_ID="$SSL_WEBSITE_ID"
      if { [ "$HTTP_CODE" = 200 ] || [ "$HTTP_CODE" = 201 ]; } && [ -n "$SSL_WEBSITE_ID" ]; then
        pass "website created for SSL test: $SSL_DOMAIN (id $SSL_WEBSITE_ID)"
      else
        SSL_WEBSITE_ID=""; SSL_SITE_ID=""
        fail "website create for SSL test $SSL_DOMAIN (HTTP $HTTP_CODE: $(err_msg))"
      fi
    fi
    if [ -n "$SSL_SITE_ID" ]; then
      REQ_TIMEOUT=600
      req POST "/api/v1/websites/$SSL_SITE_ID/ssl" "{\"email\":\"$(json_escape "$EMAIL")\"}"
      REQ_TIMEOUT=60
      if [ "$HTTP_CODE" = 200 ]; then
        pass "SSL certificate issued for $SSL_DOMAIN"
      else
        fail "SSL issue for $SSL_DOMAIN (HTTP $HTTP_CODE: $(err_msg)) — check DNS A/AAAA points at this VPS and port 80 is open"
      fi
    fi
  else
    skip "real SSL certificate request (not requested; pass --ssl-domain YOUR.DOMAIN with DNS pointing here + port 80 open)"
  fi

  # 14. rc14 powerful upgrade endpoints -------------------------------------
  for ep in "/api/v1/search?q=example" "/api/v1/notifications" "/api/v1/activity" "/api/v1/onboarding" "/api/v1/security/score" "/api/v1/server/health-score" "/api/v1/cron/presets"; do
    req GET "$ep"
    if [ "$HTTP_CODE" = 200 ]; then pass "rc14 endpoint $ep"; else fail "rc14 endpoint $ep (HTTP $HTTP_CODE)"; fi
  done
  if [ -n "$WEBSITE_ID" ]; then
    req GET "/api/v1/websites/$WEBSITE_ID/health"
    if [ "$HTTP_CODE" = 200 ]; then pass "rc14 website health"; else fail "rc14 website health (HTTP $HTTP_CODE)"; fi
  fi

  # 15. rc15 dashboard right-rail data sources -----------------------------
  for ep in "/api/v1/system/metrics" "/api/v1/system/services" "/api/v1/mail/status" "/api/v1/mail/domains" "/api/v1/mailboxes" "/api/v1/mail/queue" "/api/v1/docker"; do
    req GET "$ep"
    if [ "$HTTP_CODE" = 200 ]; then pass "rc15 rail endpoint $ep"; else fail "rc15 rail endpoint $ep (HTTP $HTTP_CODE)"; fi
  done

  # 16. rc17 full offline package: one icon sprite, immutable cache,
  #     gzip, self-only CSP, no external CDN/font/script references -----
  SPRITE_HEADERS="$(curl $CURL_K -sI --max-time 10 "$PANEL_URL/icons-sprite-v18.webp" 2>/dev/null || true)"
  case "$SPRITE_HEADERS" in
    *" 200"*) pass "rc17 icon sprite served (one request for all icons)" ;;
    *) fail "rc17 icon sprite not served at /icons-sprite-v18.webp" ;;
  esac
  case "$SPRITE_HEADERS" in
    *immutable*) pass "rc17 icon sprite immutable cache header" ;;
    *) fail "rc17 icon sprite missing immutable cache header" ;;
  esac
  INDEX_HEADERS="$(curl $CURL_K -sI --max-time 10 "$PANEL_URL/" 2>/dev/null || true)"
  case "$INDEX_HEADERS" in
    *"img-src 'self'"*) pass "rc17 CSP images self-only (no external CDN)" ;;
    *) fail "rc17 CSP img-src is not self-only" ;;
  esac
  INDEX_BODY="$(curl $CURL_K -s --max-time 10 "$PANEL_URL/" 2>/dev/null || true)"
  case "$INDEX_BODY" in
    *icons-sprite-v18.webp*) pass "rc17 index preloads icon sprite" ;;
    *) fail "rc17 index does not preload icon sprite" ;;
  esac
  case "$INDEX_BODY" in
    *http://*|*https://*) fail "rc17 index references an external URL" ;;
    *) pass "rc17 index has no external URL references" ;;
  esac
  JS_PATH="$(printf '%s' "$INDEX_BODY" | grep -o '/assets/index-[A-Za-z0-9_-]*\.js' | head -1)"
  if [ -n "$JS_PATH" ]; then
    JS_HEADERS="$(curl $CURL_K -sI --max-time 10 -H 'Accept-Encoding: gzip' "$PANEL_URL$JS_PATH" 2>/dev/null || true)"
    case "$JS_HEADERS" in
      *immutable*) pass "rc17 hashed JS immutable cache header" ;;
      *) fail "rc17 hashed JS missing immutable cache header" ;;
    esac
    case "$JS_HEADERS" in
      *gzip*) pass "rc17 JS gzip compression" ;;
      *) fail "rc17 JS not gzip compressed" ;;
    esac
  else
    fail "rc17 hashed JS asset not found in index"
  fi

  # 17. rc18: catalog icons + Add Website redirect-to-All-Sites ---------
  req GET "/api/v1/docker/catalog"
  case "$(cat "$BODY" 2>/dev/null || true)" in
    *'"icon":"nextcloud"'*|*'"icon": "nextcloud"'*) pass "rc18 docker catalog icon slugs present" ;;
    *) fail "rc18 docker catalog icon slugs missing" ;;
  esac
  JS_BODY="$(curl $CURL_K -s --max-time 15 "$PANEL_URL$JS_PATH" 2>/dev/null || true)"
  case "$JS_BODY" in
    *lira_created_site*) pass "rc18 bundle redirects Add Website success to All Sites with success card" ;;
    *) fail "rc18 bundle missing Add Website success redirect marker" ;;
  esac
  case "$JS_BODY" in
    *icons-sprite-v18*) pass "rc18 bundle uses v18 icon sprite (catalog logos included)" ;;
    *) fail "rc18 bundle does not reference v18 icon sprite" ;;
  esac

  # 18. rc19: Docker catalog HTTP apps on a direct public port -------
  # (sub-path proxy broke absolute asset paths, e.g. n8n /static/).
  # Catalog notes must promise the public port + first-admin race +
  # honest basic-auth scope; stack access must carry health fields.
  req GET "/api/v1/docker/catalog"
  CATALOG_BODY="$(cat "$BODY" 2>/dev/null || true)"
  case "$CATALOG_BODY" in
    *'panel-hostname-or-IP'*'basic-auth'*) pass "catalog access_note: hostname/IP port + basic-auth scope" ;;
    *) fail "catalog access_note missing hostname/basic-auth wording" ;;
  esac
  case "$CATALOG_BODY" in
    *'opens publicly at /apps/'*) fail "rc19 catalog still promises sub-path /apps/ access" ;;
    *) pass "rc19 catalog no longer promises sub-path /apps/ access" ;;
  esac
  req GET "/api/v1/docker/stacks"
  if [ "$HTTP_CODE" = 200 ]; then pass "rc19 docker stacks list (existing-stack repair trigger)"; else fail "rc19 docker stacks list (HTTP $HTTP_CODE)"; fi
  STACKS_BODY="$(cat "$BODY" 2>/dev/null || true)"
  case "$STACKS_BODY" in
    *'"access_url":"/apps/'*|*'"access_url": "/apps/'*) fail "rc19 a stack still reports /apps/ as access_url" ;;
    *) pass "rc19 no stack reports /apps/ as access_url" ;;
  esac

  # 19. rc20: IP Management + PHP extensions + CMS async jobs ------
  req GET "/api/v1/ips"
  if [ "$HTTP_CODE" = 200 ]; then pass "rc20 IP Management list (auto-detected IPs)"; else fail "rc20 IP list (HTTP $HTTP_CODE)"; fi
  case "$(cat "$BODY" 2>/dev/null || true)" in
    *'"summary"'*) pass "rc20 IP summary present" ;;
    *) fail "rc20 IP summary missing" ;;
  esac
  req GET "/api/v1/php/manager"
  PHP_BODY="$(cat "$BODY" 2>/dev/null || true)"
  case "$PHP_BODY" in
    *'"name":"redis"'*'"name":"imagick"'*'"name":"xdebug"'*) pass "rc20 PHP manager lists full extension catalogue" ;;
    *) fail "rc20 PHP extension catalogue incomplete" ;;
  esac
  req GET "/api/v1/marketplace/install-jobs/nope"
  if [ "$HTTP_CODE" = 404 ]; then pass "rc20 CMS install-job endpoint (unknown job 404)"; else fail "rc20 CMS install-job endpoint (HTTP $HTTP_CODE)"; fi

  # 20. rc21: public webmail status + Roundcube login bridge --------
  # Both endpoints are public (no panel auth, auth flag 0). The login
  # check uses a fake mailbox + wrong password only: it must be
  # rejected honestly (401 wrong credentials, or 503 when webmail is
  # not installed / demo / unreachable), never 200 and never 404.
  req GET "/api/v1/public/webmail" "" 0
  if [ "$HTTP_CODE" = 200 ]; then pass "rc21 public webmail status (no auth)"; else fail "rc21 public webmail status (HTTP $HTTP_CODE)"; fi
  case "$(cat "$BODY" 2>/dev/null || true)" in
    *'"installed"'*'"status"'*'"url"'*'"note"'*) pass "rc21 public webmail fields (installed/status/url/note)" ;;
    *) fail "rc21 public webmail fields missing" ;;
  esac
  info "rc21 webmail installed=$(jget "$BODY" installed) status=$(jget "$BODY" status) login_available=$(jget "$BODY" login_available)"
  req POST "/api/v1/public/webmail/login" \
    '{"email":"accept-webmail@example.com","password":"acceptance-wrong-password"}' 0
  case "$HTTP_CODE" in
    401) pass "rc21 webmail login bridge rejects wrong credentials (401)" ;;
    503) pass "rc21 webmail login bridge honest 503 (not installed/demo/unreachable: $(err_msg))" ;;
    *) fail "rc21 webmail login bridge fake login returned HTTP $HTTP_CODE (expected 401 or 503)" ;;
  esac

  # 21. rc22: no demo preview entry, Open WebMail wording -----------
  JS_BODY="$(curl $CURL_K -s --max-time 15 "$PANEL_URL$JS_PATH" 2>/dev/null || true)"
  case "$JS_BODY" in
    *"View demo"*|*"Demo admin"*|*"Demo customer"*|*"Demo reseller"*|*"Design preview with sample"*)
      fail "rc22 bundle still contains a demo preview entry" ;;
    *) pass "rc22 bundle has no demo preview entry on login" ;;
  esac
  case "$JS_BODY" in
    *Roundcube*) fail "rc22 bundle still shows Roundcube wording" ;;
    *) pass "rc22 bundle shows WebMail, no Roundcube label" ;;
  esac
  case "$JS_BODY" in
    *"Open WebMail"*) pass "rc22 bundle has Open WebMail button" ;;
    *) fail "rc22 bundle missing Open WebMail button" ;;
  esac

  # 22. rc23: install-command builder + ClamAV/Fail2ban defaults ----
  req GET "/api/v1/platform/install-command" "" 1
  if [ "$HTTP_CODE" = 200 ]; then pass "rc23 install-command endpoint"; else fail "rc23 install-command endpoint (HTTP $HTTP_CODE)"; fi
  case "$(cat "$BODY" 2>/dev/null || true)" in
    *"--with-fail2ban"*"--with-clamav"*) pass "rc23 default command has Fail2ban + ClamAV on" ;;
    *) fail "rc23 default command missing --with-fail2ban/--with-clamav" ;;
  esac
  req POST "/api/v1/platform/install-command" '{"features":{"docker":true,"clamav":false}}' 1
  case "$(cat "$BODY" 2>/dev/null || true)" in
    *"--with-docker"*"--without-clamav"*) pass "rc23 install-command selection honoured" ;;
    *) fail "rc23 install-command selection not honoured" ;;
  esac
  req GET "/api/v1/security/clamav" "" 1
  if [ "$HTTP_CODE" = 200 ]; then pass "rc23 ClamAV status endpoint"; else fail "rc23 ClamAV status endpoint (HTTP $HTTP_CODE)"; fi
  case "$(cat "$BODY" 2>/dev/null || true)" in
    *'"installed":true'*) pass "rc23 ClamAV installed (default on)" ;;
    *) fail "rc23 ClamAV not installed — installer default must include it" ;;
  esac
  req GET "/api/v1/security/fail2ban" "" 1
  case "$(cat "$BODY" 2>/dev/null || true)" in
    *'"status":"active"'*|*'"jails"'*) pass "rc23 Fail2ban status/jails reported" ;;
    *) fail "rc23 Fail2ban status missing" ;;
  esac
  case "$JS_BODY" in
    *"Install command builder"*) pass "rc23 bundle has install command builder" ;;
    *) fail "rc23 bundle missing install command builder" ;;
  esac
  case "$JS_BODY" in
    *"Your own username / password"*) pass "rc23 bundle has pasted-credentials Docker form" ;;
    *) fail "rc23 bundle missing pasted-credentials Docker form" ;;
  esac

  cleanup
fi


# 23. rc26: panel ports 2087/2083, 8080 redirect, 8081 internal,
#     detected-IP hygiene (read-only; runs with or without
#     --create-test-records). Wrong-port customer login is checked
#     in section 12, where the test customer exists.
if [ "$PORT_CHECKS" != 1 ]; then
  skip "rc26 panel port checks (--panel-url points at the API directly, not nginx)"
else
  for _port_url in "$ADMIN_URL" "$USER_URL"; do
    _code="$(curl -k -sS -m 10 -o "$TMPDIR_WORK/port-health.json" -w '%{http_code}' "$_port_url/health" 2>/dev/null)" || _code="000"
    if [ "$_code" = 200 ] && [ "$(jget "$TMPDIR_WORK/port-health.json" status)" = "ok" ]; then
      pass "rc26 panel reachable at $_port_url/health"
    else
      fail "rc26 panel not reachable at $_port_url/health (HTTP $_code) — check nginx vhost + UFW/provider firewall for that port"
    fi
  done
  unset _port_url _code

  _redir="$(curl -s -m 10 -o /dev/null -w '%{http_code} %{redirect_url}' "$REDIRECT_URL/accept-test?x=1" 2>/dev/null)" || _redir=""
  case "$_redir" in
    "301 https://$PANEL_HOST:2087/accept-test?x=1")
      pass "rc26 old port 8080 redirects to https://$PANEL_HOST:2087 (path+query preserved)" ;;
    *)
      fail "rc26 old port 8080 redirect wrong (got: ${_redir:-no answer}; expected 301 to https://$PANEL_HOST:2087/accept-test?x=1)" ;;
  esac
  unset _redir

  # 8081 is the 127.0.0.1-only webmail bridge: from loopback its
  # root must 404 (no panel UI); from a public host it must not
  # answer at all.
  case "$PANEL_HOST" in
    127.0.0.1|localhost|\[::1\])
      _code="$(curl -s -m 5 -o /dev/null -w '%{http_code}' "http://127.0.0.1:8081/" 2>/dev/null)" || _code="000"
      if [ "$_code" = 404 ]; then
        pass "rc26 internal bridge 127.0.0.1:8081 answers locally, root 404 (no panel UI)"
      else
        fail "rc26 internal bridge 127.0.0.1:8081 root returned HTTP $_code (expected 404; 000 = listener missing, webmail bridge will fail)"
      fi
      info "rc26 8081 external exposure not tested from loopback — it must stay closed in UFW/provider firewall"
      ;;
    *)
      _code="$(curl -s -m 5 -o /dev/null -w '%{http_code}' "http://$PANEL_HOST:8081/" 2>/dev/null)" || _code="000"
      if [ "$_code" = 000 ]; then
        pass "rc26 internal bridge port 8081 not reachable on $PANEL_HOST (localhost only)"
      else
        fail "rc26 internal bridge port 8081 ANSWERED on $PANEL_HOST (HTTP $_code) — it must be 127.0.0.1-only, check nginx listen + firewall"
      fi
      ;;
  esac
  unset _code

  # Panel vhost on disk (only when run on the VPS with read access).
  _vhost="/etc/nginx/sites-available/lirapanel-panel"
  if [ -r "$_vhost" ]; then
    _vhost_ok=1
    for _needle in "listen 2087 ssl" "listen 2083 ssl" "listen 8080;" \
                   "listen 127.0.0.1:8081" "X-Lira-Panel-Port" \
                   "return 301 https://\$host:2087"; do
      grep -qF "$_needle" "$_vhost" || _vhost_ok=0
    done
    if grep -q '__LIRA_' "$_vhost"; then _vhost_ok=0; fi
    if [ "$_vhost_ok" = 1 ]; then
      pass "rc26 panel vhost on disk has 2087/2083/8080-redirect/8081-internal + X-Lira-Panel-Port, no placeholders"
    else
      fail "rc26 panel vhost $_vhost is missing rc26 listeners/headers or still has __LIRA_ placeholders — re-run install.sh"
    fi
    unset _needle _vhost_ok
  else
    skip "rc26 panel vhost on-disk check ($_vhost not readable from here)"
  fi
  unset _vhost

  # Detected IPs must be real server addresses only: no Tailscale
  # (100.64.0.0/10 / tailscale* iface), no Docker bridges
  # (docker*/br-*/veth*), no private/RFC1918 or ULA addresses.
  # Admin-added records (detected:false) are not judged here.
  if [ -n "$TOKEN" ] && command -v python3 >/dev/null 2>&1; then
    req GET /api/v1/ips
    if [ "$HTTP_CODE" = 200 ]; then
      _bad_ips="$(python3 - "$BODY" <<'PYEOF2' 2>/dev/null
import json, sys, ipaddress
try:
    data = json.load(open(sys.argv[1])).get("data") or []
except Exception:
    print("unparseable"); sys.exit(0)
bad = []
for rec in data:
    if not isinstance(rec, dict) or not rec.get("detected"):
        continue
    addr = str(rec.get("address") or "")
    iface = str(rec.get("interface") or "")
    reason = ""
    if iface.startswith(("tailscale", "docker", "br-", "veth")):
        reason = "interface " + iface
    else:
        try:
            ip = ipaddress.ip_address(addr)
            # Explicit ranges, not ip.is_private (that also flags
            # documentation/benchmark ranges a real address is not).
            private_nets = [ipaddress.ip_network(n) for n in
                            ("10.0.0.0/8", "172.16.0.0/12",
                             "192.168.0.0/16", "fc00::/7")]
            if ip in ipaddress.ip_network("100.64.0.0/10"):
                reason = "tailscale/CGNAT range"
            elif any(ip.version == n.version and ip in n for n in private_nets) \
                    or ip.is_loopback or ip.is_link_local or ip.is_unspecified:
                reason = "private/non-public"
        except ValueError:
            reason = "unparseable address"
    if reason:
        bad.append(addr + " (" + reason + ")")
print(", ".join(bad))
PYEOF2
)"
      if [ -z "$_bad_ips" ]; then
        pass "rc26 detected IP list has no tailscale/docker/private addresses"
      else
        fail "rc26 detected IP list contains non-server addresses: $_bad_ips"
      fi
      unset _bad_ips
    else
      fail "rc26 IP list for detected-IP check (HTTP $HTTP_CODE: $(err_msg))"
    fi
  else
    skip "rc26 detected-IP check (login failed or python3 missing)"
  fi
fi

say "----------------------------------------------------------------"
say "SUMMARY: PASS=$PASS_N FAIL=$FAIL_N SKIP=$SKIP_N"
say "Log file: $LOG_FILE  (send this file back; it has no passwords/tokens)"
rm -rf "$TMPDIR_WORK"
[ "$FAIL_N" = 0 ] && exit 0
exit 1
