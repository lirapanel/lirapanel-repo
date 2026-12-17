// SPDX-License-Identifier: AGPL-3.0-only
// rc3 redesign pages: Websites (stats, search/filter/sort, rich cards,
// add-website wizard, per-site actions) and a full File Manager (toolbar,
// drag-and-drop upload, shortcuts, grid/list, multi-select, context
// actions, rename/copy/move/zip/unzip/chmod, editor, image preview,
// properties). Light/day default on both; dark only when user-selected.
//
// Backend contract used (existing + rc3 file ops):
//   GET/POST /websites, POST /websites/{id}/suspend|activate|ssl|
//   php-version|php-settings|wordpress|logs|usage, POST /backups
//   GET /websites/{id}/files?path=  entries: name/path/is_dir/size/
//     modified_at (or modified) / mode (optional)
//   POST files/upload|mkdir|content|create|rename|move|copy|zip|unzip|chmod
//   DELETE files?path=   GET files/content|download?path=
// Unknown-field rejection on the API means request bodies send ONLY the
// documented fields. Every failure is shown as a toast, never silent.
import {
  useCallback, useEffect, useMemo, useRef, useState,
  type FormEvent, type MouseEvent as ReactMouseEvent, type ReactNode,
} from "react";
import {
  api, demoAccounts, demoFiles, demoPlans,
  type Account, type FileEntry, type PanelRole, type Plan, type Server, type Website,
} from "./api";
import { StockIcon } from "./stock-icons";
import {
  WebsiteAccessPanel, extractWebsiteAccess, mergeAccess,
  type WebsiteAccess, type WordPressState,
} from "./pages-rc6";
import {
  Badge, ConfirmModal, DEMO_TEXT, EmptyState, Modal, PageHeader, SearchInput,
  StatStrip, Toasts, btnAccent, btnDanger, btnGhost, btnPrimary, card,
  errText, fmtBytes, fmtDate, inputCls, labelCls, noteCls, statusTone,
  tdCls, thCls, useToasts,
} from "./ui";

const PHP_VERSIONS = ["8.4", "8.3", "8.2", "8.1"];
const DOMAIN_RE = /^(?=.{4,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$/i;

/* ===================================================================== */
/* Websites                                                              */
/* ===================================================================== */

type SiteSort = "domain" | "disk" | "status" | "php";
type SiteFilter = "all" | "active" | "suspended" | "ssl" | "no-ssl" | "wordpress";

export function WebsitesPage({ websites, servers, demo, refresh, goFiles, go, role = "super_admin" }: {
  websites: Website[]; servers: Server[]; demo: boolean;
  refresh: () => Promise<void>; goFiles: (id: string) => void; go: (page: string) => void;
  role?: PanelRole;
}) {
  // rc5: customers/resellers see domain/status/PHP/SSL/disk only — no
  // owner or server selects, no raw owner/server IDs. Creation sends no
  // owner_id/server_id (backend defaults to self + local server).
  const isAdmin = role === "super_admin";
  const isCustomer = role === "customer";
  const toast = useToasts();
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<SiteFilter>("all");
  const [sort, setSort] = useState<SiteSort>("domain");
  const [view, setView] = useState<"cards" | "table">("cards");
  const [busy, setBusy] = useState("");
  const [showAdd, setShowAdd] = useState(false);
  const [sslFor, setSslFor] = useState<Website | null>(null);
  const [phpFor, setPhpFor] = useState<Website | null>(null);
  const [wpFor, setWpFor] = useState<Website | null>(null);
  const [logsFor, setLogsFor] = useState<Website | null>(null);
  const [deleteFor, setDeleteFor] = useState<Website | null>(null);
  const [deleteFiles, setDeleteFiles] = useState(false);
  const [owners, setOwners] = useState<Account[]>(demo && isAdmin ? demoAccounts : []);

  useEffect(() => {
    if (demo || !isAdmin) return; // non-admin: no owner list needed
    api.accounts().then((r) => setOwners(r.data ?? [])).catch(() => undefined);
  }, [demo, isAdmin]);

  const ownerName = (w: Website) =>
    owners.find((a) => a.id === w.owner_id)?.name ?? (w.owner_id ? w.owner_id : "Server admin");
  const serverName = (id: string) => servers.find((s) => s.id === id)?.name ?? (id || "this server");

  const stats = useMemo(() => ({
    total: websites.length,
    active: websites.filter((w) => w.status === "active").length,
    suspended: websites.filter((w) => w.status === "suspended").length,
    ssl: websites.filter((w) => w.ssl).length,
    wp: websites.filter((w) => w.wordpress).length,
    diskMb: websites.reduce((n, w) => n + (w.disk_mb ?? 0), 0),
  }), [websites]);

  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    const list = websites.filter((w) => {
      if (q && !`${w.domain} ${isAdmin ? ownerName(w) : ""} ${w.php_version} ${w.status}`.toLowerCase().includes(q)) return false;
      switch (filter) {
        case "active": return w.status === "active";
        case "suspended": return w.status === "suspended";
        case "ssl": return !!w.ssl;
        case "no-ssl": return !w.ssl;
        case "wordpress": return !!w.wordpress;
        default: return true;
      }
    });
    return [...list].sort((a, b) => {
      switch (sort) {
        case "disk": return (b.disk_mb ?? 0) - (a.disk_mb ?? 0);
        case "status": return a.status.localeCompare(b.status) || a.domain.localeCompare(b.domain);
        case "php": return b.php_version.localeCompare(a.php_version) || a.domain.localeCompare(b.domain);
        default: return a.domain.localeCompare(b.domain);
      }
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [websites, query, filter, sort, owners]);

  async function run(key: string, fn: () => Promise<{ message?: string }>, okText: string): Promise<boolean> {
    if (demo) { toast.err(DEMO_TEXT); return false; }
    setBusy(key);
    try {
      const res = await fn();
      await refresh().catch(() => undefined);
      toast.ok(res?.message || okText);
      return true;
    } catch (e) {
      toast.err(errText(e));
      return false;
    } finally { setBusy(""); }
  }

  const actions = (w: Website): ReactNode => (
    <div className="flex flex-wrap gap-1.5">
      <a className={btnGhost} href={`${w.ssl ? "https" : "http"}://${w.domain}`} target="_blank" rel="noreferrer">↗ Visit</a>
      <button className={btnGhost} onClick={() => goFiles(w.id)}>Files</button>
      <button className={btnGhost} onClick={() => setSslFor(w)}>{w.ssl ? "SSL" : "Issue SSL"}</button>
      <button className={btnGhost} onClick={() => setPhpFor(w)}>PHP {w.php_version}</button>
      <button className={btnGhost} onClick={() => setWpFor(w)}>WordPress</button>
      {w.wordpress && <a className={btnGhost} href={`${w.ssl ? "https" : "http"}://${w.domain}/wp-admin`} target="_blank" rel="noreferrer">wp-admin ↗</a>}
      <button className={btnGhost} disabled={busy === `bk-${w.id}`}
        onClick={() => run(`bk-${w.id}`, () => api.createBackup(w.id), `Backup created for ${w.domain}.`)}>
        {busy === `bk-${w.id}` ? "Backing up…" : "Backup"}</button>
      <button className={btnGhost} onClick={() => setLogsFor(w)}>Logs</button>
      {w.status === "suspended" ? (
        <button className={btnGhost} disabled={busy === `act-${w.id}`}
          onClick={() => run(`act-${w.id}`, () => api.activateWebsite(w.id), `${w.domain} activated.`)}>
          {busy === `act-${w.id}` ? "…" : "Activate"}</button>
      ) : (
        <button className={btnGhost} disabled={busy === `sus-${w.id}`}
          onClick={() => run(`sus-${w.id}`, () => api.suspendWebsite(w.id), `${w.domain} suspended.`)}>
          {busy === `sus-${w.id}` ? "…" : "Suspend"}</button>
      )}
      {!isCustomer && <button className={btnDanger} onClick={() => { setDeleteFor(w); setDeleteFiles(false); }}>Delete</button>}
    </div>
  );

  const filterBtn = (id: SiteFilter, label: string, count?: number) => (
    <button key={id} onClick={() => setFilter(id)} aria-pressed={filter === id}
      className={`rounded-full px-3 py-1.5 text-[12.5px] font-semibold ring-1 transition ${
        filter === id
          ? "bg-[#0b1424] text-white ring-[#0b1424] dark:bg-slate-100 dark:text-slate-900 dark:ring-slate-100"
          : "bg-white text-slate-600 ring-slate-900/10 hover:bg-sand-100 dark:bg-white/[.04] dark:text-slate-300 dark:ring-white/15 dark:hover:bg-white/10"}`}>
      {label}{count !== undefined ? ` · ${count}` : ""}
    </button>
  );

  return (
    <div className="space-y-4">
      <Toasts toasts={toast.toasts} dismiss={toast.dismiss} />
      <PageHeader icon="laptop" title="Websites"
        sub={isAdmin ? "Every site on this server — domain, PHP, SSL, disk and one-click actions." : "Your websites — domain, PHP, SSL, disk and one-click actions."}
        actions={<>
          <button className={btnGhost} onClick={() => go("domains")}>Domains</button>
          <button className={btnAccent} onClick={() => setShowAdd(true)}>+ Add website</button>
        </>} />

      <StatStrip items={[
        { label: "Websites", value: String(stats.total), sub: `${stats.active} active${stats.suspended ? ` · ${stats.suspended} suspended` : ""}`, icon: "laptop" },
        { label: "With SSL (HTTPS)", value: `${stats.ssl} / ${stats.total}`, sub: stats.total - stats.ssl > 0 ? `${stats.total - stats.ssl} without a certificate` : "All sites secured", icon: "letsencrypt" },
        { label: "WordPress sites", value: String(stats.wp), sub: "One-click install per site", icon: "wordpress" },
        { label: "Disk used by sites", value: fmtBytes(stats.diskMb * 1024 * 1024), sub: isAdmin ? `on ${servers[0]?.name ?? "this server"}` : "across your websites", icon: "data-backup" },
      ]} />

      <div className={`${card} flex flex-wrap items-center gap-2 px-4 py-3`}>
        <SearchInput value={query} onChange={setQuery} placeholder={isAdmin ? "Search domain, owner, PHP…" : "Search domain, PHP, status…"} />
        <div className="flex flex-wrap gap-1.5">
          {filterBtn("all", "All", stats.total)}
          {filterBtn("active", "Active", stats.active)}
          {filterBtn("suspended", "Suspended", stats.suspended)}
          {filterBtn("ssl", "SSL", stats.ssl)}
          {filterBtn("no-ssl", "No SSL", stats.total - stats.ssl)}
          {filterBtn("wordpress", "WordPress", stats.wp)}
        </div>
        <div className="ml-auto flex items-center gap-2">
          <label className="flex items-center gap-1.5 text-[12.5px] font-semibold text-slate-500 dark:text-slate-400">
            Sort
            <select value={sort} onChange={(e) => setSort(e.target.value as SiteSort)}
              className="rounded-lg bg-white px-2 py-1.5 text-[12.5px] font-semibold ring-1 ring-slate-900/10 outline-none dark:bg-white/[.05] dark:ring-white/15 dark:text-slate-100">
              <option value="domain">Domain A–Z</option>
              <option value="disk">Disk usage</option>
              <option value="status">Status</option>
              <option value="php">PHP version</option>
            </select>
          </label>
          <div className="flex overflow-hidden rounded-lg ring-1 ring-slate-900/10 dark:ring-white/15" role="group" aria-label="View">
            {(["cards", "table"] as const).map((v) => (
              <button key={v} onClick={() => setView(v)} aria-pressed={view === v}
                className={`px-3 py-1.5 text-[12.5px] font-semibold capitalize transition ${
                  view === v ? "bg-[#0b1424] text-white dark:bg-slate-100 dark:text-slate-900" : "bg-white text-slate-600 hover:bg-sand-100 dark:bg-white/[.04] dark:text-slate-300"}`}>
                {v === "cards" ? "▦ Cards" : "☰ Table"}
              </button>
            ))}
          </div>
        </div>
      </div>

      {websites.length === 0 ? (
        <section className={card}>
          <EmptyState icon="laptop" title="No websites yet"
            sub={isAdmin ? "Add your first domain and LiraPanel creates the web root, Nginx vhost and PHP pool on this server. Point the domain's DNS A record here first." : "Add your first domain and your web root and PHP pool are created for it. Point the domain's DNS A record to your hosting server first."}
            action={<>
              <button className={btnAccent} onClick={() => setShowAdd(true)}>+ Add your first website</button>
              <button className={btnGhost} onClick={() => go("domains")}>How domains work</button>
            </>} />
        </section>
      ) : shown.length === 0 ? (
        <section className={card}>
          <EmptyState icon="magnifier" title="No websites match"
            sub={`Nothing matches “${query.trim()}” with the current filter.`}
            action={<button className={btnGhost} onClick={() => { setQuery(""); setFilter("all"); }}>Clear search & filter</button>} />
        </section>
      ) : view === "cards" ? (
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {shown.map((w) => (
            <article key={w.id} className={`${card} flex flex-col p-5 transition hover:ring-mint-500/40`}>
              <div className="flex items-start gap-3">
                <span className="grid h-12 w-12 shrink-0 place-items-center rounded-xl bg-sand-100 ring-1 ring-slate-900/[.05] dark:bg-white/[.05] dark:ring-white/10">
                  <StockIcon slug={w.wordpress ? "wordpress" : "globe"} size={34} />
                </span>
                <div className="min-w-0 flex-1">
                  <a href={`${w.ssl ? "https" : "http"}://${w.domain}`} target="_blank" rel="noreferrer"
                    className="block truncate text-[15.5px] font-extrabold tracking-tight hover:text-pine-700 hover:underline dark:hover:text-mint-400">
                    {w.domain}
                  </a>
                  <p className="truncate text-[12.5px] text-slate-500 dark:text-slate-400">
                    {isAdmin ? `${ownerName(w)} · ${serverName(w.server_id)}` : w.wordpress ? "WordPress website" : "Your website"}
                  </p>
                </div>
                <Badge tone={statusTone(w.status)}>● {w.status}</Badge>
              </div>

              <div className="mt-3.5 flex flex-wrap gap-1.5">
                {w.ssl ? <Badge tone="green">🔒 HTTPS</Badge> : <Badge tone="amber">No SSL</Badge>}
                <Badge tone="blue">PHP {w.php_version}</Badge>
                {w.wordpress && <Badge tone="violet">WordPress</Badge>}
                {w.kind && w.kind !== "primary" && <Badge tone="teal">{w.kind}</Badge>}
                {!!w.aliases?.length && <Badge>{w.aliases.length} alias{w.aliases.length === 1 ? "" : "es"}</Badge>}
              </div>

              <dl className="mt-4 grid grid-cols-3 gap-2 border-t border-slate-900/5 pt-3.5 text-center dark:border-white/10">
                <div><dt className="text-[10.5px] font-bold uppercase tracking-wider text-slate-400">Disk</dt>
                  <dd className="text-[13.5px] font-bold tabular-nums">{fmtBytes((w.disk_mb ?? 0) * 1024 * 1024)}</dd></div>
                <div><dt className="text-[10.5px] font-bold uppercase tracking-wider text-slate-400">PHP memory</dt>
                  <dd className="text-[13.5px] font-bold tabular-nums">{w.php_memory_mb ? `${w.php_memory_mb} MB` : "default"}</dd></div>
                <div><dt className="text-[10.5px] font-bold uppercase tracking-wider text-slate-400">Upload limit</dt>
                  <dd className="text-[13.5px] font-bold tabular-nums">{w.php_upload_mb ? `${w.php_upload_mb} MB` : "default"}</dd></div>
              </dl>

              <div className="mt-4 border-t border-slate-900/5 pt-3.5 dark:border-white/10">{actions(w)}</div>
            </article>
          ))}
        </div>
      ) : (
        <section className={`${card} overflow-hidden`}>
          <div className="overflow-x-auto">
            <table className="w-full min-w-[920px] text-left text-[13.5px]">
              <thead><tr className="border-b border-slate-900/[.06] bg-slate-50 text-[11px] uppercase tracking-wider text-slate-400 dark:border-white/10 dark:bg-white/[.03]">
                {(isAdmin ? ["Domain", "Owner", "Server", "PHP", "SSL", "Disk", "Status", "Actions"] : ["Domain", "PHP", "SSL", "Disk", "Status", "Actions"]).map((c) => <th key={c} className={thCls}>{c}</th>)}
              </tr></thead>
              <tbody>
                {shown.map((w) => (
                  <tr key={w.id} className="border-b border-slate-900/5 last:border-0 dark:border-white/5">
                    <td className={`${tdCls} font-bold`}>
                      <span className="flex items-center gap-2">
                        <StockIcon slug={w.wordpress ? "wordpress" : "globe"} size={22} />
                        <a className="hover:text-pine-700 hover:underline dark:hover:text-mint-400"
                          href={`${w.ssl ? "https" : "http"}://${w.domain}`} target="_blank" rel="noreferrer">{w.domain}</a>
                        {w.wordpress && <Badge tone="violet">WP</Badge>}
                      </span>
                    </td>
                    {isAdmin && <td className={`${tdCls} text-slate-500 dark:text-slate-400`}>{ownerName(w)}</td>}
                    {isAdmin && <td className={`${tdCls} text-slate-500 dark:text-slate-400`}>{serverName(w.server_id)}</td>}
                    <td className={tdCls}><Badge tone="blue">PHP {w.php_version}</Badge></td>
                    <td className={tdCls}>{w.ssl ? <Badge tone="green">🔒 HTTPS</Badge> : <Badge tone="amber">No SSL</Badge>}</td>
                    <td className={`${tdCls} tabular-nums`}>{fmtBytes((w.disk_mb ?? 0) * 1024 * 1024)}</td>
                    <td className={tdCls}><Badge tone={statusTone(w.status)}>{w.status}</Badge></td>
                    <td className={tdCls}>{actions(w)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}

      {showAdd && (
        <AddWebsiteWizard demo={demo} owners={isAdmin ? owners : []} servers={isAdmin ? servers : []} role={role} toast={toast} go={go} goFiles={goFiles}
          onClose={() => setShowAdd(false)}
          onDone={async () => { await refresh().catch(() => undefined); }} />
      )}
      {sslFor && <SslModal site={sslFor} busy={busy === `ssl-${sslFor.id}`} onClose={() => setSslFor(null)}
        onSubmit={async (email) => { if (await run(`ssl-${sslFor.id}`, () => api.issueSSL(sslFor.id, email), `SSL issued for ${sslFor.domain}.`)) setSslFor(null); }} />}
      {phpFor && <PhpModal site={phpFor} demo={demo} toast={toast} onClose={() => setPhpFor(null)}
        onDone={async () => { setPhpFor(null); await refresh().catch(() => undefined); }} />}
      {wpFor && <WordPressModal site={wpFor} demo={demo} toast={toast} go={go} goFiles={goFiles} onClose={() => setWpFor(null)}
        onDone={async () => { setWpFor(null); await refresh().catch(() => undefined); }} />}
      {logsFor && <LogsModal site={logsFor} demo={demo} toast={toast} onClose={() => setLogsFor(null)} />}
      {deleteFor && (
        <ConfirmModal title={`Delete ${deleteFor.domain}?`} confirmLabel="Delete website" busy={busy === `del-${deleteFor.id}`}
          body="The Nginx vhost and PHP pool for this website will be removed. This cannot be undone — take a backup first if you need the site."
          onCancel={() => setDeleteFor(null)}
          onConfirm={async () => {
            if (await run(`del-${deleteFor.id}`, () => api.deleteWebsite(deleteFor.id, deleteFiles), `${deleteFor.domain} deleted.`)) setDeleteFor(null);
          }}>
          <label className="mt-4 flex cursor-pointer items-center gap-2.5 rounded-lg bg-sand-100 px-3.5 py-3 text-[13.5px] font-medium dark:bg-white/[.05]">
            <input type="checkbox" checked={deleteFiles} onChange={(e) => setDeleteFiles(e.target.checked)} className="h-4 w-4 accent-red-600" />
            Also delete the website files from disk
          </label>
        </ConfirmModal>
      )}
    </div>
  );
}

/* ---- add-website wizard ---- */
function AddWebsiteWizard({ demo, owners, servers, toast, onClose, onDone, role = "super_admin", go, goFiles }: {
  demo: boolean; owners: Account[]; servers: Server[];
  toast: ReturnType<typeof useToasts>; onClose: () => void; onDone: () => Promise<void>;
  role?: PanelRole; go?: (page: string) => void; goFiles?: (id: string) => void;
}) {
  const isAdmin = role === "super_admin";
  const [step, setStep] = useState(1);
  const [domain, setDomain] = useState("");
  const [ownerId, setOwnerId] = useState("");
  const [planId, setPlanId] = useState("");
  const [plans, setPlans] = useState<Plan[]>(demo && isAdmin ? demoPlans : []);
  const [php, setPhp] = useState("8.3");
  const [ssl, setSsl] = useState(true);
  const [sslEmail, setSslEmail] = useState("");
  const [wordpress, setWordpress] = useState(false);
  const [wpEmail, setWpEmail] = useState("");
  const [wpUser, setWpUser] = useState("admin");
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState("");
  const [created, setCreated] = useState<{ access: WebsiteAccess; wordpress: WordPressState; websiteId: string } | null>(null);
  const [wpRetryBusy, setWpRetryBusy] = useState(false);
  const clean = domain.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/.*$/, "");
  const domainOk = DOMAIN_RE.test(clean);
  const owner = owners.find((a) => a.id === ownerId);

  useEffect(() => {
    if (demo || !isAdmin) return;
    api.plans().then((r) => setPlans(r.data ?? [])).catch(() => undefined);
  }, [demo, isAdmin]);

  async function installWp(siteId: string, base: WebsiteAccess): Promise<{ access: WebsiteAccess; wordpress: WordPressState }> {
    const r = await api.installWordPress(siteId, {
      title: clean, admin_user: wpUser.trim() || "admin",
      admin_email: wpEmail.trim() || owner?.email || `admin@${clean}`,
    });
    const parsed = extractWebsiteAccess(r, { ...base, wpUsername: wpUser.trim() || "admin" });
    return {
      access: mergeAccess(base, parsed.access),
      wordpress: parsed.wordpress.status ? parsed.wordpress : { status: "installed", error: "" },
    };
  }

  async function create() {
    if (demo) { toast.err(DEMO_TEXT); return; }
    setBusy(true);
    try {
      setProgress(`Creating website ${clean} — web root, Nginx vhost and PHP ${php} pool…`);
      const res = await api.createWebsite(clean, php,
        isAdmin ? ownerId || undefined : undefined,
        isAdmin ? servers[0]?.id : undefined);
      const site = res.data;
      let parsed = extractWebsiteAccess(res, {
        domain: clean, phpVersion: php,
        sslStatus: ssl ? "issuing…" : "not issued yet",
      });
      let access = parsed.access;
      let wpState: WordPressState = parsed.wordpress;
      toast.ok(res.message || `Website ${clean} created.`);
      // Refresh the websites list behind the wizard right away.
      await onDone().catch(() => undefined);
      if (isAdmin && ownerId && planId && owner?.plan_id !== planId) {
        try {
          await api.patchAccount(ownerId, { plan_id: planId });
          toast.ok(`Plan applied to ${owner?.name ?? "customer"}.`);
        } catch (e) { toast.err(`Website created, but applying the plan failed: ${errText(e)}`); }
      }
      if (ssl && site?.id) {
        setProgress(`Website created. Issuing free SSL certificate for ${clean}…`);
        try {
          const r = await api.issueSSL(site.id, sslEmail.trim() || owner?.email || `admin@${clean}`);
          access = mergeAccess(access, extractWebsiteAccess(r, { sslStatus: "active (HTTPS)", siteUrl: `https://${clean}` }).access);
          if (!/active/i.test(access.sslStatus)) access = { ...access, sslStatus: "active (HTTPS)", siteUrl: `https://${clean}` };
          toast.ok(r.message || `SSL issued for ${clean}.`);
        } catch (e) {
          access = { ...access, sslStatus: "not issued yet — DNS may not point here" };
          toast.err(`Website created, but SSL failed (DNS may not point here yet): ${errText(e)}`);
        }
      }
      if (wordpress && site?.id) {
        setProgress(`Installing WordPress on ${clean} — database, wp-config and admin user…`);
        try {
          const done = await installWp(site.id, access);
          access = done.access; wpState = done.wordpress;
          toast.ok(`WordPress installed on ${clean}.`);
        } catch (e) {
          wpState = { status: "failed", error: errText(e) };
          toast.err(`Website created, but WordPress install failed: ${errText(e)}`);
        }
      }
      setProgress("");
      setCreated({ access, wordpress: wpState, websiteId: site?.id ?? "" });
      setStep(4);
      await onDone().catch(() => undefined);
    } catch (e) {
      setProgress("");
      toast.err(errText(e));
    } finally { setBusy(false); }
  }
  // onDone = refresh the websites list only; the wizard stays open on the
  // success step until the user clicks Done (onClose).

  const stepDot = (n: number, label: string) => (
    <span key={n} className="flex items-center gap-1.5">
      <span className={`grid h-6 w-6 place-items-center rounded-full text-[11.5px] font-extrabold ${
        step >= n ? "bg-pine-700 text-white dark:bg-mint-500 dark:text-[#06231f]" : "bg-sand-200 text-slate-500 dark:bg-white/10 dark:text-slate-400"}`}>{n}</span>
      <span className={`text-[12.5px] font-bold ${step >= n ? "" : "text-slate-400"}`}>{label}</span>
      {n < 3 && <span className="mx-1 h-px w-6 bg-slate-300 dark:bg-white/15" aria-hidden />}
    </span>
  );
  const toggle = (checked: boolean, set: (v: boolean) => void, title: string, sub: string, icon: string) => (
    <label className={`flex cursor-pointer items-center gap-3 rounded-xl px-4 py-3 ring-1 transition ${
      checked ? "bg-teal-500/[.07] ring-mint-500/50" : "bg-white ring-slate-900/10 hover:bg-sand-50 dark:bg-white/[.03] dark:ring-white/15"}`}>
      <StockIcon slug={icon} size={30} />
      <span className="min-w-0 flex-1">
        <span className="block text-[13.5px] font-bold">{title}</span>
        <span className="block text-[12px] text-slate-500 dark:text-slate-400">{sub}</span>
      </span>
      <input type="checkbox" checked={checked} onChange={(e) => set(e.target.checked)} className="h-[18px] w-[18px] accent-teal-600" />
    </label>
  );

  return (
    <Modal wide title="Add website" sub={isAdmin ? "Web root, Nginx vhost and PHP pool are created on this server." : "Your web root and PHP pool are created for this domain."} onClose={onClose}>
      <div className="mb-5 flex flex-wrap items-center gap-2">{stepDot(1, isAdmin ? "Domain & owner" : "Domain")}{stepDot(2, "PHP & options")}{stepDot(3, "Review")}</div>

      {step === 1 && (
        <div className="space-y-4">
          <label className="block">
            <span className={labelCls}>Domain</span>
            <input autoFocus value={domain} onChange={(e) => setDomain(e.target.value)} placeholder="example.com"
              className={inputCls} aria-invalid={!!domain && !domainOk} />
            <span className={`mt-1.5 block text-[12px] ${domain && !domainOk ? "font-semibold text-red-600 dark:text-red-400" : "text-slate-500 dark:text-slate-400"}`}>
              {domain && !domainOk
                ? "Enter a valid domain like example.com or shop.example.com (no http://, no spaces)."
                : isAdmin ? `Point its DNS A record to ${servers[0]?.ip || "this server"} first — SSL needs that.`
                : "Point its DNS A record to your hosting server first — SSL needs that (ask your host for the IP if unsure)."}
            </span>
          </label>
          {isAdmin && (
          <div className="grid gap-4 sm:grid-cols-2">
            <label className="block">
              <span className={labelCls}>Customer (owner)</span>
              <select value={ownerId} onChange={(e) => setOwnerId(e.target.value)} className={inputCls}>
                <option value="">Server admin (me)</option>
                {owners.map((a) => <option key={a.id} value={a.id}>{a.name} — {a.email} ({a.role})</option>)}
              </select>
            </label>
            <label className="block">
              <span className={labelCls}>Hosting plan</span>
              <select value={planId} onChange={(e) => setPlanId(e.target.value)} className={inputCls} disabled={!ownerId}>
                <option value="">{ownerId ? "Keep customer's current plan" : "Choose a customer first"}</option>
                {plans.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} — {p.disk_mb ? `${(p.disk_mb / 1024).toFixed(0)} GB` : "unlimited"} disk, {p.max_websites || "∞"} sites
                  </option>
                ))}
              </select>
              <span className="mt-1.5 block text-[12px] text-slate-500 dark:text-slate-400">Applied to the customer's account.</span>
            </label>
          </div>)}
        </div>
      )}

      {step === 2 && (
        <div className="space-y-4">
          <div>
            <span className={labelCls}>PHP version</span>
            <div className="grid grid-cols-4 gap-2">
              {PHP_VERSIONS.map((v) => (
                <button key={v} type="button" onClick={() => setPhp(v)} aria-pressed={php === v}
                  className={`flex flex-col items-center gap-1 rounded-xl px-2 py-3 ring-1 transition ${
                    php === v ? "bg-teal-500/[.07] ring-2 ring-mint-500" : "bg-white ring-slate-900/10 hover:bg-sand-50 dark:bg-white/[.03] dark:ring-white/15"}`}>
                  <StockIcon slug="php" size={30} />
                  <span className="text-[13px] font-extrabold">PHP {v}</span>
                  {v === "8.3" && <span className="text-[10.5px] font-semibold text-slate-400">default</span>}
                </button>
              ))}
            </div>
            <p className={`mt-1.5 ${noteCls}`}>A version must be installed on the server; if it is not, creation tells you how to add it.</p>
          </div>
          {toggle(ssl, setSsl, "Free SSL certificate (Let's Encrypt)", "HTTPS from day one. Needs DNS pointing here.", "letsencrypt")}
          {ssl && (
            <label className="block">
              <span className={labelCls}>Email for certificate notices</span>
              <input type="email" value={sslEmail} onChange={(e) => setSslEmail(e.target.value)}
                placeholder={owner?.email || `admin@${clean || "example.com"}`} className={inputCls} />
            </label>
          )}
          {toggle(wordpress, setWordpress, "Install WordPress", "Database, wp-config and admin user created for you.", "wordpress")}
          {wordpress && (
            <div className="grid gap-4 sm:grid-cols-2">
              <label className="block"><span className={labelCls}>WordPress admin user</span>
                <input value={wpUser} onChange={(e) => setWpUser(e.target.value)} className={inputCls} /></label>
              <label className="block"><span className={labelCls}>WordPress admin email</span>
                <input type="email" value={wpEmail} onChange={(e) => setWpEmail(e.target.value)}
                  placeholder={owner?.email || `admin@${clean || "example.com"}`} className={inputCls} /></label>
            </div>
          )}
        </div>
      )}

      {step === 3 && (
        <dl className="grid grid-cols-2 gap-x-4 gap-y-3 rounded-xl bg-sand-100 px-4 py-4 text-[13.5px] dark:bg-white/[.04]">
          {(isAdmin ? [
            ["Domain", clean], ["Owner", owner ? `${owner.name} (${owner.email})` : "Server admin"],
            ["Plan", plans.find((p) => p.id === planId)?.name ?? "Customer's current plan"],
            ["Server", servers[0]?.name ?? "this server"], ["PHP", `PHP ${php}`],
            ["SSL", ssl ? "Let's Encrypt (free)" : "Not now — add it later"],
            ["WordPress", wordpress ? `Install (admin: ${wpUser || "admin"})` : "No"],
            ["Web root", `/var/www/${clean}/public_html`],
          ] : [
            ["Domain", clean], ["PHP", `PHP ${php}`],
            ["SSL", ssl ? "Let's Encrypt (free)" : "Not now — add it later"],
            ["WordPress", wordpress ? `Install (admin: ${wpUser || "admin"})` : "No"],
          ]).map(([k, v]) => (
            <div key={k}><dt className="text-[11px] font-bold uppercase tracking-wider text-slate-400">{k}</dt>
              <dd className="break-all font-semibold">{v}</dd></div>
          ))}
        </dl>
      )}

      {progress && (
        <p role="status" className="mt-5 rounded-xl bg-teal-500/10 px-4 py-3 text-[13.5px] font-semibold text-pine-800 ring-1 ring-mint-500/30 dark:text-mint-200">
          ⏳ {progress} Do not reload — this panel updates itself.
        </p>
      )}
      {step === 4 && created && (
        <div className="mt-1">
          <WebsiteAccessPanel access={created.access} wordpress={created.wordpress}
            go={go} goFiles={goFiles} websiteId={created.websiteId}
            retryBusy={wpRetryBusy}
            onRetryWordPress={created.websiteId ? async () => {
              setWpRetryBusy(true);
              try {
                const done = await installWp(created.websiteId, created.access);
                setCreated({ ...created, access: done.access, wordpress: done.wordpress });
                toast.ok(`WordPress installed on ${clean}.`);
                await onDone().catch(() => undefined);
              } catch (e) {
                setCreated({ ...created, wordpress: { status: "failed", error: errText(e) } });
                toast.err(`WordPress retry failed: ${errText(e)}`);
              } finally { setWpRetryBusy(false); }
            } : undefined}
            onDone={onClose} doneLabel="Done — back to websites" />
        </div>
      )}

      {step < 4 && (
      <div className="mt-6 flex items-center gap-2">
        <button className={btnGhost} onClick={onClose} disabled={busy}>Cancel</button>
        <div className="ml-auto flex gap-2">
          {step > 1 && <button className={btnGhost} onClick={() => setStep(step - 1)} disabled={busy}>← Back</button>}
          {step < 3
            ? <button className={btnPrimary} disabled={step === 1 && !domainOk} onClick={() => setStep(step + 1)}>Continue →</button>
            : <button className={btnAccent} disabled={busy || !domainOk} onClick={create}>
                {busy ? "Creating website…" : `Create ${clean}`}</button>}
        </div>
      </div>)}
    </Modal>
  );
}

function SslModal({ site, busy, onClose, onSubmit }: {
  site: Website; busy: boolean; onClose: () => void; onSubmit: (email: string) => Promise<void>;
}) {
  const [email, setEmail] = useState("");
  return (
    <Modal title={`${site.ssl ? "Renew" : "Issue"} SSL for ${site.domain}`}
      sub="Free Let's Encrypt certificate. The domain must already resolve to this server." onClose={onClose}>
      <form onSubmit={(e: FormEvent) => { e.preventDefault(); void onSubmit(email.trim()); }}>
        <label className="block"><span className={labelCls}>Email for certificate notices</span>
          <input type="email" required autoFocus value={email} onChange={(e) => setEmail(e.target.value)}
            placeholder={`admin@${site.domain}`} className={inputCls} /></label>
        <div className="mt-6 flex justify-end gap-2">
          <button type="button" className={btnGhost} onClick={onClose}>Cancel</button>
          <button className={btnPrimary} disabled={busy}>{busy ? "Issuing…" : "Issue certificate"}</button>
        </div>
      </form>
    </Modal>
  );
}

function PhpModal({ site, demo, toast, onClose, onDone }: {
  site: Website; demo: boolean; toast: ReturnType<typeof useToasts>;
  onClose: () => void; onDone: () => Promise<void>;
}) {
  const [version, setVersion] = useState(site.php_version || "8.3");
  const [memory, setMemory] = useState(String(site.php_memory_mb ?? 256));
  const [upload, setUpload] = useState(String(site.php_upload_mb ?? 64));
  const [exec, setExec] = useState(String(site.php_max_execution_seconds ?? 120));
  const [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    if (demo) { toast.err(DEMO_TEXT); return; }
    setBusy(true);
    try {
      if (version !== site.php_version) {
        const r = await api.switchPhpVersion(site.id, version);
        toast.ok(r.message || `${site.domain} now runs PHP ${version}.`);
      }
      const r = await api.phpSettings(site.id, {
        memory_mb: Number(memory) || 256, upload_mb: Number(upload) || 64,
        max_execution_seconds: Number(exec) || 120, phpinfo: !!site.phpinfo,
      });
      toast.ok(r.message || "PHP settings saved.");
      await onDone();
    } catch (err) { toast.err(errText(err)); }
    finally { setBusy(false); }
  }
  return (
    <Modal title={`PHP for ${site.domain}`} sub="Version switch regenerates the PHP-FPM pool and vhost." onClose={onClose}>
      <form onSubmit={save} className="space-y-4">
        <div>
          <span className={labelCls}>PHP version</span>
          <div className="grid grid-cols-4 gap-2">
            {PHP_VERSIONS.map((v) => (
              <button key={v} type="button" onClick={() => setVersion(v)} aria-pressed={version === v}
                className={`flex flex-col items-center gap-1 rounded-xl px-2 py-2.5 ring-1 transition ${
                  version === v ? "bg-teal-500/[.07] ring-2 ring-mint-500" : "bg-white ring-slate-900/10 hover:bg-sand-50 dark:bg-white/[.03] dark:ring-white/15"}`}>
                <StockIcon slug="php" size={26} /><span className="text-[12.5px] font-extrabold">{v}</span>
              </button>
            ))}
          </div>
        </div>
        <div className="grid grid-cols-3 gap-3">
          <label className="block"><span className={labelCls}>Memory (MB)</span>
            <input type="number" min={32} max={4096} value={memory} onChange={(e) => setMemory(e.target.value)} className={inputCls} /></label>
          <label className="block"><span className={labelCls}>Upload (MB)</span>
            <input type="number" min={1} max={2048} value={upload} onChange={(e) => setUpload(e.target.value)} className={inputCls} /></label>
          <label className="block"><span className={labelCls}>Max exec (sec)</span>
            <input type="number" min={5} max={3600} value={exec} onChange={(e) => setExec(e.target.value)} className={inputCls} /></label>
        </div>
        <div className="flex justify-end gap-2">
          <button type="button" className={btnGhost} onClick={onClose}>Cancel</button>
          <button className={btnPrimary} disabled={busy}>{busy ? "Saving…" : "Save PHP settings"}</button>
        </div>
      </form>
    </Modal>
  );
}

function WordPressModal({ site, demo, toast, onClose, onDone, go, goFiles }: {
  site: Website; demo: boolean; toast: ReturnType<typeof useToasts>;
  onClose: () => void; onDone: () => Promise<void>;
  go?: (page: string) => void; goFiles?: (id: string) => void;
}) {
  const [title, setTitle] = useState(site.domain);
  const [user, setUser] = useState("admin");
  const [email, setEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ access: WebsiteAccess; wordpress: WordPressState } | null>(null);
  const [error, setError] = useState("");
  async function install(e?: FormEvent) {
    e?.preventDefault();
    if (demo) { toast.err(DEMO_TEXT); return; }
    setBusy(true); setError("");
    try {
      const r = await api.installWordPress(site.id, { title, admin_user: user.trim(), admin_email: email.trim() });
      const parsed = extractWebsiteAccess(r, {
        domain: site.domain, phpVersion: site.php_version,
        sslStatus: site.ssl ? "active (HTTPS)" : "not issued yet", wpUsername: user.trim(),
      });
      if (!parsed.wordpress.status) parsed.wordpress = { status: "installed", error: "" };
      toast.ok(r.message || `WordPress installed on ${site.domain}.`);
      setResult(parsed);
    } catch (err) {
      setError(errText(err));
      toast.err(errText(err));
    } finally { setBusy(false); }
  }
  return (
    <Modal title={`WordPress on ${site.domain}`}
      sub={site.wordpress ? "WordPress is already marked installed — reinstalling overwrites core files." : "One-click install: database, wp-config and admin user."}
      onClose={onClose}>
      {result ? (
        <WebsiteAccessPanel access={result.access} wordpress={result.wordpress}
          go={go} goFiles={goFiles} websiteId={site.id}
          retryBusy={busy} onRetryWordPress={() => void install()}
          title={`WordPress installed on ${site.domain}`}
          onDone={() => void onDone()} doneLabel="Done" />
      ) : (
        <form onSubmit={install} className="space-y-4">
          {busy && <p role="status" className="rounded-xl bg-teal-500/10 px-4 py-3 text-[13.5px] font-semibold text-pine-800 ring-1 ring-mint-500/30 dark:text-mint-200">⏳ Installing WordPress on {site.domain}… database, wp-config and admin user. Do not reload.</p>}
          {error && <p role="alert" className="rounded-xl bg-red-500/10 px-4 py-3 text-[13.5px] font-medium text-red-700 ring-1 ring-red-600/25 dark:text-red-300"><b>WordPress status: failed.</b> {error} Fix the problem and retry — your entries are kept.</p>}
          <label className="block"><span className={labelCls}>Site title</span>
            <input value={title} onChange={(e) => setTitle(e.target.value)} className={inputCls} /></label>
          <div className="grid gap-4 sm:grid-cols-2">
            <label className="block"><span className={labelCls}>Admin username</span>
              <input required value={user} onChange={(e) => setUser(e.target.value)} className={inputCls} /></label>
            <label className="block"><span className={labelCls}>Admin email</span>
              <input type="email" required value={email} onChange={(e) => setEmail(e.target.value)}
                placeholder={`admin@${site.domain}`} className={inputCls} /></label>
          </div>
          <div className="flex justify-end gap-2">
            <button type="button" className={btnGhost} onClick={onClose}>Cancel</button>
            <button className={btnPrimary} disabled={busy}>{busy ? "Installing WordPress…" : error ? "↻ Retry WordPress install" : "Install WordPress"}</button>
          </div>
        </form>
      )}
    </Modal>
  );
}

function LogsModal({ site, demo, toast, onClose }: {
  site: Website; demo: boolean; toast: ReturnType<typeof useToasts>; onClose: () => void;
}) {
  const [type, setType] = useState<"error" | "access">("error");
  const [lines, setLines] = useState("");
  const [usage, setUsage] = useState("");
  const [loading, setLoading] = useState(false);
  const load = useCallback(async (t: "error" | "access") => {
    if (demo) { setLines("// Demo mode — connect the API to read real logs."); return; }
    setLoading(true);
    try {
      const [l, u] = await Promise.allSettled([api.websiteLogs(site.id, t), api.websiteUsage(site.id)]);
      if (l.status === "fulfilled") setLines(l.value.data?.lines || "(log is empty)");
      else { setLines(""); toast.err(errText(l.reason)); }
      if (u.status === "fulfilled") {
        const d = u.value.data;
        setUsage(`Disk ${fmtBytes((d?.disk_mb ?? 0) * 1024 * 1024)} · Bandwidth ${fmtBytes((d?.bandwidth_mb ?? 0) * 1024 * 1024)} · Requests ${d?.requests ?? 0}${d?.note ? ` · ${d.note}` : ""}`);
      }
    } finally { setLoading(false); }
  }, [demo, site.id, toast]);
  useEffect(() => { void load(type); }, [load, type]);
  return (
    <Modal wide title={`Logs — ${site.domain}`} sub={usage || "Last 200 lines from this server."} onClose={onClose}>
      <div className="mb-3 flex gap-1.5">
        {(["error", "access"] as const).map((t) => (
          <button key={t} onClick={() => setType(t)} aria-pressed={type === t}
            className={`rounded-full px-3 py-1.5 text-[12.5px] font-semibold capitalize ring-1 ${
              type === t ? "bg-[#0b1424] text-white ring-[#0b1424] dark:bg-slate-100 dark:text-slate-900"
                : "bg-white text-slate-600 ring-slate-900/10 dark:bg-white/[.04] dark:text-slate-300 dark:ring-white/15"}`}>
            {t} log
          </button>
        ))}
        <button className={`${btnGhost} ml-auto`} disabled={loading} onClick={() => void load(type)}>
          {loading ? "Loading…" : "↻ Refresh"}</button>
      </div>
      <pre className="nice-scroll max-h-[420px] overflow-auto whitespace-pre-wrap break-all rounded-xl bg-[#0a1517] p-4 font-mono text-[12px] leading-relaxed text-slate-100">
        {loading ? "Loading…" : lines || "(no log lines returned)"}
      </pre>
    </Modal>
  );
}

/* ===================================================================== */
/* File Manager                                                          */
/* ===================================================================== */

const TEXT_EXT = /\.(txt|php|html?|css|js|mjs|ts|tsx|jsx|json|xml|md|ini|conf|config|env|sql|csv|log|yml|yaml|toml|sh|py|rb|pl|svg|htaccess|gitignore)$/i;
const IMAGE_EXT = /\.(png|jpe?g|gif|webp|avif|bmp|ico|svg)$/i;
const ARCHIVE_EXT = /\.(zip|tar|gz|tgz|bz2|xz|7z|rar)$/i;
const isTextFile = (name: string) => TEXT_EXT.test(name) || name.startsWith(".");
const isImageFile = (name: string) => IMAGE_EXT.test(name);
const isArchive = (name: string) => ARCHIVE_EXT.test(name);

function fileIcon(e: FileEntry): string {
  if (e.is_dir) return "folder";
  const n = e.name.toLowerCase();
  if (n === "wp-config.php" || n.endsWith("config.php")) return "data-config";
  if (/\.(php)$/.test(n)) return "php";
  if (/\.(html?|xml)$/.test(n)) return "page";
  if (/\.(css|scss)$/.test(n)) return "palette";
  if (/\.(js|mjs|ts|tsx|jsx|json)$/.test(n)) return "terminal";
  if (IMAGE_EXT.test(n)) return "palette";
  if (ARCHIVE_EXT.test(n)) return "package";
  if (/\.(sql)$/.test(n)) return "database";
  if (/\.(log)$/.test(n)) return "scroll";
  if (/\.(md|txt)$/.test(n)) return "memo";
  if (n.startsWith(".")) return "gear";
  return "page";
}
function fileKind(e: FileEntry): string {
  if (e.is_dir) return "Folder";
  const ext = e.name.includes(".") ? e.name.split(".").pop()!.toUpperCase() : "";
  if (isImageFile(e.name)) return `${ext} image`;
  if (isArchive(e.name)) return `${ext} archive`;
  if (isTextFile(e.name)) return ext ? `${ext} text file` : "Text file";
  return ext ? `${ext} file` : "File";
}
/** mode may arrive as unix bits (420), an octal string ("644") or rwx text. */
function fmtMode(e: FileEntry): string {
  if (e.permissions) return e.permissions;
  const m = e.mode;
  if (m === undefined || m === null || m === "") return "—";
  if (typeof m === "string") return /^[0-7]{3,4}$/.test(m) ? m.padStart(4, "0").slice(-4) : m;
  const bits = m & 0o7777;
  return bits.toString(8).padStart(4, "0");
}
function rwxOf(e: FileEntry): string {
  const oct = fmtMode(e);
  if (!/^[0-7]{4}$/.test(oct)) return "";
  const map = ["---", "--x", "-w-", "-wx", "r--", "r-x", "rw-", "rwx"];
  return (e.is_dir ? "d" : "-") + oct.slice(1).split("").map((d) => map[Number(d)]).join("");
}
const modifiedOf = (e: FileEntry) => e.modified_at ?? e.modified ?? "";
const normPath = (p: string) => {
  const clean = `/${(p || "").replace(/^\/+/, "")}`.replace(/\/+$/, "");
  return clean === "" ? "/" : clean;
};
const joinPath = (base: string, name: string) => normPath(`${normPath(base)}/${name}`);
const parentPath = (p: string) => normPath(normPath(p).split("/").slice(0, -1).join("/") || "/");
const baseName = (p: string) => normPath(p).split("/").filter(Boolean).pop() ?? "";

type PromptKind =
  | { kind: "new-file" } | { kind: "new-folder" }
  | { kind: "rename"; entry: FileEntry }
  | { kind: "move"; entries: FileEntry[] }
  | { kind: "copy"; entries: FileEntry[] }
  | { kind: "zip"; entries: FileEntry[] }
  | { kind: "chmod"; entry: FileEntry }
  | null;

export function FileManagerPage({ websites, demo, initialWebsiteId, go }: {
  websites: Website[]; demo: boolean; initialWebsiteId: string; go: (page: string) => void;
}) {
  const toast = useToasts();
  const [websiteId, setWebsiteId] = useState(initialWebsiteId || websites[0]?.id || "");
  const [path, setPath] = useState("/");
  const [entries, setEntries] = useState<FileEntry[]>(demo ? demoFiles.entries : []);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState("");
  const [query, setQuery] = useState("");
  const [view, setView] = useState<"grid" | "list">("grid");
  const [sort, setSort] = useState<"name" | "size" | "date">("name");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [prompt, setPrompt] = useState<PromptKind>(null);
  const [promptValue, setPromptValue] = useState("");
  const [deleteFor, setDeleteFor] = useState<FileEntry[] | null>(null);
  const [editing, setEditing] = useState<{ path: string; content: string; dirty: boolean } | null>(null);
  const [preview, setPreview] = useState<{ entry: FileEntry; url: string } | null>(null);
  const [propsFor, setPropsFor] = useState<FileEntry | null>(null);
  const [menu, setMenu] = useState<{ entry: FileEntry; x: number; y: number } | null>(null);
  const [dragOver, setDragOver] = useState(false);
  const [uploading, setUploading] = useState<string[]>([]);
  const fileInput = useRef<HTMLInputElement>(null);

  const site = websites.find((w) => w.id === websiteId);
  useEffect(() => { if (initialWebsiteId) setWebsiteId(initialWebsiteId); }, [initialWebsiteId]);
  useEffect(() => { if (!websiteId && websites.length) setWebsiteId(websites[0].id); }, [websites, websiteId]);
  useEffect(() => () => { if (preview) URL.revokeObjectURL(preview.url); }, [preview]);

  const load = useCallback(async (siteId: string, p: string) => {
    const target = normPath(p);
    setSelected(new Set());
    setMenu(null);
    if (demo) { setEntries(demoFiles.entries); setPath(target); return; }
    if (!siteId) return;
    setLoading(true);
    try {
      const r = await api.listFiles(siteId, target);
      const raw = (r.data?.entries ?? []) as FileEntry[];
      // Adapt gracefully: paths may be relative ("index.php") or absolute.
      setEntries(raw.map((e) => ({ ...e, path: normPath(e.path || joinPath(target, e.name)) })));
      setPath(normPath(r.data?.path ?? target));
    } catch (e) {
      toast.err(`Could not open ${target}: ${errText(e)}`);
    } finally { setLoading(false); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [demo]);

  useEffect(() => { setEditing(null); setPath("/"); void load(websiteId, "/"); }, [websiteId, load]);

  const crumbs = path.split("/").filter(Boolean);
  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    const list = entries.filter((e) => !q || e.name.toLowerCase().includes(q));
    return [...list].sort((a, b) => {
      if (a.is_dir !== b.is_dir) return a.is_dir ? -1 : 1;
      if (sort === "size") return (b.size ?? 0) - (a.size ?? 0);
      if (sort === "date") return modifiedOf(b).localeCompare(modifiedOf(a));
      return a.name.localeCompare(b.name, undefined, { numeric: true });
    });
  }, [entries, query, sort]);
  const selectedEntries = shown.filter((e) => selected.has(e.path));
  const totalSize = entries.reduce((n, e) => n + (e.is_dir ? 0 : e.size ?? 0), 0);

  function toggleSelect(e: FileEntry, ev?: ReactMouseEvent) {
    ev?.stopPropagation();
    setSelected((s) => {
      const next = new Set(s);
      if (next.has(e.path)) next.delete(e.path); else next.add(e.path);
      return next;
    });
  }

  async function act(key: string, fn: () => Promise<{ message?: string }>, okText: string, reload = true): Promise<boolean> {
    if (demo) { toast.err(DEMO_TEXT); return false; }
    setBusy(key);
    try {
      const res = await fn();
      toast.ok(res?.message || okText);
      if (reload) await load(websiteId, path);
      return true;
    } catch (e) {
      toast.err(errText(e));
      return false;
    } finally { setBusy(""); }
  }

  async function openEntry(e: FileEntry) {
    setMenu(null);
    if (e.is_dir) { void load(websiteId, e.path); return; }
    if (isImageFile(e.name) && !e.name.toLowerCase().endsWith(".svg")) {
      if (demo) { toast.info("Demo mode — image preview needs the real API."); return; }
      setBusy(`open-${e.path}`);
      try {
        const blob = await api.downloadFile(websiteId, e.path);
        setPreview({ entry: e, url: URL.createObjectURL(blob) });
      } catch (err) { toast.err(errText(err)); }
      finally { setBusy(""); }
      return;
    }
    if (!isTextFile(e.name)) {
      toast.info(`“${e.name}” is not a text file — download it, or extract it if it is an archive.`);
      return;
    }
    if (demo) { setEditing({ path: e.path, content: "// Demo file — connect the API to edit real files.\n", dirty: false }); return; }
    setBusy(`open-${e.path}`);
    try {
      const r = await api.getFileContent(websiteId, e.path);
      setEditing({ path: normPath(r.data.path || e.path), content: r.data.content ?? "", dirty: false });
    } catch (err) { toast.err(errText(err)); }
    finally { setBusy(""); }
  }

  async function download(e: FileEntry) {
    setMenu(null);
    if (demo) { toast.err(DEMO_TEXT); return; }
    setBusy(`dl-${e.path}`);
    try {
      const blob = await api.downloadFile(websiteId, e.path);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url; a.download = e.name;
      document.body.appendChild(a); a.click(); a.remove();
      window.setTimeout(() => URL.revokeObjectURL(url), 4000);
      toast.ok(`Downloaded ${e.name}.`);
    } catch (err) { toast.err(errText(err)); }
    finally { setBusy(""); }
  }

  async function uploadFiles(files: FileList | File[]) {
    const list = [...files];
    if (!list.length || !websiteId) return;
    if (demo) { toast.err(DEMO_TEXT); return; }
    setUploading(list.map((f) => f.name));
    let done = 0;
    for (const file of list) {
      try {
        await api.uploadFile(websiteId, path, file);
        done += 1;
      } catch (e) {
        toast.err(`Upload failed for ${file.name}: ${errText(e)}`);
      } finally {
        setUploading((u) => u.filter((n) => n !== file.name));
      }
    }
    if (done) toast.ok(`Uploaded ${done} file${done === 1 ? "" : "s"} to ${path}.`);
    await load(websiteId, path);
  }

  async function submitPrompt(e: FormEvent) {
    e.preventDefault();
    if (!prompt) return;
    const value = promptValue.trim();
    const close = () => { setPrompt(null); setPromptValue(""); };
    switch (prompt.kind) {
      case "new-file": {
        if (!value) return;
        const target = joinPath(path, value);
        if (await act("create", () => api.createFile(websiteId, target, ""), `Created ${target}.`)) {
          close();
          setEditing({ path: target, content: "", dirty: false });
        }
        break;
      }
      case "new-folder": {
        if (!value) return;
        const target = joinPath(path, value);
        if (await act("mkdir", () => api.mkdir(websiteId, target), `Folder ${target} created.`)) close();
        break;
      }
      case "rename": {
        if (!value || value === prompt.entry.name) { close(); return; }
        if (await act("rename", () => api.renameFile(websiteId, prompt.entry.path, value),
          `Renamed to ${value}.`)) close();
        break;
      }
      case "move":
      case "copy": {
        const dest = normPath(value || "/");
        const fn = prompt.kind === "move" ? api.moveFile : api.copyFile;
        let okCount = 0;
        for (const entry of prompt.entries) {
          // eslint-disable-next-line no-await-in-loop
          if (await act(prompt.kind, () => fn(websiteId, entry.path, dest),
            `${prompt.kind === "move" ? "Moved" : "Copied"} ${entry.name} to ${dest}.`, false)) okCount += 1;
        }
        if (okCount) { close(); await load(websiteId, path); }
        break;
      }
      case "zip": {
        const name = value || "archive.zip";
        if (await act("zip", () => api.zipFiles(websiteId, prompt.entries.map((x) => x.path),
          name.toLowerCase().endsWith(".zip") ? name : `${name}.zip`),
          `Created ${name} with ${prompt.entries.length} item(s).`)) close();
        break;
      }
      case "chmod": {
        if (!/^[0-7]{3,4}$/.test(value)) { toast.err("Permissions must be 3–4 octal digits, e.g. 644 or 755."); return; }
        if (await act("chmod", () => api.chmodFile(websiteId, prompt.entry.path, value),
          `Permissions of ${prompt.entry.name} set to ${value}.`)) close();
        break;
      }
    }
  }

  const openPrompt = (p: PromptKind, initial = "") => { setMenu(null); setPrompt(p); setPromptValue(initial); };

  const entryActions = (e: FileEntry): { label: string; run: () => void; danger?: boolean }[] => [
    { label: e.is_dir ? "Open folder" : isImageFile(e.name) ? "Preview" : isTextFile(e.name) ? "Edit" : "Open", run: () => void openEntry(e) },
    ...(!e.is_dir ? [{ label: "Download", run: () => void download(e) }] : []),
    { label: "Rename", run: () => openPrompt({ kind: "rename", entry: e }, e.name) },
    { label: "Copy to…", run: () => openPrompt({ kind: "copy", entries: [e] }, path) },
    { label: "Move to…", run: () => openPrompt({ kind: "move", entries: [e] }, path) },
    { label: "Compress (.zip)", run: () => openPrompt({ kind: "zip", entries: [e] }, `${baseName(e.path).replace(/\.[^.]+$/, "") || "archive"}.zip`) },
    ...(isArchive(e.name) && !e.is_dir
      ? [{ label: "Extract here", run: () => { setMenu(null); void act("unzip", () => api.unzipFile(websiteId, e.path, path), `Extracted ${e.name} into ${path}.`); } }]
      : []),
    { label: "Permissions (chmod)", run: () => openPrompt({ kind: "chmod", entry: e }, fmtMode(e) === "—" ? (e.is_dir ? "755" : "644") : fmtMode(e).slice(-3)) },
    { label: "Properties", run: () => { setMenu(null); setPropsFor(e); } },
    { label: "Delete", danger: true, run: () => { setMenu(null); setDeleteFor([e]); } },
  ];

  const shortcuts: { label: string; path: string; icon: string }[] = [
    { label: "Home (web root)", path: "/", icon: "folder" },
    { label: "public_html", path: "/public_html", icon: "folder" },
    { label: "wp-content", path: "/wp-content", icon: "folder" },
    { label: "Uploads", path: "/uploads", icon: "folder" },
    { label: "Backups", path: "/backups", icon: "folder" },
  ];

  const toolbarBtn = "inline-flex items-center gap-1.5 rounded-lg bg-white px-3 py-2 text-[12.5px] font-semibold text-slate-700 ring-1 ring-slate-900/10 transition hover:bg-sand-100 hover:text-ink disabled:opacity-50 dark:bg-white/[.04] dark:text-slate-200 dark:ring-white/15 dark:hover:bg-white/10 dark:hover:text-white";

  return (
    <div className="space-y-4" onClick={() => setMenu(null)}>
      <Toasts toasts={toast.toasts} dismiss={toast.dismiss} />
      <PageHeader icon="folder" title="File Manager"
        sub={site ? `Files for ${site.domain} — upload, edit, compress and organise.` : "Pick a website to manage its files."}
        actions={<>
          <label className="flex items-center gap-2 text-[12.5px] font-semibold text-slate-500 dark:text-slate-400">
            Website
            <select value={websiteId} onChange={(e) => setWebsiteId(e.target.value)}
              className="max-w-[240px] rounded-[10px] bg-white px-3 py-2.5 text-[13.5px] font-semibold ring-1 ring-slate-900/10 outline-none focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:ring-white/15 dark:text-slate-100">
              {websites.length ? websites.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>)
                : <option value="">No websites yet</option>}
            </select>
          </label>
          <button className={btnAccent} disabled={!websiteId} onClick={() => fileInput.current?.click()}>⬆ Upload</button>
        </>} />

      {!websiteId ? (
        <section className={card}>
          <EmptyState icon="folder" title="Add a website first"
            sub="The file manager works inside a website's web root. Create a website, then come back here."
            action={<button className={btnAccent} onClick={() => go("websites")}>+ Add website</button>} />
        </section>
      ) : (
        <section className={`${card} overflow-hidden`}
          onDragOver={(e) => { e.preventDefault(); setDragOver(true); }}
          onDragLeave={() => setDragOver(false)}
          onDrop={(e) => { e.preventDefault(); setDragOver(false); void uploadFiles(e.dataTransfer.files); }}>
          {/* toolbar */}
          <div className="flex flex-wrap items-center gap-1.5 border-b border-slate-900/[.06] bg-slate-50/70 px-3 py-2.5 dark:border-white/10 dark:bg-white/[.02]">
            <button className={toolbarBtn} onClick={() => fileInput.current?.click()}>⬆ Upload</button>
            <button className={toolbarBtn} onClick={() => openPrompt({ kind: "new-file" })}>＋ New file</button>
            <button className={toolbarBtn} onClick={() => openPrompt({ kind: "new-folder" })}>＋ New folder</button>
            <span className="mx-1 hidden h-6 w-px bg-slate-900/10 dark:bg-white/10 sm:block" aria-hidden />
            <button className={toolbarBtn} disabled={!selectedEntries.length}
              onClick={() => openPrompt({ kind: "zip", entries: selectedEntries }, "archive.zip")}>Compress</button>
            <button className={toolbarBtn} disabled={!selectedEntries.length}
              onClick={() => openPrompt({ kind: "copy", entries: selectedEntries }, path)}>Copy</button>
            <button className={toolbarBtn} disabled={!selectedEntries.length}
              onClick={() => openPrompt({ kind: "move", entries: selectedEntries }, path)}>Move</button>
            <button className={`${toolbarBtn} !text-red-700 dark:!text-red-300`} disabled={!selectedEntries.length}
              onClick={() => setDeleteFor(selectedEntries)}>Delete</button>
            <span className="mx-1 hidden h-6 w-px bg-slate-900/10 dark:bg-white/10 sm:block" aria-hidden />
            <button className={toolbarBtn} disabled={loading} onClick={() => void load(websiteId, path)}>
              {loading ? "Loading…" : "↻ Refresh"}</button>
            <div className="ml-auto flex flex-wrap items-center gap-1.5">
              <SearchInput value={query} onChange={setQuery} placeholder="Search this folder…" width="w-[200px]" />
              <select value={sort} onChange={(e) => setSort(e.target.value as typeof sort)} aria-label="Sort files"
                className="rounded-lg bg-white px-2 py-2 text-[12.5px] font-semibold ring-1 ring-slate-900/10 outline-none dark:bg-white/[.05] dark:ring-white/15 dark:text-slate-100">
                <option value="name">Name</option><option value="size">Size</option><option value="date">Modified</option>
              </select>
              <div className="flex overflow-hidden rounded-lg ring-1 ring-slate-900/10 dark:ring-white/15" role="group" aria-label="View">
                {(["grid", "list"] as const).map((v) => (
                  <button key={v} onClick={() => setView(v)} aria-pressed={view === v}
                    className={`px-3 py-2 text-[12.5px] font-semibold capitalize transition ${
                      view === v ? "bg-[#0b1424] text-white dark:bg-slate-100 dark:text-slate-900"
                        : "bg-white text-slate-600 hover:bg-sand-100 dark:bg-white/[.04] dark:text-slate-300"}`}>
                    {v === "grid" ? "▦ Grid" : "☰ List"}
                  </button>
                ))}
              </div>
            </div>
            <input ref={fileInput} type="file" multiple className="hidden" aria-label="Upload files"
              onChange={(e) => { if (e.target.files) void uploadFiles(e.target.files); e.target.value = ""; }} />
          </div>

          {/* breadcrumb + status */}
          <div className="flex flex-wrap items-center gap-1 border-b border-slate-900/[.06] px-4 py-2.5 text-[13.5px] dark:border-white/10">
            <button className="rounded-md px-1.5 py-0.5 font-bold text-pine-700 hover:bg-sand-100 dark:text-mint-400 dark:hover:bg-white/10"
              onClick={() => void load(websiteId, "/")}>⌂ {site?.domain ?? "root"}</button>
            {crumbs.map((c, i) => {
              const target = `/${crumbs.slice(0, i + 1).join("/")}`;
              const last = i === crumbs.length - 1;
              return (
                <span key={target} className="flex items-center gap-1">
                  <span className="text-slate-300 dark:text-slate-600">›</span>
                  <button disabled={last}
                    className={`rounded-md px-1.5 py-0.5 ${last ? "font-extrabold" : "font-semibold text-pine-700 hover:bg-sand-100 dark:text-mint-400 dark:hover:bg-white/10"}`}
                    onClick={() => void load(websiteId, target)}>{c}</button>
                </span>
              );
            })}
            {path !== "/" && (
              <button className={`${btnGhost} ml-2`} onClick={() => void load(websiteId, parentPath(path))}>↑ Up one level</button>
            )}
            <span className="ml-auto text-[12px] text-slate-400">
              {shown.length} item{shown.length === 1 ? "" : "s"} · {fmtBytes(totalSize)} in this folder
              {selected.size > 0 && <> · <b className="text-pine-700 dark:text-mint-400">{selected.size} selected</b></>}
            </span>
          </div>

          {uploading.length > 0 && (
            <div className="border-b border-slate-900/[.06] bg-teal-500/[.06] px-4 py-2.5 text-[13px] font-semibold dark:border-white/10">
              ⬆ Uploading {uploading.join(", ")}…
            </div>
          )}

          <div className="flex min-h-[420px]">
            {/* shortcuts */}
            <aside className="hidden w-[190px] shrink-0 border-r border-slate-900/[.06] bg-slate-50/60 p-3 dark:border-white/10 dark:bg-white/[.02] md:block">
              <div className="px-2 pb-2 text-[11px] font-extrabold uppercase tracking-wider text-slate-400">Shortcuts</div>
              <nav className="space-y-0.5">
                {shortcuts.map((s) => (
                  <button key={s.path} onClick={() => void load(websiteId, s.path)}
                    className={`flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-[13px] font-semibold transition ${
                      path === s.path ? "bg-teal-500/10 text-pine-700 ring-1 ring-mint-500/40 dark:text-mint-400"
                        : "text-slate-600 hover:bg-white dark:text-slate-300 dark:hover:bg-white/[.06]"}`}>
                    <StockIcon slug={s.icon} size={20} />{s.label}
                  </button>
                ))}
              </nav>
              <div className="mt-4 rounded-xl bg-white p-3 text-[12px] leading-relaxed text-slate-500 ring-1 ring-slate-900/[.06] dark:bg-white/[.04] dark:text-slate-400 dark:ring-white/10">
                <b className="text-ink dark:text-slate-100">Tips</b><br />
                Drag &amp; drop files anywhere here to upload. Right-click (or ⋯) for rename, zip, chmod and more.
                Tick items to act on several at once.
              </div>
            </aside>

            {/* listing */}
            <div className={`relative min-w-0 flex-1 ${dragOver ? "bg-teal-500/[.07] outline outline-2 -outline-offset-2 outline-dashed outline-mint-500" : ""}`}>
              {dragOver && (
                <div className="pointer-events-none absolute inset-0 z-10 grid place-items-center">
                  <div className="rounded-2xl bg-white px-6 py-4 text-center shadow-xl ring-1 ring-mint-500/50 dark:bg-[#121c2e]">
                    <div className="text-[16px] font-extrabold">Drop to upload into {path}</div>
                    <div className={noteCls}>Files go to the folder you are viewing.</div>
                  </div>
                </div>
              )}
              {loading ? (
                <div className="grid place-items-center px-6 py-16 text-center">
                  <StockIcon slug="folder-open" size={52} />
                  <p className="mt-3 text-[14px] font-semibold">Loading {path}…</p>
                </div>
              ) : shown.length === 0 ? (
                <EmptyState icon="folder-open"
                  title={query ? `No match for “${query.trim()}”` : "This folder is empty"}
                  sub={query ? "Try a different search, or clear it to see everything here."
                    : "Drag & drop files here, upload from your computer, or create a new file or folder."}
                  action={query
                    ? <button className={btnGhost} onClick={() => setQuery("")}>Clear search</button>
                    : <>
                        <button className={btnAccent} onClick={() => fileInput.current?.click()}>⬆ Upload files</button>
                        <button className={btnGhost} onClick={() => openPrompt({ kind: "new-file" })}>＋ New file</button>
                        <button className={btnGhost} onClick={() => openPrompt({ kind: "new-folder" })}>＋ New folder</button>
                      </>} />
              ) : view === "grid" ? (
                <div className="grid grid-cols-3 gap-1.5 p-3 sm:grid-cols-4 lg:grid-cols-6 xl:grid-cols-8">
                  {shown.map((e) => {
                    const isSel = selected.has(e.path);
                    return (
                      <div key={e.path}
                        onContextMenu={(ev) => { ev.preventDefault(); ev.stopPropagation(); setMenu({ entry: e, x: ev.clientX, y: ev.clientY }); }}
                        className={`group relative flex flex-col items-center rounded-2xl px-2 pb-3 pt-3.5 text-center ring-1 transition ${
                          isSel ? "bg-teal-500/[.08] ring-mint-500/60" : "ring-transparent hover:bg-sand-100 dark:hover:bg-white/[.05]"}`}>
                        <label className={`absolute left-1.5 top-1.5 z-10 grid h-6 w-6 cursor-pointer place-items-center rounded-md bg-white/90 ring-1 ring-slate-900/10 transition dark:bg-white/10 dark:ring-white/20 ${isSel ? "opacity-100" : "opacity-0 group-hover:opacity-100"}`}
                          onClick={(ev) => ev.stopPropagation()}>
                          <input type="checkbox" checked={isSel} onChange={() => toggleSelect(e)}
                            aria-label={`Select ${e.name}`} className="h-3.5 w-3.5 accent-teal-600" />
                        </label>
                        <button className="absolute right-1.5 top-1.5 z-10 grid h-6 w-6 place-items-center rounded-md text-[15px] font-bold text-slate-400 opacity-0 transition hover:bg-white hover:text-ink group-hover:opacity-100 dark:hover:bg-white/10 dark:hover:text-white"
                          aria-label={`Actions for ${e.name}`}
                          onClick={(ev) => { ev.stopPropagation(); const r = ev.currentTarget.getBoundingClientRect(); setMenu({ entry: e, x: r.right, y: r.bottom + 4 }); }}>⋯</button>
                        <button onClick={() => void openEntry(e)} onDoubleClick={() => void openEntry(e)}
                          className="flex w-full flex-col items-center" title={`${e.name} — ${fileKind(e)}`}>
                          <StockIcon slug={fileIcon(e)} size={52} />
                          <span className="mt-2 line-clamp-2 w-full break-all text-[12.5px] font-bold leading-snug">{e.name}</span>
                          <span className="mt-0.5 text-[11px] tabular-nums text-slate-400">
                            {e.is_dir ? "Folder" : fmtBytes(e.size ?? 0)}
                            {busy === `open-${e.path}` ? " · opening…" : ""}
                          </span>
                        </button>
                      </div>
                    );
                  })}
                </div>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full min-w-[760px] text-left text-[13.5px]">
                    <thead><tr className="border-b border-slate-900/[.06] bg-slate-50 text-[11px] uppercase tracking-wider text-slate-400 dark:border-white/10 dark:bg-white/[.03]">
                      <th className="w-10 px-3 py-2.5">
                        <input type="checkbox" aria-label="Select all"
                          checked={shown.length > 0 && selected.size === shown.length}
                          onChange={(ev) => setSelected(ev.target.checked ? new Set(shown.map((x) => x.path)) : new Set())}
                          className="h-4 w-4 accent-teal-600" />
                      </th>
                      {["Name", "Size", "Modified", "Permissions", "Actions"].map((c) => <th key={c} className={thCls}>{c}</th>)}
                    </tr></thead>
                    <tbody>
                      {shown.map((e) => (
                        <tr key={e.path}
                          onContextMenu={(ev) => { ev.preventDefault(); ev.stopPropagation(); setMenu({ entry: e, x: ev.clientX, y: ev.clientY }); }}
                          className={`border-b border-slate-900/5 last:border-0 dark:border-white/5 ${selected.has(e.path) ? "bg-teal-500/[.06]" : ""}`}>
                          <td className="px-3 py-2.5">
                            <input type="checkbox" checked={selected.has(e.path)} onChange={() => toggleSelect(e)}
                              aria-label={`Select ${e.name}`} className="h-4 w-4 accent-teal-600" />
                          </td>
                          <td className={tdCls}>
                            <button onClick={() => void openEntry(e)}
                              className="flex items-center gap-2.5 font-bold hover:text-pine-700 hover:underline dark:hover:text-mint-400">
                              <StockIcon slug={fileIcon(e)} size={26} />
                              <span className="break-all text-left">{e.name}{e.is_dir ? "/" : ""}</span>
                            </button>
                            <div className="ml-[36px] text-[11.5px] text-slate-400">{fileKind(e)}</div>
                          </td>
                          <td className={`${tdCls} tabular-nums`}>{e.is_dir ? "—" : fmtBytes(e.size ?? 0)}</td>
                          <td className={`${tdCls} whitespace-nowrap text-slate-500 dark:text-slate-400`}>{fmtDate(modifiedOf(e))}</td>
                          <td className={`${tdCls} font-mono text-[12px] tabular-nums`} title={rwxOf(e)}>
                            {fmtMode(e)}{rwxOf(e) ? <span className="ml-1.5 text-slate-400">{rwxOf(e)}</span> : null}
                          </td>
                          <td className={tdCls}>
                            <div className="flex flex-wrap gap-1.5">
                              <button className={btnGhost} onClick={() => void openEntry(e)}>
                                {e.is_dir ? "Open" : isImageFile(e.name) ? "Preview" : isTextFile(e.name) ? "Edit" : "Open"}</button>
                              {!e.is_dir && <button className={btnGhost} disabled={busy === `dl-${e.path}`}
                                onClick={() => void download(e)}>{busy === `dl-${e.path}` ? "…" : "Download"}</button>}
                              <button className={btnGhost} aria-label={`More actions for ${e.name}`}
                                onClick={(ev) => { ev.stopPropagation(); const r = ev.currentTarget.getBoundingClientRect(); setMenu({ entry: e, x: r.right, y: r.bottom + 4 }); }}>⋯</button>
                            </div>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </div>

          {/* selection bar */}
          {selectedEntries.length > 0 && (
            <div className="flex flex-wrap items-center gap-2 border-t border-slate-900/[.06] bg-teal-500/[.06] px-4 py-2.5 text-[13px] dark:border-white/10">
              <b>{selectedEntries.length} selected</b>
              <span className="text-slate-500 dark:text-slate-400">
                {fmtBytes(selectedEntries.reduce((n, e) => n + (e.is_dir ? 0 : e.size ?? 0), 0))}
              </span>
              <div className="ml-auto flex flex-wrap gap-1.5">
                <button className={btnGhost} onClick={() => openPrompt({ kind: "zip", entries: selectedEntries }, "archive.zip")}>Compress</button>
                <button className={btnGhost} onClick={() => openPrompt({ kind: "copy", entries: selectedEntries }, path)}>Copy to…</button>
                <button className={btnGhost} onClick={() => openPrompt({ kind: "move", entries: selectedEntries }, path)}>Move to…</button>
                <button className={btnDanger} onClick={() => setDeleteFor(selectedEntries)}>Delete</button>
                <button className={btnGhost} onClick={() => setSelected(new Set())}>Clear</button>
              </div>
            </div>
          )}
        </section>
      )}

      {/* context menu */}
      {menu && (
        <div className="fixed z-[80] w-[220px] overflow-hidden rounded-xl bg-white py-1.5 shadow-2xl ring-1 ring-slate-900/10 dark:bg-[#16233a] dark:ring-white/15"
          style={{ left: Math.min(menu.x, window.innerWidth - 232), top: Math.min(menu.y, window.innerHeight - 360) }}
          onClick={(e) => e.stopPropagation()} role="menu" aria-label={`Actions for ${menu.entry.name}`}>
          <div className="flex items-center gap-2 border-b border-slate-900/[.06] px-3.5 py-2 dark:border-white/10">
            <StockIcon slug={fileIcon(menu.entry)} size={20} />
            <span className="min-w-0 truncate text-[12.5px] font-extrabold">{menu.entry.name}</span>
          </div>
          {entryActions(menu.entry).map((a) => (
            <button key={a.label} role="menuitem" onClick={a.run}
              className={`block w-full px-3.5 py-2 text-left text-[13px] font-medium transition hover:bg-sand-100 dark:hover:bg-white/[.06] ${a.danger ? "text-red-600 dark:text-red-400" : ""}`}>
              {a.label}
            </button>
          ))}
        </div>
      )}

      {/* prompt modal (new / rename / move / copy / zip / chmod) */}
      {prompt && (
        <Modal title={
          prompt.kind === "new-file" ? "New file" : prompt.kind === "new-folder" ? "New folder"
            : prompt.kind === "rename" ? `Rename ${prompt.entry.name}`
            : prompt.kind === "move" ? `Move ${prompt.entries.length} item(s)`
            : prompt.kind === "copy" ? `Copy ${prompt.entries.length} item(s)`
            : prompt.kind === "zip" ? `Compress ${prompt.entries.length} item(s)`
            : `Permissions — ${prompt.entry.name}`}
          sub={
            prompt.kind === "move" || prompt.kind === "copy"
              ? "Destination folder inside this website, e.g. /public_html or /backups."
              : prompt.kind === "chmod" ? "Octal permissions: 644 for files, 755 for folders, 600 for secrets like wp-config.php."
              : prompt.kind === "zip" ? "The .zip is created in the folder you are viewing."
              : `In ${path} on ${site?.domain ?? "this website"}.`}
          onClose={() => setPrompt(null)}>
          <form onSubmit={submitPrompt}>
            <label className="block">
              <span className={labelCls}>
                {prompt.kind === "new-file" ? "File name" : prompt.kind === "new-folder" ? "Folder name"
                  : prompt.kind === "rename" ? "New name"
                  : prompt.kind === "move" || prompt.kind === "copy" ? "Destination folder"
                  : prompt.kind === "zip" ? "Archive name" : "Permissions (octal)"}
              </span>
              <input autoFocus required value={promptValue} onChange={(e) => setPromptValue(e.target.value)}
                placeholder={prompt.kind === "new-file" ? "index.php" : prompt.kind === "new-folder" ? "images"
                  : prompt.kind === "zip" ? "archive.zip" : prompt.kind === "chmod" ? "644" : "/public_html"}
                className={`${inputCls} ${prompt.kind === "chmod" ? "font-mono" : ""}`} />
            </label>
            {(prompt.kind === "move" || prompt.kind === "copy") && (
              <div className="mt-3 flex flex-wrap gap-1.5">
                {shortcuts.map((s) => (
                  <button key={s.path} type="button" className={btnGhost} onClick={() => setPromptValue(s.path)}>{s.label}</button>
                ))}
              </div>
            )}
            {prompt.kind === "chmod" && (
              <div className="mt-3 flex flex-wrap gap-1.5">
                {["644", "755", "600", "640", "775"].map((m) => (
                  <button key={m} type="button" className={btnGhost} onClick={() => setPromptValue(m)}>{m}</button>
                ))}
              </div>
            )}
            <div className="mt-6 flex justify-end gap-2">
              <button type="button" className={btnGhost} onClick={() => setPrompt(null)}>Cancel</button>
              <button className={btnPrimary} disabled={!!busy}>
                {busy ? "Working…" : prompt.kind === "new-file" ? "Create & edit"
                  : prompt.kind === "new-folder" ? "Create folder"
                  : prompt.kind === "rename" ? "Rename"
                  : prompt.kind === "move" ? "Move here" : prompt.kind === "copy" ? "Copy here"
                  : prompt.kind === "zip" ? "Create .zip" : "Apply permissions"}
              </button>
            </div>
          </form>
        </Modal>
      )}

      {/* delete confirm */}
      {deleteFor && (
        <ConfirmModal
          title={deleteFor.length === 1 ? `Delete ${deleteFor[0].name}?` : `Delete ${deleteFor.length} items?`}
          confirmLabel="Delete permanently" busy={busy === "delete"}
          body={deleteFor.some((e) => e.is_dir)
            ? "Folders are deleted with everything inside them. This cannot be undone — compress a copy first if you might need it."
            : "This cannot be undone."}
          onCancel={() => setDeleteFor(null)}
          onConfirm={async () => {
            const items = deleteFor;
            setDeleteFor(null);
            let okCount = 0;
            for (const e of items) {
              // eslint-disable-next-line no-await-in-loop
              if (await act("delete", () => api.deleteFile(websiteId, e.path), `Deleted ${e.name}.`, false)) okCount += 1;
            }
            if (editing && items.some((e) => e.path === editing.path)) setEditing(null);
            if (okCount) await load(websiteId, path);
          }}>
          <ul className="mt-3 max-h-[160px] space-y-1 overflow-y-auto rounded-lg bg-sand-100 px-3.5 py-2.5 font-mono text-[12px] dark:bg-white/[.05]">
            {deleteFor.map((e) => <li key={e.path} className="break-all">{e.path}{e.is_dir ? "/" : ""}</li>)}
          </ul>
        </ConfirmModal>
      )}

      {/* properties */}
      {propsFor && (
        <Modal title="Properties" onClose={() => setPropsFor(null)}>
          <div className="flex items-center gap-3">
            <StockIcon slug={fileIcon(propsFor)} size={48} />
            <div className="min-w-0">
              <div className="break-all text-[15px] font-extrabold">{propsFor.name}</div>
              <div className={noteCls}>{fileKind(propsFor)} · {site?.domain}</div>
            </div>
          </div>
          <dl className="mt-4 grid grid-cols-2 gap-x-4 gap-y-3 rounded-xl bg-sand-100 px-4 py-4 text-[13px] dark:bg-white/[.04]">
            {[
              ["Path", propsFor.path], ["Size", propsFor.is_dir ? "— (folder)" : fmtBytes(propsFor.size ?? 0)],
              ["Modified", fmtDate(modifiedOf(propsFor))],
              ["Permissions", `${fmtMode(propsFor)}${rwxOf(propsFor) ? ` (${rwxOf(propsFor)})` : ""}`],
            ].map(([k, v]) => (
              <div key={k}><dt className="text-[11px] font-bold uppercase tracking-wider text-slate-400">{k}</dt>
                <dd className="break-all font-semibold">{v}</dd></div>
            ))}
          </dl>
          <div className="mt-5 flex flex-wrap justify-end gap-2">
            {!propsFor.is_dir && <button className={btnGhost} onClick={() => { const e = propsFor; setPropsFor(null); void download(e); }}>Download</button>}
            <button className={btnGhost} onClick={() => openPrompt({ kind: "chmod", entry: propsFor },
              fmtMode(propsFor) === "—" ? (propsFor.is_dir ? "755" : "644") : fmtMode(propsFor).slice(-3))}>Change permissions</button>
            <button className={btnPrimary} onClick={() => setPropsFor(null)}>Close</button>
          </div>
        </Modal>
      )}

      {/* image preview */}
      {preview && (
        <Modal wide title={preview.entry.name}
          sub={`${fileKind(preview.entry)} · ${fmtBytes(preview.entry.size ?? 0)} · ${preview.entry.path}`}
          onClose={() => setPreview(null)}>
          <div className="grid place-items-center rounded-xl bg-[repeating-conic-gradient(#e8edf5_0%_25%,#f7f9fc_0%_50%)] bg-[length:20px_20px] p-4 dark:bg-[repeating-conic-gradient(#1a2740_0%_25%,#121c2e_0%_50%)]">
            <img src={preview.url} alt={preview.entry.name} className="max-h-[55vh] max-w-full rounded-lg object-contain shadow" />
          </div>
          <div className="mt-5 flex justify-end gap-2">
            <button className={btnGhost} onClick={() => void download(preview.entry)}>Download</button>
            <button className={btnPrimary} onClick={() => setPreview(null)}>Close</button>
          </div>
        </Modal>
      )}

      {/* editor */}
      {editing && (
        <Modal wide title={`Edit ${baseName(editing.path)}`}
          sub={`${editing.path} on ${site?.domain ?? ""}${editing.dirty ? " · unsaved changes" : ""}`}
          onClose={() => setEditing(null)}>
          <textarea value={editing.content} spellCheck={false} rows={20} autoFocus
            onChange={(e) => setEditing({ ...editing, content: e.target.value, dirty: true })}
            aria-label={`Contents of ${editing.path}`}
            className="w-full rounded-xl bg-[#0a1517] p-4 font-mono text-[13px] leading-relaxed text-slate-100 ring-1 ring-slate-900/20 outline-none focus:ring-2 focus:ring-mint-500" />
          <div className="mt-4 flex flex-wrap items-center gap-2">
            <span className={noteCls}>{editing.content.length.toLocaleString()} characters · {editing.content.split("\n").length} lines</span>
            <div className="ml-auto flex gap-2">
              <button className={btnGhost} onClick={() => setEditing(null)}>Close without saving</button>
              <button className={btnPrimary} disabled={busy === "save" || !editing.dirty}
                onClick={async () => {
                  if (await act("save", () => api.saveFileContent(websiteId, editing.path, editing.content),
                    `Saved ${editing.path}.`)) setEditing({ ...editing, dirty: false });
                }}>
                {busy === "save" ? "Saving…" : editing.dirty ? "Save file" : "Saved ✓"}
              </button>
            </div>
          </div>
        </Modal>
      )}
    </div>
  );
}
