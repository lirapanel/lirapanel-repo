#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# LiraPanel v1.2.7 mocked-OS matrix test (v1.1.0 multi-OS).
#
# For each supported OS, writes a fake /etc/os-release and runs the
# installer with --os-info and --dry-run (full feature flags), then
# asserts detection, package manager, package-name mapping, service
# names, firewall tool and repo selection. Nothing is installed and
# no system state is changed (dry-run only).
#
# This is NOT live-VM proof: it verifies the installer's OS logic.
# Ubuntu 24.04 is the live-proven path; other OSes need VM validation
# (docs/OS-SUPPORT.md).
#
# Usage: bash scripts/os-matrix-test.sh [path-to-install.sh]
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
has()  { grep -qF -- "$2" "$1"; }          # file, fixed string
hasnt(){ ! grep -qF -- "$2" "$1"; }
check(){ # name, file, string
  if has "$2" "$3"; then ok "$1"; else bad "$1 (missing: $3)"; fi
}
checknt(){ if hasnt "$2" "$3"; then ok "$1"; else bad "$1 (unexpected: $3)"; fi
}

# run_os NAME ID VERSION_ID PRETTY CODENAME
run_os() {
  local name="$1" id="$2" ver="$3" pretty="$4" code="${5:-}"
  local rel="$TMP/$name.os-release" info="$TMP/$name.info" dry="$TMP/$name.dry"
  {
    printf 'ID="%s"\nVERSION_ID="%s"\nPRETTY_NAME="%s"\n' "$id" "$ver" "$pretty"
    [ -n "$code" ] && printf 'VERSION_CODENAME=%s\n' "$code"
  } > "$rel"
  LIRAPANEL_OS_RELEASE_FILE="$rel" bash "$INSTALL_SH" --os-info > "$info" 2>&1
  echo "exit=$?" >> "$info"
  LIRAPANEL_OS_RELEASE_FILE="$rel" bash "$INSTALL_SH" --dry-run \
    --with-docker --with-node --with-redis --with-rclone --with-webmail \
    --with-php84 --with-apache --with-postgres \
    > "$dry" 2>&1
  echo "exit=$?" >> "$dry"
  printf '%s %s\n' "$info" "$dry"
}

assert_el() { # name info dry label
  check "$1 label" "$2" "os_label=$4"
  check "$1 family el" "$2" "family=el"
  check "$1 dnf" "$2" "package_manager=dnf"
  check "$1 firewalld" "$2" "firewall=firewalld"
  check "$1 web user nginx" "$2" "web_user=nginx"
  check "$1 named unit" "$2" "bind_unit=named"
  check "$1 redis unit" "$2" "redis_unit=redis"
  check "$1 clamd unit" "$2" "clamav_unit=clamd@scan"
  check "$1 httpd unit" "$2" "apache_unit=httpd"
  check "$1 php83 remi service" "$2" "php83_service=php83-php-fpm"
  check "$1 dry exit 0" "$3" "exit=0"
  check "$1 dnf packages" "$3" "dnf install -y nginx php83-php-fpm"
  check "$1 bind pkg" "$3" " bind bind-utils "
  check "$1 docker-ce" "$3" "docker-ce docker-ce-cli"
  check "$1 epel" "$3" "dnf install -y epel-release"
  check "$1 remi repo" "$3" "remi-release-"
  check "$1 firewalld ports" "$3" "firewall-cmd --permanent --add-port=2087/tcp"
  check "$1 selinux booleans" "$3" "httpd_can_network_connect"
  check "$1 selinux not disabled" "$3" "SELinux is NOT disabled"
  checknt "$1 no apt" "$3" "apt-get install"
  checknt "$1 no ufw allow" "$3" "ufw allow"
  checknt "$1 no ondrej" "$3" "ppa:ondrej/php"
  checknt "$1 no sury" "$3" "packages.sury.org"
  checknt "$1 no bind9 pkg" "$3" "bind9 bind9-utils"
}

assert_debian_family() { # name info dry label
  check "$1 label" "$2" "os_label=$4"
  check "$1 family debian" "$2" "family=debian"
  check "$1 apt" "$2" "package_manager=apt"
  check "$1 ufw" "$2" "firewall=ufw"
  check "$1 web user www-data" "$2" "web_user=www-data"
  check "$1 bind9 unit" "$2" "bind_unit=bind9"
  check "$1 redis-server unit" "$2" "redis_unit=redis-server"
  check "$1 clamav-daemon unit" "$2" "clamav_unit=clamav-daemon"
  check "$1 apache2 unit" "$2" "apache_unit=apache2"
  check "$1 php83 service" "$2" "php83_service=php8.3-fpm"
  check "$1 dry exit 0" "$3" "exit=0"
  check "$1 apt packages" "$3" "apt-get install -y nginx"
  check "$1 bind9 pkg" "$3" "bind9 bind9-utils dnsutils"
  check "$1 ufw ports" "$3" "ufw allow 2087/tcp"
  check "$1 apparmor note" "$3" "AppArmor"
  checknt "$1 no dnf" "$3" "dnf install"
  checknt "$1 no firewall-cmd" "$3" "firewall-cmd --permanent"
  checknt "$1 no remi" "$3" "remirepo"
  checknt "$1 no epel" "$3" "epel-release"
}

read -r I D <<EOF2
$(run_os alma8 almalinux 8.10 "AlmaLinux 8.10 (Cerulean Leopard)")
EOF2
assert_el alma8 "$I" "$D" "AlmaLinux 8"
check "alma8 remi8" "$D" "remi-release-8.rpm"
check "alma8 powertools" "$D" "config-manager --set-enabled powertools"
check "alma8 redis conf" "$D" "/etc/redis.conf"

read -r I D <<EOF2
$(run_os alma9 almalinux 9.4 "AlmaLinux 9.4 (Seafoam Ocelot)")
EOF2
assert_el alma9 "$I" "$D" "AlmaLinux 9"
check "alma9 remi9" "$D" "remi-release-9.rpm"
check "alma9 crb" "$D" "config-manager --set-enabled crb"

read -r I D <<EOF2
$(run_os centos8 centos 8.5.2111 "CentOS Linux 8.5.2111")
EOF2
assert_el centos8 "$I" "$D" "CentOS 8 (EOL)"
check "centos8 eol level" "$I" "support_level=eol"
check "centos8 vault" "$D" "vault.centos.org"
check "centos8 eol warning" "$D" "END-OF-LIFE"

read -r I D <<EOF2
$(run_os centos9 centos 9 "CentOS Stream 9")
EOF2
assert_el centos9 "$I" "$D" "CentOS Stream 9"
checknt "centos9 no vault" "$D" "vault.centos.org"

read -r I D <<EOF2
$(run_os ubuntu2204 ubuntu 22.04 "Ubuntu 22.04.5 LTS" jammy)
EOF2
assert_debian_family ubuntu2204 "$I" "$D" "Ubuntu 22.04"
check "ubuntu2204 ondrej for php84" "$D" "ppa:ondrej/php"
checknt "ubuntu2204 no sury" "$D" "packages.sury.org"
check "ubuntu2204 docker-compose-v2" "$D" "docker.io docker-compose-v2"

read -r I D <<EOF2
$(run_os ubuntu2404 ubuntu 24.04 "Ubuntu 24.04.5 LTS" noble)
EOF2
assert_debian_family ubuntu2404 "$I" "$D" "Ubuntu 24.04"
check "ubuntu2404 proven" "$I" "support_level=proven"
check "ubuntu2404 exact base packages" "$D" "apt-get install -y nginx php-fpm php-mysql php-sqlite3 phpmyadmin php-cli php-gd php-xml php-mbstring php-curl php-zip php-intl mariadb-server certbot python3-certbot-nginx ufw unzip curl ca-certificates openssl fail2ban postfix dovecot-imapd dovecot-pop3d opendkim opendkim-tools bind9 bind9-utils dnsutils vsftpd docker.io docker-compose-v2 nodejs npm python3-venv python3-pip redis-server rclone clamav clamav-daemon apache2 postgresql php8.4-fpm"

read -r I D <<EOF2
$(run_os ubuntu2604 ubuntu 26.04 "Ubuntu 26.04 LTS" resolute)
EOF2
assert_debian_family ubuntu2604 "$I" "$D" "Ubuntu 26.04"
check "ubuntu2604 future level" "$I" "support_level=future"
check "ubuntu2604 best-effort warning" "$D" "future/best-effort"

read -r I D <<EOF2
$(run_os debian11 debian 11 "Debian GNU/Linux 11 (bullseye)" bullseye)
EOF2
assert_debian_family debian11 "$I" "$D" "Debian 11"
check "debian11 sury" "$D" "packages.sury.org"
checknt "debian11 no ondrej" "$D" "ppa:ondrej/php"
check "debian11 php82 default pkgs" "$D" "nginx php8.2-fpm"
check "debian11 docker-compose" "$D" "docker.io docker-compose "

read -r I D <<EOF2
$(run_os debian12 debian 12 "Debian GNU/Linux 12 (bookworm)" bookworm)
EOF2
assert_debian_family debian12 "$I" "$D" "Debian 12"
check "debian12 sury for php84" "$D" "packages.sury.org"
checknt "debian12 no ondrej" "$D" "ppa:ondrej/php"

read -r I D <<EOF2
$(run_os debian13 debian 13 "Debian GNU/Linux 13 (trixie)" trixie)
EOF2
assert_debian_family debian13 "$I" "$D" "Debian 13"
checknt "debian13 no ondrej" "$D" "ppa:ondrej/php"

# Unsupported OS: clear error, exit 3 from --os-info, dry-run warns.
read -r I D <<EOF2
$(run_os arch arch rolling "Arch Linux")
EOF2
check "arch unsupported" "$I" "supported=0"
check "arch os-info exit 3" "$I" "exit=3"
check "arch clear error" "$I" "error=unsupported OS"
check "arch dry warns" "$D" "unsupported OS"

printf '\nOS matrix: %s passed, %s failed\n' "$PASS" "$FAIL"
[ "$FAIL" = "0" ]
