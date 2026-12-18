#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# LiraPanel v1.2.8 core installer-flag test (dry-run only, mocked OS).
#
# Verifies the default-ON core flags: nginx (required — refused when
# off), mariadb (alias mysql), php, ssl (Certbot), phpmyadmin,
# filemanager, backups, plus the --without-bind9 alias for dns.
# Each --without-* must really drop its packages/services from the
# dry-run plan (or record LIRA_FEATURE_*=0 for the built-in panel
# features), and the all-defaults Ubuntu 24.04 package string must
# stay identical to v1.1.0. Nothing is installed.
#
# Usage: bash scripts/installer-flags-test.sh [path-to-install.sh]
set -u
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INSTALL_SH="${1:-$HERE/../apps/installer/install.sh}"
[ -f "$INSTALL_SH" ] || INSTALL_SH="$HERE/../install.sh"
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
printf 'ID="debian"\nVERSION_ID="11"\nPRETTY_NAME="Debian GNU/Linux 11"\nVERSION_CODENAME=bullseye\n' > "$TMP/deb11.os-release"

# dry NAME OSFILE [flags...]
dry() {
  local name="$1" os="$2"; shift 2
  LIRAPANEL_OS_RELEASE_FILE="$TMP/$os.os-release" bash "$INSTALL_SH" --dry-run "$@" > "$TMP/$name.txt" 2>&1
  echo "exit=$?" >> "$TMP/$name.txt"
  printf '%s' "$TMP/$name.txt"
}

D="$(dry default ubuntu)"
check "default exit 0" "$D" "exit=0"
check "default exact v1.1.0 packages" "$D" "apt-get install -y nginx php-fpm php-mysql php-sqlite3 phpmyadmin php-cli php-gd php-xml php-mbstring php-curl php-zip php-intl mariadb-server certbot python3-certbot-nginx ufw unzip curl ca-certificates openssl fail2ban postfix dovecot-imapd dovecot-pop3d opendkim opendkim-tools bind9 bind9-utils dnsutils vsftpd python3-venv python3-pip clamav clamav-daemon"
check "default env filemanager=1" "$D" "LIRA_FEATURE_FILEMANAGER=1"
check "default env backups=1" "$D" "LIRA_FEATURE_BACKUPS=1"

D="$(dry nomariadb ubuntu --without-mariadb)"
check "no-mariadb exit 0" "$D" "exit=0"
checknt "no-mariadb pkg absent" "$D" "mariadb-server"
checknt "no-mariadb service absent" "$D" "systemctl start mariadb"
check "no-mariadb enable line" "$D" "systemctl enable php8.3-fpm nginx lirapanel-api lirapanel-agent"
check "no-mariadb unit dep removed" "$D" "remove mariadb.service from lirapanel-api.service"
check "no-mariadb env recorded" "$D" "LIRA_WITH_MARIADB=0"

D="$(dry nomysql ubuntu --without-mysql)"
checknt "no-mysql alias pkg absent" "$D" "mariadb-server"

D="$(dry nophp ubuntu --without-php)"
check "no-php exit 0" "$D" "exit=0"
checknt "no-php fpm pkg absent" "$D" "php-fpm php-mysql"
checknt "no-php phpmyadmin skipped" "$D" " phpmyadmin "
check "no-php mariadb kept" "$D" "mariadb-server"
checknt "no-php service absent" "$D" "systemctl start php8.3-fpm"
check "no-php wp-cli skipped" "$D" "WP-CLI skipped (--without-php"
check "no-php env recorded" "$D" "LIRA_WITH_PHP=0"

D="$(dry nossl ubuntu --without-ssl)"
checknt "no-ssl certbot absent" "$D" "certbot python3-certbot-nginx"
check "no-ssl mariadb kept" "$D" "mariadb-server"
check "no-ssl env recorded" "$D" "LIRA_WITH_SSL=0"

D="$(dry nopma ubuntu --without-phpmyadmin)"
checknt "no-phpmyadmin pkg absent" "$D" " phpmyadmin "
check "no-phpmyadmin php kept" "$D" "php-fpm php-mysql php-sqlite3 php-cli"
check "no-phpmyadmin env recorded" "$D" "LIRA_WITH_PHPMYADMIN=0"

D="$(dry nobind ubuntu --without-bind9)"
checknt "no-bind9 alias pkg absent" "$D" "bind9 bind9-utils"

D="$(dry nofm ubuntu --without-filemanager --without-backups)"
check "no-filemanager env 0" "$D" "LIRA_FEATURE_FILEMANAGER=0"
check "no-backups env 0" "$D" "LIRA_FEATURE_BACKUPS=0"
check "no-filemanager api refusal noted" "$D" "API refuses its endpoints"

D="$(dry nonginx ubuntu --without-nginx)"
check "no-nginx refused exit 2" "$D" "exit=2"
check "no-nginx clear error" "$D" "ERROR: --without-nginx is not supported. nginx is required"
checknt "no-nginx installs nothing" "$D" "apt-get install"

D="$(dry coreoff ubuntu --without-mariadb --without-php --without-ssl --without-phpmyadmin --without-filemanager --without-backups --without-email --without-dns --without-ftp)"
check "core-off exit 0" "$D" "exit=0"
check "core-off nginx kept" "$D" "apt-get install -y nginx ufw"
checknt "core-off no mariadb" "$D" "mariadb-server"
checknt "core-off no certbot" "$D" "certbot"
check "core-off enable line" "$D" "systemctl enable nginx lirapanel-api lirapanel-agent"

D="$(dry eloff alma --without-mariadb --without-php --without-ssl)"
check "el core-off exit 0" "$D" "exit=0"
check "el core-off packages" "$D" "dnf install -y nginx firewalld"
checknt "el core-off no remi" "$D" "remirepo"
checknt "el core-off no php83 pkgs" "$D" "php83-php-fpm php83-php-cli"

D="$(dry eldefault alma)"
check "el default packages" "$D" "dnf install -y nginx php83-php-fpm"
check "el default mariadb+certbot" "$D" "mariadb-server mariadb certbot python3-certbot-nginx"

D="$(dry deb11nophp deb11 --without-php)"
check "deb11 no-php exit 0" "$D" "exit=0"
checknt "deb11 no-php no sury" "$D" "packages.sury.org"
checknt "deb11 no-php no php82 pkgs" "$D" "nginx php8.2-fpm"

printf '\nInstaller flags: %s passed, %s failed\n' "$PASS" "$FAIL"
[ "$FAIL" = "0" ]
