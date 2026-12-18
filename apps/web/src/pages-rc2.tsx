// SPDX-License-Identifier: AGPL-3.0-only
// rc2 pages: (1) cPanel-style dashboard home — one collapsible section per
// category, every panel feature as an icon tile linking to the real page
// that implements it; (2) Service Monitor; (3) Docker Compose stacks.
//
// Honesty rules, same as the rest of the panel:
// - Tiles only link to pages/actions that already exist in App.tsx /
//   pages-v3..v9 (page ids below are the real nav ids).
// - Service Monitor / Docker stacks read the existing API endpoints
//   (/system/metrics, /system/services, /monitoring/history, /docker and
//   the per-container actions). Anything the API does not report (network
//   throughput, disk I/O, HTTP status distribution, per-container stats)
//   is shown as "not reported by the API", never invented. Extra fields
//   are picked up defensively if a newer backend starts sending them.
// - Demo mode shows clearly-labelled sample data only.
import { useCallback, useEffect, useMemo, useState, type FormEvent, type ReactNode } from "react";
import {
  api, apiRequest, demoMetrics, demoServices,
  type DockerContainer, type MetricsSample, type Server, type ServiceInfo, type SystemMetrics,
} from "./api";
import { brand } from "./config/brand";
import { SECTION_ICON, StockIcon, TILE_ICON, productIcon } from "./stock-icons";
import { DockerCatalog } from "./pages-rc6";
import { useI18n } from "./i18n";

const card = "rounded-2xl bg-white ring-1 ring-slate-900/[.06] shadow-[0_1px_2px_rgba(16,24,40,.05),0_12px_32px_-20px_rgba(16,24,40,.22)] dark:bg-[#121c2e] dark:ring-white/10 dark:shadow-none";
const inputCls = "w-full rounded-[10px] bg-white px-3.5 py-2.5 text-[14px] text-ink ring-1 ring-slate-900/10 outline-none placeholder:text-slate-400 focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:ring-white/15 dark:text-slate-100 dark:placeholder:text-slate-500";
const labelCls = "mb-1.5 block text-[13px] font-semibold";
const btnPrimary = "rounded-[10px] bg-[#0b1424] px-4 py-2.5 text-[13.5px] font-bold text-white shadow-sm transition hover:bg-pine-800 disabled:opacity-50 dark:bg-slate-100 dark:text-slate-900 dark:hover:bg-white";
const btnGhost = "rounded-lg bg-white px-3 py-1.5 text-[12.5px] font-semibold text-slate-700 ring-1 ring-slate-900/10 transition hover:bg-sand-100 hover:text-ink disabled:opacity-50 dark:bg-white/[.04] dark:text-slate-200 dark:ring-white/15 dark:hover:bg-white/10 dark:hover:text-white";
const noteCls = "text-[12.5px] leading-relaxed text-slate-500 dark:text-slate-400";
const preCls = "nice-scroll max-h-[320px] overflow-auto whitespace-pre-wrap break-all rounded-xl bg-[#0a1517] p-4 font-mono text-[12px] leading-relaxed text-slate-100";

type Msg = { kind: "ok" | "err"; text: string } | null;
const errText = (e: unknown) => (e instanceof Error ? e.message : "Request failed");
const DEMO_MSG: Msg = { kind: "err", text: "Demo mode — the API is offline, so changes are disabled. Sign in on a real install to make changes." };

function Banner({ msg }: { msg: Msg }) {
  if (!msg) return null;
  return <p role="status" className={`rounded-xl px-4 py-3 text-[13.5px] font-medium ring-1 ${msg.kind === "ok"
    ? "bg-emerald-500/10 text-emerald-800 ring-emerald-600/25 dark:text-emerald-200"
    : "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300"}`}>{msg.text}</p>;
}
function Badge({ children, tone = "slate" }: { children: ReactNode; tone?: string }) {
  const tones: Record<string, string> = {
    green: "bg-emerald-500/10 text-emerald-700 ring-emerald-600/25 dark:text-emerald-300",
    amber: "bg-amber-500/10 text-amber-700 ring-amber-600/25 dark:text-amber-300",
    red: "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300",
    slate: "bg-slate-500/10 text-slate-600 ring-slate-500/25 dark:text-slate-300",
    teal: "bg-teal-500/10 text-teal-700 ring-teal-600/25 dark:text-teal-300",
  };
  return <span className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-semibold ring-1 ${tones[tone]}`}>{children}</span>;
}
const fmtUptime = (sec: number) => {
  if (!sec) return "—";
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600);
  return d > 0 ? `${d}d ${h}h` : `${h}h ${Math.floor((sec % 3600) / 60)}m`;
};
/** Defensive numeric field picker for optional/newer backend fields. */
function pickNum(obj: unknown, keys: string[]): number | undefined {
  if (!obj || typeof obj !== "object") return undefined;
  const rec = obj as Record<string, unknown>;
  for (const k of keys) {
    const v = Number(rec[k]);
    if (rec[k] !== undefined && rec[k] !== null && rec[k] !== "" && Number.isFinite(v)) return v;
  }
  return undefined;
}
function pickStr(obj: unknown, keys: string[]): string {
  if (!obj || typeof obj !== "object") return "";
  const rec = obj as Record<string, unknown>;
  for (const k of keys) if (rec[k] !== undefined && rec[k] !== null && String(rec[k]) !== "") return String(rec[k]);
  return "";
}

/* ===================================================================== */
/* 1. Dashboard home — cPanel-style feature tiles                        */
/* ===================================================================== */

interface Tile {
  label: string;
  desc: string;
  /** Real page id in App.tsx NAV. Omit only for the theme action tile. */
  page?: string;
  action?: "theme";
  keywords?: string;
}
interface TileSection { id: string; title: string; tiles: Tile[] }

// Every tile maps to an existing page/subpage (see App.tsx routing):
// rc8 tiles link to the focused subpage, e.g. "dns:records",
// "email:forwarders", "docker:stacks", "settings:php-manager",
// "monitoring:service-monitor" (7 tiles per desktop row unchanged).
// rc20: "Sessions" tile (duplicate of the API page) became IP Management
// — still 105 tiles, every desktop row exactly 7.
// rc4: small categories merged into 8 logical groups so EVERY desktop
// row is exactly 7 tiles (105 tiles = 15 full lines, no 3/4/5-tile row
// with empty space). 99 rc3 tiles kept + 6 genuine action tiles
// (Create Mailbox/Forwarder, Autoresponders, Webmail, Upload Files,
// Restore Backup) that link to the real page implementing them.
export const TILE_SECTIONS: TileSection[] = [
  { id: "domains-websites", title: "Domains, Websites & SSL", tiles: [
    { label: "Domains", desc: "All domains on this server", page: "domains:all" },
    { label: "Add Domain", desc: "Addon domain with its own web root", page: "domains:all", keywords: "create new addon" },
    { label: "Subdomains", desc: "Create sub.example.com sites", page: "domains:subdomains" },
    { label: "Domain Aliases", desc: "Parked / alias domains", page: "domains:aliases", keywords: "parked alias" },
    { label: "Redirects", desc: "Redirect a domain to a URL", page: "domains:redirects", keywords: "301 302" },
    { label: "DNS Zone Editor", desc: "Zones and records (A, MX, TXT…)", page: "dns:records", keywords: "records zone" },
    { label: "DNS Propagation", desc: "Check a record worldwide", page: "dns:records" },
    { label: "Websites", desc: "All sites on this server", page: "websites:all" },
    { label: "Add Website", desc: "Domain + web root + vhost", page: "websites:add", keywords: "create new site" },
    { label: "Suspend / Activate", desc: "Pause a website", page: "websites:all" },
    { label: "WordPress Sites", desc: "Install WordPress on a site", page: "websites:wordpress", keywords: "wp blog" },
    { label: "Website SSL", desc: "Issue Let's Encrypt per website", page: "websites:ssl", keywords: "https lets encrypt certificate tls" },
    { label: "Panel SSL", desc: "HTTPS for the panel domain", page: "settings:panel-domain", keywords: "https lets encrypt certificate" },
    { label: "Panel Domain", desc: "Hostname the panel answers on", page: "settings:panel-domain", keywords: "hostname" },
  ]},
  { id: "email-ftp", title: "Email & FTP", tiles: [
    { label: "Email Accounts", desc: "Mailboxes on your domains", page: "email:accounts", keywords: "mailbox inbox" },
    { label: "Create Mailbox", desc: "New mailbox on a mail domain", page: "email:accounts", keywords: "add mailbox new account" },
    { label: "Mail Domains", desc: "Domains that receive mail", page: "email:settings" },
    { label: "Aliases & Forwarders", desc: "info@ → your inbox", page: "email:forwarders", keywords: "forwarder alias" },
    { label: "Create Forwarder", desc: "Forward an address to another inbox", page: "email:forwarders", keywords: "add forwarder alias new" },
    { label: "Autoresponders", desc: "Automatic reply while you are away", page: "email:autoresponders", keywords: "autoresponder vacation reply" },
    { label: "DKIM / SPF / DMARC", desc: "Required DNS records for mail", page: "email:deliverability", keywords: "dkim spf dmarc dns deliverability" },
    { label: "Mail Queue", desc: "Postfix queue status", page: "email:queue", keywords: "postfix queue" },
    { label: "Mail Server Status", desc: "Postfix, Dovecot, OpenDKIM, webmail", page: "email:settings" },
    { label: "Deliverability & Webmail", desc: "Checklist, mail logs, WebMail", page: "email:deliverability", keywords: "webmail logs rate limit rspamd" },
    { label: "Webmail", desc: "WebMail setup", page: "email:webmail", keywords: "webmail inbox browser mail" },
    { label: "FTP Accounts", desc: "Accounts jailed to a website", page: "ftp" },
    { label: "Create FTP Account", desc: "New login for uploads", page: "ftp", keywords: "new user" },
    { label: "FTP Password", desc: "Reset an FTP password", page: "ftp", keywords: "change reset" },
  ]},
  { id: "files-data", title: "Files, Databases & Backups", tiles: [
    { label: "File Manager", desc: "Browse, edit, upload, download", page: "files", keywords: "files upload edit" },
    { label: "Upload Files", desc: "Drag and drop files into a site", page: "files", keywords: "upload drag drop" },
    { label: "Disk Usage", desc: "Usage vs plan per account", page: "api#usage", keywords: "disk quota usage" },
    { label: "Website Usage & Logs", desc: "Disk, bandwidth, error logs", page: "settings:logs", keywords: "logs usage bandwidth" },
    { label: "Databases", desc: "MariaDB databases and users", page: "databases:all", keywords: "mysql mariadb" },
    { label: "Create Database", desc: "New database + user, shown once", page: "databases:all", keywords: "mysql mariadb new" },
    { label: "Database in Backup", desc: "Include a DB dump in a backup", page: "backups", keywords: "dump export" },
    { label: "Store Backend", desc: "JSON store or PostgreSQL status", page: "platform-v9#store", keywords: "postgres postgresql store" },
    { label: "Backups", desc: "Create and restore backups", page: "backups" },
    { label: "Restore Backup", desc: "Restore a site from a backup", page: "backups", keywords: "restore recover" },
    { label: "Backup Schedules", desc: "Automatic backup timing", page: "cache-backups#schedules", keywords: "schedule automatic" },
    { label: "S3 Destinations", desc: "Remote backup storage", page: "cache-backups#s3", keywords: "s3 remote destination rclone" },
    { label: "Encrypted Backup", desc: "Upload / encrypt a backup", page: "cache-backups#encrypted", keywords: "encrypt passphrase" },
    { label: "Cache / Redis", desc: "Per-website cache, purge", page: "cache-backups#cache", keywords: "redis cache purge" },
  ]},
  { id: "apps-php", title: "Applications, PHP & Developer", tiles: [
    { label: "Applications", desc: "One-click app catalogue", page: "applications:catalog", keywords: "install apps cms catalog" },
    { label: "CMS Catalog", desc: "Drupal, Joomla, Ghost, Nextcloud…", page: "applications:catalog", keywords: "cms drupal joomla ghost nextcloud matomo install" },
    { label: "Installed Apps", desc: "Apps already on your sites", page: "applications:installed" },
    { label: "WordPress", desc: "One-click WordPress install", page: "websites:wordpress", keywords: "wp blog" },
    { label: "PHP Settings", desc: "Memory, upload size, execution time", page: "websites:php-settings", keywords: "php ini limits" },
    { label: "PHP Versions", desc: "Versions installed on this server", page: "settings:php-manager", keywords: "php 8.3 8.4 8.5 multi extensions" },
    { label: "Switch PHP Version", desc: "Per-website PHP version", page: "settings:php-manager", keywords: "php change" },
    { label: "Web Server", desc: "Nginx / Apache choice", page: "platform:web-server", keywords: "nginx apache vhost" },
    { label: "Config Preview", desc: "Generated server config", page: "platform:web-server", keywords: "nginx config preview" },
    { label: "Config Export / Import", desc: "Encrypted panel config backup", page: "platform-v9#config", keywords: "export import migrate" },
    { label: "Developer Apps", desc: "Node, Python, Ruby, Go, Bun apps", page: "developer#apps", keywords: "node python app runtime" },
    { label: "Create App", desc: "New app on its own domain/port", page: "developer#create-app", keywords: "node python create" },
    { label: "Workers", desc: "Background worker processes", page: "developer#workers", keywords: "queue worker background" },
    { label: "App Logs", desc: "Logs and restart per app", page: "developer#apps", keywords: "logs restart" },
  ]},
  { id: "docker-monitor", title: "Docker, Git, Cron & Monitoring", tiles: [
    { label: "Docker Compose Stacks", desc: "Stacks and their containers", page: "docker:stacks", keywords: "docker compose stacks containers" },
    { label: "Containers", desc: "Start, stop, logs, remove", page: "docker:containers", keywords: "docker container" },
    { label: "Create Container", desc: "Image, ports, environment", page: "docker:containers", keywords: "docker run new" },
    { label: "Images & Volumes", desc: "Pulled images, named volumes", page: "docker:containers", keywords: "docker image volume" },
    { label: "Deploy from Git", desc: "Clone, build and deploy a repo", page: "developer#deploy", keywords: "git github deploy repository" },
    { label: "Deployments & Rollback", desc: "Deployment history, roll back", page: "developer#deployments", keywords: "git rollback deployment" },
    { label: "Stack from Git", desc: "Docker Compose stack from a repo", page: "docker:stacks", keywords: "git docker compose" },
    { label: "Cron Jobs", desc: "Scheduled commands", page: "cron", keywords: "schedule crontab task" },
    { label: "Add Cron Job", desc: "e.g. 0 3 * * * nightly job", page: "cron", keywords: "create schedule" },
    { label: "Service Monitor", desc: "CPU, memory, traffic, runtimes", page: "monitoring:service-monitor", keywords: "monitor metrics cpu memory network" },
    { label: "Monitoring & Alerts", desc: "History, alert rules, notifications", page: "monitoring:alerts", keywords: "alerts history webhook" },
    { label: "Uptime Checks", desc: "Website up/down checks", page: "monitoring:uptime", keywords: "uptime ping" },
    { label: "Services", desc: "Nginx, PHP-FPM, MariaDB status", page: "monitoring:history", keywords: "restart services systemd" },
    { label: "Cloudflare DNS Sync", desc: "Sync a zone to Cloudflare", page: "platform:ai-cloud", keywords: "cloudflare" },
  ]},
  { id: "security", title: "Security", tiles: [
    { label: "Security Centre", desc: "2FA, Fail2ban, firewall, SSH keys", page: "security:overview" },
    { label: "Two-Factor (2FA)", desc: "Authenticator app + recovery codes", page: "security:2fa", keywords: "totp authenticator" },
    { label: "Fail2ban", desc: "Banned IPs and jails", page: "security:firewall" },
    { label: "Firewall (UFW)", desc: "Open / close ports", page: "security:firewall", keywords: "ufw ports" },
    { label: "SSH Keys", desc: "Keys allowed to log in", page: "security:ssh-keys", keywords: "ssh public key" },
    { label: "Audit Log", desc: "Who did what in the panel", page: "security:audit", keywords: "audit history" },
    { label: "Login History", desc: "Recent sign-ins", page: "security:audit" },
  ]},
  { id: "business", title: "Business, API & Support", tiles: [
    { label: "Customers", desc: "Customer accounts", page: "users", keywords: "users accounts clients" },
    { label: "Resellers", desc: "Reseller accounts", page: "resellers" },
    { label: "Hosting Plans", desc: "Disk, sites, databases, email limits", page: "users", keywords: "plans packages limits" },
    { label: "Suspend Account", desc: "Suspend / activate / reset password", page: "users", keywords: "suspend password" },
    { label: "Security Score", desc: "Security posture, checks and fixes", page: "security:overview", keywords: "security score posture checks 2fa" },
    { label: "Recent Activity", desc: "Audit log and login history", page: "security:audit", keywords: "activity audit history login" },
    { label: "Announcements", desc: "Notices on customer dashboards", page: "settings:announcements", keywords: "announcement notice news" },
    { label: "Support Tickets", desc: "Customer tickets and replies", page: "support", keywords: "ticket help" },
    { label: "New Ticket", desc: "Open a support ticket", page: "support", keywords: "ticket create" },
    { label: "API Tokens & CLI", desc: "Scoped tokens for automation", page: "api#tokens", keywords: "api token cli automation" },
    { label: "White-Label Branding", desc: "Panel name, logo text, colours", page: "api#branding", keywords: "branding white label logo" },
    { label: "Plugins", desc: "Installed plugins and tokens", page: "plugins-remote#plugins", keywords: "plugin install manifest" },
    { label: "Remote Jobs", desc: "Run a job on a remote server", page: "plugins-remote#remote-jobs", keywords: "remote job agent" },
    { label: "Plugin Signing", desc: "Trusted publishers, sign manifests", page: "platform-v9#signing", keywords: "signing publisher signature" },
  ]},
  { id: "server-settings", title: "Server, Access & Settings", tiles: [
    { label: "Servers", desc: "This VPS and registered remotes", page: "servers" },
    { label: "Add Remote Server", desc: "Register + agent heartbeat token", page: "servers", keywords: "remote agent enroll" },
    { label: "Cloud Servers", desc: "Hetzner / DigitalOcean / Cloudflare", page: "platform:ai-cloud", keywords: "hetzner digitalocean cloud" },
    { label: "Versions & Updates", desc: "Panel versions, update check", page: "platform-v9#versions", keywords: "version update upgrade" },
    { label: "Malware & Integrity", desc: "ClamAV scan, file integrity", page: "security:malware", keywords: "clamav malware scan integrity waf modsecurity" },
    { label: "IP Management", desc: "Shared & dedicated IPs, assign to accounts", page: "platform:ip-management", keywords: "ip address dedicated shared rdns assign ipv4 ipv6" },
    { label: "Roles & Permissions", desc: "Custom roles (RBAC)", page: "platform:rbac-sso", keywords: "rbac roles permissions" },
    { label: "Single Sign-On", desc: "OIDC / SSO settings", page: "platform:rbac-sso", keywords: "sso oidc google" },
    { label: "Agent mTLS", desc: "Agent certificates, CA rotation", page: "platform-v9#mtls", keywords: "mtls certificate agent" },
    { label: "AI Assistant", desc: "Chat with your own AI provider", page: "platform:ai-cloud", keywords: "ai chat assistant" },
    { label: "AI Provider Settings", desc: "Your API key, stored server-side", page: "platform:ai-cloud", keywords: "ai key openai provider" },
    { label: "Settings", desc: "Password, panel domain, PHP, logs", page: "settings:general" },
    { label: "Change Password", desc: "Your panel password", page: "settings:general", keywords: "password account" },
    { label: "Light / Dark Theme", desc: "Light is the default — tap to switch", action: "theme", keywords: "theme dark light mode appearance" },
  ]},
];

const TILE_SECTION_KEY: Record<string, string> = {
  "domains-websites": "tiles.domainsWebsites", "email-ftp": "tiles.emailFtp",
  "files-data": "tiles.filesData", "apps-php": "tiles.appsPhp",
  "docker-monitor": "tiles.dockerMonitor", security: "tiles.security",
  business: "tiles.business", "server-settings": "tiles.serverSettings",
};

export function DashboardTiles({ go, dark, toggleTheme }: {
  go: (page: string) => void; dark: boolean; toggleTheme: () => void;
}) {
  const { t: tr, formatNumber } = useI18n();
  const [query, setQuery] = useState("");
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  const q = query.trim().toLowerCase();
  const sections = useMemo(() => TILE_SECTIONS.map((s) => ({
    ...s,
    tiles: q
      ? s.tiles.filter((t) => `${t.label} ${t.desc} ${t.keywords ?? ""} ${s.title}`.toLowerCase().includes(q))
      : s.tiles,
  })).filter((s) => s.tiles.length > 0), [q]);
  const total = TILE_SECTIONS.reduce((n, s) => n + s.tiles.length, 0);
  const shown = sections.reduce((n, s) => n + s.tiles.length, 0);

  // rc16 dashboard (Salman): exactly 7 tiles per row on desktop (lg+,
  // incl. 1024px laptops), 4 / 3 / 2 on smaller screens. No left category label column —
  // all categories inside ONE box, each separated by a thin divider
  // line with a small category title on the line, tiles full width.
  return (
    <section aria-label={tr("common.allFeatures")}>
      <div className="flex flex-wrap items-center gap-2.5">
        <div className="flex items-baseline gap-2">
          <h2 className="text-[16px] font-extrabold tracking-tight">{tr("common.allFeatures")}</h2>
          <span className="text-[12px] font-semibold text-slate-400">
            {q ? `${formatNumber(shown)} / ${formatNumber(total)} “${query.trim()}”` : `${formatNumber(total)} ${tr("common.features")} · ${formatNumber(TILE_SECTIONS.length)} ${tr("common.categories")}`}
          </span>
        </div>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <input value={query} onChange={(e) => setQuery(e.target.value)} type="search"
            placeholder={tr("common.searchFeatures")} aria-label={tr("common.searchFeatures")}
            className="w-[250px] max-w-full rounded-[10px] bg-white px-3.5 py-2 text-[13px] ring-1 ring-slate-900/10 outline-none placeholder:text-slate-400 focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:ring-white/15 dark:text-slate-100" />
          <button className={btnGhost} onClick={() => setCollapsed({})}>{tr("common.expandAll")}</button>
          <button className={btnGhost} onClick={() => setCollapsed(Object.fromEntries(TILE_SECTIONS.map((s) => [s.id, true])))}>{tr("common.collapseAll")}</button>
        </div>
      </div>

      {sections.length === 0 ? (
        <div className={`${card} mt-3 p-8 text-center`}>
          <p className="text-[14px] font-semibold">{tr("common.noResults")} “{query.trim()}”</p>
          <p className={`mt-1 ${noteCls}`}>Try a shorter word, like “mail”, “ssl” or “backup”.</p>
          <button className={`${btnGhost} mt-4`} onClick={() => setQuery("")}>{tr("common.clearSearch")}</button>
        </div>
      ) : (
        <div className={`${card} mt-3 overflow-hidden`}>
          {sections.map((s, si) => {
            const open = q ? true : !collapsed[s.id];
            return (
              <section key={s.id} className={si > 0 ? "" : ""}>
                {/* rc16 (Salman): no left category column wasting space.
                    All categories live in ONE box; each category is
                    separated by a thin line (chikon dag) with a small
                    category title sitting on the line. */}
                <div className={`flex items-center gap-3 px-4 ${si === 0 ? "pt-3" : "pt-2.5"}`}>
                  <button className="flex min-w-0 shrink items-center gap-2 rounded-full py-0.5 pr-1 text-left transition hover:opacity-80 focus:outline-none focus:ring-2 focus:ring-mint-500"
                    aria-expanded={open}
                    onClick={() => setCollapsed((c) => ({ ...c, [s.id]: open }))}>
                    <StockIcon slug={SECTION_ICON[s.id] ?? "gear"} size={18} />
                    <span className="truncate text-[11.5px] font-extrabold uppercase leading-none tracking-[0.08em] text-slate-500 dark:text-slate-400">{TILE_SECTION_KEY[s.id] ? tr(TILE_SECTION_KEY[s.id]) : s.title}</span>
                    <span className="hidden whitespace-nowrap text-[10.5px] font-semibold sm:inline text-slate-400 dark:text-slate-500">{formatNumber(s.tiles.length)} {tr("common.features")}</span>
                    <span className={`text-[12px] leading-none text-slate-400 transition-transform ${open ? "" : "-rotate-90"}`} aria-hidden>▾</span>
                  </button>
                  <span className="h-px min-w-0 flex-1 bg-slate-900/10 dark:bg-white/10" aria-hidden />
                </div>
                {open && (
                  <div className="grid min-w-0 grid-cols-2 gap-1 px-3 pb-2 pt-1 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-7 xl:py-2">
                    {s.tiles.map((t) => (
                      <button key={`${s.id}-${t.label}`} title={`${t.label} — ${t.desc}`}
                        onClick={() => (t.action === "theme" ? toggleTheme() : t.page && go(t.page))}
                        className="group flex flex-col items-center gap-1 rounded-xl px-1.5 py-2.5 text-center ring-1 ring-transparent transition duration-150 hover:-translate-y-0.5 hover:bg-sand-100 hover:shadow-[0_8px_20px_-12px_rgba(16,24,40,.35)] hover:ring-slate-900/[.06] focus:outline-none focus:ring-2 focus:ring-mint-500 dark:hover:bg-white/[.05] dark:hover:ring-white/10">
                        <span className="relative grid h-[42px] w-[42px] place-items-center transition-transform duration-150 group-hover:-translate-y-0.5 group-hover:scale-[1.05]">
                          <StockIcon slug={TILE_ICON[`${s.id}:${t.label}`] ?? SECTION_ICON[s.id] ?? "gear"} size={40} />
                          {(t.label.startsWith("Add ") || t.label.startsWith("Create ")) && (
                            <em className="absolute -bottom-0.5 -right-0.5 grid h-[16px] w-[16px] place-items-center rounded-full border-2 border-white bg-green-500 text-[11px] font-extrabold not-italic leading-none text-white shadow dark:border-[#121c2e]" aria-hidden>+</em>
                          )}
                        </span>
                        <span className="line-clamp-2 min-h-[26px] w-full text-[11.5px] font-bold leading-[1.15] group-hover:text-pine-700 dark:group-hover:text-mint-400">
                          {t.action === "theme" ? (dark ? `☀ ${tr("common.light")}` : `☾ ${tr("common.dark")}`) : t.label}
                        </span>
                      </button>
                    ))}
                  </div>
                )}
              </section>
            );
          })}
        </div>
      )}
    </section>
  );
}

/* ===================================================================== */
/* 2. Service Monitor                                                    */
/* ===================================================================== */

const RANGES = [
  { id: "1h", label: "Last 1 hour", hours: 1 },
  { id: "6h", label: "Last 6 hours", hours: 6 },
  { id: "12h", label: "Last 12 hours", hours: 12 },
  { id: "24h", label: "Last 24 hours", hours: 24 },
] as const;

/** Deterministic demo history (demo mode only, always labelled). */
function demoHistory(): MetricsSample[] {
  const now = Date.now();
  return Array.from({ length: 96 }, (_, i) => {
    const t = i / 95;
    return {
      at: new Date(now - (95 - i) * 15 * 60_000).toISOString(),
      cpu: Math.round(22 + 16 * Math.sin(t * 9) + 8 * Math.sin(t * 23)),
      memory: Math.round(44 + 7 * Math.sin(t * 5 + 1)),
      disk: 38,
      load1: Number((0.4 + 0.25 * Math.abs(Math.sin(t * 9))).toFixed(2)),
    };
  });
}

function AreaChart({ series, height = 210 }: {
  series: { label: string; color: string; values: number[] }[]; height?: number;
}) {
  const W = 720, H = height, PAD = 12, TOP = 14;
  const max = Math.max(10, ...series.flatMap((s) => s.values)) * 1.12;
  const pts = (values: number[]) => values.map((v, i) => {
    const x = PAD + (values.length < 2 ? 0 : (i / (values.length - 1)) * (W - PAD * 2));
    const y = H - PAD - (Math.min(max, Math.max(0, v)) / max) * (H - PAD - TOP);
    return [x, y] as const;
  });
  // Smooth (Catmull-Rom -> cubic Bezier) like the screenshot traffic chart.
  const smooth = (p: readonly (readonly [number, number])[]) => p.map(([x, y], i) => {
    if (i === 0) return `M${x.toFixed(1)},${y.toFixed(1)}`;
    const [px, py] = p[i - 1];
    const [nx, ny] = p[Math.min(p.length - 1, i + 1)];
    const [ppx, ppy] = p[Math.max(0, i - 2)];
    const c1x = px + (x - ppx) / 6, c1y = py + (y - ppy) / 6;
    const c2x = x - (nx - px) / 6, c2y = y - (ny - py) / 6;
    return `C${c1x.toFixed(1)},${c1y.toFixed(1)} ${c2x.toFixed(1)},${c2y.toFixed(1)} ${x.toFixed(1)},${y.toFixed(1)}`;
  }).join(" ");
  return (
    <svg viewBox={`0 0 ${W} ${H}`} className="w-full" role="img"
      aria-label={series.map((s) => s.label).join(", ") + " chart"}>
      <defs>
        {series.map((s) => (
          <linearGradient key={s.label} id={`ag-${s.label.replace(/[^a-z0-9]/gi, "")}`} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={s.color} stopOpacity="0.28" />
            <stop offset="100%" stopColor={s.color} stopOpacity="0.02" />
          </linearGradient>
        ))}
      </defs>
      {[0, 0.25, 0.5, 0.75, 1].map((g) => (
        <line key={g} x1={PAD} x2={W - PAD} y1={H - PAD - g * (H - PAD - TOP)} y2={H - PAD - g * (H - PAD - TOP)}
          stroke="currentColor" strokeOpacity="0.14" strokeDasharray={g === 0 ? "" : "4 5"} />
      ))}
      {series.map((s) => {
        const p = pts(s.values);
        if (p.length < 2) return null;
        const line = smooth(p);
        const area = `${line} L${p[p.length - 1][0].toFixed(1)},${H - PAD} L${p[0][0].toFixed(1)},${H - PAD} Z`;
        const [lx, ly] = p[p.length - 1];
        return (
          <g key={s.label}>
            <path d={area} fill={`url(#ag-${s.label.replace(/[^a-z0-9]/gi, "")})`} />
            <path d={line} fill="none" stroke={s.color} strokeWidth="2.5" strokeLinecap="round" />
            <circle cx={lx} cy={ly} r="4" fill={s.color} stroke="var(--dp-card, #fff)" strokeWidth="2" />
          </g>
        );
      })}
    </svg>
  );
}

function Sparkline({ values, color }: { values: number[]; color: string }) {
  if (values.length < 2) return <div className="h-[36px] text-[11px] text-slate-400">No history yet</div>;
  const W = 220, H = 36, max = Math.max(10, ...values);
  const line = values.map((v, i) => {
    const x = (i / (values.length - 1)) * W;
    const y = H - 3 - (Math.min(max, Math.max(0, v)) / max) * (H - 6);
    return `${i === 0 ? "M" : "L"}${x.toFixed(1)},${y.toFixed(1)}`;
  }).join(" ");
  return (
    <svg viewBox={`0 0 ${W} ${H}`} className="h-[36px] w-full" role="img" aria-label="History sparkline">
      <path d={`${line} L${W},${H} L0,${H} Z`} fill={color} fillOpacity="0.14" />
      <path d={line} fill="none" stroke={color} strokeWidth="1.8" />
    </svg>
  );
}

function Donut({ parts }: { parts: { label: string; value: number; color: string }[] }) {
  const total = parts.reduce((n, p) => n + p.value, 0);
  const R = 62, C = 2 * Math.PI * R;
  let offset = 0;
  const compact = total >= 1_000_000 ? `${(total / 1_000_000).toFixed(1)}M`
    : total >= 10_000 ? `${Math.round(total / 1000)}k` : total.toLocaleString();
  return (
    <div>
      <div className="donut-wrap">
        <svg viewBox="0 0 160 160" className="h-[170px] w-[170px]" role="img" aria-label="Request distribution donut">
          <circle cx="80" cy="80" r={R} fill="none" stroke="currentColor" strokeOpacity="0.1" strokeWidth="17" />
          {total > 0 && parts.map((p) => {
            const frac = p.value / total;
            const el = (
              <circle key={p.label} cx="80" cy="80" r={R} fill="none" stroke={p.color} strokeWidth="17"
                strokeDasharray={`${Math.max(0, frac * C - 2)} ${C}`} strokeDashoffset={-offset * C}
                transform="rotate(-90 80 80)" />
            );
            offset += frac;
            return el;
          })}
          <text x="80" y="82" textAnchor="middle" className="fill-current text-[27px] font-extrabold">
            {total > 0 ? compact : "—"}
          </text>
          <text x="80" y="102" textAnchor="middle" className="fill-current text-[12px] opacity-60">total</text>
        </svg>
      </div>
      <ul className="donut-legend">
        {parts.map((p) => (
          <li key={p.label}>
            <i style={{ background: p.color }} />
            <span>{p.label}</span>
            <b>{total > 0 ? `${Math.round((p.value / total) * 100)}% · ${p.value.toLocaleString()}` : "no data"}</b>
          </li>
        ))}
      </ul>
    </div>
  );
}

function MonitorCard({ label, value, unit, sub, percent, color, unavailable }: {
  label: string; value: string; unit?: string; sub: string;
  percent?: number; color: string; unavailable?: boolean;
}) {
  const v = percent === undefined ? undefined : Math.min(100, Math.max(0, percent));
  return (
    <section className="mon-card" style={{ borderColor: color }} aria-label={label}>
      <small>{label}{unavailable ? <span className="ext-badge">not reported</span> : <span aria-hidden>◈</span>}</small>
      <strong>{value}{unit && <span style={{ color }}> {unit}</span>}</strong>
      <div className="mon-bar"><i style={{ width: `${v ?? 0}%`, background: color }} /></div>
      <p>{sub}</p>
    </section>
  );
}

// Screenshot runtime cards: dashed coloured border + real product logo.
const RUNTIMES = [
  { id: "mysql", label: "MySQL", match: ["mariadb", "mysql"], color: "#0891b2", spark: "#0891b2", logo: "mysql" },
  { id: "php", label: "PHP-FPM", match: ["php"], color: "#7c3aed", spark: "#a78bfa", logo: "php" },
  { id: "node", label: "Node.js", match: ["node"], color: "#16a34a", spark: "#4ade80", logo: "nodejs" },
  { id: "python", label: "Python", match: ["python", "gunicorn", "uvicorn"], color: "#b45309", spark: "#fbbf24", logo: "python" },
] as const;

export function ServiceMonitorPage({ demo, servers }: { demo: boolean; servers: Server[] }) {
  const [metrics, setMetrics] = useState<SystemMetrics | null>(demo ? demoMetrics : null);
  const [services, setServices] = useState<ServiceInfo[]>(demo ? demoServices : []);
  const [history, setHistory] = useState<MetricsSample[]>(demo ? demoHistory() : []);
  const [range, setRange] = useState<(typeof RANGES)[number]["id"]>("24h");
  const [loading, setLoading] = useState(!demo);
  const [updatedAt, setUpdatedAt] = useState<Date | null>(demo ? new Date() : null);
  const [msg, setMsg] = useState<Msg>(null);

  const load = useCallback(async () => {
    setLoading(true);
    const [m, s, h] = await Promise.allSettled([api.systemMetrics(), api.systemServices(), api.metricsHistory()]);
    if (m.status === "fulfilled") setMetrics(m.value.data);
    if (s.status === "fulfilled") setServices(s.value.data ?? []);
    if (h.status === "fulfilled") setHistory(h.value.data ?? []);
    const failed = [m, s, h].find((r) => r.status === "rejected") as PromiseRejectedResult | undefined;
    setMsg(failed ? { kind: "err", text: `Some monitor data is unavailable: ${errText(failed.reason)}` } : null);
    setUpdatedAt(new Date());
    setLoading(false);
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);

  const rangeHours = RANGES.find((r) => r.id === range)?.hours ?? 24;
  const samples = useMemo(() => {
    const cutoff = Date.now() - rangeHours * 3600_000;
    const inRange = history.filter((s) => {
      const t = Date.parse(s.at);
      return Number.isNaN(t) || t >= cutoff;
    });
    return inRange.length >= 2 ? inRange : history;
  }, [history, rangeHours]);

  const server = servers[0];
  const online = demo || !!metrics || server?.status?.toLowerCase() === "online";
  const serverName = metrics?.hostname || server?.hostname || server?.name || "This server";

  // Optional fields a newer backend may send; absent on rc1/rc2 API.
  const netIn = pickNum(metrics, ["network_in_mbps", "net_in_mbps", "network_rx_mbps", "rx_mbps"]);
  const netOut = pickNum(metrics, ["network_out_mbps", "net_out_mbps", "network_tx_mbps", "tx_mbps"]);
  const diskIo = pickNum(metrics, ["disk_io_mbps", "disk_read_mbps", "io_mbps"]);
  const reqParts = [
    { label: "2xx Success", color: "#22c55e", value: pickNum(metrics, ["requests_2xx", "http_2xx"]) ?? (demo ? 18420 : 0) },
    { label: "3xx Redirect", color: "#3b82f6", value: pickNum(metrics, ["requests_3xx", "http_3xx"]) ?? (demo ? 2130 : 0) },
    { label: "4xx Error", color: "#eab308", value: pickNum(metrics, ["requests_4xx", "http_4xx"]) ?? (demo ? 640 : 0) },
    { label: "5xx Error", color: "#ef4444", value: pickNum(metrics, ["requests_5xx", "http_5xx"]) ?? (demo ? 38 : 0) },
  ];
  const hasRequests = reqParts.some((p) => p.value > 0);
  const trafficIn = samples.map((s) => pickNum(s, ["network_in_mbps", "net_in_mbps", "rx_mbps"]) ?? NaN);
  const hasTraffic = trafficIn.some((v) => Number.isFinite(v));

  // Screenshot layout in BOTH themes: light/day by default; dark (near-black
  // dashed cards) only when the user has selected Dark — see index.css.
  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: "Demo mode — the API is offline, so every number on this page is sample data. On a real install these are your server's live numbers." }} />}
      <div className="darkpage">
        <div className="dp-head">
          <span className="srv">
            <b>{serverName}</b>
            {metrics ? <> · {metrics.os} · {metrics.ip}</> : null}
            {" · "}<span className={online ? "online-dot" : "offline-dot"} aria-hidden />
            <span style={{ color: online ? "#16a34a" : "#dc2626", fontWeight: 800 }}>{online ? "online" : "status unknown"}</span>
            {metrics ? <> · up {fmtUptime(metrics.uptime_seconds)}</> : null}
            {updatedAt ? <> · updated {updatedAt.toLocaleTimeString()}</> : null}
          </span>
          <span className="ml-auto flex flex-wrap items-center gap-2">
            {demo && <Badge tone="amber">Demo data — sample numbers</Badge>}
            <label className="sr-only" htmlFor="monitor-range">Time range</label>
            <select id="monitor-range" value={range} onChange={(e) => setRange(e.target.value as typeof range)}>
              {RANGES.map((r) => <option key={r.id} value={r.id}>{r.label}</option>)}
            </select>
            <button className="dp-refresh" disabled={loading || demo} onClick={() => void load()}>
              {loading ? "Refreshing…" : "↻ Refresh"}
            </button>
          </span>
        </div>

        {metrics ? (
          <div className="mon-cards">
            <MonitorCard label="CPU avg" color="#0891b2" value={String(Math.round(metrics.cpu_percent))} unit="%"
              percent={metrics.cpu_percent}
              sub={`Load ${metrics.load1.toFixed(2)} / ${metrics.load5.toFixed(2)} / ${metrics.load15.toFixed(2)} (1/5/15m)`} />
            <MonitorCard label="Memory" color="#7c3aed"
              value={(metrics.memory_used_mb / 1024).toFixed(1)} unit="GB"
              percent={metrics.memory_percent}
              sub={`${(metrics.memory_used_mb / 1024).toFixed(1)} / ${(metrics.memory_total_mb / 1024).toFixed(1)} GB · ${Math.round(metrics.memory_percent)}%`} />
            <MonitorCard label="Disk I/O" color="#ea580c" percent={metrics.disk_percent}
              value={diskIo !== undefined ? diskIo.toFixed(0) : String(Math.round(metrics.disk_percent))}
              unit={diskIo !== undefined ? "MB/s" : "% used"}
              sub={diskIo !== undefined
                ? `${metrics.disk_used_gb.toFixed(0)} / ${metrics.disk_total_gb.toFixed(0)} GB`
                : `${metrics.disk_used_gb.toFixed(0)} / ${metrics.disk_total_gb.toFixed(0)} GB · I/O rate not reported by the API`} />
            {netIn !== undefined || netOut !== undefined || demo ? (
              <MonitorCard label="Network" color="#16a34a"
                value={(netIn ?? (demo ? 12.4 : 0)).toFixed(1)} unit="Mb/s in"
                percent={Math.min(100, (netIn ?? (demo ? 12.4 : 0)) * 2)}
                sub={`↑ ${(netOut ?? (demo ? 8.1 : 0)).toFixed(1)} Mb/s out${demo ? " · demo sample" : ""}`} />
            ) : (
              <MonitorCard label="Network" color="#16a34a" value="—" unavailable
                sub="Throughput is not reported by the panel API yet." />
            )}
          </div>
        ) : (
          <section className="mon-panel text-center text-[14px]">
            {loading ? "Loading metrics…" : "Metrics unavailable — see the error above, then Refresh."}
          </section>
        )}

        <div className="mon-grid">
          <section className="mon-panel">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div>
                <h3>Traffic Overview</h3>
                <p className="sub">{demo || hasTraffic ? "Network throughput" : "CPU / memory history"} · {RANGES.find((r) => r.id === range)?.label} · {samples.length} samples{demo ? " · demo" : ""}</p>
              </div>
              <div className="legend-d">
                {demo || hasTraffic ? (<>
                  <span><i style={{ background: "#06b6d4" }} />Inbound</span>
                  <span><i style={{ background: "#6366f1" }} />Outbound</span>
                </>) : (<>
                  <span><i style={{ background: "#06b6d4" }} />CPU %</span>
                  <span><i style={{ background: "#6366f1" }} />Memory %</span>
                </>)}
              </div>
            </div>
            {samples.length >= 2 ? (
              <>
                <div style={{ color: "var(--dp-muted)" }}>
                  {demo || hasTraffic ? (
                    <AreaChart series={[
                      { label: "Inbound Mb/s", color: "#06b6d4", values: demo ? samples.map((s) => 6 + s.cpu / 4) : trafficIn.map((v) => (Number.isFinite(v) ? v : 0)) },
                      { label: "Outbound Mb/s", color: "#6366f1", values: demo ? samples.map((s) => 4 + s.memory / 7) : samples.map((s) => pickNum(s, ["network_out_mbps", "net_out_mbps", "tx_mbps"]) ?? 0) },
                    ]} />
                  ) : (
                    <AreaChart series={[
                      { label: "CPU %", color: "#06b6d4", values: samples.map((s) => s.cpu) },
                      { label: "Memory %", color: "#6366f1", values: samples.map((s) => s.memory) },
                    ]} />
                  )}
                </div>
                {!(demo || hasTraffic) && (
                  <p className="sub" style={{ margin: "8px 0 0" }}>Network throughput is not reported by the API yet — showing real CPU/memory history instead.</p>
                )}
              </>
            ) : (
              <p className="sub">History is collecting — one sample per minute, kept 24 hours. Check back in a few minutes for the chart.</p>
            )}
          </section>

          <section className="mon-panel">
            <h3>Request Distribution</h3>
            <p className="sub">By response code{demo ? " · demo" : ""}</p>
            <Donut parts={reqParts} />
            {!hasRequests && (
              <p className="sub" style={{ margin: "10px 0 0" }}>HTTP status counts (2xx/3xx/4xx/5xx) are not reported by the panel API yet, so this stays empty instead of showing invented numbers.</p>
            )}
          </section>
        </div>

        <h3 className="runtime-title"><StockIcon slug="services-gears" size={26} /> Runtime &amp; Services</h3>
        <div className="runtime-grid">
          {RUNTIMES.map((rt) => {
            const svc = services.find((s) => rt.match.some((m) => `${s.name} ${s.label}`.toLowerCase().includes(m)));
            const running = svc && ["active", "running", "online"].includes(svc.status.toLowerCase());
            return (
              <article key={rt.id} className="rt-card" style={{ borderColor: rt.color }}>
                <div className="rt-top">
                  <StockIcon slug={rt.logo} size={42} />
                  <div className="min-w-0">
                    <b>{rt.label}</b>
                    <small>{svc ? svc.name : "not detected"}</small>
                  </div>
                  {svc
                    ? <span className="rt-active" style={running ? undefined : { color: "#d97706" }}>● {running ? "Active" : svc.status}</span>
                    : <span className="rt-active" style={{ color: "var(--dp-muted)" }}>not reported</span>}
                </div>
                <div className="rt-stats">
                  <div><small>Status</small><b>{svc ? svc.status : "—"}</b></div>
                  <div><small>Service</small><b title={svc?.name}>{svc ? svc.name : "—"}</b></div>
                </div>
                <Sparkline color={rt.spark} values={samples.map((s) => s.cpu)} />
                <p className="sub" style={{ margin: "8px 0 0", color: "var(--dp-muted)", fontSize: 12 }}>
                  {demo ? "Demo sparkline (system CPU sample)."
                    : svc ? "Sparkline: system CPU history — per-runtime usage is not reported by the API."
                    : "No matching service was returned by /system/services on this server."}
                </p>
              </article>
            );
          })}
        </div>

        <section className="mon-panel" style={{ marginTop: 14, padding: 0, overflow: "hidden" }}>
          <div style={{ padding: "16px 18px 4px" }}><h3>All services</h3></div>
          <ul style={{ listStyle: "none", margin: 0, padding: "0 18px" }}>
            {services.length ? services.map((s) => (
              <li key={s.name} className="flex flex-wrap items-center gap-2.5 py-3 text-[13.5px]"
                style={{ borderTop: "1px solid var(--dp-line)" }}>
                <StockIcon slug={productIcon(`${s.name} ${s.label}`, "services-gears")} size={24} />
                <span className="font-semibold">{s.label || s.name}</span>
                <span className="font-mono text-[12px]" style={{ color: "var(--dp-muted)" }}>{s.name}</span>
                <span className="ml-auto">
                  <span className={["active", "running", "online"].includes(s.status.toLowerCase()) ? "run-badge" : "ext-badge"}>● {s.status}</span>
                </span>
              </li>
            )) : (
              <li className="py-6 text-[13.5px]" style={{ color: "var(--dp-muted)" }}>
                {loading ? "Loading services…" : "No services returned by the API."}
              </li>
            )}
          </ul>
          <p className="sub" style={{ padding: "0 18px 16px", margin: 0 }}>Restart controls live on the Monitoring page. Restarting Nginx, PHP-FPM or MariaDB briefly interrupts websites.</p>
        </section>
      </div>
      <p className={noteCls}>{brand.name} Service Monitor reads /api/v1/system/metrics, /api/v1/system/services and /api/v1/monitoring/history. Light by default — dark only when you select it.</p>
    </div>
  );
}

/* ===================================================================== */
/* 3. Docker Compose stacks                                              */
/* ===================================================================== */

// The rc1/rc2 Docker API (GET /api/v1/docker) returns installed flag,
// containers (id/name/image/status/state/ports/managed), images, volumes.
// It does not yet return Compose projects or per-container stats/IPs.
// This page therefore:
//  - groups containers into stacks using compose labels/project fields
//    when the backend sends them, else the compose naming convention
//    (<project>-<service>-<n>), else "Standalone containers";
//  - shows CPU/memory/network/disk/IP per container only when the backend
//    reports them (defensive field picking), otherwise "—";
//  - tries GET /api/v1/docker/stacks and the create/from-git POSTs, and
//    reports the backend's exact error if it does not support them yet —
//    the single-container create form below (existing Docker page) and
//    Developer → Deploy from Git always work.
type RawContainer = DockerContainer & Record<string, unknown>;
interface StackGroup { name: string; source: "compose" | "grouped" | "standalone"; containers: RawContainer[] }

const DEMO_STACKS: RawContainer[] = [
  { id: "demo00000001", name: "shop-web-1", image: "nginx:alpine", status: "Up 3 days", state: "running", ports: "8081:80", managed: true,
    compose_project: "shop", cpu_percent: 6, memory_mb: 84, network: "shop_default · 172.20.0.3", disk_mb: 142 },
  { id: "demo00000002", name: "shop-api-1", image: "node:22-alpine", status: "Up 3 days", state: "running", ports: "3001:3000", managed: true,
    compose_project: "shop", cpu_percent: 14, memory_mb: 210, network: "shop_default · 172.20.0.4", disk_mb: 388 },
  { id: "demo00000003", name: "shop-db-1", image: "mariadb:11", status: "Up 3 days", state: "running", ports: "3307:3306", managed: true,
    compose_project: "shop", cpu_percent: 9, memory_mb: 512, network: "shop_default · 172.20.0.2", disk_mb: 1240 },
  { id: "demo00000004", name: "blog-wordpress-1", image: "wordpress:6", status: "Exited (0) 2 hours ago", state: "exited", ports: "8082:80", managed: true,
    compose_project: "blog", cpu_percent: 0, memory_mb: 0, network: "blog_default · —", disk_mb: 640 },
  { id: "demo00000005", name: "redis-cache", image: "redis:7-alpine", status: "Up 5 days", state: "running", ports: "6379:6379", managed: false,
    cpu_percent: 2, memory_mb: 46, network: "bridge · 172.17.0.2", disk_mb: 58 },
];

function stackNameOf(c: RawContainer): { name: string; source: StackGroup["source"] } {
  const labels = (c.labels && typeof c.labels === "object") ? c.labels as Record<string, unknown> : {};
  const project = pickStr(c, ["compose_project", "project", "stack", "stack_name"])
    || String(labels["com.docker.compose.project"] ?? "");
  if (project) return { name: project, source: "compose" };
  const m = /^([a-z0-9][a-z0-9_-]*?)[-_][a-z0-9][a-z0-9_-]*[-_]\d+$/i.exec(c.name);
  if (m) return { name: m[1], source: "grouped" };
  return { name: "Standalone containers", source: "standalone" };
}

function groupStacks(containers: RawContainer[]): StackGroup[] {
  const map = new Map<string, StackGroup>();
  for (const c of containers) {
    const { name, source } = stackNameOf(c);
    const key = name.toLowerCase();
    const group = map.get(key) ?? { name, source, containers: [] };
    if (source === "compose") group.source = "compose";
    group.containers.push(c);
    map.set(key, group);
  }
  return [...map.values()].sort((a, b) =>
    (a.source === "standalone" ? 1 : 0) - (b.source === "standalone" ? 1 : 0)
    || a.name.localeCompare(b.name));
}

function statText(c: RawContainer, keys: string[], suffix: string): string {
  const v = pickNum(c, keys);
  if (v !== undefined) return `${Number.isInteger(v) ? v : v.toFixed(1)}${suffix}`;
  const s = pickStr(c, keys);
  return s || "—";
}

export function DockerStacksPage({ demo, go }: { demo: boolean; go: (page: string) => void }) {
  const [installed, setInstalled] = useState<boolean | null>(demo ? true : null);
  const [installError, setInstallError] = useState("");
  const [containers, setContainers] = useState<RawContainer[]>(demo ? DEMO_STACKS : []);
  const [stacksSupported, setStacksSupported] = useState<boolean | null>(null);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<"all" | "running" | "stopped" | "managed">("all");
  const [openStacks, setOpenStacks] = useState<Record<string, boolean>>({});
  const [logs, setLogs] = useState("");
  const [busy, setBusy] = useState("");
  const [msg, setMsg] = useState<Msg>(null);
  const [createMode, setCreateMode] = useState<null | "compose" | "git">(null);
  const [form, setForm] = useState({ name: "", compose: "services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"8081:80\"\n", gitUrl: "", branch: "main", composePath: "docker-compose.yml" });

  const load = useCallback(async () => {
    try {
      const status = (await api.docker()).data;
      setInstalled(status.installed);
      setInstallError(status.error || status.hint || "");
      let list: RawContainer[] = (status.containers ?? []) as RawContainer[];
      // Merge stack/stats data if a newer backend provides it.
      try {
        const res = await apiRequest<{ data?: unknown }>("/api/v1/docker/stacks");
        setStacksSupported(true);
        const raw = res.data as Record<string, unknown> | unknown[] | undefined;
        const stacks = (Array.isArray(raw) ? raw : (raw?.stacks as unknown[] | undefined)) ?? [];
        const extra = new Map<string, Record<string, unknown>>();
        for (const st of stacks) {
          if (!st || typeof st !== "object") continue;
          const srec = st as Record<string, unknown>;
          const sname = pickStr(srec, ["name", "project", "stack"]);
          const scontainers = (srec.containers as unknown[] | undefined) ?? [];
          for (const sc of scontainers) {
            if (!sc || typeof sc !== "object") continue;
            const crec = sc as Record<string, unknown>;
            const key = pickStr(crec, ["name", "id"]);
            if (key) extra.set(key, { ...crec, compose_project: pickStr(crec, ["compose_project", "project"]) || sname });
          }
        }
        if (extra.size) {
          list = list.map((c) => ({ ...c, ...(extra.get(c.name) ?? extra.get(c.id) ?? {}) }));
          const known = new Set(list.map((c) => c.name));
          for (const [key, crec] of extra) {
            if (!known.has(key) && crec.name) {
              list.push({
                id: pickStr(crec, ["id"]) || key, name: String(crec.name),
                image: pickStr(crec, ["image"]), status: pickStr(crec, ["status", "state"]),
                state: pickStr(crec, ["state", "status"]), ports: pickStr(crec, ["ports"]),
                managed: true, ...crec,
              } as RawContainer);
            }
          }
        }
      } catch {
        setStacksSupported(false); // older backend: group by name, honestly
      }
      setContainers(list);
    } catch (e) {
      setMsg({ kind: "err", text: errText(e) });
      setInstalled(null);
    }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);

  async function run(key: string, fn: () => Promise<{ message?: string }>, okText: string): Promise<boolean> {
    if (demo) { setMsg(DEMO_MSG); return false; }
    setBusy(key); setMsg(null);
    try {
      const res = await fn();
      setMsg({ kind: "ok", text: res.message || okText });
      return true;
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); return false; }
    finally { setBusy(""); }
  }

  async function submitCreate(e: FormEvent) {
    e.preventDefault();
    if (demo) { setMsg(DEMO_MSG); return; }
    setBusy("create-stack"); setMsg(null);
    try {
      const res = createMode === "git"
        ? await apiRequest<{ message?: string }>("/api/v1/docker/stacks/from-git", "POST", {
            name: form.name, git_url: form.gitUrl, repository_url: form.gitUrl, repo_url: form.gitUrl,
            branch: form.branch, compose_path: form.composePath,
          }).catch(() => apiRequest<{ message?: string }>("/api/v1/docker/stacks", "POST", {
            name: form.name, git_url: form.gitUrl, repository_url: form.gitUrl,
            branch: form.branch, compose_path: form.composePath,
          }))
        : await apiRequest<{ message?: string }>("/api/v1/docker/stacks", "POST", {
            name: form.name, compose_yaml: form.compose, compose: form.compose, yaml: form.compose,
          });
      setMsg({ kind: "ok", text: res.message || "Stack created." });
      setCreateMode(null);
      await load();
    } catch (err) {
      setMsg({
        kind: "err",
        text: `This backend does not support creating Compose stacks from the panel yet (${errText(err)}). `
          + "You can still create a single container below, or deploy an app from Git on the Developer page.",
      });
    } finally { setBusy(""); }
  }

  const q = query.trim().toLowerCase();
  const visible = containers.filter((c) => {
    if (filter === "running" && c.state !== "running") return false;
    if (filter === "stopped" && c.state === "running") return false;
    if (filter === "managed" && !c.managed) return false;
    if (q && !`${c.name} ${c.image} ${stackNameOf(c).name} ${c.ports}`.toLowerCase().includes(q)) return false;
    return true;
  });
  const stacks = groupStacks(visible);
  const runningTotal = containers.filter((c) => c.state === "running").length;
  const stackCount = groupStacks(containers).filter((x) => x.source !== "standalone").length;
  const sumStat = (list: RawContainer[], keys: string[], suffix: string): string => {
    let total = 0, seen = false;
    for (const c of list) { const v = pickNum(c, keys); if (v !== undefined) { total += v; seen = true; } }
    return seen ? `${Number.isInteger(total) ? total : total.toFixed(1)}${suffix}` : "—";
  };
  const netStat = (list: RawContainer[]): string => {
    const nets = new Set(list.map((c) => (pickStr(c, ["network", "networks"]) || "").split("·")[0].trim()).filter(Boolean));
    return nets.size ? String(nets.size) : "—";
  };

  // Screenshot layout in BOTH themes: light/day by default; dark only when
  // the user has selected Dark — see index.css (.darkpage).
  return (
    <div className="space-y-4">
      <DockerCatalog demo={demo} onInstalled={async () => { await load(); }} />
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: "Demo mode — sample stacks and stats. On a real install this reads your server's Docker (installer flag --with-docker)." }} />}
      <div className="darkpage">
        <div className="cmp-meta">
          <span><b>● local</b></span>
          <span>{installed ? `${stackCount} stack(s)` : "Docker status unknown"}</span>
          <span>{containers.length} container(s)</span>
          <span>{runningTotal} running</span>
          <span className="cmp-live">● {demo ? "Demo" : installed ? "Live" : "—"}</span>
          {stacksSupported === false && <span>Grouped by container name — no /docker/stacks endpoint yet</span>}
        </div>
        <div className="cmp-tools">
          <StockIcon slug="docker" size={30} />
          <h3>Compose stacks</h3>
          <span className="cmp-count">{stacks.length}</span>
          <button className="dp-ghost" onClick={() => setOpenStacks(Object.fromEntries(stacks.map((x) => [x.name, false])))}>Collapse</button>
          <span className="ml-auto flex flex-wrap items-center gap-2">
            {demo && <Badge tone="amber">Demo data — sample stacks</Badge>}
            <input value={query} onChange={(e) => setQuery(e.target.value)} type="search"
              placeholder="Search stacks…" aria-label="Search stacks and containers" />
            <label className="sr-only" htmlFor="docker-filter">Filter containers</label>
            <select id="docker-filter" value={filter} onChange={(e) => setFilter(e.target.value as typeof filter)}>
              <option value="all">All statuses</option>
              <option value="running">Running</option>
              <option value="stopped">Stopped</option>
              <option value="managed">Panel-managed</option>
            </select>
            <button className="dp-ghost" disabled={demo} onClick={() => void load()}>↻ Refresh</button>
            <button className="dp-ghost" onClick={() => setCreateMode("git")}>From Git</button>
            <button className="dp-primary" onClick={() => setCreateMode("compose")}>+ Create</button>
          </span>
        </div>

        {installed === false && (
          <section className="mon-panel">
            <h3>Docker is not installed on this server</h3>
            {installError && <p className="sub">{installError}</p>}
            <pre className={`${preCls} mt-2`}>curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-docker</pre>
            <p className="sub" style={{ marginTop: 10 }}>Re-running the installer is an upgrade: your state, password, websites and mailboxes are preserved (with a backup). Then Refresh this page.</p>
          </section>
        )}
        {installed === null && !demo && (
          <section className="mon-panel text-center text-[14px]">
            {msg ? "Docker status unavailable — see the error above." : "Loading Docker status…"}
          </section>
        )}
        {installed && stacks.length === 0 && (
          <section className="mon-panel text-center">
            <p className="text-[14px] font-semibold">{containers.length ? "No containers match your search/filter." : "No containers yet."}</p>
            <p className="sub">{containers.length ? "Clear the search or choose “All statuses”." : "Create a stack above, or a single container in the section below."}</p>
          </section>
        )}

        {installed && stacks.length > 0 && (
          <>
            <div className="cmp-head" aria-hidden>
              <span>Name</span><span>Status</span><span className="hide-m">Source</span><span>Containers</span>
              <span>CPU</span><span>Memory</span><span className="hide-m">Net I/O</span><span className="hide-m">Disk I/O</span>
              <span className="hide-m">Networks</span><span className="hide-m">Volumes</span><span>Actions</span>
            </div>
            {stacks.map((stack) => {
              const running = stack.containers.filter((c) => c.state === "running").length;
              const open = openStacks[stack.name] !== false;
              const allRunning = running === stack.containers.length && running > 0;
              return (
                <section key={stack.name} className="cmp-stack">
                  <div className="cmp-row">
                    <button className="nm text-left" aria-expanded={open}
                      onClick={() => setOpenStacks((o) => ({ ...o, [stack.name]: !open }))}>
                      <span aria-hidden>{open ? "▾" : "▸"}</span>
                      <StockIcon slug="docker" size={22} />
                      <span className="truncate">{stack.name}</span>
                    </button>
                    <span><span className={allRunning ? "run-badge" : running > 0 ? "ext-badge" : "stop-badge"}>▷ {allRunning ? "running" : `${running}/${stack.containers.length} running`}</span></span>
                    <span className="hide-m"><span className="ext-badge">{stack.source === "compose" ? "Compose" : stack.source === "grouped" ? "Grouped" : "Standalone"}</span></span>
                    <span style={{ color: "#16a34a" }}>▷ {stack.containers.length}</span>
                    <span>{sumStat(stack.containers, ["cpu_percent", "cpu"], "%")}</span>
                    <span>{sumStat(stack.containers, ["memory_mb", "mem_mb", "memory"], " MB")}</span>
                    <span className="hide-m">{sumStat(stack.containers, ["network_mbps", "net_mbps"], " Mb/s")}</span>
                    <span className="hide-m">{sumStat(stack.containers, ["disk_mb", "size_mb", "disk"], " MB")}</span>
                    <span className="hide-m">{netStat(stack.containers)}</span>
                    <span className="hide-m">—</span>
                    <span className="flex gap-1">
                      {stack.source !== "standalone" && (["start", "stop", "restart"] as const).map((action) => (
                        <button key={action} className="dp-ghost" style={{ minHeight: 30, padding: "0 9px", fontSize: 12 }}
                          disabled={busy === `${stack.name}-${action}`} title={`${action} stack`}
                          onClick={async () => {
                            const ok = await run(`${stack.name}-${action}`,
                              () => apiRequest(`/api/v1/docker/stacks/${encodeURIComponent(stack.name)}/${action}`, "POST", {}),
                              `Stack ${action} requested.`);
                            if (ok) await load();
                            else if (!demo) setMsg((m) => m && { ...m, text: `${m.text} — stack-level actions need backend support; use the per-container buttons below.` });
                          }}>
                          {action === "start" ? "▷" : action === "stop" ? "■" : "↻"}
                        </button>
                      ))}
                    </span>
                  </div>
                  {open && (
                    <div className="cmp-containers">
                      {stack.containers.map((c) => {
                        const cpu = statText(c, ["cpu_percent", "cpu"], "%");
                        const mem = statText(c, ["memory_mb", "mem_mb", "memory"], " MB");
                        const net = pickStr(c, ["network", "networks", "ip", "ip_address", "container_ip"])
                          || statText(c, ["network_mbps", "net_mbps"], " Mb/s");
                        const disk = statText(c, ["disk_mb", "size_mb", "disk"], " MB");
                        const hasStats = [cpu, mem, net, disk].some((v) => v !== "—");
                        const bar = (v: string, max: number) => {
                          const n = parseFloat(v); return Number.isFinite(n) ? Math.min(100, Math.max(4, (n / max) * 100)) : 4;
                        };
                        const cols = ["#6366f1", "#22c55e", "#f59e0b", "#f97316"];
                        const bars = [bar(cpu, 100), bar(mem, 1024), bar(net, 50), bar(disk, 2048)];
                        const ports = (c.ports || "").split(",").map((p) => p.trim()).filter(Boolean);
                        return (
                          <article key={c.id + c.name} className="ct-card">
                            <div className="ct-top">
                              <StockIcon slug={productIcon(`${c.name} ${c.image}`, "docker")} size={26} />
                              <b title={c.name}>{c.name}</b>
                              <span className={c.state === "running" ? "run-badge" : "stop-badge"}>{c.state === "running" ? "running" : c.state || "stopped"}</span>
                            </div>
                            <div className="img">{c.image} · {c.id.slice(0, 12)}{c.managed ? ` · ${brand.name.toLowerCase()}` : ""}</div>
                            <div className="up">◷ {c.status || c.state}</div>
                            <div className="ct-metrics">
                              <span>CPU<b>{cpu}</b></span>
                              <span>Mem<b>{mem}</b></span>
                              <span>Net<b title={net}>{net}</b></span>
                              <span>Disk<b>{disk}</b></span>
                            </div>
                            <div className="ct-bars" aria-hidden>
                              {bars.map((b, bi) => <i key={bi}><em style={{ width: `${b}%`, background: cols[bi] }} /></i>)}
                            </div>
                            {(ports.length > 0 || net !== "—") && (
                              <div className="chips">
                                {ports.map((p) => <span key={p} className="chip-p">:{p.split(":")[0]}</span>)}
                                {net !== "—" && <span className="chip-ip">{net}</span>}
                              </div>
                            )}
                            {!hasStats && <p className="sub" style={{ color: "var(--dp-muted)", fontSize: 12, marginTop: 10 }}>Per-container stats/IP are not reported by the Docker API yet.</p>}
                            <div className="ct-actions">
                              {c.state === "running"
                                ? <button disabled={busy === c.name} onClick={async () => { if (await run(c.name, () => api.containerAction(c.name, "stop"), "Stopped.")) await load(); }}>■ Stop</button>
                                : <button disabled={busy === c.name} onClick={async () => { if (await run(c.name, () => api.containerAction(c.name, "start"), "Started.")) await load(); }}>▷ Start</button>}
                              <button disabled={busy === c.name} onClick={async () => { if (await run(c.name, () => api.containerAction(c.name, "restart"), "Restarted.")) await load(); }}>↻ Restart</button>
                              <button onClick={async () => {
                                if (demo) { setMsg(DEMO_MSG); return; }
                                try { setLogs((await api.containerLogs(c.name)).data.logs || "(no logs)"); }
                                catch (e) { setMsg({ kind: "err", text: errText(e) }); }
                              }}>▤ Logs</button>
                              <button className="danger" disabled={busy === c.name} onClick={async () => {
                                if (!window.confirm(`Remove container ${c.name}? Its writable layer is deleted (volumes stay).`)) return;
                                if (await run(c.name, () => api.containerAction(c.name, "remove"), "Removed.")) await load();
                              }}>Remove</button>
                            </div>
                          </article>
                        );
                      })}
                    </div>
                  )}
                </section>
              );
            })}
          </>
        )}
      </div>

      {logs && (
        <section>
          <div className="mb-2 flex items-center gap-2">
            <h3 className="text-[14px] font-bold">Container logs</h3>
            <button className={`${btnGhost} ml-auto`} onClick={() => setLogs("")}>Close logs</button>
          </div>
          <pre className={preCls}>{logs}</pre>
        </section>
      )}

      {createMode && (
        <div className="fixed inset-0 z-50 grid place-items-center bg-black/50 p-4" onClick={() => setCreateMode(null)}>
          <div className={`${card} max-h-[90vh] w-full max-w-[560px] overflow-y-auto p-6`} onClick={(e) => e.stopPropagation()}
            role="dialog" aria-label={createMode === "git" ? "Create stack from Git" : "Create Docker Compose stack"}>
            <div className="mb-1 flex items-start justify-between">
              <h3 className="text-[17px] font-bold tracking-tight">{createMode === "git" ? "Stack from Git" : "Create Compose stack"}</h3>
              <button onClick={() => setCreateMode(null)} aria-label="Close" className="text-slate-400 hover:text-slate-700 dark:hover:text-white">✕</button>
            </div>
            <p className={noteCls}>
              {createMode === "git"
                ? "Clone a repository containing a Compose file and start it as a stack."
                : "Paste a docker-compose.yml. Safety rules match single containers: no privileged mode, no host networking."}
              {stacksSupported === false && " Note: this backend has not confirmed stack-create support — if it refuses, the exact error is shown and nothing is created."}
            </p>
            <form onSubmit={submitCreate} className="mt-4 space-y-3">
              <label className="block"><span className={labelCls}>Stack name</span>
                <input required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })}
                  placeholder="my-stack" pattern="[a-zA-Z0-9][a-zA-Z0-9_-]*" className={inputCls} /></label>
              {createMode === "git" ? (
                <>
                  <label className="block"><span className={labelCls}>Repository URL</span>
                    <input required type="url" value={form.gitUrl} onChange={(e) => setForm({ ...form, gitUrl: e.target.value })}
                      placeholder="https://github.com/you/your-app.git" className={inputCls} /></label>
                  <div className="grid gap-3 sm:grid-cols-2">
                    <label><span className={labelCls}>Branch</span>
                      <input required value={form.branch} onChange={(e) => setForm({ ...form, branch: e.target.value })} className={inputCls} /></label>
                    <label><span className={labelCls}>Compose file path</span>
                      <input required value={form.composePath} onChange={(e) => setForm({ ...form, composePath: e.target.value })} className={`${inputCls} font-mono`} /></label>
                  </div>
                  <p className={noteCls}>Only want to deploy app code (no Compose)? Use <button type="button" className="font-semibold text-pine-700 underline dark:text-mint-400" onClick={() => go("developer")}>Developer → Deploy from Git</button>.</p>
                </>
              ) : (
                <label className="block"><span className={labelCls}>docker-compose.yml</span>
                  <textarea required rows={10} value={form.compose} onChange={(e) => setForm({ ...form, compose: e.target.value })}
                    className={`${inputCls} font-mono text-[12.5px]`} spellCheck={false} /></label>
              )}
              <div className="flex justify-end gap-2 pt-1">
                <button type="button" className={btnGhost} onClick={() => setCreateMode(null)}>Cancel</button>
                <button className={btnPrimary} disabled={busy === "create-stack"}>
                  {busy === "create-stack" ? "Creating…" : createMode === "git" ? "Clone + start stack" : "Create stack"}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}
