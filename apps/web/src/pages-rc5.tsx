// SPDX-License-Identifier: AGPL-3.0-only
// rc5 dedicated CUSTOMER / RESELLER dashboard (cPanel-style).
// Data: GET /api/v1/me/dashboard (see api.ts UserDashboard). Demo mode
// uses demoUserDashboard() and is always badged as demo data.
// Light/day by default, dark only when the user selects it (theme.ts).
// Feature tiles: 4 merged groups x 7 = 28 tiles, so EVERY desktop row
// is exactly 7 tiles with no empty space (Salman's rc4 rule). The
// reseller variant swaps the theme tile for a Customers tile (still 28).
// Every tile links to a real page this role can open — no dead tiles,
// no admin-only pages (servers/docker/monitoring/platform/plugins).
import { useCallback, useEffect, useMemo, useState, type FormEvent, type ReactNode } from "react";
import {
  api, demoUserDashboard, impersonateAccount,
  type Account, type DashboardCustomer, type PanelRole, type Resource,
  type UserDashboard, type Website,
} from "./api";
import { StockIcon } from "./stock-icons";
import { useI18n } from "./i18n";
import {
  Badge, EmptyState, SearchInput, btnAccent, btnDanger, btnGhost, btnPrimary, card,
  errText, fmtBytes, inputCls, labelCls, noteCls, statusTone,
} from "./ui";

/* ---------------- feature tiles: 4 groups x 7 = 28 ---------------- */
export interface UserTile {
  label: string; desc: string; icon: string;
  page?: string; action?: "theme"; keywords?: string;
}
export interface UserTileSection { id: string; title: string; icon: string; tiles: UserTile[] }

export const USER_TILE_SECTIONS: UserTileSection[] = [
  { id: "websites-domains", title: "Websites & Domains", icon: "globe", tiles: [
    { label: "Websites", desc: "Your websites, PHP, SSL and disk", icon: "laptop", page: "websites:all" },
    { label: "Add Website", desc: "New domain + web root + vhost", icon: "page", page: "websites:add", keywords: "create new site domain" },
    { label: "Domains", desc: "Addon domains on your account", icon: "globe", page: "domains:all" },
    { label: "Subdomains", desc: "Create sub.example.com sites", icon: "tree", page: "domains:subdomains" },
    { label: "Aliases & Redirects", desc: "Parked domains and 301/302 redirects", icon: "link", page: "domains:aliases", keywords: "parked alias redirect 301 302" },
    { label: "DNS Zone Editor", desc: "Zones and records (A, MX, TXT…)", icon: "satellite", page: "dns:records", keywords: "records zone propagation" },
    { label: "SSL Certificates", desc: "Free Let's Encrypt per website", icon: "letsencrypt", page: "websites:ssl", keywords: "https lets encrypt certificate tls secure" },
  ]},
  { id: "files-data-apps", title: "Files, Databases & Apps", icon: "folder", tiles: [
    { label: "File Manager", desc: "Browse, edit, upload, download", icon: "folder", page: "files", keywords: "files edit" },
    { label: "Upload Files", desc: "Drag and drop files into a site", icon: "import", page: "files", keywords: "upload drag drop" },
    { label: "FTP Accounts", desc: "FTP logins jailed to a website", icon: "folder-open", page: "ftp", keywords: "ftp upload login password" },
    { label: "Databases", desc: "MariaDB databases and users", icon: "database", page: "databases:all", keywords: "mysql mariadb create" },
    { label: "phpMyAdmin", desc: "One-click phpMyAdmin login per database", icon: "mysql", page: "databases:phpmyadmin", keywords: "phpmyadmin mysql admin tables" },
    { label: "WordPress", desc: "One-click WordPress install", icon: "wordpress", page: "wordpress", keywords: "wp blog cms" },
    { label: "Applications", desc: "One-click app catalogue", icon: "shop", page: "applications:catalog", keywords: "install apps cms catalog joomla drupal ghost" },
  ]},
  { id: "email-backups", title: "Email & Backups", icon: "email-at", tiles: [
    { label: "Email Accounts", desc: "Mailboxes on your domains", icon: "email-at", page: "email:accounts", keywords: "mailbox inbox" },
    { label: "Create Mailbox", desc: "New mailbox on a mail domain", icon: "mail-incoming", page: "email:accounts", keywords: "add mailbox new account" },
    { label: "Forwarders", desc: "info@ → your inbox (aliases)", icon: "mail-forward", page: "email:forwarders", keywords: "forwarder alias redirect mail" },
    { label: "Autoresponders", desc: "Automatic reply while you are away", icon: "snail", page: "email:autoresponders", keywords: "autoresponder vacation reply out of office" },
    { label: "Webmail", desc: "Open webmail per mailbox, address prefilled", icon: "mailbox", page: "email:webmail", keywords: "webmail webmail inbox browser mail dkim spf dmarc" },
    { label: "Backups", desc: "Create website + database backups", icon: "data-backup", page: "backups", keywords: "backup snapshot" },
    { label: "Restore Backup", desc: "Restore a site from a backup", icon: "data-recovery", page: "backups", keywords: "restore recover" },
  ]},
  { id: "account-tools", title: "Account & Tools", icon: "gear", tiles: [
    { label: "Cron Jobs", desc: "Scheduled commands", icon: "alarm", page: "cron", keywords: "schedule crontab task" },
    { label: "PHP Manager", desc: "PHP version & extensions for your sites", icon: "php", page: "settings:php-manager", keywords: "php version extensions 8.5 ini limits switch enable disable" },
    { label: "Security & 2FA", desc: "Two-factor login and account security", icon: "shield", page: "security:2fa", keywords: "2fa totp authenticator password" },
    { label: "My IP Addresses", desc: "Shared & dedicated IPs on your account", icon: "network-nodes", page: "settings:ip-management", keywords: "ip address dedicated shared rdns ipv4 ipv6 dns a record" },
    { label: "Support Tickets", desc: "Ask for help, track replies", icon: "tickets", page: "support", keywords: "ticket help new" },
    { label: "Profile & Settings", desc: "Your profile and change password", icon: "gear", page: "settings:general", keywords: "profile password account settings" },
    { label: "Light / Dark Theme", desc: "Light is the default — tap to switch", icon: "desktop", action: "theme", keywords: "theme dark light mode appearance" },
  ]},
];

/** Reseller: same 28 tiles, theme tile swapped for Customers. */
export function tileSectionsFor(role: PanelRole): UserTileSection[] {
  if (role !== "reseller") return USER_TILE_SECTIONS;
  return USER_TILE_SECTIONS.map((s) => s.id !== "account-tools" ? s : {
    ...s,
    tiles: s.tiles.map((t) => t.action === "theme"
      ? { label: "Customers", desc: "Your customers, plans and login-as", icon: "customers", page: "users", keywords: "customers accounts plans clients login as" }
      : t),
  });
}

/* ---------------- small helpers ---------------- */
/** Read a Resource field whether it is nested in `fields` or flat. */
const fStr = (r: Resource, ...keys: string[]): string => {
  const flat = r as unknown as Record<string, unknown>;
  for (const k of keys) {
    const v = r.fields?.[k] ?? flat[k];
    if (v !== undefined && v !== null && String(v) !== "") return String(v);
  }
  return "";
};
const fmtMb = (mb: number): string =>
  mb >= 1024 ? `${(mb / 1024).toFixed(mb >= 10240 ? 0 : 1)} GB` : `${Math.round(mb)} MB`;
const levelTone = (level: string) =>
  level === "critical" || level === "error" ? "red"
    : level === "warning" ? "amber"
      : level === "success" ? "green" : "blue";

function QuotaCard({ icon, label, used, limit, format, note }: {
  icon: string; label: string; used: number | null; limit: number;
  format: (n: number) => string; note?: string;
}) {
  const unlimited = limit === 0;
  const pct = used === null || unlimited ? null
    : Math.min(100, Math.max(0, (used / limit) * 100));
  const barColor = pct !== null && pct >= 90 ? "bg-red-500"
    : pct !== null && pct >= 70 ? "bg-amber-500" : "bg-mint-500";
  return (
    <div className={`${card} px-4 py-3.5`}>
      <div className="flex items-center gap-2">
        <StockIcon slug={icon} size={26} />
        <span className="text-[11px] font-bold uppercase tracking-wider text-slate-400">{label}</span>
        {pct !== null && <span className="ml-auto text-[12px] font-extrabold tabular-nums">{Math.round(pct)}%</span>}
      </div>
      <div className="mt-1.5 truncate text-[17px] font-extrabold leading-tight tracking-tight tabular-nums">
        {used === null ? "Not reported yet" : format(used)}
        <span className="text-[12.5px] font-semibold text-slate-400">
          {" / "}{unlimited ? "Unlimited" : format(limit)}
        </span>
      </div>
      <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10" aria-hidden>
        {pct !== null
          ? <div className={`h-full rounded-full ${barColor}`} style={{ width: `${pct}%` }} />
          : <div className={`h-full rounded-full ${used === null ? "w-0" : "w-full bg-mint-500/40"}`} />}
      </div>
      {note && <p className="mt-1.5 text-[11.5px] leading-snug text-slate-400">{note}</p>}
    </div>
  );
}

function SectionCard({ icon, title, badge, action, children }: {
  icon: string; title: string; badge?: ReactNode; action?: ReactNode; children: ReactNode;
}) {
  return (
    <section className={`${card} flex flex-col overflow-hidden`}>
      <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
        <StockIcon slug={icon} size={24} />
        <h2 className="text-[15px] font-extrabold tracking-tight">{title}</h2>
        {badge}
        {action && <span className="ml-auto">{action}</span>}
      </div>
      {children}
    </section>
  );
}

/* ---------------- the dashboard ---------------- */
export function UserDashboardPage({ demo, role, me, dashboard, loading, error, go, goFiles, dark, toggleTheme, refresh }: {
  demo: boolean;
  role: "customer" | "reseller";
  me: Account | null;
  dashboard: UserDashboard | null;
  loading: boolean;
  error: string;
  go: (page: string) => void;
  goFiles: (websiteId: string) => void;
  dark: boolean;
  toggleTheme: () => void;
  refresh: () => Promise<void>;
}) {
  const { t: tr, formatNumber } = useI18n();
  const [query, setQuery] = useState("");
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  const [busyLoginAs, setBusyLoginAs] = useState("");
  const [loginAsError, setLoginAsError] = useState("");

  const data = dashboard ?? (demo ? demoUserDashboard(role) : null);
  const sections = useMemo(() => tileSectionsFor(role), [role]);
  const q = query.trim().toLowerCase();
  const shownSections = useMemo(() => sections.map((s) => ({
    ...s,
    tiles: q
      ? s.tiles.filter((t) => `${t.label} ${t.desc} ${t.keywords ?? ""} ${s.title}`.toLowerCase().includes(q))
      : s.tiles,
  })).filter((s) => s.tiles.length > 0), [sections, q]);
  const totalTiles = sections.reduce((n, s) => n + s.tiles.length, 0);
  const shownTiles = shownSections.reduce((n, s) => n + s.tiles.length, 0);

  const user = data?.user ?? me;
  const usage = data?.usage;
  const initials = (user?.name || "User").split(/\s+/).map((x) => x[0]).slice(0, 2).join("").toUpperCase();
  const customers = data?.customers ?? [];

  async function loginAs(c: DashboardCustomer) {
    if (!window.confirm(
      `Log in as ${c.name} (${c.email})?\n\nYou will see the panel exactly as this customer. ` +
      `This is recorded in the audit log. Use "Return to admin" in the top banner to come back.`)) return;
    setBusyLoginAs(c.id); setLoginAsError("");
    try {
      await impersonateAccount(c, {
        demo,
        actor: me ? { id: me.id, email: me.email, name: me.name } : null,
      });
    } catch (e) {
      setLoginAsError(e instanceof Error ? e.message : "Login as user failed");
      setBusyLoginAs("");
    }
  }

  const websiteCard = (w: Website) => (
    <article key={w.id} className={`${card} flex min-w-0 flex-col p-4 transition hover:ring-mint-500/40`}>
      <div className="flex items-start gap-3">
        <span className="grid h-11 w-11 shrink-0 place-items-center rounded-xl bg-sand-100 ring-1 ring-slate-900/[.05] dark:bg-white/[.05] dark:ring-white/10">
          <StockIcon slug={w.wordpress ? "wordpress" : "globe"} size={32} />
        </span>
        <div className="min-w-0 flex-1">
          <a href={`${w.ssl ? "https" : "http"}://${w.domain}`} target="_blank" rel="noreferrer"
            className="block truncate text-[15px] font-extrabold tracking-tight hover:text-pine-700 hover:underline dark:hover:text-mint-400">
            {w.domain}
          </a>
          <p className="truncate text-[12px] text-slate-500 dark:text-slate-400">
            {w.kind && w.kind !== "primary" ? `${w.kind} · ` : ""}Disk {fmtBytes((w.disk_mb ?? 0) * 1024 * 1024)}
          </p>
        </div>
        <Badge tone={statusTone(w.status)}>● {w.status}</Badge>
      </div>
      <div className="mt-3 flex flex-wrap gap-1.5">
        {w.ssl ? <Badge tone="green">🔒 HTTPS</Badge> : <Badge tone="amber">No SSL</Badge>}
        <Badge tone="blue">PHP {w.php_version}</Badge>
        {w.wordpress && <Badge tone="violet">WordPress</Badge>}
        {!!w.aliases?.length && <Badge>{w.aliases.length} alias{w.aliases.length === 1 ? "" : "es"}</Badge>}
      </div>
      <div className="mt-3.5 flex flex-wrap gap-1.5 border-t border-slate-900/5 pt-3 dark:border-white/10">
        <a className={btnGhost} href={`${w.ssl ? "https" : "http"}://${w.domain}`} target="_blank" rel="noreferrer">↗ Visit</a>
        <button className={btnGhost} onClick={() => goFiles(w.id)}>Files</button>
        <button className={btnGhost} onClick={() => go("websites")}>{w.ssl ? "SSL & settings" : "Issue SSL"}</button>
        <button className={btnGhost} onClick={() => go("backups")}>Backup</button>
      </div>
    </article>
  );

  return (
    <div className="space-y-4">
      {/* welcome header */}
      <div className={`${card} relative overflow-hidden`}>
        <span aria-hidden className="absolute inset-y-0 left-0 w-1.5 bg-pine-700 dark:bg-mint-500" />
        <div className="flex flex-wrap items-center gap-3.5 px-5 py-4 pl-6">
          <span className="grid h-12 w-12 shrink-0 place-items-center rounded-full bg-pine-700 text-[15px] font-extrabold text-white dark:bg-mint-500 dark:text-[#06231f]">
            {initials}
          </span>
          <div className="min-w-0 flex-1">
            <h2 className="truncate text-[20px] font-extrabold leading-tight tracking-tight">
              {tr("dash.welcomeBack")}, {user?.name ?? "there"}
            </h2>
            <p className="truncate text-[12.5px] text-slate-500 dark:text-slate-400">{user?.email}</p>
            <div className="mt-1.5 flex flex-wrap gap-1.5">
              <Badge tone="teal">{data?.plan ? `${data.plan.name} plan` : "No plan assigned"}</Badge>
              <Badge tone={statusTone(user?.status ?? "active")}>{user?.status ?? "active"}</Badge>
              <Badge tone="slate">{role}</Badge>
              {demo && <Badge tone="amber">Demo data</Badge>}
            </div>
          </div>
          <div className="flex flex-wrap gap-2">
            <button className={btnPrimary} onClick={() => go("websites")}>+ {tr("common.addWebsite")}</button>
            <button className={btnGhost} onClick={() => go("files")}>{tr("nav.files")}</button>
            <button className={btnGhost} onClick={() => go("support")}>{tr("dash.newTicket")}</button>
          </div>
        </div>
        {user && user.status !== "active" && (
          <p className="border-t border-amber-600/25 bg-amber-500/10 px-5 py-2.5 text-[12.5px] font-medium text-amber-800 dark:text-amber-200">
            Your account is {user.status}. Some actions may be unavailable — contact support if this is unexpected.
          </p>
        )}
      </div>

      {error && !data && (
        <div className={`${card} p-5`}>
          <p className="text-[14px] font-bold">Your dashboard data could not be loaded</p>
          <p className={`mt-1 ${noteCls}`}>{error}</p>
          <button className={`${btnGhost} mt-3`} disabled={loading} onClick={() => void refresh()}>
            {loading ? "Retrying…" : "↻ Retry"}
          </button>
        </div>
      )}
      {loading && !data && (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-5" aria-label="Loading your usage">
          {Array.from({ length: 5 }).map((_, i) => (
            <div key={i} className={`${card} h-[104px] animate-pulse px-4 py-3.5`}>
              <div className="h-3 w-20 rounded bg-slate-200 dark:bg-white/10" />
              <div className="mt-3 h-5 w-28 rounded bg-slate-200 dark:bg-white/10" />
              <div className="mt-3 h-1.5 rounded-full bg-slate-200 dark:bg-white/10" />
            </div>
          ))}
        </div>
      )}

      {/* usage quotas */}
      {usage && (
        <>
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-5">
            <QuotaCard icon="bar-chart" label="Disk space" used={usage.disk_mb}
              limit={usage.disk_limit_mb} format={fmtMb} />
            <QuotaCard icon="chart-up" label="Bandwidth"
              used={usage.bandwidth_reported ? usage.bandwidth_mb : null}
              limit={usage.bandwidth_limit_mb} format={fmtMb}
              note={usage.bandwidth_reported ? undefined : "Bandwidth is not measured yet — your limit still applies."} />
            <QuotaCard icon="laptop" label="Websites" used={usage.websites}
              limit={usage.websites_limit} format={String} />
            <QuotaCard icon="database" label="Databases" used={usage.databases}
              limit={usage.databases_limit} format={String} />
            <QuotaCard icon="mailbox" label="Email accounts" used={usage.email_accounts}
              limit={usage.email_limit} format={String} />
          </div>
          <div className="flex flex-wrap gap-1.5">
            {([
              ["Domains", usage.domains, "domains"], ["FTP accounts", usage.ftp_accounts, "ftp"],
              ["Backups", usage.backups, "backups"], ["Cron jobs", usage.cron_jobs, "cron"],
            ] as const).map(([label, value, page]) => (
              <button key={label} onClick={() => go(page)}
                className="rounded-full bg-white px-3 py-1.5 text-[12.5px] font-semibold ring-1 ring-slate-900/10 transition hover:bg-sand-100 dark:bg-white/[.04] dark:ring-white/15 dark:hover:bg-white/10">
                {label}: <b className="tabular-nums">{value}</b>
              </button>
            ))}
          </div>
        </>
      )}

      {/* own websites */}
      {data && (
        <section aria-label="Your websites">
          <div className="mb-2.5 flex flex-wrap items-center gap-2">
            <h2 className="text-[16px] font-extrabold tracking-tight">
              {role === "reseller" ? tr("nav.websites") : tr("dash.yourWebsites")}
            </h2>
            <span className="text-[12px] font-semibold text-slate-400">{data.websites.length} site{data.websites.length === 1 ? "" : "s"}</span>
            <button className={`${btnGhost} ml-auto`} onClick={() => go("websites")}>All websites →</button>
          </div>
          {data.websites.length ? (
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
              {data.websites.slice(0, 6).map(websiteCard)}
            </div>
          ) : (
            <div className={card}>
              <EmptyState icon="laptop" title="No websites yet"
                sub="Add your first domain and LiraPanel creates the web root, Nginx vhost and PHP pool. Point the domain's DNS A record at this server first."
                action={<button className={btnAccent} onClick={() => go("websites")}>+ Add your first website</button>} />
            </div>
          )}
        </section>
      )}

      {/* tickets / announcements (rc14: no billing UI) */}
      {data && (
        <div className="grid gap-4 xl:grid-cols-2">
          <SectionCard icon="tickets" title={tr("dash.supportTickets")}
            badge={<Badge tone={data.tickets_open_count ? "amber" : "green"}>{data.tickets_open_count} open</Badge>}
            action={<button className={btnGhost} onClick={() => go("support")}>Support →</button>}>
            {data.tickets_open.length ? (
              <ul className="divide-y divide-slate-900/5 px-4 dark:divide-white/5">
                {data.tickets_open.slice(0, 5).map((t) => (
                  <li key={t.id} className="flex items-center gap-3 py-3">
                    <div className="min-w-0 flex-1 truncate text-[13.5px] font-semibold">
                      {fStr(t, "subject") || "Support ticket"}
                    </div>
                    {fStr(t, "priority") && <Badge tone={fStr(t, "priority") === "high" || fStr(t, "priority") === "urgent" ? "red" : "slate"}>{fStr(t, "priority")}</Badge>}
                    <Badge tone="amber">{fStr(t, "status") || "open"}</Badge>
                  </li>
                ))}
              </ul>
            ) : (
              <p className={`px-4 py-5 ${noteCls}`}>No open tickets. Open one and replies will appear here.</p>
            )}
            <div className="mt-auto border-t border-slate-900/5 px-4 py-3 dark:border-white/10">
              <button className={btnPrimary} onClick={() => go("support")}>+ {tr("dash.newTicket")}</button>
            </div>
          </SectionCard>

          <SectionCard icon="bell" title={tr("dash.announcements")}>
            {data.announcements.length ? (
              <ul className="divide-y divide-slate-900/5 px-4 dark:divide-white/5">
                {data.announcements.slice(0, 4).map((a) => (
                  <li key={a.id} className="py-3">
                    <div className="flex items-center gap-2">
                      <span className="min-w-0 flex-1 truncate text-[13.5px] font-bold">{fStr(a, "title") || "Announcement"}</span>
                      <Badge tone={levelTone(fStr(a, "level") || "info")}>{fStr(a, "level") || "info"}</Badge>
                    </div>
                    {fStr(a, "body") && (
                      <p className="mt-1 line-clamp-3 text-[12.5px] leading-relaxed text-slate-500 dark:text-slate-400">{fStr(a, "body")}</p>
                    )}
                  </li>
                ))}
              </ul>
            ) : (
              <p className={`px-4 py-5 ${noteCls}`}>No announcements right now.</p>
            )}
          </SectionCard>
        </div>
      )}

      {/* reseller: own customers */}
      {role === "reseller" && data && (
        <SectionCard icon="customers" title="Your customers"
          badge={<Badge tone="teal">{customers.length} customer{customers.length === 1 ? "" : "s"}</Badge>}
          action={<button className={btnGhost} onClick={() => go("users")}>Manage customers →</button>}>
          <div className="flex flex-wrap gap-1.5 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
            {([
              ["Customers", customers.length],
              ["Websites", customers.reduce((n, c) => n + (c.websites_count ?? 0), 0)],
              ["Databases", customers.reduce((n, c) => n + (c.databases_count ?? 0), 0)],
              ["Email accounts", customers.reduce((n, c) => n + (c.email_accounts ?? c.email_count ?? 0), 0)],
              ["Disk", fmtMb(customers.reduce((n, c) => n + (c.disk_mb ?? 0), 0))],
            ] as const).map(([label, value]) => (
              <span key={label} className="rounded-full bg-sand-100 px-3 py-1.5 text-[12.5px] font-semibold dark:bg-white/[.05]">
                {label}: <b className="tabular-nums">{value}</b>
              </span>
            ))}
          </div>
          {loginAsError && (
            <p role="status" className="mx-4 mt-3 rounded-xl bg-red-500/10 px-4 py-3 text-[13.5px] font-medium text-red-700 ring-1 ring-red-600/25 dark:text-red-300">
              {loginAsError}
            </p>
          )}
          <div className="overflow-x-auto">
            <table className="w-full min-w-[860px] text-left text-[13.5px]">
              <thead>
                <tr className="border-b border-slate-900/[.06] bg-sand-100/80 text-left text-[11px] font-extrabold uppercase tracking-wider text-slate-500 dark:border-white/10 dark:bg-white/[.04] dark:text-slate-400">
                  {["Customer", "Plan", "Websites", "Databases", "Email", "Disk", "Status", "Actions"].map((c) => (
                    <th key={c} className="px-4 py-2.5 font-semibold">{c}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {customers.length ? customers.map((c) => (
                  <tr key={c.id} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                    <td className="px-4 py-3">
                      <div className="font-semibold">{c.name}</div>
                      <div className="text-[12px] text-slate-500 dark:text-slate-400">{c.email}</div>
                    </td>
                    <td className="px-4 py-3">{c.plan_name ?? "—"}</td>
                    <td className="px-4 py-3 tabular-nums">{c.websites_count ?? 0}</td>
                    <td className="px-4 py-3 tabular-nums">{c.databases_count ?? 0}</td>
                    <td className="px-4 py-3 tabular-nums">{c.email_accounts ?? c.email_count ?? 0}</td>
                    <td className="px-4 py-3 tabular-nums">{fmtMb(c.disk_mb ?? 0)}</td>
                    <td className="px-4 py-3"><Badge tone={statusTone(c.status)}>{c.status}</Badge></td>
                    <td className="px-4 py-3">
                      <button className={btnGhost} disabled={busyLoginAs === c.id}
                        title={`See the panel as ${c.email} (audit-logged)`}
                        onClick={() => void loginAs(c)}>
                        {busyLoginAs === c.id ? "Switching…" : "Login as user"}
                      </button>
                    </td>
                  </tr>
                )) : (
                  <tr><td colSpan={8} className="px-5 py-10 text-center text-[13.5px] text-slate-500 dark:text-slate-400">
                    No customers yet. Add your first customer in Customers.
                  </td></tr>
                )}
              </tbody>
            </table>
          </div>
        </SectionCard>
      )}

      {/* feature tiles — exactly 7 per desktop row */}
      <section aria-label={tr("common.allFeatures")}>
        <div className="flex flex-wrap items-center gap-2.5">
          <div className="flex items-baseline gap-2">
            <h2 className="text-[16px] font-extrabold tracking-tight">{tr("common.allFeatures")}</h2>
            <span className="text-[12px] font-semibold text-slate-400">
              {q ? `${formatNumber(shownTiles)} / ${formatNumber(totalTiles)} “${query.trim()}”`
                : `${formatNumber(totalTiles)} ${tr("common.features")} · ${formatNumber(sections.length)} ${tr("common.categories")}`}
            </span>
          </div>
          <div className="ml-auto flex flex-wrap items-center gap-2">
            <SearchInput value={query} onChange={setQuery} width="w-[250px]"
              placeholder={tr("common.searchFeatures")} />
            <button className={btnGhost} onClick={() => setCollapsed({})}>{tr("common.expandAll")}</button>
            <button className={btnGhost}
              onClick={() => setCollapsed(Object.fromEntries(sections.map((s) => [s.id, true])))}>
              {tr("common.collapseAll")}
            </button>
          </div>
        </div>

        {shownSections.length === 0 ? (
          <div className={`${card} mt-3 p-8 text-center`}>
            <p className="text-[14px] font-semibold">{tr("common.noResults")} “{query.trim()}”</p>
            <p className={`mt-1 ${noteCls}`}>Try a shorter word, like “mail”, “ssl” or “backup”.</p>
            <button className={`${btnGhost} mt-4`} onClick={() => setQuery("")}>{tr("common.clearSearch")}</button>
          </div>
        ) : (
          <div className={`${card} mt-3 overflow-hidden`}>
            {shownSections.map((s, si) => {
              const open = q ? true : !collapsed[s.id];
              return (
                <section key={s.id}>
                  {/* rc16 (Salman): no left category column; one box,
                      thin divider line with small title on the line. */}
                  <div className={`flex items-center gap-3 px-4 ${si === 0 ? "pt-3" : "pt-2.5"}`}>
                    <button className="flex min-w-0 shrink items-center gap-2 rounded-full py-0.5 pr-1 text-left transition hover:opacity-80 focus:outline-none focus:ring-2 focus:ring-mint-500"
                      aria-expanded={open}
                      onClick={() => setCollapsed((c) => ({ ...c, [s.id]: open }))}>
                      <StockIcon slug={s.icon} size={18} />
                      <span className="truncate text-[11.5px] font-extrabold uppercase leading-none tracking-[0.08em] text-slate-500 dark:text-slate-400">{{ "websites-domains": tr("tiles.websitesDomains"), "files-data-apps": tr("tiles.filesDataApps"), "email-backups": tr("tiles.emailBackups"), "account-tools": tr("tiles.accountTools") }[s.id] ?? s.title}</span>
                      <span className="hidden whitespace-nowrap text-[10.5px] font-semibold sm:inline text-slate-400 dark:text-slate-500">{formatNumber(s.tiles.length)} {tr("common.features")}</span>
                      <span className={`text-[12px] leading-none text-slate-400 transition-transform ${open ? "" : "-rotate-90"}`} aria-hidden>▾</span>
                    </button>
                    <span className="h-px min-w-0 flex-1 bg-slate-900/10 dark:bg-white/10" aria-hidden />
                  </div>
                  {open && (
                    <div className="grid min-w-0 grid-cols-2 gap-1 px-3 pb-2 pt-1 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-7 xl:py-2">
                      {s.tiles.map((t) => (
                        <button key={`${s.id}-${t.label}`} title={`${t.label} — ${t.desc}`}
                          onClick={() => (t.action === "theme" ? toggleTheme() : t.page && go(t.page))}
                          className="group flex flex-col items-center gap-1 rounded-xl px-1.5 py-2.5 text-center ring-1 ring-transparent transition duration-150 hover:-translate-y-0.5 hover:bg-sand-100 hover:shadow-[0_8px_20px_-12px_rgba(16,24,40,.35)] hover:ring-slate-900/[.06] focus:outline-none focus:ring-2 focus:ring-mint-500 dark:hover:bg-white/[.05] dark:hover:ring-white/10">
                          <span className="relative grid h-[42px] w-[42px] place-items-center transition-transform duration-150 group-hover:-translate-y-0.5 group-hover:scale-[1.05]">
                            <StockIcon slug={t.icon} size={40} />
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
    </div>
  );
}

/* ---------------- announcements manager (super_admin, Settings) ----------------
 * Backend: GET /announcements = any signed-in role (customers/resellers see
 * them on their dashboard); POST/DELETE = super_admin only. App mounts this
 * only for super_admin. Demo mode shows the demo announcement and disables
 * mutations — nothing is faked. */
const DEMO_ANNOUNCEMENTS: Resource[] = [
  { id: "ann_demo1", fields: { title: "Demo announcement", body: "This is sample demo data — announcements from your host will appear here on a real install.", level: "info" }, created_at: new Date().toISOString() },
];

export function AnnouncementsManager({ demo }: { demo: boolean }) {
  const [items, setItems] = useState<Resource[]>(demo ? DEMO_ANNOUNCEMENTS : []);
  const [loading, setLoading] = useState(!demo);
  const [busy, setBusy] = useState("");
  const [msg, setMsg] = useState<{ kind: "ok" | "err"; text: string } | null>(null);
  const [form, setForm] = useState({ title: "", body: "", level: "info" });

  const load = useCallback(async () => {
    if (demo) return;
    try {
      const r = await api.announcements();
      setItems(r.data ?? []);
    } catch (e) {
      setMsg({ kind: "err", text: errText(e) });
    } finally { setLoading(false); }
  }, [demo]);
  useEffect(() => { void load(); }, [load]);

  async function create(e: FormEvent) {
    e.preventDefault();
    if (demo) return;
    setBusy("create"); setMsg(null);
    try {
      await api.createAnnouncement({
        title: form.title.trim(), body: form.body.trim(), level: form.level,
      });
      setForm({ title: "", body: "", level: "info" });
      setMsg({ kind: "ok", text: "Announcement published — customers and resellers see it on their dashboard." });
      await load();
    } catch (err) {
      setMsg({ kind: "err", text: errText(err) });
    } finally { setBusy(""); }
  }

  async function remove(a: Resource) {
    if (demo) return;
    if (!window.confirm(`Delete announcement "${fStr(a, "title") || a.id}"?`)) return;
    setBusy(a.id); setMsg(null);
    try {
      await api.deleteAnnouncement(a.id);
      setMsg({ kind: "ok", text: "Announcement deleted." });
      await load();
    } catch (err) {
      setMsg({ kind: "err", text: errText(err) });
    } finally { setBusy(""); }
  }

  return (
    <section className={`${card} p-5`}>
      <div className="mb-1 flex flex-wrap items-center gap-2">
        <StockIcon slug="bell" size={24} />
        <h2 className="text-[15px] font-extrabold tracking-tight">Announcements</h2>
        <Badge tone="teal">{items.length} published</Badge>
        <span className="ml-auto">
          <button className={btnGhost} disabled={demo || loading}
            onClick={() => { setLoading(true); void load(); }}>
            {loading ? "Refreshing…" : "↻ Refresh"}
          </button>
        </span>
      </div>
      <p className={`mb-4 ${noteCls}`}>
        Shown to every customer and reseller on their dashboard — use for
        maintenance notices and service updates. Super admin only.
      </p>
      {msg && (
        <p role="status" className={`mb-4 rounded-xl px-4 py-3 text-[13.5px] font-medium ring-1 ${
          msg.kind === "ok"
            ? "bg-emerald-500/10 text-emerald-800 ring-emerald-600/25 dark:text-emerald-200"
            : "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300"}`}>{msg.text}</p>
      )}
      {demo && (
        <p className={`mb-4 rounded-xl bg-amber-500/10 px-4 py-3 text-[13.5px] font-medium text-amber-800 ring-1 ring-amber-600/25 dark:text-amber-200`}>
          Demo mode — showing a sample announcement. Creating and deleting
          announcements is disabled until you sign in on a real install.
        </p>
      )}

      <form className="grid gap-3 sm:grid-cols-[1fr_180px]" onSubmit={create}>
        <label><span className={labelCls}>Title</span>
          <input required maxLength={200} disabled={demo} value={form.title}
            onChange={(e) => setForm({ ...form, title: e.target.value })}
            className={inputCls} placeholder="Scheduled maintenance on Sunday" /></label>
        <label><span className={labelCls}>Level</span>
          <select disabled={demo} value={form.level}
            onChange={(e) => setForm({ ...form, level: e.target.value })} className={inputCls}>
            <option value="info">Info</option>
            <option value="warning">Warning</option>
            <option value="maintenance">Maintenance</option>
          </select></label>
        <label className="sm:col-span-2"><span className={labelCls}>Message</span>
          <textarea required maxLength={5000} rows={3} disabled={demo} value={form.body}
            onChange={(e) => setForm({ ...form, body: e.target.value })}
            className={inputCls} placeholder="What customers need to know, and when…" /></label>
        <div className="sm:col-span-2">
          <button className={btnPrimary} disabled={demo || busy === "create"}>
            {busy === "create" ? "Publishing…" : "Publish announcement"}
          </button>
        </div>
      </form>

      <div className="mt-5 border-t border-slate-900/5 pt-4 dark:border-white/10">
        {loading ? <p className={noteCls}>Loading announcements…</p>
          : items.length ? (
            <ul className="divide-y divide-slate-900/5 dark:divide-white/5">
              {items.map((a) => (
                <li key={a.id} className="flex flex-wrap items-start gap-3 py-3">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-[13.5px] font-bold">{fStr(a, "title") || "Announcement"}</span>
                      <Badge tone={levelTone(fStr(a, "level") || "info")}>{fStr(a, "level") || "info"}</Badge>
                      {a.created_at && (
                        <span className="text-[11.5px] text-slate-400">
                          {new Date(a.created_at).toLocaleString()}
                        </span>
                      )}
                    </div>
                    {fStr(a, "body") && (
                      <p className="mt-1 whitespace-pre-wrap text-[12.5px] leading-relaxed text-slate-500 dark:text-slate-400">
                        {fStr(a, "body")}
                      </p>
                    )}
                  </div>
                  <button className={btnDanger} disabled={demo || busy === a.id}
                    onClick={() => void remove(a)}>
                    {busy === a.id ? "Deleting…" : "Delete"}
                  </button>
                </li>
              ))}
            </ul>
          ) : <p className={noteCls}>No announcements published yet.</p>}
      </div>
    </section>
  );
}
