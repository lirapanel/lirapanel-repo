// SPDX-License-Identifier: AGPL-3.0-only
// v0.3.0 pages: Accounts/Plans, Domains, WordPress, Settings
// (password, panel hostname/SSL, per-site PHP settings, logs, usage).
import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import {
  api, demoAccounts, demoPlans, impersonateAccount,
  type Account, type PanelRole, type Plan, type Website,
} from "./api";
import { SearchInput, StatStrip } from "./ui";
import { StockIcon } from "./stock-icons";
import {
  PanelDomainCard, WebsiteAccessPanel, changeLoginEmail, extractWebsiteAccess,
  type WebsiteAccess, type WordPressState,
} from "./pages-rc6";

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
        : "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300"}`}>{msg.text}</p>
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
const tableHead = (cols: string[]) => (
  <thead><tr className="border-b border-slate-900/[.06] bg-slate-50 text-[11px] uppercase tracking-wider text-slate-400 dark:border-white/10 dark:bg-white/[.03]">
    {cols.map((c) => <th key={c} className={thCls}>{c}</th>)}
  </tr></thead>
);
const emptyRow = (cols: number, text: string) => (
  <tr><td colSpan={cols} className="px-5 py-8 text-center text-[13.5px] text-slate-500 dark:text-slate-400">{text}</td></tr>
);
const quota = (n: number) => (n === 0 ? "∞" : String(n));
const gb = (mb: number) => (mb === 0 ? "∞" : `${(mb / 1024).toFixed(mb >= 10240 ? 0 : 1)} GB`);

function useRunner(demo: boolean, setMsg: (m: Msg) => void) {
  const [busy, setBusy] = useState("");
  async function run<T extends { message?: string }>(key: string, fn: () => Promise<T>, okText: string): Promise<T | null> {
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
  }
  return { busy, run };
}

/* ---------------- Accounts + Plans ---------------- */

export function AccountsPage({ demo, roleFilter, currentUser }: {
  demo: boolean; roleFilter?: string;
  /** Signed-in account, so "Login as user" is never offered for yourself. */
  currentUser?: Account | null;
}) {
  const [accounts, setAccounts] = useState<Account[]>(demo ? demoAccounts : []);
  const [plans, setPlans] = useState<Plan[]>(demo ? demoPlans : []);
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const [form, setForm] = useState({ name: "", email: "", password: "", role: roleFilter === "reseller" ? "reseller" : "customer", plan_id: "plan_starter" });
  const [planForm, setPlanForm] = useState({ name: "", disk_gb: "5", bw_gb: "50", websites: "1", databases: "2", email: "5" });
  const [secret, setSecret] = useState("");
  const [query, setQuery] = useState("");
  const [loginAsBusy, setLoginAsBusy] = useState("");
  // rc5: plans are super_admin-only on the backend (POST/PATCH/DELETE
  // /plans) and a reseller may create customers only — hide those controls.
  const actorIsReseller = currentUser?.role === "reseller";

  // rc5 "Login as user" (impersonation): parks the admin token in
  // sessionStorage, switches to the user's token and reloads. The
  // banner's "Return to admin" restores it. Audit-logged server-side.
  async function loginAs(a: Account) {
    if (!window.confirm(
      `Log in as ${a.name} (${a.email})?\n\nYou will see the panel exactly as this ${a.role.replace("_", " ")}. ` +
      `This is recorded in the audit log. Use "Return to admin" in the top banner to come back.`)) return;
    setLoginAsBusy(a.id); setMsg(null);
    try {
      await impersonateAccount(a, {
        demo,
        actor: currentUser ? { id: currentUser.id, email: currentUser.email, name: currentUser.name } : null,
      });
    } catch (e) {
      setMsg({ kind: "err", text: errText(e) });
      setLoginAsBusy("");
    }
  }

  const load = useCallback(async () => {
    if (demo) return;
    const [a, p] = await Promise.allSettled([api.accounts(), api.plans()]);
    if (a.status === "fulfilled") setAccounts(a.value.data ?? []);
    if (p.status === "fulfilled") setPlans(p.value.data ?? []);
  }, [demo]);
  useEffect(() => { void load(); }, [load]);

  const planName = (id?: string) => plans.find((p) => p.id === id)?.name ?? "—";
  const shown = (roleFilter ? accounts.filter((a) => a.role === roleFilter) : accounts)
    .filter((a) => !query.trim() || `${a.name} ${a.email} ${a.role} ${a.status}`.toLowerCase().includes(query.trim().toLowerCase()));

  async function create(e: FormEvent) {
    e.preventDefault();
    const res = await run("create", () => api.createAccount({
      name: form.name.trim(), email: form.email.trim(),
      ...(form.password ? { password: form.password } : {}),
      role: actorIsReseller ? "customer" : form.role, plan_id: form.plan_id,
    }), `Account ${form.email} created.`);
    if (res) {
      if (res.generated_password) setSecret(`Password for ${form.email}: ${res.generated_password}  (shown once — user must change it at first login)`);
      setForm({ ...form, name: "", email: "", password: "" });
      void load();
    }
  }

  return (
    <div className="space-y-5">
      <Banner msg={msg} />
      <StatStrip items={[
        { label: roleFilter === "reseller" ? "Resellers" : "Accounts", value: String(shown.length), sub: `${shown.filter((a) => a.status === "active").length} active`, icon: roleFilter === "reseller" ? "reseller" : "customers" },
        { label: "Hosting plans", value: String(plans.length), sub: plans.map((pl) => pl.name).join(" · ") || "create one below", icon: "package" },
        { label: "Websites (shown)", value: String(shown.reduce((n, a) => n + (a.websites_count ?? 0), 0)), sub: "across these accounts", icon: "laptop" },
        { label: "Databases (shown)", value: String(shown.reduce((n, a) => n + (a.databases_count ?? 0), 0)), sub: "across these accounts", icon: "database" },
      ]} />
      {secret && (
        <p className="rounded-xl bg-amber-500/10 px-4 py-3 font-mono text-[13px] text-amber-800 ring-1 ring-amber-600/25 dark:text-amber-200">{secret}</p>
      )}
      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Add {actorIsReseller ? "customer" : roleFilter === "reseller" ? "reseller" : "account"}</h2>
        <p className="mb-4 text-[12.5px] text-slate-500 dark:text-slate-400">
          {actorIsReseller
            ? "New customers belong to you and only see their own websites and databases. Leave password blank to generate one (shown once)."
            : "Customers only see their own websites and databases. Resellers manage their own customers. Leave password blank to generate one (shown once)."}
        </p>
        <form onSubmit={create} className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <label><span className={labelCls}>Name</span>
            <input required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} className={inputCls} placeholder="Customer name" /></label>
          <label><span className={labelCls}>Email (login)</span>
            <input required type="email" value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} className={inputCls} placeholder="customer@example.com" /></label>
          <label><span className={labelCls}>Password</span>
            <input type="text" value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} className={inputCls} placeholder="Blank = generate" autoComplete="off" /></label>
          <label><span className={labelCls}>Role</span>
            <select value={actorIsReseller ? "customer" : form.role} disabled={actorIsReseller}
              onChange={(e) => setForm({ ...form, role: e.target.value })} className={inputCls}>
              <option value="customer">Customer</option>
              {!actorIsReseller && <option value="reseller">Reseller</option>}
            </select></label>
          <label><span className={labelCls}>Hosting plan</span>
            <select value={form.plan_id} onChange={(e) => setForm({ ...form, plan_id: e.target.value })} className={inputCls}>
              {plans.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select></label>
          <div className="flex items-end"><button className={btnPrimary} disabled={busy === "create"}>{busy === "create" ? "Creating…" : "Add account"}</button></div>
        </form>
      </section>

      <section className={`${card} overflow-hidden`}>
        <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
          <StockIcon slug={roleFilter === "reseller" ? "reseller" : "customers"} size={24} />
          <h2 className="text-[15px] font-extrabold tracking-tight">{roleFilter === "reseller" ? "Reseller accounts" : "All accounts"}</h2>
          <span className="ml-auto"><SearchInput value={query} onChange={setQuery} placeholder="Search name, email, role…" /></span>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[820px] text-left text-[13.5px]">
            {tableHead(["Account", "Role", "Plan", "Websites", "Databases", "Status", "Actions"])}
            <tbody>
              {shown.length ? shown.map((a) => (
                <tr key={a.id} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                  <td className={tdCls}><div className="font-semibold">{a.name}</div>
                    <div className="text-[12px] text-slate-500 dark:text-slate-400">{a.email}</div></td>
                  <td className={tdCls}><Badge tone={a.role === "super_admin" ? "teal" : "slate"}>{a.role.replace("_", " ")}</Badge></td>
                  <td className={tdCls}>{a.role === "super_admin" ? "—" : planName(a.plan_id)}</td>
                  <td className={`${tdCls} tabular-nums`}>{a.websites_count ?? 0}</td>
                  <td className={`${tdCls} tabular-nums`}>{a.databases_count ?? 0}</td>
                  <td className={tdCls}><Badge tone={a.status === "active" ? "green" : "amber"}>{a.status}</Badge></td>
                  <td className={tdCls}>
                    <div className="flex flex-wrap gap-1.5">
                      {(a.role === "customer" || (a.role === "reseller" && !actorIsReseller)) && a.id !== currentUser?.id && (
                        <button className={btnGhost} disabled={loginAsBusy === a.id}
                          title={`See the panel as ${a.email} (audit-logged)`}
                          onClick={() => void loginAs(a)}>
                          {loginAsBusy === a.id ? "Switching…" : "Login as user"}
                        </button>
                      )}
                      {a.role !== "super_admin" && (a.status === "suspended" ? (
                        <button className={btnGhost} onClick={async () => { if (await run(`act-${a.id}`, () => api.activateAccount(a.id), `${a.email} activated.`)) void load(); }}>Activate</button>
                      ) : (
                        <button className={btnGhost} onClick={async () => { if (await run(`sus-${a.id}`, () => api.suspendAccount(a.id), `${a.email} suspended (their websites too).`)) void load(); }}>Suspend</button>
                      ))}
                      {!(actorIsReseller && a.role === "super_admin") && (
                      <button className={btnGhost} onClick={async () => {
                        const res = await run(`rst-${a.id}`, () => api.resetAccountPassword(a.id), `Password reset for ${a.email}.`);
                        if (res?.generated_password) setSecret(`New password for ${a.email}: ${res.generated_password}  (shown once)`);
                      }}>Reset password</button>)}
                      {a.role !== "super_admin" && (
                        <button className={btnDanger} onClick={async () => {
                          if (window.confirm(`Delete account ${a.email}?`)) {
                            if (await run(`del-${a.id}`, () => api.deleteAccount(a.id), `${a.email} deleted.`)) void load();
                          }
                        }}>Delete</button>
                      )}
                    </div>
                  </td>
                </tr>
              )) : emptyRow(7, query ? `No account matches “${query.trim()}”.` : "No accounts yet. Add the first customer above.")}
            </tbody>
          </table>
        </div>
      </section>

      <section className={`${card} overflow-hidden`}>
        <div className="p-5 pb-3">
          <h2 className="text-[15px] font-bold">Hosting plans</h2>
          <p className="mt-1 text-[12.5px] text-slate-500 dark:text-slate-400">Website/database/email limits are enforced. Disk and bandwidth are measured per website (Websites → Usage). 0 = unlimited.{actorIsReseller ? " Plans are managed by the server admin — you can assign them to your customers above." : ""}</p>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[720px] text-left text-[13.5px]">
            {tableHead(["Plan", "Disk", "Bandwidth", "Websites", "Databases", "Email", ""])}
            <tbody>
              {plans.map((p) => (
                <tr key={p.id} className="border-b border-slate-900/5 last:border-0 dark:border-white/5">
                  <td className={`${tdCls} font-semibold`}>{p.name}</td>
                  <td className={tdCls}>{gb(p.disk_mb)}</td>
                  <td className={tdCls}>{gb(p.bandwidth_mb)}</td>
                  <td className={tdCls}>{quota(p.max_websites)}</td>
                  <td className={tdCls}>{quota(p.max_databases)}</td>
                  <td className={tdCls}>{quota(p.max_email)}</td>
                  <td className={tdCls}>
                    {!actorIsReseller && (
                    <button className={btnDanger} onClick={async () => {
                      if (window.confirm(`Delete plan ${p.name}?`)) {
                        if (await run(`delplan-${p.id}`, () => api.deletePlan(p.id), `Plan ${p.name} deleted.`)) void load();
                      }
                    }}>Delete</button>)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {!actorIsReseller && (
        <form className="grid gap-3 border-t border-slate-900/5 p-5 dark:border-white/10 sm:grid-cols-3 lg:grid-cols-7"
          onSubmit={async (e) => {
            e.preventDefault();
            const res = await run("plan", () => api.createPlan({
              name: planForm.name.trim(),
              disk_mb: Math.round(parseFloat(planForm.disk_gb || "0") * 1024),
              bandwidth_mb: Math.round(parseFloat(planForm.bw_gb || "0") * 1024),
              max_websites: parseInt(planForm.websites || "0", 10),
              max_databases: parseInt(planForm.databases || "0", 10),
              max_email: parseInt(planForm.email || "0", 10),
            }), `Plan ${planForm.name} created.`);
            if (res) { setPlanForm({ ...planForm, name: "" }); void load(); }
          }}>
          <label><span className={labelCls}>Plan name</span>
            <input required value={planForm.name} onChange={(e) => setPlanForm({ ...planForm, name: e.target.value })} className={inputCls} placeholder="Pro" /></label>
          {([["disk_gb", "Disk GB"], ["bw_gb", "Bandwidth GB"], ["websites", "Websites"], ["databases", "Databases"], ["email", "Email"]] as const).map(([k, label]) => (
            <label key={k}><span className={labelCls}>{label}</span>
              <input type="number" min="0" value={planForm[k]} onChange={(e) => setPlanForm({ ...planForm, [k]: e.target.value })} className={inputCls} /></label>
          ))}
          <div className="flex items-end"><button className={btnPrimary} disabled={busy === "plan"}>Add plan</button></div>
        </form>)}
      </section>
    </div>
  );
}

/* ---------------- Domains ---------------- */

export function DomainsPage({ websites, demo, refresh, go }: { websites: Website[]; demo: boolean; refresh: () => Promise<void>; go?: (page: string) => void }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const [kind, setKind] = useState("addon");
  const [domain, setDomain] = useState("");
  const [websiteId, setWebsiteId] = useState("");
  const [subLabel, setSubLabel] = useState("");
  const [redirectTo, setRedirectTo] = useState("https://");
  const [code, setCode] = useState("301");
  const [query, setQuery] = useState("");
  const [created, setCreated] = useState<{ access: WebsiteAccess; wordpress: WordPressState } | null>(null);
  const shownSites = websites.filter((w) => !query.trim() || `${w.domain} ${w.kind || "primary"} ${w.status}`.toLowerCase().includes(query.trim().toLowerCase()));
  const primaries = websites.filter((w) => w.kind !== "redirect");

  async function submit(e: FormEvent) {
    e.preventDefault();
    let res: { message?: string } | null = null;
    if (kind === "subdomain") {
      res = await run("dom", () => api.createSubdomain(websiteId || primaries[0]?.id || "", subLabel.trim()), "Subdomain created.");
    } else if (kind === "alias") {
      res = await run("dom", () => api.createDomain({ domain: domain.trim(), kind, website_id: websiteId || primaries[0]?.id }), "Alias added.");
    } else if (kind === "redirect") {
      res = await run("dom", () => api.createDomain({ domain: domain.trim(), kind, redirect_to: redirectTo.trim(), redirect_code: parseInt(code, 10) }), "Redirect created.");
    } else {
      res = await run("dom", () => api.createDomain({ domain: domain.trim(), kind }), "Addon domain created.");
    }
    if (res) {
      const fullDomain = kind === "subdomain"
        ? `${subLabel.trim()}.${(primaries.find((w) => w.id === websiteId) ?? primaries[0])?.domain ?? ""}`
        : domain.trim();
      setCreated(extractWebsiteAccess(res, { domain: fullDomain }));
      setDomain(""); setSubLabel("");
      await refresh().catch(() => undefined);
    }
  }

  return (
    <div className="space-y-5">
      <Banner msg={msg} />
      {created && (
        <section className={`${card} p-5`}>
          <WebsiteAccessPanel access={created.access} wordpress={created.wordpress} go={go}
            title={`${created.access.domain || "Domain"} added — default DNS + mail records are created with it`}
            onDone={() => setCreated(null)} doneLabel="Hide access panel" />
        </section>
      )}
      <StatStrip items={[
        { label: "Domains", value: String(websites.length), sub: `${websites.filter((w) => !w.kind || w.kind === "primary").length} primary sites`, icon: "globe" },
        { label: "Sub / addon", value: String(websites.filter((w) => w.kind && w.kind !== "primary").length), sub: "extra web roots", icon: "tree" },
        { label: "Aliases", value: String(websites.reduce((n, w) => n + (w.aliases?.length ?? 0), 0)), sub: "parked domains", icon: "link" },
        { label: "With SSL", value: `${websites.filter((w) => w.ssl).length} / ${websites.length}`, sub: "HTTPS certificates", icon: "letsencrypt" },
      ]} />
      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Add domain</h2>
        <p className="mb-4 text-[12.5px] text-slate-500 dark:text-slate-400">
          Addon = separate website · Subdomain = own folder under a website · Alias = same website, another domain ·
          Redirect = forward to another URL. Point DNS A records to this server for each domain.
        </p>
        <form onSubmit={submit} className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <label><span className={labelCls}>Type</span>
            <select value={kind} onChange={(e) => setKind(e.target.value)} className={inputCls}>
              <option value="addon">Addon domain</option>
              <option value="subdomain">Subdomain</option>
              <option value="alias">Alias (parked)</option>
              <option value="redirect">Redirect</option>
            </select></label>
          {kind === "subdomain" ? (
            <>
              <label><span className={labelCls}>Parent website</span>
                <select value={websiteId} onChange={(e) => setWebsiteId(e.target.value)} className={inputCls}>
                  {primaries.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>)}
                </select></label>
              <label><span className={labelCls}>Subdomain label</span>
                <input required value={subLabel} onChange={(e) => setSubLabel(e.target.value)} className={inputCls} placeholder="blog" /></label>
            </>
          ) : (
            <label><span className={labelCls}>Domain</span>
              <input required value={domain} onChange={(e) => setDomain(e.target.value)} className={inputCls} placeholder="example.com" /></label>
          )}
          {kind === "alias" && (
            <label><span className={labelCls}>Points to website</span>
              <select value={websiteId} onChange={(e) => setWebsiteId(e.target.value)} className={inputCls}>
                {primaries.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>)}
              </select></label>
          )}
          {kind === "redirect" && (
            <>
              <label><span className={labelCls}>Redirect to</span>
                <input required value={redirectTo} onChange={(e) => setRedirectTo(e.target.value)} className={inputCls} placeholder="https://example.com" /></label>
              <label><span className={labelCls}>Code</span>
                <select value={code} onChange={(e) => setCode(e.target.value)} className={inputCls}>
                  <option value="301">301 permanent</option>
                  <option value="302">302 temporary</option>
                </select></label>
            </>
          )}
          <div className="flex items-end"><button className={btnPrimary} disabled={busy === "dom"}>{busy === "dom" ? "Working…" : "Add"}</button></div>
        </form>
      </section>

      <section className={`${card} overflow-hidden`}>
        <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
          <StockIcon slug="globe" size={24} />
          <h2 className="text-[15px] font-extrabold tracking-tight">All domains</h2>
          <span className="ml-auto"><SearchInput value={query} onChange={setQuery} placeholder="Search domain…" /></span>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[760px] text-left text-[13.5px]">
            {tableHead(["Domain", "Type", "Aliases / Target", "SSL", "Status"])}
            <tbody>
              {shownSites.length ? shownSites.map((w) => (
                <tr key={w.id} className="border-b border-slate-900/5 last:border-0 dark:border-white/5">
                  <td className={`${tdCls} font-semibold`}>{w.domain}</td>
                  <td className={tdCls}><Badge tone="teal">{w.kind || "primary"}</Badge></td>
                  <td className={tdCls}>
                    {w.kind === "redirect" ? <span className="text-slate-500 dark:text-slate-400">→ {w.redirect_to} ({w.redirect_code})</span> :
                      (w.aliases?.length ? (
                        <span className="flex flex-wrap gap-1.5">
                          {w.aliases.map((al) => (
                            <span key={al} className="inline-flex items-center gap-1">
                              <Badge>{al}</Badge>
                              <button aria-label={`Remove alias ${al}`} className="text-red-500" onClick={async () => {
                                if (await run(`alias-${al}`, () => api.deleteAlias(w.id, al), "Alias removed.")) await refresh().catch(() => undefined);
                              }}>✕</button>
                            </span>
                          ))}
                        </span>
                      ) : <span className="text-slate-400">—</span>)}
                  </td>
                  <td className={tdCls}>{w.ssl ? <Badge tone="green">🔒 HTTPS</Badge> : <Badge tone="amber">No SSL</Badge>}</td>
                  <td className={tdCls}><Badge tone={w.status === "active" ? "green" : "amber"}>{w.status}</Badge></td>
                </tr>
              )) : emptyRow(5, query ? `No domain matches “${query.trim()}”.` : "No domains yet. Add a website first, then add subdomains and aliases here.")}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}

/* ---------------- WordPress ---------------- */

export function WordPressPage({ websites, demo, refresh, go }: { websites: Website[]; demo: boolean; refresh: () => Promise<void>; go?: (page: string) => void }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const [websiteId, setWebsiteId] = useState("");
  const [form, setForm] = useState({ title: "", admin_user: "admin", admin_email: "", admin_password: "" });
  const [result, setResult] = useState<{ access: WebsiteAccess; wordpress: WordPressState } | null>(null);
  const [wpError, setWpError] = useState("");
  const targets = websites.filter((w) => w.kind !== "redirect");
  const selected = targets.find((w) => w.id === websiteId) ?? targets[0];

  return (
    <div className="space-y-5">
      <Banner msg={msg} />
      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Install WordPress (one click)</h2>
        <p className="mb-4 text-[12.5px] text-slate-500 dark:text-slate-400">
          Downloads the latest WordPress from wordpress.org, creates a MariaDB database and user,
          writes wp-config.php and creates your admin account. The domain's DNS must point to this
          server to open the site. Existing files in the web root are kept; install is refused if
          WordPress is already there.
        </p>
        <form id="wp-install-form" className="grid gap-3 sm:grid-cols-2" onSubmit={async (e) => {
          e.preventDefault();
          if (!selected) { setMsg({ kind: "err", text: "Add a website first (Websites page)." }); return; }
          const res = await run("wp", () => api.installWordPress(selected.id, {
            title: form.title.trim() || selected.domain,
            admin_user: form.admin_user.trim(),
            admin_email: form.admin_email.trim(),
            ...(form.admin_password ? { admin_password: form.admin_password } : {}),
          }), `WordPress installed on ${selected.domain}.`);
          if (res) {
            const parsed = extractWebsiteAccess(res, {
              domain: selected.domain, phpVersion: selected.php_version,
              sslStatus: selected.ssl ? "active (HTTPS)" : "not issued yet",
              wpUsername: form.admin_user.trim(),
            });
            if (!parsed.wordpress.status) parsed.wordpress = { status: "installed", error: "" };
            setResult(parsed); setWpError("");
            await refresh().catch(() => undefined);
          } else if (!demo) {
            setWpError("WordPress install did not complete — see the error above, fix it, then use Retry. Your form entries are kept.");
          }
        }}>
          <label><span className={labelCls}>Website</span>
            <select value={selected?.id ?? ""} onChange={(e) => setWebsiteId(e.target.value)} className={inputCls}>
              {targets.map((w) => <option key={w.id} value={w.id}>{w.domain}{w.wordpress ? " (WordPress installed)" : ""}</option>)}
            </select></label>
          <label><span className={labelCls}>Site title</span>
            <input value={form.title} onChange={(e) => setForm({ ...form, title: e.target.value })} className={inputCls} placeholder="My Website" /></label>
          <label><span className={labelCls}>Admin username</span>
            <input required value={form.admin_user} onChange={(e) => setForm({ ...form, admin_user: e.target.value })} className={inputCls} /></label>
          <label><span className={labelCls}>Admin email</span>
            <input required type="email" value={form.admin_email} onChange={(e) => setForm({ ...form, admin_email: e.target.value })} className={inputCls} placeholder="you@example.com" /></label>
          <label><span className={labelCls}>Admin password</span>
            <input type="text" value={form.admin_password} onChange={(e) => setForm({ ...form, admin_password: e.target.value })} className={inputCls} placeholder="Blank = generate" autoComplete="off" /></label>
          <div className="flex items-end">
            <button className={btnPrimary} disabled={busy === "wp" || !selected}>
              {busy === "wp" ? "Installing WordPress… (can take a minute)" : "Install WordPress"}
            </button>
          </div>
        </form>
        {busy === "wp" && (
          <p role="status" className="mt-5 rounded-xl bg-teal-500/10 px-4 py-3 text-[13.5px] font-semibold text-pine-800 ring-1 ring-mint-500/30 dark:text-mint-200">
            ⏳ Installing WordPress on {selected?.domain}… downloading WordPress, creating the database and admin user. This can take a minute — do not reload.
          </p>
        )}
        {wpError && !result && (
          <div className="mt-5 rounded-xl bg-red-500/10 px-4 py-3 text-[13.5px] font-medium text-red-700 ring-1 ring-red-600/25 dark:text-red-300">
            <b>WordPress status: failed.</b> {wpError}
            <span className="mt-2 flex"><button type="submit" form="wp-install-form" className={btnPrimary} disabled={busy === "wp"}>
              {busy === "wp" ? "Retrying…" : "↻ Retry WordPress install"}</button></span>
          </div>
        )}
        {result && (
          <div className="mt-5">
            <WebsiteAccessPanel access={result.access} wordpress={result.wordpress} go={go}
              retryBusy={busy === "wp"}
              onRetryWordPress={() => (document.getElementById("wp-install-form") as HTMLFormElement | null)?.requestSubmit()}
              title={`WordPress installed on ${result.access.domain}`}
              onDone={() => setResult(null)} doneLabel="Hide access panel" />
          </div>
        )}
      </section>
      <section className={`${card} overflow-hidden`}>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[620px] text-left text-[13.5px]">
            {tableHead(["Website", "WordPress", "Status"])}
            <tbody>
              {targets.length ? targets.map((w) => (
                <tr key={w.id} className="border-b border-slate-900/5 last:border-0 dark:border-white/5">
                  <td className={`${tdCls} font-semibold`}>{w.domain}</td>
                  <td className={tdCls}>{w.wordpress ? <Badge tone="green">Installed</Badge> : <Badge>Not installed</Badge>}</td>
                  <td className={tdCls}><Badge tone={w.status === "active" ? "green" : "amber"}>{w.status}</Badge></td>
                </tr>
              )) : emptyRow(3, "No websites yet.")}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}

/* ---------------- Settings ---------------- */

export function SettingsPage({ websites, demo, refresh, role = "super_admin", serverIp = "", currentUser, onEmailChanged }: { websites: Website[]; demo: boolean; refresh: () => Promise<void>; role?: PanelRole; serverIp?: string; currentUser?: Account | null; onEmailChanged?: (email: string) => void }) {
  const isAdmin = role === "super_admin"; // panel hostname/SSL endpoints are admin-only
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const [pw, setPw] = useState({ current: "", next: "", confirm: "" });
  const [newEmail, setNewEmail] = useState("");
  const [siteId, setSiteId] = useState("");
  const [php, setPhp] = useState({ memory_mb: "256", upload_mb: "64", max_execution_seconds: "120", phpinfo: false });
  const [logType, setLogType] = useState("error");
  const [logText, setLogText] = useState("");
  const [usage, setUsage] = useState("");
  const site = websites.find((w) => w.id === siteId) ?? websites[0];

  useEffect(() => {
    if (site) setPhp({
      memory_mb: String(site.php_memory_mb || 256),
      upload_mb: String(site.php_upload_mb || 64),
      max_execution_seconds: String(site.php_max_execution_seconds || 120),
      phpinfo: !!site.phpinfo,
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [site?.id]);

  return (
    <div className="grid gap-5 lg:grid-cols-2">
      <div className="space-y-5 lg:col-span-2"><Banner msg={msg} /></div>

      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Profile / login email</h2>
        <p className="mb-4 text-[12.5px] text-slate-500 dark:text-slate-400">
          Signed in as <b>{currentUser?.name || "—"}</b> ({currentUser?.email || "—"}).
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
      </section>

      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Change my password</h2>
        <p className="mb-4 text-[12.5px] text-slate-500 dark:text-slate-400">Other signed-in sessions will be signed out.</p>
        <form className="space-y-3" onSubmit={async (e) => {
          e.preventDefault();
          if (pw.next !== pw.confirm) { setMsg({ kind: "err", text: "New passwords do not match." }); return; }
          const res = await run("pw", () => api.changePassword(pw.current, pw.next), "Password changed.");
          if (res) setPw({ current: "", next: "", confirm: "" });
        }}>
          <label className="block"><span className={labelCls}>Current password</span>
            <input required type="password" value={pw.current} onChange={(e) => setPw({ ...pw, current: e.target.value })} className={inputCls} autoComplete="current-password" /></label>
          <label className="block"><span className={labelCls}>New password (min 8 characters)</span>
            <input required type="password" value={pw.next} onChange={(e) => setPw({ ...pw, next: e.target.value })} className={inputCls} autoComplete="new-password" /></label>
          <label className="block"><span className={labelCls}>Confirm new password</span>
            <input required type="password" value={pw.confirm} onChange={(e) => setPw({ ...pw, confirm: e.target.value })} className={inputCls} autoComplete="new-password" /></label>
          <button className={btnPrimary} disabled={busy === "pw"}>{busy === "pw" ? "Changing…" : "Change password"}</button>
        </form>
      </section>

      {isAdmin && <PanelDomainCard demo={demo} serverIp={serverIp} />}

      <section className={`${card} p-5 lg:col-span-2`}>
        <h2 className="mb-1 text-[15px] font-bold">Website PHP settings, logs &amp; usage</h2>
        <p className="mb-4 text-[12.5px] text-slate-500 dark:text-slate-400">
          Per-website PHP-FPM pool limits. Saving reloads PHP-FPM. Turn phpinfo off after checking.
        </p>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
          <label><span className={labelCls}>Website</span>
            <select value={site?.id ?? ""} onChange={(e) => setSiteId(e.target.value)} className={inputCls}>
              {websites.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>)}
            </select></label>
          <label><span className={labelCls}>Memory (MB)</span>
            <input type="number" min="32" max="4096" value={php.memory_mb} onChange={(e) => setPhp({ ...php, memory_mb: e.target.value })} className={inputCls} /></label>
          <label><span className={labelCls}>Upload limit (MB)</span>
            <input type="number" min="1" max="1024" value={php.upload_mb} onChange={(e) => setPhp({ ...php, upload_mb: e.target.value })} className={inputCls} /></label>
          <label><span className={labelCls}>Max execution (sec)</span>
            <input type="number" min="5" max="3600" value={php.max_execution_seconds} onChange={(e) => setPhp({ ...php, max_execution_seconds: e.target.value })} className={inputCls} /></label>
          <label className="flex cursor-pointer items-center gap-2.5 self-end rounded-lg bg-sand-100 px-3.5 py-3 text-[13.5px] font-medium dark:bg-white/[.05]">
            <input type="checkbox" checked={php.phpinfo} onChange={(e) => setPhp({ ...php, phpinfo: e.target.checked })} className="h-4 w-4" />
            phpinfo page
          </label>
        </div>
        <div className="mt-4 flex flex-wrap gap-2">
          <button className={btnPrimary} disabled={busy === "php" || !site} onClick={async () => {
            if (!site) return;
            const res = await run("php", () => api.phpSettings(site.id, {
              memory_mb: parseInt(php.memory_mb, 10), upload_mb: parseInt(php.upload_mb, 10),
              max_execution_seconds: parseInt(php.max_execution_seconds, 10), phpinfo: php.phpinfo,
            }), "PHP settings saved.");
            if (res) await refresh().catch(() => undefined);
          }}>{busy === "php" ? "Saving…" : "Save PHP settings"}</button>
          <select value={logType} onChange={(e) => setLogType(e.target.value)} className={`${inputCls} w-[150px]`} aria-label="Log type">
            <option value="error">Error log</option>
            <option value="access">Access log</option>
          </select>
          <button className={btnGhost} disabled={!site} title={!site ? "Disabled: add a website first" : undefined} onClick={async () => {
            if (!site) return;
            if (demo) { setMsg(DEMO_MSG); return; }
            try {
              const r = await api.websiteLogs(site.id, logType);
              setLogText(r.data.lines || "(empty)");
            } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
          }}>View logs</button>
          <button className={btnGhost} disabled={!site} title={!site ? "Disabled: add a website first" : undefined} onClick={async () => {
            if (!site) return;
            if (demo) { setMsg(DEMO_MSG); return; }
            try {
              const r = await api.websiteUsage(site.id);
              setUsage(`${r.data.domain}: disk ${r.data.disk_mb} MB · bandwidth ≈ ${r.data.bandwidth_mb.toFixed(2)} MB · ${r.data.requests} requests. ${r.data.note}`);
            } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
          }}>Check usage</button>
        </div>
        {usage && <p className="mt-4 rounded-xl bg-sand-100 px-4 py-3 text-[13.5px] dark:bg-white/[.05]">{usage}</p>}
        {logText && (
          <pre className="nice-scroll mt-4 max-h-[380px] overflow-auto rounded-xl bg-pine-950 p-4 font-mono text-[12px] leading-relaxed text-emerald-100">{logText}</pre>
        )}
      </section>
    </div>
  );
}
