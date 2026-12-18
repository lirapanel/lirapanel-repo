// SPDX-License-Identifier: AGPL-3.0-only
// v0.7.0 page: white-label branding, API tokens + CLI, sessions,
// email v2 (logs/deliverability/rate limit/webmail/rspamd),
// security v2 (integrity/malware/ModSecurity), resource usage.
import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { DEMO_TOKEN, getToken } from "./api";

const card = "rounded-2xl bg-white ring-1 ring-slate-900/[.06] shadow-[0_1px_2px_rgba(16,24,40,.05),0_12px_32px_-20px_rgba(16,24,40,.22)] dark:bg-[#121c2e] dark:ring-white/10 dark:shadow-none";
const inputCls = "w-full rounded-[10px] bg-white px-3.5 py-2.5 text-[14px] text-ink ring-1 ring-slate-900/10 outline-none placeholder:text-slate-400 focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:ring-white/15 dark:text-slate-100 dark:placeholder:text-slate-500";
const labelCls = "mb-1.5 block text-[13px] font-semibold";
const btnPrimary = "rounded-[10px] bg-[#0b1424] px-4 py-2.5 text-[13.5px] font-bold text-white shadow-sm transition hover:bg-pine-800 disabled:opacity-50 dark:bg-slate-100 dark:text-slate-900 dark:hover:bg-white";
const btnGhost = "rounded-lg bg-white px-3 py-1.5 text-[12.5px] font-semibold text-slate-700 ring-1 ring-slate-900/10 transition hover:bg-sand-100 hover:text-ink disabled:opacity-50 dark:bg-white/[.04] dark:text-slate-200 dark:ring-white/15 dark:hover:bg-white/10 dark:hover:text-white";
const btnDanger = "rounded-lg bg-white px-3 py-1.5 text-[12.5px] font-semibold text-red-700 ring-1 ring-red-600/25 transition hover:bg-red-500/10 disabled:opacity-50 dark:bg-transparent dark:text-red-300";
const thCls = "px-5 py-3 font-semibold";
const tdCls = "px-5 py-3.5";
const noteCls = "text-[12.5px] leading-relaxed text-slate-500 dark:text-slate-400";
const preCls = "nice-scroll max-h-[300px] overflow-auto whitespace-pre-wrap break-all rounded-xl bg-[#0a1517] p-4 font-mono text-[12px] leading-relaxed text-slate-100";

type Msg = { kind: "ok" | "err"; text: string } | null;
type Row = Record<string, unknown>;
const errText = (e: unknown) => (e instanceof Error ? e.message : "Request failed");
const DEMO_MSG: Msg = { kind: "err", text: "Demo mode — sign in on a real install to make changes." };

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
  };
  return <span className={`inline-flex rounded-full px-2 py-0.5 text-[11px] font-semibold ring-1 ${tones[tone] ?? tones.slate}`}>{children}</span>;
}
const tableHead = (cols: string[]) => (
  <thead><tr className="border-b border-slate-900/[.06] bg-slate-50 text-[11px] uppercase tracking-wider text-slate-400 dark:border-white/10 dark:bg-white/[.03]">
    {cols.map((c) => <th key={c} className={thCls}>{c}</th>)}
  </tr></thead>
);

async function req(path: string, method = "GET", body?: unknown): Promise<Row> {
  const token = getToken();
  const res = await fetch(path, {
    method,
    headers: { "Content-Type": "application/json",
      ...(token && token !== DEMO_TOKEN ? { Authorization: `Bearer ${token}` } : {}) },
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
  const text = await res.text();
  let parsed: Row = {};
  try { parsed = JSON.parse(text) as Row; } catch { /* keep */ }
  if (!res.ok) {
    const e = parsed.error as Row | undefined;
    throw new Error(String(e?.message ?? parsed.message ?? `Request failed (${res.status})`));
  }
  return parsed;
}
const dataOf = (r: Row): unknown => r.data;
const listOf = (r: Row): Row[] => (Array.isArray(r.data) ? (r.data as Row[]) : []);
const rowOf = (r: Row): Row => (r.data && typeof r.data === "object" ? (r.data as Row) : {});
const f = (r: Row, k: string): string => {
  const fields = (r.fields ?? {}) as Row;
  const v = r[k] ?? fields[k];
  return v === undefined || v === null ? "" : String(v);
};

export const V7_TABS = ["branding", "tokens", "sessions", "email", "security", "usage"] as const;
export function V7Page({ demo, initialTab = "" }: { demo: boolean; initialTab?: string }) {
  const [tab, setTab] = useState<string>(
    (V7_TABS as readonly string[]).includes(initialTab) ? initialTab : "branding");
  useEffect(() => {
    if ((V7_TABS as readonly string[]).includes(initialTab)) setTab(initialTab);
  }, [initialTab]);
  const selectTab = (id: string) => {
    setTab(id);
    window.history.pushState(null, "", `#api/${id}`); window.dispatchEvent(new HashChangeEvent("hashchange"));
  };
  const [msg, setMsg] = useState<Msg>(null);
  const [busy, setBusy] = useState("");
  const tabs = [
    ["branding", "White-label"], ["tokens", "API Tokens & CLI"], ["sessions", "Sessions"],
    ["email", "Email Tools"], ["security", "Security Checks"], ["usage", "Resource Usage"],
  ] as const;

  async function run(key: string, fn: () => Promise<Row>, ok: string): Promise<Row | null> {
    if (demo) { setMsg(DEMO_MSG); return null; }
    setBusy(key); setMsg(null);
    try {
      const r = await fn();
      setMsg({ kind: "ok", text: String(r.message ?? ok) });
      return r;
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); return null; }
    finally { setBusy(""); }
  }

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-[24px] font-bold tracking-tight">API, Branding &amp; Tools</h1>
        <p className={noteCls}>White-label branding, scoped API tokens for the CLI, session control, email deliverability, security checks and disk-usage warnings.</p>
      </div>
      <div className="flex flex-wrap gap-2">
        {tabs.map(([id, label]) => (
          <button key={id} onClick={() => selectTab(id)}
            className={`rounded-full px-4 py-2 text-[13px] font-semibold ring-1 ${tab === id
              ? "bg-pine-900 text-white ring-pine-900" : "ring-slate-900/10 hover:bg-sand-100 dark:ring-white/15 dark:hover:bg-white/10"}`}>{label}</button>
        ))}
      </div>
      <Banner msg={msg} />
      <div data-section={tab}>
        {tab === "branding" && <BrandingTab demo={demo} run={run} busy={busy} />}
        {tab === "tokens" && <TokensTab demo={demo} run={run} busy={busy} />}
        {tab === "sessions" && <SessionsTab demo={demo} run={run} busy={busy} />}
        {tab === "email" && <EmailTab demo={demo} run={run} busy={busy} setMsg={setMsg} />}
        {tab === "security" && <SecurityTab demo={demo} run={run} busy={busy} setMsg={setMsg} />}
        {tab === "usage" && <UsageTab demo={demo} />}
      </div>
    </div>
  );
}

type RunFn = (key: string, fn: () => Promise<Row>, ok: string) => Promise<Row | null>;

function BrandingTab({ demo, run, busy }: { demo: boolean; run: RunFn; busy: string }) {
  const [form, setForm] = useState({ panel_name: "", logo_text: "", primary_color: "#0c2b2e", accent_color: "#2dd4bf", login_message: "", support_email: "" });
  const [scope, setScope] = useState("global");
  useEffect(() => {
    if (demo) return;
    req("/api/v1/branding/effective").then((r) => {
      const d = rowOf(r);
      setForm({ panel_name: f(d, "panel_name"), logo_text: f(d, "logo_text"),
        primary_color: f(d, "primary_color") || "#0c2b2e", accent_color: f(d, "accent_color") || "#2dd4bf",
        login_message: f(d, "login_message"), support_email: f(d, "support_email") });
    }).catch(() => undefined);
  }, [demo]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    await run("brand", () => req(scope === "global" ? "/api/v1/branding" : "/api/v1/branding/reseller", "PUT", form),
      "Branding saved — refresh to see it.");
  }
  const set = (k: string) => (e: { target: { value: string } }) => setForm({ ...form, [k]: e.target.value });
  return (
    <form onSubmit={submit} className={`${card} space-y-4 p-6`}>
      <h2 className="text-[15px] font-bold">White-label branding</h2>
      <p className={noteCls}>Admin sets the panel name, logo text, colours and login message. Resellers can set their own — their customers see the reseller brand. Default is LiraPanel.</p>
      <div className="grid gap-4 sm:grid-cols-2">
        <div><label className={labelCls}>Apply to</label>
          <select className={inputCls} value={scope} onChange={(e) => setScope(e.target.value)}>
            <option value="global">Whole panel (admin)</option>
            <option value="reseller">My reseller brand</option>
          </select></div>
        <div><label className={labelCls}>Panel name</label><input className={inputCls} value={form.panel_name} onChange={set("panel_name")} placeholder="LiraPanel" /></div>
        <div><label className={labelCls}>Logo text</label><input className={inputCls} value={form.logo_text} onChange={set("logo_text")} placeholder="YourHost" /></div>
        <div><label className={labelCls}>Support email</label><input className={inputCls} value={form.support_email} onChange={set("support_email")} placeholder="support@example.com" /></div>
        <div><label className={labelCls}>Primary colour</label><input type="color" className={`${inputCls} h-[44px]`} value={form.primary_color} onChange={set("primary_color")} /></div>
        <div><label className={labelCls}>Accent colour</label><input type="color" className={`${inputCls} h-[44px]`} value={form.accent_color} onChange={set("accent_color")} /></div>
      </div>
      <div><label className={labelCls}>Login message</label><input className={inputCls} value={form.login_message} onChange={set("login_message")} placeholder="Welcome to your hosting panel" /></div>
      <button className={btnPrimary} disabled={busy === "brand"}>Save branding</button>
    </form>
  );
}

function TokensTab({ demo, run, busy }: { demo: boolean; run: RunFn; busy: string }) {
  const [tokens, setTokens] = useState<Row[]>([]);
  const [name, setName] = useState("");
  const [scopes, setScopes] = useState<string[]>(["read"]);
  const [created, setCreated] = useState("");
  const load = useCallback(async () => {
    if (demo) return;
    try { setTokens(listOf(await req("/api/v1/api-tokens"))); } catch { /* shown on action */ }
  }, [demo]);
  useEffect(() => { void load(); }, [load]);
  async function create(e: FormEvent) {
    e.preventDefault();
    const r = await run("tok", () => req("/api/v1/api-tokens", "POST", { name, scopes }), "Token created.");
    if (r) { setCreated(String(r.token ?? "")); setName(""); void load(); }
  }
  const toggle = (s: string) => setScopes(scopes.includes(s) ? scopes.filter((x) => x !== s) : [...scopes, s]);
  return (
    <div className="space-y-5">
      <form onSubmit={create} className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Create API token</h2>
        <p className={noteCls}>Scoped tokens for automation and the <code>lirapanel</code> CLI. Shown once; only a hash is stored. <code>read</code> = GET only; write scopes are per-area.</p>
        <div className="grid gap-4 sm:grid-cols-2">
          <div><label className={labelCls}>Name</label><input className={inputCls} value={name} onChange={(e) => setName(e.target.value)} placeholder="my-cli" required /></div>
          <div><label className={labelCls}>Scopes</label>
            <div className="flex flex-wrap gap-2 pt-1">
              {["read", "websites", "servers", "backups", "monitoring"].map((s) => (
                <button type="button" key={s} onClick={() => toggle(s)}
                  className={`rounded-full px-3 py-1.5 text-[12.5px] font-semibold ring-1 ${scopes.includes(s) ? "bg-pine-900 text-white" : "ring-slate-900/15 dark:ring-white/20"}`}>{s}</button>
              ))}
            </div></div>
        </div>
        <button className={btnPrimary} disabled={busy === "tok"}>Create token</button>
        {created && <div><p className={labelCls}>Copy now — shown once</p><pre className={preCls}>{created}</pre>
          <pre className={`${preCls} mt-2`}>{`LIRAPANEL_URL=https://SERVER_IP:2087 LIRAPANEL_TOKEN=${created} lirapanel status\nlirapanel websites list\nlirapanel websites create example.com\nlirapanel servers list\nlirapanel backup create <website-id>`}</pre></div>}
      </form>
      <section className={`${card} overflow-x-auto`}>
        <table className="w-full min-w-[560px] text-left text-[13.5px]">{tableHead(["Name", "Prefix", "Scopes", "Last used", ""])}
          <tbody>{tokens.length === 0
            ? <tr><td colSpan={5} className="px-5 py-8 text-center text-slate-500">No tokens yet.</td></tr>
            : tokens.map((t) => (
              <tr key={f(t, "id")} className="border-b border-slate-900/5 dark:border-white/5">
                <td className={tdCls}>{f(t, "name")}</td><td className={`${tdCls} font-mono`}>{f(t, "prefix")}…</td>
                <td className={tdCls}>{String(((t.fields as Row)?.scopes as unknown[] ?? []).join(", "))}</td>
                <td className={tdCls}>{f(t, "last_used_at") || "never"}</td>
                <td className={tdCls}><button className={btnDanger} onClick={async () => {
                  await run("del", () => req(`/api/v1/api-tokens/${f(t, "id")}`, "DELETE"), "Token revoked."); void load();
                }}>Revoke</button></td>
              </tr>))}</tbody></table>
      </section>
    </div>
  );
}

function SessionsTab({ demo, run, busy }: { demo: boolean; run: RunFn; busy: string }) {
  const [sessions, setSessions] = useState<Row[]>([]);
  const load = useCallback(async () => {
    if (demo) return;
    try { setSessions(listOf(await req("/api/v1/auth/sessions"))); } catch { /* */ }
  }, [demo]);
  useEffect(() => { void load(); }, [load]);
  return (
    <section className={`${card} overflow-x-auto`}>
      <div className="flex items-center px-5 py-4">
        <h2 className="text-[15px] font-bold">Your sessions</h2>
        <button className={`${btnGhost} ml-auto`} disabled={busy === "rev"} onClick={async () => {
          await run("rev", () => req("/api/v1/auth/sessions/revoke-others", "POST", {}), "Other sessions signed out."); void load();
        }}>Sign out other sessions</button>
      </div>
      <table className="w-full min-w-[560px] text-left text-[13.5px]">{tableHead(["IP", "Browser / device", "Started", "Expires", ""])}
        <tbody>{sessions.length === 0
          ? <tr><td colSpan={5} className="px-5 py-8 text-center text-slate-500">{demo ? "Demo mode." : "No sessions listed."}</td></tr>
          : sessions.map((s) => (
            <tr key={f(s, "id")} className="border-b border-slate-900/5 dark:border-white/5">
              <td className={tdCls}>{f(s, "ip") || "—"} {s.current === true && <Badge tone="green">this session</Badge>}</td>
              <td className={`${tdCls} max-w-[280px] truncate`}>{f(s, "user_agent") || "—"}</td>
              <td className={tdCls}>{f(s, "created_at") ? new Date(f(s, "created_at")).toLocaleString() : "—"}</td>
              <td className={tdCls}>{f(s, "expires_at") ? new Date(f(s, "expires_at")).toLocaleString() : "—"}</td>
              <td className={tdCls}>{s.current !== true && <button className={btnDanger} onClick={async () => {
                await run("rev1", () => req(`/api/v1/auth/sessions/${f(s, "id")}`, "DELETE"), "Session revoked."); void load();
              }}>Revoke</button>}</td>
            </tr>))}</tbody></table>
      <p className={`${noteCls} px-5 pb-4`}>Sessions live in API memory — restarting the API signs everyone out.</p>
    </section>
  );
}

function EmailTab({ demo, run, busy, setMsg }: { demo: boolean; run: RunFn; busy: string; setMsg: (m: Msg) => void }) {
  const [domain, setDomain] = useState("");
  const [checks, setChecks] = useState<Row[]>([]);
  const [score, setScore] = useState("");
  const [logs, setLogs] = useState<string[]>([]);
  const [logNote, setLogNote] = useState("");
  const [rate, setRate] = useState("200");
  const [webmail, setWebmail] = useState("");
  useEffect(() => {
    if (demo) return;
    req("/api/v1/mail/rate-limit").then((r) => setRate(String(rowOf(r).messages_per_hour ?? 200))).catch(() => undefined);
  }, [demo]);
  return (
    <div className="space-y-5">
      <section className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Deliverability checklist</h2>
        <p className={noteCls}>Real DNS lookups for MX, SPF, DKIM, DMARC and PTR. Port 25 and PTR are provider-side — the panel tells you exactly what to fix.</p>
        <form className="flex flex-wrap gap-3" onSubmit={async (e) => {
          e.preventDefault();
          const r = await run("deliv", () => req(`/api/v1/mail/deliverability?domain=${encodeURIComponent(domain)}`), "Check done.");
          if (r) { setChecks(listOf(r)); setScore(String(r.score ?? "")); }
        }}>
          <input className={`${inputCls} max-w-[320px]`} value={domain} onChange={(e) => setDomain(e.target.value)} placeholder="example.com" required />
          <button className={btnPrimary} disabled={busy === "deliv"}>Check DNS</button>
          {score && <Badge tone="green">{score}</Badge>}
        </form>
        {checks.length > 0 && <table className="w-full text-left text-[13.5px]">{tableHead(["Check", "Status", "Detail / fix"])}
          <tbody>{checks.map((c) => (
            <tr key={f(c, "name")} className="border-b border-slate-900/5 dark:border-white/5">
              <td className={tdCls}>{f(c, "name")}</td>
              <td className={tdCls}><Badge tone={f(c, "status") === "ok" ? "green" : f(c, "status") === "missing" ? "red" : "amber"}>{f(c, "status")}</Badge></td>
              <td className={tdCls}>{f(c, "detail")}{f(c, "fix") && <span className="block text-slate-500">Fix: {f(c, "fix")}</span>}</td>
            </tr>))}</tbody></table>}
      </section>
      <section className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Mail logs · rate limit · webmail</h2>
        <div className="flex flex-wrap gap-3">
          <button className={btnGhost} onClick={async () => {
            const r = await run("logs", () => req("/api/v1/mail/logs?lines=100"), "Logs loaded.");
            if (r) { setLogs((dataOf(r) as string[]) ?? []); setLogNote(String(r.note ?? "")); }
          }}>Load mail log</button>
          <span className="flex items-center gap-2 text-[13px]">Outbound limit
            <input className={`${inputCls} w-[100px]`} type="number" value={rate} onChange={(e) => setRate(e.target.value)} /> /hour
            <button className={btnGhost} onClick={() => run("rate", () => req("/api/v1/mail/rate-limit", "PUT", { messages_per_hour: Number(rate) }), "Rate limit saved.")}>Save</button></span>
        </div>
        {logNote && <p className={noteCls}>{logNote}</p>}
        {logs.length > 0 && <pre className={preCls}>{logs.join("\n")}</pre>}
        <form className="flex flex-wrap gap-3" onSubmit={async (e) => {
          e.preventDefault();
          await run("webmail", () => req("/api/v1/mail/webmail/config", "POST", { domain: webmail }), "Webmail config generated.");
        }}>
          <input className={`${inputCls} max-w-[320px]`} value={webmail} onChange={(e) => setWebmail(e.target.value)} placeholder="webmail.example.com" required />
          <button className={btnGhost} disabled={busy === "webmail"}>Generate WebMail config + vhost</button>
        </form>
        <p className={noteCls}>Rspamd spam filtering is opt-in: <code>curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-rspamd</code>, then follow the milter wiring note it writes (not auto-enabled — a broken milter can stop all mail). Webmail needs <code>--with-webmail</code> + WebMail setup.</p>
        <button className="hidden" onClick={() => setMsg(null)} aria-hidden />
      </section>
    </div>
  );
}

function SecurityTab({ demo, run, busy }: { demo: boolean; run: RunFn; busy: string; setMsg: (m: Msg) => void }) {
  const [integrity, setIntegrity] = useState<Row[]>([]);
  const [websites, setWebsites] = useState<Row[]>([]);
  const [siteId, setSiteId] = useState("");
  const [scan, setScan] = useState("");
  useEffect(() => {
    if (demo) return;
    req("/api/v1/websites").then((r) => setWebsites(listOf(r))).catch(() => undefined);
  }, [demo]);
  return (
    <div className="space-y-5">
      <section className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Panel file integrity</h2>
        <p className={noteCls}>Live SHA-256 of panel binaries — compare with the release <code>SHA256SUMS</code>.</p>
        <button className={btnGhost} onClick={async () => {
          const r = await run("int", () => req("/api/v1/security/integrity"), "Checksums computed.");
          if (r) setIntegrity(listOf(r));
        }}>Compute checksums</button>
        {integrity.length > 0 && <pre className={preCls}>{integrity.map((i) => `${f(i, "file")}\n  ${f(i, "sha256") || f(i, "status")}`).join("\n")}</pre>}
      </section>
      <section className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Malware scan (ClamAV)</h2>
        <p className={noteCls}>Scans website files with clamscan when installed (<code>install.sh --with-clamav</code>). If ClamAV is missing the panel says so — no fake “clean” result. Infected files are reported, never auto-deleted.</p>
        <div className="flex flex-wrap gap-3">
          <select className={`${inputCls} max-w-[320px]`} value={siteId} onChange={(e) => setSiteId(e.target.value)}>
            <option value="">Select website…</option>
            {websites.map((w) => <option key={f(w, "id")} value={f(w, "id")}>{f(w, "domain")}</option>)}
          </select>
          <button className={btnPrimary} disabled={busy === "scan" || !siteId} onClick={async () => {
            const r = await run("scan", () => req("/api/v1/security/malware-scan", "POST", { website_id: siteId }), "Scan finished.");
            if (r) { const d = rowOf(r); setScan(`${f(d, "status")}\n${f(d, "output")}`); }
          }}>Scan website</button>
        </div>
        {scan && <pre className={preCls}>{scan}</pre>}
        <p className={noteCls}>ModSecurity WAF is opt-in: <code>install.sh --with-modsecurity</code> (DetectionOnly first — blocking mode can break WordPress uploads; see docs/SECURITY-V2.md).</p>
      </section>
    </div>
  );
}

function UsageTab({ demo }: { demo: boolean }) {
  const [rows, setRows] = useState<Row[]>([]);
  const [note, setNote] = useState("");
  useEffect(() => {
    if (demo) return;
    req("/api/v1/resources/usage").then((r) => { setRows(listOf(r)); setNote(String(r.note ?? "")); }).catch(() => undefined);
  }, [demo]);
  return (
    <section className={`${card} overflow-x-auto`}>
      <div className="px-5 py-4"><h2 className="text-[15px] font-bold">Disk usage vs plan</h2>
        <p className={noteCls}>{note || "Warnings at 80% and 100% of plan disk. Node/Python apps also get systemd CPU/memory/task limits; PHP sites get per-pool limits."}</p></div>
      <table className="w-full min-w-[560px] text-left text-[13.5px]">{tableHead(["Website", "Used", "Plan", "Usage", "Warning"])}
        <tbody>{rows.length === 0
          ? <tr><td colSpan={5} className="px-5 py-8 text-center text-slate-500">{demo ? "Demo mode." : "No websites yet."}</td></tr>
          : rows.map((r) => (
            <tr key={f(r, "website_id")} className="border-b border-slate-900/5 dark:border-white/5">
              <td className={tdCls}>{f(r, "domain")}</td>
              <td className={tdCls}>{f(r, "disk_mb")} MB</td>
              <td className={tdCls}>{Number(f(r, "plan_disk_mb")) > 0 ? `${f(r, "plan_disk_mb")} MB` : "unlimited"}</td>
              <td className={tdCls}>{Number(f(r, "plan_disk_mb")) > 0 ? `${f(r, "percent")}%` : "—"}</td>
              <td className={tdCls}>{f(r, "warning") ? <Badge tone="amber">{f(r, "warning")}</Badge> : <Badge tone="green">ok</Badge>}</td>
            </tr>))}</tbody></table>
    </section>
  );
}
