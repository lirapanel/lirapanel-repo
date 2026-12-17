// SPDX-License-Identifier: AGPL-3.0-only
// Real stock icons + product logos, fully self-hosted in the package.
// rc17: all icons (116 since rc18) ship as ONE sprite atlas (public/icons-sprite-v18.webp,
// PNG fallback) preloaded by index.html — before rc17 each tile was a
// separate /icons/<slug>.png request, so 105 dashboard icons popped in one
// by one after login. No CDN, no web fonts, no third-party requests at all.
// Sources: Microsoft Fluent Emoji MIT + Icons8 Flat Color via Iconify,
// product logos belong to their owners — see public/icons/CREDITS.md.
// Regenerate with scripts/build-icon-sprite.py after changing icons-src/.

import { SPRITE_COLS, SPRITE_POS, SPRITE_ROWS } from "./icon-sprite";

export function StockIcon({ slug, size = 48, className = "" }: {
  slug: string; size?: number; className?: string;
}) {
  const pos = SPRITE_POS[slug] ?? SPRITE_POS["package"];
  const [col, row] = pos;
  return (
    <span
      aria-hidden
      className={`stock-icon inline-block shrink-0 ${className}`}
      style={{
        width: size,
        height: size,
        backgroundImage:
          'image-set(url("/icons-sprite-v18.webp") type("image/webp"), ' +
          'url("/icons-sprite-v18.png") type("image/png"))',
        backgroundSize: `${SPRITE_COLS * 100}% ${SPRITE_ROWS * 100}%`,
        backgroundPosition:
          `${(col / (SPRITE_COLS - 1)) * 100}% ${(row / (SPRITE_ROWS - 1)) * 100}%`,
        backgroundRepeat: "no-repeat",
      }}
    />
  );
}

/** Dashboard section-header icons, keyed by TILE_SECTIONS id. */
export const SECTION_ICON: Record<string, string> = {
  "domains-websites": "globe", "email-ftp": "email-at",
  "files-data": "folder", "apps-php": "shop",
  "docker-monitor": "docker", security: "shield",
  business: "customers", "server-settings": "server-stack",
};

/** One distinct stock icon per dashboard tile, keyed `sectionId:Label`. */
export const TILE_ICON: Record<string, string> = {
  "domains-websites:Domains": "globe",
  "domains-websites:Add Domain": "globe-eu",
  "domains-websites:Subdomains": "tree",
  "domains-websites:Domain Aliases": "link",
  "domains-websites:Redirects": "redirect",
  "domains-websites:DNS Zone Editor": "satellite",
  "domains-websites:DNS Propagation": "signal",
  "domains-websites:Websites": "laptop",
  "domains-websites:Add Website": "page",
  "domains-websites:Suspend / Activate": "power",
  "domains-websites:WordPress Sites": "wordpress",
  "domains-websites:Website SSL": "letsencrypt",
  "domains-websites:Panel SSL": "locked",
  "domains-websites:Panel Domain": "desktop",
  "email-ftp:Email Accounts": "email-at",
  "email-ftp:Create Mailbox": "mail-incoming",
  "email-ftp:Mail Domains": "postbox",
  "email-ftp:Aliases & Forwarders": "mail-forward",
  "email-ftp:Create Forwarder": "outbox",
  "email-ftp:Autoresponders": "snail",
  "email-ftp:DKIM / SPF / DMARC": "shield",
  "email-ftp:Mail Queue": "inbox",
  "email-ftp:Mail Server Status": "services-gears",
  "email-ftp:Deliverability & Webmail": "clipboard",
  "email-ftp:Webmail": "mailbox",
  "email-ftp:FTP Accounts": "folder-open",
  "email-ftp:Create FTP Account": "file-box",
  "email-ftp:FTP Password": "flat-key",
  "files-data:File Manager": "folder",
  "files-data:Upload Files": "import",
  "files-data:Disk Usage": "bar-chart",
  "files-data:Website Usage & Logs": "chart-up",
  "files-data:Databases": "database",
  "files-data:Create Database": "add-database",
  "files-data:Database in Backup": "data-backup",
  "files-data:Store Backend": "postgresql",
  "files-data:Backups": "data-backup",
  "files-data:Restore Backup": "data-recovery",
  "files-data:Backup Schedules": "calendar",
  "files-data:S3 Destinations": "cloud",
  "files-data:Encrypted Backup": "data-encryption",
  "files-data:Cache / Redis": "redis",
  "apps-php:Applications": "shop",
  "apps-php:Installed Apps": "package",
  "apps-php:WordPress": "wordpress",
  "apps-php:PHP Settings": "memo",
  "apps-php:PHP Versions": "php",
  "apps-php:Switch PHP Version": "sync",
  "apps-php:Web Server": "nginx",
  "apps-php:Config Preview": "notepad",
  "apps-php:Config Export / Import": "import",
  "apps-php:Developer Apps": "terminal",
  "apps-php:Create App": "page",
  "apps-php:Workers": "workflow",
  "apps-php:App Logs": "notepad",
  "docker-monitor:Docker Compose Stacks": "docker",
  "docker-monitor:Containers": "deployment",
  "docker-monitor:Create Container": "package",
  "docker-monitor:Images & Volumes": "card-index",
  "docker-monitor:Deploy from Git": "git",
  "docker-monitor:Deployments & Rollback": "timeline",
  "docker-monitor:Stack from Git": "deployment",
  "docker-monitor:Cron Jobs": "alarm",
  "docker-monitor:Add Cron Job": "hourglass",
  "docker-monitor:Service Monitor": "desktop",
  "docker-monitor:Monitoring & Alerts": "bell",
  "docker-monitor:Uptime Checks": "stopwatch",
  "docker-monitor:Services": "services-gears",
  "docker-monitor:Cloudflare DNS Sync": "cloud",
  "security:Security Centre": "shield",
  "security:Two-Factor (2FA)": "key",
  "security:Fail2ban": "prohibited",
  "security:Firewall (UFW)": "firewall-brick",
  "security:SSH Keys": "old-key",
  "security:Audit Log": "scroll",
  "security:Login History": "stopwatch",
  "business:Customers": "customers",
  "business:Resellers": "reseller",
  "business:Hosting Plans": "package",
  "business:Suspend Account": "power",
  "business:Security Score": "shield",
  "business:Recent Activity": "timeline",
  "business:Announcements": "bell",
  "business:Support Tickets": "tickets",
  "business:New Ticket": "mail-incoming",
  "business:API Tokens & CLI": "flat-key",
  "business:White-Label Branding": "palette",
  "business:Plugins": "puzzle",
  "business:Remote Jobs": "network-nodes",
  "business:Plugin Signing": "scroll",
  "server-settings:Servers": "server-stack",
  "server-settings:Add Remote Server": "devices",
  "server-settings:Cloud Servers": "cloud",
  "server-settings:Versions & Updates": "updates",
  "server-settings:Malware & Integrity": "bug",
  "server-settings:IP Management": "network-nodes",
  "server-settings:Roles & Permissions": "organization",
  "server-settings:Single Sign-On": "id-card",
  "server-settings:Agent mTLS": "locked-key",
  "server-settings:AI Assistant": "robot",
  "server-settings:AI Provider Settings": "plug",
  "server-settings:Settings": "gear",
  "server-settings:Change Password": "locked",
  "server-settings:Light / Dark Theme": "desktop",
};

/** Sidebar icons, keyed by App.tsx nav id. */
export const NAV_ICON: Record<string, string> = {
  overview: "bar-chart", servers: "server-stack", websites: "laptop",
  files: "folder", databases: "database", backups: "data-backup",
  cron: "alarm", monitoring: "chart-up", "service-monitor": "desktop",
  security: "shield", email: "email-at", dns: "satellite", ftp: "folder-open",
  domains: "globe", applications: "shop", wordpress: "wordpress",
  docker: "docker", developer: "terminal", "cache-backups": "redis",
  "plugins-remote": "puzzle", users: "customers", resellers: "reseller",
  support: "tickets",
  api: "flat-key", platform: "cloud", "platform-v9": "locked-key",
  settings: "gear",
};

/** Product-logo lookup by app / image / service name (marketplace cards,
 *  runtime cards, container cards). First keyword match wins. */
const PRODUCT_ICON: [string, string][] = [
  ["wordpress", "wordpress"], ["joomla", "joomla"], ["drupal", "drupal"],
  ["ghost", "ghost"], ["matomo", "matomo"], ["laravel", "laravel"],
  ["prestashop", "prestashop"], ["opencart", "opencart"],
  ["symfony", "symfony"], ["composer", "composer"], ["grafana", "grafana"],
  ["prometheus", "prometheus"], ["nextcloud", "nextcloud"], ["moodle", "moodle"],
  ["mediawiki", "mediawiki"], ["magento", "cart"], ["adminer", "data-config"],
  ["uptime-kuma", "uptime-kuma"], ["uptime kuma", "uptime-kuma"],
  ["vaultwarden", "vaultwarden"], ["bitwarden", "vaultwarden"],
  ["n8n", "n8n"], ["mariadb", "mariadb"],
  ["phpmyadmin", "phpmyadmin"], ["mysql", "mysql"],
  ["postgres", "postgresql"], ["redis", "redis"], ["nginx", "nginx"],
  ["apache", "server-stack"], ["node", "nodejs"], ["python", "python"],
  ["gunicorn", "python"], ["uvicorn", "python"], ["php", "php"],
  ["docker", "docker"], ["git", "git"], ["letsencrypt", "letsencrypt"],
  ["roundcube", "mailbox"], ["postfix", "postbox"], ["dovecot", "inbox"],
];

export function productIcon(name: string, fallback = "package"): string {
  const n = (name ?? "").toLowerCase();
  for (const [kw, slug] of PRODUCT_ICON) if (n.includes(kw)) return slug;
  return fallback;
}

/** rc18: true when a slug really exists in the sprite atlas. Catalog
 *  APIs send icon slugs (nextcloud, n8n, …) — validate before use so a
 *  missing slug falls back to a product logo, never a blank/generic box. */
export const hasIcon = (slug: string | undefined | null): boolean =>
  !!slug && slug in SPRITE_POS;
export const iconOrProduct = (slug: string | undefined | null, name: string, fallback = "package"): string =>
  hasIcon(slug) ? (slug as string) : productIcon(name, fallback);
