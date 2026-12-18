// SPDX-License-Identifier: AGPL-3.0-only
// rc8: sidebar dropdown submenus + FOCUSED subpages. Salman: pages were
// overloaded, so every big menu now splits into one-purpose subpages
// (page id "parent:child", e.g. "dns:zones"). DNS and Email are fully
// split here; Docker gets a live install-progress modal; PHP Manager is
// a real page; the other parents get focused rc8 panels built on the
// same APIs the monolithic pages used (App.tsx only routes + shells).
//
// Backend contract (rc8, implemented in parallel — everything below is
// defensive and degrades honestly on 404 / demo):
//   GET  /api/v1/dns/bind                BIND9 status + nameservers
//   POST /api/v1/dns/bind/{start|stop|restart}   (fallback POST /dns/bind {action})
//   GET/POST /api/v1/dns/zones/{id}/dnssec, GET/POST /api/v1/dns/nameservers
//   POST /api/v1/docker/catalog/{app}/install -> { job_id } (or sync access)
//   GET  /api/v1/docker/install-jobs/{job_id}  poll 1s: progress/phase/log,
//        access_url=http://<serverIP>:<port>/ (rc19 public port, NOT the
//        blank-page /apps/<stack>/ subpath), proxy_url secondary, port,
//        health, access_ready, status installing|starting|running
//   GET  /api/v1/docker/stacks           stacks incl. the same access fields
//   GET  /api/v1/php/manager             versions + extensions
//   POST /api/v1/php/manager/...         install version / extension / rebuild
//   GET  /api/v1/php/jobs/{id}           poll live job log
// Light/day theme is the default everywhere; dark only on user choice.
import {
  useCallback, useEffect, useMemo, useRef, useState,
  type FormEvent, type ReactNode,
} from "react";
import {
  api, apiDownload, apiRequest, ApiError, demoCatalog, demoDatabases,
  type Account, type PanelRole, type Resource, type Website,
} from "./api";
import { StockIcon, iconOrProduct, productIcon } from "./stock-icons";
import {
  AccessCard, Badge, EmptyState, Modal, SearchInput, Spinner, StatStrip,
  absoluteSiteUrl, btnAccent, btnDanger, btnGhost, btnPrimary, card, errText,
  fmtDate, inputCls, labelCls, noteCls, publicAccessUrl, statusTone, tdCls, thCls,
} from "./ui";
import { CopyBtn, PanelDomainCard, WebmailButton, changeLoginEmail, fetchWebmailInfo, type WebmailInfo } from "./pages-rc6";
import {
  ADD_WEBSITE_APPS, CmsInstallModal, PHP_VERSION_OPTIONS, cmsCredentialRows,
  cmsJobDone, cmsJobFailed, fetchIpOptions, startCmsInstall, waitForCmsInstall,
  type CmsInstallJob, type IpRecord,
} from "./pages-rc20";
import { InstallCommandBuilder } from "./pages-rc23";
import {
  ChangePasswordModal, CreateHeader, DatabaseImportModal, FieldError,
  PasswordField, SummaryStrip, UploadLimitsPanel,
} from "./pages-rc27";

/* ===================================================================== */
/* Submenu definitions (single source of truth for App.tsx sidebar)      */
/* ===================================================================== */

export interface NavChild { id: string; label: string; blurb: string }
const c = (id: string, label: string, blurb: string): NavChild => ({ id, label, blurb });

export const SUBMENUS: Record<string, NavChild[]> = {
  websites: [
    c("all", "All Sites", "Every website on this account — status, PHP, SSL, disk"),
    c("add", "Add Website", "Create a website: domain, web root and vhost"),
    c("wordpress", "WordPress", "One-click WordPress installs"),
    c("ssl", "SSL Certificates", "Free Let's Encrypt HTTPS per website"),
    c("php-settings", "PHP Settings", "Per-website PHP version and limits"),
  ],
  domains: [
    c("all", "All Domains", "Addon domains and every domain on the account"),
    c("subdomains", "Subdomains", "Create sub.example.com sites"),
    c("aliases", "Aliases", "Parked domains pointing at a website"),
    c("redirects", "Redirects", "301 / 302 domain redirects"),
  ],
  databases: [
    c("all", "All Databases", "MariaDB databases — create and delete"),
    c("phpmyadmin", "phpMyAdmin", "Browser database manager, one-click login"),
    c("import-export", "Import / Export", "Download a SQL dump or import one"),
    c("users", "Users & Privileges", "Database users, passwords and privileges"),
  ],
  email: [
    c("accounts", "Accounts", "Mailboxes on your domains"),
    c("forwarders", "Forwarders", "Aliases that forward to another inbox"),
    c("autoresponders", "Autoresponders", "Automatic reply while you are away"),
    c("webmail", "Webmail", "Open WebMail in the browser"),
    c("queue", "Mail Queue", "Postfix queue — waiting and deferred mail"),
    c("deliverability", "Deliverability", "DKIM / SPF / DMARC records and checks"),
    c("settings", "Settings", "Mail domains, DKIM keys and server status"),
  ],
  dns: [
    c("zones", "Zones", "DNS zones on this server — list only"),
    c("records", "Records", "Record editor for one zone (A, MX, TXT…)"),
    c("dnssec", "DNSSEC", "Sign zones and publish DS records"),
    c("nameservers", "Nameservers", "NS hostnames to set at your registrar"),
    c("bind", "BIND9 Server", "Authoritative DNS server status and controls"),
  ],
  docker: [
    c("catalog", "Catalog", "One-click Docker apps with live install progress"),
    c("stacks", "Stacks", "Compose stacks — Open App links and lifecycle"),
    c("containers", "Containers", "Every container — start, stop, logs, remove"),
    c("install-progress", "Install Progress", "Live and recent app install jobs"),
  ],
  applications: [
    c("installed", "Installed", "Apps already installed on your sites"),
    c("wordpress", "WordPress", "One-click WordPress install"),
    c("catalog", "CMS Catalog", "Drupal, Joomla, Ghost, Nextcloud and more"),
  ],
  security: [
    c("overview", "Overview", "Security posture at a glance"),
    c("2fa", "Two-Factor (2FA)", "Authenticator app and recovery codes"),
    c("firewall", "Firewall", "UFW ports and Fail2ban jails"),
    c("ssh-keys", "SSH Keys", "Keys allowed to log in to the server"),
    c("malware", "Malware", "ClamAV scans and file integrity"),
    c("audit", "Audit Log", "Who did what, and login history"),
  ],
  monitoring: [
    c("service-monitor", "Service Monitor", "CPU, memory, disk, network and runtimes"),
    c("history", "History", "Metrics history charts and services"),
    c("alerts", "Alerts", "Alert rules, events and notifications"),
    c("uptime", "Uptime", "Website up/down checks"),
  ],
  settings: [
    c("general", "General", "Profile, login email and password"),
    c("panel-domain", "Panel Domain", "Hostname and SSL for this panel"),
    c("php-manager", "PHP Manager", "PHP versions & extensions — switch version, enable/disable"),
    c("ip-management", "IP Management", "Shared & dedicated IPs assigned to your account"),
    c("install-command", "Install Command", "Pick features, copy the install command"),
    c("announcements", "Announcements", "Notices shown on customer dashboards"),
    c("logs", "Logs", "Per-website error/access logs and usage"),
  ],
  platform: [
    c("overview", "Overview", "Platform tools at a glance"),
    c("php-manager", "PHP Manager", "PHP versions & extensions — install, enable/disable, rebuild"),
    c("ip-management", "IP Management", "Shared & dedicated IPs — add, assign to accounts, rDNS"),
    c("web-server", "Web Server", "Nginx / Apache choice and config preview"),
    c("ai-cloud", "AI & Cloud", "AI assistant and cloud providers"),
    c("rbac-sso", "Roles & SSO", "Custom roles (RBAC) and single sign-on"),
    c("install-command", "Install Command", "Pick features (Docker, Fail2ban, ClamAV…), copy the install command"),
  ],
};

/** Children a role may not see (backend also enforces this). */
const CHILD_ROLES: Record<string, PanelRole[]> = {
  "dns:bind": ["super_admin"],
  "dns:dnssec": ["super_admin", "reseller"],
  "email:queue": ["super_admin", "reseller"],
  "email:settings": ["super_admin", "reseller"],
  "security:firewall": ["super_admin", "reseller"],
  "security:ssh-keys": ["super_admin"],
  "security:malware": ["super_admin", "reseller"],
  "settings:panel-domain": ["super_admin"],
  "settings:install-command": ["super_admin"],
  "platform:install-command": ["super_admin"],
  /* rc20: settings:php-manager + settings:ip-management are visible to
   * every role (admin / reseller / customer). Non-admins get a read /
   * own-account view — the backend enforces install/assign rights. */
  "settings:announcements": ["super_admin"],
};

export function childrenFor(parent: string, role: PanelRole): NavChild[] {
  return (SUBMENUS[parent] ?? []).filter((ch) => {
    const allowed = CHILD_ROLES[`${parent}:${ch.id}`];
    return !allowed || allowed.includes(role);
  });
}
export const defaultChild = (parent: string, role: PanelRole): string =>
  childrenFor(parent, role)[0]?.id ?? "";
/** "dns:zones" -> ["dns","zones"]; "dns" -> ["dns",""]. */
export function splitPage(page: string): [string, string] {
  const i = page.indexOf(":");
  return i < 0 ? [page, ""] : [page.slice(0, i), page.slice(i + 1)];
}

/* ===================================================================== */
/* Defensive helpers                                                     */
/* ===================================================================== */

type Rec = Record<string, unknown>;
const asRec = (v: unknown): Rec => (v && typeof v === "object" && !Array.isArray(v) ? (v as Rec) : {});
/** Unwrap {data:{...}} one level when data is an object. */
const unwrap = (v: unknown): Rec => {
  const r = asRec(v);
  const d = asRec(r.data);
  return Object.keys(d).length ? { ...r, ...d } : r;
};
function listOf(v: unknown, ...keys: string[]): Rec[] {
  if (Array.isArray(v)) return v.map(asRec);
  const r = asRec(v);
  if (Array.isArray(r.data)) return (r.data as unknown[]).map(asRec);
  const d = asRec(r.data);
  for (const k of [...keys, "items", "results", "list"]) {
    if (Array.isArray(r[k])) return (r[k] as unknown[]).map(asRec);
    if (Array.isArray(d[k])) return (d[k] as unknown[]).map(asRec);
  }
  return [];
}
/** rc18: list state must always be a real array of real objects. */
const asList = <T,>(v: unknown): T[] => (Array.isArray(v) ? (v.filter(Boolean) as T[]) : []);
const pick = (r: Rec, ...keys: string[]): string => {
  for (const k of keys) {
    const v = r[k];
    if (v !== undefined && v !== null && String(v) !== "") return String(v);
  }
  return "";
};
const pickBool = (r: Rec, ...keys: string[]): boolean | undefined => {
  for (const k of keys) {
    const v = r[k];
    if (v === true || v === 1 || v === "true" || v === "yes") return true;
    if (v === false || v === 0 || v === "false" || v === "no") return false;
  }
  return undefined;
};
const pickNum = (r: Rec, ...keys: string[]): number | undefined => {
  for (const k of keys) {
    if (r[k] !== undefined && r[k] !== null && r[k] !== "" && Number.isFinite(Number(r[k]))) return Number(r[k]);
  }
  return undefined;
};
const strList = (v: unknown): string[] =>
  Array.isArray(v) ? v.map((x) => (typeof x === "object" ? pick(asRec(x), "name", "value", "host", "hostname", "line", "message") : String(x))).filter(Boolean)
    : typeof v === "string" && v ? v.split(/\r?\n/).filter(Boolean) : [];
const isMissing = (e: unknown): boolean =>
  e instanceof ApiError && [404, 405, 501].includes(e.status);
/** Open an API-returned URL in a new tab — http(s)/relative only, and
 *  report popup blocking instead of claiming success. */
const openExternal = (raw: string): boolean => {
  const v = (raw ?? "").trim();
  if (!v) return false;
  let target = "";
  if (v.startsWith("/") && !v.startsWith("//")) target = v;
  else {
    try {
      const parsed = new URL(v);
      if (parsed.protocol === "http:" || parsed.protocol === "https:") target = parsed.href;
    } catch { return false; }
  }
  if (!target) return false;
  return window.open(target, "_blank", "noreferrer") !== null;
};
const fStr = (r: Resource, ...keys: string[]): string => {
  if (!r || typeof r !== "object") return "";
  const flat = r as unknown as Rec;
  for (const k of keys) {
    const v = r.fields?.[k] ?? flat[k];
    if (v !== undefined && v !== null && String(v) !== "") return String(v);
  }
  return "";
};
const fBool = (r: Resource, key: string): boolean =>
  !!r && typeof r === "object" && (r.fields?.[key] === true || r.fields?.[key] === 1 || r.fields?.[key] === "true");

type Msg = { kind: "ok" | "err"; text: string } | null;
const DEMO_MSG: Msg = { kind: "err", text: "Demo mode — the API is offline, so changes are disabled. Sign in on a real install to make changes." };
const DEMO_NOTE = "Demo mode — the API is offline. Lists are empty/sample and changes are disabled; nothing here is faked.";

function Banner({ msg }: { msg: Msg }) {
  if (!msg) return null;
  return (
    <p role="status" className={`rounded-xl px-4 py-3 text-[13.5px] font-medium ring-1 ${msg.kind === "ok"
      ? "bg-emerald-500/10 text-emerald-800 ring-emerald-600/25 dark:text-emerald-200"
      : "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300"}`}>{msg.text}</p>
  );
}
const warnCls = "rounded-xl bg-amber-500/10 px-4 py-3 text-[13px] leading-relaxed text-amber-800 ring-1 ring-amber-600/30 dark:text-amber-200";
const preCls = "job-log nice-scroll max-h-[320px] overflow-auto whitespace-pre-wrap break-all rounded-xl bg-[#0a1517] p-4 font-mono text-[12px] leading-relaxed text-slate-100";

function useRunner(demo: boolean, setMsg: (m: Msg) => void) {
  const [busy, setBusy] = useState("");
  const run = useCallback(async <T extends { message?: string }>(
    key: string, fn: () => Promise<T>, okText: string,
  ): Promise<T | null> => {
    if (demo) { setMsg(DEMO_MSG); return null; }
    setBusy(key); setMsg(null);
    try {
      const res = await fn();
      setMsg({ kind: "ok", text: res?.message || okText });
      return res;
    } catch (e) {
      setMsg({ kind: "err", text: errText(e) });
      return null;
    } finally { setBusy(""); }
  }, [demo, setMsg]);
  return { busy, setBusy, run };
}

/** Focused subpage frame: breadcrumb header + sibling pills + content.
 *  One purpose per page — the pills make the split visible on mobile too. */
export function SectionShell({ parent, parentLabel, child, icon, role, go, actions, children }: {
  parent: string; parentLabel: string; child: string; icon: string;
  role: PanelRole; go: (page: string) => void; actions?: ReactNode; children: ReactNode;
}) {
  const siblings = childrenFor(parent, role);
  const current = siblings.find((s) => s.id === child) ?? siblings[0];
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <span className="grid h-11 w-11 shrink-0 place-items-center rounded-xl bg-white ring-1 ring-slate-900/[.06] dark:bg-white/[.05] dark:ring-white/10">
          <StockIcon slug={icon} size={30} />
        </span>
        <div className="min-w-0">
          <p className="text-[11.5px] font-extrabold uppercase tracking-[.1em] text-slate-400">
            {parentLabel} <span aria-hidden className="mx-0.5 text-mint-600 dark:text-mint-400">›</span>
            <span className="text-pine-700 dark:text-mint-400">{current?.label ?? child}</span>
          </p>
          <h2 className="truncate text-[19px] font-extrabold leading-tight tracking-tight">{current?.label ?? parentLabel}</h2>
          {current?.blurb && <p className={noteCls}>{current.blurb}</p>}
        </div>
        {actions && <div className="ml-auto flex flex-wrap items-center gap-2">{actions}</div>}
      </div>
      {siblings.length > 1 && (
        <nav aria-label={`${parentLabel} sections`} className="nice-scroll -mx-1 flex gap-1.5 overflow-x-auto px-1 pb-1">
          {siblings.map((s) => (
            <button key={s.id} type="button" aria-current={s.id === current?.id ? "page" : undefined}
              onClick={() => go(`${parent}:${s.id}`)}
              className={`shrink-0 rounded-full px-3.5 py-1.5 text-[12.5px] font-bold ring-1 transition ${s.id === current?.id
                ? "bg-pine-700 text-white ring-pine-700 dark:bg-mint-500 dark:text-[#06231f] dark:ring-mint-500"
                : "bg-white text-slate-600 ring-slate-900/10 hover:bg-sand-100 hover:text-ink dark:bg-white/[.04] dark:text-slate-300 dark:ring-white/15 dark:hover:bg-white/10"}`}>
              {s.label}
            </button>
          ))}
        </nav>
      )}
      {children}
    </div>
  );
}

function TableCard({ icon, title, badge, search, children }: {
  icon: string; title: string; badge?: ReactNode;
  search?: { value: string; onChange: (v: string) => void; placeholder: string };
  children: ReactNode;
}) {
  return (
    <section className={`${card} overflow-hidden`}>
      <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
        <StockIcon slug={icon} size={24} />
        <h3 className="text-[15px] font-extrabold tracking-tight">{title}</h3>
        {badge}
        {search && <span className="ml-auto"><SearchInput value={search.value} onChange={search.onChange} placeholder={search.placeholder} /></span>}
      </div>
      <div className="overflow-x-auto">{children}</div>
    </section>
  );
}
const THead = ({ cols }: { cols: string[] }) => (
  <thead><tr className="border-b border-slate-900/[.06] bg-sand-100/80 text-[11px] font-extrabold uppercase tracking-wider text-slate-500 dark:border-white/10 dark:bg-white/[.04] dark:text-slate-400">
    {cols.map((col) => <th key={col} className={thCls}>{col}</th>)}
  </tr></thead>
);
const emptyRow = (cols: number, text: string) => (
  <tr><td colSpan={cols} className="px-5 py-10 text-center text-[13.5px] text-slate-500 dark:text-slate-400">{text}</td></tr>
);
const rowCls = "border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]";

/** Owner picker for admins/resellers (hidden for customers / single user). */
function useOwners(demo: boolean, enabled: boolean) {
  const [owners, setOwners] = useState<Account[]>([]);
  useEffect(() => {
    if (demo || !enabled) return;
    api.accounts().then((r) => setOwners(asList<Account>(r.data))).catch(() => undefined);
  }, [demo, enabled]);
  return owners;
}
function OwnerSelect({ owners, value, onChange }: { owners: Account[]; value: string; onChange: (v: string) => void }) {
  if (owners.length <= 1) return null;
  return (
    <label><span className={labelCls}>Owner</span>
      <select value={value} onChange={(e) => onChange(e.target.value)} className={inputCls}>
        <option value="">Me (default)</option>
        {owners.map((a) => <option key={a.id} value={a.id}>{a.name} ({a.email})</option>)}
      </select></label>
  );
}
const ownerBody = (ownerId: string) => (ownerId ? { owner_id: ownerId } : {});

/* rc19: publicAccessUrl lives in ui.tsx (shared with pages-rc6).
 * It prefers the absolute public-port URL, synthesises
 * http://<current-host>:<port>/ when only a port is known, and uses
 * an explicit API /apps/<stack>/ path ONLY when no port is known —
 * the old invented /apps/<stack>/ fallback blanked n8n-style apps. */
export { publicAccessUrl };
const isLoopbackUrl = (raw: string) => /\/\/(127\.0\.0\.1|localhost|0\.0\.0\.0|\[::1\])[:/]/.test(raw || "");
/** Health/access state that means "not responding yet — keep waiting". */
const healthPending = (health: string) =>
  /starting|installing|pending|checking|waiting|unhealthy|not[-_ ]?ready/i.test(health || "");

/* ===================================================================== */
/* DNS — fully split: Zones | Records | DNSSEC | Nameservers | BIND9     */
/* ===================================================================== */

const zoneDomain = (z: Resource) => fStr(z, "domain", "name") || z.id;

function useZones(demo: boolean, setMsg: (m: Msg) => void) {
  const [zones, setZones] = useState<Resource[]>([]);
  const [loading, setLoading] = useState(!demo);
  const load = useCallback(async () => {
    const r = await api.dnsZones();
    setZones(r.data ?? []);
    return r.data ?? [];
  }, []);
  useEffect(() => {
    if (demo) return;
    load().catch((e) => setMsg({ kind: "err", text: errText(e) })).finally(() => setLoading(false));
  }, [demo, load, setMsg]);
  return { zones, setZones, loading, setLoading, load };
}

export function DnsSectionPage({ section, demo, role, websites, go }: {
  section: string; demo: boolean; role: PanelRole; websites: Website[]; go: (p: string) => void;
}) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const owners = useOwners(demo, role !== "customer");
  const { zones, loading, setLoading, load } = useZones(demo, setMsg);
  const [query, setQuery] = useState("");
  const [form, setForm] = useState({ domain: "", owner_id: "" });

  if (section === "records") return <DnsRecordsPage demo={demo} zones={zones} zonesLoading={loading} go={go} />;
  if (section === "dnssec") return <DnssecPage demo={demo} zones={zones} zonesLoading={loading} />;
  if (section === "nameservers") return <NameserversPage demo={demo} role={role} zones={zones} />;
  if (section === "bind") return <BindPage demo={demo} zones={zones} />;

  /* zones — list only (+ create). Records live on their own page. */
  const shown = zones.filter((z) => !query.trim() || zoneDomain(z).toLowerCase().includes(query.trim().toLowerCase()));
  const zoneDomains = new Set(zones.map((z) => zoneDomain(z).toLowerCase()));
  const missingSites = websites.filter((w) => w.kind !== "redirect" && !zoneDomains.has((w.domain ?? "").toLowerCase()));
  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <StatStrip items={[
        { label: "DNS zones", value: String(zones.length), sub: "served by this panel", icon: "satellite" },
        { label: "Websites", value: String(websites.length), sub: `${missingSites.length} without a zone`, icon: "laptop" },
        { label: "Record editor", value: "Records →", sub: "one zone at a time", icon: "notepad" },
        { label: "Nameservers", value: "NS →", sub: "set these at your registrar", icon: "globe" },
      ]} />
      <section className={`${card} p-5`}>
        <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Create DNS zone</h3>
        <p className={`mb-4 ${noteCls}`}>A zone holds all DNS records for one domain. New websites get a zone with default records automatically — create one here for domains hosted elsewhere.</p>
        <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
          e.preventDefault();
          const res = await run("zone", () => api.createDnsZone({ domain: form.domain.trim().toLowerCase(), ...ownerBody(form.owner_id) }), `Zone ${form.domain.trim()} created.`);
          if (res) { setForm({ domain: "", owner_id: "" }); await load().catch(() => undefined); }
        }}>
          <label className="min-w-[240px] flex-1"><span className={labelCls}>Domain</span>
            <input required value={form.domain} onChange={(e) => setForm({ ...form, domain: e.target.value })}
              placeholder="example.com" className={inputCls} /></label>
          <OwnerSelect owners={owners} value={form.owner_id} onChange={(v) => setForm({ ...form, owner_id: v })} />
          <button className={btnPrimary} disabled={busy === "zone"}>{busy === "zone" ? "Creating…" : "Create zone"}</button>
        </form>
        {missingSites.length > 0 && (
          <div className="mt-4 flex flex-wrap items-center gap-1.5">
            <span className="text-[12px] font-bold text-slate-400">Websites without a zone:</span>
            {missingSites.slice(0, 8).map((w) => (
              <button key={w.id} type="button" className={btnGhost} disabled={busy === `zone-${w.domain}`}
                onClick={async () => {
                  const res = await run(`zone-${w.domain}`, () => api.createDnsZone({ domain: w.domain }), `Zone ${w.domain} created with default records.`);
                  if (res) await load().catch(() => undefined);
                }}>+ {w.domain}</button>
            ))}
          </div>
        )}
      </section>
      <TableCard icon="satellite" title="DNS zones" badge={<Badge tone="teal">{shown.length} of {zones.length}</Badge>}
        search={{ value: query, onChange: setQuery, placeholder: "Search zone…" }}>
        <table className="w-full min-w-[720px] text-left text-[13.5px]">
          <THead cols={["Zone", "Serial", "Created", "Actions"]} />
          <tbody>
            {loading ? emptyRow(4, "Loading zones…")
              : shown.length ? shown.map((z) => (
                <tr key={z.id} className={rowCls}>
                  <td className={`${tdCls} font-bold`}>
                    <span className="flex items-center gap-2"><StockIcon slug="globe" size={22} />{zoneDomain(z)}</span>
                    {fStr(z, "status") && <span className="mt-0.5 block"><Badge tone={statusTone(fStr(z, "status"))}>{fStr(z, "status")}</Badge></span>}
                  </td>
                  <td className={`${tdCls} tabular-nums`}>{fStr(z, "serial") || "—"}</td>
                  <td className={tdCls}>{fmtDate(z.created_at || fStr(z, "created_at"))}</td>
                  <td className={tdCls}><div className="flex flex-wrap gap-1.5">
                    <button className={btnAccent} onClick={() => {
                      try { sessionStorage.setItem("lirapanel-dns-zone", z.id); } catch { /* ignore */ }
                      go("dns:records");
                    }}>Edit records →</button>
                    <button className={btnGhost} disabled={busy === `export-${z.id}`} onClick={async () => {
                      if (demo) { setMsg(DEMO_MSG); return; }
                      try {
                        const r = await api.exportDnsZone(z.id);
                        const blob = new Blob([r.data.zone_file || ""], { type: "text/plain" });
                        const a = document.createElement("a");
                        a.href = URL.createObjectURL(blob); a.download = `${zoneDomain(z)}.zone`; a.click();
                        URL.revokeObjectURL(a.href);
                        setMsg({ kind: "ok", text: `Zone file downloaded: ${zoneDomain(z)}.zone` });
                      } catch (err) { setMsg({ kind: "err", text: errText(err) }); }
                    }}>Export zone file</button>
                    <button className={btnDanger} disabled={busy === `del-${z.id}`} onClick={async () => {
                      if (!window.confirm(`Delete DNS zone ${zoneDomain(z)} and all its records? The domain stops resolving from this server.`)) return;
                      if (await run(`del-${z.id}`, () => api.deleteDnsZone(z.id), `Zone ${zoneDomain(z)} deleted.`)) await load().catch(() => undefined);
                    }}>Delete</button>
                  </div></td>
                </tr>
              )) : emptyRow(4, query ? `No zone matches “${query.trim()}”.` : demo ? "No DNS zones in demo mode." : "No DNS zones yet. Create one above.")}
          </tbody>
        </table>
      </TableCard>
      <div className="flex justify-end">
        <button className={btnGhost} disabled={demo || loading}
          onClick={async () => { setLoading(true); await load().catch((e) => setMsg({ kind: "err", text: errText(e) })); setLoading(false); }}>
          ↻ Refresh zones</button>
      </div>
    </div>
  );
}

function DnsRecordsPage({ demo, zones, zonesLoading, go }: {
  demo: boolean; zones: Resource[]; zonesLoading: boolean; go: (p: string) => void;
}) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const [zoneId, setZoneId] = useState(() => {
    try { return sessionStorage.getItem("lirapanel-dns-zone") ?? ""; } catch { return ""; }
  });
  const zone = zones.find((z) => z.id === zoneId) ?? zones[0];
  const [records, setRecords] = useState<Resource[]>([]);
  const [recLoading, setRecLoading] = useState(false);
  const [query, setQuery] = useState("");
  const blank = { name: "@", type: "A", value: "", ttl: "3600", priority: "" };
  const [form, setForm] = useState(blank);
  const [editRec, setEditRec] = useState<Resource | null>(null);
  const [template, setTemplate] = useState({ kind: "website", ip: "" });
  const [prop, setProp] = useState({ domain: "", type: "A" });
  const [propResult, setPropResult] = useState<string>("");

  const loadRecords = useCallback(async (id: string) => {
    setRecLoading(true);
    try { setRecords((await api.dnsRecords(id)).data ?? []); }
    finally { setRecLoading(false); }
  }, []);
  useEffect(() => {
    if (demo || !zone?.id) { setRecords([]); return; }
    loadRecords(zone.id).catch((e) => setMsg({ kind: "err", text: errText(e) }));
  }, [demo, zone?.id, loadRecords]);

  const shown = records.filter((r) => !query.trim()
    || `${fStr(r, "name")} ${fStr(r, "type")} ${fStr(r, "value")}`.toLowerCase().includes(query.trim().toLowerCase()));
  const recBody = () => ({
    name: form.name.trim() || "@", type: form.type, value: form.value.trim(),
    ttl: parseInt(form.ttl, 10) || 3600,
    ...(form.priority ? { priority: parseInt(form.priority, 10) || 0 } : {}),
  });

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <section className={`${card} flex flex-wrap items-end gap-3 p-5`}>
        <label className="min-w-[260px] flex-1"><span className={labelCls}>Zone being edited</span>
          <select value={zone?.id ?? ""} className={inputCls} aria-label="DNS zone"
            onChange={(e) => { setZoneId(e.target.value); setEditRec(null); setForm(blank);
              try { sessionStorage.setItem("lirapanel-dns-zone", e.target.value); } catch { /* ignore */ } }}>
            {zones.length ? zones.map((z) => <option key={z.id} value={z.id}>{zoneDomain(z)}</option>)
              : <option value="">{zonesLoading ? "Loading zones…" : "No zones yet"}</option>}
          </select></label>
        <button className={btnGhost} onClick={() => go("dns:zones")}>← All zones</button>
        <button className={btnGhost} disabled={demo || !zone || recLoading}
          onClick={() => zone && loadRecords(zone.id).catch((e) => setMsg({ kind: "err", text: errText(e) }))}>
          {recLoading ? "Loading…" : "↻ Refresh records"}</button>
      </section>

      <section className={`${card} p-5`}>
        <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">{editRec ? "Edit record" : "Add record"}{zone ? ` — ${zoneDomain(zone)}` : ""}</h3>
        <p className={`mb-4 ${noteCls}`}>Name <code className="font-semibold">@</code> is the domain itself. MX/TXT values are stored exactly as typed.</p>
        <form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-6" onSubmit={async (e) => {
          e.preventDefault();
          if (!zone) { setMsg({ kind: "err", text: "Create a DNS zone first (DNS → Zones)." }); return; }
          const res = editRec
            ? await run("record", () => api.patchDnsRecord(editRec.id, recBody()), "Record updated.")
            : await run("record", () => api.createDnsRecord(zone.id, recBody()), "Record added.");
          if (res) { setForm(blank); setEditRec(null); await loadRecords(zone.id).catch(() => undefined); }
        }}>
          <label><span className={labelCls}>Name</span>
            <input required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="@ or www" className={inputCls} /></label>
          <label><span className={labelCls}>Type</span>
            <select value={form.type} onChange={(e) => setForm({ ...form, type: e.target.value })} className={inputCls}>
              {["A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV", "CAA", "PTR"].map((t) => <option key={t}>{t}</option>)}
            </select></label>
          <label className="sm:col-span-2"><span className={labelCls}>Value</span>
            <input required value={form.value} onChange={(e) => setForm({ ...form, value: e.target.value })}
              placeholder={form.type === "MX" ? "mail.example.com" : form.type === "TXT" ? "v=spf1 …" : "203.0.113.10"} className={`${inputCls} font-mono text-[13px]`} /></label>
          <label><span className={labelCls}>TTL (sec)</span>
            <input type="number" min="60" value={form.ttl} onChange={(e) => setForm({ ...form, ttl: e.target.value })} className={inputCls} /></label>
          <label><span className={labelCls}>Priority (MX/SRV)</span>
            <input type="number" min="0" value={form.priority} onChange={(e) => setForm({ ...form, priority: e.target.value })} placeholder="10" className={inputCls} /></label>
          <div className="flex items-end gap-2">
            <button className={btnPrimary} disabled={busy === "record" || !zone}>{busy === "record" ? "Saving…" : editRec ? "Save record" : "Add record"}</button>
            {editRec && <button type="button" className={btnGhost} onClick={() => { setEditRec(null); setForm(blank); }}>Cancel</button>}
          </div>
        </form>
        <form className="mt-4 flex flex-wrap items-end gap-3 border-t border-slate-900/5 pt-4 dark:border-white/10" onSubmit={async (e) => {
          e.preventDefault();
          if (!zone) return;
          if (!window.confirm(`Apply the "${template.kind}" template to ${zoneDomain(zone)} using IP ${template.ip}? This adds or replaces template records.`)) return;
          const res = await run("template", () => api.applyDnsTemplate(zone.id, template.kind, template.ip.trim()),
            `Template "${template.kind}" applied to ${zoneDomain(zone)}.`);
          if (res) await loadRecords(zone.id).catch(() => undefined);
        }}>
          <label><span className={labelCls}>Record template</span>
            <select value={template.kind} onChange={(e) => setTemplate({ ...template, kind: e.target.value })} className={inputCls}>
              <option value="website">Website (A + www)</option>
              <option value="mail">Mail (MX + SPF + DMARC)</option>
              <option value="full">Full (website + mail)</option>
            </select></label>
          <label className="min-w-[200px]"><span className={labelCls}>Server IP</span>
            <input required value={template.ip} onChange={(e) => setTemplate({ ...template, ip: e.target.value })} placeholder="203.0.113.10" className={inputCls} /></label>
          <button className={btnGhost} disabled={busy === "template" || !zone}>{busy === "template" ? "Applying…" : "Apply template"}</button>
        </form>
      </section>

      <TableCard icon="notepad" title={`Records${zone ? ` — ${zoneDomain(zone)}` : ""}`}
        badge={<Badge tone="teal">{shown.length} of {records.length}</Badge>}
        search={{ value: query, onChange: setQuery, placeholder: "Search records…" }}>
        <table className="w-full min-w-[820px] text-left text-[13.5px]">
          <THead cols={["Name", "Type", "Value", "TTL", "Priority", "Actions"]} />
          <tbody>
            {recLoading ? emptyRow(6, "Loading records…")
              : !zone ? emptyRow(6, demo ? "No records in demo mode." : "No zone selected — create one under DNS → Zones.")
              : shown.length ? shown.map((r) => (
                <tr key={r.id} className={rowCls}>
                  <td className={`${tdCls} font-bold`}>{fStr(r, "name") || "@"}</td>
                  <td className={tdCls}><Badge tone="teal">{fStr(r, "type")}</Badge></td>
                  <td className={`${tdCls} max-w-[360px] break-all font-mono text-[12px]`}>{fStr(r, "value")}</td>
                  <td className={`${tdCls} tabular-nums`}>{fStr(r, "ttl") || "—"}</td>
                  <td className={`${tdCls} tabular-nums`}>{fStr(r, "priority") || "—"}</td>
                  <td className={tdCls}><div className="flex gap-1.5">
                    <button className={btnGhost} onClick={() => {
                      setEditRec(r);
                      setForm({ name: fStr(r, "name") || "@", type: fStr(r, "type") || "A", value: fStr(r, "value"),
                        ttl: fStr(r, "ttl") || "3600", priority: fStr(r, "priority") });
                      window.scrollTo({ top: 0, behavior: "smooth" });
                    }}>Edit</button>
                    <button className={btnDanger} disabled={busy === `del-${r.id}`} onClick={async () => {
                      if (!window.confirm(`Delete ${fStr(r, "type")} record ${fStr(r, "name")} → ${fStr(r, "value")}?`)) return;
                      if (await run(`del-${r.id}`, () => api.deleteDnsRecord(r.id), "Record deleted.") && zone)
                        await loadRecords(zone.id).catch(() => undefined);
                    }}>Delete</button>
                  </div></td>
                </tr>
              )) : emptyRow(6, query ? `No record matches “${query.trim()}”.` : "No records in this zone yet. Add one above or apply a template.")}
          </tbody>
        </table>
      </TableCard>

      <section className={`${card} p-5`}>
        <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Propagation check</h3>
        <p className={`mb-4 ${noteCls}`}>Ask public resolvers what the world sees right now for a name.</p>
        <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
          e.preventDefault();
          if (demo) { setMsg(DEMO_MSG); return; }
          setPropResult("Checking…");
          try {
            const r = await api.dnsPropagation(prop.domain.trim(), prop.type);
            setPropResult(r.data.error
              ? `No ${prop.type} answer yet for ${r.data.domain}: ${r.data.error}`
              : `${r.data.domain} ${prop.type} → ${r.data.values.length ? r.data.values.join(", ") : "(no values)"}`);
          } catch (err) { setPropResult(errText(err)); }
        }}>
          <label className="min-w-[240px] flex-1"><span className={labelCls}>Domain / hostname</span>
            <input required value={prop.domain} onChange={(e) => setProp({ ...prop, domain: e.target.value })}
              placeholder={zone ? zoneDomain(zone) : "example.com"} className={inputCls} /></label>
          <label><span className={labelCls}>Type</span>
            <select value={prop.type} onChange={(e) => setProp({ ...prop, type: e.target.value })} className={inputCls}>
              {["A", "AAAA", "CNAME", "MX", "TXT", "NS"].map((t) => <option key={t}>{t}</option>)}
            </select></label>
          <button className={btnGhost}>Check propagation</button>
        </form>
        {propResult && <p className="mt-4 rounded-xl bg-sand-100 px-4 py-3 font-mono text-[12.5px] dark:bg-white/[.05]">{propResult}</p>}
      </section>
    </div>
  );
}

function DnssecPage({ demo, zones, zonesLoading }: { demo: boolean; zones: Resource[]; zonesLoading: boolean }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, setBusy } = useRunner(demo, setMsg);
  const [zoneId, setZoneId] = useState("");
  const zone = zones.find((z) => z.id === zoneId) ?? zones[0];
  const [info, setInfo] = useState<Rec | null>(null);
  const [missing, setMissing] = useState(false);
  const [loading, setLoading] = useState(false);

  const load = useCallback(async (id: string) => {
    setLoading(true); setMissing(false);
    try { setInfo(unwrap(await apiRequest(`/api/v1/dns/zones/${encodeURIComponent(id)}/dnssec`))); }
    catch (e) {
      if (isMissing(e)) { setMissing(true); setInfo(null); }
      else setMsg({ kind: "err", text: errText(e) });
    } finally { setLoading(false); }
  }, []);
  useEffect(() => { if (!demo && zone?.id) void load(zone.id); }, [demo, zone?.id, load]);

  const enabled = info ? (pickBool(info, "enabled", "signed", "active") ?? /enabled|signed|active/i.test(pick(info, "status", "state"))) : false;
  async function toggle(next: boolean) {
    if (!zone) return;
    if (demo) { setMsg(DEMO_MSG); return; }
    setBusy("dnssec"); setMsg(null);
    try {
      try {
        await apiRequest(`/api/v1/dns/zones/${encodeURIComponent(zone.id)}/dnssec`, "POST", { enabled: next });
      } catch (e) {
        if (!isMissing(e)) throw e;
        await apiRequest(`/api/v1/dns/zones/${encodeURIComponent(zone.id)}/dnssec/${next ? "enable" : "disable"}`, "POST", {});
      }
      setMsg({ kind: "ok", text: next
        ? `DNSSEC enabled for ${zoneDomain(zone)}. Publish the DS record at your registrar to finish.`
        : `DNSSEC disabled for ${zoneDomain(zone)}. Remove the DS record at your registrar.` });
      await load(zone.id);
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
    finally { setBusy(""); }
  }

  const ds = info ? pick(info, "ds_record", "ds", "ds_value") : "";
  const dnskey = info ? pick(info, "dnskey", "dnskey_record", "public_key") : "";
  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <section className={`${card} p-5`}>
        <div className="flex flex-wrap items-end gap-3">
          <label className="min-w-[260px] flex-1"><span className={labelCls}>Zone</span>
            <select value={zone?.id ?? ""} onChange={(e) => setZoneId(e.target.value)} className={inputCls} aria-label="DNSSEC zone">
              {zones.length ? zones.map((z) => <option key={z.id} value={z.id}>{zoneDomain(z)}</option>)
                : <option value="">{zonesLoading ? "Loading zones…" : "No zones yet"}</option>}
            </select></label>
          {info && <Badge tone={enabled ? "green" : "amber"}>{enabled ? "● DNSSEC signed" : "○ Not signed"}</Badge>}
          <button className={enabled ? btnDanger : btnAccent} disabled={!zone || busy === "dnssec" || missing}
            title={missing ? "Disabled: this backend has no DNSSEC endpoint yet" : undefined}
            onClick={() => void toggle(!enabled)}>
            {busy === "dnssec" ? "Working…" : enabled ? "Disable DNSSEC" : "Enable DNSSEC"}
          </button>
        </div>
        <p className={`mt-4 ${noteCls}`}>
          DNSSEC signs the zone so resolvers can verify answers really came from this server.
          Enabling is only half the job: you must publish the <b>DS record</b> below at your domain
          registrar (where you bought the domain). Until then the chain of trust is incomplete —
          and if you disable DNSSEC here, remove the DS record there first or the domain stops resolving.
        </p>
        {loading && <p className={`mt-3 ${noteCls}`}>Loading DNSSEC status…</p>}
        {missing && <p className={`mt-4 ${warnCls}`}>This backend has no DNSSEC endpoint yet (GET /dns/zones/{"{id}"}/dnssec), so signing cannot be managed from the panel. Zones and records keep working unsigned.</p>}
        {info && !missing && (
          <div className="mt-4 space-y-3">
            <dl className="grid gap-2 text-[13px] sm:grid-cols-3">
              {[["Status", pick(info, "status", "state") || (enabled ? "enabled" : "disabled")],
                ["Algorithm", pick(info, "algorithm", "algo") || "—"],
                ["Key tag", pick(info, "key_tag", "keytag") || "—"]].map(([k, v]) => (
                <div key={k} className="rounded-xl bg-sand-100 px-3.5 py-2.5 dark:bg-white/[.05]">
                  <dt className="text-[11px] font-extrabold uppercase tracking-wider text-slate-400">{k}</dt>
                  <dd className="mt-0.5 font-bold">{v}</dd>
                </div>
              ))}
            </dl>
            {ds ? (
              <div>
                <div className="mb-1.5 flex flex-wrap items-center gap-2">
                  <span className="text-[13px] font-extrabold">DS record — publish at your registrar</span>
                  <CopyBtn text={ds} label="Copy DS record" />
                </div>
                <pre className={preCls}>{ds}</pre>
              </div>
            ) : enabled ? <p className={warnCls}>Zone is signed but the API returned no DS record — check the BIND9 server page / server logs before publishing anything at the registrar.</p> : null}
            {dnskey && (
              <div>
                <div className="mb-1.5 flex flex-wrap items-center gap-2">
                  <span className="text-[13px] font-extrabold">DNSKEY</span>
                  <CopyBtn text={dnskey} label="Copy DNSKEY" />
                </div>
                <pre className={preCls}>{dnskey}</pre>
              </div>
            )}
            {pick(info, "note", "hint", "instructions") && <p className={noteCls}>{pick(info, "note", "hint", "instructions")}</p>}
          </div>
        )}
      </section>
    </div>
  );
}

/** Shared BIND/nameserver fetch with honest 404 fallback. */
async function fetchBind(): Promise<{ info: Rec | null; missing: boolean }> {
  try { return { info: unwrap(await apiRequest("/api/v1/dns/bind")), missing: false }; }
  catch (e) {
    if (isMissing(e)) return { info: null, missing: true };
    throw e;
  }
}
const nsListOf = (info: Rec | null): string[] => {
  if (!info) return [];
  const direct = strList(info.nameservers ?? info.name_servers ?? info.ns ?? info.ns_records);
  if (direct.length) return direct;
  const host = pick(info, "hostname", "host", "server_hostname");
  return host ? [`ns1.${host.replace(/^ns1\./, "")}`, `ns2.${host.replace(/^ns1\./, "")}`] : [];
};

function NameserversPage({ demo, role, zones }: { demo: boolean; role: PanelRole; zones: Resource[] }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, setBusy } = useRunner(demo, setMsg);
  const [info, setInfo] = useState<Rec | null>(null);
  const [missing, setMissing] = useState(false);
  const [loading, setLoading] = useState(!demo);
  const [edit, setEdit] = useState("");

  const load = useCallback(async () => {
    setLoading(true);
    try {
      let ns: string[] = [];
      try {
        const r = unwrap(await apiRequest("/api/v1/dns/nameservers"));
        ns = strList(r.nameservers ?? r.name_servers ?? r.ns);
        if (ns.length) setInfo({ ...r, nameservers: ns });
      } catch (e) { if (!isMissing(e)) throw e; }
      if (!ns.length) {
        const b = await fetchBind();
        setInfo(b.info); setMissing(b.missing);
      }
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
    finally { setLoading(false); }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);

  const nameservers = nsListOf(info);
  const ip = info ? pick(info, "public_ip", "server_ip", "ip", "ipv4") : "";
  useEffect(() => { if (nameservers.length && !edit) setEdit(nameservers.join("\n")); }, [nameservers, edit]);

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <section className={`${card} p-5`}>
        <div className="flex flex-wrap items-center gap-3">
          <StockIcon slug="globe" size={36} />
          <div className="min-w-0 flex-1">
            <h3 className="text-[15px] font-extrabold tracking-tight">Nameservers for domains on this server</h3>
            <p className={noteCls}>Set these NS hostnames at your registrar for every domain whose zone lives here ({zones.length} zone{zones.length === 1 ? "" : "s"}). Changes take up to 24–48h to spread worldwide.</p>
          </div>
          <button className={btnGhost} disabled={demo || loading} onClick={() => void load()}>{loading ? "Loading…" : "↻ Refresh"}</button>
        </div>
        {missing && !nameservers.length && (
          <p className={`mt-4 ${warnCls}`}>This backend does not report nameservers yet (GET /dns/nameservers and /dns/bind both missing). Use the NS records inside each zone (DNS → Records), or ask the admin which ns1/ns2 hostnames point at this server.</p>
        )}
        {nameservers.length > 0 && (
          <div className="mt-4 grid gap-3 sm:grid-cols-2">
            {nameservers.map((ns, i) => (
              <div key={ns} className="flex items-center gap-3 rounded-2xl bg-sand-50 p-4 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10">
                <StockIcon slug="satellite" size={34} />
                <div className="min-w-0 flex-1">
                  <div className="text-[11px] font-extrabold uppercase tracking-wider text-slate-400">Nameserver {i + 1}</div>
                  <div className="truncate font-mono text-[14px] font-bold">{ns}</div>
                  {ip && <div className="font-mono text-[12px] text-slate-500 dark:text-slate-400">glue A → {ip}</div>}
                </div>
                <CopyBtn text={ns} />
              </div>
            ))}
          </div>
        )}
        {nameservers.length > 0 && (
          <div className="mt-4 flex flex-wrap gap-2">
            <CopyBtn text={nameservers.join("\n")} label="Copy all nameservers" />
            {ip && <CopyBtn text={nameservers.map((ns) => `${ns}  A  ${ip}`).join("\n")} label="Copy glue records" />}
          </div>
        )}
        <ol className={`mt-5 list-decimal space-y-1.5 pl-5 text-[13px] leading-relaxed text-slate-600 dark:text-slate-300`}>
          <li>Create the zone here first (DNS → Zones) so answers exist before you delegate.</li>
          <li>At the registrar, replace the domain&apos;s nameservers with the hostnames above. If the NS hostnames are subdomains of the same domain, add glue A records{ip ? <> pointing at <b className="font-mono">{ip}</b></> : " pointing at this server's public IP"}.</li>
          <li>Wait for propagation, then verify with DNS → Records → Propagation check (type NS).</li>
        </ol>
        {info && pick(info, "instructions", "note", "hint") && <p className={`mt-3 ${noteCls}`}>{pick(info, "instructions", "note", "hint")}</p>}
      </section>

      {role === "super_admin" && (
        <section className={`${card} p-5`}>
          <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Edit nameserver hostnames</h3>
          <p className={`mb-4 ${noteCls}`}>One hostname per line (ns1 + ns2 minimum). Saving updates the NS records the panel publishes; registrar settings are still yours to change.</p>
          <form className="space-y-3" onSubmit={async (e) => {
            e.preventDefault();
            if (demo) { setMsg(DEMO_MSG); return; }
            const list = edit.split(/[\s,]+/).map((s) => s.trim().toLowerCase()).filter(Boolean);
            if (list.length < 2) { setMsg({ kind: "err", text: "Enter at least two nameserver hostnames (ns1 and ns2)." }); return; }
            setBusy("ns"); setMsg(null);
            try {
              await apiRequest("/api/v1/dns/nameservers", "POST", { nameservers: list });
              setMsg({ kind: "ok", text: `Nameservers saved: ${list.join(", ")}. Update them at your registrar too.` });
              await load();
            } catch (err) {
              setMsg({ kind: "err", text: isMissing(err)
                ? "This backend has no nameserver settings endpoint yet (POST /dns/nameservers) — nothing was saved."
                : errText(err) });
            } finally { setBusy(""); }
          }}>
            <label className="block"><span className={labelCls}>Nameservers (one per line)</span>
              <textarea rows={3} value={edit} onChange={(e) => setEdit(e.target.value)}
                placeholder={"ns1.example.com\nns2.example.com"} className={`${inputCls} font-mono text-[13px]`} /></label>
            <button className={btnPrimary} disabled={busy === "ns"}>{busy === "ns" ? "Saving…" : "Save nameservers"}</button>
          </form>
        </section>
      )}
    </div>
  );
}

function BindPage({ demo, zones }: { demo: boolean; zones: Resource[] }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, setBusy } = useRunner(demo, setMsg);
  const [info, setInfo] = useState<Rec | null>(null);
  const [missing, setMissing] = useState(false);
  const [loading, setLoading] = useState(!demo);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const b = await fetchBind();
      setInfo(b.info); setMissing(b.missing);
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
    finally { setLoading(false); }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);

  const installed = info ? (pickBool(info, "installed") ?? true) : false;
  const running = info ? (pickBool(info, "running", "active") ?? /running|active|online/i.test(pick(info, "status", "state"))) : false;
  const status = info ? pick(info, "status", "state") || (running ? "running" : installed ? "stopped" : "not installed") : "";
  const nameservers = nsListOf(info);
  const ip = info ? pick(info, "public_ip", "server_ip", "ip", "ipv4") : "";

  async function act(action: "start" | "stop" | "restart") {
    if (demo) { setMsg(DEMO_MSG); return; }
    if (action === "stop" && !window.confirm("Stop BIND9? Every zone on this server stops resolving until it is started again.")) return;
    setBusy(action); setMsg(null);
    try {
      try { await apiRequest(`/api/v1/dns/bind/${action}`, "POST", {}); }
      catch (e) {
        if (!isMissing(e)) throw e;
        await apiRequest("/api/v1/dns/bind", "POST", { action });
      }
      setMsg({ kind: "ok", text: `BIND9 ${action} requested.` });
      await load();
    } catch (e) {
      setMsg({ kind: "err", text: isMissing(e)
        ? `This backend has no BIND9 control endpoint yet (POST /dns/bind/${action}) — manage it over SSH: systemctl ${action} named.`
        : errText(e) });
    } finally { setBusy(""); }
  }

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <StatStrip items={[
        { label: "BIND9", value: demo ? "demo" : loading ? "checking…" : status || "unknown", sub: info ? pick(info, "version") || "authoritative DNS" : "status from the API", icon: "satellite" },
        { label: "Zones served", value: String(pickNum(info ?? {}, "zones", "zones_total", "zone_count") ?? zones.length), sub: "zones in this panel", icon: "globe" },
        { label: "Listening", value: info ? pick(info, "listen", "port") || "53/udp+tcp" : "—", sub: "must be open in the firewall", icon: "network-nodes" },
        { label: "Public IP", value: ip || "—", sub: "glue record target", icon: "server-stack" },
      ]} />
      <section className={`${card} p-5`}>
        <div className="flex flex-wrap items-center gap-3">
          <StockIcon slug="satellite" size={38} />
          <div className="min-w-0 flex-1">
            <h3 className="flex flex-wrap items-center gap-2 text-[15px] font-extrabold tracking-tight">
              BIND9 authoritative DNS server
              {status && <Badge tone={running ? "green" : installed ? "amber" : "red"}>● {status}</Badge>}
            </h3>
            <p className={noteCls}>
              {missing
                ? "This backend has no BIND9 status endpoint yet (GET /dns/bind). Zones/records still work in the panel; check the service over SSH with: systemctl status named."
                : info ? pick(info, "note", "hint", "message") || "Serves every zone created under DNS → Zones. Restart after manual config edits; panel record changes reload automatically."
                : demo ? "Status comes from the server on a real install." : "Loading BIND9 status…"}
            </p>
          </div>
          <div className="flex flex-wrap gap-2">
            <button className={btnGhost} disabled={demo || loading} onClick={() => void load()}>↻ Refresh</button>
            <button className={btnAccent} disabled={busy !== "" || running || missing} onClick={() => void act("start")}>
              {busy === "start" ? "Starting…" : "▶ Start"}</button>
            <button className={btnGhost} disabled={busy !== "" || missing} onClick={() => void act("restart")}>
              {busy === "restart" ? "Restarting…" : "↻ Restart"}</button>
            <button className={btnDanger} disabled={busy !== "" || !running || missing} onClick={() => void act("stop")}>
              {busy === "stop" ? "Stopping…" : "■ Stop"}</button>
          </div>
        </div>
        {info && pick(info, "error") && <p className={`mt-4 ${warnCls}`}>{pick(info, "error")}</p>}
        {info && strList(info.log ?? info.logs).length > 0 && (
          <pre className={`${preCls} mt-4`}>{strList(info.log ?? info.logs).join("\n")}</pre>
        )}
      </section>

      <section className={`${card} p-5`}>
        <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Point your domains here (NS instructions)</h3>
        {nameservers.length ? (
          <>
            <div className="mt-3 space-y-2">
              {nameservers.map((ns) => (
                <div key={ns} className="flex flex-wrap items-center gap-2 rounded-xl bg-sand-100 px-3.5 py-2.5 dark:bg-white/[.05]">
                  <span className="font-mono text-[13.5px] font-bold">{ns}</span>
                  {ip && <span className="font-mono text-[12px] text-slate-500 dark:text-slate-400">glue A → {ip}</span>}
                  <span className="ml-auto"><CopyBtn text={ns} /></span>
                </div>
              ))}
            </div>
            <ol className="mt-4 list-decimal space-y-1.5 pl-5 text-[13px] leading-relaxed text-slate-600 dark:text-slate-300">
              <li>Create the domain&apos;s zone under DNS → Zones (websites get one automatically).</li>
              <li>Open the domain at your registrar and set its nameservers to the hostnames above{ip ? <>, adding glue A records to <b className="font-mono">{ip}</b> if asked</> : ""}.</li>
              <li>Make sure UDP+TCP port 53 is open in the server firewall (Security → Firewall).</li>
              <li>Verify with DNS → Records → Propagation check, type NS. Full spread can take 24–48h.</li>
            </ol>
          </>
        ) : (
          <p className={`mt-2 ${noteCls}`}>
            The API has not reported NS hostnames yet. Once BIND9 is installed and the panel hostname is set
            (Settings → Panel Domain), ns1/ns2 hostnames appear here — set those at your registrar, with glue
            A records pointing at this server&apos;s public IP, and open UDP+TCP 53 in the firewall.
          </p>
        )}
        {info && pick(info, "instructions") && <p className={`mt-3 ${noteCls}`}>{pick(info, "instructions")}</p>}
      </section>
    </div>
  );
}

/* ===================================================================== */
/* Email — fully split: Accounts | Forwarders | Autoresponders |         */
/* Webmail | Queue | Deliverability | Settings                           */
/* ===================================================================== */

const boxEmail = (m: Resource) => fStr(m, "email") || `${fStr(m, "local_part")}@${fStr(m, "domain")}`;

function useMail(demo: boolean, setMsg: (m: Msg) => void, need: { domains?: boolean; boxes?: boolean; aliases?: boolean; status?: boolean }) {
  const [domains, setDomains] = useState<Resource[]>([]);
  const [boxes, setBoxes] = useState<Resource[]>([]);
  const [aliases, setAliases] = useState<Resource[]>([]);
  const [status, setStatus] = useState<Rec | null>(null);
  const [loading, setLoading] = useState(!demo);
  const load = useCallback(async () => {
    const jobs: Promise<void>[] = [];
    if (need.domains) jobs.push(api.mailDomains().then((r) => setDomains(asList<Resource>(r.data))));
    if (need.boxes) jobs.push(api.mailboxes().then((r) => setBoxes(asList<Resource>(r.data))));
    if (need.aliases) jobs.push(api.mailAliases().then((r) => setAliases(asList<Resource>(r.data))));
    if (need.status) jobs.push(api.mailStatus().then((r) => setStatus(asRec(r.data))));
    const settled = await Promise.allSettled(jobs);
    const failed = settled.find((r) => r.status === "rejected") as PromiseRejectedResult | undefined;
    if (failed) setMsg({ kind: "err", text: errText(failed.reason) });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [need.domains, need.boxes, need.aliases, need.status, setMsg]);
  useEffect(() => {
    if (demo) return;
    load().finally(() => setLoading(false));
  }, [demo, load]);
  return { domains, boxes, aliases, status, loading, setLoading, load };
}

export function EmailSectionPage({ section, demo, role, websites, go }: {
  section: string; demo: boolean; role: PanelRole; websites: Website[]; go: (p: string) => void;
}) {
  switch (section) {
    case "forwarders": return <EmailForwardersPage demo={demo} role={role} />;
    case "autoresponders": return <EmailAutorespondersPage demo={demo} />;
    case "webmail": return <EmailWebmailPage demo={demo} />;
    case "queue": return <EmailQueuePage demo={demo} />;
    case "deliverability": return <EmailDeliverabilityPage demo={demo} websites={websites} go={go} />;
    case "settings": return <EmailSettingsPage demo={demo} role={role} websites={websites} go={go} />;
    default: return <EmailAccountsPage demo={demo} role={role} websites={websites} go={go} />;
  }
}

function EmailAccountsPage({ demo, role, websites, go }: { demo: boolean; role: PanelRole; websites: Website[]; go: (p: string) => void }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const owners = useOwners(demo, role !== "customer");
  const { domains, boxes, loading, setLoading, load } = useMail(demo, setMsg, { domains: true, boxes: true });
  const [query, setQuery] = useState("");
  const [form, setForm] = useState({ local_part: "", domain: "", password: "", quota_mb: "1024", owner_id: "" });
  const [created, setCreated] = useState<{ email: string; password: string; quotaMb: number } | null>(null);
  const [passwordFor, setPasswordFor] = useState<Resource | null>(null);
  const [editBox, setEditBox] = useState<Resource | null>(null);
  const [editForm, setEditForm] = useState({ quota_mb: "", password: "" });
  const domainNames = useMemo(() => {
    const fromMail = domains.map((d) => fStr(d, "domain")).filter(Boolean);
    const list = fromMail.length ? fromMail : websites.filter((w) => w.kind !== "redirect").map((w) => w.domain);
    return [...new Set(list.map((d) => d.trim().toLowerCase()).filter(Boolean))];
  }, [domains, websites]);
  const shown = boxes.filter((m) => !query.trim() || boxEmail(m).toLowerCase().includes(query.trim().toLowerCase()));

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <StatStrip items={[
        { label: "Mailboxes", value: String(boxes.length), sub: "email accounts", icon: "mailbox" },
        { label: "Mail domains", value: String(domains.length), sub: "domains receiving mail", icon: "globe" },
        { label: "Webmail", value: "Open →", sub: "WebMail in the browser", icon: "inbox" },
        { label: "Forwarders", value: "Manage →", sub: "aliases to another inbox", icon: "mail-forward" },
      ]} />
      <section className={`${card} p-5`}>
        <CreateHeader icon="mailbox" title="Create email account"
          sub="A full mailbox with WebMail, IMAP, POP3 and SMTP. The domain must be a mail domain first (Email → Settings). Leave the password blank to generate a strong one — shown only once."
          context={[
            { label: "Mailboxes", value: String(boxes.length), sub: "email accounts", icon: "mailbox" },
            { label: "Mail domains", value: String(domainNames.length), sub: "ready to use", icon: "globe" },
            { label: "WebMail", value: "Included", sub: "browser inbox", icon: "inbox" },
            { label: "Quota", value: parseInt(form.quota_mb, 10) >= 1024 ? `${(parseInt(form.quota_mb, 10) / 1024).toFixed(parseInt(form.quota_mb, 10) % 1024 ? 1 : 0)} GB` : `${form.quota_mb || 0} MB`, sub: "per mailbox", icon: "database" },
          ]} />
        <form className="space-y-4" onSubmit={async (e) => {
          e.preventDefault();
          const domain = form.domain || domainNames[0] || "";
          if (!domain) { setMsg({ kind: "err", text: "No mail domain yet — add one under Email → Settings first." }); return; }
          if (!/^[a-z0-9](?:[a-z0-9._%+-]*[a-z0-9])?$/i.test(form.local_part.trim()) || form.local_part.includes("..")) { setMsg({ kind: "err", text: "Mailbox name may use letters, numbers, dot, dash and underscore (no @, no leading/trailing or double dots)." }); return; }
          if (form.password && form.password.length < 10) { setMsg({ kind: "err", text: "Mailbox password must be at least 10 characters — or leave it blank to generate one." }); return; }
          const quotaMb = parseInt(form.quota_mb, 10);
          if (!Number.isFinite(quotaMb) || quotaMb < 10 || quotaMb > 102400) { setMsg({ kind: "err", text: "Mailbox quota must be between 10 MB and 102400 MB (100 GB)." }); return; }
          const res = await run("mailbox", () => api.createMailbox({
            local_part: form.local_part.trim().toLowerCase(), domain,
            ...(form.password ? { password: form.password } : {}),
            quota_mb: quotaMb, ...ownerBody(form.owner_id),
          }), "Mailbox created.");
          if (res) {
            const d = asRec(res.data);
            const root = asRec(res as unknown as Rec);
            setCreated({
              email: pick(asRec(d.fields), "email") || pick(d, "email") || `${form.local_part.trim().toLowerCase()}@${domain}`,
              password: pick(root, "password_once", "password") || pick(asRec(root.credentials), "password", "password_once") || pick(asRec(d.credentials), "password", "password_once") || pick(asRec(d.fields), "password_once") || form.password,
              quotaMb,
            });
            setForm({ ...form, local_part: "", password: "" });
            await load();
          }
        }}>
          <div className="grid gap-3 sm:grid-cols-2">
            <label><span className={labelCls}>Mailbox name (before @)</span>
              <input required value={form.local_part} onChange={(e) => setForm({ ...form, local_part: e.target.value })} placeholder="info" className={inputCls} />
              <FieldError text={form.local_part && (!/^[a-z0-9](?:[a-z0-9._%+-]*[a-z0-9])?$/i.test(form.local_part.trim()) || form.local_part.includes("..")) ? "Letters, numbers, dot, dash, underscore only — no @, no leading/trailing or double dots." : undefined} /></label>
            <label><span className={labelCls}>Domain</span>
              <select value={form.domain || domainNames[0] || ""} onChange={(e) => setForm({ ...form, domain: e.target.value })} className={inputCls}>
                {domainNames.length ? domainNames.map((d) => <option key={d} value={d}>{d}</option>) : <option value="">No mail domains</option>}
              </select></label>
          </div>
          <div className="grid gap-4 lg:grid-cols-2">
            <PasswordField label="Password" value={form.password} minLength={10}
              onChange={(v) => setForm({ ...form, password: v })} />
            <div>
              <span className={labelCls}>Mailbox quota</span>
              <div className="flex flex-wrap items-center gap-2">
                <input type="range" min={100} max={51200} step={100} value={Math.min(51200, parseInt(form.quota_mb, 10) || 1024)}
                  onChange={(e) => setForm({ ...form, quota_mb: e.target.value })}
                  className="min-w-[160px] flex-1" aria-label="Quota slider" />
                <select value={form.quota_mb} onChange={(e) => setForm({ ...form, quota_mb: e.target.value })}
                  className="rounded-[10px] bg-white px-3 py-2.5 text-[13px] font-semibold ring-1 ring-slate-900/10 outline-none focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:ring-white/15"
                  aria-label="Quota preset">
                  {[512, 1024, 2048, 5120, 10240, 25600, 51200].map((mb) => (
                    <option key={mb} value={String(mb)}>{mb >= 1024 ? `${mb / 1024} GB` : `${mb} MB`}</option>
                  ))}
                  {![512, 1024, 2048, 5120, 10240, 25600, 51200].includes(parseInt(form.quota_mb, 10)) && (
                    <option value={form.quota_mb}>{form.quota_mb} MB</option>
                  )}
                </select>
                <span className="flex items-center gap-1">
                  <input type="number" min={10} max={102400} value={form.quota_mb}
                    onChange={(e) => setForm({ ...form, quota_mb: e.target.value })}
                    className="w-[110px] rounded-[10px] bg-white px-3 py-2.5 text-[13px] font-semibold ring-1 ring-slate-900/10 outline-none focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:ring-white/15"
                    aria-label="Quota in MB" />
                  <span className="text-[12.5px] font-bold text-slate-500">MB</span>
                </span>
              </div>
              <p className={`mt-1.5 ${noteCls}`}>Storage for this mailbox. You can change it later with Edit quota.</p>
            </div>
          </div>
          <OwnerSelect owners={owners} value={form.owner_id} onChange={(v) => setForm({ ...form, owner_id: v })} />
          <SummaryStrip items={[
            { label: "New mailbox", value: form.local_part.trim() ? `${form.local_part.trim().toLowerCase()}@${form.domain || domainNames[0] || "…"}` : "name@domain" },
            { label: "Quota", value: `${form.quota_mb || 0} MB` },
            { label: "Password", value: form.password ? "set by you" : "generated, shown once" },
            { label: "Access", value: "WebMail · IMAP · POP3 · SMTP" },
          ]} />
          <div className="flex justify-end">
            <button className={btnPrimary} disabled={busy === "mailbox"}>{busy === "mailbox" ? "Creating…" : "Create email account"}</button>
          </div>
        </form>
        {created && (
          <div className="mt-5">
            <AccessCard title="Mailbox ready" icon="mailbox" onClose={() => setCreated(null)}
              rows={[
                { label: "Email address", value: created.email, mono: true },
                { label: "Password", value: created.password, secret: true },
                { label: "IMAP / POP3 host", value: created.email.split("@")[1] ? `mail.${created.email.split("@")[1]}` : "", mono: true },
                { label: "SMTP host", value: created.email.split("@")[1] ? `mail.${created.email.split("@")[1]}` : "", mono: true },
                { label: "Quota", value: created.quotaMb >= 1024 ? `${created.quotaMb / 1024} GB (${created.quotaMb} MB)` : `${created.quotaMb} MB` },
                { label: "Ports", value: "IMAP 993 · POP3 995 · SMTP 465/587", mono: true },
              ]}
              hint={created.password ? "Open webmail to sign in in the browser, or use these details in any mail app." : "⚠ The server did not return the generated password — use Change Password in the list below to set one you know."} />
            <button className={`${btnAccent} mt-3`} onClick={() => go("email:webmail")}>Open webmail →</button>
          </div>
        )}
      </section>

      <TableCard icon="mailbox" title="Email accounts" badge={<Badge tone="teal">{shown.length} of {boxes.length}</Badge>}
        search={{ value: query, onChange: setQuery, placeholder: "Search mailbox…" }}>
        <table className="w-full min-w-[820px] text-left text-[13.5px]">
          <THead cols={["Mailbox", "Domain", "Quota", "Autoresponder", "Actions"]} />
          <tbody>
            {loading ? emptyRow(5, "Loading mailboxes…")
              : shown.length ? shown.map((m) => (
                <tr key={m.id} className={rowCls}>
                  <td className={`${tdCls} font-bold`}>
                    <span className="flex items-center gap-2"><StockIcon slug="email-at" size={22} />{boxEmail(m)}</span></td>
                  <td className={tdCls}>{fStr(m, "domain") || "—"}</td>
                  <td className={`${tdCls} tabular-nums`}>{fStr(m, "quota_mb") ? `${fStr(m, "quota_mb")} MB` : "—"}</td>
                  <td className={tdCls}>{fBool(m, "autoresponder_enabled") ? <Badge tone="amber">on</Badge> : <span className="text-slate-400">off</span>}</td>
                  <td className={tdCls}><div className="flex flex-wrap gap-1.5">
                    <WebmailButton demo={demo} email={boxEmail(m)} webmailUrl={fStr(m, "webmail_url")} onError={(t) => setMsg({ kind: "err", text: t })} />
                    <button className={btnGhost} onClick={() => setPasswordFor(m)}>Change Password</button>
                    <button className={btnGhost} onClick={() => { setEditBox(m); setEditForm({ quota_mb: fStr(m, "quota_mb") || "1024", password: "" }); }}>Edit quota</button>
                    <button className={btnDanger} disabled={busy === `del-${m.id}`} onClick={async () => {
                      if (!window.confirm(`Delete mailbox ${boxEmail(m)}? Stored mail in it will be removed.`)) return;
                      if (await run(`del-${m.id}`, () => api.deleteMailbox(m.id), `Mailbox ${boxEmail(m)} deleted.`)) await load();
                    }}>Delete</button>
                  </div></td>
                </tr>
              )) : emptyRow(5, query ? `No mailbox matches “${query.trim()}”.` : demo ? "No mailboxes in demo mode." : "No mailboxes yet. Create your first one above.")}
          </tbody>
        </table>
      </TableCard>
      <div className="flex justify-end">
        <button className={btnGhost} disabled={demo || loading}
          onClick={async () => { setLoading(true); await load(); setLoading(false); }}>↻ Refresh accounts</button>
      </div>

      {passwordFor && (
        <ChangePasswordModal demo={demo} kind="email" targetLabel={boxEmail(passwordFor)}
          endpoint={`/api/v1/mailboxes/${encodeURIComponent(passwordFor.id)}/password`}
          hint="Open WebMail to sign in in the browser, or update this password in your mail app."
          rowsFor={(pw) => {
            const domain = boxEmail(passwordFor).split("@")[1] || "";
            return [
              { label: "Email address", value: boxEmail(passwordFor), mono: true },
              { label: "New password", value: pw, secret: true },
              { label: "IMAP / POP3 host", value: domain ? `mail.${domain}` : "", mono: true },
              { label: "SMTP host", value: domain ? `mail.${domain}` : "", mono: true },
            ];
          }}
          onClose={() => setPasswordFor(null)}
          onDone={(text) => { setMsg({ kind: "ok", text }); void load(); }} />
      )}
      {editBox && (
        <Modal title={`Edit ${boxEmail(editBox)}`} sub="Mailbox storage quota. Use Change Password in the list to set a new password."
          onClose={() => setEditBox(null)}>
          <form className="space-y-4" onSubmit={async (e) => {
            e.preventDefault();
            const quotaMb = parseInt(editForm.quota_mb, 10);
            if (!Number.isFinite(quotaMb) || quotaMb < 10 || quotaMb > 102400) { setMsg({ kind: "err", text: "Mailbox quota must be between 10 MB and 102400 MB (100 GB)." }); return; }
            const res = await run("editbox", () => api.patchMailbox(editBox.id, {
              quota_mb: quotaMb,
            }), `Mailbox ${boxEmail(editBox)} updated.`);
            if (res) { setEditBox(null); await load(); }
          }}>
            <label className="block"><span className={labelCls}>Quota (MB)</span>
              <input type="number" min="10" value={editForm.quota_mb} onChange={(e) => setEditForm({ ...editForm, quota_mb: e.target.value })} className={inputCls} /></label>
            <div className="flex justify-end gap-2">
              <button type="button" className={btnGhost} onClick={() => setEditBox(null)}>Cancel</button>
              <button className={btnPrimary} disabled={busy === "editbox"}>{busy === "editbox" ? "Saving…" : "Save mailbox"}</button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  );
}

function EmailForwardersPage({ demo, role }: { demo: boolean; role: PanelRole }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const owners = useOwners(demo, role !== "customer");
  const { aliases, loading, load } = useMail(demo, setMsg, { aliases: true });
  const [query, setQuery] = useState("");
  const [form, setForm] = useState({ source: "", destination: "", kind: "forwarder", owner_id: "" });
  const shown = aliases.filter((a) => !query.trim()
    || `${fStr(a, "source")} ${fStr(a, "destination")}`.toLowerCase().includes(query.trim().toLowerCase()));
  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <section className={`${card} p-5`}>
        <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Add forwarder / alias</h3>
        <p className={`mb-4 ${noteCls}`}>Mail to the source address is delivered to the destination inbox. No mailbox is created for the source.</p>
        <form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4" onSubmit={async (e) => {
          e.preventDefault();
          const res = await run("alias", () => api.createMailAlias({
            source: form.source.trim().toLowerCase(), destination: form.destination.trim().toLowerCase(),
            kind: form.kind, ...ownerBody(form.owner_id),
          }), `Forwarder ${form.source.trim()} → ${form.destination.trim()} created.`);
          if (res) { setForm({ ...form, source: "", destination: "" }); await load(); }
        }}>
          <label><span className={labelCls}>Source address</span>
            <input required type="email" value={form.source} onChange={(e) => setForm({ ...form, source: e.target.value })} placeholder="info@example.com" className={inputCls} /></label>
          <label><span className={labelCls}>Forward to</span>
            <input required type="email" value={form.destination} onChange={(e) => setForm({ ...form, destination: e.target.value })} placeholder="you@gmail.com" className={inputCls} /></label>
          <label><span className={labelCls}>Kind</span>
            <select value={form.kind} onChange={(e) => setForm({ ...form, kind: e.target.value })} className={inputCls}>
              <option value="forwarder">Forwarder</option>
              <option value="alias">Alias</option>
            </select></label>
          <OwnerSelect owners={owners} value={form.owner_id} onChange={(v) => setForm({ ...form, owner_id: v })} />
          <div className="flex items-end"><button className={btnPrimary} disabled={busy === "alias"}>{busy === "alias" ? "Adding…" : "Add forwarder"}</button></div>
        </form>
      </section>
      <TableCard icon="mail-forward" title="Forwarders & aliases" badge={<Badge tone="teal">{shown.length} of {aliases.length}</Badge>}
        search={{ value: query, onChange: setQuery, placeholder: "Search forwarder…" }}>
        <table className="w-full min-w-[720px] text-left text-[13.5px]">
          <THead cols={["Source", "Forwards to", "Kind", "Actions"]} />
          <tbody>
            {loading ? emptyRow(4, "Loading forwarders…")
              : shown.length ? shown.map((a) => (
                <tr key={a.id} className={rowCls}>
                  <td className={`${tdCls} font-bold`}>{fStr(a, "source") || a.id}</td>
                  <td className={tdCls}>→ {fStr(a, "destination") || "—"}</td>
                  <td className={tdCls}><Badge tone="teal">{(fStr(a, "kind") || "alias").replace("_", "-")}</Badge></td>
                  <td className={tdCls}>
                    <button className={btnDanger} disabled={busy === `del-${a.id}`} onClick={async () => {
                      if (!window.confirm(`Delete forwarder ${fStr(a, "source")} → ${fStr(a, "destination")}?`)) return;
                      if (await run(`del-${a.id}`, () => api.deleteMailAlias(a.id), "Forwarder deleted.")) await load();
                    }}>Delete</button>
                  </td>
                </tr>
              )) : emptyRow(4, query ? `No forwarder matches “${query.trim()}”.` : demo ? "No forwarders in demo mode." : "No forwarders yet. Add one above — info@ → your inbox is a classic.")}
          </tbody>
        </table>
      </TableCard>
    </div>
  );
}

function EmailAutorespondersPage({ demo }: { demo: boolean }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const { boxes, loading, load } = useMail(demo, setMsg, { boxes: true });
  const [editBox, setEditBox] = useState<Resource | null>(null);
  const [form, setForm] = useState({ enabled: false, subject: "", message: "" });
  const active = boxes.filter((m) => fBool(m, "autoresponder_enabled"));
  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <StatStrip items={[
        { label: "Mailboxes", value: String(boxes.length), sub: "can auto-reply", icon: "mailbox" },
        { label: "Autoresponders on", value: String(active.length), sub: "replying right now", icon: "snail" },
        { label: "Use for", value: "Away / holiday", sub: "turn off when back", icon: "calendar" },
        { label: "Tip", value: "Keep it short", sub: "say when you return", icon: "notepad" },
      ]} />
      <TableCard icon="snail" title="Autoresponders by mailbox" badge={<Badge tone="teal">{active.length} on</Badge>}>
        <table className="w-full min-w-[760px] text-left text-[13.5px]">
          <THead cols={["Mailbox", "Status", "Subject", "Actions"]} />
          <tbody>
            {loading ? emptyRow(4, "Loading mailboxes…")
              : boxes.length ? boxes.map((m) => (
                <tr key={m.id} className={rowCls}>
                  <td className={`${tdCls} font-bold`}>{boxEmail(m)}</td>
                  <td className={tdCls}>{fBool(m, "autoresponder_enabled") ? <Badge tone="amber">● replying</Badge> : <Badge>off</Badge>}</td>
                  <td className={`${tdCls} max-w-[320px] truncate`}>{fStr(m, "autoresponder_subject") || "—"}</td>
                  <td className={tdCls}>
                    <button className={btnGhost} onClick={() => {
                      setEditBox(m);
                      setForm({ enabled: fBool(m, "autoresponder_enabled"),
                        subject: fStr(m, "autoresponder_subject") || "Out of office",
                        message: fStr(m, "autoresponder_message") });
                    }}>{fBool(m, "autoresponder_enabled") ? "Edit / turn off" : "Set up"}</button>
                  </td>
                </tr>
              )) : emptyRow(4, demo ? "No mailboxes in demo mode." : "No mailboxes yet — create one under Email → Accounts first.")}
          </tbody>
        </table>
      </TableCard>
      {editBox && (
        <Modal title={`Autoresponder — ${boxEmail(editBox)}`} sub="Senders get this reply automatically while it is on."
          onClose={() => setEditBox(null)}>
          <form className="space-y-4" onSubmit={async (e) => {
            e.preventDefault();
            const res = await run("auto", () => api.patchMailbox(editBox.id, {
              autoresponder_enabled: form.enabled,
              autoresponder_subject: form.subject.trim(),
              autoresponder_message: form.message.trim(),
            }), `Autoresponder ${form.enabled ? "enabled" : "disabled"} for ${boxEmail(editBox)}.`);
            if (res) { setEditBox(null); await load(); }
          }}>
            <label className="flex cursor-pointer items-center gap-2.5 rounded-lg bg-sand-100 px-3.5 py-3 text-[13.5px] font-semibold dark:bg-white/[.05]">
              <input type="checkbox" checked={form.enabled} onChange={(e) => setForm({ ...form, enabled: e.target.checked })} className="h-4 w-4" />
              Autoresponder ON for {boxEmail(editBox)}
            </label>
            <label className="block"><span className={labelCls}>Subject</span>
              <input value={form.subject} onChange={(e) => setForm({ ...form, subject: e.target.value })} placeholder="Out of office" className={inputCls} /></label>
            <label className="block"><span className={labelCls}>Message</span>
              <textarea rows={5} value={form.message} onChange={(e) => setForm({ ...form, message: e.target.value })}
                placeholder={"Thanks for your email. I am away until Monday and will reply then."} className={inputCls} /></label>
            <div className="flex justify-end gap-2">
              <button type="button" className={btnGhost} onClick={() => setEditBox(null)}>Cancel</button>
              <button className={btnPrimary} disabled={busy === "auto"}>{busy === "auto" ? "Saving…" : "Save autoresponder"}</button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  );
}

function EmailWebmailPage({ demo }: { demo: boolean }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { boxes, loading } = useMail(demo, setMsg, { boxes: true });
  const [info, setInfo] = useState<WebmailInfo | null>(null);
  const [query, setQuery] = useState("");
  useEffect(() => {
    if (demo) return;
    fetchWebmailInfo().then(setInfo).catch(() => setInfo(null));
  }, [demo]);
  const shown = boxes.filter((m) => !query.trim() || boxEmail(m).toLowerCase().includes(query.trim().toLowerCase()));
  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <section className={`${card} flex flex-wrap items-center gap-3 p-5`}>
        <StockIcon slug="inbox" size={38} />
        <div className="min-w-0 flex-1">
          <h3 className="flex flex-wrap items-center gap-2 text-[15px] font-extrabold tracking-tight">
            WebMail {info?.status && <Badge tone={statusTone(info.status)}>{info.status}</Badge>}
          </h3>
          <p className={noteCls}>
            {demo ? "Webmail status comes from the server on a real install."
              : info?.url ? <>Sign in with any mailbox below — the address is prefilled. Webmail URL: <span className="break-all font-mono text-[12px]">{info.url}</span></>
              : info?.note || "Checking whether webmail is installed on this server…"}
          </p>
        </div>
        {info?.url && <a className={btnAccent} href={info.url} target="_blank" rel="noreferrer">Open webmail ↗</a>}
        {info?.url && <CopyBtn text={info.url} label="Copy webmail URL" />}
      </section>
      <TableCard icon="mailbox" title="Open a mailbox in webmail" badge={<Badge tone="teal">{shown.length} of {boxes.length}</Badge>}
        search={{ value: query, onChange: setQuery, placeholder: "Search mailbox…" }}>
        <table className="w-full min-w-[640px] text-left text-[13.5px]">
          <THead cols={["Mailbox", "Domain", "Actions"]} />
          <tbody>
            {loading ? emptyRow(3, "Loading mailboxes…")
              : shown.length ? shown.map((m) => (
                <tr key={m.id} className={rowCls}>
                  <td className={`${tdCls} font-bold`}>{boxEmail(m)}</td>
                  <td className={tdCls}>{fStr(m, "domain") || "—"}</td>
                  <td className={tdCls}>
                    <WebmailButton demo={demo} email={boxEmail(m)} webmailUrl={fStr(m, "webmail_url") || info?.url || ""}
                      onError={(t) => setMsg({ kind: "err", text: t })} />
                  </td>
                </tr>
              )) : emptyRow(3, query ? `No mailbox matches “${query.trim()}”.` : demo ? "No mailboxes in demo mode." : "No mailboxes yet — create one under Email → Accounts.")}
          </tbody>
        </table>
      </TableCard>
      <p className={noteCls}>Prefer a mail app? Use IMAP + SMTP with this server&apos;s mail hostname and the mailbox address + password. Webmail needs the installer flag <code className="font-semibold">--with-webmail</code> if it is not installed yet.</p>
    </div>
  );
}

function EmailQueuePage({ demo }: { demo: boolean }) {
  const [msg, setMsg] = useState<Msg>(null);
  const [queue, setQueue] = useState<Rec | null>(null);
  const [loading, setLoading] = useState(!demo);
  const load = useCallback(async () => {
    setLoading(true);
    try { setQueue(asRec((await api.mailQueue()).data)); }
    catch (e) { setMsg({ kind: "err", text: errText(e) }); }
    finally { setLoading(false); }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);
  const raw = queue ? pick(queue, "raw", "output", "queue") : "";
  const count = queue ? pickNum(queue, "count", "queued", "total", "size") : undefined;
  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <StatStrip items={[
        { label: "Queued mail", value: count !== undefined ? String(count) : raw ? (/empty/i.test(raw) ? "0" : "see below") : "—", sub: "waiting in Postfix", icon: "outbox" },
        { label: "Status", value: queue ? pick(queue, "status", "state") || "reported" : demo ? "demo" : "—", sub: "mail queue", icon: "postbox" },
        { label: "Healthy queue", value: "Empty", sub: "mail flows out fast", icon: "mail-incoming" },
        { label: "Stuck mail?", value: "Check DNS", sub: "DKIM/SPF/DMARC + rDNS", icon: "shield" },
      ]} />
      <section className={`${card} p-5`}>
        <div className="mb-3 flex flex-wrap items-center gap-2">
          <h3 className="text-[15px] font-extrabold tracking-tight">Postfix mail queue</h3>
          <button className={`${btnGhost} ml-auto`} disabled={demo || loading} onClick={() => void load()}>
            {loading ? "Loading…" : "↻ Refresh queue"}</button>
        </div>
        {loading ? <p className={noteCls}>Loading queue…</p>
          : raw ? <pre className={preCls}>{raw}</pre>
          : <p className={noteCls}>{demo ? "No queue data in demo mode." : "Queue output unavailable — see the error above, or check Deliverability for DNS problems that defer mail."}</p>}
        <p className={`mt-3 ${noteCls}`}>Deferred mail usually means the receiving server rejected or greylisted it — check DKIM/SPF/DMARC under Email → Deliverability and that the server IP has reverse DNS (PTR).</p>
      </section>
    </div>
  );
}

function EmailDeliverabilityPage({ demo, websites, go }: { demo: boolean; websites: Website[]; go: (p: string) => void }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { domains, loading } = useMail(demo, setMsg, { domains: true });
  const [domain, setDomain] = useState("");
  const [records, setRecords] = useState<{ type: string; host: string; value: string; note?: string }[] | null>(null);
  const [busy, setBusy] = useState(false);
  const names = useMemo(() => {
    const fromMail = domains.map((d) => fStr(d, "domain")).filter(Boolean);
    return fromMail.length ? fromMail : websites.filter((w) => w.kind !== "redirect").map((w) => w.domain);
  }, [domains, websites]);
  const selected = domain || names[0] || "";
  const shownDomain = domains.find((d) => fStr(d, "domain") === selected);

  async function check(d: string) {
    if (!d) return;
    if (demo) { setMsg(DEMO_MSG); return; }
    setBusy(true); setMsg(null);
    try { setRecords(asList((await api.mailDnsRecords(d)).data)); }
    catch (e) { setMsg({ kind: "err", text: errText(e) }); }
    finally { setBusy(false); }
  }
  useEffect(() => { if (!demo && selected && records === null) void check(selected); }, [demo, selected]); // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <section className={`${card} p-5`}>
        <div className="flex flex-wrap items-end gap-3">
          <label className="min-w-[260px] flex-1"><span className={labelCls}>Mail domain</span>
            <select value={selected} className={inputCls} aria-label="Deliverability domain"
              onChange={(e) => { setDomain(e.target.value); setRecords(null); void check(e.target.value); }}>
              {names.length ? names.map((d) => <option key={d} value={d}>{d}</option>)
                : <option value="">{loading ? "Loading domains…" : "No mail domains"}</option>}
            </select></label>
          <button className={btnGhost} disabled={demo || busy || !selected} onClick={() => void check(selected)}>
            {busy ? "Checking…" : "↻ Re-check records"}</button>
          <button className={btnGhost} onClick={() => go("dns:records")}>Edit DNS records →</button>
        </div>
        <p className={`mt-4 ${noteCls}`}>
          Mail only delivers well when <b>DKIM, SPF and DMARC</b> are all published in DNS, the MX record points
          here, and the server IP has reverse DNS. Publish every record below in the domain&apos;s zone
          (DNS → Records) exactly as shown.
        </p>
        {shownDomain && (
          <div className="mt-4 grid gap-2 text-[13px] sm:grid-cols-2">
            {([["DKIM selector", fStr(shownDomain, "dkim_selector")],
              ["MX record", fStr(shownDomain, "mx")],
              ["SPF TXT", fStr(shownDomain, "spf")],
              ["DMARC TXT", fStr(shownDomain, "dmarc")]] as const).filter(([, v]) => v).map(([k, v]) => (
              <div key={k} className="rounded-xl bg-sand-100 px-3.5 py-2.5 dark:bg-white/[.05]">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[11px] font-extrabold uppercase tracking-wider text-slate-400">{k}</span>
                  <CopyBtn text={v} />
                </div>
                <div className="mt-1 break-all font-mono text-[12px]">{v}</div>
              </div>
            ))}
          </div>
        )}
      </section>
      <TableCard icon="shield" title={`Required DNS records${selected ? ` — ${selected}` : ""}`}
        badge={records ? <Badge tone="teal">{records.length} records</Badge> : undefined}>
        <table className="w-full min-w-[820px] text-left text-[13.5px]">
          <THead cols={["Type", "Host", "Value", "Note", ""]} />
          <tbody>
            {busy && !records ? emptyRow(5, "Loading required records…")
              : records?.length ? records.map((r, i) => (
                <tr key={`${r.type}-${r.host}-${i}`} className={rowCls}>
                  <td className={tdCls}><Badge tone="teal">{r.type}</Badge></td>
                  <td className={`${tdCls} font-mono text-[12.5px] font-bold`}>{r.host}</td>
                  <td className={`${tdCls} max-w-[420px] break-all font-mono text-[12px]`}>{r.value}</td>
                  <td className={`${tdCls} text-slate-500 dark:text-slate-400`}>{r.note || "—"}</td>
                  <td className={tdCls}><CopyBtn text={r.value} /></td>
                </tr>
              )) : emptyRow(5, demo ? "No records in demo mode." : selected ? "No required records returned for this domain yet." : "Add a mail domain first (Email → Settings).")}
          </tbody>
        </table>
      </TableCard>
    </div>
  );
}

function EmailSettingsPage({ demo, role, websites, go }: { demo: boolean; role: PanelRole; websites: Website[]; go: (p: string) => void }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const owners = useOwners(demo, role !== "customer");
  const { domains, status, loading, load } = useMail(demo, setMsg, { domains: true, status: true });
  const [form, setForm] = useState({ domain: "", owner_id: "" });
  const [shown, setShown] = useState<Resource | null>(null);
  const services = status ? listOf(status.services ?? status) : [];
  const domainNames = new Set(domains.map((d) => fStr(d, "domain").toLowerCase()));
  const missingSites = websites.filter((w) => w.kind !== "redirect" && !domainNames.has((w.domain ?? "").toLowerCase()));
  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <section className={`${card} p-5`}>
        <div className="flex flex-wrap items-center gap-3">
          <StockIcon slug="postbox" size={36} />
          <div className="min-w-0 flex-1">
            <h3 className="text-[15px] font-extrabold tracking-tight">Mail server status</h3>
            <p className={noteCls}>{demo ? "Status comes from the server on a real install."
              : status ? pick(status, "note", "message", "hostname", "host") || "Postfix / Dovecot / OpenDKIM as reported by the API."
              : "Mail status unavailable — see the error above."}</p>
          </div>
          <div className="flex flex-wrap gap-1.5">
            {services.length ? services.map((s, i) => {
              const name = pick(s, "name", "service", "label") || `service ${i + 1}`;
              const st = pick(s, "status", "state") || (pickBool(s, "running", "active") ? "running" : "unknown");
              return <Badge key={name} tone={statusTone(st)}>{name}: {st}</Badge>;
            }) : status && (["postfix", "dovecot", "opendkim", "webmail"] as const).map((k) => {
              const v = pick(status, k, `${k}_status`);
              return v ? <Badge key={k} tone={statusTone(v)}>{k}: {v}</Badge> : null;
            })}
          </div>
        </div>
      </section>

      <section className={`${card} p-5`}>
        <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Add mail domain</h3>
        <p className={`mb-4 ${noteCls}`}>Enables mailboxes + DKIM signing for a domain. Then publish the DKIM/SPF/DMARC/MX records from Email → Deliverability.</p>
        <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
          e.preventDefault();
          const res = await run("domain", () => api.createMailDomain({ domain: form.domain.trim().toLowerCase(), ...ownerBody(form.owner_id) }),
            `Mail domain ${form.domain.trim()} added. Publish its DNS records next.`);
          if (res) { setShown(res.data); setForm({ domain: "", owner_id: "" }); await load(); }
        }}>
          <label className="min-w-[240px] flex-1"><span className={labelCls}>Domain</span>
            <input required value={form.domain} onChange={(e) => setForm({ ...form, domain: e.target.value })} placeholder="example.com" className={inputCls} /></label>
          <OwnerSelect owners={owners} value={form.owner_id} onChange={(v) => setForm({ ...form, owner_id: v })} />
          <button className={btnPrimary} disabled={busy === "domain"}>{busy === "domain" ? "Adding…" : "Add mail domain"}</button>
        </form>
        {missingSites.length > 0 && (
          <div className="mt-4 flex flex-wrap items-center gap-1.5">
            <span className="text-[12px] font-bold text-slate-400">Websites without mail:</span>
            {missingSites.slice(0, 8).map((w) => (
              <button key={w.id} className={btnGhost} disabled={busy === `enable-${w.domain}`} onClick={async () => {
                const res = await run(`enable-${w.domain}`, () => api.createMailDomain({ domain: w.domain }), `Mail enabled for ${w.domain}.`);
                if (res) { setShown(res.data); await load(); }
              }}>+ Enable mail for {w.domain}</button>
            ))}
          </div>
        )}
        {shown && (
          <div className="mt-5 rounded-xl bg-amber-500/10 p-4 ring-1 ring-amber-600/30">
            <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
              <span className="text-[13px] font-bold text-amber-800 dark:text-amber-200">
                Publish these DNS records for {fStr(shown, "domain")}</span>
              <span className="flex gap-2">
                <button className={btnGhost} onClick={() => go("email:deliverability")}>Deliverability →</button>
                <button className={btnGhost} onClick={() => setShown(null)}>Hide</button>
              </span>
            </div>
            {([["DKIM selector", fStr(shown, "dkim_selector")], ["DKIM TXT value", fStr(shown, "dkim_txt")],
              ["SPF TXT value", fStr(shown, "spf")], ["DMARC TXT value", fStr(shown, "dmarc")],
              ["MX record", fStr(shown, "mx")]] as const).filter(([, v]) => v).map(([k, v]) => (
              <div key={k} className="flex flex-wrap items-center gap-2 border-t border-amber-600/15 py-2 first:border-0">
                <span className="w-[140px] shrink-0 text-[12px] font-extrabold uppercase tracking-wide text-amber-800/70 dark:text-amber-200/70">{k}</span>
                <span className="min-w-0 flex-1 break-all font-mono text-[12px]">{v}</span>
                <CopyBtn text={v} />
              </div>
            ))}
          </div>
        )}
      </section>

      <TableCard icon="globe" title="Mail domains" badge={<Badge tone="teal">{domains.length}</Badge>}>
        <table className="w-full min-w-[720px] text-left text-[13.5px]">
          <THead cols={["Domain", "DKIM selector", "Actions"]} />
          <tbody>
            {loading ? emptyRow(3, "Loading mail domains…")
              : domains.length ? domains.map((d) => (
                <tr key={d.id} className={rowCls}>
                  <td className={`${tdCls} font-bold`}>{fStr(d, "domain") || d.id}</td>
                  <td className={`${tdCls} font-mono text-[12.5px]`}>{fStr(d, "dkim_selector") || "—"}</td>
                  <td className={tdCls}><div className="flex flex-wrap gap-1.5">
                    <button className={btnGhost} onClick={() => { setShown(d); window.scrollTo({ top: 0, behavior: "smooth" }); }}>DNS records</button>
                    <button className={btnGhost} disabled={busy === `dkim-${d.id}`} onClick={async () => {
                      if (!window.confirm(`Regenerate the DKIM key for ${fStr(d, "domain")}? The old DKIM DNS record stops working — publish the new one.`)) return;
                      const res = await run(`dkim-${d.id}`, () => api.regenerateDkim(d.id), "DKIM key regenerated. Publish the new DNS record.");
                      if (res) { setShown(res.data); await load(); }
                    }}>Regenerate DKIM</button>
                    <button className={btnDanger} disabled={busy === `del-${d.id}`} onClick={async () => {
                      if (!window.confirm(`Delete mail domain ${fStr(d, "domain")}? Its mailboxes and aliases may stop working.`)) return;
                      if (await run(`del-${d.id}`, () => api.deleteMailDomain(d.id), "Mail domain deleted.")) await load();
                    }}>Delete</button>
                  </div></td>
                </tr>
              )) : emptyRow(3, demo ? "No mail domains in demo mode." : "No mail domains yet. Add one above.")}
          </tbody>
        </table>
      </TableCard>
    </div>
  );
}

/* ===================================================================== */
/* Docker — Catalog (live install progress) | Stacks | Containers |      */
/* Install Progress. Open App always uses the PUBLIC access_url          */
/* (http://<serverIP>:<port>/), never 127.0.0.1 and never an invented    */
/* /apps/<stack>/ subpath, and stays disabled ("Starting… wait") until   */
/* the job/stack is done/running and access_ready is not false.          */
/* ===================================================================== */

interface InstallJob {
  id: string; app: string; name: string; status: string; phase: string;
  progress: number; log: string[]; accessUrl: string; proxyUrl: string;
  port: string; health: string; accessReady?: boolean; loginHint: string;
  username: string; passwordOnce: string; error: string; createdAt: string;
  /* rc23: chosen scheme, cert type, and whether the shown pair is
   * the user's pasted credentials or a generated one. */
  scheme: string; certType: string; credentialKind: string; credentialSource: string; proxyPort: string;
}
const parseJob = (raw: unknown, fallback: Partial<InstallJob> = {}): InstallJob => {
  const r = unwrap(raw);
  const access = { ...asRec(r.access), ...asRec(asRec(r.data).access) };
  const creds = { ...asRec(r.credentials), ...asRec(access.credentials) };
  const status = pick(r, "status", "state") || fallback.status || "installing";
  const terminal = /succeeded|success|completed|done/i.test(status);
  const failed = /failed|error|cancelled/i.test(status);
  const accessReady = pickBool(r, "access_ready") ?? pickBool(access, "access_ready") ?? fallback.accessReady;
  const health = pick(r, "health", "health_status") || pick(access, "health", "health_status") || fallback.health || "";
  const ready = !failed && (terminal || /^running$/i.test(status.trim()) || /^ready$/i.test(status.trim()))
    && accessReady !== false && !healthPending(health);
  const progress = pickNum(r, "progress", "percent", "progress_percent")
    ?? (ready ? 100 : failed ? (fallback.progress ?? 0) : fallback.progress ?? 5);
  return {
    id: pick(r, "job_id", "id", "install_job_id") || fallback.id || "",
    app: pick(r, "app", "app_id", "catalog_id") || fallback.app || "",
    name: pick(r, "name", "stack", "stack_name", "instance_name") || fallback.name || "",
    status, phase: pick(r, "phase", "step", "stage", "current_step") || fallback.phase || (ready ? "Done" : "Installing"),
    progress: Math.min(100, Math.max(0, ready ? 100 : progress)),
    log: strList(r.log ?? r.logs ?? r.output).length ? strList(r.log ?? r.logs ?? r.output) : fallback.log ?? [],
    accessUrl: pick(r, "access_url", "url", "site_url") || pick(access, "access_url", "url", "site_url") || fallback.accessUrl || "",
    proxyUrl: pick(r, "proxy_url") || pick(access, "proxy_url") || fallback.proxyUrl || "",
    port: pick(r, "port", "host_port", "public_port") || pick(access, "port", "host_port", "public_port") || fallback.port || "",
    health, accessReady,
    loginHint: pick(r, "login_hint", "hint", "setup_hint", "initial_setup") || pick(access, "login_hint", "hint") || fallback.loginHint || "",
    username: pick(r, "username", "admin_user") || pick(access, "username", "user", "admin_user") || pick(creds, "username", "user") || fallback.username || "",
    passwordOnce: pick(r, "password_once", "password", "admin_password") || pick(access, "password_once", "password") || pick(creds, "password_once", "password") || fallback.passwordOnce || "",
    error: pick(r, "error", "error_message") || (failed ? pick(r, "message") : "") || fallback.error || "",
    createdAt: pick(r, "created_at", "started_at") || fallback.createdAt || "",
    scheme: pick(r, "scheme") || pick(access, "scheme") || fallback.scheme || "",
    certType: pick(r, "cert_type") || pick(access, "cert_type") || fallback.certType || "",
    credentialKind: pick(r, "credential_kind") || pick(access, "credential_kind") || pick(creds, "credential_kind") || fallback.credentialKind || "",
    credentialSource: pick(r, "credential_source") || pick(access, "credential_source") || pick(creds, "credential_source") || fallback.credentialSource || "",
    proxyPort: pick(r, "proxy_port") || pick(access, "proxy_port") || fallback.proxyPort || "",
  };
};
const jobFailed = (j: InstallJob) => /failed|error|cancelled/i.test(j.status);
/** Open App unlocks only when the app is actually responding: job
 *  done/running AND access_ready not false AND health not pending.
 *  While this is false the job keeps polling (installing/starting). */
const jobDone = (j: InstallJob) =>
  !jobFailed(j)
  && !/installing|starting|pending|queued|not[-_ ]?ready/i.test(j.status)
  && (/succeeded|success|completed|done/i.test(j.status)
    || /^running$/i.test(j.status.trim()) || /^ready$/i.test(j.status.trim()))
  && j.accessReady !== false && !healthPending(j.health);
const rememberJob = (j: InstallJob) => {
  try {
    const prev = JSON.parse(sessionStorage.getItem("lirapanel-docker-jobs") ?? "[]") as InstallJob[];
    /* Passwords are shown once on the access card — never persisted,
     * or the next sign-in on this tab could read them back. */
    const safe = { ...j, passwordOnce: "" };
    const next = [safe, ...prev.filter((x) => x.id !== j.id)
      .map((x) => ({ ...x, passwordOnce: "" }))].slice(0, 12);
    sessionStorage.setItem("lirapanel-docker-jobs", JSON.stringify(next));
  } catch { /* ignore */ }
};
const rememberedJobs = (): InstallJob[] => {
  try {
    const parsed: unknown = JSON.parse(sessionStorage.getItem("lirapanel-docker-jobs") ?? "[]");
    return Array.isArray(parsed)
      ? parsed.filter((j): j is InstallJob => !!j && typeof j === "object" && typeof (j as InstallJob).id === "string")
          /* Normalise jobs remembered by older builds (no rc19 fields). */
          .map((j) => ({
            ...j, log: Array.isArray(j.log) ? j.log : [],
            proxyUrl: j.proxyUrl || "", port: j.port || "", health: j.health || "",
          }))
      : [];
  } catch { return []; }
};

function JobLog({ lines, live }: { lines: string[]; live: boolean }) {
  const ref = useRef<HTMLPreElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [lines]);
  return (
    <pre ref={ref} className={preCls} aria-live={live ? "polite" : undefined}>
      {lines.length ? lines.join("\n") : live ? "Waiting for installer output…" : "(no log output)"}
    </pre>
  );
}

function InstallJobView({ job, demo, onBasicAuth }: {
  job: InstallJob; demo: boolean;
  onBasicAuth?: (username: string, password: string) => Promise<string>;
}) {
  const [ba, setBa] = useState({ username: "", password: "" });
  const [baMsg, setBaMsg] = useState("");
  const [baBusy, setBaBusy] = useState(false);
  const done = jobDone(job);
  const failed = jobFailed(job);
  const starting = !done && !failed;
  const publicUrl = publicAccessUrl(job.accessUrl, { port: job.port, proxyUrl: job.proxyUrl });
  const onPublicPort = (() => { try { return !!new URL(publicUrl).port; } catch { return false; } })();
  return (
    <div className="space-y-4">
      <div>
        <div className="mb-1.5 flex flex-wrap items-center gap-2 text-[13px] font-bold">
          {starting && <Spinner />}
          <span>{failed ? "❌ Install failed" : done ? "🎉 Installed" : `Installing ${job.name || job.app}…`}</span>
          <Badge tone={failed ? "red" : done ? "green" : "amber"}>{job.phase || job.status}</Badge>
          {starting && (job.health || job.accessReady === false) && (
            <Badge tone="amber">{job.health ? `health: ${job.health}` : "waiting for app to respond"}</Badge>
          )}
          <span className="ml-auto tabular-nums text-slate-500 dark:text-slate-400">{Math.round(job.progress)}%</span>
        </div>
        <div className="h-2.5 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10" role="progressbar"
          aria-valuenow={Math.round(job.progress)} aria-valuemin={0} aria-valuemax={100} aria-label="Install progress">
          <div className={`h-full rounded-full transition-all duration-500 ${failed ? "bg-red-500" : done ? "bg-emerald-500" : "job-progress bg-mint-500"}`}
            style={{ width: `${Math.max(done ? 100 : 3, job.progress)}%` }} />
        </div>
      </div>
      <JobLog lines={job.log} live={starting} />
      {failed && <p className={warnCls}>{job.error || "The installer reported a failure — see the log above. Nothing was left half-open: check Docker → Stacks, then retry."}</p>}
      {!failed && (
        <div className="space-y-3">
          <AccessCard title={`${job.name || job.app} — Docker app`} icon={productIcon(job.app || job.name, "docker")}
            url={publicUrl || undefined} starting={starting}
            rows={[
              { label: "Access", value: (job.scheme || (publicUrl.startsWith("https:") ? "https" : "http")).toUpperCase()
                  + (job.certType === "self-signed" ? " (self-signed certificate — browser warns once)"
                    : job.certType === "letsencrypt" ? " (Let's Encrypt certificate)" : "") },
              { label: job.credentialSource === "pasted" ? "Username (your pasted)" : "Username", value: job.username, mono: true },
              { label: job.credentialSource === "pasted" ? "Password (your pasted)" : "Password", value: job.passwordOnce, secret: true },
              { label: "Access port", value: job.proxyPort && job.proxyPort !== "0" ? job.proxyPort : job.port, mono: true },
            ]}
            hint={[
              job.loginHint && `First login: ${job.loginHint}`,
              job.credentialSource === "pasted"
                ? "These are exactly the username/password you pasted — no second system password was created."
                : "",
              onPublicPort && job.credentialKind !== "basic_auth"
                ? `⚠ This app is reachable at its access URL — ${starting ? "as soon as Open App unlocks, open it and" : "open it now and"} create the admin account immediately; whoever finishes the first setup owns the app.`
                : "",
              job.accessUrl && isLoopbackUrl(job.accessUrl) && publicUrl !== job.accessUrl
                ? `Internal address ${job.accessUrl} is not used as the link — the public URL above is.` : "",
            ].filter(Boolean).join(" ") || undefined} />
          {done && onBasicAuth && job.credentialKind !== "basic_auth" && (
            <form className="rounded-xl bg-sand-50 p-4 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10"
              onSubmit={async (e) => {
                e.preventDefault();
                if (demo) { setBaMsg("Demo mode — basic auth is disabled."); return; }
                setBaBusy(true); setBaMsg("");
                try { setBaMsg(await onBasicAuth(ba.username.trim(), ba.password)); }
                catch (err) { setBaMsg(errText(err)); }
                finally { setBaBusy(false); }
              }}>
              <p className="text-[13px] font-extrabold">Protect with HTTP basic auth (optional)</p>
              <p className={`mt-0.5 ${noteCls}`}>Adds a browser username/password prompt in front of the reverse-proxy address. To gate the real access URL (and switch to HTTPS), reinstall with HTTPS + your own username/password, or use the stack Access settings.</p>
              <div className="mt-3 grid gap-3 sm:grid-cols-[1fr_1fr_auto]">
                <label><span className={labelCls}>Basic-auth username</span>
                  <input required value={ba.username} onChange={(e) => setBa({ ...ba, username: e.target.value })} className={inputCls} autoComplete="off" /></label>
                <label><span className={labelCls}>Basic-auth password</span>
                  <input required type="password" value={ba.password} onChange={(e) => setBa({ ...ba, password: e.target.value })} className={inputCls} autoComplete="new-password" /></label>
                <div className="flex items-end"><button className={btnGhost} disabled={baBusy}>{baBusy ? "Setting…" : "Set basic auth"}</button></div>
              </div>
              {baMsg && <p className={`mt-2 ${noteCls}`}>{baMsg}</p>}
            </form>
          )}
        </div>
      )}
    </div>
  );
}

async function setStackBasicAuth(stack: string, jobId: string, username: string, password: string): Promise<string> {
  const body = { enabled: true, username, password };
  const paths = [
    ...(stack ? [`/api/v1/docker/stacks/${encodeURIComponent(stack)}/access`] : []),
    ...(jobId ? [`/api/v1/docker/install-jobs/${encodeURIComponent(jobId)}/access`] : []),
  ];
  let last: unknown = null;
  for (const p of paths) {
    try {
      const r = unwrap(await apiRequest(p, "POST", body));
      return pick(r, "message") || `Basic auth set for ${stack || "the app"}. The browser will ask for it on next visit.`;
    } catch (e) { last = e; if (!isMissing(e)) throw e; }
  }
  throw new Error(isMissing(last)
    ? "This backend has no basic-auth endpoint yet (POST /docker/stacks/{name}/access) — nothing was changed."
    : errText(last));
}

interface CatalogApp { id: string; name: string; description: string; category: string; icon: string; port: string; status: string }
const DEMO_CATALOG: CatalogApp[] = [
  ["wordpress", "WordPress", "WordPress + MariaDB, ready to publish.", "CMS"],
  ["nextcloud", "Nextcloud", "Your own files, calendar and contacts cloud.", "Files"],
  ["ghost", "Ghost", "Modern publishing platform for blogs.", "CMS"],
  ["grafana", "Grafana", "Dashboards and graphs for your metrics.", "Monitoring"],
  ["uptime-kuma", "Uptime Kuma", "Self-hosted uptime monitoring with status pages.", "Monitoring"],
  ["prometheus", "Prometheus", "Metrics collection and alerting.", "Monitoring"],
  ["matomo", "Matomo", "Privacy-friendly web analytics.", "Analytics"],
  ["phpmyadmin", "phpMyAdmin", "Manage MariaDB/MySQL in the browser.", "Database"],
  ["postgresql", "PostgreSQL", "PostgreSQL database server.", "Database"],
  ["redis", "Redis", "In-memory cache and queue store.", "Cache"],
  ["nginx", "Nginx", "Plain Nginx web server container.", "Web"],
  ["mariadb", "MariaDB", "MariaDB database server.", "Database"],
].map(([id, name, description, category]) => ({
  id, name, description, category, icon: productIcon(name, "docker"), port: "", status: "ready",
}));

export function DockerSectionPage({ section, demo, go }: { section: string; demo: boolean; go: (p: string) => void }) {
  switch (section) {
    case "stacks": return <DockerStacksRc8 demo={demo} go={go} />;
    case "containers": return <DockerContainersPage demo={demo} />;
    case "install-progress": return <DockerInstallProgressPage demo={demo} go={go} />;
    default: return <DockerCatalogRc8 demo={demo} go={go} />;
  }
}

function DockerCatalogRc8({ demo, go }: { demo: boolean; go: (p: string) => void }) {
  const [apps, setApps] = useState<CatalogApp[]>(demo ? DEMO_CATALOG : []);
  const [loading, setLoading] = useState(!demo);
  const [missing, setMissing] = useState(false);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [installFor, setInstallFor] = useState<CatalogApp | null>(null);
  /* rc23: HTTP/HTTPS choice + optional pasted username/password.
   * Default HTTPS when the panel itself is on a hostname. */
  const defaultScheme = /^[a-z0-9.-]+\.[a-z]{2,}$/i.test(window.location.hostname)
    && !/^\d+\.\d+\.\d+\.\d+$/.test(window.location.hostname) ? "https" : "http";
  const [form, setForm] = useState({ name: "", scheme: defaultScheme, username: "", password: "" });
  const [job, setJob] = useState<InstallJob | null>(null);
  const [starting, setStarting] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const list = listOf(await apiRequest("/api/v1/docker/catalog"), "apps", "catalog", "recipes").map((a) => {
        const name = pick(a, "name", "title", "label") || pick(a, "id");
        return {
          id: pick(a, "id", "slug", "app") || name.toLowerCase().replace(/[^a-z0-9]+/g, "-"),
          name, description: pick(a, "description", "desc", "summary"),
          category: pick(a, "category", "group"),
          icon: iconOrProduct(pick(a, "icon", "logo"), `${name} ${pick(a, "image")}`, "docker"),
          port: pick(a, "port", "default_port", "host_port"),
          status: pick(a, "status", "state") || "ready",
        };
      }).filter((a) => a.id && a.name);
      const deduped = [...new Map(list.map((a) => [a.id, a])).values()];
      setApps(deduped.length ? deduped : DEMO_CATALOG);
      setMissing(false);
      if (!deduped.length) setError("The catalog endpoint answered but returned no apps — showing the default app list; installs may be refused by this backend.");
    } catch (e) {
      setApps(DEMO_CATALOG);
      if (isMissing(e)) {
        setMissing(true);
        setError("This backend has no Docker catalog endpoint yet (GET /docker/catalog), so one-click installs are disabled. Create a Compose stack under Docker → Stacks instead.");
      } else setError(`Could not load the Docker catalog: ${errText(e)}`);
    } finally { setLoading(false); }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);

  /* Live polling: every 1s while the job runs (demo simulates locally). */
  useEffect(() => {
    if (!job || jobDone(job) || jobFailed(job)) return;
    if (demo) {
      const t = window.setInterval(() => {
        setJob((j) => {
          if (!j || jobDone(j)) return j;
          const progress = Math.min(100, j.progress + 14);
          const phases = ["Pulling image", "Creating stack", "Starting containers", "Waiting for health check", "Publishing public URL"];
          const phase = phases[Math.min(phases.length - 1, Math.floor(progress / 22))];
          const next: InstallJob = {
            ...j, progress, phase,
            /* rc19 shape: installing -> starting (health pending,
             * access_ready false, Open App disabled) -> running. The
             * access URL is the public port, never /apps/<stack>/. */
            status: progress >= 100 ? "running" : progress >= 72 ? "starting" : "installing",
            health: progress >= 100 ? "healthy" : progress >= 72 ? "starting" : "",
            accessReady: progress >= 100,
            log: [...j.log, `[demo] ${phase}… ${progress}%`],
            accessUrl: progress >= 100 && j.port
              ? `${j.scheme || "http"}://${window.location.hostname}:${j.port}/` : j.accessUrl,
            loginHint: progress >= 100 ? "Create the admin account immediately on first open. (Demo only — on a real install the first-login steps appear here.)" : j.loginHint,
          };
          if (jobDone(next)) rememberJob(next);
          return next;
        });
      }, 700);
      return () => window.clearInterval(t);
    }
    if (!job.id) return;
    let stopped = false;
    let inFlight = false;
    let latest = job;
    const poll = async () => {
      if (inFlight) return; /* 1s interval must not stack requests */
      inFlight = true;
      try {
        const next = parseJob(await apiRequest(`/api/v1/docker/install-jobs/${encodeURIComponent(job.id)}`), latest);
        if (stopped) return;
        latest = next;
        setJob(next);
        rememberJob(next);
      } catch (e) {
        if (stopped) return;
        if (isMissing(e)) {
          setJob((j) => j && { ...j, status: "failed", phase: "No job endpoint",
            error: "Install started but this backend has no install-job endpoint (GET /docker/install-jobs/{id}) to follow. Check Docker → Stacks for the result." });
        }
        /* transient poll errors: keep polling */
      } finally { inFlight = false; }
    };
    const t = window.setInterval(() => void poll(), 1000);
    void poll();
    return () => { stopped = true; window.clearInterval(t); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [job?.id, job?.status, demo]);

  const shown = apps.filter((a) => !query.trim()
    || `${a.name} ${a.description} ${a.category}`.toLowerCase().includes(query.trim().toLowerCase()));

  async function startInstall(e: FormEvent) {
    e.preventDefault();
    if (!installFor || starting) return;
    const name = form.name.trim().toLowerCase();
    if (!/^[a-z0-9][a-z0-9_-]*$/.test(name)) {
      setError("Instance name may only contain lowercase letters, numbers, dashes and underscores, e.g. my-wordpress.");
      return;
    }
    if ((form.username.trim() === "") !== (form.password === "")) {
      setError("Enter both an access username and password, or leave both blank and the panel generates one.");
      return;
    }
    if (form.password && form.password.length < 8) {
      setError("Access password must be at least 8 characters.");
      return;
    }
    setError("");
    if (demo) {
      setJob({ id: `demo-${Date.now()}`, app: installFor.id, name, status: "installing", phase: "Queued",
        progress: 4, log: [`[demo] Installing ${installFor.name} as ${name} — simulated, nothing is created.`],
        accessUrl: "", proxyUrl: `/apps/${name}/`, port: installFor.port || "18080",
        health: "", accessReady: false,
        loginHint: form.username ? "Your browser will first ask for the username/password you pasted, then create the app admin with the same pair." : "",
        username: form.username.trim(), passwordOnce: form.password,
        scheme: form.scheme, certType: form.scheme === "https" ? "self-signed" : "",
        credentialKind: form.username ? "basic_auth" : "",
        credentialSource: form.username ? "pasted" : "generated", proxyPort: "",
        error: "", createdAt: new Date().toISOString() });
      return;
    }
    if (missing) { setError("One-click install needs the backend catalog endpoint — see the notice above."); return; }
    setStarting(true);
    try {
      const body: Rec = { name, instance_name: name, scheme: form.scheme };
      if (form.username.trim() && form.password) {
        body.username = form.username.trim();
        body.password = form.password;
      }
      const res: unknown = await apiRequest(`/api/v1/docker/catalog/${encodeURIComponent(installFor.id)}/install`, "POST", body);
      const started = parseJob(res, { app: installFor.id, name, status: "installing", phase: "Queued", progress: 5,
        port: installFor.port, scheme: form.scheme,
        username: form.username.trim(), passwordOnce: form.password,
        credentialSource: form.username.trim() ? "pasted" : "generated",
        log: [`Installing ${installFor.name} as ${name} (${form.scheme.toUpperCase()})…`] });
      /* Synchronous backends return the finished access payload directly —
       * but only call it done when it is actually responding. */
      if (!started.id && (started.accessUrl || started.passwordOnce) && started.accessReady !== false
        && !healthPending(started.health)) started.status = "succeeded";
      if (!started.id && !jobDone(started)) {
        if (started.accessUrl) {
          /* Installed but not responding yet, and no job to poll: keep
           * Open App disabled and point at Stacks (which auto-refreshes). */
          started.status = "starting";
          started.accessReady = false;
          started.loginHint = [started.loginHint,
            "The app is still starting and this backend gave no install job to follow — check Docker → Stacks in a minute; Open App unlocks there when it responds."]
            .filter(Boolean).join(" ");
        } else {
          started.status = "failed";
          started.error = "The backend accepted the install but returned no job_id to follow. Check Docker → Stacks / Install Progress.";
        }
      }
      setJob(started);
      rememberJob(started);
    } catch (err) {
      setError(`Installing ${installFor.name} failed: ${errText(err)}`);
    } finally { setStarting(false); }
  }

  return (
    <div className="space-y-4">
      {error && !installFor && <p role="status" className={missing ? warnCls : "rounded-xl bg-red-500/10 px-4 py-3 text-[13.5px] font-medium text-red-700 ring-1 ring-red-600/25 dark:text-red-300"}>{error}</p>}
      {demo && <Banner msg={{ kind: "err", text: "Demo catalog — installs are simulated with live progress; nothing is created." }} />}
      <section className={`${card} overflow-hidden`}>
        <div className="flex flex-wrap items-center gap-3 border-b border-slate-900/[.06] px-5 py-4 dark:border-white/10">
          <StockIcon slug="docker" size={36} />
          <div className="min-w-0 flex-1">
            <h3 className="text-[15px] font-extrabold tracking-tight">One-click Docker apps</h3>
            <p className={noteCls}>Install opens a live progress view — phase, log and the public Open App URL when ready. Credentials are shown once.</p>
          </div>
          <SearchInput value={query} onChange={setQuery} placeholder="Search apps…" width="w-[200px]" />
          {!demo && <button className={btnGhost} disabled={loading} onClick={() => void load()}>{loading ? "Loading…" : "↻ Refresh"}</button>}
        </div>
        <div className="p-5">
          {loading ? <p className={noteCls}>Loading app catalog…</p>
            : shown.length === 0 ? (
              <EmptyState icon="magnifier" title="No apps match" sub={`Nothing matches “${query.trim()}” in the catalog.`}
                action={<button className={btnGhost} onClick={() => setQuery("")}>Clear search</button>} />
            ) : (
              <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
                {shown.map((app) => (
                  <article key={app.id} className="flex flex-col rounded-2xl bg-sand-50 p-4 ring-1 ring-slate-900/[.05] transition hover:-translate-y-0.5 hover:ring-mint-500/40 dark:bg-white/[.03] dark:ring-white/10">
                    <div className="flex items-start gap-3">
                      <StockIcon slug={app.icon} size={40} />
                      <div className="min-w-0 flex-1">
                        <h4 className="truncate text-[14.5px] font-extrabold tracking-tight">{app.name}</h4>
                        <div className="mt-0.5 flex flex-wrap gap-1">
                          {app.category && <Badge tone="teal">{app.category}</Badge>}
                          {app.port && <Badge>port {app.port}</Badge>}
                          <Badge tone={statusTone(app.status)}>{app.status}</Badge>
                        </div>
                      </div>
                    </div>
                    <p className={`mt-2.5 flex-1 ${noteCls}`}>{app.description || "One-click Docker stack."}</p>
                    <button className={`${btnAccent} mt-3.5 w-full`} disabled={missing}
                      title={missing ? "Disabled: this backend has no Docker catalog endpoint yet" : undefined}
                      onClick={() => {
                        setInstallFor(app); setJob(null); setError("");
                        setForm({ name: app.id.replace(/[^a-z0-9-]/gi, "-").toLowerCase(), scheme: defaultScheme, username: "", password: "" });
                      }}>
                      {missing ? "Install unavailable (no catalog API)" : `Install ${app.name}`}
                    </button>
                  </article>
                ))}
              </div>
            )}
        </div>
      </section>

      {installFor && (
        <Modal wide title={job ? `Installing ${installFor.name}` : `Install ${installFor.name}`}
          sub={installFor.description || "One-click Docker stack on this server."}
          onClose={() => { setInstallFor(null); setJob(null); }}>
          {job ? (
            <div className="space-y-4">
              <InstallJobView job={job} demo={demo}
                onBasicAuth={(u, p) => setStackBasicAuth(job.name, job.id, u, p)} />
              <div className="flex flex-wrap justify-end gap-2">
                <button className={btnGhost} onClick={() => go("docker:install-progress")}>Install Progress page</button>
                <button className={btnPrimary}
                  onClick={() => { const done = jobDone(job); setInstallFor(null); setJob(null); if (done) go("docker:stacks"); }}>
                  {jobDone(job) ? "Done — see stacks" : jobFailed(job) ? "Close" : "Close (keeps installing)"}
                </button>
              </div>
            </div>
          ) : (
            <form onSubmit={startInstall} className="space-y-4">
              {error && <p role="alert" className="rounded-xl bg-red-500/10 px-4 py-3 text-[13.5px] font-medium text-red-700 ring-1 ring-red-600/25 dark:text-red-300">{error}</p>}
              <label className="block"><span className={labelCls}>Instance / stack name</span>
                <input required autoFocus value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value.toLowerCase() })}
                  className={inputCls} placeholder="my-app" pattern="[a-z0-9][a-z0-9_-]*" />
                <span className={`mt-1.5 block ${noteCls}`}>Compose project name — must be unique.</span>
              </label>
              <fieldset>
                <legend className={labelCls}>Access — HTTP or HTTPS</legend>
                <div className="grid gap-2 sm:grid-cols-2">
                  <label className={`flex cursor-pointer items-start gap-2.5 rounded-xl p-3.5 ring-1 ${form.scheme === "https" ? "bg-mint-500/[.07] ring-mint-500/50" : "bg-sand-50 ring-slate-900/[.06] dark:bg-white/[.03] dark:ring-white/10"}`}>
                    <input type="radio" name="docker-scheme" className="mt-0.5 h-4 w-4"
                      checked={form.scheme === "https"} onChange={() => setForm({ ...form, scheme: "https" })} />
                    <span>
                      <span className="block text-[13.5px] font-extrabold">🔒 HTTPS (recommended)</span>
                      <span className={`mt-0.5 block ${noteCls}`}>
                        Opens at <span className="font-mono">https://&lt;panel-hostname&gt;:&lt;port&gt;/</span> —
                        Let's Encrypt certificate for the hostname, or a clearly labelled self-signed
                        certificate for an IP (browser warns once).
                      </span>
                    </span>
                  </label>
                  <label className={`flex cursor-pointer items-start gap-2.5 rounded-xl p-3.5 ring-1 ${form.scheme === "http" ? "bg-mint-500/[.07] ring-mint-500/50" : "bg-sand-50 ring-slate-900/[.06] dark:bg-white/[.03] dark:ring-white/10"}`}>
                    <input type="radio" name="docker-scheme" className="mt-0.5 h-4 w-4"
                      checked={form.scheme === "http"} onChange={() => setForm({ ...form, scheme: "http" })} />
                    <span>
                      <span className="block text-[13.5px] font-extrabold">HTTP</span>
                      <span className={`mt-0.5 block ${noteCls}`}>
                        Opens at <span className="font-mono">http://&lt;panel-hostname-or-IP&gt;:&lt;port&gt;/</span> —
                        direct public port, no encryption.
                      </span>
                    </span>
                  </label>
                </div>
              </fieldset>
              <div>
                <span className={labelCls}>Your own username / password (optional)</span>
                <div className="grid gap-3 sm:grid-cols-2">
                  <label><span className={labelCls}>Access username</span>
                    <input value={form.username} onChange={(e) => setForm({ ...form, username: e.target.value })}
                      className={inputCls} autoComplete="off" placeholder="Paste your username" /></label>
                  <label><span className={labelCls}>Access password</span>
                    <input type="password" value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })}
                      className={inputCls} autoComplete="new-password" placeholder="Paste your password (min 8 chars)" /></label>
                </div>
                <span className={`mt-1.5 block ${noteCls}`}>
                  Paste both and <b>exactly that pair</b> is your access — the app admin where the app
                  supports it, otherwise a browser password prompt in front of the app (then create the
                  app admin with the same pair). <b>No second system password is created.</b> Leave both
                  blank and the panel generates one, shown once on the access card.
                </span>
              </div>
              <p className={warnCls}>
                ⚠ Pulls the {installFor.name} image(s) and starts containers. The access URL uses the
                panel hostname when one is set, otherwise the server IP. Create the admin account
                immediately after install.{demo ? " Demo: progress is simulated." : ""}
              </p>
              <div className="flex justify-end gap-2">
                <button type="button" className={btnGhost} onClick={() => setInstallFor(null)}>Cancel</button>
                <button type="submit" className={btnAccent} disabled={starting}>
                  {starting ? "Starting install…" : `Install ${installFor.name}`}</button>
              </div>
            </form>
          )}
        </Modal>
      )}
    </div>
  );
}

interface StackRow {
  name: string; status: string; accessUrl: string; proxyUrl: string; port: string;
  health: string; accessReady?: boolean;
  containers: { name: string; image: string; state: string; status: string; ports: string }[];
  loginHint: string;
}
/** Open App unlocks only when the stack is running and responding. */
const stackReady = (s: StackRow) =>
  s.accessReady !== false && !healthPending(s.health)
  && (/^running$/i.test(s.status.trim())
    || (s.containers.length > 0 && s.containers.every((x) => x.state === "running")
      && !/installing|starting|stopped|exited|dead/i.test(s.status)));
const stackStopped = (s: StackRow) =>
  /stopped|exited|dead|created/i.test(s.status)
  || (s.containers.length > 0 && s.containers.every((x) => x.state !== "running")
    && !/installing|starting/i.test(s.status));
/** Published host port from a container ports string
 *  ("42984:3001", "0.0.0.0:42984->3001/tcp"); "" when none published. */
const publishedPort = (ports: string): string => {
  const m = (ports || "").match(/(?:^|[\s,])((?:\d{1,3}\.){3}\d{1,3}|\[::\]|::)?:?(\d{2,5})(?::|->)/);
  /* A 127.0.0.1-only binding is not reachable on the public port. */
  return m && m[1] !== "127.0.0.1" ? m[2] : "";
};
/* Demo stacks use the rc19 public-port form: access_url is the port URL
 * (synthesised from the current host here), /apps/<stack>/ is only the
 * secondary proxy_url. n8n shows the disabled "Starting… wait" state. */
const DEMO_STACKS: StackRow[] = [
  { name: "n8n", status: "starting", accessUrl: "", proxyUrl: "/apps/n8n/", port: "5678",
    health: "starting", accessReady: false,
    loginHint: "Create the owner account immediately on first open.",
    containers: [{ name: "n8n", image: "n8nio/n8n:latest", state: "running", status: "Up 20 seconds (health: starting)", ports: "5678:5678" }] },
  { name: "uptime-kuma", status: "running", accessUrl: "", proxyUrl: "/apps/uptime-kuma/", port: "42984",
    health: "healthy", accessReady: true, loginHint: "Create the admin account on first open.",
    containers: [{ name: "uptime-kuma", image: "louislam/uptime-kuma:1", state: "running", status: "Up 2 days", ports: "42984:3001" }] },
  { name: "wordpress", status: "running", accessUrl: "", proxyUrl: "/apps/wordpress/", port: "18081",
    health: "healthy", accessReady: true, loginHint: "",
    containers: [
      { name: "wordpress-web", image: "wordpress:6", state: "running", status: "Up 5 hours", ports: "18081:80" },
      { name: "wordpress-db", image: "mariadb:11", state: "running", status: "Up 5 hours", ports: "" },
    ] },
];

function DockerStacksRc8({ demo, go }: { demo: boolean; go: (p: string) => void }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const [stacks, setStacks] = useState<StackRow[]>(demo ? DEMO_STACKS : []);
  const [loading, setLoading] = useState(!demo);
  const [query, setQuery] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [deleteFor, setDeleteFor] = useState<StackRow | null>(null);
  const [deleteVolumes, setDeleteVolumes] = useState(false);
  const [form, setForm] = useState({ name: "", compose: "services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"8081:80\"\n" });

  const loadInFlight = useRef(false);
  const load = useCallback(async (silent = false) => {
    if (loadInFlight.current) return;
    loadInFlight.current = true;
    if (!silent) setLoading(true);
    try {
      const rows = new Map<string, StackRow>();
      /* Backend-reported installing/starting must not be overwritten by
       * the container-derived status below (containers can be "running"
       * while the app inside is still starting / not access_ready). */
      const reportedBusy = new Set<string>();
      try {
        for (const s of listOf(await apiRequest("/api/v1/docker/stacks"), "stacks")) {
          const name = pick(s, "name", "project", "stack");
          if (!name) continue;
          const access = asRec(s.access);
          const reported = pick(s, "status", "state") || "unknown";
          if (/installing|starting|creating|provisioning|pending/i.test(reported)) reportedBusy.add(name);
          rows.set(name, {
            name,
            status: reported,
            accessUrl: pick(s, "access_url", "url", "site_url", "public_url") || pick(access, "access_url", "url"),
            proxyUrl: pick(s, "proxy_url") || pick(access, "proxy_url"),
            port: pick(s, "port", "host_port", "public_port") || pick(access, "port", "host_port", "public_port"),
            health: pick(s, "health", "health_status") || pick(access, "health", "health_status"),
            accessReady: pickBool(s, "access_ready") ?? pickBool(access, "access_ready"),
            loginHint: pick(s, "login_hint", "hint") || pick(access, "login_hint", "hint"),
            containers: listOf(s.containers).map((cn) => ({
              name: pick(cn, "name", "id"), image: pick(cn, "image"),
              state: pick(cn, "state", "status"), status: pick(cn, "status", "state"),
              ports: pick(cn, "ports"),
            })),
          });
        }
      } catch (e) { if (!isMissing(e)) throw e; }
      /* Merge live containers; group leftovers by compose-ish prefix. */
      const status = (await api.docker()).data ?? ({} as { containers?: never[] });
      for (const cn of asList<{ name: string; image: string; state: string; status: string; ports: string }>(status.containers)) {
        if (!cn.name) continue;
        const rec = cn as unknown as Rec;
        const project = pick(rec, "compose_project", "project", "stack")
          || [...rows.keys()].find((n) => cn.name === n || cn.name.startsWith(`${n}-`) || cn.name.startsWith(`${n}_`))
          || cn.name;
        const row = rows.get(project) ?? { name: project, status: cn.state, accessUrl: pick(rec, "access_url", "url"),
          proxyUrl: pick(rec, "proxy_url"), port: pick(rec, "port", "host_port", "public_port"),
          health: pick(rec, "health", "health_status"), accessReady: pickBool(rec, "access_ready"),
          loginHint: "", containers: [] };
        if (!row.accessUrl) row.accessUrl = pick(rec, "access_url", "url", "public_url");
        if (!row.proxyUrl) row.proxyUrl = pick(rec, "proxy_url");
        if (!row.port) row.port = pick(rec, "port", "host_port", "public_port");
        if (!row.containers.some((x) => x.name === cn.name)) {
          row.containers.push({ name: cn.name, image: cn.image, state: cn.state, status: cn.status, ports: cn.ports });
        }
        rows.set(project, row);
      }
      for (const row of rows.values()) {
        /* No port from the API: derive the published host port so
         * publicAccessUrl can build http://<host>:<port>/ instead of
         * falling back to a blank-page /apps/<stack>/ subpath. Prefer
         * the app/web container over a database sidecar. */
        if (!row.port && row.containers.length) {
          const ranked = [...row.containers].sort((a, b) => {
            const score = (x: { name: string }) =>
              (x.name === row.name ? 0 : /web|app|main|server/i.test(x.name) ? 1 : 2);
            return score(a) - score(b);
          });
          for (const cn of ranked) {
            const p = publishedPort(cn.ports);
            if (p) { row.port = p; break; }
          }
        }
        const running = row.containers.filter((x) => x.state === "running").length;
        if (row.containers.length && !reportedBusy.has(row.name)) {
          row.status = running === row.containers.length ? "running" : running ? `${running}/${row.containers.length} running` : "stopped";
        }
      }
      setStacks([...rows.values()].sort((a, b) => a.name.localeCompare(b.name)));
    } catch (e) { if (!silent) setMsg({ kind: "err", text: errText(e) }); }
    finally { loadInFlight.current = false; if (!silent) setLoading(false); }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);
  /* While any stack is installing/starting (or not access_ready),
   * refresh silently so Open App unlocks by itself when it responds. */
  const anyStarting = stacks.some((s) => !stackReady(s) && !stackStopped(s));
  useEffect(() => {
    if (demo || !anyStarting) return;
    const t = window.setInterval(() => void load(true), 3000);
    return () => window.clearInterval(t);
  }, [demo, anyStarting, load]);

  const shown = stacks.filter((s) => !query.trim()
    || `${s.name} ${s.containers.map((x) => `${x.name} ${x.image}`).join(" ")}`.toLowerCase().includes(query.trim().toLowerCase()));
  const runningTotal = stacks.reduce((n, s) => n + s.containers.filter((x) => x.state === "running").length, 0);

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: "Demo mode — sample stacks. Open App uses the public-port URL form (http://<server-IP>:<port>/), never 127.0.0.1 or /apps/<stack>/; n8n shows the Starting… wait state." }} />}
      <StatStrip items={[
        { label: "Stacks", value: String(stacks.length), sub: "Compose projects", icon: "docker" },
        { label: "Containers running", value: String(runningTotal), sub: `of ${stacks.reduce((n, s) => n + s.containers.length, 0)} containers`, icon: "package" },
        { label: "Catalog", value: "Install →", sub: "one-click apps", icon: "shop" },
        { label: "Access", value: "Public port", sub: "http://<server-IP>:<port>/", icon: "globe" },
      ]} />
      <div className="flex flex-wrap items-center gap-2">
        <SearchInput value={query} onChange={setQuery} placeholder="Search stacks…" />
        <span className="ml-auto flex flex-wrap gap-2">
          <button className={btnGhost} disabled={demo || loading} onClick={() => void load()}>{loading ? "Loading…" : "↻ Refresh"}</button>
          <button className={btnGhost} onClick={() => go("docker:catalog")}>+ Install from catalog</button>
          <button className={btnPrimary} onClick={() => setCreateOpen(true)}>+ Create stack</button>
        </span>
      </div>
      {loading ? <section className={`${card} p-8 text-center text-[14px] text-slate-500`}>Loading stacks…</section>
        : shown.length === 0 ? (
          <section className={`${card} p-8`}>
            <EmptyState icon="docker" title={query ? "No stacks match" : "No stacks yet"}
              sub={query ? `Nothing matches “${query.trim()}”.` : "Install an app from the catalog, or create a Compose stack."}
              action={<button className={btnAccent} onClick={() => go("docker:catalog")}>Browse catalog</button>} />
          </section>
        ) : (
          <div className="grid gap-4 lg:grid-cols-2">
            {shown.map((s) => {
              const publicUrl = publicAccessUrl(s.accessUrl, { port: s.port, proxyUrl: s.proxyUrl });
              const ready = stackReady(s);
              const stopped = !ready && stackStopped(s);
              return (
                <article key={s.name} className={`${card} p-5`}>
                  <div className="flex flex-wrap items-start gap-3">
                    <StockIcon slug={productIcon(s.name, "docker")} size={40} />
                    <div className="min-w-0 flex-1">
                      <h3 className="truncate text-[16px] font-extrabold tracking-tight">{s.name}</h3>
                      <div className="mt-1 flex flex-wrap gap-1.5">
                        <Badge tone={ready ? "green" : stopped ? "red" : "amber"}>● {s.status}</Badge>
                        {!ready && !stopped && <Badge tone="amber">{s.health ? `health: ${s.health}` : "waiting to respond"}</Badge>}
                        <Badge>{s.containers.length} container{s.containers.length === 1 ? "" : "s"}</Badge>
                        {s.port && <Badge>public port {s.port}</Badge>}
                      </div>
                    </div>
                    <div className="flex gap-1">
                      {(["start", "stop", "restart"] as const).map((action) => (
                        <button key={action} className={btnGhost} title={`${action} stack`} aria-label={`${action} stack ${s.name}`}
                          disabled={busy === `${s.name}-${action}`}
                          onClick={async () => {
                            const ok = await run(`${s.name}-${action}`,
                              () => apiRequest(`/api/v1/docker/stacks/${encodeURIComponent(s.name)}/${action}`, "POST", {}),
                              `Stack ${s.name} ${action} requested.`);
                            if (ok) await load();
                          }}>
                          {action === "start" ? "▶" : action === "stop" ? "■" : "↻"}
                        </button>
                      ))}
                      <button className={btnDanger} title={`delete stack ${s.name}`}
                        onClick={() => { setDeleteFor(s); setDeleteVolumes(false); }}>Delete</button>
                    </div>
                  </div>
                  {publicUrl && (
                    <div className="mt-4 rounded-xl bg-sand-50 px-3.5 py-3 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10">
                      <div className="flex flex-wrap items-center gap-2">
                        {ready ? (
                          <a className={btnAccent} href={publicUrl} target="_blank" rel="noreferrer">Open App ↗</a>
                        ) : stopped ? (
                          <button type="button" className={btnAccent} disabled aria-disabled="true"
                            title="The stack is stopped — start it first">Stopped</button>
                        ) : (
                          <button type="button" className={btnAccent} disabled aria-disabled="true"
                            title="The app is still starting — this unlocks when it responds">
                            <Spinner /> Starting… wait
                          </button>
                        )}
                        <CopyBtn text={publicUrl} label="Copy URL" />
                        <span className="min-w-0 flex-1 truncate font-mono text-[12px] text-slate-500 dark:text-slate-400" title={publicUrl}>{publicUrl}</span>
                      </div>
                      {!ready && !stopped && (
                        <p className={`mt-2 flex items-center gap-1.5 ${noteCls}`}>
                          <Spinner className="h-3 w-3" /> Waiting for the app to respond — Open App unlocks automatically.
                        </p>
                      )}
                      {stopped && <p className={`mt-2 ${noteCls}`}>Stack is stopped — press ▶ to start it, then Open App unlocks when it responds.</p>}
                      {ready && s.loginHint && <p className={`mt-2 ${noteCls}`}>First login: {s.loginHint}</p>}
                    </div>
                  )}
                  <ul className="mt-4 divide-y divide-slate-900/5 dark:divide-white/5">
                    {s.containers.map((cn) => (
                      <li key={cn.name} className="flex flex-wrap items-center gap-2 py-2 text-[13px]">
                        <StockIcon slug={productIcon(`${cn.name} ${cn.image}`, "docker")} size={22} />
                        <span className="min-w-0 flex-1">
                          <b className="block truncate">{cn.name}</b>
                          <span className="block truncate font-mono text-[11.5px] text-slate-500 dark:text-slate-400">{cn.image}{cn.ports ? ` · ${cn.ports}` : ""}</span>
                        </span>
                        <Badge tone={cn.state === "running" ? "green" : "red"}>{cn.state || "stopped"}</Badge>
                      </li>
                    ))}
                    {s.containers.length === 0 && <li className={`py-2 ${noteCls}`}>No containers reported for this stack yet.</li>}
                  </ul>
                </article>
              );
            })}
          </div>
        )}

      {deleteFor && (
        <Modal title={`Delete ${deleteFor.name}?`} sub="Stops and removes the containers and the stack files. The public URL stops working."
          onClose={() => setDeleteFor(null)}>
          <div className="space-y-3">
            <label className="flex cursor-pointer items-start gap-3 rounded-xl bg-sand-50 p-4 ring-1 ring-slate-900/[.06] dark:bg-white/[.03] dark:ring-white/10">
              <input type="radio" name="delete-volumes" className="mt-1" checked={!deleteVolumes} onChange={() => setDeleteVolumes(false)} />
              <span><b className="block text-[14px]">Keep volumes (data)</b>
                <span className={noteCls}>Delete containers only. Named volumes stay, so reinstalling the same stack brings the data back.</span></span>
            </label>
            <label className="flex cursor-pointer items-start gap-3 rounded-xl bg-red-500/[.06] p-4 ring-1 ring-red-600/25">
              <input type="radio" name="delete-volumes" className="mt-1" checked={deleteVolumes} onChange={() => setDeleteVolumes(true)} />
              <span><b className="block text-[14px] text-red-700 dark:text-red-300">Delete volumes too</b>
                <span className={noteCls}>Delete containers AND all named volumes (app data, database). This cannot be undone.</span></span>
            </label>
            <div className="flex justify-end gap-2 pt-1">
              <button className={btnGhost} onClick={() => setDeleteFor(null)}>Cancel</button>
              <button className="inline-flex items-center justify-center gap-1.5 rounded-lg bg-red-600 px-4 py-2 text-[13px] font-bold text-white transition hover:bg-red-500 disabled:opacity-50"
                disabled={busy === `del-stack-${deleteFor.name}`}
                onClick={async () => {
                  const target = deleteFor;
                  const res = await run(`del-stack-${target.name}`,
                    () => apiRequest(`/api/v1/docker/stacks/${encodeURIComponent(target.name)}/remove`, "POST", { delete_volumes: deleteVolumes }),
                    deleteVolumes ? `Stack ${target.name} and its volumes deleted.` : `Stack ${target.name} deleted — volumes kept.`);
                  if (res) { setDeleteFor(null); await load(); }
                }}>
                {busy === `del-stack-${deleteFor.name}` ? "Deleting…" : deleteVolumes ? "Delete stack + volumes" : "Delete stack"}
              </button>
            </div>
          </div>
        </Modal>
      )}
      {createOpen && (
        <Modal wide title="Create Compose stack" sub="Paste a docker-compose.yml. Safety rules: no privileged mode, no host networking."
          onClose={() => setCreateOpen(false)}>
          <form className="space-y-4" onSubmit={async (e) => {
            e.preventDefault();
            const res = await run("create-stack", () => apiRequest("/api/v1/docker/stacks", "POST", {
              name: form.name.trim(), compose_yaml: form.compose, compose: form.compose, yaml: form.compose,
            }), `Stack ${form.name.trim()} created.`);
            if (res) { setCreateOpen(false); await load(); }
          }}>
            <label className="block"><span className={labelCls}>Stack name</span>
              <input required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })}
                placeholder="my-stack" pattern="[a-zA-Z0-9][a-zA-Z0-9_-]*" className={inputCls} /></label>
            <label className="block"><span className={labelCls}>docker-compose.yml</span>
              <textarea required rows={10} value={form.compose} onChange={(e) => setForm({ ...form, compose: e.target.value })}
                className={`${inputCls} font-mono text-[12.5px]`} spellCheck={false} /></label>
            <div className="flex justify-end gap-2">
              <button type="button" className={btnGhost} onClick={() => setCreateOpen(false)}>Cancel</button>
              <button className={btnPrimary} disabled={busy === "create-stack"}>{busy === "create-stack" ? "Creating…" : "Create stack"}</button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  );
}

function DockerContainersPage({ demo }: { demo: boolean }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const [containers, setContainers] = useState<{ name: string; image: string; state: string; status: string; ports: string; managed: boolean }[]>(
    demo ? DEMO_STACKS.flatMap((s) => s.containers.map((x) => ({ ...x, managed: true }))) : []);
  const [installed, setInstalled] = useState<boolean | null>(demo ? true : null);
  const [hint, setHint] = useState("");
  const [loading, setLoading] = useState(!demo);
  const [query, setQuery] = useState("");
  const [logs, setLogs] = useState<{ name: string; text: string } | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [form, setForm] = useState({ name: "", image: "nginx:alpine", ports: "8081:80", env: "" });

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const st = (await api.docker()).data;
      setInstalled(st.installed);
      setHint(st.error || st.hint || "");
      setContainers((st.containers ?? []).map((x) => ({ name: x.name, image: x.image, state: x.state, status: x.status, ports: x.ports, managed: x.managed })));
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
    finally { setLoading(false); }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);
  const shown = containers.filter((x) => !query.trim()
    || `${x.name} ${x.image} ${x.state}`.toLowerCase().includes(query.trim().toLowerCase()));

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: "Demo mode — sample containers." }} />}
      {installed === false && (
        <section className={`${card} p-5`}>
          <h3 className="text-[15px] font-extrabold">Docker is not installed on this server</h3>
          {hint && <p className={`mt-1 ${noteCls}`}>{hint}</p>}
          <pre className={`${preCls} mt-3`}>curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-docker</pre>
          <p className={`mt-3 ${noteCls}`}>Re-running the installer is an upgrade — state, password, websites and mailboxes are preserved (with a backup).</p>
        </section>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <SearchInput value={query} onChange={setQuery} placeholder="Search containers…" />
        <span className="ml-auto flex gap-2">
          <button className={btnGhost} disabled={demo || loading} onClick={() => void load()}>{loading ? "Loading…" : "↻ Refresh"}</button>
          <button className={btnPrimary} onClick={() => setCreateOpen(true)}>+ Create container</button>
        </span>
      </div>
      <TableCard icon="docker" title="Containers" badge={<Badge tone="teal">{shown.length} of {containers.length}</Badge>}>
        <table className="w-full min-w-[860px] text-left text-[13.5px]">
          <THead cols={["Container", "Image", "State", "Ports", "Actions"]} />
          <tbody>
            {loading ? emptyRow(5, "Loading containers…")
              : shown.length ? shown.map((x) => (
                <tr key={x.name} className={rowCls}>
                  <td className={`${tdCls} font-bold`}>
                    <span className="flex items-center gap-2"><StockIcon slug={productIcon(`${x.name} ${x.image}`, "docker")} size={24} />{x.name}
                      {x.managed && <Badge tone="teal">panel</Badge>}</span>
                    <span className="mt-0.5 block text-[12px] font-normal text-slate-500 dark:text-slate-400">{x.status}</span></td>
                  <td className={`${tdCls} font-mono text-[12px]`}>{x.image}</td>
                  <td className={tdCls}><Badge tone={x.state === "running" ? "green" : "red"}>● {x.state || "stopped"}</Badge></td>
                  <td className={`${tdCls} font-mono text-[12px]`}>{x.ports || "—"}</td>
                  <td className={tdCls}><div className="flex flex-wrap gap-1.5">
                    {x.state === "running"
                      ? <button className={btnGhost} disabled={busy === x.name} onClick={async () => { if (await run(x.name, () => api.containerAction(x.name, "stop"), "Stopped.")) await load(); }}>■ Stop</button>
                      : <button className={btnGhost} disabled={busy === x.name} onClick={async () => { if (await run(x.name, () => api.containerAction(x.name, "start"), "Started.")) await load(); }}>▶ Start</button>}
                    <button className={btnGhost} disabled={busy === x.name} onClick={async () => { if (await run(x.name, () => api.containerAction(x.name, "restart"), "Restarted.")) await load(); }}>↻ Restart</button>
                    <button className={btnGhost} onClick={async () => {
                      if (demo) { setMsg(DEMO_MSG); return; }
                      try { setLogs({ name: x.name, text: (await api.containerLogs(x.name)).data?.logs || "(no logs)" }); }
                      catch (e) { setMsg({ kind: "err", text: errText(e) }); }
                    }}>Logs</button>
                    <button className={btnDanger} disabled={busy === x.name} onClick={async () => {
                      if (!window.confirm(`Remove container ${x.name}? Its writable layer is deleted (volumes stay).`)) return;
                      if (await run(x.name, () => api.containerAction(x.name, "remove"), "Removed.")) await load();
                    }}>Remove</button>
                  </div></td>
                </tr>
              )) : emptyRow(5, query ? `No container matches “${query.trim()}”.` : "No containers yet. Install from the catalog or create one.")}
          </tbody>
        </table>
      </TableCard>
      {logs && (
        <section>
          <div className="mb-2 flex items-center gap-2">
            <h3 className="text-[14px] font-extrabold">Container logs — {logs.name}</h3>
            <button className={`${btnGhost} ml-auto`} onClick={() => setLogs(null)}>Close logs</button>
          </div>
          <pre className={preCls}>{logs.text}</pre>
        </section>
      )}
      {createOpen && (
        <Modal title="Create container" sub="Single container from an image. For multi-service apps use a Compose stack."
          onClose={() => setCreateOpen(false)}>
          <form className="space-y-4" onSubmit={async (e) => {
            e.preventDefault();
            const res = await run("create-container", () => api.createContainer({
              name: form.name.trim(), image: form.image.trim(),
              ...(form.ports.trim() ? { ports: form.ports.trim() } : {}),
              ...(form.env.trim() ? { env: form.env.trim() } : {}),
            }), `Container ${form.name.trim()} created.`);
            if (res) { setCreateOpen(false); await load(); }
          }}>
            <label className="block"><span className={labelCls}>Name</span>
              <input required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="my-container" className={inputCls} /></label>
            <label className="block"><span className={labelCls}>Image</span>
              <input required value={form.image} onChange={(e) => setForm({ ...form, image: e.target.value })} placeholder="nginx:alpine" className={`${inputCls} font-mono`} /></label>
            <label className="block"><span className={labelCls}>Ports (host:container)</span>
              <input value={form.ports} onChange={(e) => setForm({ ...form, ports: e.target.value })} placeholder="8081:80" className={`${inputCls} font-mono`} /></label>
            <label className="block"><span className={labelCls}>Environment (KEY=value, one per line)</span>
              <textarea rows={3} value={form.env} onChange={(e) => setForm({ ...form, env: e.target.value })} className={`${inputCls} font-mono text-[12.5px]`} /></label>
            <div className="flex justify-end gap-2">
              <button type="button" className={btnGhost} onClick={() => setCreateOpen(false)}>Cancel</button>
              <button className={btnPrimary} disabled={busy === "create-container"}>{busy === "create-container" ? "Creating…" : "Create container"}</button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  );
}

function DockerInstallProgressPage({ demo, go }: { demo: boolean; go: (p: string) => void }) {
  const [msg, setMsg] = useState<Msg>(null);
  const [jobs, setJobs] = useState<InstallJob[]>(() => rememberedJobs());
  const [loading, setLoading] = useState(!demo);
  const [missing, setMissing] = useState(false);

  const load = useCallback(async () => {
    try {
      const list = listOf(await apiRequest("/api/v1/docker/install-jobs"), "jobs", "install_jobs")
        .map((j) => parseJob(j));
      setMissing(false);
      const merged = [...list, ...rememberedJobs().filter((r) => !list.some((j) => j.id === r.id))];
      setJobs(merged);
    } catch (e) {
      if (isMissing(e)) { setMissing(true); setJobs(rememberedJobs()); }
      else setMsg({ kind: "err", text: errText(e) });
    } finally { setLoading(false); }
  }, []);
  useEffect(() => { if (!demo) void load(); else setLoading(false); }, [demo, load]);

  /* Poll every running job each second. */
  const runningIds = jobs.filter((j) => !jobDone(j) && !jobFailed(j) && j.id && !j.id.startsWith("demo-")).map((j) => j.id).join(",");
  useEffect(() => {
    if (demo || !runningIds) return;
    let inFlight = false;
    const t = window.setInterval(async () => {
      if (inFlight) return;
      inFlight = true;
      try {
        for (const id of runningIds.split(",")) {
          try {
            const next = parseJob(await apiRequest(`/api/v1/docker/install-jobs/${encodeURIComponent(id)}`));
            setJobs((prev) => prev.map((j) => (j.id === id
              ? { ...next, log: next.log.length ? next.log : j.log,
                  passwordOnce: next.passwordOnce || j.passwordOnce,
                  username: next.username || j.username }
              : j)));
            rememberJob(next);
          } catch { /* keep polling */ }
        }
      } finally { inFlight = false; }
    }, 1000);
    return () => window.clearInterval(t);
  }, [demo, runningIds]);

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: "Demo mode — install jobs from this browser session are shown; real jobs come from the API." }} />}
      {missing && <p className={warnCls}>This backend has no install-jobs list endpoint yet (GET /docker/install-jobs) — showing installs started from this browser session. Live progress still works in the install modal.</p>}
      <div className="flex flex-wrap items-center gap-2">
        <p className={noteCls}>{loading ? "Loading install jobs…" : `${jobs.length} install job${jobs.length === 1 ? "" : "s"} · running jobs update every second.`}</p>
        <span className="ml-auto flex gap-2">
          <button className={btnGhost} disabled={demo || loading} onClick={() => { setLoading(true); void load(); }}>↻ Refresh</button>
          <button className={btnAccent} onClick={() => go("docker:catalog")}>+ Install an app</button>
        </span>
      </div>
      {jobs.length === 0 && !loading ? (
        <section className={`${card} p-8`}>
          <EmptyState icon="docker" title="No install jobs yet" sub="Install an app from the catalog and its live progress will appear here."
            action={<button className={btnAccent} onClick={() => go("docker:catalog")}>Browse catalog</button>} />
        </section>
      ) : jobs.map((job) => (
        <section key={job.id || `${job.name}-${job.createdAt}`} className={`${card} p-5`}>
          <div className="mb-3 flex flex-wrap items-center gap-3">
            <StockIcon slug={productIcon(job.app || job.name, "docker")} size={34} />
            <div className="min-w-0 flex-1">
              <h3 className="truncate text-[15px] font-extrabold tracking-tight">{job.name || job.app || "Install job"}</h3>
              <p className={noteCls}>{job.app}{job.createdAt ? ` · started ${fmtDate(job.createdAt)}` : ""}{job.id ? ` · job ${job.id.slice(0, 12)}` : ""}</p>
            </div>
            <Badge tone={jobFailed(job) ? "red" : jobDone(job) ? "green" : "amber"}>{job.status}</Badge>
          </div>
          <InstallJobView job={job} demo={demo} onBasicAuth={(u, p) => setStackBasicAuth(job.name, job.id, u, p)} />
        </section>
      ))}
    </div>
  );
}

/* ===================================================================== */
/* PHP Manager — versions, extensions, rebuild/restart, live job log.    */
/* GET /php/manager (fallback /php/versions), POST actions return a job  */
/* polled at GET /php/jobs/{id} every second.                            */
/* ===================================================================== */

interface PhpExtension { name: string; installed: boolean; enabled: boolean; status: string; description: string; category: string }
interface PhpVersion { version: string; installed: boolean; isDefault: boolean; fpm: string; extensions: PhpExtension[] }
/* rc20 demo extensions (labelled demo in the UI): name / category / what
 * it does, mirroring the ~45 the backend reports with description+category. */
const DEMO_PHP_EXTENSIONS: [string, string, string][] = [
  ["curl", "Network", "Fetch URLs and APIs over HTTP/HTTPS"],
  ["gd", "Image", "Resize, crop and create images"],
  ["imagick", "Image", "ImageMagick image processing"],
  ["intl", "International", "Localisation, dates and number formats"],
  ["mbstring", "Text", "Multibyte string handling (UTF-8)"],
  ["mysql", "Database", "MySQL / MariaDB driver (mysqli + pdo_mysql)"],
  ["pgsql", "Database", "PostgreSQL driver"],
  ["sqlite3", "Database", "SQLite file database"],
  ["redis", "Cache", "Redis cache and sessions"],
  ["memcached", "Cache", "Memcached object cache"],
  ["opcache", "Performance", "Opcode cache — much faster PHP"],
  ["apcu", "Cache", "In-memory user cache"],
  ["soap", "Network", "SOAP web services"],
  ["xml", "Text", "XML parsing (DOM, SimpleXML, XMLReader)"],
  ["zip", "Archive", "Read and write .zip files"],
  ["bz2", "Archive", "bzip2 compression"],
  ["bcmath", "Math", "Arbitrary-precision maths (money)"],
  ["gmp", "Math", "Big integers and cryptography maths"],
  ["exif", "Image", "Photo metadata (camera, GPS)"],
  ["fileinfo", "Text", "Detect real file types"],
  ["ftp", "Network", "FTP client functions"],
  ["imap", "Mail", "Read mailboxes over IMAP/POP3"],
  ["ldap", "Network", "LDAP directory access"],
  ["sockets", "Network", "Raw TCP/UDP sockets"],
  ["sodium", "Crypto", "Modern encryption (libsodium)"],
  ["tidy", "Text", "Clean and repair HTML"],
  ["xsl", "Text", "XSLT stylesheet transforms"],
  ["gettext", "International", "Translations (.po / .mo)"],
  ["calendar", "International", "Calendar conversions"],
  ["dba", "Database", "Berkeley DB / flat-file databases"],
  ["enchant", "Text", "Spell checking"],
  ["pspell", "Text", "Spell checking (aspell)"],
  ["snmp", "Network", "SNMP network monitoring"],
  ["sysvmsg", "System", "System V message queues"],
  ["shmop", "System", "Shared memory"],
  ["pcntl", "System", "Process control for CLI workers"],
  ["posix", "System", "POSIX system functions"],
  ["readline", "System", "Interactive CLI line editing"],
  ["igbinary", "Cache", "Compact binary serializer"],
  ["msgpack", "Cache", "MessagePack serializer"],
  ["xdebug", "Developer", "Debugger and profiler (dev only)"],
  ["mongodb", "Database", "MongoDB driver"],
  ["amqp", "Queue", "RabbitMQ messaging"],
  ["yaml", "Text", "YAML parsing"],
  ["uuid", "Crypto", "Generate UUIDs"],
];
const DEMO_PHP: PhpVersion[] = PHP_VERSION_OPTIONS.map((version) => {
  const installed = version === "8.3" || version === "8.4";
  return {
    version, installed, isDefault: version === "8.3",
    fpm: installed ? `php${version}-fpm` : "",
    extensions: DEMO_PHP_EXTENSIONS.map(([name, category, description], i) => {
      const extInstalled = installed && i % 5 !== 4;
      const enabled = extInstalled && i % 7 !== 6;
      return {
        name, category, description,
        installed: extInstalled, enabled,
        status: enabled ? "enabled" : extInstalled ? "disabled" : "not installed",
      };
    }),
  };
});

const parseExtensions = (raw: unknown): PhpExtension[] => {
  if (!Array.isArray(raw)) return [];
  return raw.map((x) => {
    if (typeof x === "string") return { name: x, installed: true, enabled: true, status: "enabled", description: "", category: "" };
    const r = asRec(x);
    const installed = pickBool(r, "installed") ?? /installed|enabled|active/i.test(pick(r, "status", "state"));
    const enabled = pickBool(r, "enabled", "active", "loaded") ?? installed;
    return {
      name: pick(r, "name", "extension", "id"),
      installed, enabled,
      status: pick(r, "status", "state") || (enabled ? "enabled" : installed ? "disabled" : "not installed"),
      description: pick(r, "description", "desc"),
      category: pick(r, "category", "group"),
    };
  }).filter((x) => x.name);
};
const parsePhpVersions = (raw: unknown): PhpVersion[] => {
  const root = unwrap(raw);
  const globalExts = parseExtensions(root.extensions);
  return listOf(raw, "versions", "php_versions").map((v) => {
    const own = parseExtensions(v.extensions);
    return {
      version: pick(v, "version", "php_version", "name").replace(/^php\s*/i, ""),
      installed: pickBool(v, "installed", "available") ?? /installed|active/i.test(pick(v, "status", "state")),
      isDefault: pickBool(v, "default", "is_default", "active") ?? false,
      fpm: pick(v, "fpm_service", "fpm", "service", "socket"),
      extensions: own.length ? own : globalExts,
    };
  }).filter((v) => v.version);
};

interface PhpJob { id: string; status: string; phase: string; progress: number; log: string[]; error: string }
const parsePhpJob = (raw: unknown, fallback?: PhpJob): PhpJob => {
  const r = unwrap(raw);
  const status = pick(r, "status", "state") || fallback?.status || "running";
  const done = /succeeded|success|completed|done/i.test(status);
  return {
    id: pick(r, "job_id", "id") || fallback?.id || "",
    status,
    phase: pick(r, "phase", "step", "stage") || fallback?.phase || (done ? "Done" : "Working"),
    progress: Math.min(100, Math.max(0, pickNum(r, "progress", "percent") ?? (done ? 100 : fallback?.progress ?? 10))),
    log: strList(r.log ?? r.logs ?? r.output).length ? strList(r.log ?? r.logs ?? r.output) : fallback?.log ?? [],
    error: pick(r, "error", "error_message") || fallback?.error || "",
  };
};

export function PhpManagerPage({ demo, role = "super_admin", websites = [], refresh }: {
  demo: boolean;
  /** rc20: every role gets this page. Admin installs versions/extensions
   *  and rebuilds/restarts; reseller/customer switch their own website's
   *  version and enable/disable already-installed extensions. */
  role?: PanelRole;
  websites?: Website[]; refresh?: () => Promise<void>;
}) {
  const isAdmin = role === "super_admin";
  const [msg, setMsg] = useState<Msg>(null);
  const [versions, setVersions] = useState<PhpVersion[]>(demo ? DEMO_PHP : []);
  const [loading, setLoading] = useState(!demo);
  const [missing, setMissing] = useState(false);
  const [selected, setSelected] = useState("");
  const [extQuery, setExtQuery] = useState("");
  const [extCategory, setExtCategory] = useState("all");
  const [job, setJob] = useState<PhpJob | null>(null);
  const [busy, setBusy] = useState("");
  const [siteId, setSiteId] = useState("");
  const current = versions.find((v) => v.version === selected)
    ?? versions.find((v) => v.isDefault) ?? versions.find((v) => v.installed) ?? versions[0];

  const load = useCallback(async () => {
    setLoading(true);
    try {
      let list: PhpVersion[] = [];
      try { list = parsePhpVersions(await apiRequest("/api/v1/php/manager")); setMissing(false); }
      catch (e) {
        if (!isMissing(e)) throw e;
        /* Older backend: versions list only, no manager actions. */
        list = parsePhpVersions(await apiRequest("/api/v1/php/versions"));
        setMissing(true);
      }
      setVersions(list.length ? list : DEMO_PHP);
      if (!list.length) setMsg({ kind: "err", text: "The PHP endpoint answered but reported no versions — showing the standard version list; installs may be refused." });
    } catch (e) {
      setVersions(DEMO_PHP);
      setMsg({ kind: "err", text: isMissing(e)
        ? "This backend has no PHP manager or versions endpoint yet — showing the standard version list; actions are disabled."
        : `Could not load PHP versions: ${errText(e)}` });
      if (isMissing(e)) setMissing(true);
    } finally { setLoading(false); }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);
  useEffect(() => { if (!siteId && websites.length) setSiteId(websites[0].id); }, [websites, siteId]);

  /* Poll the live job log every second. */
  useEffect(() => {
    if (!job || /succeeded|success|completed|done|failed|error/i.test(job.status)) return;
    if (demo) {
      const t = window.setInterval(() => setJob((j) => {
        if (!j) return j;
        const progress = Math.min(100, j.progress + 16);
        return { ...j, progress, status: progress >= 100 ? "succeeded" : "running",
          phase: progress >= 100 ? "Done" : j.phase,
          log: [...j.log, `[demo] ${j.phase}… ${progress}%`] };
      }), 700);
      return () => window.clearInterval(t);
    }
    if (!job.id) return;
    let stopped = false;
    const poll = async () => {
      try {
        const next = parsePhpJob(await apiRequest(`/api/v1/php/jobs/${encodeURIComponent(job.id)}`), job);
        if (stopped) return;
        setJob(next);
        if (/succeeded|success|completed|done/i.test(next.status)) {
          setMsg({ kind: "ok", text: "PHP job finished. Version and extension lists refreshed." });
          await load();
        }
      } catch (e) {
        if (!stopped && isMissing(e)) {
          setJob((j) => j && { ...j, status: "failed", phase: "No job endpoint",
            error: "Action started but this backend has no PHP job endpoint (GET /php/jobs/{id}). Refresh this page to see the result." });
        }
      }
    };
    const t = window.setInterval(() => void poll(), 1000);
    void poll();
    return () => { stopped = true; window.clearInterval(t); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [job?.id, job?.status, demo]);

  async function act(key: string, paths: [string, Rec][], label: string) {
    if (demo) {
      setJob({ id: `demo-${Date.now()}`, status: "running", phase: label, progress: 8,
        log: [`[demo] ${label} — simulated, nothing changes on a server.`], error: "" });
      return;
    }
    if (missing) { setMsg({ kind: "err", text: "PHP Manager actions need the backend endpoint (POST /php/manager/…) — this backend does not have it yet." }); return; }
    setBusy(key); setMsg(null);
    try {
      let last: unknown = null;
      for (const [path, body] of paths) {
        try {
          const res = await apiRequest(path, "POST", body);
          const started = parsePhpJob(res, { id: "", status: "running", phase: label, progress: 8, log: [`${label}…`], error: "" });
          if (!started.id && !/succeeded|success|completed|done/i.test(started.status)) {
            started.status = "succeeded"; started.progress = 100; started.phase = "Done";
            started.log = [...started.log, pick(unwrap(res), "message") || `${label} completed.`];
            setMsg({ kind: "ok", text: pick(unwrap(res), "message") || `${label} completed.` });
            await load();
          }
          setJob(started);
          return;
        } catch (e) { last = e; if (!isMissing(e)) throw e; }
      }
      throw last ?? new Error("No PHP manager endpoint answered.");
    } catch (e) {
      setMsg({ kind: "err", text: isMissing(e)
        ? `This backend has no PHP manager action endpoint yet for “${label}” — nothing was changed.`
        : `${label} failed: ${errText(e)}` });
    } finally { setBusy(""); }
  }

  const allExts = current?.extensions ?? [];
  const extCategories = [...new Set(allExts.map((x) => x.category).filter(Boolean))].sort();
  /* rc20: show ALL extensions the backend reports (~45) — search and the
   * category filter narrow the grid, nothing is silently sliced away. */
  const exts = allExts.filter((x) =>
    (extCategory === "all" || x.category === extCategory)
    && (!extQuery.trim()
      || `${x.name} ${x.description} ${x.category}`.toLowerCase().includes(extQuery.trim().toLowerCase())));

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: "Demo PHP Manager — version cards are samples and job progress is simulated." }} />}
      {!isAdmin && (
        <p className="rounded-xl bg-teal-500/[.08] px-4 py-3 text-[13px] leading-relaxed text-teal-900 ring-1 ring-teal-600/25 dark:text-teal-100">
          You can <b>switch your website&apos;s PHP version</b> (below) and
          <b> enable / disable installed extensions</b>. Installing a new PHP
          version or extension, rebuilding pools and restarting PHP-FPM are
          done by your hosting admin — ask them if a version you need is missing.
        </p>
      )}
      {missing && !demo && <p className={warnCls}>This backend reports PHP versions but has no PHP Manager actions yet (GET /php/manager) — install/extension/rebuild buttons are disabled until it lands. Per-website version switching below still works.</p>}
      <div className="flex flex-wrap items-center gap-2">
        <p className={noteCls}>{loading ? "Loading PHP versions…" : `${versions.filter((v) => v.installed).length} of ${versions.length} versions installed. Installs run as live jobs with a log.`}</p>
        <span className="ml-auto flex flex-wrap gap-2">
          <button className={btnGhost} disabled={demo || loading} onClick={() => void load()}>↻ Refresh</button>
          {isAdmin && <button className={btnGhost} disabled={busy === "rebuild" || missing}
            title={missing ? "Disabled: no PHP manager endpoint on this backend" : "Rebuild PHP-FPM pools for all websites"}
            onClick={() => void act("rebuild", [
              ["/api/v1/php/manager/rebuild", {}],
              ["/api/v1/php/rebuild", {}],
            ], "Rebuilding PHP-FPM pools")}>
            {busy === "rebuild" ? "Rebuilding…" : "↻ Rebuild pools"}</button>}
          {isAdmin && <button className={btnPrimary} disabled={busy === "restart" || missing}
            title={missing ? "Disabled: no PHP manager endpoint on this backend" : "Restart PHP-FPM services"}
            onClick={() => void act("restart", [
              ["/api/v1/php/manager/restart", {}],
              ["/api/v1/php/restart", {}],
            ], "Restarting PHP-FPM")}>
            {busy === "restart" ? "Restarting…" : "Restart PHP-FPM"}</button>}
        </span>
      </div>

      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5">
        {versions.map((v) => (
          <article key={v.version}
            className={`rounded-2xl p-4 ring-1 transition ${current?.version === v.version
              ? "bg-teal-500/[.08] ring-mint-500/50 dark:bg-[#173a3a]"
              : "bg-white ring-slate-900/[.06] hover:ring-mint-500/40 dark:bg-[#121c2e] dark:ring-white/10"}`}>
            <button type="button" className="flex w-full items-start gap-3 text-left"
              onClick={() => setSelected(v.version)} aria-pressed={current?.version === v.version}>
              <StockIcon slug="php" size={40} />
              <span className="min-w-0 flex-1">
                <span className="block text-[17px] font-extrabold tracking-tight">PHP {v.version}</span>
                <span className="mt-1 flex flex-wrap gap-1">
                  {v.installed ? <Badge tone="green">● installed</Badge> : <Badge tone="red">not installed</Badge>}
                  {v.isDefault && <Badge tone="amber">default</Badge>}
                </span>
                <span className="mt-1.5 block truncate font-mono text-[11.5px] text-slate-500 dark:text-slate-400">
                  {v.fpm || (v.installed ? `php${v.version}-fpm` : "—")}
                </span>
                <span className="block text-[12px] text-slate-500 dark:text-slate-400">
                  {v.extensions.filter((x) => x.enabled).length} extensions enabled
                </span>
              </span>
            </button>
            {!v.installed && !isAdmin && (
              <p className={`mt-3.5 rounded-lg bg-sand-100 px-3 py-2 text-center text-[12px] font-semibold text-slate-500 dark:bg-white/[.05] dark:text-slate-400`}>
                Ask your admin to install PHP {v.version}
              </p>
            )}
            {!v.installed && isAdmin && (
              <button className={`${btnAccent} mt-3.5 w-full`} disabled={busy === `install-${v.version}` || missing}
                title={missing ? "Disabled: no PHP manager endpoint on this backend" : undefined}
                onClick={() => void act(`install-${v.version}`, [
                  [`/api/v1/php/manager/versions/${encodeURIComponent(v.version)}/install`, {}],
                  ["/api/v1/php/manager/install", { version: v.version }],
                  ["/api/v1/php/install", { version: v.version }],
                ], `Installing PHP ${v.version}`)}>
                {busy === `install-${v.version}` ? "Starting…" : `Install PHP ${v.version}`}
              </button>
            )}
          </article>
        ))}
      </div>

      {job && (
        <section className={`${card} p-5`} aria-label="PHP job progress">
          <div className="mb-1.5 flex flex-wrap items-center gap-2 text-[13px] font-bold">
            <span>{/failed|error/i.test(job.status) ? "❌ PHP job failed" : /succeeded|success|completed|done/i.test(job.status) ? "🎉 PHP job finished" : "PHP job running…"}</span>
            <Badge tone={/failed|error/i.test(job.status) ? "red" : /succeeded|success|completed|done/i.test(job.status) ? "green" : "amber"}>{job.phase}</Badge>
            <span className="ml-auto tabular-nums text-slate-500 dark:text-slate-400">{Math.round(job.progress)}%</span>
            <button className={btnGhost} onClick={() => setJob(null)}>Hide log</button>
          </div>
          <div className="mb-3 h-2.5 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10" role="progressbar"
            aria-valuenow={Math.round(job.progress)} aria-valuemin={0} aria-valuemax={100} aria-label="PHP job progress">
            <div className={`h-full rounded-full transition-all duration-500 ${/failed|error/i.test(job.status) ? "bg-red-500" : "job-progress bg-mint-500"}`}
              style={{ width: `${Math.max(3, job.progress)}%` }} />
          </div>
          <JobLog lines={job.log} live={!/succeeded|success|completed|done|failed|error/i.test(job.status)} />
          {job.error && <p className={`mt-3 ${warnCls}`}>{job.error}</p>}
        </section>
      )}

      {current && (
        <section className={`${card} overflow-hidden`}>
          <div className="flex flex-wrap items-center gap-3 border-b border-slate-900/[.06] px-5 py-4 dark:border-white/10">
            <StockIcon slug="php" size={32} />
            <div className="min-w-0 flex-1">
              <h3 className="text-[15px] font-extrabold tracking-tight">Extensions — PHP {current.version}</h3>
              <p className={noteCls}>{current.installed
                ? isAdmin
                  ? "Install, enable or disable extensions for this version. Changes restart its PHP-FPM pool."
                  : "Enable or disable installed extensions for this version. New extensions are installed by your admin."
                : isAdmin
                  ? `PHP ${current.version} is not installed yet — install it above to manage extensions.`
                  : `PHP ${current.version} is not installed yet — ask your admin to install it.`}
                {" "}<b>{exts.length} of {allExts.length} extensions</b>
                {" "}· {allExts.filter((x) => x.enabled).length} enabled
                {" "}· {allExts.filter((x) => x.installed).length} installed.</p>
            </div>
            {extCategories.length > 0 && (
              <label className="sr-only" htmlFor="php-ext-category">Extension category</label>
            )}
            {extCategories.length > 0 && (
              <select id="php-ext-category" value={extCategory} aria-label="Extension category"
                onChange={(e) => setExtCategory(e.target.value)}
                className="rounded-[10px] bg-white px-3 py-2.5 text-[13px] font-semibold ring-1 ring-slate-900/10 outline-none focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:ring-white/15">
                <option value="all">All categories ({allExts.length})</option>
                {extCategories.map((cat) => (
                  <option key={cat} value={cat}>
                    {cat} ({allExts.filter((x) => x.category === cat).length})
                  </option>
                ))}
              </select>
            )}
            <SearchInput value={extQuery} onChange={setExtQuery} placeholder="Search extensions…" width="w-[200px]" />
          </div>
          <div className="p-5">
            {exts.length === 0 ? (
              <EmptyState icon="php" title="No extensions reported"
                sub={extQuery || extCategory !== "all" ? "Nothing matches that search/category." : "The API reported no extension list for this version."} />
            ) : (
              <div className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
                {exts.map((x) => (
                  <article key={x.name} className="rounded-2xl bg-sand-50 p-3.5 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10">
                    <div className="flex items-center gap-2">
                      <span className="min-w-0 flex-1 truncate font-mono text-[13.5px] font-extrabold">{x.name}</span>
                      <Badge tone={x.enabled ? "green" : x.installed ? "amber" : "slate"}>{x.status}</Badge>
                    </div>
                    {x.category && <div className="mt-1.5"><Badge tone="blue">{x.category}</Badge></div>}
                    {x.description && <p className={`mt-1 line-clamp-2 ${noteCls}`}>{x.description}</p>}
                    <div className="mt-3 flex flex-wrap gap-1.5">
                      {!x.installed && !isAdmin && (
                        <span className="text-[12px] font-semibold text-slate-400">Admin installs this</span>
                      )}
                      {!x.installed && isAdmin && (
                        <button className={btnAccent} disabled={!current.installed || missing || busy === `ext-${x.name}`}
                          title={!current.installed ? `Install PHP ${current.version} first` : missing ? "No PHP manager endpoint" : undefined}
                          onClick={() => void act(`ext-${x.name}`, [
                            [`/api/v1/php/manager/versions/${encodeURIComponent(current.version)}/extensions/${encodeURIComponent(x.name)}/install`, {}],
                            ["/api/v1/php/manager/extensions/install", { version: current.version, extension: x.name }],
                          ], `Installing ${x.name} for PHP ${current.version}`)}>
                          {busy === `ext-${x.name}` ? "Starting…" : "Install"}</button>
                      )}
                      {x.installed && !x.enabled && (
                        <button className={btnGhost} disabled={missing || busy === `ext-${x.name}`}
                          onClick={() => void act(`ext-${x.name}`, [
                            [`/api/v1/php/manager/versions/${encodeURIComponent(current.version)}/extensions/${encodeURIComponent(x.name)}/enable`, {}],
                            ["/api/v1/php/manager/extensions/enable", { version: current.version, extension: x.name }],
                          ], `Enabling ${x.name} for PHP ${current.version}`)}>Enable</button>
                      )}
                      {x.enabled && (
                        <button className={btnGhost} disabled={missing || busy === `ext-${x.name}`}
                          onClick={() => void act(`ext-${x.name}`, [
                            [`/api/v1/php/manager/versions/${encodeURIComponent(current.version)}/extensions/${encodeURIComponent(x.name)}/disable`, {}],
                            ["/api/v1/php/manager/extensions/disable", { version: current.version, extension: x.name }],
                          ], `Disabling ${x.name} for PHP ${current.version}`)}>Disable</button>
                      )}
                    </div>
                  </article>
                ))}
              </div>
            )}
          </div>
        </section>
      )}

      <UploadLimitsPanel demo={demo} role={role} websites={websites}
        currentVersion={current?.version ?? "8.3"}
        onMessage={(kind, text) => setMsg({ kind, text })} />

      {websites.length > 0 && (
        <section className={`${card} p-5`}>
          <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Switch a website&apos;s PHP version</h3>
          <p className={`mb-4 ${noteCls}`}>Applies to one website only. Test the site after switching — extensions differ per version.</p>
          <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
            e.preventDefault();
            if (!siteId || !current) return;
            if (demo) { setMsg(DEMO_MSG); return; }
            setBusy("switch"); setMsg(null);
            try {
              const res = await api.switchPhpVersion(siteId, current.version);
              setMsg({ kind: "ok", text: res.message || `PHP ${current.version} applied.` });
              await refresh?.().catch(() => undefined);
            } catch (err) { setMsg({ kind: "err", text: errText(err) }); }
            finally { setBusy(""); }
          }}>
            <label className="min-w-[240px] flex-1"><span className={labelCls}>Website</span>
              <select value={siteId} onChange={(e) => setSiteId(e.target.value)} className={inputCls}>
                {websites.map((w) => <option key={w.id} value={w.id}>{w.domain} (PHP {w.php_version || "?"})</option>)}
              </select></label>
            <label><span className={labelCls}>Version (selected card)</span>
              <input readOnly value={current ? `PHP ${current.version}${current.installed ? "" : " — not installed"}` : ""} className={inputCls} /></label>
            <button className={btnPrimary} disabled={busy === "switch" || !current?.installed}
              title={!current?.installed ? "Select an installed version card first" : undefined}>
              {busy === "switch" ? "Switching…" : "Switch PHP version"}</button>
          </form>
        </section>
      )}
    </div>
  );
}

/* ===================================================================== */
/* Websites / Domains / Databases / Applications — focused subpages      */
/* ===================================================================== */

interface CreatedSite {
  id: string; domain: string; url: string; php: string; ssl: boolean;
  sslError: string; docroot: string; message: string;
  ip?: string; appName?: string; appUrl?: string; appAdminUrl?: string;
  appRows?: { label: string; value: string; secret?: boolean; mono?: boolean }[];
  appError?: string;
}
/* Carries the Add Website result across the add -> all remount.
 * In-memory only: appRows can contain generated passwords, which must
 * never sit in sessionStorage for the next sign-in on this tab. */
let pendingCreatedSite: CreatedSite | null = null;
export function clearPendingCreatedSite(): void { pendingCreatedSite = null; }

export function WebsitesSectionPage({ section, demo, role, websites, refresh, go, goFiles }: {
  section: string; demo: boolean; role: PanelRole; websites: Website[];
  refresh: () => Promise<void>; go: (p: string) => void; goFiles: (websiteId: string) => void;
}) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const owners = useOwners(demo, role === "super_admin");
  const [query, setQuery] = useState("");
  /* rc20 Add Website: PHP 8.5, optional IP, optional one-click app. */
  const [form, setForm] = useState({
    domain: "", php_version: "8.3", owner_id: "", ssl: true, ssl_email: "",
    ip_id: "", app: "none", admin_user: "", admin_email: "", admin_password: "",
  });
  const [ipOptions, setIpOptions] = useState<IpRecord[]>([]);
  const [ipOptionsLoaded, setIpOptionsLoaded] = useState(false);
  const [phpInstalled, setPhpInstalled] = useState<string[] | null>(null);
  const [installJob, setInstallJob] = useState<CmsInstallJob | null>(null);
  const [installAppName, setInstallAppName] = useState("");
  const [installDomain, setInstallDomain] = useState("");
  /* Set when the app install failed: the website exists, the modal waits
   * for the user to read the error, then this navigates to All Sites. */
  const [pendingCreated, setPendingCreated] = useState<null | (() => void)>(null);
  const [submitting, setSubmitting] = useState(false);
  useEffect(() => {
    if (section !== "add") return;
    let alive = true;
    void fetchIpOptions(demo, role).then(({ ips }) => {
      if (!alive) return;
      setIpOptions(ips);
      setIpOptionsLoaded(true);
    });
    if (demo) {
      setPhpInstalled(["8.4", "8.3"]);
    } else {
      apiRequest("/api/v1/php/manager")
        .catch(() => apiRequest("/api/v1/php/versions"))
        .then((raw) => {
          if (!alive) return;
          const versions = listOf(raw, "versions", "php_versions")
            .filter((v) => pickBool(v, "installed", "available")
              ?? /installed|active/i.test(pick(v, "status", "state")))
            .map((v) => pick(v, "version", "php_version", "name").replace(/^php\s*/i, ""))
            .filter(Boolean);
          setPhpInstalled(versions.length ? versions : null);
        })
        .catch(() => { if (alive) setPhpInstalled(null); });
    }
    return () => { alive = false; };
  }, [section, demo, role]);
  const [sslFor, setSslFor] = useState<Website | null>(null);
  const [sslEmail, setSslEmail] = useState("");
  const [deleteFor, setDeleteFor] = useState<Website | null>(null);
  const [deleteFiles, setDeleteFiles] = useState(false);
  const [siteId, setSiteId] = useState("");
  /* rc18: after Add Website success we ALWAYS land on All Sites with the
   * new site highlighted + a success access card. An in-memory holder
   * carries the result across the add -> all remount (App keys <main>
   * by page); passwords in it never touch web storage. */
  const [created, setCreated] = useState<CreatedSite | null>(() => {
    const pending = pendingCreatedSite;
    pendingCreatedSite = null;
    return pending;
  });
  const [phpForm, setPhpForm] = useState({ version: "8.3", memory_mb: "256", upload_mb: "64", max_execution_seconds: "120", phpinfo: false });
  const site = (Array.isArray(websites) ? websites : []).find((w) => w?.id === siteId) ?? (Array.isArray(websites) ? websites[0] : undefined);
  useEffect(() => {
    if (site) setPhpForm({
      version: site.php_version || "8.3",
      memory_mb: String(site.php_memory_mb || 256), upload_mb: String(site.php_upload_mb || 64),
      max_execution_seconds: String(site.php_max_execution_seconds || 120), phpinfo: !!site.phpinfo,
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [site?.id]);
  const safeWebsites = Array.isArray(websites) ? websites.filter(Boolean) : [];
  const shown = safeWebsites.filter((w) => !query.trim()
    || `${w.domain ?? ""} ${w.kind || "primary"} ${w.status ?? ""} ${w.php_version ?? ""}`.toLowerCase().includes(query.trim().toLowerCase()))
    .sort((a, b) => (b.id === created?.id ? 1 : 0) - (a.id === created?.id ? 1 : 0));

  if (section === "add") {
    const chosenIp = ipOptions.find((ip) => ip.id === form.ip_id);
    const chosenApp = ADD_WEBSITE_APPS.find((a) => a.id === form.app) ?? ADD_WEBSITE_APPS[0];
    const phpKnown = phpInstalled !== null;
    const phpIsInstalled = !phpKnown || phpInstalled.includes(form.php_version);
    /* rc18/rc20: successful create ALWAYS lands on All Sites with the new
     * site highlighted + a success access card (app login + database
     * included when an application was installed). */
    const finishCreate = (site: NonNullable<typeof created>) => {
      pendingCreatedSite = site;
      setForm({ ...form, domain: "", admin_password: "" });
      go("websites:all");
    };
    return (
      <div className="space-y-4">
        <Banner msg={msg} />
        {demo && <Banner msg={{ kind: "err", text: "Demo mode — sample IPs/PHP versions are shown so you can see the form; creating is disabled." }} />}
        <section className={`${card} mx-auto max-w-[980px] overflow-hidden`}>
          <div className="border-b border-slate-900/[.06] bg-gradient-to-r from-teal-500/[.10] via-transparent to-amber-400/[.10] px-6 py-5 dark:border-white/10">
            <div className="flex flex-wrap items-center gap-3">
              <StockIcon slug="laptop" size={42} />
              <div className="min-w-0 flex-1">
                <h3 className="text-[17px] font-extrabold tracking-tight">Add website</h3>
                <p className={noteCls}>
                  Domain, PHP version, IP address and — if you want — a one-click
                  application, all in one go. Creates the web root, vhost, default
                  DNS zone and mail domain.
                </p>
              </div>
              <div className="flex flex-wrap gap-1.5 text-[11.5px] font-extrabold">
                <span className="rounded-full bg-white px-2.5 py-1 ring-1 ring-slate-900/10 dark:bg-white/[.06] dark:ring-white/15">1 · Domain &amp; PHP</span>
                <span className="rounded-full bg-white px-2.5 py-1 ring-1 ring-slate-900/10 dark:bg-white/[.06] dark:ring-white/15">2 · IP &amp; SSL</span>
                <span className="rounded-full bg-white px-2.5 py-1 ring-1 ring-slate-900/10 dark:bg-white/[.06] dark:ring-white/15">3 · Application</span>
              </div>
            </div>
          </div>
          <form className="grid gap-4 p-6 sm:grid-cols-2" onSubmit={async (e) => {
            e.preventDefault();
            if (submitting) return;
            setSubmitting(true);
            const domain = form.domain.trim().toLowerCase()
              .replace(/^https?:\/\//, "").replace(/[/?#].*$/, "")
              .replace(/:\d+$/, "").replace(/\.$/, "");
            if (!/^(?=.{4,253}$)([a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$/.test(domain)) {
              setMsg({ kind: "err", text: "Enter a valid domain like example.com or shop.example.com — no spaces, port or path." });
              setSubmitting(false); return;
            }
            let createdSite: typeof created = null;
            try {
              const res = await run("create", () => api.createWebsite(
                domain, form.php_version, form.owner_id || undefined, undefined,
                chosenIp ? { ip_id: chosenIp.id, ip_address: chosenIp.address } : undefined),
                `Website ${domain} created.`);
              if (!res) { setSubmitting(false); return; } // create failed: stay, error banner shows why
              const data = (res.data ?? {}) as unknown as Record<string, unknown>;
              const access = ((res as unknown as Record<string, unknown>).access ?? {}) as Record<string, unknown>;
              createdSite = {
                id: String(data.id ?? ""), domain: String(data.domain ?? domain),
                url: String(access.site_url ?? `http://${domain}`),
                php: String(data.php_version ?? form.php_version),
                ssl: false, sslError: "",
                docroot: String(access.docroot ?? data.document_root ?? `/var/www/${domain}/public_html`),
                message: String(res.message ?? `Website ${domain} created.`),
                ip: chosenIp
                  ? `${chosenIp.address} (${chosenIp.mode})`
                  : String(data.ip_address ?? data.ip ?? ""),
              };
              await refresh().catch(() => undefined);
              if (!createdSite.id && (form.ssl || chosenApp.id !== "none")) {
                createdSite.sslError = "The website was created but the server returned no site id, so SSL/app install could not continue here — check All Sites, then issue SSL / install the app from there.";
              }
              if (form.ssl && createdSite.id) {
                const email = form.ssl_email.trim() || `admin@${domain}`;
                const ssl = await run("ssl", () => api.issueSSL(createdSite!.id, email), `SSL issued for ${domain}.`);
                if (ssl) { createdSite.ssl = true; createdSite.url = `https://${domain}`; }
                else createdSite.sslError = "SSL could not be issued yet — point DNS at this server, then retry under Websites → SSL Certificates.";
                await refresh().catch(() => undefined);
              }
              /* Optional one-click application, async with live progress. */
              if (chosenApp.id !== "none" && createdSite.id) {
                setInstallAppName(chosenApp.name);
                setInstallDomain(domain);
                try {
                  const started = await startCmsInstall(chosenApp.id, {
                    website_id: createdSite.id,
                    ...(chosenApp.id === "wordpress" ? {
                      title: domain,
                      ...(form.admin_user.trim() ? { admin_user: form.admin_user.trim() } : {}),
                      admin_email: form.admin_email.trim() || form.ssl_email.trim() || `admin@${domain}`,
                      ...(form.admin_password ? { admin_password: form.admin_password } : {}),
                    } : {}),
                  }, domain, createdSite.ssl);
                  setInstallJob(started);
                  const final = await waitForCmsInstall(started, setInstallJob, domain, createdSite.ssl);
                  createdSite.appName = chosenApp.name;
                  if (cmsJobFailed(final.status) || (final.error && !cmsJobDone(final.status))) {
                    createdSite.appError = final.error
                      || `${chosenApp.name} install failed — the website was created; retry from Applications → CMS Catalog.`;
                    const siteToFinish = createdSite;
                    setPendingCreated(() => () => finishCreate(siteToFinish));
                    await refresh().catch(() => undefined);
                    setSubmitting(false); return; // modal stays open so the error/log can be read
                  }
                  const creds = final.credentials;
                  createdSite.appUrl = creds?.siteUrl || createdSite.url;
                  createdSite.appAdminUrl = creds?.adminUrl
                    || (chosenApp.id === "wordpress"
                      ? `${createdSite.url.replace(/\/$/, "")}/wp-admin` : "");
                  createdSite.appRows = cmsCredentialRows(creds);
                  setInstallJob(null);
                  await refresh().catch(() => undefined);
                } catch (err) {
                  createdSite.appName = chosenApp.name;
                  createdSite.appError = `${chosenApp.name} install failed: ${errText(err)} — the website was created; retry from Applications → CMS Catalog.`;
                  setInstallJob({
                    id: "", status: "failed", stage: "Install failed", percent: 100,
                    log: [errText(err)], credentials: null, error: createdSite.appError,
                  });
                  const siteToFinish = createdSite;
                  setPendingCreated(() => () => finishCreate(siteToFinish));
                  setSubmitting(false); return;
                }
              }
            } catch (err) {
              if (!createdSite) { setMsg({ kind: "err", text: errText(err) }); setSubmitting(false); return; }
              createdSite.sslError = createdSite.sslError || errText(err);
            }
            setSubmitting(false); if (createdSite) finishCreate(createdSite);
          }}>
            <label className="sm:col-span-2"><span className={labelCls}>Domain</span>
              <input required value={form.domain} onChange={(e) => setForm({ ...form, domain: e.target.value })}
                placeholder="example.com" className={`${inputCls} text-[15px] font-semibold`} autoFocus />
              <span className={`mt-1 block ${noteCls}`}>Point the domain&apos;s DNS A record at this server (or the IP you pick below) for SSL.</span>
            </label>
            <label><span className={labelCls}>PHP version</span>
              <select value={form.php_version} onChange={(e) => setForm({ ...form, php_version: e.target.value })} className={inputCls}>
                {PHP_VERSION_OPTIONS.map((v) => (
                  <option key={v} value={v}>
                    PHP {v}{v === "8.5" ? " (latest)" : ""}{phpKnown ? (phpInstalled.includes(v) ? " — installed" : " — not installed") : ""}
                  </option>
                ))}
              </select>
              <span className={`mt-1 block ${phpIsInstalled ? noteCls : "text-[12.5px] font-semibold leading-relaxed text-amber-700 dark:text-amber-300"}`}>
                {phpKnown
                  ? phpIsInstalled
                    ? `Installed on this server: ${phpInstalled.map((v) => `PHP ${v}`).join(", ")}.`
                    : `PHP ${form.php_version} is not installed yet — the create may be refused. Your admin installs it in PHP Manager.`
                  : "Installed versions could not be checked — PHP 8.3 is the safe default."}
              </span>
            </label>
            <OwnerSelect owners={owners} value={form.owner_id} onChange={(v) => setForm({ ...form, owner_id: v })} />
            <label className="sm:col-span-2"><span className={labelCls}>IP address (optional)</span>
              <select value={form.ip_id} onChange={(e) => setForm({ ...form, ip_id: e.target.value })} className={inputCls}>
                <option value="">Server default — main shared IP</option>
                {ipOptions.map((ip) => (
                  <option key={ip.id} value={ip.id}>
                    {ip.address} — {ip.mode}{ip.label ? ` · ${ip.label}` : ""} ({ip.family === "ipv6" ? "IPv6" : "IPv4"})
                  </option>
                ))}
              </select>
              <span className={`mt-1 block ${noteCls}`}>
                {demo
                  ? "Demo sample IPs. On a real install you pick from IPs assigned to your account."
                  : ipOptions.length
                    ? chosenIp
                      ? `${chosenIp.mode === "dedicated" ? "Dedicated IP — this site gets the address to itself." : "Shared IP — several sites/accounts use this address."}${chosenIp.rdns ? ` rDNS: ${chosenIp.rdns}.` : ""}`
                      : "Leave on Server default unless you were assigned a shared/dedicated IP (see IP Management)."
                    : ipOptionsLoaded
                      ? "No IPs are assigned to your account yet — the server default shared IP will be used. An admin can assign one in IP Management."
                      : "Loading your IP addresses…"}
              </span>
            </label>
            <label className="flex cursor-pointer items-center gap-2.5 self-start rounded-lg bg-sand-100 px-3.5 py-3 text-[13.5px] font-semibold dark:bg-white/[.05]">
              <input type="checkbox" checked={form.ssl} onChange={(e) => setForm({ ...form, ssl: e.target.checked })} className="h-4 w-4" />
              Issue free SSL (Let&apos;s Encrypt)
            </label>
            {form.ssl ? (
              <label><span className={labelCls}>SSL contact email</span>
                <input type="email" value={form.ssl_email} onChange={(e) => setForm({ ...form, ssl_email: e.target.value })}
                  placeholder="admin@example.com" className={inputCls} /></label>
            ) : <span className={`self-center ${noteCls}`}>No SSL — the site opens over http:// until you issue a certificate.</span>}

            <fieldset className="sm:col-span-2">
              <legend className={labelCls}>Application (optional) — installed automatically after the website is created</legend>
              <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3">
                {ADD_WEBSITE_APPS.map((app) => {
                  const selected = form.app === app.id;
                  return (
                    <button key={app.id} type="button" aria-pressed={selected}
                      onClick={() => setForm({ ...form, app: app.id })}
                      className={`flex items-start gap-2.5 rounded-2xl p-3.5 text-left ring-1 transition hover:-translate-y-0.5 ${
                        selected
                          ? "bg-teal-500/[.09] ring-2 ring-mint-500 dark:bg-[#173a3a]"
                          : "bg-white ring-slate-900/[.07] hover:ring-mint-500/40 dark:bg-white/[.03] dark:ring-white/10"}`}>
                      <StockIcon slug={app.id === "none" ? "page" : productIcon(app.name)} size={34} />
                      <span className="min-w-0 flex-1">
                        <b className="flex items-center gap-1.5 text-[13.5px] tracking-tight">
                          {app.name}
                          {selected && <span className="text-teal-600 dark:text-mint-400" aria-hidden>✓</span>}
                        </b>
                        <span className={`mt-0.5 block ${noteCls}`}>{app.blurb}</span>
                      </span>
                    </button>
                  );
                })}
              </div>
            </fieldset>

            {form.app === "wordpress" && (
              <div className="grid gap-3 rounded-2xl bg-sand-50 p-4 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10 sm:col-span-2 sm:grid-cols-3">
                <p className={`sm:col-span-3 ${noteCls}`}>
                  WordPress admin (optional) — leave blank and a secure admin user/password
                  is generated and shown once on the success card.
                </p>
                <label><span className={labelCls}>Admin username</span>
                  <input value={form.admin_user} autoComplete="off" placeholder="admin"
                    onChange={(e) => setForm({ ...form, admin_user: e.target.value })} className={inputCls} /></label>
                <label><span className={labelCls}>Admin email</span>
                  <input type="email" value={form.admin_email} autoComplete="off" placeholder="you@example.com"
                    onChange={(e) => setForm({ ...form, admin_email: e.target.value })} className={inputCls} /></label>
                <label><span className={labelCls}>Admin password</span>
                  <input type="password" value={form.admin_password} autoComplete="new-password" placeholder="Blank = generate"
                    onChange={(e) => setForm({ ...form, admin_password: e.target.value })} className={inputCls} /></label>
              </div>
            )}

            <div className="flex flex-wrap items-center gap-2 rounded-xl bg-sand-100 px-4 py-3 text-[12.5px] font-semibold text-slate-600 dark:bg-white/[.05] dark:text-slate-300 sm:col-span-2">
              <span>{form.domain.trim() || "your-domain.com"}</span><span aria-hidden>·</span>
              <span>PHP {form.php_version}</span><span aria-hidden>·</span>
              <span>{chosenIp ? `${chosenIp.address} (${chosenIp.mode})` : "default shared IP"}</span><span aria-hidden>·</span>
              <span>{form.ssl ? "SSL on" : "SSL off"}</span><span aria-hidden>·</span>
              <span>{chosenApp.id === "none" ? "no application" : `install ${chosenApp.name}`}</span>
            </div>
            <div className="flex flex-wrap gap-2 sm:col-span-2">
              <button className={btnPrimary} disabled={submitting || busy === "create" || busy === "ssl" || !!installJob}>
                {busy === "create" ? "Creating website…"
                  : busy === "ssl" ? "Issuing SSL…"
                  : installJob ? `Installing ${installAppName}…`
                  : chosenApp.id === "none" ? "Create website"
                  : `Create website + install ${chosenApp.name}`}
              </button>
              <button type="button" className={btnGhost} onClick={() => go("websites:all")}>Cancel</button>
            </div>
          </form>
        </section>
        {installJob && (
          <CmsInstallModal appName={installAppName} domain={installDomain} job={installJob}
            closeLabel="Go to All Sites →"
            onClose={pendingCreated ? () => {
              const finish = pendingCreated;
              setPendingCreated(null);
              setInstallJob(null);
              finish();
            } : undefined} />
        )}
      </div>
    );
  }

  if (section === "php-settings") {
    return (
      <div className="space-y-4">
        <Banner msg={msg} />
        {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <section className={`${card} p-5`}>
          <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Per-website PHP settings</h3>
          <p className={`mb-4 ${noteCls}`}>Version + PHP-FPM pool limits for one website. Saving reloads PHP-FPM. Turn phpinfo off after checking.
            {" "}All PHP versions and extensions live in <button className="font-bold text-pine-700 underline dark:text-mint-400" onClick={() => go("settings:php-manager")}>PHP Manager</button>
            {role === "super_admin" ? " (install versions/extensions there)." : " — switch version and enable/disable extensions there; your admin installs new ones."}</p>
          {websites.length === 0 ? <p className={noteCls}>No websites yet — add one first.</p> : (
            <form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3" onSubmit={async (e) => {
              e.preventDefault();
              if (!site) return;
              if (phpForm.version !== site.php_version) {
                const switched = await run("php-version", () => api.switchPhpVersion(site.id, phpForm.version),
                  `${site.domain} switched to PHP ${phpForm.version}.`);
                if (!switched) return;
              }
              const res = await run("php", () => api.phpSettings(site.id, {
                memory_mb: parseInt(phpForm.memory_mb, 10) || 256,
                upload_mb: parseInt(phpForm.upload_mb, 10) || 64,
                max_execution_seconds: parseInt(phpForm.max_execution_seconds, 10) || 120,
                phpinfo: phpForm.phpinfo,
              }), `PHP settings saved for ${site.domain}.`);
              if (res) await refresh().catch(() => undefined);
            }}>
              <label><span className={labelCls}>Website</span>
                <select value={site?.id ?? ""} onChange={(e) => setSiteId(e.target.value)} className={inputCls}>
                  {websites.map((w) => <option key={w.id} value={w.id}>{w.domain} (PHP {w.php_version || "?"})</option>)}
                </select></label>
              <label><span className={labelCls}>PHP version</span>
                <select value={phpForm.version} onChange={(e) => setPhpForm({ ...phpForm, version: e.target.value })} className={inputCls}>
                  {PHP_VERSION_OPTIONS.map((v) => <option key={v} value={v}>PHP {v}{v === "8.5" ? " (latest)" : ""}</option>)}
                </select></label>
              <label><span className={labelCls}>Memory (MB)</span>
                <input type="number" min="32" max="4096" value={phpForm.memory_mb} onChange={(e) => setPhpForm({ ...phpForm, memory_mb: e.target.value })} className={inputCls} /></label>
              <label><span className={labelCls}>Upload limit (MB)</span>
                <input type="number" min="1" max="1024" value={phpForm.upload_mb} onChange={(e) => setPhpForm({ ...phpForm, upload_mb: e.target.value })} className={inputCls} /></label>
              <label><span className={labelCls}>Max execution (sec)</span>
                <input type="number" min="5" max="3600" value={phpForm.max_execution_seconds} onChange={(e) => setPhpForm({ ...phpForm, max_execution_seconds: e.target.value })} className={inputCls} /></label>
              <label className="flex cursor-pointer items-center gap-2.5 self-end rounded-lg bg-sand-100 px-3.5 py-3 text-[13.5px] font-semibold dark:bg-white/[.05]">
                <input type="checkbox" checked={phpForm.phpinfo} onChange={(e) => setPhpForm({ ...phpForm, phpinfo: e.target.checked })} className="h-4 w-4" />
                phpinfo page
              </label>
              <div><button className={btnPrimary} disabled={busy === "php" || busy === "php-version" || !site}>
                {busy ? "Saving…" : "Save PHP settings"}</button></div>
            </form>
          )}
        </section>
      </div>
    );
  }

  /* all + ssl share the site table; ssl focuses on certificates. */
  const sslOnly = section === "ssl";
  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      {created && !sslOnly && (
        <AccessCard
          title={created.appName && !created.appError
            ? `${created.domain} — ${created.appName} installed`
            : `${created.domain} — website created`}
          icon={created.appName && !created.appError ? productIcon(created.appName) : "laptop"}
          url={created.appUrl || created.url}
          adminUrl={created.appAdminUrl || undefined}
          rows={[
            { label: "Domain", value: created.domain },
            { label: "PHP version", value: created.php ? `PHP ${created.php}` : "" },
            { label: "IP address", value: created.ip ?? "", mono: true },
            { label: "SSL", value: created.ssl ? "HTTPS active (Let's Encrypt)" : "Not issued yet" },
            { label: "Document root", value: created.docroot, mono: true },
            ...(created.appRows ?? []),
            { label: "Next step", value: created.appName && !created.appError
              ? `Open ${created.appName} above and finish its setup wizard if it asks. Default DNS + mail domain were created.`
              : "Upload files via File Manager, or install WordPress/CMS from Applications. Default DNS + mail domain were created." },
          ]}
          hint={[created.appError, created.sslError].filter(Boolean).join(" ")
            || created.message}
          onClose={() => setCreated(null)} />
      )}
      <StatStrip items={[
        { label: "Websites", value: String(safeWebsites.length), sub: `${safeWebsites.filter((w) => w.status === "active").length} active`, icon: "laptop" },
        { label: "With SSL", value: `${safeWebsites.filter((w) => w.ssl).length} / ${safeWebsites.length}`, sub: "HTTPS certificates", icon: "letsencrypt" },
        { label: "WordPress", value: String(safeWebsites.filter((w) => w.wordpress).length), sub: "WP sites", icon: "wordpress" },
        { label: "Disk used", value: `${safeWebsites.reduce((n, w) => n + (w.disk_mb || 0), 0)} MB`, sub: "all websites", icon: "data-backup" },
      ]} />
      <div className="flex flex-wrap items-center gap-2">
        <SearchInput value={query} onChange={setQuery} placeholder="Search websites…" />
        <span className="ml-auto flex gap-2">
          <button className={btnGhost} onClick={() => go("websites:wordpress")}>WordPress</button>
          <button className={btnPrimary} onClick={() => go("websites:add")}>+ Add website</button>
        </span>
      </div>
      <TableCard icon={sslOnly ? "letsencrypt" : "laptop"} title={sslOnly ? "SSL certificates" : "All sites"}
        badge={<Badge tone="teal">{shown.length} of {safeWebsites.length}</Badge>}>
        <table className="w-full min-w-[900px] text-left text-[13.5px]">
          <THead cols={sslOnly ? ["Website", "SSL", "Status", "Actions"] : ["Website", "Type", "PHP", "SSL", "Disk", "Status", "Actions"]} />
          <tbody>
            {shown.length ? shown.map((w) => (
              <tr key={w.id} className={`${rowCls} ${w.id === created?.id ? "bg-emerald-500/[.08] outline outline-1 -outline-offset-1 outline-emerald-500/40" : ""}`}>
                <td className={`${tdCls} font-bold`}>
                  <span className="flex items-center gap-2">
                    <StockIcon slug={w.wordpress ? "wordpress" : "laptop"} size={24} />
                    <span className="min-w-0">
                      <a className="hover:underline" href={`${w.ssl ? "https" : "http"}://${w.domain ?? ""}`} target="_blank" rel="noreferrer">{w.domain ?? "—"}</a>
                      {w.id === created?.id && <span className="ml-2"><Badge tone="green">New</Badge></span>}
                      {w.aliases?.length ? <span className="block truncate text-[12px] font-normal text-slate-500 dark:text-slate-400">+ {w.aliases.join(", ")}</span> : null}
                    </span>
                  </span>
                </td>
                {!sslOnly && <td className={tdCls}><Badge tone="teal">{w.kind || "primary"}</Badge></td>}
                {!sslOnly && <td className={tdCls}>PHP {w.php_version || "—"}</td>}
                <td className={tdCls}>{w.ssl ? <Badge tone="green">🔒 HTTPS</Badge> : <Badge tone="amber">No SSL</Badge>}</td>
                {!sslOnly && <td className={`${tdCls} tabular-nums`}>{w.disk_mb ? `${w.disk_mb} MB` : "—"}</td>}
                <td className={tdCls}><Badge tone={w.status === "active" ? "green" : "amber"}>{w.status ?? "unknown"}</Badge></td>
                <td className={tdCls}><div className="flex flex-wrap gap-1.5">
                  <button className={sslOnly ? btnAccent : btnGhost} onClick={() => { setSslFor(w); setSslEmail(`admin@${w.domain}`); }}>
                    {w.ssl ? "Renew SSL" : "Issue SSL"}</button>
                  {!sslOnly && <>
                    <button className={btnGhost} onClick={() => goFiles(w.id)}>Files</button>
                    <button className={btnGhost} disabled={busy === `bk-${w.id}`}
                      onClick={() => void run(`bk-${w.id}`, () => api.createBackup(w.id), `Backup created for ${w.domain}.`)}>Backup</button>
                    {w.status === "active"
                      ? <button className={btnGhost} disabled={busy === `sus-${w.id}`} onClick={async () => {
                          if (await run(`sus-${w.id}`, () => api.suspendWebsite(w.id), `${w.domain} suspended.`)) await refresh().catch(() => undefined);
                        }}>Suspend</button>
                      : <button className={btnGhost} disabled={busy === `act-${w.id}`} onClick={async () => {
                          if (await run(`act-${w.id}`, () => api.activateWebsite(w.id), `${w.domain} activated.`)) await refresh().catch(() => undefined);
                        }}>Activate</button>}
                    <button className={btnDanger} onClick={() => { setDeleteFor(w); setDeleteFiles(false); }}>Delete</button>
                  </>}
                </div></td>
              </tr>
            )) : emptyRow(sslOnly ? 4 : 7, query ? `No website matches “${query.trim()}”.` : "No websites yet. Add your first website.")}
          </tbody>
        </table>
      </TableCard>
      {sslOnly && <p className={noteCls}>Let&apos;s Encrypt needs the domain&apos;s DNS A record pointing at this server and port 80 reachable. Certificates renew automatically once issued.</p>}

      {sslFor && (
        <Modal title={`${sslFor.ssl ? "Renew" : "Issue"} SSL — ${sslFor.domain}`}
          sub="Free Let's Encrypt certificate. DNS must point at this server first." onClose={() => setSslFor(null)}>
          <form className="space-y-4" onSubmit={async (e) => {
            e.preventDefault();
            const res = await run(`ssl-${sslFor.id}`, () => api.issueSSL(sslFor.id, sslEmail.trim()), `SSL issued for ${sslFor.domain}.`);
            if (res) { setSslFor(null); await refresh().catch(() => undefined); }
          }}>
            <label className="block"><span className={labelCls}>Contact email</span>
              <input required type="email" value={sslEmail} onChange={(e) => setSslEmail(e.target.value)} className={inputCls} /></label>
            <div className="flex justify-end gap-2">
              <button type="button" className={btnGhost} onClick={() => setSslFor(null)}>Cancel</button>
              <button className={btnAccent} disabled={busy === `ssl-${sslFor.id}`}>{busy === `ssl-${sslFor.id}` ? "Issuing…" : "Issue SSL"}</button>
            </div>
          </form>
        </Modal>
      )}
      {deleteFor && (
        <Modal title={`Delete ${deleteFor.domain}?`} sub="The vhost and panel records are removed." onClose={() => setDeleteFor(null)}>
          <label className="flex cursor-pointer items-center gap-2.5 rounded-lg bg-red-500/10 px-3.5 py-3 text-[13.5px] font-semibold text-red-700 ring-1 ring-red-600/25 dark:text-red-300">
            <input type="checkbox" checked={deleteFiles} onChange={(e) => setDeleteFiles(e.target.checked)} className="h-4 w-4" />
            Also delete website files permanently
          </label>
          <div className="mt-5 flex justify-end gap-2">
            <button className={btnGhost} onClick={() => setDeleteFor(null)}>Cancel</button>
            <button className="inline-flex items-center justify-center rounded-lg bg-red-600 px-4 py-2 text-[13px] font-bold text-white hover:bg-red-500 disabled:opacity-50"
              disabled={busy === "delete"} onClick={async () => {
                if (await run("delete", () => api.deleteWebsite(deleteFor.id, deleteFiles), `${deleteFor.domain} deleted.`)) {
                  setDeleteFor(null); await refresh().catch(() => undefined);
                }
              }}>{busy === "delete" ? "Deleting…" : "Delete website"}</button>
          </div>
        </Modal>
      )}
    </div>
  );
}

export function DomainsSectionPage({ section, demo, websites, refresh, go }: {
  section: string; demo: boolean; websites: Website[]; refresh: () => Promise<void>; go: (p: string) => void;
}) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const [query, setQuery] = useState("");
  const [form, setForm] = useState({ domain: "", websiteId: "", subLabel: "", redirectTo: "https://", code: "301" });
  const primaries = websites.filter((w) => w.kind !== "redirect");
  const parent = primaries.find((w) => w.id === form.websiteId) ?? primaries[0];
  const match = (w: Website) => !query.trim() || `${w.domain} ${w.kind || "primary"}`.toLowerCase().includes(query.trim().toLowerCase());
  const all = websites.filter(match);
  const subdomains = websites.filter((w) => w.kind === "subdomain" && match(w));
  const redirects = websites.filter((w) => w.kind === "redirect" && match(w));
  const aliasRows = websites.flatMap((w) => (w.aliases ?? []).map((alias) => ({ site: w, alias })))
    .filter(({ alias }) => !query.trim() || alias.toLowerCase().includes(query.trim().toLowerCase()));

  const stats = (
    <StatStrip items={[
      { label: "Domains", value: String(websites.length), sub: `${websites.filter((w) => !w.kind || w.kind === "primary").length} primary`, icon: "globe" },
      { label: "Subdomains", value: String(websites.filter((w) => w.kind === "subdomain").length), sub: "own web roots", icon: "tree" },
      { label: "Aliases", value: String(websites.reduce((n, w) => n + (w.aliases?.length ?? 0), 0)), sub: "parked domains", icon: "link" },
      { label: "Redirects", value: String(websites.filter((w) => w.kind === "redirect").length), sub: "301 / 302", icon: "mail-forward" },
    ]} />
  );
  const searchRow = (
    <div className="flex flex-wrap items-center gap-2">
      <SearchInput value={query} onChange={setQuery} placeholder="Search domains…" />
      <span className="ml-auto"><button className={btnGhost} onClick={() => go("dns:zones")}>DNS zones →</button></span>
    </div>
  );

  if (section === "subdomains") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}{stats}
        <section className={`${card} p-5`}>
          <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Add subdomain</h3>
          <p className={`mb-4 ${noteCls}`}>Own folder + vhost under a parent website, e.g. blog.example.com.</p>
          <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
            e.preventDefault();
            if (!parent) { setMsg({ kind: "err", text: "Add a website first." }); return; }
            const res = await run("sub", () => api.createSubdomain(parent.id, form.subLabel.trim().toLowerCase()),
              `Subdomain ${form.subLabel.trim()}.${parent.domain} created.`);
            if (res) { setForm({ ...form, subLabel: "" }); await refresh().catch(() => undefined); }
          }}>
            <label className="min-w-[220px]"><span className={labelCls}>Parent website</span>
              <select value={parent?.id ?? ""} onChange={(e) => setForm({ ...form, websiteId: e.target.value })} className={inputCls}>
                {primaries.length ? primaries.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>) : <option value="">No websites</option>}
              </select></label>
            <label className="min-w-[180px]"><span className={labelCls}>Subdomain label</span>
              <input required value={form.subLabel} onChange={(e) => setForm({ ...form, subLabel: e.target.value })} placeholder="blog" className={inputCls} /></label>
            <span className="pb-2.5 font-mono text-[13px] text-slate-500">.{parent?.domain ?? "example.com"}</span>
            <button className={btnPrimary} disabled={busy === "sub" || !parent}>{busy === "sub" ? "Creating…" : "Add subdomain"}</button>
          </form>
        </section>
        {searchRow}
        <TableCard icon="tree" title="Subdomains" badge={<Badge tone="teal">{subdomains.length}</Badge>}>
          <table className="w-full min-w-[680px] text-left text-[13.5px]"><THead cols={["Subdomain", "SSL", "Status"]} />
            <tbody>{subdomains.length ? subdomains.map((w) => (
              <tr key={w.id} className={rowCls}>
                <td className={`${tdCls} font-bold`}>{w.domain}</td>
                <td className={tdCls}>{w.ssl ? <Badge tone="green">🔒 HTTPS</Badge> : <Badge tone="amber">No SSL</Badge>}</td>
                <td className={tdCls}><Badge tone={w.status === "active" ? "green" : "amber"}>{w.status ?? "unknown"}</Badge></td>
              </tr>)) : emptyRow(3, "No subdomains yet. Add one above.")}</tbody></table>
        </TableCard>
      </div>
    );
  }

  if (section === "aliases") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}{stats}
        <section className={`${card} p-5`}>
          <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Add alias (parked domain)</h3>
          <p className={`mb-4 ${noteCls}`}>The alias shows the same website under another domain name. Point its DNS here too.</p>
          <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
            e.preventDefault();
            if (!parent) { setMsg({ kind: "err", text: "Add a website first." }); return; }
            const res = await run("alias", () => api.createDomain({ domain: form.domain.trim().toLowerCase(), kind: "alias", website_id: parent.id }),
              `Alias ${form.domain.trim()} → ${parent.domain} added.`);
            if (res) { setForm({ ...form, domain: "" }); await refresh().catch(() => undefined); }
          }}>
            <label className="min-w-[240px] flex-1"><span className={labelCls}>Alias domain</span>
              <input required value={form.domain} onChange={(e) => setForm({ ...form, domain: e.target.value })} placeholder="example.net" className={inputCls} /></label>
            <label className="min-w-[220px]"><span className={labelCls}>Points to website</span>
              <select value={parent?.id ?? ""} onChange={(e) => setForm({ ...form, websiteId: e.target.value })} className={inputCls}>
                {primaries.length ? primaries.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>) : <option value="">No websites</option>}
              </select></label>
            <button className={btnPrimary} disabled={busy === "alias" || !parent}>{busy === "alias" ? "Adding…" : "Add alias"}</button>
          </form>
        </section>
        {searchRow}
        <TableCard icon="link" title="Aliases" badge={<Badge tone="teal">{aliasRows.length}</Badge>}>
          <table className="w-full min-w-[680px] text-left text-[13.5px]"><THead cols={["Alias", "Shows website", "Actions"]} />
            <tbody>{aliasRows.length ? aliasRows.map(({ site, alias }) => (
              <tr key={`${site.id}-${alias}`} className={rowCls}>
                <td className={`${tdCls} font-bold`}>{alias}</td>
                <td className={tdCls}>→ {site.domain}</td>
                <td className={tdCls}>
                  <button className={btnDanger} disabled={busy === `alias-${alias}`} onClick={async () => {
                    if (!window.confirm(`Remove alias ${alias} from ${site.domain}?`)) return;
                    if (await run(`alias-${alias}`, () => api.deleteAlias(site.id, alias), `Alias ${alias} removed.`)) await refresh().catch(() => undefined);
                  }}>Remove</button>
                </td>
              </tr>)) : emptyRow(3, "No aliases yet. Park another domain on a website above.")}</tbody></table>
        </TableCard>
      </div>
    );
  }

  if (section === "redirects") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}{stats}
        <section className={`${card} p-5`}>
          <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Add redirect</h3>
          <p className={`mb-4 ${noteCls}`}>Forward a whole domain to another URL. 301 is permanent (SEO), 302 is temporary.</p>
          <form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4" onSubmit={async (e) => {
            e.preventDefault();
            const res = await run("redirect", () => api.createDomain({
              domain: form.domain.trim().toLowerCase(), kind: "redirect",
              redirect_to: form.redirectTo.trim(), redirect_code: parseInt(form.code, 10),
            }), `Redirect ${form.domain.trim()} → ${form.redirectTo.trim()} created.`);
            if (res) { setForm({ ...form, domain: "" }); await refresh().catch(() => undefined); }
          }}>
            <label><span className={labelCls}>Domain</span>
              <input required value={form.domain} onChange={(e) => setForm({ ...form, domain: e.target.value })} placeholder="old-example.com" className={inputCls} /></label>
            <label><span className={labelCls}>Redirect to</span>
              <input required type="url" value={form.redirectTo} onChange={(e) => setForm({ ...form, redirectTo: e.target.value })} placeholder="https://example.com" className={inputCls} /></label>
            <label><span className={labelCls}>Code</span>
              <select value={form.code} onChange={(e) => setForm({ ...form, code: e.target.value })} className={inputCls}>
                <option value="301">301 permanent</option>
                <option value="302">302 temporary</option>
              </select></label>
            <div className="flex items-end"><button className={btnPrimary} disabled={busy === "redirect"}>{busy === "redirect" ? "Creating…" : "Add redirect"}</button></div>
          </form>
        </section>
        {searchRow}
        <TableCard icon="mail-forward" title="Redirects" badge={<Badge tone="teal">{redirects.length}</Badge>}>
          <table className="w-full min-w-[680px] text-left text-[13.5px]"><THead cols={["Domain", "Redirects to", "Code", "Status"]} />
            <tbody>{redirects.length ? redirects.map((w) => (
              <tr key={w.id} className={rowCls}>
                <td className={`${tdCls} font-bold`}>{w.domain}</td>
                <td className={`${tdCls} break-all font-mono text-[12.5px]`}>→ {w.redirect_to || "—"}</td>
                <td className={tdCls}><Badge tone="teal">{w.redirect_code || 301}</Badge></td>
                <td className={tdCls}><Badge tone={w.status === "active" ? "green" : "amber"}>{w.status ?? "unknown"}</Badge></td>
              </tr>)) : emptyRow(4, "No redirects yet. Add one above.")}</tbody></table>
        </TableCard>
      </div>
    );
  }

  /* all */
  return (
    <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}{stats}
      <section className={`${card} p-5`}>
        <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Add addon domain</h3>
        <p className={`mb-4 ${noteCls}`}>A separate website with its own web root. Subdomains, aliases and redirects have their own pages in the sidebar.</p>
        <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
          e.preventDefault();
          const res = await run("addon", () => api.createDomain({ domain: form.domain.trim().toLowerCase(), kind: "addon" }),
            `Addon domain ${form.domain.trim()} created.`);
          if (res) { setForm({ ...form, domain: "" }); await refresh().catch(() => undefined); }
        }}>
          <label className="min-w-[260px] flex-1"><span className={labelCls}>Domain</span>
            <input required value={form.domain} onChange={(e) => setForm({ ...form, domain: e.target.value })} placeholder="example.com" className={inputCls} /></label>
          <button className={btnPrimary} disabled={busy === "addon"}>{busy === "addon" ? "Creating…" : "Add addon domain"}</button>
          <button type="button" className={btnGhost} onClick={() => go("websites:add")}>Full website form →</button>
        </form>
      </section>
      {searchRow}
      <TableCard icon="globe" title="All domains" badge={<Badge tone="teal">{all.length} of {websites.length}</Badge>}>
        <table className="w-full min-w-[820px] text-left text-[13.5px]"><THead cols={["Domain", "Type", "Aliases / Target", "SSL", "Status"]} />
          <tbody>{all.length ? all.map((w) => (
            <tr key={w.id} className={rowCls}>
              <td className={`${tdCls} font-bold`}>{w.domain}</td>
              <td className={tdCls}><Badge tone="teal">{w.kind || "primary"}</Badge></td>
              <td className={tdCls}>{w.kind === "redirect"
                ? <span className="text-slate-500 dark:text-slate-400">→ {w.redirect_to} ({w.redirect_code})</span>
                : w.aliases?.length ? w.aliases.join(", ") : <span className="text-slate-400">—</span>}</td>
              <td className={tdCls}>{w.ssl ? <Badge tone="green">🔒 HTTPS</Badge> : <Badge tone="amber">No SSL</Badge>}</td>
              <td className={tdCls}><Badge tone={w.status === "active" ? "green" : "amber"}>{w.status ?? "unknown"}</Badge></td>
            </tr>)) : emptyRow(5, query ? `No domain matches “${query.trim()}”.` : "No domains yet. Add a website or addon domain.")}</tbody></table>
      </TableCard>
    </div>
  );
}

const ALL_PRIVILEGES = [
  "SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "INDEX", "ALTER",
  "REFERENCES", "CREATE TEMPORARY TABLES", "LOCK TABLES", "EXECUTE",
  "CREATE VIEW", "SHOW VIEW", "CREATE ROUTINE", "ALTER ROUTINE", "EVENT", "TRIGGER",
];
const dbName = (d: Resource) => fStr(d, "name", "database_name", "database") || d.id;
const dbUser = (d: Resource) => fStr(d, "username", "user");
function currentPrivileges(d: Resource): string[] {
  const raw = d.fields?.privileges ?? (d as unknown as Rec).privileges;
  const list = Array.isArray(raw) ? raw.map(String)
    : typeof raw === "string" ? raw.split(/[,]+/).map((s) => s.trim()).filter(Boolean) : [];
  const upper = list.map((p) => p.toUpperCase().replace(/_/g, " "));
  if (upper.some((p) => p.includes("ALL"))) return [...ALL_PRIVILEGES];
  return ALL_PRIVILEGES.filter((p) => upper.includes(p));
}

/** MariaDB/MySQL user names are capped at 32 chars; the auto username
 *  for a long database name must be truncated, not sent invalid. */
const autoDbUsername = (name: string): string =>
  name ? `${name.slice(0, 27).replace(/_+$/, "")}_user` : "";
export function DatabasesSectionPage({ section, demo, go }: { section: string; demo: boolean; go: (p: string) => void }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, setBusy, run } = useRunner(demo, setMsg);
  const [items, setItems] = useState<Resource[]>(demo ? demoDatabases : []);
  const [loading, setLoading] = useState(!demo);
  const [query, setQuery] = useState("");
  const [form, setForm] = useState({ name: "", username: "", password: "", charset: "utf8mb4", collation: "utf8mb4_unicode_ci" });
  const [creds, setCreds] = useState<{ name: string; username: string; password: string; charset?: string; collation?: string } | null>(null);
  const [importLimitMB, setImportLimitMB] = useState<number | undefined>(demo ? 256 : undefined);
  const [pma, setPma] = useState<{ url: string; status: string; note: string; missing: boolean } | null>(
    demo ? { url: "", status: "demo", note: "Demo mode — phpMyAdmin status comes from the server on a real install.", missing: false } : null);
  const [passwordFor, setPasswordFor] = useState<Resource | null>(null);
  const [privFor, setPrivFor] = useState<Resource | null>(null);
  const [privs, setPrivs] = useState<string[]>([]);
  const [importFor, setImportFor] = useState<Resource | null>(null);

  const load = useCallback(async () => {
    const r = await api.databases();
    setItems(asList<Resource>(r.data));
  }, []);
  const loadPma = useCallback(async () => {
    try {
      const r = unwrap(await apiRequest("/api/v1/databases/phpmyadmin"));
      setPma({
        url: pick(r, "url", "phpmyadmin_url", "login_url"),
        status: pick(r, "status", "state") || (pickBool(r, "installed", "enabled") ? "installed" : ""),
        note: pick(r, "note", "message", "hint"), missing: false,
      });
    } catch (e) {
      setPma(isMissing(e)
        ? { url: "", status: "", note: "This backend has no phpMyAdmin endpoint yet (GET /databases/phpmyadmin).", missing: true }
        : { url: "", status: "", note: `phpMyAdmin status unavailable: ${errText(e)}`, missing: false });
    }
  }, []);
  useEffect(() => {
    if (demo) return;
    load().catch((e) => setMsg({ kind: "err", text: errText(e) })).finally(() => setLoading(false));
    apiRequest("/api/v1/upload-limits")
      .then((r) => { const d = unwrap(r); const v = pickNum(d, "db_import_max_mb"); if (v) setImportLimitMB(v); })
      .catch(() => undefined);
    if (section === "phpmyadmin") void loadPma();
  }, [demo, load, loadPma, section]);

  const shown = items.filter((d) => !query.trim() || `${dbName(d)} ${dbUser(d)}`.toLowerCase().includes(query.trim().toLowerCase()));
  const stats = (
    <StatStrip items={[
      { label: "Databases", value: String(items.length), sub: "MariaDB on this server", icon: "database" },
      { label: "Database users", value: String(new Set(items.map(dbUser).filter(Boolean)).size), sub: "one per site is best", icon: "customers" },
      { label: "Host", value: "localhost", sub: "port 3306 · local only", icon: "server-stack" },
      { label: "phpMyAdmin", value: section === "phpmyadmin" ? (pma?.status || "checking…") : "Open →", sub: "browser manager", icon: "mysql" },
    ]} />
  );
  const credsBox = creds && (
    <div className="space-y-3">
      <AccessCard title={`Database ${creds.name}`} icon="database" onClose={() => setCreds(null)}
        rows={[
          { label: "Database", value: creds.name, mono: true },
          { label: "Username", value: creds.username, mono: true },
          { label: "Password", value: creds.password, secret: true },
          { label: "Host", value: "localhost", mono: true },
          { label: "Port", value: "3306", mono: true },
          ...(creds.charset ? [{ label: "Charset / collation", value: `${creds.charset} / ${creds.collation || ""}`, mono: true }] : []),
          { label: "Privileges", value: `ALL PRIVILEGES on ${creds.name}.*`, mono: true },
        ]}
        hint={creds.password ? "Use these details in your app config (e.g. wp-config.php), or open phpMyAdmin for a browser manager." : "⚠ The server did not return the generated password — use Change Password under Databases → Users & Privileges to set one you know."} />
      <button className={btnAccent} onClick={() => go("databases:phpmyadmin")}>Open phpMyAdmin →</button>
    </div>
  );
  const passwordModal = passwordFor && (
    <ChangePasswordModal demo={demo} kind="database"
      targetLabel={`${dbUser(passwordFor) || dbName(passwordFor)} · ${dbName(passwordFor)}`}
      endpoint={`/api/v1/databases/${encodeURIComponent(passwordFor.id)}/password`}
      hint="Update apps using this database user (e.g. wp-config.php) with the new password."
      rowsFor={(pw) => [
        { label: "Database", value: dbName(passwordFor), mono: true },
        { label: "Username", value: dbUser(passwordFor), mono: true },
        { label: "New password", value: pw, secret: true },
        { label: "Host", value: "localhost", mono: true },
        { label: "Port", value: "3306", mono: true },
      ]}
      onClose={() => setPasswordFor(null)}
      onDone={(text) => { setMsg({ kind: "ok", text }); void load().catch(() => undefined); }} />
  );
  const searchRow = (
    <div className="flex flex-wrap items-center gap-2">
      <SearchInput value={query} onChange={setQuery} placeholder="Search database or user…" />
      <span className="ml-auto"><button className={btnGhost} disabled={demo || loading}
        onClick={async () => { setLoading(true); await load().catch((e) => setMsg({ kind: "err", text: errText(e) })); setLoading(false); }}>↻ Refresh</button></span>
    </div>
  );

  async function openPhpMyAdmin(d?: Resource) {
    if (demo) { setMsg(DEMO_MSG); return; }
    setBusy(d ? `pma-${d.id}` : "pma"); setMsg(null);
    try {
      if (d) {
        const r = unwrap(await apiRequest(`/api/v1/databases/${encodeURIComponent(d.id)}/phpmyadmin-token`, "POST", {}));
        const url = pick(r, "url", "login_url", "token_url", "phpmyadmin_url");
        if (!url) throw new Error("The server did not return a phpMyAdmin login link. It may not be installed — check the status above.");
        if (!openExternal(url)) throw new Error("Your browser blocked the phpMyAdmin tab, or the server returned an invalid link. Allow popups for this panel and try again.");
        setMsg({ kind: "ok", text: `phpMyAdmin opened for ${dbName(d)} in a new tab (one-time login link).` });
      } else if (pma?.url) {
        if (!openExternal(pma.url)) setMsg({ kind: "err", text: "Your browser blocked the phpMyAdmin tab, or the link is invalid. Allow popups for this panel and try again." });
      }
      else { await loadPma(); setMsg({ kind: "err", text: pma?.note || "phpMyAdmin URL is not available yet — see the status above." }); }
    } catch (e) {
      setMsg({ kind: "err", text: isMissing(e)
        ? "This backend has no phpMyAdmin token endpoint yet (POST /databases/{id}/phpmyadmin-token)."
        : `Opening phpMyAdmin failed: ${errText(e)}` });
    } finally { setBusy(""); }
  }

  if (section === "phpmyadmin") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}{stats}
        <section className={`${card} flex flex-wrap items-center gap-3 p-5`}>
          <StockIcon slug="mysql" size={38} />
          <div className="min-w-0 flex-1">
            <h3 className="flex flex-wrap items-center gap-2 text-[15px] font-extrabold tracking-tight">
              phpMyAdmin {pma?.status && <Badge tone={statusTone(pma.status)}>{pma.status}</Badge>}</h3>
            <p className={noteCls}>{pma?.note || (pma?.url
              ? "Open phpMyAdmin, or use a per-database button for a one-time signed-in link."
              : "Checking whether phpMyAdmin is installed on this server…")}</p>
          </div>
          <button className={btnGhost} disabled={demo} onClick={() => void loadPma()}>↻ Check status</button>
          <button className={btnAccent} disabled={busy === "pma" || !!pma?.missing}
            title={pma?.missing ? "Disabled: this backend has no phpMyAdmin endpoint yet" : undefined}
            onClick={() => void openPhpMyAdmin()}>{busy === "pma" ? "Opening…" : "Open phpMyAdmin ↗"}</button>
        </section>
        {searchRow}
        <TableCard icon="mysql" title="Open a database in phpMyAdmin" badge={<Badge tone="teal">{shown.length} of {items.length}</Badge>}>
          <table className="w-full min-w-[680px] text-left text-[13.5px]"><THead cols={["Database", "Username", "Actions"]} />
            <tbody>{loading ? emptyRow(3, "Loading databases…")
              : shown.length ? shown.map((d) => (
                <tr key={d.id} className={rowCls}>
                  <td className={`${tdCls} font-bold`}><span className="flex items-center gap-2"><StockIcon slug="mysql" size={22} />{dbName(d)}</span></td>
                  <td className={`${tdCls} font-mono text-[12.5px]`}>{dbUser(d) || "—"}</td>
                  <td className={tdCls}>
                    <button className={btnAccent} disabled={busy === `pma-${d.id}`} onClick={() => void openPhpMyAdmin(d)}>
                      {busy === `pma-${d.id}` ? "Opening…" : "phpMyAdmin ↗"}</button>
                  </td>
                </tr>)) : emptyRow(3, "No databases yet — create one under Databases → All Databases.")}</tbody></table>
        </TableCard>
      </div>
    );
  }

  if (section === "import-export") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}{stats}{searchRow}
        <TableCard icon="import" title="Import / export SQL" badge={<Badge tone="teal">{shown.length} of {items.length}</Badge>}>
          <table className="w-full min-w-[720px] text-left text-[13.5px]"><THead cols={["Database", "Username", "Export", "Import"]} />
            <tbody>{loading ? emptyRow(4, "Loading databases…")
              : shown.length ? shown.map((d) => (
                <tr key={d.id} className={rowCls}>
                  <td className={`${tdCls} font-bold`}><span className="flex items-center gap-2"><StockIcon slug="database" size={22} />{dbName(d)}</span></td>
                  <td className={`${tdCls} font-mono text-[12.5px]`}>{dbUser(d) || "—"}</td>
                  <td className={tdCls}><div className="flex flex-wrap gap-1.5">
                    {(["sql", "gz"] as const).map((format) => (
                      <button key={format} className={btnGhost} disabled={busy === `export-${d.id}-${format}`} onClick={async () => {
                        if (demo) { setMsg({ kind: "err", text: "Demo mode — export needs the real server (mysqldump). No file was created." }); return; }
                        setBusy(`export-${d.id}-${format}`); setMsg(null);
                        try {
                          const { blob, filename } = await apiDownload(`/api/v1/databases/${encodeURIComponent(d.id)}/export?format=${format}`);
                          const a = document.createElement("a");
                          a.href = URL.createObjectURL(blob);
                          a.download = filename || `${dbName(d)}-export.${format === "gz" ? "sql.gz" : "sql"}`;
                          document.body.appendChild(a); a.click(); a.remove();
                          URL.revokeObjectURL(a.href);
                          setMsg({ kind: "ok", text: `Export downloaded: ${a.download}` });
                        } catch (e) {
                          setMsg({ kind: "err", text: `Export failed: ${errText(e)}` });
                        } finally { setBusy(""); }
                      }}>{busy === `export-${d.id}-${format}` ? "Exporting…" : format === "gz" ? "Export .sql.gz ⤓" : "Export .sql ⤓"}</button>
                    ))}
                  </div></td>
                  <td className={tdCls}><button className={btnGhost} onClick={() => setImportFor(d)}>Import .sql / .sql.gz ⤒</button></td>
                </tr>)) : emptyRow(4, "No databases yet — create one under Databases → All Databases.")}</tbody></table>
        </TableCard>
        <p className={noteCls}>Export before importing over a live database — import replaces tables contained in the dump.
          Import accepts .sql and .sql.gz{importLimitMB ? <> up to <b>{importLimitMB} MiB</b> (admins can raise it under PHP Manager → Upload limits)</> : null}.
          Large dumps may take a while; keep this page open and watch the progress bar.</p>
        {importFor && (
          <DatabaseImportModal demo={demo} dbName={dbName(importFor)}
            endpoint={`/api/v1/databases/${encodeURIComponent(importFor.id)}/import`}
            limitMB={importLimitMB}
            onClose={() => setImportFor(null)}
            onDone={(text) => { setMsg({ kind: "ok", text }); void load().catch(() => undefined); }} />
        )}
      </div>
    );
  }

  if (section === "users") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}{stats}{credsBox}{searchRow}
        <TableCard icon="customers" title="Database users & privileges" badge={<Badge tone="teal">{shown.length} of {items.length}</Badge>}>
          <table className="w-full min-w-[820px] text-left text-[13.5px]"><THead cols={["Username", "Database", "Host", "Privileges", "Actions"]} />
            <tbody>{loading ? emptyRow(5, "Loading database users…")
              : shown.length ? shown.map((d) => {
                const priv = currentPrivileges(d);
                return (
                  <tr key={d.id} className={rowCls}>
                    <td className={`${tdCls} font-mono text-[12.5px] font-bold`}>{dbUser(d) || "—"}</td>
                    <td className={tdCls}>{dbName(d)}</td>
                    <td className={tdCls}>{fStr(d, "host") || "localhost"}</td>
                    <td className={tdCls}>{priv.length
                      ? <Badge tone={priv.length === ALL_PRIVILEGES.length ? "green" : "amber"}>{priv.length === ALL_PRIVILEGES.length ? "ALL" : `${priv.length} privileges`}</Badge>
                      : <span className="text-slate-400">not reported</span>}</td>
                    <td className={tdCls}><div className="flex flex-wrap gap-1.5">
                      <button className={btnGhost} onClick={() => setPasswordFor(d)}>Change Password</button>
                      <button className={btnGhost} onClick={() => { setPrivFor(d); setPrivs(currentPrivileges(d)); }}>Privileges</button>
                    </div></td>
                  </tr>
                );
              }) : emptyRow(5, "No database users yet — create a database first.")}</tbody></table>
        </TableCard>
        {passwordModal}
        {privFor && (
          <Modal wide title={`Privileges — ${dbUser(privFor)} on ${dbName(privFor)}`}
            sub="Grant only what the app needs. Most CMS installs need ALL on their own database."
            onClose={() => setPrivFor(null)}>
            <form className="space-y-4" onSubmit={async (e) => {
              e.preventDefault();
              const res = await run("privileges", async () => {
                try {
                  return await apiRequest(`/api/v1/databases/${encodeURIComponent(privFor.id)}/privileges`, "PATCH", { privileges: privs });
                } catch (err) {
                  if (!(err instanceof ApiError) || ![400, 422].includes(err.status)) throw err;
                  return apiRequest(`/api/v1/databases/${encodeURIComponent(privFor.id)}/privileges`, "PATCH", { privileges: privs.join(",") });
                }
              }, `Privileges updated for ${dbUser(privFor)}.`);
              if (res) { setPrivFor(null); await load().catch(() => undefined); }
            }}>
              <div className="flex flex-wrap gap-2">
                <button type="button" className={btnGhost} onClick={() => setPrivs([...ALL_PRIVILEGES])}>Select ALL</button>
                <button type="button" className={btnGhost} onClick={() => setPrivs([])}>Clear</button>
                <span className={noteCls}>{privs.length} of {ALL_PRIVILEGES.length} selected</span>
              </div>
              <div className="grid gap-1.5 sm:grid-cols-2 lg:grid-cols-3">
                {ALL_PRIVILEGES.map((p) => (
                  <label key={p} className="flex cursor-pointer items-center gap-2 rounded-lg bg-sand-100 px-3 py-2 font-mono text-[12px] font-semibold dark:bg-white/[.05]">
                    <input type="checkbox" checked={privs.includes(p)} className="h-4 w-4"
                      onChange={(e) => setPrivs(e.target.checked ? [...privs, p] : privs.filter((x) => x !== p))} />
                    {p}
                  </label>
                ))}
              </div>
              <div className="flex justify-end gap-2">
                <button type="button" className={btnGhost} onClick={() => setPrivFor(null)}>Cancel</button>
                <button className={btnPrimary} disabled={busy === "privileges"}>{busy === "privileges" ? "Saving…" : "Save privileges"}</button>
              </div>
            </form>
          </Modal>
        )}
      </div>
    );
  }

  /* all */
  return (
    <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}{stats}
      <section className={`${card} p-5`}>
        <CreateHeader icon="database" title="Create database"
          sub="A MariaDB database + its own user on this server. Leave the password blank to generate a strong one — shown only once, never stored in plain text."
          context={[
            { label: "Databases", value: String(items.length), sub: "MariaDB", icon: "database" },
            { label: "Host", value: "localhost", sub: "port 3306", icon: "server-stack" },
            { label: "Charset", value: form.charset, sub: form.collation, icon: "mysql" },
            { label: "Privileges", value: "ALL", sub: "on this database only", icon: "shield" },
          ]} />
        <form className="space-y-4" onSubmit={async (e) => {
          e.preventDefault();
          if (demo) { setMsg(DEMO_MSG); return; }
          const name = form.name.trim().toLowerCase();
          const username = (form.username.trim() || autoDbUsername(name)).toLowerCase();
          if (!/^[a-z][a-z0-9_]{2,63}$/.test(name)) { setMsg({ kind: "err", text: "Database name: lowercase letters/numbers/underscore, start with a letter, 3–64 chars (e.g. myapp_db)." }); return; }
          if (!/^[a-z][a-z0-9_]{2,31}$/.test(username)) { setMsg({ kind: "err", text: "Username: lowercase letters/numbers/underscore, start with a letter, 3–32 chars (MariaDB limit)." }); return; }
          if (form.password && form.password.length < 8) { setMsg({ kind: "err", text: "Database password must be at least 8 characters — or leave it blank to generate one." }); return; }
          setBusy("create"); setMsg(null); setCreds(null);
          try {
            const res = asRec(await apiRequest("/api/v1/databases", "POST", {
              name, username, charset: form.charset, collation: form.collation, host: "localhost",
              ...(form.password ? { password: form.password } : {}),
            }));
            const f = asRec(asRec(res.data).fields);
            const cred = asRec(res.credentials);
            setCreds({
              name: pick(cred, "database", "name") || pick(f, "name", "database_name") || name,
              username: pick(cred, "username", "user") || pick(f, "username", "user") || username,
              password: pick(cred, "password", "password_once") || pick(res, "password_once", "password") || pick(asRec(asRec(res.data).credentials), "password", "password_once") || form.password,
              charset: pick(cred, "charset") || form.charset,
              collation: pick(cred, "collation") || form.collation,
            });
            setMsg({ kind: "ok", text: pick(res, "message") || "Database created. Save the credentials — the password is shown only once." });
            setForm({ ...form, name: "", username: "", password: "" });
            await load().catch(() => undefined);
          } catch (err) { setMsg({ kind: "err", text: errText(err) }); }
          finally { setBusy(""); }
        }}>
          <div className="grid gap-3 sm:grid-cols-2">
            <label><span className={labelCls}>Database name</span>
              <input required maxLength={64} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value.toLowerCase().replace(/[^a-z0-9_]/g, "") })} placeholder="myapp_db" className={`${inputCls} font-mono`} />
              <span className={`mt-1.5 block ${noteCls}`}>
                {form.name.trim()
                  ? <>Will be created as <b className="font-mono">{form.name.trim().toLowerCase()}</b> · prefix preview: <b className="font-mono">{form.name.trim().toLowerCase().split("_")[0]}_</b>…</>
                  : "Lowercase, start with a letter — e.g. shop_db, blog_db."}
              </span></label>
            <label><span className={labelCls}>Database username</span>
              <input maxLength={32} value={form.username} onChange={(e) => setForm({ ...form, username: e.target.value.toLowerCase().replace(/[^a-z0-9_]/g, "") })} placeholder={form.name.trim() ? autoDbUsername(form.name.trim().toLowerCase()) : "myapp_user"} className={`${inputCls} font-mono`} />
              <span className={`mt-1.5 block ${noteCls}`}>Blank = <b className="font-mono">{form.name.trim() ? autoDbUsername(form.name.trim().toLowerCase()) : "<database>_user"}</b>. One user per app is safest.</span></label>
          </div>
          <div className="grid gap-4 lg:grid-cols-2">
            <PasswordField label="Password" value={form.password} minLength={8}
              onChange={(v) => setForm({ ...form, password: v })} />
            <div className="grid gap-3 sm:grid-cols-2">
              <label><span className={labelCls}>Charset</span>
                <select value={form.charset} className={inputCls} onChange={(e) => {
                  const charset = e.target.value;
                  const collation = { utf8mb4: "utf8mb4_unicode_ci", utf8: "utf8_general_ci", latin1: "latin1_swedish_ci", ascii: "ascii_general_ci" }[charset] || "utf8mb4_unicode_ci";
                  setForm({ ...form, charset, collation });
                }}>
                  <option value="utf8mb4">utf8mb4 (recommended)</option>
                  <option value="utf8">utf8</option>
                  <option value="latin1">latin1</option>
                  <option value="ascii">ascii</option>
                </select></label>
              <label><span className={labelCls}>Collation</span>
                <select value={form.collation} className={inputCls}
                  onChange={(e) => setForm({ ...form, collation: e.target.value })}>
                  {({
                    utf8mb4: ["utf8mb4_unicode_ci", "utf8mb4_general_ci", "utf8mb4_bin"],
                    utf8: ["utf8_general_ci", "utf8_unicode_ci", "utf8_bin"],
                    latin1: ["latin1_swedish_ci", "latin1_general_ci", "latin1_bin"],
                    ascii: ["ascii_general_ci", "ascii_bin"],
                  } as Record<string, string[]>)[form.charset].map((c) => (
                    <option key={c} value={c}>{c}</option>
                  ))}
                </select></label>
              <label><span className={labelCls}>Host</span>
                <input readOnly value="localhost" className={`${inputCls} font-mono`} /></label>
              <label><span className={labelCls}>Privileges</span>
                <input readOnly value="ALL on this database" className={inputCls} /></label>
            </div>
          </div>
          <SummaryStrip items={[
            { label: "Database", value: form.name.trim().toLowerCase() || "…" },
            { label: "User", value: (form.username.trim() || (form.name.trim() ? autoDbUsername(form.name.trim().toLowerCase()) : "…")).toLowerCase() },
            { label: "Host", value: "localhost:3306" },
            { label: "Charset", value: `${form.charset} / ${form.collation}` },
            { label: "Password", value: form.password ? "set by you" : "generated, shown once" },
          ]} />
          <div className="flex justify-end">
            <button className={btnPrimary} disabled={busy === "create"}>{busy === "create" ? "Creating…" : "Create database"}</button>
          </div>
        </form>
        {creds && <div className="mt-5">{credsBox}</div>}
      </section>
      {searchRow}
      <TableCard icon="database" title="All databases" badge={<Badge tone="teal">{shown.length} of {items.length}</Badge>}>
        <table className="w-full min-w-[820px] text-left text-[13.5px]"><THead cols={["Database", "Username", "Host", "Created", "Actions"]} />
          <tbody>{loading ? emptyRow(5, "Loading databases…")
            : shown.length ? shown.map((d) => (
              <tr key={d.id} className={rowCls}>
                <td className={`${tdCls} font-bold`}><span className="flex items-center gap-2"><StockIcon slug="mysql" size={22} />{dbName(d)}</span></td>
                <td className={`${tdCls} font-mono text-[12.5px]`}>{dbUser(d) || "—"}</td>
                <td className={tdCls}>{fStr(d, "host") || "localhost"}</td>
                <td className={tdCls}>{fmtDate(d.created_at || fStr(d, "created_at"))}</td>
                <td className={tdCls}><div className="flex flex-wrap gap-1.5">
                  <button className={btnGhost} onClick={() => go("databases:phpmyadmin")}>phpMyAdmin</button>
                  <button className={btnGhost} onClick={() => setPasswordFor(d)}>Change Password</button>
                  <button className={btnGhost} onClick={() => go("databases:import-export")}>Export / Import</button>
                  <button className={btnGhost} onClick={() => go("databases:users")}>Users</button>
                  <button className={btnDanger} disabled={busy === `del-${d.id}`} onClick={async () => {
                    if (!window.confirm(`Delete database ${dbName(d)} and all its data? This cannot be undone.`)) return;
                    if (await run(`del-${d.id}`, () => api.deleteDatabase(d.id), `Database ${dbName(d)} deleted.`)) await load().catch(() => undefined);
                  }}>Delete</button>
                </div></td>
              </tr>)) : emptyRow(5, query ? `No database matches “${query.trim()}”.` : "No databases yet. Create your first one above.")}</tbody></table>
      </TableCard>
      {passwordModal}
    </div>
  );
}

export function ApplicationsSectionPage({ section, demo, websites, refresh, go, heading = "Applications" }: {
  section: string; demo: boolean; websites: Website[]; refresh: () => Promise<void>;
  go?: (p: string) => void; heading?: string;
}) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, setBusy, run } = useRunner(demo, setMsg);
  const [catalog, setCatalog] = useState<{ id: string; name: string; category: string; description: string; status: string; needs_database: boolean }[]>(demo ? demoCatalog : []);
  const [installed, setInstalled] = useState<Resource[]>([]);
  const [loading, setLoading] = useState(!demo);
  const [query, setQuery] = useState("");
  const [websiteId, setWebsiteId] = useState("");
  const [result, setResult] = useState<{ appName: string; siteUrl: string; adminUrl: string; rows: { label: string; value: string; secret?: boolean; mono?: boolean }[] } | null>(null);
  /* rc20 async CMS install progress modal */
  const [installJob, setInstallJob] = useState<CmsInstallJob | null>(null);
  const [installAppName, setInstallAppName] = useState("");
  const [installDomain, setInstallDomain] = useState("");
  const [installModalOpen, setInstallModalOpen] = useState(false);
  const [deleteFor, setDeleteFor] = useState<Resource | null>(null);
  const [deleteDb, setDeleteDb] = useState(false);

  const load = useCallback(async () => {
    const [cat, inst] = await Promise.allSettled([api.marketplace(), api.installedApps()]);
    if (cat.status === "fulfilled") setCatalog(Array.isArray(cat.value.data) ? cat.value.data.filter(Boolean) : []);
    if (inst.status === "fulfilled") setInstalled(Array.isArray(inst.value.data) ? inst.value.data.filter(Boolean) : []);
    const failed = [cat, inst].find((r) => r.status === "rejected") as PromiseRejectedResult | undefined;
    if (failed) setMsg({ kind: "err", text: errText(failed.reason) });
  }, []);
  useEffect(() => {
    if (demo) return;
    load().finally(() => setLoading(false));
  }, [demo, load]);
  useEffect(() => { if (!websiteId && websites.length) setWebsiteId(websites[0].id); }, [websites, websiteId]);

  const shownApps = catalog.filter((a) => (section !== "wordpress" || a.id === "wordpress" || /wordpress/i.test(a.name)) && (!query.trim()
    || `${a.name} ${a.category} ${a.description}`.toLowerCase().includes(query.trim().toLowerCase())));
  const stats = (
    <StatStrip items={[
      { label: "Apps in catalog", value: String(catalog.length), sub: `${catalog.filter((a) => a.status === "ready").length} one-click ready`, icon: "shop" },
      { label: "Categories", value: String(new Set(catalog.map((a) => a.category)).size), sub: [...new Set(catalog.map((a) => a.category))].join(" · ") || "—", icon: "card-index" },
      { label: "Installed", value: String(installed.length), sub: "on your websites", icon: "package" },
      { label: "Websites", value: String(websites.length), sub: "ready to install into", icon: "laptop" },
    ]} />
  );

  if (section === "installed") {
    const shown = installed.filter((a) => !query.trim()
      || `${fStr(a, "app_name", "app")} ${fStr(a, "domain")}`.toLowerCase().includes(query.trim().toLowerCase()));
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}{stats}
        <div className="flex flex-wrap items-center gap-2">
          <SearchInput value={query} onChange={setQuery} placeholder="Search installed apps…" />
          <span className="ml-auto"><button className={btnGhost} disabled={demo || loading}
            onClick={async () => { setLoading(true); await load(); setLoading(false); }}>↻ Refresh</button></span>
        </div>
        <TableCard icon="package" title="Installed apps" badge={<Badge tone="teal">{shown.length} of {installed.length}</Badge>}>
          <table className="w-full min-w-[820px] text-left text-[13.5px]"><THead cols={["App", "Website", "Database", "Status", "Installed", "Open"]} />
            <tbody>{loading ? emptyRow(6, "Loading installed apps…")
              : shown.length ? shown.map((a) => {
                const appName = fStr(a, "app_name") || fStr(a, "app");
                const domain = fStr(a, "domain");
                /* rc19 CMS link audit: absolute URLs on the site domain
                 * only — relative/loopback//apps/<slug>/ values from the
                 * API are sanitised, scheme follows the site's SSL, and
                 * WordPress gets its /wp-admin link even when the API
                 * omitted admin_url. */
                const scheme = (fBool(a, "ssl") || /active|issued|enabled/i.test(fStr(a, "ssl_status")))
                  ? "https" as const : "http" as const;
                const siteUrl = domain || fStr(a, "site_url") || fStr(a, "url")
                  ? absoluteSiteUrl(fStr(a, "site_url") || fStr(a, "url"), domain, scheme) : "";
                const adminRaw = fStr(a, "wp_admin_url") || fStr(a, "admin_url");
                const adminUrl = adminRaw
                  ? absoluteSiteUrl(adminRaw, domain, scheme)
                  : (/wordpress/i.test(appName) && siteUrl ? `${siteUrl.replace(/\/$/, "")}/wp-admin` : "");
                return (
                  <tr key={a.id} className={rowCls}>
                    <td className={`${tdCls} font-bold`}>
                      <span className="flex items-center gap-2"><StockIcon slug={productIcon(appName)} size={24} />{appName || "—"}</span></td>
                    <td className={tdCls}>{domain || "—"}</td>
                    <td className={`${tdCls} font-mono text-[12.5px]`}>{fStr(a, "database") || "—"}</td>
                    <td className={tdCls}><Badge tone={statusTone(fStr(a, "status") || "installed")}>{fStr(a, "status") || "installed"}</Badge></td>
                    <td className={tdCls}>{fStr(a, "installed_at") ? fmtDate(fStr(a, "installed_at")) : "—"}</td>
                    <td className={tdCls}><div className="flex flex-wrap gap-1.5">
                      {siteUrl && <a className={btnGhost} href={siteUrl} target="_blank" rel="noreferrer">Open site ↗</a>}
                      {adminUrl && <a className={btnGhost} href={adminUrl} target="_blank" rel="noreferrer">Admin ↗</a>}
                      <button className={btnDanger} onClick={() => { setDeleteFor(a); setDeleteDb(false); }}>Delete</button>
                    </div></td>
                  </tr>
                );
              }) : emptyRow(6, query ? `No installed app matches “${query.trim()}”.` : demo ? "No installed apps in demo mode." : "Nothing installed yet — pick an app from the Catalog.")}</tbody></table>
        </TableCard>
        {deleteFor && (
          <Modal title={`Delete ${fStr(deleteFor, "app_name") || fStr(deleteFor, "app")}?`}
            sub={`This removes the app files from ${fStr(deleteFor, "domain")}. The website itself stays.`}
            onClose={() => setDeleteFor(null)}>
            <div className="space-y-3">
              <label className="flex cursor-pointer items-start gap-3 rounded-xl bg-sand-50 p-4 ring-1 ring-slate-900/[.06] dark:bg-white/[.03] dark:ring-white/10">
                <input type="radio" name="delete-db" className="mt-1" checked={!deleteDb} onChange={() => setDeleteDb(false)} />
                <span><b className="block text-[14px]">Keep database</b>
                  <span className={noteCls}>Delete app files only. Database {fStr(deleteFor, "database") || "(none)"} and its user stay — you can reinstall or export later.</span></span>
              </label>
              <label className="flex cursor-pointer items-start gap-3 rounded-xl bg-red-500/[.06] p-4 ring-1 ring-red-600/25">
                <input type="radio" name="delete-db" className="mt-1" checked={deleteDb} onChange={() => setDeleteDb(true)} />
                <span><b className="block text-[14px] text-red-700 dark:text-red-300">Delete database too</b>
                  <span className={noteCls}>Delete app files AND drop database {fStr(deleteFor, "database") || "(none)"} with its user. This cannot be undone.</span></span>
              </label>
              <div className="flex justify-end gap-2 pt-1">
                <button className={btnGhost} onClick={() => setDeleteFor(null)}>Cancel</button>
                <button className="inline-flex items-center justify-center gap-1.5 rounded-lg bg-red-600 px-4 py-2 text-[13px] font-bold text-white transition hover:bg-red-500 disabled:opacity-50"
                  disabled={busy === `del-app-${deleteFor.id}`}
                  onClick={async () => {
                    const target = deleteFor;
                    const res = await run(`del-app-${target.id}`,
                      () => apiRequest(`/api/v1/marketplace/installed/${encodeURIComponent(target.id)}`, "DELETE", { delete_database: deleteDb }),
                      deleteDb ? "App and database deleted." : "App deleted — database kept.");
                    if (res) { setDeleteFor(null); await load(); await refresh().catch(() => undefined); }
                  }}>
                  {busy === `del-app-${deleteFor.id}` ? "Deleting…" : deleteDb ? "Delete app + database" : "Delete app"}
                </button>
              </div>
            </div>
          </Modal>
        )}
      </div>
    );
  }

  /* CMS catalog (rc13: installs live only under Applications) */
  return (
    <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}{stats}
      <section className={`${card} flex flex-wrap items-end gap-3 p-5`}>
        <label className="min-w-[260px] flex-1"><span className={labelCls}>Install into website</span>
          <select value={websiteId} onChange={(e) => setWebsiteId(e.target.value)} className={inputCls}>
            {websites.length ? websites.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>)
              : <option value="">No websites yet — add one first</option>}
          </select></label>
        <SearchInput value={query} onChange={setQuery} placeholder={`Search ${heading.toLowerCase()}…`} />
      </section>
      {result && (
        <div className="space-y-2">
          <AccessCard title={`${result.appName} installed`} icon={productIcon(result.appName)}
            url={result.siteUrl || undefined} adminUrl={result.adminUrl || undefined}
            rows={result.rows} onClose={() => setResult(null)}
            hint="Finish the app setup wizard immediately if it asks — whoever completes it first owns the admin account." />
          {go && <button className={btnPrimary} onClick={() => go("applications:installed")}>View Installed Apps →</button>}
        </div>
      )}
      {installJob && installModalOpen && (
        <CmsInstallModal appName={installAppName} domain={installDomain} job={installJob}
          onClose={() => setInstallModalOpen(false)} />
      )}
      {loading ? <section className={`${card} p-8 text-center text-[14px] text-slate-500`}>Loading catalog…</section>
        : shownApps.length === 0 ? (
          <section className={`${card} p-8`}>
            <EmptyState icon="shop" title="No apps match" sub={query ? `Nothing matches “${query.trim()}”.` : "The catalog is empty on this backend."}
              action={query ? <button className={btnGhost} onClick={() => setQuery("")}>Clear search</button> : undefined} />
          </section>
        ) : (
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
            {shownApps.map((app) => (
              <article key={app.id} className={`${card} flex flex-col p-4 transition hover:-translate-y-0.5`}>
                <div className="flex items-start gap-3">
                  <StockIcon slug={productIcon(app.name)} size={40} />
                  <div className="min-w-0 flex-1">
                    <h3 className="truncate text-[14.5px] font-extrabold tracking-tight">{app.name}</h3>
                    <div className="mt-0.5 flex flex-wrap gap-1">
                      {app.category && <Badge tone="teal">{app.category}</Badge>}
                      {app.needs_database && <Badge>database</Badge>}
                      <Badge tone={app.status === "ready" ? "green" : "amber"}>{app.status === "ready" ? "One-click" : app.status}</Badge>
                    </div>
                  </div>
                </div>
                <p className={`mt-2.5 flex-1 ${noteCls}`}>{app.description || "One-click install into your website."}</p>
                <button className={`${btnAccent} mt-3.5 w-full`} disabled={busy === app.id || !websiteId || app.status !== "ready"}
                  title={!websiteId ? "Add a website first" : app.status !== "ready" ? "Not one-click ready yet" : undefined}
                  onClick={async () => {
                    const site = websites.find((w) => w.id === websiteId);
                    if (!window.confirm(`Install ${app.name} into ${site?.domain ?? "the selected website"}? Existing files there may be overwritten.`)) return;
                    if (demo) { setMsg(DEMO_MSG); return; }
                    /* rc20 async install: POST {async:true} -> 202 {job_id},
                     * live progress modal polling install-jobs, then the
                     * stylish access card. Older sync backends still work
                     * (startCmsInstall returns a finished job). */
                    setBusy(app.id); setMsg(null); setResult(null);
                    setInstallAppName(app.name);
                    setInstallDomain(site?.domain ?? "");
                    setInstallModalOpen(true);
                    setInstallJob({
                      id: "", status: "running", stage: "Starting install", percent: 3,
                      log: [`Starting ${app.name} install into ${site?.domain ?? "your website"}…`],
                      credentials: null, error: "",
                    });
                    try {
                      const started = await startCmsInstall(app.id,
                        { website_id: websiteId }, site?.domain ?? "", !!site?.ssl);
                      setInstallJob(started);
                      const final = await waitForCmsInstall(started, setInstallJob,
                        site?.domain ?? "", !!site?.ssl);
                      if (cmsJobFailed(final.status) || (final.error && !cmsJobDone(final.status))) {
                        setMsg({ kind: "err", text: final.error || `${app.name} install failed.` });
                        return; // modal stays open with the log + error
                      }
                      const creds = final.credentials;
                      const scheme = site?.ssl ? "https" as const : "http" as const;
                      /* rc19 CMS link audit: absolute domain URLs only;
                       * WordPress admin link derived as /wp-admin. */
                      const siteUrl = creds?.siteUrl
                        || absoluteSiteUrl("", site?.domain ?? "", scheme);
                      const adminUrl = creds?.adminUrl
                        || ((app.id === "wordpress" || /wordpress/i.test(app.name)) && siteUrl
                          ? `${siteUrl.replace(/\/$/, "")}/wp-admin` : "");
                      setInstallModalOpen(false);
                      setInstallJob(null);
                      setMsg({ kind: "ok", text: `${app.name} installed on ${site?.domain ?? "your website"}.` });
                      setResult({
                        appName: app.name, siteUrl, adminUrl,
                        rows: cmsCredentialRows(creds),
                      });
                      await load();
                      await refresh().catch(() => undefined);
                    } catch (err) {
                      const text = errText(err);
                      setInstallJob({
                        id: "", status: "failed", stage: "Install failed", percent: 100,
                        log: [text], credentials: null, error: text,
                      });
                      setMsg({ kind: "err", text: `${app.name} install failed: ${text}` });
                    } finally { setBusy(""); }
                  }}>
                  {busy === app.id ? `Installing ${app.name}…` : `Install ${app.name}`}
                </button>
              </article>
            ))}
          </div>
        )}
    </div>
  );
}

/* ===================================================================== */
/* Security / Monitoring / Settings / Platform — focused               */
/* ===================================================================== */

export function SecuritySectionPage({ section, demo, role, websites, go }: {
  section: string; demo: boolean; role: PanelRole; websites: Website[]; go: (p: string) => void;
}) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, setBusy, run } = useRunner(demo, setMsg);
  const isAdmin = role === "super_admin";
  const isCustomer = role === "customer";
  const [twoFa, setTwoFa] = useState<boolean | null>(null);
  const [enroll, setEnroll] = useState<{ secret: string; otpauth_url: string } | null>(null);
  const [confirmCode, setConfirmCode] = useState("");
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([]);
  const [disableForm, setDisableForm] = useState({ password: "", code: "" });
  const [fail2ban, setFail2ban] = useState<Rec | null>(null);
  const [firewall, setFirewall] = useState<Rec | null>(null);
  const [fwForm, setFwForm] = useState({ port: "", proto: "tcp", action: "allow" });
  const [sshKeys, setSshKeys] = useState<Rec[]>([]);
  const [keyForm, setKeyForm] = useState({ public_key: "", label: "" });
  const [audit, setAudit] = useState<Resource[]>([]);
  const [logins, setLogins] = useState<Resource[]>([]);
  const [scanSite, setScanSite] = useState("");
  const [scanResult, setScanResult] = useState("");
  const [clamav, setClamav] = useState<Rec | null>(null);
  const [loading, setLoading] = useState(!demo);

  const load = useCallback(async () => {
    const jobs: [string, Promise<unknown>][] = [];
    if (section === "overview" || section === "2fa") jobs.push(["t", api.twoFactorStatus()]);
    if (!isCustomer && (section === "overview" || section === "firewall")) {
      jobs.push(["f", api.fail2ban()], ["w", api.firewallRules()]);
    }
    if (!isCustomer && (section === "overview" || section === "malware")) {
      jobs.push(["c", apiRequest("/api/v1/security/clamav")]);
    }
    if (isAdmin && section === "ssh-keys") jobs.push(["k", api.sshKeys()]);
    if (section === "audit" || section === "overview") {
      if (!isCustomer) jobs.push(["a", api.auditLog()]);
      jobs.push(["l", api.loginHistory()]);
    }
    const settled = await Promise.allSettled(jobs.map(([, p]) => p));
    jobs.forEach(([key], i) => {
      const r = settled[i];
      if (r.status !== "fulfilled") return;
      const data = (r.value as { data?: unknown }).data;
      if (key === "t") setTwoFa(!!asRec(data).enabled);
      if (key === "f") setFail2ban(asRec(data));
      if (key === "w") setFirewall(asRec(data));
      if (key === "c") setClamav(asRec(data));
      if (key === "k") setSshKeys(listOf(data));
      if (key === "a") setAudit((data as Resource[]) ?? []);
      if (key === "l") setLogins((data as Resource[]) ?? []);
    });
    const failed = settled.find((r) => r.status === "rejected") as PromiseRejectedResult | undefined;
    if (failed) setMsg({ kind: "err", text: errText(failed.reason) });
  }, [section, isAdmin, isCustomer]);
  useEffect(() => {
    if (demo) return;
    load().finally(() => setLoading(false));
  }, [demo, load]);
  useEffect(() => { if (!scanSite && websites.length) setScanSite(websites[0].id); }, [websites, scanSite]);

  const auditTable = (title: string, items: Resource[], empty: string) => (
    <TableCard icon="notepad" title={title} badge={<Badge tone="teal">{items.length}</Badge>}>
      <table className="w-full min-w-[820px] text-left text-[13.5px]"><THead cols={["When", "Action", "Target", "By", "IP", "Result"]} />
        <tbody>{loading ? emptyRow(6, "Loading…")
          : items.length ? items.slice(0, 100).map((a) => (
            <tr key={a.id} className={rowCls}>
              <td className={`${tdCls} whitespace-nowrap`}>{fmtDate(a.created_at || fStr(a, "created_at"))}</td>
              <td className={`${tdCls} font-bold`}>{fStr(a, "action") || "—"}</td>
              <td className={tdCls}>{fStr(a, "target") || "—"}
                {fStr(a, "detail") && <span className="block text-[12px] text-slate-500 dark:text-slate-400">{fStr(a, "detail")}</span>}</td>
              <td className={tdCls}>{fStr(a, "email") || "—"}</td>
              <td className={`${tdCls} tabular-nums`}>{fStr(a, "ip") || "—"}</td>
              <td className={tdCls}>{a.fields?.success === undefined ? "—"
                : fBool(a, "success") ? <Badge tone="green">ok</Badge> : <Badge tone="red">failed</Badge>}</td>
            </tr>)) : emptyRow(6, demo ? `No ${title.toLowerCase()} in demo mode.` : empty)}</tbody></table>
    </TableCard>
  );

  if (section === "2fa") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <section className={`${card} mx-auto max-w-[760px] p-6`}>
          <div className="mb-1 flex flex-wrap items-center gap-2">
            <StockIcon slug="locked-key" size={32} />
            <h3 className="text-[16px] font-extrabold tracking-tight">Two-factor authentication (2FA)</h3>
            {twoFa !== null && <Badge tone={twoFa ? "green" : "amber"}>{twoFa ? "● Enabled" : "Not enabled"}</Badge>}
          </div>
          <p className={`mb-5 ${noteCls}`}>Protects your panel login with a 6-digit code from an authenticator app (Google Authenticator, Aegis, 1Password…). Recovery codes work once each — store them safely.</p>
          {recoveryCodes.length > 0 && (
            <div className="mb-5 rounded-xl bg-amber-500/10 p-4 ring-1 ring-amber-600/30">
              <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                <span className="text-[13px] font-bold text-amber-800 dark:text-amber-200">⚠ Recovery codes — shown only once</span>
                <CopyBtn text={recoveryCodes.join("\n")} label="Copy codes" />
              </div>
              <pre className="rounded-lg bg-white/70 p-3 font-mono text-[13px] dark:bg-black/30">{recoveryCodes.join("\n")}</pre>
            </div>
          )}
          {!twoFa ? (
            enroll ? (
              <form className="space-y-4" onSubmit={async (e) => {
                e.preventDefault();
                const res = await run("confirm2fa", () => api.twoFactorConfirm(confirmCode.trim()), "2FA enabled. Save your recovery codes below.");
                if (res) { setRecoveryCodes(res.data.recovery_codes ?? []); setEnroll(null); setTwoFa(true); }
              }}>
                <div>
                  <span className={labelCls}>Secret (enter in your authenticator app)</span>
                  <div className="flex flex-wrap items-center gap-2">
                    <code className="break-all rounded-lg bg-sand-100 px-3 py-2 font-mono text-[13px] dark:bg-white/[.05]">{enroll.secret}</code>
                    <CopyBtn text={enroll.secret} label="Copy secret" />
                    <CopyBtn text={enroll.otpauth_url} label="Copy otpauth URL" />
                  </div>
                </div>
                <label className="block"><span className={labelCls}>6-digit code from the app</span>
                  <input required inputMode="numeric" value={confirmCode} onChange={(e) => setConfirmCode(e.target.value)}
                    placeholder="123456" className={`${inputCls} max-w-[220px] font-mono`} /></label>
                <button className={btnPrimary} disabled={busy === "confirm2fa"}>{busy === "confirm2fa" ? "Confirming…" : "Confirm & enable 2FA"}</button>
              </form>
            ) : (
              <button className={btnAccent} disabled={busy === "enroll"} onClick={async () => {
                const res = await run("enroll", () => api.twoFactorEnroll(), "Scan or enter the secret in your authenticator app, then confirm with a code.");
                if (res) setEnroll(res.data);
              }}>{busy === "enroll" ? "Starting…" : "Set up 2FA"}</button>
            )
          ) : (
            <form className="space-y-4" onSubmit={async (e) => {
              e.preventDefault();
              const res = await run("disable2fa", () => api.twoFactorDisable(disableForm.password, disableForm.code.trim()), "2FA disabled.");
              if (res) { setTwoFa(false); setDisableForm({ password: "", code: "" }); }
            }}>
              <p className={noteCls}>Disabling needs your password and a current code (or a recovery code).</p>
              <div className="grid gap-3 sm:grid-cols-2">
                <label><span className={labelCls}>Password</span>
                  <input required type="password" value={disableForm.password} onChange={(e) => setDisableForm({ ...disableForm, password: e.target.value })} className={inputCls} autoComplete="current-password" /></label>
                <label><span className={labelCls}>Code</span>
                  <input required value={disableForm.code} onChange={(e) => setDisableForm({ ...disableForm, code: e.target.value })} className={`${inputCls} font-mono`} /></label>
              </div>
              <button className={btnDanger} disabled={busy === "disable2fa"}>{busy === "disable2fa" ? "Disabling…" : "Disable 2FA"}</button>
            </form>
          )}
          {twoFa === null && !loading && <p className={`mt-3 ${noteCls}`}>{demo ? "2FA status is not available in demo mode." : "2FA status unavailable — see the error above."}</p>}
        </section>
      </div>
    );
  }

  if (section === "firewall") {
    const rules = firewall ? listOf(firewall.rules) : [];
    const jails = fail2ban ? listOf(fail2ban.jails) : [];
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <div className="grid gap-4 lg:grid-cols-2">
          <section className={`${card} p-5`}>
            <h3 className="mb-1 flex flex-wrap items-center gap-2 text-[15px] font-extrabold tracking-tight">
              Firewall (UFW) {firewall && <Badge tone={statusTone(pick(firewall, "status"))}>{pick(firewall, "status") || "reported"}</Badge>}</h3>
            <p className={`mb-4 ${noteCls}`}>Open only the ports you need. Panel, web, mail and DNS ports are managed by the installer — be careful closing 22 (SSH) or 80/443.</p>
            {isAdmin && (
              <form className="mb-4 grid gap-3 sm:grid-cols-4" onSubmit={async (e) => {
                e.preventDefault();
                const port = parseInt(fwForm.port, 10);
                if (!port) return;
                if (await run("fw-add", () => api.addFirewallRule(port, fwForm.proto, fwForm.action),
                  `Firewall rule ${fwForm.action} ${port}/${fwForm.proto} added.`)) { setFwForm({ ...fwForm, port: "" }); await load(); }
              }}>
                <label><span className={labelCls}>Port</span>
                  <input required type="number" min="1" max="65535" value={fwForm.port} onChange={(e) => setFwForm({ ...fwForm, port: e.target.value })} placeholder="2087" className={inputCls} /></label>
                <label><span className={labelCls}>Protocol</span>
                  <select value={fwForm.proto} onChange={(e) => setFwForm({ ...fwForm, proto: e.target.value })} className={inputCls}>
                    <option value="tcp">tcp</option><option value="udp">udp</option>
                  </select></label>
                <label><span className={labelCls}>Action</span>
                  <select value={fwForm.action} onChange={(e) => setFwForm({ ...fwForm, action: e.target.value })} className={inputCls}>
                    <option value="allow">allow</option><option value="deny">deny</option>
                  </select></label>
                <div className="flex items-end"><button className={btnPrimary} disabled={busy === "fw-add"}>{busy === "fw-add" ? "Adding…" : "Add rule"}</button></div>
              </form>
            )}
            {rules.length ? (
              <ul className="divide-y divide-slate-900/5 dark:divide-white/5">
                {rules.map((r, i) => (
                  <li key={i} className="flex flex-wrap items-center gap-2 py-2.5 text-[13.5px]">
                    <Badge tone={pick(r, "action").toLowerCase().includes("allow") ? "green" : "red"}>{pick(r, "action") || "rule"}</Badge>
                    <span className="font-mono font-bold">{pick(r, "port")}/{pick(r, "proto", "protocol") || "tcp"}</span>
                    {pick(r, "from") && <span className="text-slate-500 dark:text-slate-400">from {pick(r, "from")}</span>}
                    {pick(r, "raw") && <span className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-slate-400">{pick(r, "raw")}</span>}
                    {isAdmin && (
                      <button className={`${btnDanger} ml-auto`} disabled={busy === `fw-${i}`} onClick={async () => {
                        const port = parseInt(pick(r, "port"), 10);
                        if (await run(`fw-${i}`, () => api.deleteFirewallRule(port, pick(r, "proto", "protocol") || "tcp", pick(r, "action") || "allow"),
                          "Firewall rule deleted.")) await load();
                      }}>Delete</button>
                    )}
                  </li>
                ))}
              </ul>
            ) : <p className={noteCls}>{demo ? "No firewall data in demo mode." : loading ? "Loading firewall rules…" : firewall ? pick(firewall, "raw") || "No rules reported." : "Firewall status unavailable — see the error above."}</p>}
          </section>

          <section className={`${card} p-5`}>
            <h3 className="mb-1 flex flex-wrap items-center gap-2 text-[15px] font-extrabold tracking-tight">
              Fail2ban {fail2ban && <Badge tone={statusTone(pick(fail2ban, "status"))}>{pick(fail2ban, "status") || "reported"}</Badge>}</h3>
            <p className={`mb-4 ${noteCls}`}>Installed + active by default. Automatically bans IPs that keep failing logins (SSH, mail, panel). Unban removes one IP from a jail immediately.</p>
            {jails.length ? (
              <ul className="divide-y divide-slate-900/5 dark:divide-white/5">
                {jails.map((j, i) => {
                  const jail = pick(j, "name", "jail");
                  const bannedIps = strList(j.banned_ips);
                  return (
                  <li key={i} className="py-2.5 text-[13.5px]">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-bold">{jail}</span>
                      <Badge tone={statusTone(pick(j, "status"))}>{pick(j, "status") || "active"}</Badge>
                      <span className="ml-auto tabular-nums text-slate-500 dark:text-slate-400">
                        {pickNum(j, "banned_count", "banned") ?? bannedIps.length} banned</span>
                    </div>
                    {bannedIps.length > 0 && (
                      <ul className="mt-2 space-y-1.5">
                        {bannedIps.map((ip) => (
                          <li key={ip} className="flex flex-wrap items-center gap-2 rounded-lg bg-red-500/[.06] px-3 py-1.5 ring-1 ring-red-600/15">
                            <span className="font-mono text-[12.5px] font-bold">{ip}</span>
                            {isAdmin && (
                              <button className={`${btnGhost} ml-auto`} disabled={busy === `unban-${jail}-${ip}`}
                                onClick={async () => {
                                  if (await run(`unban-${jail}-${ip}`,
                                    () => apiRequest("/api/v1/security/fail2ban/unban", "POST", { jail, ip }),
                                    `${ip} unbanned from jail ${jail}.`)) await load();
                                }}>
                                {busy === `unban-${jail}-${ip}` ? "Unbanning…" : "Unban"}
                              </button>
                            )}
                          </li>
                        ))}
                      </ul>
                    )}
                  </li>
                  );
                })}
              </ul>
            ) : <p className={noteCls}>{demo ? "No fail2ban data in demo mode." : loading ? "Loading fail2ban…" : fail2ban ? pick(fail2ban, "raw") || "No jails reported." : "Fail2ban status unavailable — see the error above."}</p>}
            {fail2ban && pick(fail2ban, "raw") && jails.length > 0 && <pre className={`${preCls} mt-4`}>{pick(fail2ban, "raw")}</pre>}
          </section>
        </div>
      </div>
    );
  }

  if (section === "ssh-keys") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <section className={`${card} p-5`}>
          <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Add SSH public key</h3>
          <p className={`mb-4 ${noteCls}`}>Paste a public key (<span className="font-mono">~/.ssh/id_ed25519.pub</span>). Never paste a private key.</p>
          <form className="space-y-3" onSubmit={async (e) => {
            e.preventDefault();
            const res = await run("ssh-add", () => api.addSshKey(keyForm.public_key.trim(), keyForm.label.trim() || undefined), "SSH key added.");
            if (res) { setKeyForm({ public_key: "", label: "" }); await load(); }
          }}>
            <label className="block"><span className={labelCls}>Public key</span>
              <textarea required rows={3} value={keyForm.public_key} onChange={(e) => setKeyForm({ ...keyForm, public_key: e.target.value })}
                placeholder="ssh-ed25519 AAAA… you@laptop" className={`${inputCls} font-mono text-[12px]`} spellCheck={false} /></label>
            <div className="flex flex-wrap items-end gap-3">
              <label className="min-w-[220px] flex-1"><span className={labelCls}>Label (optional)</span>
                <input value={keyForm.label} onChange={(e) => setKeyForm({ ...keyForm, label: e.target.value })} placeholder="My laptop" className={inputCls} /></label>
              <button className={btnPrimary} disabled={busy === "ssh-add"}>{busy === "ssh-add" ? "Adding…" : "Add SSH key"}</button>
            </div>
          </form>
        </section>
        <TableCard icon="key" title="Authorized SSH keys" badge={<Badge tone="teal">{sshKeys.length}</Badge>}>
          <table className="w-full min-w-[760px] text-left text-[13.5px]"><THead cols={["Label / comment", "Type", "Fingerprint", "Actions"]} />
            <tbody>{loading ? emptyRow(4, "Loading SSH keys…")
              : sshKeys.length ? sshKeys.map((k, i) => (
                <tr key={pick(k, "fingerprint") || i} className={rowCls}>
                  <td className={`${tdCls} font-bold`}>{pick(k, "label", "comment") || "—"}</td>
                  <td className={tdCls}><Badge tone="teal">{pick(k, "type") || "key"}</Badge></td>
                  <td className={`${tdCls} break-all font-mono text-[11.5px]`}>{pick(k, "fingerprint")}</td>
                  <td className={tdCls}>
                    <button className={btnDanger} disabled={busy === `ssh-del-${i}`} onClick={async () => {
                      if (!window.confirm("Remove this SSH key? That login stops working immediately.")) return;
                      if (await run(`ssh-del-${i}`, () => api.deleteSshKey(pick(k, "fingerprint")), "SSH key removed.")) await load();
                    }}>Remove</button>
                  </td>
                </tr>)) : emptyRow(4, demo ? "No SSH keys in demo mode." : "No SSH keys yet. Add your public key above.")}</tbody></table>
        </TableCard>
      </div>
    );
  }

  if (section === "malware") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <div className="grid gap-4 lg:grid-cols-2">
          <section className={`${card} p-5`}>
            <h3 className="mb-1 flex flex-wrap items-center gap-2 text-[15px] font-extrabold tracking-tight">
              Malware scan (ClamAV)
              {clamav && <Badge tone={pickBool(clamav, "installed") ? "green" : "amber"}>
                {pickBool(clamav, "installed") ? `● installed · daemon ${pick(clamav, "daemon") || "reported"}` : "not installed"}</Badge>}
            </h3>
            <p className={`mb-4 ${noteCls}`}>
              Installed + active by default (daemon uses ~1 GB RAM for signatures). Scan a website or
              the whole web home. Infected files are reported, never auto-deleted.
              {clamav && pick(clamav, "version") && <> Version: <span className="font-mono">{pick(clamav, "version")}</span>.</>}
              {clamav && pick(clamav, "definitions_updated_at") && <> Definitions updated: {fmtDate(pick(clamav, "definitions_updated_at"))}.</>}
              {clamav && pick(clamav, "definitions_note") && <> {pick(clamav, "definitions_note")}</>}
              {clamav && pick(clamav, "last_scan_at") && <> Last scan: {fmtDate(pick(clamav, "last_scan_at"))} — {pick(clamav, "last_scan_target")} ({pick(clamav, "last_scan_status")}).</>}
              {clamav && !pickBool(clamav, "installed") && <> {pick(clamav, "note")}</>}
            </p>
            <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
              e.preventDefault();
              if (demo) { setMsg(DEMO_MSG); return; }
              setBusy("scan"); setMsg(null); setScanResult("Scanning… large sites take a while.");
              try {
                const r = unwrap(await apiRequest("/api/v1/security/clamav/scan", "POST", { website_id: scanSite }));
                setScanResult([pick(r, "status"), pick(r, "output"), pick(r, "note")].filter(Boolean).join("\n"));
                setMsg({ kind: "ok", text: "Scan finished." });
                await load();
              } catch (err) {
                setScanResult("");
                setMsg({ kind: "err", text: errText(err) });
              } finally { setBusy(""); }
            }}>
              <label className="min-w-[240px] flex-1"><span className={labelCls}>Website</span>
                <select value={scanSite} onChange={(e) => setScanSite(e.target.value)} className={inputCls}>
                  {websites.length ? websites.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>) : <option value="">No websites</option>}
                </select></label>
              <button className={btnPrimary} disabled={busy === "scan" || !scanSite}>{busy === "scan" ? "Scanning…" : "Scan website"}</button>
            </form>
            <div className="mt-3 flex flex-wrap gap-2">
              <button className={btnGhost} disabled={busy === "scan-home"} onClick={async () => {
                if (demo) { setMsg(DEMO_MSG); return; }
                setBusy("scan-home"); setMsg(null); setScanResult("Scanning all websites (web home)… this can take a long time.");
                try {
                  const r = unwrap(await apiRequest("/api/v1/security/clamav/scan", "POST", { target: "websites" }));
                  setScanResult([pick(r, "status"), pick(r, "output"), pick(r, "note")].filter(Boolean).join("\n"));
                  setMsg({ kind: "ok", text: "Scan finished." });
                  await load();
                } catch (err) { setScanResult(""); setMsg({ kind: "err", text: errText(err) }); }
                finally { setBusy(""); }
              }}>{busy === "scan-home" ? "Scanning…" : "Scan all websites (web home)"}</button>
              {isAdmin && (
                <button className={btnGhost} disabled={busy === "clamav-update"} onClick={async () => {
                  if (demo) { setMsg(DEMO_MSG); return; }
                  setBusy("clamav-update"); setMsg(null);
                  try {
                    const r = unwrap(await apiRequest("/api/v1/security/clamav/update", "POST", {}));
                    setScanResult(pick(r, "output") || "Definitions updated.");
                    setMsg({ kind: "ok", text: "ClamAV definitions updated." });
                    await load();
                  } catch (err) { setMsg({ kind: "err", text: errText(err) }); }
                  finally { setBusy(""); }
                }}>{busy === "clamav-update" ? "Updating…" : "Update definitions"}</button>
              )}
            </div>
            {scanResult && <pre className={`${preCls} mt-4`}>{scanResult}</pre>}
          </section>
          <section className={`${card} p-5`}>
            <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">File integrity</h3>
            <p className={`mb-4 ${noteCls}`}>Checksum panel-managed files to spot unexpected changes.</p>
            <button className={btnGhost} disabled={busy === "integrity"} onClick={async () => {
              if (demo) { setMsg(DEMO_MSG); return; }
              setBusy("integrity"); setMsg(null);
              try {
                const r = unwrap(await apiRequest("/api/v1/security/integrity"));
                setScanResult(pick(r, "summary", "message") || JSON.stringify(r, null, 2));
                setMsg({ kind: "ok", text: "Integrity checksums computed." });
              } catch (err) {
                setMsg({ kind: "err", text: isMissing(err) ? "This backend has no integrity endpoint yet (GET /security/integrity)." : errText(err) });
              } finally { setBusy(""); }
            }}>{busy === "integrity" ? "Checking…" : "Run integrity check"}</button>
          </section>
        </div>
      </div>
    );
  }

  if (section === "audit") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        {!isCustomer && auditTable("Audit log", audit, "No audit entries yet.")}
        {auditTable("Login history", logins, "No logins recorded yet.")}
      </div>
    );
  }

  /* overview */
  const cards: { title: string; sub: string; icon: string; page: string; badge?: ReactNode }[] = [
    { title: "Two-Factor (2FA)", sub: twoFa ? "Enabled on your login" : "Protect your panel login", icon: "locked-key", page: "security:2fa",
      badge: twoFa !== null ? <Badge tone={twoFa ? "green" : "amber"}>{twoFa ? "on" : "off"}</Badge> : undefined },
    ...(!isCustomer ? [
      { title: "Firewall & Fail2ban", sub: firewall ? `UFW ${pick(firewall, "status") || "reported"}` : "Ports and banned IPs", icon: "firewall-brick", page: "security:firewall" },
      { title: "Malware scans", sub: "ClamAV + file integrity", icon: "bug", page: "security:malware" },
    ] : []),
    ...(isAdmin ? [{ title: "SSH Keys", sub: "Keys allowed to log in", icon: "key", page: "security:ssh-keys" }] : []),
    { title: "Audit & logins", sub: isCustomer ? "Your login history" : "Who did what in the panel", icon: "notepad", page: "security:audit" },
  ];
  return (
    <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
        {cards.map((x) => (
          <button key={x.page} onClick={() => go(x.page)}
            className={`${card} flex items-start gap-3 p-5 text-left transition hover:-translate-y-0.5 hover:ring-mint-500/40`}>
            <StockIcon slug={x.icon} size={40} />
            <span className="min-w-0 flex-1">
              <span className="flex flex-wrap items-center gap-2 text-[15px] font-extrabold tracking-tight">{x.title}{x.badge}</span>
              <span className={`mt-0.5 block ${noteCls}`}>{x.sub}</span>
            </span>
            <span aria-hidden className="text-slate-400">→</span>
          </button>
        ))}
      </div>
      {!isCustomer && audit.length > 0 && auditTable("Recent audit activity", audit.slice(0, 8), "")}
      {isCustomer && logins.length > 0 && auditTable("Recent logins", logins.slice(0, 8), "")}
    </div>
  );
}

export function MonitoringSectionPage({ section, demo, websites }: { section: string; demo: boolean; websites: Website[] }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const [samples, setSamples] = useState<{ at: string; cpu: number; memory: number; disk: number; load1: number }[]>([]);
  const [services, setServices] = useState<{ name: string; label: string; status: string }[]>([]);
  const [rules, setRules] = useState<Resource[]>([]);
  const [events, setEvents] = useState<Resource[]>([]);
  const [checks, setChecks] = useState<Resource[]>([]);
  const [notify, setNotify] = useState({ webhook_url: "", email: "", note: "" });
  const [ruleForm, setRuleForm] = useState({ metric: "cpu", threshold: "85", service: "nginx" });
  const [uptimeForm, setUptimeForm] = useState({ website_id: "", url: "" });
  const [loading, setLoading] = useState(!demo);

  const load = useCallback(async () => {
    const jobs: Promise<void>[] = [];
    if (section === "history") {
      jobs.push(api.metricsHistory().then((r) => setSamples(r.data ?? [])));
      jobs.push(api.systemServices().then((r) => setServices(r.data ?? [])));
    }
    if (section === "alerts") {
      jobs.push(api.alertRules().then((r) => setRules(r.data ?? [])));
      jobs.push(api.alertEvents().then((r) => setEvents(r.data ?? [])));
      jobs.push(api.notifySettings().then((r) => setNotify(r.data)));
    }
    if (section === "uptime") jobs.push(api.uptimeChecks().then((r) => setChecks(r.data ?? [])));
    const settled = await Promise.allSettled(jobs);
    const failed = settled.find((r) => r.status === "rejected") as PromiseRejectedResult | undefined;
    if (failed) setMsg({ kind: "err", text: errText(failed.reason) });
  }, [section]);
  useEffect(() => {
    if (demo) return;
    load().finally(() => setLoading(false));
  }, [demo, load]);

  if (section === "alerts") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <div className="grid gap-4 lg:grid-cols-2">
          <section className={`${card} p-5`}>
            <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Alert rules</h3>
            <p className={`mb-4 ${noteCls}`}>Get notified before disk-full or a dead service takes sites down. Disk above 85% is the classic.</p>
            <form className="grid gap-3 sm:grid-cols-3" onSubmit={async (e) => {
              e.preventDefault();
              const body: Rec = ruleForm.metric === "service"
                ? { metric: ruleForm.metric, service: ruleForm.service }
                : { metric: ruleForm.metric, threshold: Number(ruleForm.threshold) };
              if (await run("rule", () => api.createAlertRule(body), "Alert rule created.")) await load();
            }}>
              <label><span className={labelCls}>Metric</span>
                <select value={ruleForm.metric} onChange={(e) => setRuleForm({ ...ruleForm, metric: e.target.value })} className={inputCls}>
                  <option value="cpu">CPU %</option><option value="memory">Memory %</option>
                  <option value="disk">Disk %</option><option value="service">Service down</option>
                </select></label>
              {ruleForm.metric === "service" ? (
                <label><span className={labelCls}>Service</span>
                  <select value={ruleForm.service} onChange={(e) => setRuleForm({ ...ruleForm, service: e.target.value })} className={inputCls}>
                    {["nginx", "php-fpm", "mariadb", "postfix", "dovecot", "fail2ban", "docker", "bind9", "vsftpd"].map((s) => <option key={s} value={s}>{s}</option>)}
                  </select></label>
              ) : (
                <label><span className={labelCls}>Threshold %</span>
                  <input type="number" min="1" max="100" value={ruleForm.threshold}
                    onChange={(e) => setRuleForm({ ...ruleForm, threshold: e.target.value })} className={inputCls} /></label>
              )}
              <div className="flex items-end"><button className={btnPrimary} disabled={busy === "rule"}>{busy === "rule" ? "Adding…" : "Add rule"}</button></div>
            </form>
            <ul className="mt-4 divide-y divide-slate-900/5 dark:divide-white/5">
              {rules.length ? rules.map((r) => (
                <li key={r.id} className="flex flex-wrap items-center gap-2 py-2.5 text-[13.5px]">
                  <span className="font-bold">{fStr(r, "name") || `${fStr(r, "metric")} ${fStr(r, "service")}`.trim()}</span>
                  {fStr(r, "threshold") && <Badge tone="amber">≥ {fStr(r, "threshold")}%</Badge>}
                  <Badge tone={fBool(r, "enabled") ? "green" : "slate"}>{fBool(r, "enabled") ? "enabled" : "disabled"}</Badge>
                  <span className="ml-auto flex gap-1.5">
                    <button className={btnGhost} disabled={busy === r.id} onClick={async () => {
                      if (await run(r.id, () => api.patchAlertRule(r.id, { enabled: !fBool(r, "enabled") }), "Rule updated.")) await load();
                    }}>{fBool(r, "enabled") ? "Disable" : "Enable"}</button>
                    <button className={btnDanger} disabled={busy === r.id} onClick={async () => {
                      if (await run(r.id, () => api.deleteAlertRule(r.id), "Rule deleted.")) await load();
                    }}>Delete</button>
                  </span>
                </li>
              )) : <li className={`py-3 ${noteCls}`}>{loading ? "Loading rules…" : "No alert rules yet. Add a disk 85% rule first."}</li>}
            </ul>
          </section>

          <section className={`${card} p-5`}>
            <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Notifications</h3>
            <p className={`mb-4 ${noteCls}`}>{notify.note || "Where alerts are sent — webhook (Slack/Discord/n8n/custom) and/or email via local Postfix."}</p>
            <form className="space-y-3" onSubmit={async (e) => {
              e.preventDefault();
              if (await run("notify", () => api.setNotifySettings(notify.webhook_url.trim(), notify.email.trim()), "Notification settings saved.")) await load();
            }}>
              <label className="block"><span className={labelCls}>Webhook URL</span>
                <input value={notify.webhook_url} onChange={(e) => setNotify({ ...notify, webhook_url: e.target.value })}
                  placeholder="https://hooks.example.com/…" className={inputCls} /></label>
              <label className="block"><span className={labelCls}>Alert email</span>
                <input type="email" value={notify.email} onChange={(e) => setNotify({ ...notify, email: e.target.value })}
                  placeholder="you@example.com" className={inputCls} /></label>
              <div className="flex flex-wrap gap-2">
                <button className={btnPrimary} disabled={busy === "notify"}>{busy === "notify" ? "Saving…" : "Save notifications"}</button>
                <button type="button" className={btnGhost} disabled={busy === "test"}
                  onClick={() => void run("test", () => api.testNotify(), "Test notification sent.")}>
                  {busy === "test" ? "Sending…" : "Send test"}</button>
              </div>
            </form>
            <h4 className="mb-2 mt-6 text-[13px] font-extrabold uppercase tracking-wider text-slate-400">Recent alert events</h4>
            <ul className="divide-y divide-slate-900/5 dark:divide-white/5">
              {events.length ? events.slice(0, 12).map((ev) => (
                <li key={ev.id} className="flex flex-wrap items-center gap-2 py-2 text-[13px]">
                  <Badge tone={statusTone(fStr(ev, "state"))}>{fStr(ev, "state") || "event"}</Badge>
                  <span className="font-bold">{fStr(ev, "rule_name")}</span>
                  <span className="text-slate-500 dark:text-slate-400">{fStr(ev, "detail")}</span>
                  <span className="ml-auto text-[12px] text-slate-400">{fStr(ev, "at") ? fmtDate(fStr(ev, "at")) : ""}</span>
                </li>
              )) : <li className={`py-2 ${noteCls}`}>No alert events yet — good news.</li>}
            </ul>
          </section>
        </div>
      </div>
    );
  }

  if (section === "uptime") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <section className={`${card} p-5`}>
          <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Add uptime check</h3>
          <p className={`mb-4 ${noteCls}`}>Pick a website or enter any URL. Checks run from this server.</p>
          <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
            e.preventDefault();
            const body: Rec = uptimeForm.website_id ? { website_id: uptimeForm.website_id } : { url: uptimeForm.url.trim() };
            if (!body.website_id && !body.url) { setMsg({ kind: "err", text: "Pick a website or enter a URL." }); return; }
            if (await run("uptime", () => api.createUptime(body), "Uptime check added.")) {
              setUptimeForm({ website_id: "", url: "" }); await load();
            }
          }}>
            <label className="min-w-[220px]"><span className={labelCls}>Website</span>
              <select value={uptimeForm.website_id} onChange={(e) => setUptimeForm({ ...uptimeForm, website_id: e.target.value })} className={inputCls}>
                <option value="">— or URL below —</option>
                {websites.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>)}
              </select></label>
            <label className="min-w-[260px] flex-1"><span className={labelCls}>or URL</span>
              <input type="url" value={uptimeForm.url} onChange={(e) => setUptimeForm({ ...uptimeForm, url: e.target.value })}
                placeholder="https://example.com/" className={inputCls} /></label>
            <button className={btnPrimary} disabled={busy === "uptime"}>{busy === "uptime" ? "Adding…" : "Add check"}</button>
          </form>
        </section>
        <TableCard icon="chart-up" title="Uptime checks" badge={<Badge tone="teal">{checks.length}</Badge>}>
          <table className="w-full min-w-[760px] text-left text-[13.5px]"><THead cols={["Target", "Status", "Last detail", "Actions"]} />
            <tbody>{loading ? emptyRow(4, "Loading checks…")
              : checks.length ? checks.map((check) => (
                <tr key={check.id} className={rowCls}>
                  <td className={`${tdCls} break-all font-mono text-[12.5px] font-bold`}>{fStr(check, "url") || fStr(check, "domain") || check.id}</td>
                  <td className={tdCls}><Badge tone={statusTone(fStr(check, "status"))}>● {fStr(check, "status") || "pending"}</Badge></td>
                  <td className={`${tdCls} text-slate-500 dark:text-slate-400`}>{fStr(check, "last_detail") || "—"}</td>
                  <td className={tdCls}><div className="flex gap-1.5">
                    <button className={btnGhost} disabled={busy === check.id} onClick={async () => {
                      if (await run(check.id, () => api.runUptime(check.id), "Checked.")) await load();
                    }}>{busy === check.id ? "Checking…" : "Check now"}</button>
                    <button className={btnDanger} disabled={busy === check.id} onClick={async () => {
                      if (await run(check.id, () => api.deleteUptime(check.id), "Check deleted.")) await load();
                    }}>Delete</button>
                  </div></td>
                </tr>)) : emptyRow(4, "No uptime checks yet. Add your main website above.")}</tbody></table>
        </TableCard>
      </div>
    );
  }

  /* history */
  const chart = (key: "cpu" | "memory" | "disk", color: string) => {
    const pts = samples.slice(-120);
    if (pts.length < 2) return <p className={noteCls}>{loading ? "Loading history…" : "Not enough samples yet — history builds up over time."}</p>;
    const w = 560, h = 120;
    const path = pts.map((s, i) => `${(i / (pts.length - 1)) * w},${h - (Math.min(100, Math.max(0, s[key])) / 100) * (h - 8) - 4}`).join(" ");
    return (
      <svg viewBox={`0 0 ${w} ${h}`} className="h-[120px] w-full" role="img" aria-label={`${key} history chart`}>
        <polyline points={path} fill="none" stroke={color} strokeWidth="2.5" strokeLinejoin="round" />
        <polygon points={`0,${h} ${path} ${w},${h}`} fill={color} opacity="0.12" />
      </svg>
    );
  };
  const last = samples[samples.length - 1];
  return (
    <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <StatStrip items={[
        { label: "CPU avg (latest sample)", value: last ? `${Math.round(last.cpu)}%` : "—", sub: `${samples.length} samples`, icon: "bar-chart" },
        { label: "Memory now", value: last ? `${Math.round(last.memory)}%` : "—", sub: "of total RAM", icon: "devices" },
        { label: "Disk now", value: last ? `${Math.round(last.disk)}%` : "—", sub: "watch above 85%", icon: "data-backup" },
        { label: "Load (1m)", value: last ? last.load1.toFixed(2) : "—", sub: "run queue average", icon: "chart-up" },
      ]} />
      <div className="grid gap-4 lg:grid-cols-3">
        {([["cpu", "CPU %", "#14b8a6"], ["memory", "Memory %", "#6366f1"], ["disk", "Disk %", "#f59e0b"]] as const).map(([key, label, color]) => (
          <section key={key} className={`${card} p-5`}>
            <h3 className="mb-3 text-[14px] font-extrabold tracking-tight">{label} history</h3>
            {chart(key, color)}
            {samples.length > 1 && (
              <p className={`mt-2 ${noteCls}`}>{fmtDate(samples[0].at)} → {fmtDate(samples[samples.length - 1].at)}</p>
            )}
          </section>
        ))}
      </div>
      <TableCard icon="server-stack" title="Services" badge={<Badge tone="teal">{services.length}</Badge>}>
        <table className="w-full min-w-[620px] text-left text-[13.5px]"><THead cols={["Service", "Status", "Actions"]} />
          <tbody>{loading && !services.length ? emptyRow(3, "Loading services…")
            : services.length ? services.map((s) => (
              <tr key={s.name} className={rowCls}>
                <td className={tdCls}><span className="font-bold">{s.label || s.name}</span>
                  <span className="block font-mono text-[12px] text-slate-500 dark:text-slate-400">{s.name}</span></td>
                <td className={tdCls}><Badge tone={statusTone(s.status)}>● {s.status}</Badge></td>
                <td className={tdCls}>
                  <button className={btnGhost} disabled={busy === s.name} onClick={async () => {
                    if (await run(s.name, () => api.restartService(s.name), `${s.label || s.name} restarted.`)) await load();
                  }}>{busy === s.name ? "Restarting…" : "Restart"}</button>
                </td>
              </tr>)) : emptyRow(3, demo ? "No services in demo mode." : "No services returned by the API.")}</tbody></table>
      </TableCard>
      <p className={noteCls}>Restarting Nginx, PHP-FPM or MariaDB briefly interrupts websites — do it when traffic is low.</p>
    </div>
  );
}

export function SettingsSectionPage({ section, demo, role, websites, refresh, serverIp, currentUser, onEmailChanged, go }: {
  section: string; demo: boolean; role: PanelRole; websites: Website[];
  refresh: () => Promise<void>; serverIp: string; currentUser: Account | null;
  onEmailChanged?: (email: string) => void; go: (p: string) => void;
}) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const [newEmail, setNewEmail] = useState("");
  const [pw, setPw] = useState({ current: "", next: "", confirm: "" });
  const [siteId, setSiteId] = useState("");
  const [logType, setLogType] = useState("error");
  const [logText, setLogText] = useState("");
  const [usage, setUsage] = useState("");
  const site = (Array.isArray(websites) ? websites : []).find((w) => w?.id === siteId) ?? (Array.isArray(websites) ? websites[0] : undefined);

  if (section === "install-command") {
    return <InstallCommandBuilder />;
  }

  if (section === "panel-domain") {
    return (
      <div className="space-y-4">
        {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <PanelDomainCard demo={demo} serverIp={serverIp} />
        <p className={noteCls}>Put the panel on its own subdomain with SSL before giving customers their logins. Your login and password do not change.</p>
      </div>
    );
  }

  if (section === "logs") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <section className={`${card} p-5`}>
          <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Website logs & usage</h3>
          <p className={`mb-4 ${noteCls}`}>Error/access logs and disk/bandwidth usage per website. PHP limits live under Websites → PHP Settings.</p>
          {websites.length === 0 ? <p className={noteCls}>No websites yet — add one first.</p> : (
            <>
              <div className="flex flex-wrap items-end gap-3">
                <label className="min-w-[240px] flex-1"><span className={labelCls}>Website</span>
                  <select value={site?.id ?? ""} onChange={(e) => setSiteId(e.target.value)} className={inputCls}>
                    {websites.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>)}
                  </select></label>
                <label><span className={labelCls}>Log type</span>
                  <select value={logType} onChange={(e) => setLogType(e.target.value)} className={inputCls}>
                    <option value="error">Error log</option>
                    <option value="access">Access log</option>
                  </select></label>
                <button className={btnPrimary} disabled={!site || busy === "logs"} onClick={async () => {
                  if (!site) return;
                  if (demo) { setMsg(DEMO_MSG); return; }
                  const res = await run("logs", () => api.websiteLogs(site.id, logType), `${logType} log loaded for ${site.domain}.`);
                  if (res) setLogText(res.data.lines || "(empty)");
                }}>{busy === "logs" ? "Loading…" : "View logs"}</button>
                <button className={btnGhost} disabled={!site || busy === "usage"} onClick={async () => {
                  if (!site) return;
                  if (demo) { setMsg(DEMO_MSG); return; }
                  const res = await run("usage", () => api.websiteUsage(site.id), `Usage loaded for ${site.domain}.`);
                  if (res) setUsage(`${res.data.domain ?? site.domain}: disk ${res.data.disk_mb ?? 0} MB · bandwidth ≈ ${(Number(res.data.bandwidth_mb) || 0).toFixed(2)} MB · ${res.data.requests ?? 0} requests. ${res.data.note ?? ""}`);
                }}>{busy === "usage" ? "Checking…" : "Check usage"}</button>
                <button className={btnGhost} onClick={() => void refresh().catch(() => undefined)}>↻ Refresh sites</button>
              </div>
              {usage && <p className="mt-4 rounded-xl bg-sand-100 px-4 py-3 text-[13.5px] dark:bg-white/[.05]">{usage}</p>}
              {logText && <pre className={`${preCls} mt-4 max-h-[420px]`}>{logText}</pre>}
            </>
          )}
        </section>
      </div>
    );
  }

  /* general */
  return (
    <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <div className="grid gap-4 lg:grid-cols-2">
        <section className={`${card} p-5`}>
          <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Profile / login email</h3>
          <p className={`mb-4 ${noteCls}`}>
            Signed in as <b>{currentUser?.name || "—"}</b> ({currentUser?.email || "—"})
            {role !== "super_admin" ? <> · {role}</> : ""}.
            {currentUser?.email?.toLowerCase() === "admin@example.com"
              ? " This is the default admin email — change it to your real email now."
              : " Change it here if needed; use the new email at next sign-in."}
          </p>
          <form className="space-y-3" onSubmit={async (e) => {
            e.preventDefault();
            const value = newEmail.trim().toLowerCase();
            if (!currentUser) { setMsg({ kind: "err", text: "Your account has not loaded yet — reload the panel and try again." }); return; }
            if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value) || value === "admin@example.com") {
              setMsg({ kind: "err", text: "Enter your real email address (not admin@example.com)." });
              return;
            }
            const res = await run("email", async () => {
              await changeLoginEmail(currentUser.id, value);
              return { message: `Login email changed to ${value}. Use it next time you sign in.` };
            }, `Login email changed to ${value}.`);
            if (res) { onEmailChanged?.(value); setNewEmail(""); }
          }}>
            <label className="block"><span className={labelCls}>New login email</span>
              <input required type="email" value={newEmail} onChange={(e) => setNewEmail(e.target.value)}
                className={inputCls} placeholder="you@yourdomain.com" autoComplete="email" /></label>
            <button className={btnPrimary} disabled={busy === "email"}>{busy === "email" ? "Saving…" : "Change login email"}</button>
          </form>
          <div className="mt-5 flex flex-wrap gap-2 border-t border-slate-900/5 pt-4 dark:border-white/10">
            <button className={btnGhost} onClick={() => go("security:2fa")}>Two-factor (2FA) →</button>
            {role === "super_admin" && <button className={btnGhost} onClick={() => go("settings:panel-domain")}>Panel domain →</button>}
            <button className={btnGhost} onClick={() => go("settings:php-manager")}>PHP Manager →</button>
            <button className={btnGhost} onClick={() => go("settings:ip-management")}>IP Management →</button>
          </div>
        </section>

        <section className={`${card} p-5`}>
          <h3 className="mb-1 text-[15px] font-extrabold tracking-tight">Change my password</h3>
          <p className={`mb-4 ${noteCls}`}>Other signed-in sessions will be signed out. Use a unique password and turn on 2FA.</p>
          <form className="space-y-3" onSubmit={async (e) => {
            e.preventDefault();
            if (pw.next.length < 8) { setMsg({ kind: "err", text: "New password must be at least 8 characters." }); return; }
            if (pw.next !== pw.confirm) { setMsg({ kind: "err", text: "New passwords do not match." }); return; }
            const res = await run("pw", () => api.changePassword(pw.current, pw.next), "Password changed.");
            if (res) setPw({ current: "", next: "", confirm: "" });
          }}>
            <label className="block"><span className={labelCls}>Current password</span>
              <input required type="password" value={pw.current} onChange={(e) => setPw({ ...pw, current: e.target.value })} className={inputCls} autoComplete="current-password" /></label>
            <label className="block"><span className={labelCls}>New password (min 8 characters)</span>
              <input required type="password" minLength={8} value={pw.next} onChange={(e) => setPw({ ...pw, next: e.target.value })} className={inputCls} autoComplete="new-password" /></label>
            <label className="block"><span className={labelCls}>Confirm new password</span>
              <input required type="password" value={pw.confirm} onChange={(e) => setPw({ ...pw, confirm: e.target.value })} className={inputCls} autoComplete="new-password" /></label>
            <button className={btnPrimary} disabled={busy === "pw"}>{busy === "pw" ? "Changing…" : "Change password"}</button>
          </form>
        </section>
      </div>
    </div>
  );
}

export function PlatformSectionPage({ section, demo, go }: { section: string; demo: boolean; go: (p: string) => void }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, setBusy, run } = useRunner(demo, setMsg);
  const [webserver, setWebserver] = useState<Rec | null>(null);
  const [wsChoice, setWsChoice] = useState("nginx");
  const [wsDomain, setWsDomain] = useState("");
  const [wsPreview, setWsPreview] = useState("");
  const [ai, setAi] = useState<Rec | null>(null);
  const [providers, setProviders] = useState<Rec[]>([]);
  const [roles, setRoles] = useState<Rec[]>([]);
  const [sso, setSso] = useState<Rec | null>(null);
  const [loading, setLoading] = useState(!demo);

  const load = useCallback(async () => {
    const jobs: Promise<void>[] = [];
    if (section === "web-server" || section === "overview") {
      jobs.push(apiRequest("/api/v1/webserver").then((r) => {
        const d = unwrap(r); setWebserver(d);
        setWsChoice(pick(d, "web_server", "server", "current") || "nginx");
      }));
    }
    if (section === "ai-cloud" || section === "overview") {
      jobs.push(apiRequest("/api/v1/ai/settings").then((r) => setAi(unwrap(r))));
      jobs.push(apiRequest("/api/v1/cloud/providers").then((r) => setProviders(listOf(r, "providers"))));
    }
    if (section === "rbac-sso" || section === "overview") {
      jobs.push(apiRequest("/api/v1/rbac/roles").then((r) => setRoles(listOf(r, "roles"))));
      jobs.push(apiRequest("/api/v1/sso/settings").then((r) => setSso(unwrap(r))));
    }
    const settled = await Promise.allSettled(jobs);
    const failed = settled.find((r) => r.status === "rejected") as PromiseRejectedResult | undefined;
    if (failed && !isMissing(failed.reason)) setMsg({ kind: "err", text: errText(failed.reason) });
  }, [section]);
  useEffect(() => {
    if (demo) return;
    load().finally(() => setLoading(false));
  }, [demo, load]);

  const kv = (title: string, rows: [string, string][]) => (
    <section className={`${card} p-5`}>
      <h3 className="mb-3 text-[15px] font-extrabold tracking-tight">{title}</h3>
      <dl className="space-y-2 text-[13.5px]">
        {rows.map(([k, v]) => (
          <div key={k} className="flex flex-wrap gap-2 border-b border-slate-900/5 pb-2 last:border-0 dark:border-white/5">
            <dt className="w-[170px] shrink-0 font-bold text-slate-500 dark:text-slate-400">{k}</dt>
            <dd className="min-w-0 flex-1 break-all font-mono text-[12.5px]">{v || "—"}</dd>
          </div>
        ))}
      </dl>
    </section>
  );

  if (section === "install-command") {
    return <InstallCommandBuilder />;
  }

  if (section === "web-server") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <section className={`${card} p-5`}>
          <h3 className="mb-1 flex flex-wrap items-center gap-2 text-[15px] font-extrabold tracking-tight">
            Web server {webserver && <Badge tone="teal">{pick(webserver, "web_server", "server", "current") || "reported"}</Badge>}</h3>
          <p className={`mb-4 ${noteCls}`}>{loading ? "Loading web-server settings…"
            : webserver ? pick(webserver, "note", "message") || "Nginx is the tested default. Switching regenerates vhosts — preview first."
            : "Web-server endpoint unavailable on this backend (GET /webserver)."}</p>
          <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
            e.preventDefault();
            if (!window.confirm(`Switch the web server to ${wsChoice}? Vhosts are regenerated; test your sites right after.`)) return;
            if (await run("ws-save", () => apiRequest("/api/v1/webserver", "PUT", { web_server: wsChoice }),
              `Web server set to ${wsChoice}.`)) await load();
          }}>
            <label className="min-w-[200px]"><span className={labelCls}>Web server</span>
              <select value={wsChoice} onChange={(e) => setWsChoice(e.target.value)} className={inputCls}>
                <option value="nginx">Nginx</option>
                <option value="apache">Apache</option>
              </select></label>
            <button className={btnPrimary} disabled={busy === "ws-save" || !webserver}>{busy === "ws-save" ? "Saving…" : "Save web server"}</button>
          </form>
          <form className="mt-5 flex flex-wrap items-end gap-3 border-t border-slate-900/5 pt-4 dark:border-white/10" onSubmit={async (e) => {
            e.preventDefault();
            if (demo) { setMsg(DEMO_MSG); return; }
            setBusy("ws-preview"); setMsg(null);
            try {
              const r = unwrap(await apiRequest("/api/v1/webserver/preview", "POST", { web_server: wsChoice, domain: wsDomain.trim() }));
              setWsPreview(pick(r, "config", "preview", "vhost") || JSON.stringify(r, null, 2));
            } catch (err) { setMsg({ kind: "err", text: errText(err) }); }
            finally { setBusy(""); }
          }}>
            <label className="min-w-[240px] flex-1"><span className={labelCls}>Preview vhost for domain</span>
              <input required value={wsDomain} onChange={(e) => setWsDomain(e.target.value)} placeholder="example.com" className={inputCls} /></label>
            <button className={btnGhost} disabled={busy === "ws-preview"}>{busy === "ws-preview" ? "Generating…" : "Preview config"}</button>
          </form>
          {wsPreview && <pre className={`${preCls} mt-4`}>{wsPreview}</pre>}
        </section>
      </div>
    );
  }

  if (section === "ai-cloud") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <div className="grid gap-4 lg:grid-cols-2">
          {kv("AI assistant", [
            ["Configured", ai ? String(pickBool(ai, "configured", "enabled") ?? "reported") : loading ? "loading…" : "unavailable"],
            ["Base URL", ai ? pick(ai, "base_url", "url") : ""],
            ["Model", ai ? pick(ai, "model") : ""],
            ["API key", ai && pickBool(ai, "api_key_set", "configured") ? "saved server-side (never shown)" : "not set"],
          ])}
          <section className={`${card} p-5`}>
            <h3 className="mb-3 text-[15px] font-extrabold tracking-tight">Cloud providers</h3>
            {providers.length ? (
              <ul className="divide-y divide-slate-900/5 dark:divide-white/5">
                {providers.map((p, i) => (
                  <li key={i} className="flex flex-wrap items-center gap-2 py-2.5 text-[13.5px]">
                    <StockIcon slug="cloud" size={24} />
                    <span className="font-bold">{pick(p, "name", "provider", "id")}</span>
                    <Badge tone={pickBool(p, "configured", "connected") ? "green" : "slate"}>
                      {pickBool(p, "configured", "connected") ? "connected" : "not connected"}</Badge>
                  </li>
                ))}
              </ul>
            ) : <p className={noteCls}>{demo ? "No providers in demo mode." : loading ? "Loading providers…" : "No cloud providers reported by this backend."}</p>}
            <p className={`mt-3 ${noteCls}`}>Provider tokens are write-only and stored server-side. Creating cloud servers stays in Platform until provisioning is proven on a real account.</p>
          </section>
        </div>
      </div>
    );
  }

  if (section === "rbac-sso") {
    return (
      <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
        <div className="grid gap-4 lg:grid-cols-2">
          <section className={`${card} p-5`}>
            <h3 className="mb-3 text-[15px] font-extrabold tracking-tight">Custom roles (RBAC)</h3>
            {roles.length ? (
              <ul className="divide-y divide-slate-900/5 dark:divide-white/5">
                {roles.map((r, i) => (
                  <li key={i} className="flex flex-wrap items-center gap-2 py-2.5 text-[13.5px]">
                    <span className="font-bold">{pick(r, "name", "id")}</span>
                    <span className="text-slate-500 dark:text-slate-400">
                      {strList(r.permissions).length ? `${strList(r.permissions).length} permissions` : pick(r, "description")}</span>
                  </li>
                ))}
              </ul>
            ) : <p className={noteCls}>{demo ? "No roles in demo mode." : loading ? "Loading roles…" : "No custom roles yet — built-in super admin / reseller / customer roles apply."}</p>}
          </section>
          {kv("Single sign-on (SSO)", [
            ["Enabled", sso ? String(pickBool(sso, "enabled") ?? "reported") : loading ? "loading…" : "unavailable"],
            ["Issuer", sso ? pick(sso, "issuer", "issuer_url", "discovery_url") : ""],
            ["Client ID", sso ? pick(sso, "client_id") : ""],
            ["Redirect URI", sso ? pick(sso, "redirect_uri") : ""],
          ])}
        </div>
        <p className={warnCls}>Keep local admin login enabled while testing SSO, so a wrong IdP setting cannot lock you out.</p>
      </div>
    );
  }

  /* overview */
  const cards = [
    { title: "PHP Manager", sub: "Install PHP versions and extensions, rebuild pools", icon: "php", page: "platform:php-manager" },
    { title: "Web Server", sub: webserver ? `Current: ${pick(webserver, "web_server", "server", "current") || "reported"}` : "Nginx / Apache choice + preview", icon: "nginx", page: "platform:web-server" },
    { title: "AI & Cloud", sub: ai && pickBool(ai, "configured", "enabled") ? "AI configured" : "AI assistant and cloud providers", icon: "cloud", page: "platform:ai-cloud" },
    { title: "Roles & SSO", sub: `${roles.length} custom role${roles.length === 1 ? "" : "s"} · SSO ${sso && pickBool(sso, "enabled") ? "on" : "off"}`, icon: "locked-key", page: "platform:rbac-sso" },
    { title: "IP Management", sub: "Shared & dedicated IPs, assign to accounts, rDNS", icon: "network-nodes", page: "platform:ip-management" },
    { title: "Platform & Security", sub: "mTLS, store backend, plugin signing", icon: "shield", page: "platform-v9" },
    { title: "Install Command", sub: "Pick features — Docker, Node, Fail2ban, ClamAV — copy the command", icon: "terminal", page: "platform:install-command" },
  ];
  return (
    <div className="space-y-4"><Banner msg={msg} />{demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
        {cards.map((x) => (
          <button key={x.page} onClick={() => go(x.page)}
            className={`${card} flex items-start gap-3 p-5 text-left transition hover:-translate-y-0.5 hover:ring-mint-500/40`}>
            <StockIcon slug={x.icon} size={40} />
            <span className="min-w-0 flex-1">
              <span className="block text-[15px] font-extrabold tracking-tight">{x.title}</span>
              <span className={`mt-0.5 block ${noteCls}`}>{x.sub}</span>
            </span>
            <span aria-hidden className="text-slate-400">→</span>
          </button>
        ))}
      </div>
    </div>
  );
}
