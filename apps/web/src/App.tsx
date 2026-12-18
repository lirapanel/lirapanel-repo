// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import {
  api, clearImpersonationStorage, demoBackups, demoCron,
  demoMe, demoMetrics, demoOverview, demoServers,
  demoUserDashboard, demoWebsites, getDemoRole, getStoredImpersonator, getToken,
  hasStoredAdminToken, isDemoMode, returnFromImpersonation, setDemoRole, setToken,
  type Account, type BackupResource, type CronJob,
  type Job, type Overview, type PanelRole, type Resource, type Server,
  type SystemMetrics, type UserDashboard, type Website,
} from "./api";
import { brand, currentPanelVersion, setRuntimePanelVersion } from "./config/brand";
import { AccountsPage, WordPressPage } from "./pages-v3";
import { FtpPage } from "./pages-v4";
import { RemoteServers, SupportPage } from "./pages-v5";
import { CacheBackupsPage, DeveloperPage, PluginsRemotePage } from "./pages-v6";
import { V7Page } from "./pages-v7";
import { V9Page } from "./pages-v9";
import { DashboardTiles, ServiceMonitorPage } from "./pages-rc2";
import { FileManagerPage } from "./pages-rc7";
import { AnnouncementsManager, UserDashboardPage } from "./pages-rc5";
import { FirstLoginSecurityPrompt, clearFirstLoginDismissals } from "./pages-rc6";
import { ErrorBoundary, PageShell, SearchInput, StatStrip } from "./ui";
import {
  ApplicationsSectionPage, DatabasesSectionPage,
  DnsSectionPage, DockerSectionPage, DomainsSectionPage, EmailSectionPage,
  MonitoringSectionPage, PhpManagerPage, PlatformSectionPage,
  SecuritySectionPage, SectionShell, SettingsSectionPage, WebsitesSectionPage,
  SUBMENUS, childrenFor, clearPendingCreatedSite, defaultChild, splitPage, type NavChild,
} from "./pages-rc8";
import { applyTheme, initialDark, persistTheme } from "./theme";
import {
  CommandPalette, CustomerInsights, DashboardPowerPanel,
  NotificationsBell, ShortcutsHelpModal,
} from "./pages-rc14";
import { DashboardRail, UserDashboardRail } from "./pages-rc15";
import { IpManagementPage } from "./pages-rc20";
import { PanelLogin, WebmailLogin } from "./pages-rc21";
import { NAV_ICON, StockIcon } from "./stock-icons";
import { LanguageSelector, useI18n } from "./i18n";

/* ---------- navigation ---------- */
interface NavItem { id: string; label: string; icon: string; group: string; blurb: string; children?: NavChild[] }
const NAV: NavItem[] = [
  { id: "overview", label: "Dashboard", icon: "◈", group: "Main", blurb: "All features, server health and recent jobs" },
  { id: "websites", label: "Websites", icon: "◎", group: "Main", blurb: "Sites, PHP, SSL, WordPress and backups" },
  { id: "files", label: "File Manager", icon: "▤", group: "Main", blurb: "Upload, edit, compress and organise files" },
  { id: "databases", label: "Databases", icon: "⛁", group: "Main", blurb: "MariaDB databases and users" },
  { id: "domains", label: "Domains", icon: "⬡", group: "Main", blurb: "Addon domains, subdomains, aliases, redirects" },
  { id: "email", label: "Email", icon: "✉", group: "Services", blurb: "Mailboxes, aliases, DKIM and mail queue" },
  { id: "dns", label: "DNS", icon: "⌘", group: "Services", blurb: "Zones, records and propagation checks" },
  { id: "ftp", label: "FTP", icon: "⇄", group: "Services", blurb: "FTP accounts jailed to a website" },
  { id: "applications", label: "Applications", icon: "⬢", group: "Services", blurb: "One-click app catalogue" },
  { id: "docker", label: "Docker", icon: "▦", group: "Server", blurb: "Catalog, stacks, containers, install progress" },
  { id: "developer", label: "Developer", icon: "</>", group: "Server", blurb: "Node, Python and Git-deployed apps" },
  { id: "backups", label: "Backups", icon: "⤓", group: "Server", blurb: "Create and restore website backups" },
  { id: "cache-backups", label: "Cache & Backups", icon: "◔", group: "Server", blurb: "Redis cache, schedules, S3 destinations" },
  { id: "cron", label: "Cron", icon: "◷", group: "Server", blurb: "Scheduled commands" },
  { id: "servers", label: "Servers", icon: "▦", group: "Server", blurb: "This VPS and registered remote servers" },
  { id: "monitoring", label: "Monitoring", icon: "∿", group: "Monitor", blurb: "Service monitor, history, alerts, uptime" },
  { id: "security", label: "Security", icon: "⛨", group: "Monitor", blurb: "2FA, Fail2ban, firewall and SSH keys" },
  { id: "users", label: "Customers", icon: "♟", group: "Business", blurb: "Customer accounts and hosting plans" },
  { id: "resellers", label: "Resellers", icon: "⬣", group: "Business", blurb: "Reseller accounts" },
  { id: "support", label: "Support", icon: "✚", group: "Business", blurb: "Support tickets and replies" },
  { id: "plugins-remote", label: "Plugins & Remote", icon: "⊕", group: "Platform", blurb: "Plugins and remote agent jobs" },
  { id: "api", label: "API & Branding", icon: "{ }", group: "Platform", blurb: "API tokens, white-label, deliverability" },
  { id: "platform", label: "Platform", icon: "✦", group: "Platform", blurb: "PHP versions, IP management, AI, cloud, RBAC and SSO" },
  { id: "platform-v9", label: "Platform & Security", icon: "◆", group: "Platform", blurb: "mTLS, store backend, plugin signing, Versions & Updates" },
  { id: "settings", label: "Settings", icon: "⚙", group: "Platform", blurb: "Password, panel domain, PHP, IPs and logs" },
];
/* rc8: dropdown submenus — children come from pages-rc8 SUBMENUS,
 * filtered per role in navForRole (e.g. customers never see BIND9). */
for (const item of NAV) {
  const kids = childrenFor(item.id, "super_admin");
  if (kids.length) item.children = kids;
}
const REAL_PAGES = NAV.map((n) => n.id);

/* rc5 role-aware navigation. Customers get a dedicated user sidebar
 * only — no servers/customers/resellers/docker/developer/monitoring/
 * plugins/platform/api-admin/settings-admin menus. Resellers are
 * admin-like for their own customers but get no Servers/Docker/
 * Monitoring/Platform/Plugins. Super admin is unchanged.
 * The backend also 403s customers on servers/system/docker/monitoring/
 * jobs endpoints, and App must not even call them for customer/reseller
 * (see the data-loading effect). */
const CUSTOMER_NAV: [string, string, string, string][] = [
  ["overview", "Dashboard", "Main", "Your hosting, usage and all features"],
  ["websites", "Websites", "Main", "Your sites, PHP, SSL and backups"],
  ["domains", "Domains", "Main", "Addon domains, subdomains, aliases, redirects"],
  ["dns", "DNS", "Main", "Zones, records and propagation checks"],
  ["email", "Email", "Services", "Mailboxes, forwarders, autoresponders"],
  ["files", "Files", "Services", "File Manager — upload, edit, compress"],
  ["databases", "Databases", "Services", "MariaDB databases and users"],
  ["ftp", "FTP", "Services", "FTP accounts jailed to a website"],
  ["applications", "Applications", "Services", "One-click app catalogue"],
  ["backups", "Backups", "Tools", "Create and restore website backups"],
  ["cron", "Cron", "Tools", "Scheduled commands"],
  ["support", "Support", "Account", "Support tickets and replies"],
  ["security", "Security", "Account", "Two-factor login and account security"],
  ["settings", "Settings / Profile", "Account", "Profile, password, PHP, my IPs and logs"],
];
const RESELLER_NAV: [string, string, string, string][] = [
  ["overview", "Dashboard", "Main", "Your customers, usage and all features"],
  ["users", "Customers", "Main", "Your customer accounts and hosting plans"],
  ["websites", "Websites", "Main", "Sites, PHP, SSL and backups"],
  ["domains", "Domains", "Main", "Addon domains, subdomains, aliases, redirects"],
  ["email", "Email", "Services", "Mailboxes, forwarders, autoresponders"],
  ["dns", "DNS", "Services", "Zones, records and propagation checks"],
  ["files", "Files", "Services", "File Manager — upload, edit, compress"],
  ["databases", "Databases", "Services", "MariaDB databases and users"],
  ["ftp", "FTP", "Services", "FTP accounts jailed to a website"],
  ["applications", "Applications", "Services", "One-click app catalogue"],
  ["backups", "Backups", "Tools", "Create and restore website backups"],
  ["cron", "Cron", "Tools", "Scheduled commands"],
  ["support", "Support", "Account", "Support tickets and replies"],
  ["security", "Security", "Account", "Two-factor login and account security"],
  ["settings", "Settings", "Account", "Password, PHP, IP addresses, usage and logs"],
];
function navForRole(role: PanelRole): NavItem[] {
  if (role === "super_admin") return NAV;
  const spec = role === "reseller" ? RESELLER_NAV : CUSTOMER_NAV;
  return spec.map(([id, label, group, blurb]) => {
    const base = NAV.find((n) => n.id === id);
    const kids = childrenFor(id, role);
    return { id, label, group, blurb, icon: base?.icon ?? "◈", ...(kids.length ? { children: kids } : {}) };
  });
}
const roleOf = (me: Account | null): PanelRole =>
  me?.role === "customer" || me?.role === "reseller" ? me.role : "super_admin";

/* rc14 i18n: sidebar/header labels translate via src/i18n.tsx.
 * Submenu child labels and page body copy stay English for now. */
const NAV_LABEL_KEY: Record<string, string> = {
  overview: "nav.dashboard", websites: "nav.websites", files: "nav.files",
  databases: "nav.databases", domains: "nav.domains", email: "nav.email",
  dns: "nav.dns", ftp: "nav.ftp", applications: "nav.applications",
  docker: "nav.docker", developer: "nav.developer", backups: "nav.backups",
  "cache-backups": "nav.cacheBackups", cron: "nav.cron", servers: "nav.servers",
  monitoring: "nav.monitoring", security: "nav.security", users: "nav.customers",
  resellers: "nav.resellers", support: "nav.support",
  "plugins-remote": "nav.pluginsRemote", api: "nav.apiBranding",
  platform: "nav.platform", "platform-v9": "nav.platformSecurity",
  settings: "nav.settings",
};
const GROUP_LABEL_KEY: Record<string, string> = {
  Main: "group.main", Services: "group.services", Server: "group.server",
  Monitor: "group.monitor", Business: "group.business",
  Platform: "group.platform", Tools: "group.tools", Account: "group.account",
};

/* Customer/reseller wording for inner-page shells (the admin PAGE_META
 * below talks about Fail2ban, panel domains etc.). */
const USER_PAGE_META: Record<string, { sub: string; features: string[]; tip: string }> = {
  databases: { sub: "Your MariaDB databases and users. Create one per website or app and keep credentials safe — passwords are shown once.",
    features: ["phpMyAdmin one-click login", "Privileges editor", "Import / export SQL", "Change password"],
    tip: "Use a separate database user per website. The phpMyAdmin button opens a one-time signed-in link for that database." },
  backups: { sub: "Backups of your website files with optional MariaDB dumps. Create one before big changes, restore in one click.",
    features: ["Files + database", "One-click restore", "Size & status"],
    tip: "Take a backup before updating WordPress, plugins or your PHP version." },
  cron: { sub: "Your scheduled commands in standard 5-field crontab format, run by the server clock.",
    features: ["5-field schedules", "Nightly jobs", "WordPress cron"],
    tip: "0 3 * * * means every day at 03:00 server time. Use full paths in commands, e.g. /usr/bin/php." },
  security: { sub: "Protect your panel login with two-factor authentication (2FA) and review your account security.",
    features: ["2FA + recovery codes", "Login history"],
    tip: "Turn on 2FA and store the recovery codes somewhere safe — they are shown only once." },
  email: { sub: "Your mail domains, mailboxes, aliases and forwarders, autoresponders and DKIM/SPF/DMARC records.",
    features: ["Mailboxes", "Aliases & forwarders", "Autoresponders", "DKIM / SPF / DMARC", "Webmail status"],
    tip: "Mail only delivers well when DKIM, SPF and DMARC DNS records are all published — use the records shown here." },
  dns: { sub: "DNS zones and records for your domains (A, AAAA, CNAME, MX, TXT…), templates, zone export and propagation checks.",
    features: ["Zone editor", "Record templates", "Zone export", "Propagation check"],
    tip: "Lower a record's TTL to 300 before moving a site, so the change spreads in minutes instead of hours." },
  ftp: { sub: "Your FTP accounts, each jailed to one website folder — safe upload access for you or your developer.",
    features: ["Per-website accounts", "Jailed folders", "Password reset"],
    tip: "Give each developer their own FTP account jailed to the site they work on." },
  domains: { sub: "Your addon domains with their own web root, subdomains, parked aliases and redirects.",
    features: ["Addon domains", "Subdomains", "Aliases", "301 / 302 redirects"],
    tip: "An addon domain is a separate website; an alias shows the same website under another name." },
  applications: { sub: "One-click installs — WordPress, Joomla, Drupal, Ghost, Matomo and more — into your websites.",
    features: ["WordPress", "Joomla / Drupal", "Ghost", "Matomo", "Installed apps"],
    tip: "Install into an empty website or a subdomain first if you only want to try an app." },
  wordpress: { sub: "Install WordPress on any of your websites: database, wp-config and admin user created automatically.",
    features: ["One-click install", "Admin user", "Database included"],
    tip: "After installing, issue SSL from Websites so wp-admin runs over HTTPS." },
  users: { sub: "Your customer accounts and hosting plans with disk/site/database/email limits, suspension, password resets and login-as.",
    features: ["Customers", "Hosting plans", "Quotas", "Login as user", "Suspend / activate"],
    tip: "Assign a plan before adding a customer's websites so quotas apply from the first site." },
  support: { sub: "Your support tickets — open a ticket, reply, and track the conversation here.",
    features: ["New ticket", "Replies", "Priority & status"],
    tip: "Include your domain name and what you already tried — it makes support much faster." },
  settings: { sub: "Your profile and password, PHP versions & extensions, your IP addresses, usage and error logs.",
    features: ["Change password", "PHP Manager", "My IP addresses", "Usage & logs"],
    tip: "Use a unique password for the panel and turn on 2FA in Security." },
};


/* rc3 inner-page frame data: every menu page opens rich — description,
   capability chips and a help tip (see PageShell in ui.tsx). */
const PAGE_META: Record<string, { sub: string; features: string[]; tip: string }> = {
  servers: { sub: "This VPS plus any remote servers you register — status, resources, agent heartbeat and enrollment tokens.",
    features: ["Live CPU / memory / disk", "Remote servers", "Agent heartbeat", "Enrollment tokens"],
    tip: "Remote servers report in with their agent token; provisioning on remotes is the next milestone, this VPS hosts everything today." },
  databases: { sub: "MariaDB databases and users on this server. Create one per website or app and keep credentials safe — passwords are shown once.",
    features: ["phpMyAdmin one-click login", "Privileges editor", "Import / export SQL", "Rename + password"],
    tip: "Use a separate database user per website, never the root account, and include the database in that site's backup." },
  backups: { sub: "Website file backups with optional MariaDB dumps. Create before big changes, restore in one click.",
    features: ["Files + database", "One-click restore", "Size & status", "Schedules & S3 in Cache & Backups"],
    tip: "A backup on the same server protects against mistakes, not disk failure — add an S3 destination in Cache & Backups for real safety." },
  cron: { sub: "Scheduled commands in standard 5-field crontab format, run by the server clock.",
    features: ["5-field schedules", "Nightly jobs", "WordPress cron", "Backup scripts"],
    tip: "0 3 * * * means every day at 03:00 server time. Use full paths in commands, e.g. /usr/bin/php." },
  monitoring: { sub: "Live metrics, history charts, alert rules, notifications, uptime checks and service restarts.",
    features: ["Metrics history", "Alert rules", "Webhook / email alerts", "Uptime checks", "Restart services"],
    tip: "Set an alert rule for disk above 85% — a full disk is the most common cause of websites and mail stopping." },
  security: { sub: "Two-factor login, Fail2ban jails, UFW firewall rules, SSH keys, audit log and login history.",
    features: ["2FA + recovery codes", "Fail2ban", "Firewall ports", "SSH keys", "Audit log"],
    tip: "Turn on 2FA for the admin account first, then check the login history after any password change." },
  email: { sub: "Mail domains, mailboxes, aliases and forwarders, DKIM/SPF/DMARC records, queue and server status.",
    features: ["Mailboxes", "Aliases & forwarders", "DKIM / SPF / DMARC", "Mail queue", "Webmail"],
    tip: "Mail only delivers well when DKIM, SPF and DMARC DNS records are all published — use the records shown here." },
  dns: { sub: "DNS zones and records (A, AAAA, CNAME, MX, TXT…), templates, zone export and worldwide propagation checks.",
    features: ["Zone editor", "Record templates", "Zone export", "Propagation check"],
    tip: "Lower a record's TTL to 300 before moving a site, so the change spreads in minutes instead of hours." },
  ftp: { sub: "FTP accounts jailed to a website folder — safe upload access for clients and developers.",
    features: ["Per-website accounts", "Jailed folders", "Password reset"],
    tip: "Give each client their own FTP account jailed to their site; never share the server login." },
  domains: { sub: "Addon domains with their own web root, subdomains, parked aliases and redirects.",
    features: ["Addon domains", "Subdomains", "Aliases", "301 / 302 redirects"],
    tip: "An addon domain is a separate website; an alias shows the same website under another name." },
  applications: { sub: "One-click installs — WordPress, Joomla, Drupal, Ghost, Matomo and more — into any website.",
    features: ["WordPress", "Joomla / Drupal", "Ghost", "Matomo", "Installed apps"],
    tip: "Install into an empty website or a subdomain first if you only want to try an app." },
  wordpress: { sub: "Install WordPress on any website: database, wp-config and admin user created automatically.",
    features: ["One-click install", "Admin user", "Database included"],
    tip: "After installing, issue SSL from Websites so wp-admin runs over HTTPS." },
  docker: { sub: "Docker Compose stacks and containers on this server — status, ports, logs and lifecycle actions.",
    features: ["One-click app catalog", "Compose stacks", "Containers", "Images & volumes", "Logs"],
    tip: "Install WordPress, Nextcloud, Grafana and more from the catalog at the top — credentials are shown once and the stack appears below." },
  developer: { sub: "Node, Python, Ruby, Go and Bun apps with workers, logs, restarts and Git deployments with rollback.",
    features: ["Node / Python apps", "Workers", "Git deploy", "Rollback", "App logs"],
    tip: "Deploy from Git to get deployment history — a bad deploy can be rolled back in one click." },
  "cache-backups": { sub: "Per-website Redis cache with purge, backup schedules, S3/rclone destinations and encrypted backups.",
    features: ["Redis cache", "Purge cache", "Backup schedules", "S3 destinations", "Encrypted backup"],
    tip: "Purge the cache after deploying new CSS/JS if visitors still see the old design." },
  "plugins-remote": { sub: "Installed plugins, plugin tokens and remote jobs run through agents on other servers.",
    features: ["Plugins", "Plugin tokens", "Remote jobs"],
    tip: "Only install plugins from publishers you trust; signing and trusted publishers live in Platform & Security." },
  users: { sub: "Customer accounts, hosting plans with disk/site/database/email limits, suspension and password resets.",
    features: ["Customers", "Hosting plans", "Quotas", "Suspend / activate", "Reset password"],
    tip: "Assign a plan before adding a customer's websites so quotas apply from the first site." },
  resellers: { sub: "Reseller accounts that manage their own customers under limits you set.",
    features: ["Resellers", "Plans", "Suspend / activate"],
    tip: "A reseller sees only their own customers — check the plan limits before handing over login details." },
  support: { sub: "Customer support tickets — open, reply, prioritise and close from one queue.",
    features: ["Ticket queue", "Replies", "Priority & status"],
    tip: "Reply from the ticket so the whole conversation stays attached to the customer." },
  api: { sub: "Scoped API tokens and CLI access, white-label branding, mail deliverability, malware scans and sessions.",
    features: ["API tokens", "White-label", "Deliverability", "Malware scan", "Sessions"],
    tip: "Give each automation its own scoped token so you can revoke one without breaking the others." },
  platform: { sub: "PHP versions, IP management, web-server choice, AI assistant, cloud providers, custom roles (RBAC) and single sign-on.",
    features: ["Multi-PHP", "IP Management", "Nginx / Apache", "AI assistant", "Cloud servers", "RBAC", "SSO"],
    tip: "Keep local admin login enabled while testing SSO, so a wrong IdP setting cannot lock you out." },
  "platform-v9": { sub: "Agent mTLS certificates, JSON/PostgreSQL store backend, plugin signing and panel version/update checks.",
    features: ["Agent mTLS", "PostgreSQL store", "Plugin signing", "Versions & updates"],
    tip: "Rotate the agent CA on a schedule and re-enroll agents before the old certificate expires." },
  settings: { sub: "Your password, panel domain and SSL, per-website PHP settings, usage and error logs.",
    features: ["Change password", "Panel domain + SSL", "PHP settings", "Usage & logs"],
    tip: "Put the panel on its own subdomain with SSL before giving customers their logins." },
  "monitoring:service-monitor": { sub: "Live CPU, memory, disk and network, traffic chart, response codes and runtime cards.",
    features: ["Live metrics", "Traffic chart", "Response donut", "Runtimes"],
    tip: "Anything the API does not report is labelled as such — never guessed." },
};


/* Related-page quick actions shown in each inner page's shell header. */
const PAGE_LINKS: Record<string, [string, string][]> = {
  servers: [["Service Monitor", "monitoring:service-monitor"], ["Monitoring", "monitoring"]],
  databases: [["Backups", "backups"], ["Websites", "websites"]],
  backups: [["Cache & S3", "cache-backups"], ["File Manager", "files"]],
  cron: [["Backups", "backups"], ["Monitoring", "monitoring"]],
  monitoring: [["Service Monitor", "monitoring:service-monitor"], ["Servers", "servers"]],
  security: [["Settings", "settings"], ["API & Branding", "api"]],
  email: [["DNS records", "dns:records"], ["Websites", "websites"]],
  dns: [["Domains", "domains:all"], ["Email", "email:accounts"]],
  ftp: [["File Manager", "files"], ["Websites", "websites"]],
  domains: [["Websites", "websites"], ["DNS", "dns"]],
  applications: [["WordPress", "websites:wordpress"], ["Websites", "websites"]],
  wordpress: [["Websites", "websites"], ["Backups", "backups"]],
  docker: [["Developer", "developer"], ["Service Monitor", "monitoring:service-monitor"]],
  developer: [["Docker", "docker:stacks"], ["Cron", "cron"]],
  "cache-backups": [["Backups", "backups"], ["Websites", "websites"]],
  "plugins-remote": [["Platform & Security", "platform-v9"], ["Servers", "servers"]],
  users: [["Resellers", "resellers"], ["Support", "support"]],
  resellers: [["Customers", "users"], ["Support", "support"]],
  support: [["Customers", "users"], ["Security", "security"]],
  api: [["Security", "security"], ["Settings", "settings"]],
  platform: [["Settings", "settings"], ["Platform & Security", "platform-v9"]],
  "platform-v9": [["Platform", "platform"], ["Security", "security"]],
  settings: [["Security", "security"], ["Websites", "websites"]],
};

const card = "rounded-2xl bg-white ring-1 ring-slate-900/[.06] shadow-[0_1px_2px_rgba(16,24,40,.05),0_12px_32px_-20px_rgba(16,24,40,.22)] dark:bg-[#121c2e] dark:ring-white/10 dark:shadow-none";
const inputCls = "w-full rounded-[10px] bg-white px-3.5 py-2.5 text-[14px] text-ink ring-1 ring-slate-900/10 outline-none placeholder:text-slate-400 focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:ring-white/15 dark:text-slate-100 dark:placeholder:text-slate-500";
const labelCls = "mb-1.5 block text-[13px] font-semibold";
const btnPrimary = "rounded-[10px] bg-[#0b1424] px-4 py-2.5 text-[13.5px] font-bold text-white shadow-sm transition hover:bg-pine-800 disabled:opacity-50 dark:bg-slate-100 dark:text-slate-900 dark:hover:bg-white";
const btnGhost = "rounded-lg bg-white px-3 py-1.5 text-[12.5px] font-semibold text-slate-700 ring-1 ring-slate-900/10 transition hover:bg-sand-100 hover:text-ink disabled:opacity-50 dark:bg-white/[.04] dark:text-slate-200 dark:ring-white/15 dark:hover:bg-white/10 dark:hover:text-white";
const btnDanger = "rounded-lg bg-white px-3 py-1.5 text-[12.5px] font-semibold text-red-700 ring-1 ring-red-600/25 transition hover:bg-red-500/10 disabled:opacity-50 dark:bg-transparent dark:text-red-300";
const thCls = "px-5 py-3 font-semibold";
const tdCls = "px-5 py-3.5";

type Msg = { kind: "ok" | "err"; text: string } | null;
const errText = (e: unknown) => (e instanceof Error ? e.message : "Request failed");
const DEMO_MSG: Msg = { kind: "err", text: "Demo mode — the API is offline, so changes are disabled. Sign in on a real install to make changes." };

function Banner({ msg }: { msg: Msg }) {
  if (!msg) return null;
  return (
    <p role="status" className={`rounded-xl px-4 py-3 text-[13.5px] font-medium ring-1 ${
      msg.kind === "ok"
        ? "bg-emerald-500/10 text-emerald-800 ring-emerald-600/25 dark:text-emerald-200"
        : "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300"}`}>
      {msg.text}
    </p>
  );
}

// v0.7.0 white-label: runtime branding fetched from the API overrides the
// build-time brand name/logo text/accent (default is LiraPanel).
export const runtimeBrand: { name?: string; logoText?: string; loginMessage?: string; version?: string } = {};
async function loadRuntimeBranding(onVersion?: (v: string) => void) {
  try {
    const res = await fetch("/api/v1/branding");
    if (!res.ok) return;
    const d = (await res.json())?.data ?? {};
    // rc2 rename: a backend still reporting the old working name must not
    // resurrect it in the UI. A real white-label name passes through.
    const unbrand = (v: string) => (v.trim() === "VeloPanel" ? brand.name : v);
    if (d.panel_name) runtimeBrand.name = unbrand(d.panel_name);
    if (d.logo_text) runtimeBrand.logoText = unbrand(d.logo_text);
    if (d.login_message) runtimeBrand.loginMessage = d.login_message;
    if (d.accent_color) document.documentElement.style.setProperty("--lira-accent", d.accent_color);
    if (d.panel_name) document.title = unbrand(d.panel_name);
    // v1.2.4: one version everywhere — the API reports panel_version
    // on the public branding endpoint; the UI shows that (validated),
    // falling back to the build-time brand.version constant.
    runtimeBrand.version = setRuntimePanelVersion(d.panel_version);
    onVersion?.(runtimeBrand.version);
  } catch { /* offline/demo: keep build-time brand */ }
}

function LogoMark() {
  // rc25 final logo: icon-only fox L in the panel (full lockup is website-only).
  // rc26: beside it "LiraPanel" with "Web Control" underneath (see Logo).
  return <img src="/lirapanel-icon.png" alt="" aria-hidden className="h-9 w-9 shrink-0 object-contain" />;
}
function Logo({ light = false }: { light?: boolean }) {
  // rc26 (Salman): "LiraPanel" with "Web Control" underneath, beside the
  // fox icon — no "Community edition" in the logo/sidebar branding.
  return (
    <div className="flex items-center gap-2.5">
      <img src="/lirapanel-icon.png" alt="" aria-hidden className="h-10 w-10 shrink-0 object-contain" />
      <span className="min-w-0 leading-tight">
        <span className={`block truncate text-[17px] font-extrabold tracking-tight ${light ? "text-white" : "text-ink dark:text-white"}`}>{runtimeBrand.logoText || runtimeBrand.name || brand.name}</span>
        <span className="block text-[10.5px] font-bold uppercase tracking-[.16em] text-[#c46a2b] dark:text-amber-400">{brand.subtitle}</span>
      </span>
    </div>
  );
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

function statusTone(s: string) {
  const v = s.toLowerCase();
  if (["online", "active", "succeeded", "running", "completed", "success"].includes(v)) return "green";
  if (["maintenance", "queued", "provisioning", "suspended", "pending", "inactive"].includes(v)) return "amber";
  if (["offline", "failed", "cancelled", "error"].includes(v)) return "red";
  return "slate";
}

function Meter({ value, label }: { value: number; label: string }) {
  const v = Number.isFinite(value) ? value : 0;
  const color = v >= 85 ? "bg-red-500" : v >= 65 ? "bg-amber-500" : "bg-mint-500";
  return (
    <div className="min-w-0">
      <div className="mb-1 flex justify-between text-[11px] font-medium text-slate-500 dark:text-slate-400">
        <span>{label}</span><span className="tabular-nums">{Math.round(v)}%</span>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10">
        <div className={`h-full rounded-full ${color}`} style={{ width: `${Math.min(100, Math.max(0, v))}%` }} />
      </div>
    </div>
  );
}

function Modal({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  return (
    <div className="fixed inset-0 z-50 grid place-items-center bg-black/50 p-4" onClick={onClose}>
      <div className={`${card} w-full max-w-[440px] p-6`} onClick={(e) => e.stopPropagation()} role="dialog" aria-label={title}>
        <div className="mb-4 flex items-start justify-between">
          <h2 className="text-[17px] font-bold tracking-tight">{title}</h2>
          <button onClick={onClose} aria-label="Close" className="text-slate-400 hover:text-slate-700 dark:hover:text-white">✕</button>
        </div>
        {children}
      </div>
    </div>
  );
}

function ConfirmModal({ title, body, confirmLabel, busy, onCancel, onConfirm, children }: {
  title: string; body: string; confirmLabel: string; busy: boolean;
  onCancel: () => void; onConfirm: () => void; children?: ReactNode;
}) {
  return (
    <Modal title={title} onClose={onCancel}>
      <p className="text-[14px] leading-relaxed text-slate-600 dark:text-slate-300">{body}</p>
      {children}
      <div className="mt-6 flex justify-end gap-2">
        <button className={btnGhost} onClick={onCancel} disabled={busy}>Cancel</button>
        <button className="rounded-lg bg-red-600 px-4 py-2 text-[13px] font-bold text-white hover:bg-red-500 disabled:opacity-50"
          onClick={onConfirm} disabled={busy}>{busy ? "Working…" : confirmLabel}</button>
      </div>
    </Modal>
  );
}

const fStr = (r: Resource, ...keys: string[]): string => {
  for (const k of keys) {
    const v = r.fields?.[k];
    if (v !== undefined && v !== null && String(v) !== "") return String(v);
  }
  return "";
};
function fmtBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  const u = ["B", "KB", "MB", "GB", "TB"];
  const i = Math.min(u.length - 1, Math.floor(Math.log(n) / Math.log(1024)));
  return `${(n / 1024 ** i).toFixed(i === 0 ? 0 : 1)} ${u[i]}`;
}
function fmtDate(s?: string): string {
  if (!s) return "—";
  const d = new Date(s);
  return Number.isNaN(d.getTime()) ? s : d.toLocaleString();
}
function fmtUptime(sec: number): string {
  if (!sec) return "—";
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600);
  return d > 0 ? `${d}d ${h}h` : `${h}h ${Math.floor((sec % 3600) / 60)}m`;
}
const emptyRow = (cols: number, text: string) => (
  <tr><td colSpan={cols} className="px-5 py-8 text-center text-[13.5px] text-slate-500 dark:text-slate-400">{text}</td></tr>
);
const tableHead = (cols: string[]) => (
  <thead><tr className="border-b border-slate-900/[.06] bg-slate-50 text-[11px] uppercase tracking-wider text-slate-400 dark:border-white/10 dark:bg-white/[.03]">
    {cols.map((c) => <th key={c} className={thCls}>{c}</th>)}
  </tr></thead>
);

/* v1.2.4 deep-link routing: the current page (and optional in-page
 * section/tab) lives in the URL hash so links are shareable and the
 * back button works:  #websites:add   #platform-v9/versions
 * #api/tokens   #cache-backups/schedules
 * Internal go() targets use "page#section" (e.g. "platform-v9#versions"). */
function parseHashRoute(): { page: string; section: string } | null {
  const raw = window.location.hash.replace(/^#\/?/, "");
  if (!raw || ["login", "webmail", "webmail-login"].includes(raw.toLowerCase())) return null;
  const [page, ...rest] = raw.split("/");
  if (!/^[a-z0-9][a-z0-9:_-]*$/i.test(page)) return null;
  /* Slash form of a submenu page (#websites/add) means the same as
   * #websites:add — only tabbed pages (platform-v9/versions, api/tokens)
   * use the slash segment as an in-page section. */
  if (rest.length === 1 && (SUBMENUS[page] ?? []).some((ch) => ch.id === rest[0])) {
    return { page: `${page}:${rest[0]}`, section: "" };
  }
  return { page, section: rest.join("/").replace(/[^a-z0-9_-]/gi, "") };
}
const hashForRoute = (page: string, section: string) =>
  `#${page}${section ? `/${section}` : ""}`;

export default function App() {
  const { t, bindUser } = useI18n();
  const navLabel = (n: NavItem): string =>
    n.id === "files" && n.label === "Files" ? t("nav.filesShort")
    : n.id === "settings" && n.label.includes("Profile") ? t("nav.settingsProfile")
    : NAV_LABEL_KEY[n.id] ? t(NAV_LABEL_KEY[n.id]) : n.label;
  const [authed, setAuthed] = useState<boolean>(!!getToken() && !isDemoMode());
  /* rc22: demo preview removed (Salman) — demo mode can never activate;
   * a leftover demo token from an older version is cleared on load. */
  const [demo, setDemo] = useState<boolean>(false);
  useEffect(() => {
    if (isDemoMode()) { setToken(null); setDemoRole(null); }
  }, []);
  /* rc21: unauthenticated hash routing — #webmail-login (or #webmail)
   * shows the webmail login, anything else the panel login. */
  const [authHash, setAuthHash] = useState<string>(() => window.location.hash);
  useEffect(() => {
    const sync = () => setAuthHash(window.location.hash);
    window.addEventListener("hashchange", sync);
    window.addEventListener("popstate", sync);
    return () => {
      window.removeEventListener("hashchange", sync);
      window.removeEventListener("popstate", sync);
    };
  }, []);
  const [page, setPage] = useState<string>(() => parseHashRoute()?.page ?? "overview");
  const [section, setSection] = useState<string>(() => parseHashRoute()?.section ?? "");
  const [navTick, setNavTick] = useState(0);
  const [panelVersion, setPanelVersion] = useState<string>(brand.version);
  // Theme: DEFAULT light for everyone (OS preference ignored). Dark only
  // when the user previously selected it — see theme.ts / index.html.
  const [dark, setDarkState] = useState<boolean>(initialDark);
  const setDark = useCallback((d: boolean) => { setDarkState(d); persistTheme(d); }, []);
  const [menuOpen, setMenuOpen] = useState(false);
  useEffect(() => {
    if (!menuOpen) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") setMenuOpen(false); };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [menuOpen]);
  const [collapsed, setCollapsed] = useState<boolean>(() => {
    // Desktop sidebar is visible/expanded by default (v1.2.4: new key,
    // so a stale collapsed preference from an older build no longer
    // hides it on first load; collapsing still persists per user).
    try { return localStorage.getItem("lirapanel-sidebar-v2") === "collapsed"; } catch { return false; }
  });
  const toggleCollapsed = useCallback(() => {
    setCollapsed((c) => {
      try { localStorage.setItem("lirapanel-sidebar-v2", c ? "expanded" : "collapsed"); } catch { /* ignore */ }
      return !c;
    });
  }, []);
  const [search, setSearch] = useState("");
  /* rc14: command palette (Ctrl+K) + shortcuts help (?) overlays. */
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  /* rc8 sidebar dropdowns: which parents are expanded. */
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [demoRole, setDemoRoleState] = useState<PanelRole>(getDemoRole);
  const [me, setMe] = useState<Account | null>(null);
  const [meError, setMeError] = useState("");
  const [dashboard, setDashboard] = useState<UserDashboard | null>(null);
  const [dashLoading, setDashLoading] = useState(false);
  const [dashError, setDashError] = useState("");
  const [impersonator] = useState(getStoredImpersonator);
  const [hasAdminToken] = useState(hasStoredAdminToken);
  const [live, setLive] = useState<boolean | null>(null);
  const [overview, setOverview] = useState<Overview>(demoOverview);
  const [servers, setServers] = useState<Server[]>(demoServers);
  const [websites, setWebsites] = useState<Website[]>(demoWebsites);
  const [filesWebsiteId, setFilesWebsiteId] = useState<string>("");

  useEffect(() => { applyTheme(dark); }, [dark]);
  // Per-user language: apply this account's stored choice when known.
  useEffect(() => { bindUser(me?.email ?? null); }, [me?.email, bindUser]);

  /* rc14 keyboard shortcuts: Ctrl/Cmd+K search palette (works while
   * typing), ? shortcuts help (paused while typing in a field). */
  useEffect(() => {
    if (!authed) return;
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setShortcutsOpen(false);
        setPaletteOpen((v) => !v);
        return;
      }
      if (e.key !== "?" || e.ctrlKey || e.metaKey || e.altKey) return;
      const t = e.target as HTMLElement | null;
      if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT" || t.isContentEditable)) return;
      e.preventDefault();
      setShortcutsOpen((v) => !v);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [authed]);
  useEffect(() => { void loadRuntimeBranding(setPanelVersion); }, []);

  const refreshWebsites = useCallback(async () => {
    const w = await api.websites();
    setWebsites(Array.isArray(w.data) ? w.data.filter(Boolean) : []);
  }, []);
  const refreshServers = useCallback(async () => {
    const s = await api.servers();
    setServers(Array.isArray(s.data) ? s.data.filter(Boolean) : []);
  }, []);

  const role = roleOf(me);
  const roleNav = useMemo(() => navForRole(role), [role]);
  const allowed = useMemo(() => new Set(roleNav.map((n) => n.id)), [roleNav]);
  /* rc8 subpage routing: page is "parent" or "parent:child"
   * (e.g. "dns:zones"). Old ids alias to their new subpage, a bare
   * parent opens its first child, and a role can never land on a
   * parent/child outside its sidebar. */
  const resolvePage = useCallback((target: string): string => {
    if (target === "billing" || target.startsWith("billing:")) return "overview";
    const alias: Record<string, string> = {
      wordpress: "websites:wordpress",
      /* rc20: IP Management + PHP Manager live under Platform for the
       * admin and under Settings for reseller/customer (who have no
       * Platform menu) — both spellings work for every role. */
      "ip-management": role === "super_admin" ? "platform:ip-management" : "settings:ip-management",
      "platform:ip-management": role === "super_admin" ? "platform:ip-management" : "settings:ip-management",
      "platform:php-manager": role === "super_admin" ? "platform:php-manager" : "settings:php-manager",
      // rc13: Marketplace menu removed (Salman) — old links land in
      // Applications > CMS Catalog, where installs now live.
      marketplace: "applications:catalog",
      "service-monitor": "monitoring:service-monitor",
    };
    const [parent, child] = splitPage(alias[target] ?? target);
    if (!allowed.has(parent)) return "overview";
    const kids = childrenFor(parent, role);
    if (!kids.length) return parent;
    return `${parent}:${kids.some((k) => k.id === child) ? child : defaultChild(parent, role)}`;
  }, [allowed, role]);
  const safeGo = useCallback((target: string) => {
    const [rawPage, rawSectionRaw = ""] = target.split("#");
    const rawSection = rawSectionRaw.replace(/[^a-z0-9_-]/gi, "");
    const resolved = resolvePage(rawPage);
    const [parent] = splitPage(resolved);
    setExpanded((e) => ({ ...e, [parent]: true }));
    setPage(resolved);
    setSection(rawSection);
    setNavTick((n) => n + 1);
    const hash = hashForRoute(resolved, rawSection);
    if (window.location.hash !== hash) {
      window.history.pushState(null, "", hash);
    }
  }, [resolvePage]);

  /* Back/forward + pasted deep links: follow the hash. */
  useEffect(() => {
    if (!authed) return;
    const onHash = () => {
      const route = parseHashRoute();
      /* Back to the first entry (no hash) must land on the dashboard —
       * returning early here left the previous page on screen. */
      const resolved = resolvePage(route?.page ?? "overview");
      setExpanded((e) => ({ ...e, [splitPage(resolved)[0]]: true }));
      setPage(resolved);
      setSection(route?.section ?? "");
      setNavTick((n) => n + 1);
    };
    window.addEventListener("hashchange", onHash);
    window.addEventListener("popstate", onHash);
    return () => {
      window.removeEventListener("hashchange", onHash);
      window.removeEventListener("popstate", onHash);
    };
  }, [authed, resolvePage]);

  /* Scroll behaviour on every navigation (v1.2.4): a feature/section
   * target scrolls to that section/tab and flashes it; any other page
   * change starts at the top instead of keeping the old scroll spot. */
  useEffect(() => {
    if (!authed) return;
    if (!section) {
      window.scrollTo({ top: 0, left: 0, behavior: "auto" });
      return;
    }
    let cancelled = false;
    const timers: number[] = [];
    const tryScroll = (attempt: number) => {
      if (cancelled) return;
      const el = document.querySelector<HTMLElement>(`[data-section="${section}"]`);
      if (el) {
        el.scrollIntoView({ block: "start", behavior: attempt === 0 ? "auto" : "smooth" });
        el.classList.add("section-flash");
        timers.push(window.setTimeout(() => el.classList.remove("section-flash"), 1600));
      } else if (attempt < 20) {
        timers.push(window.setTimeout(() => tryScroll(attempt + 1), 250));
      } else {
        window.scrollTo({ top: 0, left: 0, behavior: "auto" });
      }
    };
    const raf = window.requestAnimationFrame(() => tryScroll(0));
    return () => {
      cancelled = true;
      window.cancelAnimationFrame(raf);
      timers.forEach((id) => window.clearTimeout(id));
    };
  }, [authed, page, section, navTick]);
  const linkLabel = (label: string, target: string): string => {
    const parent = splitPage(target)[0];
    return NAV_LABEL_KEY[parent] && !target.includes(":") ? t(NAV_LABEL_KEY[parent]) : label;
  };
  const shellLinks = useCallback(
    (id: string) => (PAGE_LINKS[id] ?? []).filter(([, target]) => allowed.has(splitPage(target)[0])), [allowed]);
  const pageMeta = useCallback(
    (id: string) => (role !== "super_admin" && USER_PAGE_META[id] ? USER_PAGE_META[id] : PAGE_META[id]), [role]);

  // Guard: a role can never sit on a page/subpage outside its sidebar.
  useEffect(() => {
    if (!me) return;
    const resolved = resolvePage(page);
    if (resolved !== page) {
      setPage(resolved);
      /* Canonicalise the URL too, so a customer pasting #docker or an
       * old #wordpress link does not keep a hash that disagrees with
       * the page on screen (and re-breaks on refresh/share). */
      const hash = hashForRoute(resolved, section);
      if (window.location.hash && window.location.hash !== hash) {
        window.history.replaceState(null, "", hash);
      }
    }
  }, [me, page, section, resolvePage]);
  // Keep the active parent expanded in the sidebar.
  useEffect(() => {
    const [parent] = splitPage(page);
    setExpanded((e) => (e[parent] ? e : { ...e, [parent]: true }));
  }, [page]);

  useEffect(() => {
    if (!authed) return;
    if (demo) { setMe(demoMe(demoRole)); setMeError(""); return; }
    if (me) return;
    api.me().then((r) => { setMe(r.data); setMeError(""); })
      .catch((e) => setMeError(errText(e)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [authed, demo, demoRole]);

  // Demo data (always badged): customer demo sees only their own site.
  useEffect(() => {
    if (!authed || !demo) return;
    setOverview(demoOverview);
    setServers(demoServers);
    setWebsites(demoRole === "customer"
      ? demoWebsites.filter((w) => w.owner_id === "usr_customer")
      : demoWebsites);
    setDashboard(demoRole === "super_admin" ? null : demoUserDashboard(demoRole));
    setLive(false);
  }, [authed, demo, demoRole]);

  const refreshDashboard = useCallback(async () => {
    if (demo) {
      if (demoRole !== "super_admin") setDashboard(demoUserDashboard(demoRole));
      return;
    }
    setDashLoading(true);
    try {
      const r = await api.meDashboard();
      setDashboard(r.data);
      setDashError("");
      setLive(true);
    } catch (e) {
      setDashError(errText(e));
    } finally { setDashLoading(false); }
  }, [demo, demoRole]);

  useEffect(() => {
    if (!authed || demo || !me) return;
    (async () => {
      if (role === "super_admin") {
        const [o, s, w] = await Promise.allSettled([api.overview(), api.servers(), api.websites()]);
        if (o.status === "fulfilled") setOverview(o.value.data);
        if (s.status === "fulfilled") setServers(Array.isArray(s.value.data) ? s.value.data.filter(Boolean) : []);
        if (w.status === "fulfilled") setWebsites(Array.isArray(w.value.data) ? w.value.data.filter(Boolean) : []);
        setLive(o.status === "fulfilled" || s.status === "fulfilled" || w.status === "fulfilled");
      } else {
        // Customer/reseller: NEVER call overview/servers (monitoring +
        // servers endpoints are 403 for customers) — websites and the
        // user dashboard only.
        setDashLoading(true);
        const [w, d] = await Promise.allSettled([api.websites(), api.meDashboard()]);
        if (w.status === "fulfilled") setWebsites(Array.isArray(w.value.data) ? w.value.data.filter(Boolean) : []);
        if (d.status === "fulfilled") { setDashboard(d.value.data); setDashError(""); }
        else setDashError(errText(d.reason));
        setDashLoading(false);
        setLive(w.status === "fulfilled" || d.status === "fulfilled");
      }
    })();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [authed, demo, me?.id, role]);

  const searchQ = search.trim().toLowerCase();
  const childMatches = useCallback((n: NavItem) => (n.children ?? []).filter((ch) =>
    `${n.label} ${ch.label} ${ch.blurb}`.toLowerCase().includes(searchQ)), [searchQ]);
  const nav = useMemo(() => roleNav.filter((n) => !searchQ
    || `${n.label} ${n.group} ${n.blurb}`.toLowerCase().includes(searchQ)
    || childMatches(n).length > 0), [roleNav, searchQ, childMatches]);
  const navGroups = useMemo(() => [...new Set(roleNav.map((n) => n.group))], [roleNav]);
  const navBadge = (id: string): string => {
    if (role !== "super_admin") {
      const u = dashboard?.usage;
      switch (id) {
        case "websites": return websites.length ? String(websites.length) : "";
        case "users": return dashboard?.customers?.length ? String(dashboard.customers.length) : "";
        case "databases": return u?.databases ? String(u.databases) : "";
        case "backups": return u?.backups ? String(u.backups) : "";
        case "email": return u?.email_accounts ? String(u.email_accounts) : "";
        case "support": return dashboard?.tickets_open_count ? String(dashboard.tickets_open_count) : "";
        default: return "";
      }
    }
    switch (id) {
      case "websites": return websites.length ? String(websites.length) : "";
      case "servers": return servers.length ? String(servers.length) : "";
      case "databases": return overview.databases_total ? String(overview.databases_total) : "";
      case "backups": return overview.backups_total ? String(overview.backups_total) : "";
      case "email": return overview.mailboxes_total ? String(overview.mailboxes_total) : "";
      case "docker": return overview.containers_total ? String(overview.containers_total) : "";
      default: return "";
    }
  };

  if (!authed) {
    const hashRoute = authHash.replace(/^#\/?/, "").toLowerCase();
    if (hashRoute === "webmail-login" || hashRoute === "webmail") {
      return <WebmailLogin dark={dark} setDark={setDark}
        onBack={() => { window.location.hash = "login"; }} />;
    }
    return <PanelLogin dark={dark} setDark={setDark} onLogin={() => {
      setDemo(false);
      setLive(null);
      setPage(parseHashRoute()?.page ?? "overview");
      setSection(parseHashRoute()?.section ?? "");
      setDashboard(null);
      setDashError("");
      setMe(null); // triggers the /auth/me load below
      setMeError("");
      if (["login", "webmail-login", "webmail"].includes(hashRoute)) {
        window.history.replaceState(null, "", window.location.pathname + window.location.search);
        setAuthHash("");
      }
      setAuthed(true);
    }} />;
  }

  // Wait for /auth/me before rendering any sidebar, so a customer never
  // flashes (or can click) admin menus while their role is unknown.
  if (!demo && !me) {
    return (
      <div className="grid min-h-dvh place-items-center bg-sand-50 px-5 text-ink dark:bg-[#0d1626] dark:text-slate-100">
        <div className="w-full max-w-[400px] text-center">
          <div className="flex justify-center"><Logo /></div>
          {meError ? (
            <>
              <p className="mt-6 rounded-xl bg-red-500/10 px-4 py-3 text-[13.5px] font-medium text-red-700 ring-1 ring-red-600/25 dark:text-red-300">
                Could not load your account: {meError}
              </p>
              <div className="mt-4 flex justify-center gap-2">
                <button className={btnPrimary} onClick={() => window.location.reload()}>{t("common.retry")}</button>
                <button className={btnGhost} onClick={() => { setToken(null); setAuthed(false); }}>{t("common.signOut")}</button>
              </div>
            </>
          ) : (
            <p className="mt-6 text-[14px] font-medium text-slate-500 dark:text-slate-400">Loading your panel…</p>
          )}
        </div>
      </div>
    );
  }

  const [parentId, childIdRaw] = splitPage(resolvePage(page));
  const current = roleNav.find((n) => n.id === parentId) ?? roleNav[0];
  const currentChild = current.children?.find((ch) => ch.id === childIdRaw);
  const childId = currentChild?.id ?? "";
  const goFiles = (websiteId: string) => { setFilesWebsiteId(websiteId); safeGo("files"); };
  /* Focused subpage frame (breadcrumb + sibling pills) for parents
   * with a dropdown submenu. */
  const subShell = (content: ReactNode) => (
    <SectionShell parent={current.id} parentLabel={navLabel(current)} child={childId}
      icon={NAV_ICON[current.id] ?? "gear"} role={role} go={safeGo}>{content}</SectionShell>
  );

  const sidebarW = collapsed ? "lg:w-[72px]" : "lg:w-[252px]";
  const initials = (me?.name || "Admin").split(/\s+/).map((x) => x[0]).slice(0, 2).join("").toUpperCase();
  const signOut = () => {
    clearImpersonationStorage();
    clearFirstLoginDismissals(); // first-login prompt returns next login
    clearPendingCreatedSite();
    try { sessionStorage.removeItem("lirapanel-docker-jobs"); } catch { /* ignore */ }
    setDemoRole(null);
    setDemoRoleState("super_admin");
    setToken(null); setAuthed(false); setDemo(false); setLive(null);
    setMe(null); setDashboard(null); setDashError(""); setPage("overview"); setSection("");
    window.history.replaceState(null, "", window.location.pathname + window.location.search);
  };
  const impersonationActive = !!dashboard?.impersonation?.active || hasAdminToken;
  const impersonatorLabel = dashboard?.impersonation?.actor_email || impersonator?.email || "admin";

  return (
    <div className="flex min-h-dvh bg-sand-50 text-ink dark:bg-[#0d1626] dark:text-slate-100">
      {/* Sidebar: FULL viewport height (sticky, h-dvh), its own internal
          scroll, light/day by default like every page — dark only when the
          user selects Dark, and then the whole panel including this
          sidebar goes dark together. */}
      <aside aria-label="Main navigation"
        className={`fixed inset-y-0 left-0 z-40 flex h-dvh w-[252px] shrink-0 flex-col border-r border-slate-900/[.07] bg-white text-ink shadow-[8px_0_32px_-24px_rgba(16,24,40,.35)] transition-[transform,width] duration-200 dark:border-white/10 dark:bg-[#0b1424] dark:text-white dark:shadow-none lg:sticky lg:top-0 lg:translate-x-0! ${sidebarW} ${menuOpen ? "translate-x-0" : "-translate-x-full"}`}>
        <div className={`flex items-center gap-2 px-4 pb-3 pt-4 ${collapsed ? "lg:justify-center lg:px-2" : ""}`}>
          {collapsed
            ? <span className="hidden lg:block" title={brand.name}><LogoMark /></span>
            : null}
          <span className={collapsed ? "lg:hidden" : ""}><Logo /></span>
          <button className="ml-auto grid h-8 w-8 place-items-center rounded-lg text-slate-400 ring-1 ring-slate-900/10 hover:bg-sand-100 dark:ring-white/15 dark:hover:bg-white/10 lg:hidden"
            onClick={() => setMenuOpen(false)} aria-label={t("header.closeMenu")}>✕</button>
          <button className="ml-auto hidden h-8 w-8 shrink-0 place-items-center rounded-lg text-slate-400 ring-1 ring-slate-900/10 transition hover:bg-sand-100 hover:text-ink dark:ring-white/15 dark:hover:bg-white/10 dark:hover:text-white lg:grid"
            onClick={toggleCollapsed} aria-label={collapsed ? t("header.expandSidebar") : t("header.collapseSidebar")}
            title={collapsed ? t("header.expandSidebar") : t("header.collapseSidebar")}>
            {collapsed ? "»" : "«"}
          </button>
        </div>

        <div className={`px-3 pb-2 ${collapsed ? "lg:hidden" : ""}`}>
          <div className="relative">
            <span aria-hidden className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-[14px] text-slate-400">⌕</span>
            <input value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t("common.searchModules")}
              aria-label={t("common.searchModules")}
              className="w-full rounded-[10px] bg-sand-100 py-2.5 pl-9 pr-3 text-[13px] ring-1 ring-slate-900/[.06] outline-none placeholder:text-slate-400 focus:bg-white focus:ring-2 focus:ring-mint-500 dark:bg-white/[.06] dark:ring-white/10 dark:placeholder:text-slate-500 dark:focus:bg-white/[.08]" />
          </div>
        </div>

        <nav className="nice-scroll min-h-0 flex-1 overflow-y-auto px-3 pb-3">
          {navGroups.map((group) => {
            const items = nav.filter((n) => n.group === group);
            if (!items.length) return null;
            return (
              <div key={group} className="mt-3 first:mt-1">
                <div className={`px-2.5 pb-1.5 text-[10.5px] font-extrabold uppercase tracking-[.12em] text-slate-400 dark:text-slate-500 ${collapsed ? "lg:hidden" : ""}`}>
                  {GROUP_LABEL_KEY[group] ? t(GROUP_LABEL_KEY[group]) : group}
                </div>
                {collapsed && <div className="mx-2 mb-1.5 hidden border-t border-slate-900/[.07] dark:border-white/10 lg:block" aria-hidden />}
                <div className="space-y-0.5">
                  {items.map((n) => {
                    const active = parentId === n.id;
                    const badge = navBadge(n.id);
                    const kids = searchQ ? childMatches(n) : (n.children ?? []);
                    const hasKids = (n.children?.length ?? 0) > 0;
                    const open = hasKids && (searchQ ? kids.length > 0 : !!expanded[n.id]);
                    return (
                      <div key={n.id}>
                        <div className={`relative flex w-full items-center rounded-[10px] transition ${
                          active
                            ? "bg-teal-500/[.12] ring-1 ring-mint-500/40 dark:bg-[#173a3a] dark:ring-mint-400/25"
                            : "hover:bg-sand-100 dark:hover:bg-[#16263f]"}`}>
                          {active && <span aria-hidden className="absolute left-0 top-1/2 h-5 w-[3px] -translate-y-1/2 rounded-full bg-mint-500" />}
                          <button
                            title={collapsed ? `${navLabel(n)} — ${n.blurb}${hasKids ? ` · ${(n.children ?? []).map((ch) => ch.label).join(", ")}` : ""}` : n.blurb}
                            aria-current={active && !hasKids ? "page" : undefined}
                            aria-expanded={hasKids ? open : undefined}
                            onClick={() => {
                              if (collapsed && hasKids) {
                                /* Collapsed rail: unfold so the submenu is reachable. */
                                toggleCollapsed();
                                setExpanded((e) => ({ ...e, [n.id]: true }));
                                safeGo(n.id);
                              } else if (hasKids && active) {
                                /* Already here: parent click toggles the submenu. */
                                setExpanded((e) => ({ ...e, [n.id]: !open }));
                              } else {
                                if (hasKids) setExpanded((e) => ({ ...e, [n.id]: true }));
                                safeGo(n.id);
                                setMenuOpen(false);
                              }
                            }}
                            className={`flex min-w-0 flex-1 items-center gap-2.5 px-2.5 py-[7px] text-left text-[13.5px] ${
                              collapsed ? "lg:justify-center lg:px-0" : ""} ${
                              active
                                ? "font-bold text-pine-800 dark:text-[#5eead4]"
                                : "font-medium text-slate-600 hover:text-ink dark:text-[#b9c9de] dark:hover:text-white"}`}>
                            <StockIcon slug={NAV_ICON[n.id] ?? "gear"} size={21} />
                            <span className={`min-w-0 flex-1 truncate ${collapsed ? "lg:hidden" : ""}`}>{navLabel(n)}</span>
                            {badge && (
                              <span className={`rounded-full px-1.5 py-px text-[10.5px] font-extrabold tabular-nums ${
                                active ? "bg-mint-500/20 text-pine-800 dark:text-[#5eead4]" : "bg-sand-200/80 text-slate-500 dark:bg-white/10 dark:text-slate-400"
                              } ${collapsed ? "lg:absolute lg:-right-0.5 lg:-top-0.5 lg:px-1" : ""}`}>{badge}</span>
                            )}
                          </button>
                          {hasKids && (
                            <button type="button"
                              aria-label={`${open ? "Collapse" : "Expand"} ${n.label} submenu`}
                              aria-expanded={open}
                              title={`${open ? "Collapse" : "Expand"} ${n.label}`}
                              onClick={() => {
                                if (collapsed) { toggleCollapsed(); setExpanded((e) => ({ ...e, [n.id]: true })); }
                                else setExpanded((e) => ({ ...e, [n.id]: !open }));
                              }}
                              className={`mr-1 grid h-7 w-7 shrink-0 place-items-center rounded-lg text-[11px] transition hover:bg-sand-200/70 dark:hover:bg-white/10 ${
                                active ? "text-pine-800 dark:text-[#5eead4]" : "text-slate-400"} ${collapsed ? "lg:hidden" : ""}`}>
                              <span aria-hidden className={`submenu-chevron ${open ? "rotate-180" : ""}`}>▾</span>
                            </button>
                          )}
                        </div>
                        {open && kids.length > 0 && (
                          <div className={`submenu-in ml-[21px] mt-0.5 space-y-0.5 border-l border-slate-900/[.08] pl-2 dark:border-white/10 ${collapsed ? "lg:hidden" : ""}`}
                            role="group" aria-label={`${n.label} submenu`}>
                            {kids.map((ch) => {
                              const childActive = active && childId === ch.id;
                              return (
                                <button key={ch.id} type="button" title={ch.blurb}
                                  aria-current={childActive ? "page" : undefined}
                                  onClick={() => { safeGo(`${n.id}:${ch.id}`); setMenuOpen(false); }}
                                  className={`relative flex w-full items-center gap-2 rounded-lg px-2.5 py-[5px] text-left text-[12.5px] transition ${
                                    childActive
                                      ? "bg-pine-700 font-bold text-white shadow-sm dark:bg-mint-500 dark:text-[#06231f]"
                                      : "font-medium text-slate-500 hover:bg-sand-100 hover:text-ink dark:text-slate-400 dark:hover:bg-white/[.06] dark:hover:text-white"}`}>
                                  <span aria-hidden className={`h-1.5 w-1.5 shrink-0 rounded-full ${childActive ? "bg-white dark:bg-[#06231f]" : "bg-slate-300 dark:bg-slate-600"}`} />
                                  <span className="min-w-0 flex-1 truncate">{ch.label}</span>
                                </button>
                              );
                            })}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            );
          })}
          {nav.length === 0 && (
            <p className="px-2.5 py-4 text-[12.5px] text-slate-400">{t("common.noResults")} “{search.trim()}”.</p>
          )}
        </nav>

        {/* bottom: server status, theme, user */}
        <div className="shrink-0 border-t border-slate-900/[.07] px-3 py-3 dark:border-white/10">
          <div className={`mb-2 flex items-center gap-2 rounded-[10px] bg-sand-100 px-2.5 py-2 text-[12px] font-semibold dark:bg-white/[.05] ${collapsed ? "lg:justify-center" : ""}`}
            title={role === "super_admin" && servers[0] ? `${servers[0].name} · ${servers[0].hostname}` : dashboard?.plan ? `${dashboard.plan.name} plan` : role.replace("_", " ")}>
            <span aria-hidden className={`h-2 w-2 shrink-0 rounded-full ${demo ? "bg-amber-500" : live === false ? "bg-red-500" : "bg-emerald-500"}`} />
            <span className={`min-w-0 flex-1 truncate ${collapsed ? "lg:hidden" : ""}`}>
              {demo ? t("header.demoData")
                : live === false ? t("header.apiUnreachable")
                : role !== "super_admin" ? (dashboard?.plan ? `${dashboard.plan.name} plan` : role)
                : servers[0]?.name ?? t("header.thisServer")}
            </span>
            <span className={`shrink-0 text-slate-400 ${collapsed ? "lg:hidden" : ""}`}>v{panelVersion}</span>
          </div>
          <div className={`flex items-center gap-2 ${collapsed ? "lg:flex-col" : ""}`}>
            <span className="grid h-9 w-9 shrink-0 place-items-center rounded-full bg-pine-700 text-[12px] font-extrabold text-white dark:bg-mint-500 dark:text-[#06231f]"
              title={me ? `${me.name} (${me.email})` : "Admin"}>{initials}</span>
            <span className={`min-w-0 flex-1 ${collapsed ? "lg:hidden" : ""}`}>
              <span className="block truncate text-[13px] font-bold leading-tight">{me?.name ?? "Admin"}</span>
              <span className="block truncate text-[11.5px] capitalize text-slate-400">
                {(me?.role ?? "admin").replace(/_/g, " ")}{demo ? " · demo" : ""}
              </span>
            </span>
            <button onClick={() => setDark(!dark)}
              aria-label={dark ? t("header.switchToLight") : t("header.switchToDark")}
              title={dark ? t("common.light") : t("common.dark")}
              className="grid h-9 w-9 shrink-0 place-items-center rounded-lg text-[15px] ring-1 ring-slate-900/10 transition hover:bg-sand-100 dark:ring-white/15 dark:hover:bg-white/10">
              {dark ? "☀" : "☾"}
            </button>
            <button onClick={signOut} aria-label={t("common.signOut")} title={t("common.signOut")}
              className={`grid h-9 w-9 shrink-0 place-items-center rounded-lg text-[14px] ring-1 ring-slate-900/10 transition hover:bg-red-500/10 hover:text-red-600 dark:ring-white/15 ${collapsed ? "lg:hidden" : ""}`}>
              ⏻
            </button>
          </div>
          <p className={`mt-2.5 px-1 text-[11px] leading-relaxed text-slate-400 ${collapsed ? "lg:hidden" : ""}`}>
            {brand.name} {brand.subtitle} · AGPL-3.0 open source
          </p>
        </div>
      </aside>
      {menuOpen && <div className="fixed inset-0 z-30 bg-black/50 lg:hidden" onClick={() => setMenuOpen(false)} />}

      <div className="min-w-0 flex-1">
        {impersonationActive && (
          <div role="status" className="flex flex-wrap items-center gap-2.5 bg-amber-400 px-4 py-2.5 text-[13.5px] font-semibold text-amber-950 sm:px-6">
            <span aria-hidden>👁</span>
            <span className="min-w-0">
              Viewing as {me?.name ?? "user"}{me?.email ? ` (${me.email})` : ""}
              {" "}(impersonated by {impersonatorLabel}) — actions are audit-logged.
            </span>
            <button onClick={() => void returnFromImpersonation(demo)}
              className="ml-auto rounded-lg bg-amber-950 px-3.5 py-1.5 text-[13px] font-bold text-amber-50 transition hover:bg-amber-900">
              {t("header.returnToAdmin")}
            </button>
          </div>
        )}
        <header className="sticky top-0 z-20 flex flex-nowrap items-center gap-2 border-b border-slate-900/5 bg-sand-50/85 px-4 py-3 backdrop-blur dark:border-white/10 dark:bg-[#0d1626]/85 sm:px-6">
          <button className="rounded-lg p-2 ring-1 ring-slate-900/10 lg:hidden dark:ring-white/15" onClick={() => setMenuOpen(true)} aria-label={t("header.openMenu")}>☰</button>
          <span className="hidden h-9 w-9 shrink-0 place-items-center rounded-[10px] bg-white ring-1 ring-slate-900/[.06] dark:bg-white/[.05] dark:ring-white/10 sm:grid">
            <StockIcon slug={NAV_ICON[current.id] ?? "gear"} size={24} />
          </span>
          <div className="min-w-0 flex-1">
            <h1 className="truncate text-[17px] font-extrabold leading-tight tracking-tight">
              {navLabel(current)}{currentChild && <span className="font-bold text-slate-400"> › </span>}
              {currentChild && <span className="text-pine-700 dark:text-mint-400">{currentChild.label}</span>}
            </h1>
            <p className="hidden truncate text-[12px] text-slate-500 dark:text-slate-400 sm:block">{currentChild?.blurb ?? current.blurb}</p>
          </div>
          <div className="ml-auto flex shrink-0 flex-nowrap items-center gap-2">
            {demo && <span className="hidden xl:inline-flex"><Badge tone="amber">{t("header.demoData")} — {t("header.apiUnreachable")}</Badge></span>}
            {!demo && live === true && role === "super_admin" && overview.source === "real-local" && <span className="hidden xl:inline-flex"><Badge tone="teal">● {t("header.liveServer")}</Badge></span>}
            {!demo && live === true && (role !== "super_admin" || overview.source !== "real-local") && <span className="hidden xl:inline-flex"><Badge tone="teal">● {t("header.apiConnected")}</Badge></span>}
            {!demo && live === false && <span className="hidden xl:inline-flex"><Badge tone="red">{t("header.apiUnreachable")}</Badge></span>}
            <button onClick={() => setPaletteOpen(true)} aria-label={`${t("header.searchPanel")} (Ctrl+K)`}
              title="Search websites, domains, databases, mailboxes… (Ctrl+K)"
              className="flex shrink-0 items-center gap-2 whitespace-nowrap rounded-[10px] bg-white px-3 py-2 text-[13px] font-semibold text-slate-500 ring-1 ring-slate-900/10 transition hover:bg-sand-100 hover:text-ink dark:bg-white/[.04] dark:text-slate-300 dark:ring-white/15 dark:hover:bg-white/10 dark:hover:text-white">
              <span aria-hidden>⌕</span>
              <span className="hidden md:inline">{t("common.search")}…</span>
              <kbd className="kbd hidden md:inline-block">Ctrl K</kbd>
            </button>
            <LanguageSelector />
            <NotificationsBell demo={demo} go={safeGo} />
            <button onClick={() => safeGo("websites:add")}
              className="hidden shrink-0 whitespace-nowrap rounded-[10px] bg-pine-700 sm:block px-3.5 py-2 text-[13px] font-bold text-white shadow-sm transition hover:bg-pine-600 dark:bg-mint-500 dark:text-[#06231f] dark:hover:bg-mint-400">
              + {t("common.addWebsite")}
            </button>
            <button onClick={() => setDark(!dark)} aria-label={dark ? t("header.switchToLight") : t("header.switchToDark")}
              className="hidden rounded-lg bg-white px-3 py-2 sm:block text-[13px] font-semibold ring-1 ring-slate-900/10 transition hover:bg-sand-100 dark:bg-white/[.04] dark:ring-white/15 dark:hover:bg-white/10">
              {dark ? "☀" : "☾"}<span className="hidden xl:inline"> {dark ? t("common.light") : t("common.dark")}</span>
            </button>
            <button onClick={signOut}
              className="rounded-lg bg-white px-3 py-2 text-[13px] font-semibold ring-1 ring-slate-900/10 transition hover:bg-sand-100 dark:bg-white/[.04] dark:ring-white/15 dark:hover:bg-white/10">
              <span className="hidden xl:inline">{t("common.signOut")}</span><span className="xl:hidden" aria-hidden>⏻</span>
            </button>
          </div>
        </header>

        <FirstLoginSecurityPrompt me={me} demo={demo} go={safeGo}
          onEmailChanged={(email) => setMe((prev) => (prev ? { ...prev, email } : prev))} />

        <main className="rise mx-auto w-full max-w-[1680px] px-4 py-5 sm:px-6" key={resolvePage(page)}>
          <ErrorBoundary key={resolvePage(page)} label={resolvePage(page)} onDashboard={() => safeGo("overview")}>
          {parentId === "overview" && role === "super_admin" && <OverviewPage o={overview} servers={servers} demo={demo} go={safeGo} dark={dark} toggleTheme={() => setDark(!dark)} websites={websites} />}
          {parentId === "overview" && role !== "super_admin" && (
            /* rc15: dashboard content in the middle, stats rail on the
               right (sticky on desktop, below the content on smaller
               screens — no horizontal overflow). */
            <div className="grid grid-cols-[minmax(0,1fr)] items-start gap-4 xl:grid-cols-[minmax(0,1fr)_330px]">
              <div className="min-w-0">
                <UserDashboardPage demo={demo} role={role} me={me} dashboard={dashboard}
                  loading={dashLoading} error={dashError} go={safeGo} goFiles={goFiles}
                  dark={dark} toggleTheme={() => setDark(!dark)} refresh={refreshDashboard} />
                <div className="mt-4">
                  <CustomerInsights demo={demo} go={safeGo} />
                </div>
              </div>
              <div className="nice-scroll min-w-0 xl:sticky xl:top-[76px] xl:max-h-[calc(100dvh-92px)] xl:overflow-y-auto xl:pb-1 xl:pr-1">
                <UserDashboardRail demo={demo} go={safeGo} dashboard={dashboard} />
              </div>
            </div>
          )}
          {parentId === "servers" && <PageShell icon={NAV_ICON["servers"] ?? "gear"} title={navLabel(current)} sub={pageMeta("servers").sub} features={pageMeta("servers").features} tip={pageMeta("servers").tip} actions={shellLinks("servers").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><ServersPage servers={servers} demo={demo} refresh={refreshServers} /></PageShell>}
          {parentId === "websites" && subShell(childId === "wordpress"
            ? <WordPressPage websites={websites} demo={demo} refresh={refreshWebsites} go={safeGo} />
            : <WebsitesSectionPage section={childId} demo={demo} role={role} websites={websites}
                refresh={refreshWebsites} go={safeGo} goFiles={goFiles} />)}
          {parentId === "files" && <FileManagerPage websites={websites} demo={demo} initialWebsiteId={filesWebsiteId} go={safeGo} />}
          {parentId === "databases" && subShell(<DatabasesSectionPage section={childId} demo={demo} go={safeGo} />)}
          {parentId === "domains" && subShell(<DomainsSectionPage section={childId} demo={demo} websites={websites} refresh={refreshWebsites} go={safeGo} />)}
          {parentId === "email" && subShell(<EmailSectionPage section={childId} demo={demo} role={role} websites={websites} go={safeGo} />)}
          {parentId === "dns" && subShell(<DnsSectionPage section={childId} demo={demo} role={role} websites={websites} go={safeGo} />)}
          {parentId === "ftp" && <PageShell icon={NAV_ICON["ftp"] ?? "gear"} title={navLabel(current)} sub={pageMeta("ftp").sub} features={pageMeta("ftp").features} tip={pageMeta("ftp").tip} actions={shellLinks("ftp").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><FtpPage websites={websites} demo={demo} /></PageShell>}
          {parentId === "applications" && subShell(<ApplicationsSectionPage section={childId} demo={demo} websites={websites} refresh={refreshWebsites} go={safeGo} />)}
          {parentId === "docker" && subShell(<DockerSectionPage section={childId} demo={demo} go={safeGo} />)}
          {parentId === "developer" && <PageShell icon={NAV_ICON["developer"] ?? "gear"} title={navLabel(current)} sub={pageMeta("developer").sub} features={pageMeta("developer").features} tip={pageMeta("developer").tip} actions={shellLinks("developer").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><DeveloperPage demo={demo} /></PageShell>}
          {parentId === "backups" && <PageShell icon={NAV_ICON["backups"] ?? "gear"} title={navLabel(current)} sub={pageMeta("backups").sub} features={pageMeta("backups").features} tip={pageMeta("backups").tip} actions={shellLinks("backups").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><BackupsPage websites={websites} demo={demo} /></PageShell>}
          {parentId === "cache-backups" && <PageShell icon={NAV_ICON["cache-backups"] ?? "gear"} title={navLabel(current)} sub={pageMeta("cache-backups").sub} features={pageMeta("cache-backups").features} tip={pageMeta("cache-backups").tip} actions={shellLinks("cache-backups").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><CacheBackupsPage demo={demo} /></PageShell>}
          {parentId === "cron" && <PageShell icon={NAV_ICON["cron"] ?? "gear"} title={navLabel(current)} sub={pageMeta("cron").sub} features={pageMeta("cron").features} tip={pageMeta("cron").tip} actions={shellLinks("cron").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><CronPage demo={demo} /></PageShell>}
          {parentId === "monitoring" && subShell(childId === "service-monitor"
            ? <ServiceMonitorPage demo={demo} servers={servers} />
            : <MonitoringSectionPage section={childId} demo={demo} websites={websites} />)}
          {parentId === "security" && subShell(<SecuritySectionPage section={childId} demo={demo} role={role} websites={websites} go={safeGo} />)}
          {parentId === "users" && <PageShell icon={NAV_ICON["users"] ?? "gear"} title={navLabel(current)} sub={pageMeta("users").sub} features={pageMeta("users").features} tip={pageMeta("users").tip} actions={shellLinks("users").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><AccountsPage demo={demo} currentUser={me} /></PageShell>}
          {parentId === "resellers" && <PageShell icon={NAV_ICON["resellers"] ?? "gear"} title={navLabel(current)} sub={pageMeta("resellers").sub} features={pageMeta("resellers").features} tip={pageMeta("resellers").tip} actions={shellLinks("resellers").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><AccountsPage demo={demo} roleFilter="reseller" currentUser={me} /></PageShell>}
          {parentId === "support" && <PageShell icon={NAV_ICON["support"] ?? "gear"} title={navLabel(current)} sub={pageMeta("support").sub} features={pageMeta("support").features} tip={pageMeta("support").tip} actions={shellLinks("support").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><SupportPage demo={demo} /></PageShell>}
          {parentId === "plugins-remote" && <PageShell icon={NAV_ICON["plugins-remote"] ?? "gear"} title={navLabel(current)} sub={pageMeta("plugins-remote").sub} features={pageMeta("plugins-remote").features} tip={pageMeta("plugins-remote").tip} actions={shellLinks("plugins-remote").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><PluginsRemotePage demo={demo} /></PageShell>}
          {parentId === "api" && <PageShell icon={NAV_ICON["api"] ?? "gear"} title={navLabel(current)} sub={pageMeta("api").sub} features={pageMeta("api").features} tip={pageMeta("api").tip} actions={shellLinks("api").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><V7Page demo={demo} initialTab={section} /></PageShell>}
          {parentId === "platform" && subShell(childId === "php-manager"
            ? <PhpManagerPage demo={demo} role={role} websites={websites} refresh={refreshWebsites} />
            : childId === "ip-management"
              ? <IpManagementPage demo={demo} role={role} />
              : <PlatformSectionPage section={childId} demo={demo} go={safeGo} />)}
          {parentId === "platform-v9" && <PageShell icon={NAV_ICON["platform-v9"] ?? "gear"} title={navLabel(current)} sub={pageMeta("platform-v9").sub} features={pageMeta("platform-v9").features} tip={pageMeta("platform-v9").tip} actions={shellLinks("platform-v9").map(([label, target]) => (
              <button key={target} className={btnGhost} onClick={() => safeGo(target)}>{linkLabel(label, target)} →</button>))}><V9Page demo={demo} initialTab={section} /></PageShell>}
          {parentId === "settings" && subShell(
            childId === "php-manager" ? <PhpManagerPage demo={demo} role={role} websites={websites} refresh={refreshWebsites} />
            : childId === "ip-management" ? <IpManagementPage demo={demo} role={role} />
            : childId === "announcements" ? <AnnouncementsManager demo={demo} />
            : <SettingsSectionPage section={childId} demo={demo} role={role} websites={websites}
                refresh={refreshWebsites} serverIp={servers[0]?.ip ?? ""} currentUser={me}
                onEmailChanged={(email) => setMe((prev) => (prev ? { ...prev, email } : prev))} go={safeGo} />)}
          {!REAL_PAGES.includes(parentId) && <PlaceholderPage item={current} />}
          <footer className="mt-8 border-t border-slate-900/5 pt-4 text-[12px] leading-relaxed text-slate-400 dark:border-white/10">
            {brand.name} v{panelVersion} — {brand.milestone}.{demo ? " Showing demo data because the API is offline." : ""}<br />
            Dashboard icons: Microsoft Fluent Emoji (MIT) and Icons8 Flat Color, via Iconify. Product logos belong to their respective owners.
          </footer>
          </ErrorBoundary>
        </main>
      </div>
      <CommandPalette open={paletteOpen} onClose={() => setPaletteOpen(false)}
        demo={demo} go={safeGo} role={role} dark={dark}
        onToggleTheme={() => setDark(!dark)}
        onShowShortcuts={() => setShortcutsOpen(true)} />
      <ShortcutsHelpModal open={shortcutsOpen} onClose={() => setShortcutsOpen(false)} />
    </div>
  );
}

function OverviewPage({ o, servers, demo, go, dark, toggleTheme, websites = [] }: { o: Overview; servers: Server[]; demo: boolean; go: (p: string) => void; dark: boolean; toggleTheme: () => void; websites?: Website[] }) {
  const { t, formatNumber } = useI18n();
  const [metrics, setMetrics] = useState<SystemMetrics | null>(demo ? demoMetrics : null);
  const [msg, setMsg] = useState<Msg>(null);
  useEffect(() => {
    if (demo) return;
    let cancelled = false;
    const load = () => {
      api.systemMetrics()
        .then((r) => { if (!cancelled) setMetrics(r.data); })
        .catch((e) => { if (!cancelled) setMsg({ kind: "err", text: `Live metrics unavailable: ${errText(e)}` }); });
    };
    load();
    // Same 30s cadence as the stats rail, and the SAME metrics object
    // is passed to the rail — header, rail and Server Health can no
    // longer show different CPU values (v1.2.4).
    const id = window.setInterval(load, 30_000);
    return () => { cancelled = true; window.clearInterval(id); };
  }, [demo]);

  const liveServer = !demo && o.source === "real-local";
  // rc6 domains-count check: never display fewer domains/websites than
  // the actual websites list (backend overview totals can lag a create).
  const computedDomains = new Set(websites.flatMap((w) => [w.domain, ...(w.aliases ?? [])]).filter(Boolean)).size;
  const domainsTotal = Math.max(o.domains_total || 0, computedDomains);
  const websitesTotal = Math.max(o.websites_total || 0, websites.length);
  const cpu = metrics?.cpu_percent ?? o.avg_cpu_percent;
  const mem = metrics?.memory_percent ?? o.avg_memory_percent;
  const disk = metrics?.disk_percent ?? o.avg_disk_percent;

  // rc3: one compact stats strip, then the 7-per-row feature tiles
  // immediately — no long hero/resource sections pushing tiles down.
  // rc15 (Salman): tiles stay in the middle, right-side stats rail
  // (storage, health, email, counts, SSL, Docker, quick actions)
  // sticky on desktop, stacked below the tiles on tablet/mobile.
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] items-start gap-4 xl:grid-cols-[minmax(0,1fr)_330px]">
    <div className="min-w-0 space-y-4">
      <Banner msg={msg} />
      <div className={`${card} flex flex-wrap items-center gap-x-5 gap-y-3 px-4 py-3`}>
        <div className="flex items-center gap-2.5">
          <StockIcon slug="server-stack" size={34} />
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <span className="truncate text-[14px] font-extrabold tracking-tight">
                {metrics?.hostname ?? servers[0]?.hostname ?? "This server"}
              </span>
              {liveServer ? <Badge tone="teal">● Live</Badge> : <Badge tone="amber">{demo ? "Demo data" : "API data"}</Badge>}
            </div>
            <div className="truncate text-[12px] text-slate-500 dark:text-slate-400">
              {metrics ? `${metrics.os} · ${metrics.ip} · up ${fmtUptime(metrics.uptime_seconds)}` : `${o.servers_online} of ${o.servers_total} servers online`}
            </div>
          </div>
        </div>
        <div className="grid min-w-[min(300px,100%)] flex-1 grid-cols-3 gap-4">
          <Meter label="CPU avg" value={cpu} />
          <Meter label="Memory" value={mem} />
          <Meter label="Disk" value={disk} />
        </div>
        <div className="flex flex-wrap gap-1.5">
          <button className={btnPrimary} onClick={() => go("websites:add")}>+ {t("common.addWebsite")}</button>
          <button className={btnGhost} onClick={() => go("files")}>{t("nav.files")}</button>
          <button className={btnGhost} onClick={() => go("monitoring:service-monitor")}>Service Monitor</button>
        </div>
      </div>

      <StatStrip items={[
        { label: t("nav.websites"), value: formatNumber(websitesTotal), sub: `${formatNumber(domainsTotal)} ${t("nav.domains")}`, icon: "laptop" },
        { label: t("nav.databases"), value: formatNumber(o.databases_total), sub: "MariaDB", icon: "database" },
        { label: t("dash.mailboxes"), value: formatNumber(o.mailboxes_total), sub: t("nav.email"), icon: "mailbox" },
        { label: t("nav.backups"), value: formatNumber(o.backups_total), sub: `${formatNumber(o.containers_total)} Docker`, icon: "data-backup" },
      ]} />

      <DashboardTiles go={go} dark={dark} toggleTheme={toggleTheme} />

      {/* rc14: onboarding + security/server scores + activity +
          website health/clone/cache, below the 7-per-line tiles. */}
      <DashboardPowerPanel demo={demo} go={go} websites={websites} />

      <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 xl:grid-cols-2">
        <section className={`${card} min-w-0 overflow-hidden p-4`}>
          <div className="mb-2.5 flex items-center justify-between">
            <h2 className="text-[14.5px] font-extrabold tracking-tight">{t("dash.recentJobs")}</h2>
            <Badge tone={liveServer ? "teal" : "slate"}>{liveServer ? "live" : demo ? "demo" : "api"}</Badge>
          </div>
          {o.recent_jobs?.length ? (
            <ul className="divide-y divide-slate-900/5 dark:divide-white/5">
              {o.recent_jobs.slice(0, 6).map((j: Job) => (
                <li key={j.id} className="flex items-center justify-between gap-3 py-2">
                  <div className="min-w-0">
                    <div className="truncate text-[13px] font-semibold">{j.type}</div>
                    <div className="truncate text-[12px] text-slate-500 dark:text-slate-400">{j.target}{j.message ? ` · ${j.message}` : ""}</div>
                  </div>
                  <Badge tone={statusTone(j.status)}>{j.status}</Badge>
                </li>
              ))}
            </ul>
          ) : <p className="text-[13px] text-slate-500 dark:text-slate-400">No jobs yet. Creating a website or backup will appear here.</p>}
        </section>

        <section className={`${card} min-w-0 overflow-hidden p-4`}>
          <div className="mb-2.5 flex items-center justify-between">
            <h2 className="text-[14.5px] font-extrabold tracking-tight">{t("dash.serverHealth")}</h2>
            <button onClick={() => go("servers")} className="text-[12.5px] font-bold text-pine-700 hover:underline dark:text-mint-400">{t("dash.allServers")} →</button>
          </div>
          {servers.length ? (
            <ul className="divide-y divide-slate-900/5 dark:divide-white/5">
              {servers.map((srv) => {
                /* v1.2.4 CPU unified: the local server row reads the
                 * SAME refreshed metrics object as the header strip and
                 * stats rail. The servers list is fetched once at login,
                 * so its cpu_percent is a stale login-time sample that
                 * drifts away from the other two within 30 seconds. */
                const local = metrics && (srv.id === "srv_local" || srv.hostname === metrics.hostname);
                return (
                <li key={srv.id} className="grid items-center gap-3 py-2.5 sm:grid-cols-[1.2fr_1fr_1fr_1fr]">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <span className="truncate text-[13px] font-bold">{srv.name}</span>
                      <Badge tone={statusTone(srv.status)}>● {srv.status}</Badge>
                    </div>
                    <div className="truncate text-[12px] text-slate-500 dark:text-slate-400">{srv.hostname} · {srv.os}</div>
                  </div>
                  <Meter label="CPU avg" value={local ? metrics.cpu_percent : srv.cpu_percent} />
                  <Meter label="Memory" value={local ? metrics.memory_percent : srv.memory_percent} />
                  <Meter label="Disk" value={local ? metrics.disk_percent : srv.disk_percent} />
                </li>
                );
              })}
            </ul>
          ) : <p className="text-[13px] text-slate-500 dark:text-slate-400">No server data returned by the API yet.</p>}
          {metrics && (
            <p className="mt-2 border-t border-slate-900/5 pt-2.5 text-[12px] tabular-nums text-slate-500 dark:border-white/10 dark:text-slate-400">
              Memory {(metrics.memory_used_mb / 1024).toFixed(1)} / {(metrics.memory_total_mb / 1024).toFixed(1)} GB ·
              Disk {metrics.disk_used_gb.toFixed(1)} / {metrics.disk_total_gb.toFixed(1)} GB ·
              Load {metrics.load1.toFixed(2)} / {metrics.load5.toFixed(2)} / {metrics.load15.toFixed(2)}
            </p>
          )}
        </section>
      </div>
    </div>
    <div className="nice-scroll min-w-0 xl:sticky xl:top-[76px] xl:max-h-[calc(100dvh-92px)] xl:overflow-y-auto xl:pb-1 xl:pr-1">
      <DashboardRail demo={demo} go={go} overview={o} servers={servers} websites={websites} metrics={metrics} />
    </div>
    </div>
  );
}

function ServersPage({ servers, demo, refresh }: { servers: Server[]; demo: boolean; refresh: () => Promise<void> }) {
  return (
    <div className="space-y-4">
      {demo && <Banner msg={{ kind: "err", text: "Demo data — API offline. On a real install this shows your VPS." }} />}
      <StatStrip items={[
        { label: "Servers", value: String(servers.length), sub: `${servers.filter((x) => x.status === "online").length} online`, icon: "server-stack" },
        { label: "Highest CPU avg", value: `${Math.round(Math.max(0, ...servers.map((x) => x.cpu_percent || 0)))}%`, sub: "across all servers", icon: "bar-chart" },
        { label: "Highest memory", value: `${Math.round(Math.max(0, ...servers.map((x) => x.memory_percent || 0)))}%`, sub: "across all servers", icon: "devices" },
        { label: "Highest disk", value: `${Math.round(Math.max(0, ...servers.map((x) => x.disk_percent || 0)))}%`, sub: "watch above 85%", icon: "data-backup" },
      ]} />
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {servers.map((s) => (
          <article key={s.id} className={`${card} p-5`}>
            <div className="flex items-start justify-between">
              <div>
                <h2 className="text-[16px] font-bold tracking-tight">{s.name}</h2>
                <p className="text-[12.5px] text-slate-500 dark:text-slate-400">{s.hostname}</p>
              </div>
              <Badge tone={statusTone(s.status)}>● {s.status}</Badge>
            </div>
            <dl className="mt-4 grid grid-cols-2 gap-x-4 gap-y-2 text-[12.5px]">
              <dt className="text-slate-400">IP address</dt><dd className="text-right font-medium tabular-nums">{s.ip}</dd>
              <dt className="text-slate-400">Operating system</dt><dd className="text-right font-medium">{s.os}</dd>
              <dt className="text-slate-400">Region</dt><dd className="text-right font-medium">{s.region}</dd>
              <dt className="text-slate-400">Agent</dt><dd className="text-right font-medium">{s.agent_version ? `lirapanel-agent ${s.agent_version}` : "local"}</dd>
              <dt className="text-slate-400">Uptime</dt><dd className="text-right font-medium">{fmtUptime(s.uptime_seconds)}</dd>
            </dl>
            <div className="mt-4 space-y-2.5 border-t border-slate-900/5 pt-4 dark:border-white/10">
              <Meter label="CPU avg" value={s.cpu_percent} />
              <Meter label="Memory" value={s.memory_percent} />
              <Meter label="Disk" value={s.disk_percent} />
            </div>
          </article>
        ))}
        <article className="grid min-h-[220px] place-items-center rounded-2xl border-2 border-dashed border-slate-300 p-5 text-center dark:border-white/15">
          <div>
            <div className="flex justify-center"><StockIcon slug="devices" size={52} /></div>
            <div className="font-bold">Add more servers below</div>
            <p className="mx-auto mt-1 max-w-[280px] text-[12.5px] leading-relaxed text-slate-500 dark:text-slate-400">
              {brand.name} v{currentPanelVersion()} hosts on this VPS and can register remote servers with
              agent heartbeat + live metrics. Remote provisioning is next.
            </p>
          </div>
        </article>
      </div>
      <RemoteServers demo={demo} servers={servers} refresh={refresh} />
    </div>
  );
}

function BackupsPage({ websites, demo }: { websites: Website[]; demo: boolean }) {
  const [items, setItems] = useState<BackupResource[]>(demo ? demoBackups : []);
  const [loading, setLoading] = useState(!demo);
  const [msg, setMsg] = useState<Msg>(null);
  const [websiteId, setWebsiteId] = useState("");
  const [dbName, setDbName] = useState("");
  const [busy, setBusy] = useState("");
  const [query, setQuery] = useState("");
  const [restoreFor, setRestoreFor] = useState<BackupResource | null>(null);
  const [deleteFor, setDeleteFor] = useState<BackupResource | null>(null);

  useEffect(() => { if (!websiteId && websites.length) setWebsiteId(websites[0].id); }, [websites, websiteId]);

  const load = useCallback(async () => {
    const r = await api.backups();
    setItems(r.data ?? []);
  }, []);
  useEffect(() => {
    if (demo) return;
    load().catch((e) => setMsg({ kind: "err", text: errText(e) })).finally(() => setLoading(false));
  }, [demo, load]);

  async function act(key: string, fn: () => Promise<{ message?: string }>, okText: string) {
    if (demo) { setMsg(DEMO_MSG); return false; }
    setBusy(key); setMsg(null);
    try {
      const res = await fn();
      setMsg({ kind: "ok", text: res.message || okText });
      await load().catch(() => undefined);
      return true;
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); return false; }
    finally { setBusy(""); }
  }

  const sizeOf = (b: BackupResource): string => {
    const bytes = Number(b.fields?.size_bytes ?? b.fields?.size);
    if (Number.isFinite(bytes) && bytes > 0) return fmtBytes(bytes);
    const mb = Number(b.fields?.size_mb);
    if (Number.isFinite(mb) && mb > 0) return `${mb.toFixed(1)} MB`;
    return "—";
  };

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      <StatStrip items={[
        { label: "Backups stored", value: String(items.length), sub: "on this server", icon: "data-backup" },
        { label: "Completed", value: String(items.filter((b) => (fStr(b, "status") || "completed") === "completed").length), sub: "ready to restore", icon: "shield" },
        { label: "Websites covered", value: String(new Set(items.map((b) => fStr(b, "domain", "target", "website_id"))).size), sub: `of ${websites.length} websites`, icon: "laptop" },
        { label: "Off-server copy", value: "S3 / rclone", sub: "set up in Cache & Backups", icon: "cloud" },
      ]} />
      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Create backup</h2>
        <p className="mb-4 text-[12.5px] text-slate-500 dark:text-slate-400">Backs up the website files on this server. Add a database name to include a MariaDB dump.</p>
        <form onSubmit={async (e) => {
          e.preventDefault();
          const ok = await act("create", () => api.createBackup(websiteId, dbName.trim() || undefined), "Backup created.");
          if (ok) setDbName("");
        }} className="flex flex-wrap items-end gap-3">
          <label className="min-w-[220px] flex-1"><span className={labelCls}>Website</span>
            <select required value={websiteId} onChange={(e) => setWebsiteId(e.target.value)} className={inputCls}>
              {websites.length ? websites.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>)
                : <option value="">No websites yet</option>}
            </select></label>
          <label className="min-w-[200px] flex-1"><span className={labelCls}>Database name (optional)</span>
            <input value={dbName} onChange={(e) => setDbName(e.target.value)} placeholder="e.g. myapp_db" className={inputCls} /></label>
          <button className={btnPrimary} disabled={busy === "create" || !websiteId}>{busy === "create" ? "Backing up…" : "Create backup"}</button>
        </form>
      </section>

      <section className={`${card} overflow-hidden`}>
        <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
          <h2 className="text-[15px] font-extrabold tracking-tight">Backup history</h2>
          <Badge tone="teal">{items.filter((b) => !query.trim() || fStr(b, "domain", "target").toLowerCase().includes(query.trim().toLowerCase())).length} of {items.length}</Badge>
          <span className="ml-auto"><SearchInput value={query} onChange={setQuery} placeholder="Search by website…" /></span>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[720px] text-left text-[13.5px]">
            {tableHead(["Target", "Size", "Status", "Created", "Actions"])}
            <tbody>
              {loading ? emptyRow(5, "Loading backups…")
                : items.filter((b) => !query.trim() || fStr(b, "domain", "target").toLowerCase().includes(query.trim().toLowerCase())).length
                  ? items.filter((b) => !query.trim() || fStr(b, "domain", "target").toLowerCase().includes(query.trim().toLowerCase())).map((b) => (
                  <tr key={b.id} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                    <td className={`${tdCls} font-semibold`}>{fStr(b, "domain", "target", "website_domain", "website_id") || b.id}
                      {fStr(b, "database_name") && <div className="text-[12px] font-normal text-slate-500 dark:text-slate-400">+ database {fStr(b, "database_name")}</div>}</td>
                    <td className={`${tdCls} tabular-nums`}>{sizeOf(b)}</td>
                    <td className={tdCls}><Badge tone={statusTone(fStr(b, "status") || "completed")}>{fStr(b, "status") || "completed"}</Badge></td>
                    <td className={tdCls}>{fmtDate(b.created_at || fStr(b, "created_at"))}</td>
                    <td className={tdCls}>
                      <div className="flex flex-wrap gap-1.5">
                        <button className={btnGhost} onClick={() => setRestoreFor(b)}>Restore</button>
                        <button className={btnDanger} onClick={() => setDeleteFor(b)}>Delete</button>
                      </div>
                    </td>
                  </tr>
                )) : emptyRow(5, query ? `No backup matches “${query.trim()}”.` : "No backups yet. Create your first one above — before your next big change.")}
            </tbody>
          </table>
        </div>
      </section>

      {restoreFor && (
        <ConfirmModal title="Restore this backup?" confirmLabel="Restore backup" busy={busy === "restore"}
          body={`Files for ${fStr(restoreFor, "domain", "target") || restoreFor.id} will be overwritten with the backup contents. Current files changed since the backup will be lost.`}
          onCancel={() => setRestoreFor(null)}
          onConfirm={async () => { if (await act("restore", () => api.restoreBackup(restoreFor.id), "Backup restored.")) setRestoreFor(null); }} />
      )}
      {deleteFor && (
        <ConfirmModal title="Delete this backup?" confirmLabel="Delete backup" busy={busy === "delete"}
          body="The backup archive will be removed from this server permanently."
          onCancel={() => setDeleteFor(null)}
          onConfirm={async () => { if (await act("delete", () => api.deleteBackup(deleteFor.id), "Backup deleted.")) setDeleteFor(null); }} />
      )}
    </div>
  );
}

function CronPage({ demo }: { demo: boolean }) {
  const [items, setItems] = useState<CronJob[]>(demo ? demoCron : []);
  const [loading, setLoading] = useState(!demo);
  const [msg, setMsg] = useState<Msg>(null);
  const [schedule, setSchedule] = useState("0 3 * * *");
  const [command, setCommand] = useState("");
  const [busy, setBusy] = useState("");
  const [deleteFor, setDeleteFor] = useState<CronJob | null>(null);
  const [query, setQuery] = useState("");
  const shownJobs = items.filter((c) => !query.trim() || `${c.schedule} ${c.command}`.toLowerCase().includes(query.trim().toLowerCase()));

  const load = useCallback(async () => {
    const r = await api.cronJobs();
    setItems(r.data ?? []);
  }, []);
  useEffect(() => {
    if (demo) return;
    load().catch((e) => setMsg({ kind: "err", text: errText(e) })).finally(() => setLoading(false));
  }, [demo, load]);

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      <StatStrip items={[
        { label: "Cron jobs", value: String(items.length), sub: "scheduled on this server", icon: "alarm" },
        { label: "Format", value: "5-field", sub: "minute hour day month weekday", icon: "calendar" },
        { label: "Server time", value: new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }), sub: "your browser clock", icon: "stopwatch" },
        { label: "Common use", value: "Nightly 03:00", sub: "backups & WordPress cron", icon: "data-backup" },
      ]} />
      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Add cron job</h2>
        <p className="mb-4 text-[12.5px] text-slate-500 dark:text-slate-400">
          Standard 5-field schedule: minute hour day month weekday. Example <code className="font-semibold">0 3 * * *</code> = every day at 03:00 server time.
        </p>
        <form onSubmit={async (e) => {
          e.preventDefault();
          if (demo) { setMsg(DEMO_MSG); return; }
          setBusy("create"); setMsg(null);
          try {
            const res = await api.createCronJob(schedule.trim(), command.trim());
            setMsg({ kind: "ok", text: res.message || "Cron job added." });
            setCommand("");
            await load().catch(() => undefined);
          } catch (err) { setMsg({ kind: "err", text: errText(err) }); }
          finally { setBusy(""); }
        }} className="flex flex-wrap items-end gap-3">
          <label className="w-[180px]"><span className={labelCls}>Schedule</span>
            <input required value={schedule} onChange={(e) => setSchedule(e.target.value)} placeholder="0 3 * * *" className={`${inputCls} font-mono`} /></label>
          <label className="min-w-[260px] flex-1"><span className={labelCls}>Command</span>
            <input required value={command} onChange={(e) => setCommand(e.target.value)} placeholder="/usr/bin/php /var/www/example.com/cron.php" className={`${inputCls} font-mono`} /></label>
          <button className={btnPrimary} disabled={busy === "create"}>{busy === "create" ? "Adding…" : "Add cron job"}</button>
        </form>
        <div className="mt-3 flex flex-wrap items-center gap-1.5">
          <span className="text-[12px] font-bold text-slate-400">Presets:</span>
          {[["Every minute", "* * * * *"], ["Every 5 minutes", "*/5 * * * *"], ["Hourly", "0 * * * *"],
            ["Daily 03:00", "0 3 * * *"], ["Weekly (Sun 03:00)", "0 3 * * 0"], ["Monthly (1st 03:00)", "0 3 1 * *"]].map(([label, expr]) => (
            <button key={expr} type="button" onClick={() => setSchedule(expr)}
              className={`rounded-full px-2.5 py-1 text-[12px] font-semibold ring-1 transition ${
                schedule === expr ? "bg-teal-500/15 text-pine-800 ring-mint-500/50 dark:text-mint-400"
                  : "bg-white text-slate-600 ring-slate-900/10 hover:bg-sand-100 dark:bg-white/[.04] dark:text-slate-300 dark:ring-white/15"}`}>
              {label} <span className="font-mono text-[11px] opacity-70">{expr}</span>
            </button>
          ))}
        </div>
      </section>

      <section className={`${card} overflow-hidden`}>
        <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
          <h2 className="text-[15px] font-extrabold tracking-tight">Scheduled jobs</h2>
          <Badge tone="teal">{shownJobs.length} of {items.length}</Badge>
          <span className="ml-auto"><SearchInput value={query} onChange={setQuery} placeholder="Search schedule or command…" /></span>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[640px] text-left text-[13.5px]">
            {tableHead(["Schedule", "Command", "Actions"])}
            <tbody>
              {loading ? emptyRow(3, "Loading cron jobs…")
                : shownJobs.length ? shownJobs.map((c) => (
                  <tr key={c.id} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                    <td className={`${tdCls} whitespace-nowrap font-mono font-semibold`}>{c.schedule}</td>
                    <td className={`${tdCls} break-all font-mono text-[12.5px]`}>{c.command}</td>
                    <td className={tdCls}><button className={btnDanger} onClick={() => setDeleteFor(c)}>Delete</button></td>
                  </tr>
                )) : emptyRow(3, query ? `No cron job matches “${query.trim()}”.` : "No cron jobs yet. Add one above — nightly backups are a good first job.")}
            </tbody>
          </table>
        </div>
      </section>

      {deleteFor && (
        <ConfirmModal title="Delete this cron job?" confirmLabel="Delete cron job" busy={busy === "delete"}
          body={`${deleteFor.schedule}  ${deleteFor.command}`}
          onCancel={() => setDeleteFor(null)}
          onConfirm={async () => {
            if (demo) { setMsg(DEMO_MSG); setDeleteFor(null); return; }
            setBusy("delete"); setMsg(null);
            try {
              const res = await api.deleteCronJob(deleteFor.id);
              setMsg({ kind: "ok", text: res.message || "Cron job deleted." });
              setDeleteFor(null);
              await load().catch(() => undefined);
            } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
            finally { setBusy(""); }
          }} />
      )}
    </div>
  );
}

function PlaceholderPage({ item }: { item: NavItem }) {
  return (
    <section className={`${card} mx-auto max-w-[680px] p-8 text-center sm:p-12`}>
      <div className="flex justify-center"><StockIcon slug={NAV_ICON[item.id] ?? "gear"} size={56} /></div>
      <h2 className="mt-5 text-[22px] font-bold tracking-tight">{item.label}</h2>
      
      <p className="mx-auto mt-4 max-w-[480px] text-[14px] leading-relaxed text-slate-500 dark:text-slate-400">{item.blurb}</p>
    </section>
  );
}

