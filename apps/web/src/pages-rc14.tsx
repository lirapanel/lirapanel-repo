// SPDX-License-Identifier: AGPL-3.0-only
// rc14 power features: command palette (Ctrl+K global search + quick
// actions), notifications bell, onboarding checklist, activity timeline,
// security score, server health score, website health + clone/staging +
// cache purge, and the keyboard-shortcuts help modal.
//
// Contract (backend built in parallel):
//   GET  /api/v1/search?q=            {data:{results:[{type,id,title,subtitle,page}]}}
//   GET  /api/v1/notifications        {data:{items:[{id,kind,level,title,body,page}],unread_count}}
//   POST /api/v1/notifications/read   {ids}
//   GET  /api/v1/activity             {data:[...]}
//   GET  /api/v1/onboarding           {data:{items:[{id,label,done,page,hint}],percent}}
//   GET  /api/v1/security/score       {data:{score,grade,checks,recommendations}}
//   GET  /api/v1/server/health-score  {data:{score,checks,recommendations}}
//   GET  /api/v1/websites/{id}/health {data:{score,checks}}
//   POST /api/v1/websites/{id}/clone  {domain}
//   POST /api/v1/websites/{id}/cache/purge
//
// Demo mode: every component takes a `demo` prop and only then uses the
// labelled sample data below (always badged "Demo data"). On a real
// install a failed request shows an honest error + Retry — never demo
// data. Light/day is the default everywhere; `dark:` variants apply
// only after the user selects Dark (see theme.ts). No Marketplace menu.
import {
  useCallback, useEffect, useMemo, useRef, useState,
  type FormEvent, type KeyboardEvent as ReactKeyboardEvent, type ReactNode,
} from "react";
import {
  api, type ActivityItem, type OnboardingResponse, type PanelNotification,
  type PanelRole, type ScoreCheck, type ScoreRecommendation,
  type SearchResult, type SecurityScore, type ServerHealthScore,
  type Website, type WebsiteHealth,
} from "./api";
import { NAV_ICON, SECTION_ICON, StockIcon, TILE_ICON } from "./stock-icons";
import { TILE_SECTIONS } from "./pages-rc2";
import { SUBMENUS, childrenFor } from "./pages-rc8";
import { useI18n } from "./i18n";
import {
  Badge, Modal, SkeletonRows, btnAccent, btnGhost, btnPrimary, card,
  errText, inputCls, labelCls, noteCls,
} from "./ui";

type Go = (page: string) => void;

/* ---------------- shared bits ---------------- */

export function DemoBadge() {
  const { t } = useI18n();
  return <Badge tone="amber">{t("header.demoData")}</Badge>;
}

function CardHead({ icon, title, sub, demo, action }: {
  icon: string; title: string; sub?: string; demo?: boolean; action?: ReactNode;
}) {
  return (
    <div className="mb-3 flex items-center gap-2.5">
      <span className="grid h-9 w-9 shrink-0 place-items-center rounded-[10px] bg-sand-50 ring-1 ring-slate-900/[.06] dark:bg-white/[.05] dark:ring-white/10">
        <StockIcon slug={icon} size={24} />
      </span>
      <div className="min-w-0 flex-1">
        <h3 className="truncate text-[14.5px] font-extrabold tracking-tight">{title}</h3>
        {sub && <p className="truncate text-[12px] text-slate-500 dark:text-slate-400">{sub}</p>}
      </div>
      {demo && <DemoBadge />}
      {action}
    </div>
  );
}

function LoadError({ text, retry }: { text: string; retry: () => void }) {
  return (
    <div role="alert" className="rounded-xl bg-red-500/[.07] px-3.5 py-3 ring-1 ring-red-600/20">
      <p className="text-[13px] font-medium leading-snug text-red-700 dark:text-red-300">{text}</p>
      <button type="button" className={`${btnGhost} mt-2`} onClick={retry}>Retry</button>
    </div>
  );
}

/** Fetch-on-mount with demo fallback (demo prop only) + honest error. */
function useLoad<T>(demo: boolean, demoData: T, fetcher: () => Promise<T>, deps: unknown[] = []) {
  const [data, setData] = useState<T | null>(demo ? demoData : null);
  const [loading, setLoading] = useState(!demo);
  const [error, setError] = useState("");
  const fetchRef = useRef(fetcher);
  fetchRef.current = fetcher;
  const demoRef = useRef(demoData);
  demoRef.current = demoData;
  const reload = useCallback(async () => {
    if (demo) { setData(demoRef.current); setLoading(false); setError(""); return; }
    setLoading(true); setError("");
    try { setData(await fetchRef.current()); }
    catch (e) { setError(errText(e)); }
    finally { setLoading(false); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [demo, ...deps]);
  useEffect(() => { void reload(); }, [reload]);
  return { data, setData, loading, error, reload };
}

const clampScore = (n: unknown): number =>
  Math.max(0, Math.min(100, Math.round(Number(n) || 0)));
const scoreTone = (s: number) => (s >= 80 ? "green" : s >= 55 ? "amber" : "red");
const scoreColor = (s: number) => (s >= 80 ? "#14806f" : s >= 55 ? "#d97706" : "#dc2626");

export function ScoreRing({ score, grade, size = 84 }: { score: number; grade?: string; size?: number }) {
  const s = clampScore(score);
  const r = 34, c = 2 * Math.PI * r;
  return (
    <div className="relative shrink-0" style={{ width: size, height: size }}
      role="img" aria-label={`Score ${s} out of 100${grade ? `, grade ${grade}` : ""}`}>
      <svg viewBox="0 0 84 84" width={size} height={size} className="-rotate-90">
        <circle cx="42" cy="42" r={r} fill="none" strokeWidth="8"
          className="stroke-slate-200 dark:stroke-white/10" />
        <circle cx="42" cy="42" r={r} fill="none" strokeWidth="8" strokeLinecap="round"
          stroke={scoreColor(s)} strokeDasharray={c}
          strokeDashoffset={c - (c * s) / 100} className="score-ring-arc" />
      </svg>
      <div className="absolute inset-0 grid place-items-center text-center">
        <div>
          <div className="text-[22px] font-extrabold leading-none tracking-tight tabular-nums">{s}</div>
          <div className="mt-0.5 text-[10px] font-bold uppercase tracking-wider text-slate-400">
            {grade ? `Grade ${grade}` : "/ 100"}
          </div>
        </div>
      </div>
    </div>
  );
}

interface NormCheck { label: string; ok: boolean | null; detail: string; page?: string }
function normCheck(ch: ScoreCheck): NormCheck {
  const label = String(ch.label ?? ch.name ?? ch.title ?? ch.id ?? "Check");
  let ok: boolean | null = null;
  if (typeof ch.ok === "boolean") ok = ch.ok;
  else if (typeof ch.passed === "boolean") ok = ch.passed;
  else if (ch.status) {
    const v = String(ch.status).toLowerCase();
    if (["pass", "passed", "ok", "good", "healthy", "active", "success", "true"].includes(v)) ok = true;
    else if (["fail", "failed", "bad", "critical", "error", "inactive", "false"].includes(v)) ok = false;
    else if (["warn", "warning", "partial"].includes(v)) ok = null;
  }
  let detail = String(ch.detail ?? ch.message ?? ch.hint ?? ch.description ?? "");
  if (ch.points !== undefined && ch.max !== undefined) {
    detail = detail ? `${detail} · ${ch.points}/${ch.max} pts` : `${ch.points}/${ch.max} pts`;
  }
  return { label, ok, detail, page: ch.page };
}

function CheckList({ checks, go, limit = 6 }: { checks: ScoreCheck[]; go?: Go; limit?: number }) {
  const [expanded, setExpanded] = useState(false);
  const rows = (checks ?? []).map(normCheck);
  if (!rows.length) return <p className={noteCls}>No checks reported yet.</p>;
  const shown = expanded ? rows : rows.slice(0, limit);
  return (
    <div>
      <ul className="divide-y divide-slate-900/[.05] dark:divide-white/[.06]">
        {shown.map((r, i) => (
          <li key={`${r.label}-${i}`} className="flex items-start gap-2.5 py-2">
            <span aria-hidden className={`mt-px grid h-5 w-5 shrink-0 place-items-center rounded-full text-[11px] font-extrabold ring-1 ${
              r.ok === true
                ? "bg-emerald-500/10 text-emerald-700 ring-emerald-600/25 dark:text-emerald-300"
                : r.ok === false
                  ? "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300"
                  : "bg-amber-500/10 text-amber-700 ring-amber-600/25 dark:text-amber-300"}`}>
              {r.ok === true ? "✓" : r.ok === false ? "✕" : "!"}
            </span>
            <div className="min-w-0 flex-1">
              {r.page && go ? (
                <button type="button" onClick={() => go(r.page!)}
                  className="text-left text-[13px] font-semibold leading-snug hover:text-pine-700 hover:underline dark:hover:text-mint-300">
                  {r.label}
                </button>
              ) : (
                <span className="text-[13px] font-semibold leading-snug">{r.label}</span>
              )}
              {r.detail && <p className="text-[12px] leading-snug text-slate-500 dark:text-slate-400">{r.detail}</p>}
            </div>
            <span className="sr-only">{r.ok === true ? "Passed" : r.ok === false ? "Failed" : "Needs attention"}</span>
          </li>
        ))}
      </ul>
      {rows.length > limit && (
        <button type="button" className={`${btnGhost} mt-2`} onClick={() => setExpanded((v) => !v)}
          aria-expanded={expanded}>
          {expanded ? "Show fewer checks" : `Show all ${rows.length} checks`}
        </button>
      )}
    </div>
  );
}

function RecommendationList({ items, go }: { items?: ScoreRecommendation[]; go?: Go }) {
  const rows = (items ?? []).map((r) =>
    typeof r === "string"
      ? { text: r, page: undefined as string | undefined }
      : { text: String(r.title ?? r.label ?? r.text ?? r.message ?? r.hint ?? ""), page: r.page },
  ).filter((r) => r.text);
  if (!rows.length) return null;
  return (
    <div className="mt-3 rounded-xl bg-amber-500/[.07] px-3.5 py-3 ring-1 ring-amber-600/20">
      <p className="mb-1.5 text-[11px] font-extrabold uppercase tracking-wider text-amber-700 dark:text-amber-300">
        Recommendations
      </p>
      <ul className="space-y-1.5">
        {rows.map((r, i) => (
          <li key={i} className="flex gap-2 text-[12.5px] leading-snug text-slate-600 dark:text-slate-300">
            <span aria-hidden className="shrink-0 font-bold text-amber-600 dark:text-amber-400">→</span>
            {r.page && go ? (
              <button type="button" onClick={() => go(r.page!)}
                className="text-left font-semibold hover:text-pine-700 hover:underline dark:hover:text-mint-300">
                {r.text}
              </button>
            ) : <span>{r.text}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}

/* ---------------- demo data (labelled, demo prop only) ---------------- */

const ago = (mins: number) => new Date(Date.now() - mins * 60000).toISOString();

const demoOnboarding: OnboardingResponse = {
  percent: 60,
  items: [
    { id: "website", label: "Add your first website", done: true, page: "websites:add", hint: "Domain + web root in one step" },
    { id: "ssl", label: "Issue free SSL (HTTPS)", done: true, page: "websites:ssl", hint: "Let's Encrypt per website" },
    { id: "email", label: "Create a mailbox", done: true, page: "email:accounts", hint: "Then publish DKIM/SPF/DMARC" },
    { id: "backup", label: "Take your first backup", done: false, page: "backups", hint: "Files + database, one click" },
    { id: "2fa", label: "Turn on two-factor login", done: false, page: "security:2fa", hint: "Authenticator app + recovery codes" },
  ],
};

const demoActivity: ActivityItem[] = [
  { id: "act_demo1", kind: "website.create", title: "Website created", subtitle: "demo-shop.example.com", actor: "admin@lirapanel.local", created_at: ago(35), page: "websites:all" },
  { id: "act_demo2", kind: "ssl.issue", title: "SSL certificate issued", subtitle: "demo-shop.example.com · Let's Encrypt", actor: "admin@lirapanel.local", created_at: ago(180), page: "websites:ssl" },
  { id: "act_demo3", kind: "backup.create", title: "Backup completed", subtitle: "demo-blog.example.com · 188 MB", actor: "system", created_at: ago(420), page: "backups" },
  { id: "act_demo4", kind: "mailbox.create", title: "Mailbox created", subtitle: "hello@demo-shop.example.com", actor: "admin@lirapanel.local", created_at: ago(1500), page: "email:accounts" },
  { id: "act_demo5", kind: "login", title: "Admin signed in", subtitle: "Demo session", actor: "admin@lirapanel.local", created_at: ago(2900), page: "security:audit" },
];

const demoSecurityScore: SecurityScore = {
  score: 72, grade: "C",
  checks: [
    { id: "2fa", label: "Two-factor authentication", ok: false, detail: "Not enabled for the admin account", page: "security:2fa" },
    { id: "firewall", label: "Firewall (UFW) active", ok: true, detail: "Only panel + web + mail ports open", page: "security:firewall" },
    { id: "fail2ban", label: "Fail2ban jails running", ok: true, detail: "SSH + panel login jails", page: "security:firewall" },
    { id: "ssl", label: "Panel served over HTTPS", ok: true, detail: "Panel domain certificate valid", page: "settings:panel-domain" },
    { id: "updates", label: "System updates pending", ok: false, detail: "Sample demo finding", page: "platform-v9" },
  ],
  recommendations: [
    { text: "Enable 2FA for the admin account", page: "security:2fa" },
    "Keep the panel on its own subdomain with SSL",
  ],
};

const demoServerHealth: ServerHealthScore = {
  score: 88, grade: "B",
  checks: [
    { id: "cpu", label: "CPU headroom", ok: true, detail: "24% average load" },
    { id: "memory", label: "Memory headroom", ok: true, detail: "46% used" },
    { id: "disk", label: "Disk space", ok: true, detail: "38% used — watch above 85%" },
    { id: "services", label: "Core services running", ok: true, detail: "Nginx, PHP-FPM, MariaDB active" },
    { id: "backups", label: "Recent backup present", ok: false, detail: "Sample demo finding — schedule nightly backups", page: "cache-backups" },
  ],
  recommendations: ["Add an off-server (S3) backup destination"],
};

const demoWebsiteHealth: WebsiteHealth = {
  score: 84, grade: "B",
  checks: [
    { id: "ssl", label: "HTTPS certificate valid", ok: true, detail: "Let's Encrypt, auto-renew on" },
    { id: "php", label: "Supported PHP version", ok: true, detail: "PHP 8.3" },
    { id: "disk", label: "Disk usage healthy", ok: true, detail: "1.2 GB in web root" },
    { id: "backup", label: "Backed up in last 7 days", ok: false, detail: "Sample demo finding", page: "backups" },
  ],
  recommendations: [{ text: "Take a backup before updating plugins", page: "backups" }],
};

const demoNotifications: PanelNotification[] = [
  { id: "ntf_demo1", kind: "backup", level: "success", title: "Backup completed", body: "demo-blog.example.com backup finished (demo).", page: "backups", read: false, created_at: ago(42) },
  { id: "ntf_demo2", kind: "security", level: "warning", title: "2FA is not enabled", body: "Protect the admin login with two-factor authentication.", page: "security:2fa", read: false, created_at: ago(300) },
  { id: "ntf_demo3", kind: "ssl", level: "info", title: "SSL renews soon", body: "demo-shop.example.com certificate renews automatically.", page: "websites:ssl", read: true, created_at: ago(1600) },
];

const demoSearchResults: SearchResult[] = [
  { type: "website", id: "web_1", title: "demo-shop.example.com", subtitle: "Website · PHP 8.3 · SSL on (demo)", page: "websites:all" },
  { type: "website", id: "web_2", title: "demo-blog.example.com", subtitle: "Website · PHP 8.3 (demo)", page: "websites:all" },
  { type: "domain", id: "dom_demo1", title: "demo-agency.example.com", subtitle: "Domain (demo)", page: "domains:all" },
  { type: "database", id: "db_demo1", title: "demo_shop", subtitle: "MariaDB database (demo)", page: "databases:all" },
  { type: "mailbox", id: "mbx_demo1", title: "hello@demo-shop.example.com", subtitle: "Mailbox (demo)", page: "email:accounts" },
  { type: "account", id: "usr_customer", title: "Demo Customer", subtitle: "customer@lirapanel.local (demo)", page: "users" },
  { type: "ticket", id: "tkt_demo1", title: "How do I point my domain here?", subtitle: "Support ticket · open (demo)", page: "support" },
];

/* ---------------- command palette (Ctrl+K) ---------------- */

interface QuickAction {
  id: string; label: string; hint: string; icon: string;
  keywords: string; page?: string; run?: () => void; adminOnly?: boolean;
  /** Shown when the palette opens with an empty query. */
  quick?: boolean;
}

/* v1.2.4: the Ctrl+K index covers EVERY page/feature, not a short
 * hand-picked list. It is built from the same sources the UI itself
 * uses — dashboard feature tiles (105), sidebar submenus, top-level
 * pages and the tabbed Platform & Security / API pages (incl.
 * Versions & Updates) — so a new page added there is searchable
 * automatically. Entries are role-filtered to the caller's sidebar. */
const PALETTE_PARENTS: Record<PanelRole, string[] | null> = {
  super_admin: null, // everything
  reseller: ["overview", "users", "websites", "domains", "email", "dns",
    "files", "databases", "ftp", "applications", "backups", "cron",
    "support", "security", "settings"],
  customer: ["overview", "websites", "domains", "dns", "email", "files",
    "databases", "ftp", "applications", "backups", "cron", "support",
    "security", "settings"],
};
const PARENT_LABEL: Record<string, string> = {
  overview: "Dashboard", websites: "Websites", files: "File Manager",
  databases: "Databases", domains: "Domains", email: "Email", dns: "DNS",
  ftp: "FTP", applications: "Applications", docker: "Docker",
  developer: "Developer", backups: "Backups", "cache-backups": "Cache & Backups",
  cron: "Cron", servers: "Servers", monitoring: "Monitoring",
  security: "Security", users: "Customers", resellers: "Resellers",
  support: "Support", "plugins-remote": "Plugins & Remote",
  api: "API & Branding", platform: "Platform",
  "platform-v9": "Platform & Security", settings: "Settings",
};

function paletteIndex(role: PanelRole): QuickAction[] {
  const allowed = PALETTE_PARENTS[role];
  const out: QuickAction[] = [];
  const seen = new Set<string>();
  const push = (a: QuickAction) => {
    if (!a.page) return;
    const parent = a.page.split(/[:#]/)[0];
    if (allowed && !allowed.includes(parent)) return;
    const child = a.page.includes(":") ? a.page.split(":")[1].split("#")[0] : "";
    if (child && SUBMENUS[parent]
      && !childrenFor(parent, role).some((ch) => ch.id === child)) return;
    const key = `${a.label.toLowerCase()}|${a.page}`;
    if (seen.has(key)) return;
    seen.add(key);
    out.push(a);
  };
  // 1) Every dashboard feature tile, targeting its tab/section.
  for (const section of TILE_SECTIONS) {
    for (const tile of section.tiles) {
      if (!tile.page) continue;
      push({
        id: `tile-${section.id}-${tile.label}`, label: tile.label,
        hint: `${section.title} — ${tile.desc}`,
        icon: TILE_ICON[`${section.id}:${tile.label}`] ?? SECTION_ICON[section.id] ?? "gear",
        keywords: `${tile.keywords ?? ""} ${section.title}`, page: tile.page,
      });
    }
  }
  // 2) Every sidebar submenu page.
  for (const parent of Object.keys(SUBMENUS)) {
    for (const ch of childrenFor(parent, role)) {
      push({
        id: `nav-${parent}-${ch.id}`,
        label: `${PARENT_LABEL[parent] ?? parent} › ${ch.label}`,
        hint: ch.blurb, icon: NAV_ICON[parent] ?? "gear",
        keywords: `${parent} ${ch.id.replace(/-/g, " ")}`,
        page: `${parent}:${ch.id}`,
      });
    }
  }
  // 3) Top-level pages + tabbed pages not covered above.
  const extra: [string, string, string, string][] = [
    ["Dashboard", "All features, server health and recent jobs", "overview", "home overview health"],
    ["Servers", "This VPS and registered remote servers", "servers", "vps remote agent"],
    ["Cron Jobs", "Scheduled commands", "cron", "crontab schedule"],
    ["Resellers", "Reseller accounts", "resellers", "reseller accounts"],
    ["Platform & Security", "mTLS, store, signing, versions", "platform-v9", "platform security"],
    ["Agent mTLS", "Agent certificates, CA rotation", "platform-v9#mtls", "mtls certificate"],
    ["Store Backend", "JSON store or PostgreSQL status", "platform-v9#store", "postgres store database backend"],
    ["SSO Verify", "Test SSO ID-token verification (JWKS)", "platform-v9#sso", "sso oidc jwks token verify"],
    ["Plugin Signing", "Trusted publishers, sign manifests", "platform-v9#signing", "signing publisher"],
    ["Versions & Updates", "Panel version, dependencies, update check", "platform-v9#versions", "version update upgrade panel version"],
    ["Config Export / Import", "Encrypted panel config backup", "platform-v9#config", "export import migrate config"],
    ["White-Label Branding", "Panel name, logo text, colours", "api#branding", "branding white label"],
    ["API Tokens & CLI", "Scoped tokens for automation", "api#tokens", "api token cli"],
    ["Sessions", "Active login sessions", "api#sessions", "sessions login devices"],
    ["Email Tools", "Deliverability, logs, rate limits", "api#email", "email deliverability logs"],
    ["Security Checks", "Integrity and malware checks", "api#security", "integrity malware modsecurity"],
    ["Resource Usage", "Disk usage vs plan", "api#usage", "usage disk quota"],
    ["Install Command", "Pick features, copy the install command", "platform:install-command", "install command builder features"],
    ["Announcements", "Notices on customer dashboards", "settings:announcements", "announcement notice"],
  ];
  for (const [label, hint, page, keywords] of extra) {
    push({
      id: `page-${page}`, label, hint,
      icon: NAV_ICON[page.split(/[:#]/)[0]] ?? "gear", keywords, page,
    });
  }
  return out;
}

const SEARCH_TYPE_ICON: Record<string, string> = {
  website: "laptop", domain: "globe", database: "database", mailbox: "mailbox",
  email: "mailbox", account: "customers", customer: "customers", reseller: "reseller",
  ticket: "tickets", backup: "data-backup", server: "server-stack",
  dns: "satellite", ftp: "folder-open", app: "package", application: "package",
  cron: "calendar", file: "folder",
};

export function CommandPalette({ open, onClose, demo, go, role = "super_admin", dark, onToggleTheme, onShowShortcuts }: {
  open: boolean; onClose: () => void; demo: boolean; go: Go;
  role?: PanelRole; dark?: boolean;
  onToggleTheme?: () => void; onShowShortcuts?: () => void;
}) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<SearchResult[]>([]);
  const [searching, setSearching] = useState(false);
  const [searchError, setSearchError] = useState("");
  const [active, setActive] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLUListElement>(null);
  const seqRef = useRef(0);

  const actions = useMemo<QuickAction[]>(() => [
    { id: "add-website", label: "Add website", hint: "Create a site + web root", icon: "page", keywords: "new site domain create", page: "websites:add" },
    { id: "websites", label: "Websites", hint: "All sites, PHP, SSL", icon: "laptop", keywords: "sites hosting", page: "websites:all" },
    { id: "files", label: "File Manager", hint: "Upload, edit, compress", icon: "folder", keywords: "files upload ftp", page: "files" },
    { id: "databases", label: "Databases", hint: "MariaDB + phpMyAdmin", icon: "database", keywords: "mysql mariadb phpmyadmin sql", page: "databases:all" },
    { id: "email", label: "Email accounts", hint: "Mailboxes + webmail", icon: "mailbox", keywords: "mail mailbox webmail", page: "email:accounts" },
    { id: "dns", label: "DNS records", hint: "Zones + records", icon: "satellite", keywords: "dns zone a mx txt", page: "dns:records" },
    { id: "applications", label: "Applications", hint: "WordPress + CMS catalog", icon: "shop", keywords: "wordpress install cms app catalog", page: "applications:catalog" },
    { id: "backups", label: "Backups", hint: "Create + restore", icon: "data-backup", keywords: "backup restore snapshot", page: "backups" },
    { id: "security", label: "Security", hint: "2FA, firewall, audit", icon: "shield", keywords: "2fa firewall fail2ban ssh audit", page: "security:overview" },
    { id: "activity", label: "Recent activity", hint: "Audit log + login history", icon: "timeline", keywords: "activity audit history login", page: "security:audit" },
    { id: "support", label: "Support", hint: "Tickets + replies", icon: "tickets", keywords: "ticket help support", page: "support" },
    { id: "docker", label: "Docker stacks", hint: "Compose stacks + containers", icon: "docker", keywords: "docker container compose", page: "docker:stacks", adminOnly: true },
    { id: "monitor", label: "Service Monitor", hint: "CPU, memory, disk, traffic", icon: "bar-chart", keywords: "monitor metrics cpu health", page: "monitoring:service-monitor", adminOnly: true },
    { id: "customers", label: "Customers", hint: "Accounts + plans", icon: "customers", keywords: "users accounts plans clients", page: "users", adminOnly: true },
    { id: "versions", label: "Versions & Updates", hint: "Panel version + update check", icon: "gear", keywords: "version update upgrade panel", page: "platform-v9#versions", adminOnly: true },
    ...(onToggleTheme ? [{
      id: "theme", label: dark ? "Switch to light (day) theme" : "Switch to dark theme",
      hint: "Appearance", icon: "palette", keywords: "theme dark light mode appearance",
      run: onToggleTheme,
    } as QuickAction] : []),
    ...(onShowShortcuts ? [{
      id: "shortcuts", label: "Keyboard shortcuts", hint: "Press ? anywhere", icon: "keyboard",
      keywords: "keyboard shortcuts help keys", run: onShowShortcuts,
    } as QuickAction] : []),
  ].filter((a) => !a.adminOnly || role === "super_admin")
    .map((a) => ({ ...a, quick: true })),
  [role, dark, onToggleTheme, onShowShortcuts]);

  const allActions = useMemo<QuickAction[]>(() => {
    const merged = [...actions];
    const keys = new Set(actions.map((a) => `${a.label.toLowerCase()}|${a.page ?? ""}`));
    for (const entry of paletteIndex(role)) {
      const key = `${entry.label.toLowerCase()}|${entry.page ?? ""}`;
      if (!keys.has(key)) { keys.add(key); merged.push(entry); }
    }
    return merged;
  }, [actions, role]);

  const q = query.trim().toLowerCase();
  const shownActions = useMemo(() => {
    if (!q) return allActions.filter((a) => a.quick);
    const terms = q.split(/\s+/).filter(Boolean);
    const scored = allActions
      .map((a) => {
        const hay = `${a.label} ${a.hint} ${a.keywords}`.toLowerCase();
        if (!terms.every((term) => hay.includes(term))) return null;
        const label = a.label.toLowerCase();
        const score = label.startsWith(q) ? 0 : label.includes(q) ? 1
          : terms.every((term) => label.includes(term)) ? 2 : 3;
        return { a, score };
      })
      .filter((x): x is { a: QuickAction; score: number } => x !== null)
      .sort((x, y) => x.score - y.score || x.a.label.localeCompare(y.a.label));
    return scored.slice(0, 60).map((x) => x.a);
  }, [allActions, q]);

  type Row =
    | { kind: "action"; action: QuickAction }
    | { kind: "result"; result: SearchResult };
  const rows = useMemo<Row[]>(() => [
    ...results.map((result) => ({ kind: "result", result }) as Row),
    ...shownActions.map((action) => ({ kind: "action", action }) as Row),
  ], [results, shownActions]);

  // Reset + focus every time the palette opens.
  useEffect(() => {
    if (!open) return;
    setQuery(""); setResults([]); setSearchError(""); setActive(0);
    const t = window.setTimeout(() => inputRef.current?.focus(), 30);
    return () => window.clearTimeout(t);
  }, [open ]);

  // Debounced global search (demo: filter the labelled sample set).
  useEffect(() => {
    if (!open) return;
    const term = query.trim();
    if (term.length < 2) { seqRef.current++; setResults([]); setSearching(false); setSearchError(""); return; }
    const seq = ++seqRef.current;
    setSearching(true);
    const t = window.setTimeout(async () => {
      try {
        const raw = demo
          ? demoSearchResults.filter((r) =>
              `${r.type} ${r.title} ${r.subtitle ?? ""}`.toLowerCase().includes(term.toLowerCase()))
          : (await api.search(term)).data?.results ?? [];
        const found = raw.filter((r) =>
          !["invoice", "billing"].includes(r.type.toLowerCase())
          && !(r.page ?? "").startsWith("billing"));
        if (seqRef.current !== seq) return;
        setResults(found); setSearchError("");
      } catch (e) {
        if (seqRef.current !== seq) return;
        setResults([]); setSearchError(errText(e));
      } finally {
        if (seqRef.current === seq) setSearching(false);
      }
    }, 200);
    return () => window.clearTimeout(t);
  }, [open, query, demo]);

  useEffect(() => { setActive(0); }, [query, results.length]);

  // Keep the highlighted row visible while arrowing.
  useEffect(() => {
    listRef.current
      ?.querySelector<HTMLElement>(`[data-row="${active}"]`)
      ?.scrollIntoView({ block: "nearest" });
  }, [active]);

  if (!open) return null;

  const choose = (row: Row) => {
    onClose();
    if (row.kind === "result") { if (row.result.page) go(row.result.page); return; }
    if (row.action.run) row.action.run();
    else if (row.action.page) go(row.action.page);
  };

  const onKeyDown = (e: ReactKeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive((a) => (rows.length ? (a + 1) % rows.length : 0));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((a) => (rows.length ? (a - 1 + rows.length) % rows.length : 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (rows[active]) choose(rows[active]);
    } else if (e.key === "Escape") {
      e.preventDefault();
      onClose();
    }
  };

  let rowIndex = -1;
  const renderRow = (row: Row) => {
    rowIndex += 1;
    const i = rowIndex;
    const isActive = i === active;
    const icon = row.kind === "result"
      ? SEARCH_TYPE_ICON[row.result.type.toLowerCase()] ?? "magnifier"
      : row.action.icon;
    const title = row.kind === "result" ? row.result.title : row.action.label;
    const sub = row.kind === "result" ? row.result.subtitle : row.action.hint;
    return (
      <li key={row.kind === "result" ? `r-${row.result.type}-${row.result.id}` : `a-${row.action.id}`}
        id={`palette-row-${i}`} data-row={i} role="option" aria-selected={isActive}>
        <button type="button" tabIndex={-1}
          onMouseEnter={() => setActive(i)} onClick={() => choose(row)}
          className={`flex w-full items-center gap-3 rounded-xl px-3 py-2.5 text-left transition ${
            isActive ? "bg-teal-500/[.12] ring-1 ring-mint-500/40 dark:bg-[#173a3a]" : "hover:bg-sand-100 dark:hover:bg-white/[.05]"}`}>
          <StockIcon slug={icon} size={26} />
          <span className="min-w-0 flex-1">
            <span className="block truncate text-[13.5px] font-bold leading-tight">{title}</span>
            {sub && <span className="block truncate text-[12px] text-slate-500 dark:text-slate-400">{sub}</span>}
          </span>
          {row.kind === "result"
            ? <Badge tone="teal">{row.result.type}</Badge>
            : <span className="text-[11px] font-bold uppercase tracking-wider text-slate-400">{t("palette.action")}</span>}
          {isActive && <span aria-hidden className="text-slate-400">↵</span>}
        </button>
      </li>
    );
  };

  return (
    <div className="fixed inset-0 z-[80] bg-black/50 p-4 backdrop-blur-[2px]" onClick={onClose}>
      <div role="dialog" aria-modal="true" aria-label="Search and quick actions"
        className={`${card} palette-in mx-auto mt-[8dvh] w-full max-w-[640px] overflow-hidden`}
        onClick={(e) => e.stopPropagation()}>
        <div className="flex items-center gap-3 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
          <StockIcon slug="magnifier" size={24} />
          <input ref={inputRef} value={query} onChange={(e) => setQuery(e.target.value)}
            onKeyDown={onKeyDown} type="text" autoComplete="off" spellCheck={false}
            placeholder={t("palette.placeholder")}
            aria-label={t("header.searchPanel")} role="combobox" aria-expanded="true"
            aria-controls="palette-list" aria-activedescendant={rows.length ? `palette-row-${active}` : undefined}
            className="min-w-0 flex-1 bg-transparent text-[15px] font-medium outline-none placeholder:text-slate-400" />
          {demo && <DemoBadge />}
          <kbd className="kbd">Esc</kbd>
        </div>
        <div className="nice-scroll max-h-[min(56dvh,520px)] overflow-y-auto p-2">
          {searchError && (
            <p role="alert" className="mx-1 mb-2 rounded-xl bg-red-500/[.07] px-3.5 py-2.5 text-[13px] font-medium text-red-700 ring-1 ring-red-600/20 dark:text-red-300">
              Search failed: {searchError}
            </p>
          )}
          {searching && <p className={`px-3 py-2 ${noteCls}`} role="status">{t("palette.searching")}</p>}
          <ul id="palette-list" ref={listRef} role="listbox" aria-label="Search results and quick actions">
            {results.length > 0 && (
              <li aria-hidden className="px-3 pb-1 pt-2 text-[10.5px] font-extrabold uppercase tracking-[.12em] text-slate-400">
                {t("palette.results")}{demo ? ` (${t("header.demoData")})` : ""}
              </li>
            )}
            {rows.filter((r) => r.kind === "result").map(renderRow)}
            {shownActions.length > 0 && (
              <li aria-hidden className="px-3 pb-1 pt-2 text-[10.5px] font-extrabold uppercase tracking-[.12em] text-slate-400">
                {t("palette.quickActions")}
              </li>
            )}
            {rows.filter((r) => r.kind === "action").map(renderRow)}
          </ul>
          {!rows.length && !searching && (
            <p className="px-3 py-8 text-center text-[13.5px] text-slate-500 dark:text-slate-400">
              {t("palette.noMatch")} “{query.trim()}”
            </p>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-slate-900/[.06] bg-sand-50/80 px-4 py-2.5 text-[11.5px] font-semibold text-slate-500 dark:border-white/10 dark:bg-white/[.02] dark:text-slate-400">
          <span><kbd className="kbd">↑</kbd> <kbd className="kbd">↓</kbd> navigate</span>
          <span><kbd className="kbd">↵</kbd> open</span>
          <span><kbd className="kbd">Esc</kbd> close</span>
          <span className="ml-auto"><kbd className="kbd">Ctrl</kbd>+<kbd className="kbd">K</kbd> anywhere</span>
        </div>
      </div>
    </div>
  );
}

/* ---------------- notifications bell ---------------- */

const LEVEL_STYLE: Record<string, { icon: string; tone: string }> = {
  success: { icon: "✓", tone: "bg-emerald-500/10 text-emerald-700 ring-emerald-600/25 dark:text-emerald-300" },
  warning: { icon: "!", tone: "bg-amber-500/10 text-amber-700 ring-amber-600/25 dark:text-amber-300" },
  error: { icon: "✕", tone: "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300" },
  critical: { icon: "✕", tone: "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300" },
  info: { icon: "ℹ", tone: "bg-teal-500/10 text-teal-700 ring-teal-600/25 dark:text-teal-300" },
};

export function NotificationsBell({ demo, go }: { demo: boolean; go: Go }) {
  const { t, formatNumber, formatRelative } = useI18n();
  const [open, setOpen] = useState(false);
  const [items, setItems] = useState<PanelNotification[]>(demo ? demoNotifications : []);
  const [unread, setUnread] = useState(
    demo ? demoNotifications.filter((n) => !n.read).length : 0);
  const [loading, setLoading] = useState(!demo);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    if (demo) return;
    setLoading(true);
    try {
      const r = await api.notifications();
      setItems(r.data?.items ?? []);
      setUnread(r.data?.unread_count ?? (r.data?.items ?? []).filter((n) => !n.read).length);
      setError("");
    } catch (e) { setError(errText(e)); }
    finally { setLoading(false); }
  }, [demo]);

  useEffect(() => { void load(); }, [load ]);
  // Gentle refresh so the badge stays honest without hammering the API.
  useEffect(() => {
    if (demo) return;
    const t = window.setInterval(() => { void load(); }, 60000);
    return () => window.clearInterval(t);
  }, [demo, load]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") setOpen(false); };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open ]);

  const markRead = async (ids: string[]) => {
    const fresh = ids.filter((id) => items.some((n) => n.id === id && !n.read));
    if (!fresh.length) return;
    const prevItems = items, prevUnread = unread;
    setItems((list) => list.map((n) => (fresh.includes(n.id) ? { ...n, read: true } : n)));
    setUnread((u) => Math.max(0, u - fresh.length));
    if (demo) return; // labelled demo data: local state only
    setBusy(true);
    try { await api.markNotificationsRead(fresh); }
    catch (e) {
      setItems(prevItems); setUnread(prevUnread);
      setError(`Could not mark as read: ${errText(e)}`);
    } finally { setBusy(false); }
  };

  const openItem = (n: PanelNotification) => {
    void markRead([n.id]);
    setOpen(false);
    if (n.page) go(n.page);
  };

  return (
    <div className="relative">
      <button type="button" aria-haspopup="true" aria-expanded={open}
        aria-label={unread ? `${t("common.notifications")}, ${formatNumber(unread)} ${t("notif.unread")}` : t("common.notifications")}
        title={t("common.notifications")}
        onClick={() => { setOpen((v) => !v); if (!open) void load(); }}
        className="relative grid h-9 w-9 place-items-center rounded-lg bg-white ring-1 ring-slate-900/10 transition hover:bg-sand-100 dark:bg-white/[.04] dark:ring-white/15 dark:hover:bg-white/10">
        <StockIcon slug="bell" size={20} />
        {unread > 0 && (
          <span aria-hidden className="absolute -right-1.5 -top-1.5 grid h-[18px] min-w-[18px] place-items-center rounded-full bg-red-600 px-1 text-[10.5px] font-extrabold text-white ring-2 ring-sand-50 dark:ring-[#0d1626]">
            {unread > 99 ? "99+" : formatNumber(unread)}
          </span>
        )}
      </button>
      {open && (
        <>
          <div className="fixed inset-0 z-30" onClick={() => setOpen(false)} aria-hidden />
          <div role="menu" aria-label={t("common.notifications")}
            className={`${card} dropdown-in fixed right-4 z-40 mt-2 w-[min(380px,calc(100vw-32px))] overflow-hidden sm:absolute sm:right-0`}>
            <div className="flex items-center gap-2 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
              <h3 className="text-[14px] font-extrabold tracking-tight">{t("common.notifications")}</h3>
              {demo && <DemoBadge />}
              {unread > 0 && <Badge tone="red">{formatNumber(unread)} {t("notif.unread")}</Badge>}
              <button type="button" disabled={!unread || busy}
                onClick={() => void markRead(items.filter((n) => !n.read).map((n) => n.id))}
                className="ml-auto text-[12.5px] font-bold text-pine-700 hover:underline disabled:opacity-40 dark:text-mint-400">
                {t("notif.markAllRead")}
              </button>
            </div>
            <div className="nice-scroll max-h-[min(60dvh,460px)] overflow-y-auto">
              {loading && !items.length ? <SkeletonRows rows={3} /> : null}
              {error && (
                <div className="p-3"><LoadError text={error} retry={() => void load()} /></div>
              )}
              {!loading && !error && !items.length && (
                <p className="px-4 py-10 text-center text-[13.5px] text-slate-500 dark:text-slate-400">
                  🎉 {t("notif.none")}
                </p>
              )}
              <ul className="divide-y divide-slate-900/[.05] dark:divide-white/[.06]">
                {items.map((n) => {
                  const style = LEVEL_STYLE[(n.level ?? "info").toLowerCase()] ?? LEVEL_STYLE.info;
                  return (
                    <li key={n.id}>
                      <button type="button" role="menuitem" onClick={() => openItem(n)}
                        className={`flex w-full items-start gap-3 px-4 py-3 text-left transition hover:bg-sand-100 dark:hover:bg-white/[.05] ${n.read ? "opacity-70" : ""}`}>
                        <span aria-hidden className={`mt-px grid h-6 w-6 shrink-0 place-items-center rounded-full text-[12px] font-extrabold ring-1 ${style.tone}`}>
                          {style.icon}
                        </span>
                        <span className="min-w-0 flex-1">
                          <span className="flex items-center gap-2">
                            <span className="truncate text-[13.5px] font-bold leading-tight">{n.title}</span>
                            {!n.read && <span aria-label="Unread" className="h-2 w-2 shrink-0 rounded-full bg-mint-500" />}
                          </span>
                          {n.body && <span className="mt-0.5 block text-[12.5px] leading-snug text-slate-500 dark:text-slate-400">{n.body}</span>}
                          <span className="mt-1 block text-[11.5px] font-semibold text-slate-400">
                            {[n.kind, formatRelative(n.created_at)].filter(Boolean).join(" · ")}
                            {n.page ? ` · ${t("notif.open")} →` : ""}
                          </span>
                        </span>
                      </button>
                    </li>
                  );
                })}
              </ul>
            </div>
          </div>
        </>
      )}
    </div>
  );
}

/* ---------------- shortcuts help (?) ---------------- */

export function ShortcutsHelpModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n();
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") onClose(); };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);
  if (!open) return null;
  const rows: [ReactNode, string][] = [
    [<><kbd className="kbd">Ctrl</kbd>+<kbd className="kbd">K</kbd> / <kbd className="kbd">⌘</kbd>+<kbd className="kbd">K</kbd></>, "Search everything + quick actions"],
    [<kbd className="kbd">?</kbd>, "This shortcuts help"],
    [<><kbd className="kbd">↑</kbd> <kbd className="kbd">↓</kbd></>, "Move through search results"],
    [<kbd className="kbd">↵</kbd>, "Open the highlighted result"],
    [<kbd className="kbd">Esc</kbd>, "Close search, notifications or this help"],
    [<kbd className="kbd">Tab</kbd>, "Move through buttons and fields (focus ring shows where you are)"],
  ];
  return (
    <Modal title="Keyboard shortcuts" sub="Faster around the panel, no mouse needed." onClose={onClose}>
      <ul className="divide-y divide-slate-900/[.05] dark:divide-white/[.06]">
        {rows.map(([keys, label], i) => (
          <li key={i} className="flex items-center gap-4 py-2.5">
            <span className="flex w-[150px] shrink-0 flex-wrap items-center gap-1">{keys}</span>
            <span className="text-[13.5px] font-medium text-slate-600 dark:text-slate-300">{label}</span>
          </li>
        ))}
      </ul>
      <p className={`mt-4 ${noteCls}`}>
        Shortcuts pause while you type in a field — except <kbd className="kbd">Ctrl</kbd>+<kbd className="kbd">K</kbd>,
        which works everywhere.
      </p>
      <div className="mt-5 flex justify-end">
        <button type="button" className={btnPrimary} onClick={onClose}>{t("common.done")}</button>
      </div>
    </Modal>
  );
}

/* ---------------- onboarding checklist ---------------- */

export function OnboardingChecklist({ demo, go }: { demo: boolean; go: Go }) {
  const { t } = useI18n();
  const { data, loading, error, reload } = useLoad<OnboardingResponse>(
    demo, demoOnboarding, async () => (await api.onboarding()).data);
  const percent = clampScore(data?.percent ??
    (data?.items.length
      ? (data.items.filter((i) => i.done).length / data.items.length) * 100
      : 0));
  return (
    <section className={`${card} flex h-full flex-col p-4`} aria-label="Getting started checklist">
      <CardHead icon="clipboard" title={t("dash.gettingStarted")} demo={demo}
        sub={data ? `${data.items.filter((i) => i.done).length} of ${data.items.length} done` : "Setup checklist"}
        action={data ? <Badge tone={percent >= 100 ? "green" : "teal"}>{percent}%</Badge> : undefined} />
      {loading && !data ? <SkeletonRows rows={4} />
        : error && !data ? <LoadError text={`Checklist unavailable: ${error}`} retry={() => void reload()} />
        : data ? (
          <>
            <div className="mb-3 h-2 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10"
              role="progressbar" aria-valuenow={percent} aria-valuemin={0} aria-valuemax={100}
              aria-label="Onboarding progress">
              <div className="h-full rounded-full bg-pine-700 transition-[width] duration-500 dark:bg-mint-500"
                style={{ width: `${percent}%` }} />
            </div>
            {percent >= 100 && (
              <p className="mb-2 rounded-xl bg-emerald-500/[.08] px-3.5 py-2.5 text-[13px] font-semibold text-emerald-800 ring-1 ring-emerald-600/20 dark:text-emerald-200">
                🎉 All set — your hosting is fully configured.
              </p>
            )}
            <ul className="divide-y divide-slate-900/[.05] dark:divide-white/[.06]">
              {data.items.map((item) => (
                <li key={item.id}>
                  <button type="button" disabled={!item.page}
                    onClick={() => item.page && go(item.page)}
                    className="flex w-full items-start gap-3 py-2.5 text-left transition enabled:hover:bg-sand-50 dark:enabled:hover:bg-white/[.03]">
                    <span aria-hidden className={`mt-px grid h-5 w-5 shrink-0 place-items-center rounded-full text-[11px] font-extrabold ring-1 ${
                      item.done
                        ? "bg-emerald-500 text-white ring-emerald-600/40"
                        : "bg-white text-transparent ring-slate-300 dark:bg-transparent dark:ring-white/25"}`}>
                      ✓
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className={`block text-[13.5px] font-semibold leading-snug ${item.done ? "text-slate-400 line-through dark:text-slate-500" : ""}`}>
                        {item.label}
                        <span className="sr-only">{item.done ? " (done)" : " (not done)"}</span>
                      </span>
                      {item.hint && <span className="block text-[12px] text-slate-500 dark:text-slate-400">{item.hint}</span>}
                    </span>
                    {item.page && !item.done && <span aria-hidden className="shrink-0 font-bold text-pine-700 dark:text-mint-400">→</span>}
                  </button>
                </li>
              ))}
            </ul>
            {!data.items.length && <p className={noteCls}>No setup steps reported.</p>}
          </>
        ) : null}
    </section>
  );
}

/* ---------------- activity timeline ---------------- */

export function ActivityTimeline({ demo, go, limit = 8 }: { demo: boolean; go: Go; limit?: number }) {
  const { t, formatRelative } = useI18n();
  const { data, loading, error, reload } = useLoad<ActivityItem[]>(
    demo, demoActivity, async () => { const d:any=(await api.activity(limit)).data; return Array.isArray(d)?d:(d?.items??[]); });
  const items = (Array.isArray(data) ? data : []).slice(0, limit);
  return (
    <section className={`${card} flex h-full flex-col p-4`} aria-label="Recent activity">
      <CardHead icon="timeline" title={t("dash.recentActivity")} demo={demo}
        sub="Latest changes on this account"
        action={
          <button type="button" className={btnGhost} onClick={() => void reload()} disabled={loading}
            aria-label="Refresh activity">{loading ? "…" : "↻"}</button>
        } />
      {loading && !data ? <SkeletonRows rows={4} />
        : error && !data ? <LoadError text={`Activity unavailable: ${error}`} retry={() => void reload()} />
        : items.length ? (
          <ol className="relative ml-2 space-y-1 border-l-2 border-slate-900/[.07] pl-5 dark:border-white/10">
            {items.map((item, i) => {
              const title = String(item.title ?? item.message ?? item.label ?? item.action ?? item.kind ?? item.type ?? "Activity");
              const sub = String(item.subtitle ?? item.body ?? item.detail ?? "");
              const actor = String(item.actor ?? item.user ?? item.email ?? "");
              const when = item.created_at ?? item.at ?? item.time;
              const inner = (
                <>
                  <span aria-hidden className="absolute -left-[7px] top-3 h-3 w-3 rounded-full bg-pine-700 ring-4 ring-white dark:bg-mint-500 dark:ring-[#121c2e]" />
                  <span className="block truncate text-[13.5px] font-semibold leading-snug">{title}</span>
                  {sub && <span className="block truncate text-[12px] text-slate-500 dark:text-slate-400">{sub}</span>}
                  <span className="block text-[11.5px] font-semibold text-slate-400">
                    {[actor, formatRelative(when)].filter(Boolean).join(" · ")}
                  </span>
                </>
              );
              return (
                <li key={String(item.id ?? i)} className="relative">
                  {item.page ? (
                    <button type="button" onClick={() => go(String(item.page))}
                      className="block w-full rounded-lg px-2 py-2 text-left transition hover:bg-sand-50 dark:hover:bg-white/[.03]">
                      {inner}
                    </button>
                  ) : <div className="px-2 py-2">{inner}</div>}
                </li>
              );
            })}
          </ol>
        ) : (
          <p className={noteCls}>No activity yet — creating a website, mailbox or backup will appear here.</p>
        )}
    </section>
  );
}

/* ---------------- security / server score cards ---------------- */

function ScoreCard({ demo, go, icon, title, sub, footerLabel, footerPage, demoData, fetcher }: {
  demo: boolean; go: Go; icon: string; title: string; sub: string;
  footerLabel: string; footerPage: string;
  demoData: SecurityScore | ServerHealthScore;
  fetcher: () => Promise<SecurityScore | ServerHealthScore>;
}) {
  const { data, loading, error, reload } = useLoad(demo, demoData, fetcher);
  return (
    <section className={`${card} flex h-full flex-col p-4`} aria-label={title}>
      <CardHead icon={icon} title={title} sub={sub} demo={demo}
        action={
          <button type="button" className={btnGhost} onClick={() => void reload()} disabled={loading}
            aria-label={`Refresh ${title}`}>{loading ? "…" : "↻"}</button>
        } />
      {loading && !data ? <SkeletonRows rows={4} />
        : error && !data ? <LoadError text={`${title} unavailable: ${error}`} retry={() => void reload()} />
        : data ? (
          <>
            <div className="mb-2 flex items-center gap-4">
              <ScoreRing score={data.score} grade={data.grade} />
              <div className="min-w-0">
                <Badge tone={scoreTone(clampScore(data.score))}>
                  {clampScore(data.score) >= 80 ? "● Healthy" : clampScore(data.score) >= 55 ? "● Needs attention" : "● At risk"}
                </Badge>
                <p className={`mt-2 ${noteCls}`}>
                  {(data.checks ?? []).filter((c) => normCheck(c).ok === true).length} of {(data.checks ?? []).length} checks passing.
                </p>
              </div>
            </div>
            <CheckList checks={data.checks ?? []} go={go} limit={5} />
            <RecommendationList items={data.recommendations} go={go} />
          </>
        ) : null}
      <div className="mt-auto pt-3">
        <button type="button" onClick={() => go(footerPage)}
          className="text-[12.5px] font-bold text-pine-700 hover:underline dark:text-mint-400">
          {footerLabel} →
        </button>
      </div>
    </section>
  );
}

export function SecurityScoreCard({ demo, go }: { demo: boolean; go: Go }) {
  const { t } = useI18n();
  return (
    <ScoreCard demo={demo} go={go} icon="shield" title={t("dash.securityScore")}
      sub="2FA, firewall, Fail2ban, HTTPS"
      footerLabel="Open Security" footerPage="security:overview"
      demoData={demoSecurityScore}
      fetcher={async () => (await api.securityScore()).data} />
  );
}

export function ServerHealthCard({ demo, go }: { demo: boolean; go: Go }) {
  const { t } = useI18n();
  return (
    <ScoreCard demo={demo} go={go} icon="server-stack" title={t("dash.serverHealth")}
      sub="CPU, memory, disk, services"
      footerLabel="Open Service Monitor" footerPage="monitoring:service-monitor"
      demoData={demoServerHealth}
      fetcher={async () => (await api.serverHealthScore()).data} />
  );
}

/* ---------------- website health + clone + cache purge ---------------- */

const DOMAIN_RE = /^(?=.{4,253}$)([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$/i;

export function WebsiteHealthPanel({ demo, go, websites, initialWebsiteId }: {
  demo: boolean; go: Go; websites: Website[]; initialWebsiteId?: string;
}) {
  const { t } = useI18n();
  const [websiteId, setWebsiteId] = useState(initialWebsiteId ?? "");
  const [cloneDomain, setCloneDomain] = useState("");
  const [busy, setBusy] = useState<"" | "clone" | "purge">("");
  const [msg, setMsg] = useState<{ kind: "ok" | "err"; text: string } | null>(null);

  useEffect(() => {
    if (!websiteId && websites.length) setWebsiteId(websites[0].id);
    if (websiteId && websites.length && !websites.some((w) => w.id === websiteId)) {
      setWebsiteId(websites[0].id);
    }
  }, [websites, websiteId]);

  const site = websites.find((w) => w.id === websiteId);
  const { data, loading, error, reload } = useLoad<WebsiteHealth | null>(
    demo, demoWebsiteHealth,
    async () => (websiteId ? (await api.websiteHealth(websiteId)).data : null),
    [websiteId],
  );

  const submitClone = async (e: FormEvent) => {
    e.preventDefault();
    const domain = cloneDomain.trim().toLowerCase();
    if (!site) return;
    if (!DOMAIN_RE.test(domain)) {
      setMsg({ kind: "err", text: "Enter a valid domain for the clone, e.g. staging.example.com." });
      return;
    }
    if (domain === site.domain.toLowerCase()) {
      setMsg({ kind: "err", text: "The clone domain must be different from the original site." });
      return;
    }
    if (demo) {
      setMsg({ kind: "err", text: "Demo mode — cloning is disabled. Sign in on a real install to clone this site." });
      return;
    }
    setBusy("clone"); setMsg(null);
    try {
      const r = await api.cloneWebsite(site.id, domain);
      setMsg({
        kind: "ok",
        text: r.message || `Cloning ${site.domain} → ${r.data?.domain ?? domain} started. It will appear under Websites when ready.`,
      });
      setCloneDomain("");
    } catch (err) { setMsg({ kind: "err", text: `Clone failed: ${errText(err)}` }); }
    finally { setBusy(""); }
  };

  const purge = async () => {
    if (!site) return;
    if (demo) {
      setMsg({ kind: "err", text: "Demo mode — cache purge is disabled. Sign in on a real install to purge the cache." });
      return;
    }
    setBusy("purge"); setMsg(null);
    try {
      const r = await api.purgeWebsiteCache(site.id);
      setMsg({ kind: "ok", text: r.message || `Cache purged for ${site.domain}. Visitors now get fresh pages.` });
    } catch (err) { setMsg({ kind: "err", text: `Cache purge failed: ${errText(err)}` }); }
    finally { setBusy(""); }
  };

  return (
    <section className={`${card} flex h-full flex-col p-4`} aria-label="Website health, clone and cache">
      <CardHead icon="staging-tabs" title={t("dash.websiteHealth")} demo={demo}
        sub="Health checks, one-click clone, cache purge"
        action={site ? (
          <button type="button" className={btnGhost} onClick={() => void reload()} disabled={loading}
            aria-label="Refresh website health">{loading ? "…" : "↻"}</button>
        ) : undefined} />

      {!websites.length ? (
        <div className="grid flex-1 place-items-center rounded-2xl border-2 border-dashed border-slate-900/10 bg-sand-50/70 px-6 py-10 text-center dark:border-white/10 dark:bg-white/[.02]">
          <div>
            <div className="flex justify-center"><StockIcon slug="laptop" size={52} /></div>
            <h4 className="mt-3 text-[15px] font-extrabold tracking-tight">No websites yet</h4>
            <p className={`mx-auto mt-1 max-w-[340px] ${noteCls}`}>
              Add your first website, then check its health, clone it to staging and purge its cache from here.
            </p>
            <button type="button" className={`${btnAccent} mt-4`} onClick={() => go("websites:add")}>
              + Add website
            </button>
          </div>
        </div>
      ) : (
        <>
          <label className={labelCls} htmlFor="rc14-health-site">Website</label>
          <select id="rc14-health-site" className={inputCls} value={websiteId}
            onChange={(e) => { setWebsiteId(e.target.value); setMsg(null); }}>
            {websites.map((w) => (
              <option key={w.id} value={w.id}>
                {w.domain} · PHP {w.php_version} · {w.ssl ? "SSL on" : "no SSL"} · {w.status}
              </option>
            ))}
          </select>

          <div className="mt-4 grid gap-4 lg:grid-cols-[auto_1fr] lg:items-start">
            {loading && !data ? <div className="skeleton h-[84px] w-[84px] rounded-full" aria-label="Loading health score" />
              : data ? <ScoreRing score={data.score} grade={data.grade} />
              : <ScoreRing score={0} />}
            <div className="min-w-0">
              {error && !data
                ? <LoadError text={`Health check unavailable: ${error}`} retry={() => void reload()} />
                : data ? (
                  <>
                    <CheckList checks={data.checks ?? []} go={go} limit={5} />
                    <RecommendationList items={data.recommendations} go={go} />
                  </>
                ) : <p className={noteCls}>Select a website to run its health checks.</p>}
            </div>
          </div>

          {msg && (
            <p role="status" className={`mt-4 rounded-xl px-4 py-3 text-[13.5px] font-medium ring-1 ${
              msg.kind === "ok"
                ? "bg-emerald-500/10 text-emerald-800 ring-emerald-600/25 dark:text-emerald-200"
                : "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300"}`}>
              {msg.text}
            </p>
          )}

          <div className="mt-4 grid gap-4 border-t border-slate-900/[.06] pt-4 dark:border-white/10 md:grid-cols-2">
            <form onSubmit={submitClone} aria-label="Clone website to a staging domain">
              <label className={labelCls} htmlFor="rc14-clone-domain">
                Clone {site ? site.domain : "site"} to staging
              </label>
              <div className="flex flex-wrap gap-2">
                <input id="rc14-clone-domain" className={`${inputCls} min-w-[200px] flex-1`}
                  value={cloneDomain} onChange={(e) => setCloneDomain(e.target.value)}
                  placeholder="staging.example.com" autoComplete="off" spellCheck={false}
                  inputMode="url" aria-describedby="rc14-clone-hint" />
                <button type="submit" className={btnAccent} disabled={busy !== "" || !site}>
                  {busy === "clone" ? "Cloning…" : "Clone site"}
                </button>
              </div>
              <p id="rc14-clone-hint" className={`mt-1.5 ${noteCls}`}>
                Copies files (and database where supported) to the new domain.
                {site && (
                  <>{" "}
                    <button type="button" className="font-bold text-pine-700 hover:underline dark:text-mint-400"
                      onClick={() => setCloneDomain(`staging.${site.domain}`)}>
                      Use staging.{site.domain}
                    </button>
                  </>
                )}
              </p>
            </form>
            <div>
              <span className={labelCls}>Cache</span>
              <button type="button" className={btnPrimary} onClick={() => void purge()}
                disabled={busy !== "" || !site}>
                {busy === "purge" ? "Purging…" : "↻ Purge cache"}
              </button>
              <p className={`mt-1.5 ${noteCls}`}>
                Clears this site's page/object cache so visitors see the latest design and content.
              </p>
            </div>
          </div>
        </>
      )}
    </section>
  );
}

/* ---------------- dashboard sections ---------------- */

/** Admin overview section below the 7-per-line tiles. */
export function DashboardPowerPanel({ demo, go, websites }: {
  demo: boolean; go: Go; websites: Website[];
}) {
  const { t } = useI18n();
  return (
    <section aria-label={t("dash.insights")} className="space-y-4">
      <div className="flex flex-wrap items-center gap-2.5 pt-1">
        <StockIcon slug="chart-up" size={28} />
        <div className="min-w-0">
          <h2 className="text-[16px] font-extrabold leading-tight tracking-tight">{t("dash.insights")}</h2>
          <p className={noteCls}>
            Setup progress, security and server scores, recent activity and per-site health.
            Press <kbd className="kbd">Ctrl</kbd>+<kbd className="kbd">K</kbd> to search anything, <kbd className="kbd">?</kbd> for shortcuts.
          </p>
        </div>
        {demo && <span className="ml-auto"><DemoBadge /></span>}
      </div>
      <div className="grid items-stretch gap-4 lg:grid-cols-2 xl:grid-cols-3">
        <OnboardingChecklist demo={demo} go={go} />
        <SecurityScoreCard demo={demo} go={go} />
        <ServerHealthCard demo={demo} go={go} />
      </div>
      <div className="grid items-stretch gap-4 xl:grid-cols-[1fr_1.6fr]">
        <ActivityTimeline demo={demo} go={go} />
        <WebsiteHealthPanel demo={demo} go={go} websites={websites} />
      </div>
    </section>
  );
}

/** Customer / reseller overview section: onboarding + activity only. */
export function CustomerInsights({ demo, go }: { demo: boolean; go: Go }) {
  return (
    <section aria-label="Getting started and recent activity" className="space-y-4">
      <div className="grid items-stretch gap-4 lg:grid-cols-2">
        <OnboardingChecklist demo={demo} go={go} />
        <ActivityTimeline demo={demo} go={go} />
      </div>
    </section>
  );
}
