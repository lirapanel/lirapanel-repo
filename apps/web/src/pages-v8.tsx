// SPDX-License-Identifier: AGPL-3.0-only
// v0.8.0 page ("Platform v0.8"): PHP versions per website, AI assistant
// (bring-your-own key, confirm-before-action), cloud providers
// (Hetzner / DigitalOcean / Vultr / Cloudflare), RBAC roles + SSO (OIDC)
// settings, and web-server choice with config preview.
// Secrets (AI key, cloud tokens, SSO client secret) are write-only here:
// they are sent to the API and never read back or displayed.
import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { DEMO_TOKEN, getToken, type Website } from "./api";

const card = "rounded-2xl bg-white ring-1 ring-slate-900/[.06] shadow-[0_1px_2px_rgba(16,24,40,.05),0_12px_32px_-20px_rgba(16,24,40,.22)] dark:bg-[#121c2e] dark:ring-white/10 dark:shadow-none";
const inputCls = "w-full rounded-[10px] bg-white px-3.5 py-2.5 text-[14px] text-ink ring-1 ring-slate-900/10 outline-none placeholder:text-slate-400 focus:ring-2 focus:ring-mint-500 disabled:opacity-50 dark:bg-white/[.05] dark:ring-white/15 dark:text-slate-100 dark:placeholder:text-slate-500";
const labelCls = "mb-1.5 block text-[13px] font-semibold";
const btnPrimary = "rounded-[10px] bg-[#0b1424] px-4 py-2.5 text-[13.5px] font-bold text-white shadow-sm transition hover:bg-pine-800 disabled:opacity-50 dark:bg-slate-100 dark:text-slate-900 dark:hover:bg-white";
const btnGhost = "rounded-lg bg-white px-3 py-1.5 text-[12.5px] font-semibold text-slate-700 ring-1 ring-slate-900/10 transition hover:bg-sand-100 hover:text-ink disabled:opacity-50 dark:bg-white/[.04] dark:text-slate-200 dark:ring-white/15 dark:hover:bg-white/10 dark:hover:text-white";
const btnDanger = "rounded-lg bg-white px-3 py-1.5 text-[12.5px] font-semibold text-red-700 ring-1 ring-red-600/25 transition hover:bg-red-500/10 disabled:opacity-50 dark:bg-transparent dark:text-red-300";
const thCls = "px-5 py-3 font-semibold";
const tdCls = "px-5 py-3.5 align-top";
const noteCls = "text-[12.5px] leading-relaxed text-slate-500 dark:text-slate-400";
const preCls = "nice-scroll max-h-[320px] overflow-auto whitespace-pre-wrap break-all rounded-xl bg-[#0a1517] p-4 font-mono text-[12px] leading-relaxed text-slate-100";
const checkCls = "flex items-start gap-2.5 text-[13.5px] leading-relaxed";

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
function Warn({ children }: { children: ReactNode }) {
  return <p className="rounded-xl bg-amber-500/10 px-4 py-3 text-[13.5px] leading-relaxed text-amber-800 ring-1 ring-amber-600/25 dark:text-amber-200">{children}</p>;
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
const emptyRow = (cols: number, text: string) => (
  <tr><td colSpan={cols} className="px-5 py-8 text-center text-[13.5px] text-slate-500 dark:text-slate-400">{text}</td></tr>
);
function DemoNote({ children }: { children: ReactNode }) {
  return (
    <div className={`${card} space-y-2 p-6`}>
      <h2 className="text-[15px] font-bold">Demo mode</h2>
      <p className={noteCls}>{children}</p>
      <p className={noteCls}>Nothing is loaded from or sent to an API in demo mode, and all write actions on this page are disabled. Sign in on a real install to use this.</p>
    </div>
  );
}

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
const listOf = (r: Row): Row[] => (Array.isArray(r.data) ? (r.data as Row[]) : []);
const rowOf = (r: Row): Row => (r.data && typeof r.data === "object" && !Array.isArray(r.data) ? (r.data as Row) : {});
const f = (r: Row, k: string): string => {
  const fields = (r.fields ?? {}) as Row;
  const v = r[k] ?? fields[k];
  return v === undefined || v === null ? "" : String(v);
};
const truthy = (r: Row, k: string): boolean => {
  const fields = (r.fields ?? {}) as Row;
  const v = r[k] ?? fields[k];
  return v === true || v === 1 || v === "1" || v === "true";
};
const strList = (v: unknown): string[] =>
  Array.isArray(v) ? v.map((x) => (x && typeof x === "object" ? f(x as Row, "name") || JSON.stringify(x) : String(x))) : [];
const fieldList = (r: Row, k: string): string[] => {
  const fields = (r.fields ?? {}) as Row;
  return strList(r[k] ?? fields[k]);
};
const jsonText = (v: unknown): string => {
  try { return JSON.stringify(v, null, 2); } catch { return String(v); }
};

type RunFn = (key: string, fn: () => Promise<Row>, ok: string) => Promise<Row | null>;
interface TabProps { demo: boolean; run: RunFn; busy: string; setMsg: (m: Msg) => void }

export function V8Page({ demo, websites, refresh }: {
  demo: boolean; websites: Website[]; refresh: () => Promise<void> | void;
}) {
  const [tab, setTab] = useState("php");
  const [msg, setMsg] = useState<Msg>(null);
  const [busy, setBusy] = useState("");
  const tabs = [
    ["php", "PHP Versions"], ["ai", "AI Assistant"], ["cloud", "Cloud"],
    ["roles", "Roles & SSO"], ["webserver", "Web Server"],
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
  const tabProps: TabProps = { demo, run, busy, setMsg };

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-[24px] font-bold tracking-tight">Platform v0.8</h1>
        <p className={noteCls}>v0.8.0 — per-website PHP versions, an optional AI assistant (your own API key), cloud providers, custom roles with SSO settings, and web-server choice. Secrets you enter here are write-only: they are never shown again.</p>
      </div>
      <div className="flex flex-wrap gap-2">
        {tabs.map(([id, label]) => (
          <button key={id} onClick={() => { setTab(id); setMsg(null); }}
            className={`rounded-full px-4 py-2 text-[13px] font-semibold ring-1 ${tab === id
              ? "bg-pine-900 text-white ring-pine-900" : "ring-slate-900/10 hover:bg-sand-100 dark:ring-white/15 dark:hover:bg-white/10"}`}>{label}</button>
        ))}
      </div>
      <Banner msg={msg} />
      {tab === "php" && <PhpTab {...tabProps} websites={websites} refresh={refresh} />}
      {tab === "ai" && <AiTab {...tabProps} />}
      {tab === "cloud" && <CloudTab {...tabProps} />}
      {tab === "roles" && <RolesTab {...tabProps} />}
      {tab === "webserver" && <WebServerTab {...tabProps} />}
    </div>
  );
}

/* ---------- 1. PHP versions ---------- */

function PhpTab({ demo, run, busy, setMsg, websites, refresh }: TabProps & {
  websites: Website[]; refresh: () => Promise<void> | void;
}) {
  const [versions, setVersions] = useState<Row[]>([]);
  const [note, setNote] = useState("");
  const [loaded, setLoaded] = useState(false);
  const [siteId, setSiteId] = useState("");
  const [version, setVersion] = useState("");

  const load = useCallback(async () => {
    if (demo) return;
    try {
      const r = await req("/api/v1/php/versions");
      const d = rowOf(r);
      const list = Array.isArray(d.versions) ? (d.versions as Row[]) : listOf(r);
      setVersions(list);
      setNote(f(d, "note") || String(r.note ?? ""));
      setLoaded(true);
      setVersion((cur) => cur || f(list.find((v) => truthy(v, "installed")) ?? {}, "version"));
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
  }, [demo, setMsg]);
  useEffect(() => { void load(); }, [load]);
  useEffect(() => { if (!siteId && websites.length > 0) setSiteId(websites[0].id); }, [websites, siteId]);

  const site = websites.find((w) => w.id === siteId);
  async function switchVersion(e: FormEvent) {
    e.preventDefault();
    if (!siteId || !version) return;
    const r = await run("php-switch",
      () => req(`/api/v1/websites/${encodeURIComponent(siteId)}/php-version`, "POST", { version }),
      `PHP ${version} applied${site ? ` to ${site.domain}` : ""}.`);
    if (r) { await refresh(); void load(); }
  }

  if (demo) return <DemoNote>On a real install this lists the PHP versions found on the server (FPM service, socket, pool directory and loaded extensions for each) and lets you switch an individual website to a different installed version.</DemoNote>;

  return (
    <div className="space-y-5">
      <section className={`${card} overflow-x-auto`}>
        <div className="flex flex-wrap items-center gap-3 px-5 py-4">
          <div>
            <h2 className="text-[15px] font-bold">PHP versions on this server</h2>
            <p className={noteCls}>{note || "Detected from the server. Only installed versions can be assigned to a website."}</p>
          </div>
          <button className={`${btnGhost} ml-auto`} onClick={() => void load()}>Refresh</button>
        </div>
        <table className="w-full min-w-[760px] text-left text-[13.5px]">{tableHead(["Version", "Status", "FPM service", "Socket / pool dir", "Extensions"])}
          <tbody>{versions.length === 0
            ? emptyRow(5, loaded ? "No PHP versions reported by the API." : "Loading…")
            : versions.map((v) => {
              const exts = fieldList(v, "extensions");
              return (
                <tr key={f(v, "version")} className="border-b border-slate-900/5 dark:border-white/5">
                  <td className={`${tdCls} font-bold`}>PHP {f(v, "version")}</td>
                  <td className={tdCls}><span className="flex flex-wrap gap-1.5">
                    {truthy(v, "installed") ? <Badge tone="green">installed</Badge> : <Badge tone="red">not installed</Badge>}
                    {truthy(v, "default") && <Badge tone="amber">default</Badge>}
                  </span></td>
                  <td className={`${tdCls} font-mono text-[12.5px]`}>{f(v, "fpm_service") || "—"}</td>
                  <td className={`${tdCls} font-mono text-[12px]`}>{f(v, "socket") || "—"}
                    {f(v, "pool_dir") && <span className="block text-slate-500">{f(v, "pool_dir")}</span>}</td>
                  <td className={tdCls}>{exts.length === 0
                    ? <span className="text-slate-500">none reported</span>
                    : <span className="flex max-w-[380px] flex-wrap gap-1">
                        {exts.map((x) => <span key={x} className="rounded bg-slate-500/10 px-1.5 py-0.5 font-mono text-[11px]">{x}</span>)}
                      </span>}</td>
                </tr>);
            })}</tbody></table>
      </section>

      <form onSubmit={switchVersion} className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Switch a website&apos;s PHP version</h2>
        <p className={noteCls}>Applies to the selected website only. Test the site after switching — older code may not run on a newer PHP, and extensions differ per version (see the table above).</p>
        <div className="grid gap-4 sm:grid-cols-2">
          <div><label className={labelCls}>Website</label>
            <select className={inputCls} value={siteId} onChange={(e) => setSiteId(e.target.value)} required>
              <option value="">Select website…</option>
              {websites.map((w) => <option key={w.id} value={w.id}>{w.domain} (PHP {w.php_version || "?"})</option>)}
            </select>
            {websites.length === 0 && <p className={`${noteCls} mt-1.5`}>No websites yet — create one first.</p>}</div>
          <div><label className={labelCls}>PHP version</label>
            <select className={inputCls} value={version} onChange={(e) => setVersion(e.target.value)} required>
              <option value="">Select version…</option>
              {versions.map((v) => (
                <option key={f(v, "version")} value={f(v, "version")} disabled={!truthy(v, "installed")}>
                  PHP {f(v, "version")}{truthy(v, "default") ? " (default)" : ""}{truthy(v, "installed") ? "" : " — not installed"}
                </option>))}
            </select></div>
        </div>
        {site && version && site.php_version === version && (
          <p className={noteCls}>{site.domain} is already on PHP {version}.</p>)}
        <button className={btnPrimary} disabled={busy === "php-switch" || !siteId || !version}>
          {busy === "php-switch" ? "Switching…" : "Switch PHP version"}</button>
      </form>
    </div>
  );
}

/* ---------- 2. AI assistant ---------- */

interface SuggestedAction { action: string; label: string; requiresConfirmation: boolean; params: Row }
interface ChatTurn { role: "user" | "assistant"; text: string; contextSummary?: string; actions?: SuggestedAction[] }

function AiTab({ demo, run, busy, setMsg }: TabProps) {
  const [configured, setConfigured] = useState<boolean | null>(null);
  const [form, setForm] = useState({ base_url: "", model: "", api_key: "", enabled: false });
  const [message, setMessage] = useState("");
  const [turns, setTurns] = useState<ChatTurn[]>([]);
  const [confirmed, setConfirmed] = useState<Record<string, boolean>>({});
  const [actionResult, setActionResult] = useState("");

  const load = useCallback(async () => {
    if (demo) return;
    try {
      const d = rowOf(await req("/api/v1/ai/settings"));
      setConfigured(truthy(d, "configured"));
      setForm((cur) => ({ ...cur, base_url: f(d, "base_url"), model: f(d, "model"),
        enabled: truthy(d, "enabled"), api_key: "" }));
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
  }, [demo, setMsg]);
  useEffect(() => { void load(); }, [load]);

  async function saveSettings(e: FormEvent) {
    e.preventDefault();
    const body: Row = { base_url: form.base_url.trim(), model: form.model.trim(), enabled: form.enabled };
    if (form.api_key) body.api_key = form.api_key;
    const r = await run("ai-settings", () => req("/api/v1/ai/settings", "PUT", body), "AI settings saved.");
    if (r) { setForm((cur) => ({ ...cur, api_key: "" })); void load(); }
  }

  async function sendChat(e: FormEvent) {
    e.preventDefault();
    const text = message.trim();
    if (!text) return;
    setTurns((t) => [...t, { role: "user", text }]);
    setMessage("");
    const r = await run("ai-chat",
      () => req("/api/v1/ai/chat", "POST", { message: text, include_context: true }),
      "Reply received.");
    if (!r) return;
    const d = rowOf(r);
    const rawActions = Array.isArray(d.suggested_actions) ? (d.suggested_actions as Row[]) : [];
    const actions: SuggestedAction[] = rawActions.map((a) => ({
      action: f(a, "action"),
      label: f(a, "label") || f(a, "action"),
      requiresConfirmation: truthy(a, "requires_confirmation"),
      params: (a.params && typeof a.params === "object" ? (a.params as Row) : {}),
    }));
    setTurns((t) => [...t, {
      role: "assistant",
      text: f(d, "reply") || "(empty reply)",
      contextSummary: f(d, "context_summary") || undefined,
      actions: actions.length > 0 ? actions : undefined,
    }]);
  }

  async function executeAction(key: string, a: SuggestedAction) {
    const r = await run(`ai-action-${key}`,
      () => req("/api/v1/ai/actions", "POST", { action: a.action, params: a.params, confirm: true }),
      `Action “${a.label}” executed.`);
    if (r) {
      setActionResult(jsonText(r.data ?? r));
      setConfirmed((c) => ({ ...c, [key]: false }));
    }
  }

  if (demo) return <DemoNote>On a real install an admin can connect an OpenAI-compatible AI provider with their own API key, then chat with panel context included. Suggested actions never run on their own — each one needs an explicit confirmation tick before it is sent.</DemoNote>;

  const ready = configured === true && form.enabled;
  return (
    <div className="space-y-5">
      {configured === false && (
        <Warn><strong>AI assistant is not configured.</strong> No API key is saved yet, so chat will not work. An admin must enter a provider base URL, model and API key below and enable it. Nothing is sent to any AI provider until then.</Warn>)}
      {configured === true && !form.enabled && (
        <Warn><strong>AI assistant is configured but disabled.</strong> Tick “Enable AI assistant” and save to use chat.</Warn>)}

      <form onSubmit={saveSettings} className={`${card} space-y-4 p-6`}>
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="text-[15px] font-bold">AI provider settings (admin)</h2>
          {configured !== null && (configured
            ? <Badge tone="green">key configured</Badge> : <Badge tone="amber">not configured</Badge>)}
        </div>
        <p className={noteCls}>Bring your own key for an OpenAI-compatible endpoint. The key is stored server-side, is never displayed here, and leaving the field blank keeps the saved key. Usage is billed by your provider, not by this panel.</p>
        <div className="grid gap-4 sm:grid-cols-2">
          <div><label className={labelCls}>Base URL</label>
            <input className={inputCls} value={form.base_url} placeholder="https://api.openai.com/v1"
              onChange={(e) => setForm({ ...form, base_url: e.target.value })} /></div>
          <div><label className={labelCls}>Model</label>
            <input className={inputCls} value={form.model} placeholder="gpt-4o-mini"
              onChange={(e) => setForm({ ...form, model: e.target.value })} /></div>
          <div><label className={labelCls}>API key</label>
            <input className={inputCls} type="password" autoComplete="new-password" value={form.api_key}
              placeholder={configured ? "Saved — leave blank to keep it" : "Paste API key"}
              onChange={(e) => setForm({ ...form, api_key: e.target.value })} /></div>
          <div className="flex items-end pb-1">
            <label className={checkCls}>
              <input type="checkbox" className="mt-0.5 h-4 w-4" checked={form.enabled}
                onChange={(e) => setForm({ ...form, enabled: e.target.checked })} />
              <span>Enable AI assistant</span>
            </label>
          </div>
        </div>
        <button className={btnPrimary} disabled={busy === "ai-settings"}>
          {busy === "ai-settings" ? "Saving…" : "Save AI settings"}</button>
      </form>

      <section className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Chat</h2>
        <p className={noteCls}>Panel context is included with each message (<code>include_context</code>) so answers can refer to your server and websites. Review any suggested action carefully — it only runs after you tick its confirmation box and press its button.</p>
        {turns.length === 0
          ? <p className={noteCls}>{ready ? "No messages yet. Ask about your server, websites or a hosting task." : "Chat is unavailable until the assistant is configured and enabled above."}</p>
          : <div className="space-y-3">
              {turns.map((t, i) => (
                <div key={i} className={`rounded-xl px-4 py-3 ring-1 ${t.role === "user"
                  ? "bg-sand-50 ring-slate-900/5 dark:bg-white/[.03] dark:ring-white/10"
                  : "bg-emerald-500/[.06] ring-emerald-600/20"}`}>
                  <p className="mb-1 text-[11px] font-bold uppercase tracking-wider text-slate-400">{t.role === "user" ? "You" : "Assistant"}</p>
                  <p className="whitespace-pre-wrap text-[14px] leading-relaxed">{t.text}</p>
                  {t.contextSummary && <p className={`${noteCls} mt-2`}>Context used: {t.contextSummary}</p>}
                  {t.actions && (
                    <div className="mt-3 space-y-3 border-t border-slate-900/5 pt-3 dark:border-white/10">
                      <p className="text-[12.5px] font-bold">Suggested actions</p>
                      {t.actions.map((a, j) => {
                        const key = `${i}-${j}`;
                        return (
                          <div key={key} className="space-y-2 rounded-xl bg-white p-3 ring-1 ring-slate-900/10 dark:bg-white/[.04] dark:ring-white/15">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="text-[13.5px] font-semibold">{a.label}</span>
                              <span className="font-mono text-[11.5px] text-slate-500">{a.action}</span>
                              {a.requiresConfirmation && <Badge tone="amber">requires confirmation</Badge>}
                            </div>
                            {Object.keys(a.params).length > 0 && <pre className={preCls}>{jsonText(a.params)}</pre>}
                            <label className={checkCls}>
                              <input type="checkbox" className="mt-0.5 h-4 w-4" checked={!!confirmed[key]}
                                onChange={(e) => setConfirmed({ ...confirmed, [key]: e.target.checked })} />
                              <span>I reviewed this action and confirm running it.</span>
                            </label>
                            <button className={btnPrimary} disabled={!confirmed[key] || busy === `ai-action-${key}`}
                              onClick={() => void executeAction(key, a)}>
                              {busy === `ai-action-${key}` ? "Running…" : `Run: ${a.label}`}</button>
                          </div>);
                      })}
                    </div>)}
                </div>))}
            </div>}
        {actionResult && <div><p className={labelCls}>Last action result</p><pre className={preCls}>{actionResult}</pre></div>}
        <form onSubmit={sendChat} className="flex flex-wrap gap-3">
          <textarea className={`${inputCls} min-w-[260px] flex-1`} rows={2} value={message}
            placeholder="Ask the assistant…" onChange={(e) => setMessage(e.target.value)} required />
          <button className={`${btnPrimary} self-start`} disabled={busy === "ai-chat" || !message.trim()}>
            {busy === "ai-chat" ? "Thinking…" : "Send"}</button>
        </form>
      </section>
    </div>
  );
}

/* ---------- 3. Cloud providers ---------- */

const CLOUD_PROVIDERS = [
  { id: "hetzner", label: "Hetzner Cloud" },
  { id: "digitalocean", label: "DigitalOcean" },
  { id: "vultr", label: "Vultr" },
  { id: "cloudflare", label: "Cloudflare" },
] as const;

function CloudTab({ demo, run, busy, setMsg }: TabProps) {
  const [providers, setProviders] = useState<Row[]>([]);
  const [tokens, setTokens] = useState<Record<string, string>>({});
  const [provider, setProvider] = useState<string>("hetzner");
  const [servers, setServers] = useState<Row[] | null>(null);
  const [create, setCreate] = useState({ name: "", region: "", size: "", image: "" });
  const [billableOk, setBillableOk] = useState(false);
  const [created, setCreated] = useState("");
  const [dns, setDns] = useState({ zone_id: "", cf_zone_id: "" });
  const [dnsResult, setDnsResult] = useState("");

  const load = useCallback(async () => {
    if (demo) return;
    try { setProviders(listOf(await req("/api/v1/cloud/providers"))); }
    catch (e) { setMsg({ kind: "err", text: errText(e) }); }
  }, [demo, setMsg]);
  useEffect(() => { void load(); }, [load]);

  const providerRow = (id: string): Row => providers.find((p) => f(p, "provider") === id) ?? {};
  const providerLabel = (id: string) => CLOUD_PROVIDERS.find((p) => p.id === id)?.label ?? id;

  async function saveToken(id: string) {
    const token = (tokens[id] ?? "").trim();
    if (!token) return;
    const r = await run(`cloud-token-${id}`,
      () => req(`/api/v1/cloud/providers/${id}`, "PUT", { token }),
      `${providerLabel(id)} token saved.`);
    if (r) { setTokens({ ...tokens, [id]: "" }); void load(); }
  }
  async function loadServers() {
    const r = await run("cloud-servers",
      () => req(`/api/v1/cloud/${provider}/servers`),
      `${providerLabel(provider)} servers loaded.`);
    if (r) setServers(listOf(r));
  }
  async function createServer(e: FormEvent) {
    e.preventDefault();
    const r = await run("cloud-create",
      () => req(`/api/v1/cloud/${provider}/servers`, "POST", {
        name: create.name.trim(), region: create.region.trim(),
        size: create.size.trim(), image: create.image.trim(),
      }),
      `Server creation requested at ${providerLabel(provider)}.`);
    if (r) { setCreated(jsonText(r.data ?? r)); setBillableOk(false); void loadServers(); }
  }
  async function syncDns(e: FormEvent) {
    e.preventDefault();
    const r = await run("cloud-dns",
      () => req("/api/v1/cloud/cloudflare/dns-sync", "POST", {
        zone_id: dns.zone_id.trim(), cf_zone_id: dns.cf_zone_id.trim(),
      }),
      "Cloudflare DNS sync finished.");
    if (r) setDnsResult(jsonText(r.data ?? r));
  }

  if (demo) return <DemoNote>On a real install you can save API tokens for Hetzner, DigitalOcean, Vultr and Cloudflare (write-only, never shown again), list and create cloud servers, and sync a DNS zone to Cloudflare. Creating a server can create a billable resource at the provider.</DemoNote>;

  return (
    <div className="space-y-5">
      <section className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Provider tokens</h2>
        <p className={noteCls}>Tokens are stored server-side and never displayed. Saving a new token replaces the old one. Use a token scoped as narrowly as the provider allows.</p>
        <div className="grid gap-4 md:grid-cols-2">
          {CLOUD_PROVIDERS.map((p) => {
            const row = providerRow(p.id);
            const configured = truthy(row, "configured");
            return (
              <div key={p.id} className="space-y-2.5 rounded-xl p-4 ring-1 ring-slate-900/10 dark:ring-white/15">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-[14px] font-bold">{p.label}</span>
                  {configured ? <Badge tone="green">configured</Badge> : <Badge tone="amber">no token</Badge>}
                </div>
                {f(row, "note") && <p className={noteCls}>{f(row, "note")}</p>}
                <div className="flex gap-2">
                  <input className={inputCls} type="password" autoComplete="new-password"
                    placeholder={configured ? "Saved — paste to replace" : "Paste API token"}
                    value={tokens[p.id] ?? ""}
                    onChange={(e) => setTokens({ ...tokens, [p.id]: e.target.value })} />
                  <button className={`${btnPrimary} shrink-0`} disabled={busy === `cloud-token-${p.id}` || !(tokens[p.id] ?? "").trim()}
                    onClick={() => void saveToken(p.id)}>Save</button>
                </div>
              </div>);
          })}
        </div>
      </section>

      <section className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Cloud servers</h2>
        <p className={noteCls}>List servers at a provider, or create a new one. Region, size and image values are the provider&apos;s own names/IDs (for example a Hetzner location, server type and image) — check the provider console if a value is rejected.</p>
        <div className="flex flex-wrap items-end gap-3">
          <div className="min-w-[200px]"><label className={labelCls}>Provider</label>
            <select className={inputCls} value={provider} onChange={(e) => { setProvider(e.target.value); setServers(null); }}>
              {CLOUD_PROVIDERS.filter((p) => p.id !== "cloudflare").map((p) => (
                <option key={p.id} value={p.id}>{p.label}</option>))}
            </select></div>
          <button className={btnGhost} disabled={busy === "cloud-servers"} onClick={() => void loadServers()}>
            {busy === "cloud-servers" ? "Loading…" : `List ${providerLabel(provider)} servers`}</button>
        </div>
        {servers !== null && (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[640px] text-left text-[13.5px]">{tableHead(["Name", "ID", "Status", "Region", "Size / type", "IP"])}
              <tbody>{servers.length === 0
                ? emptyRow(6, `No servers returned by ${providerLabel(provider)} (or no token saved yet).`)
                : servers.map((s, i) => (
                  <tr key={f(s, "id") || String(i)} className="border-b border-slate-900/5 dark:border-white/5">
                    <td className={tdCls}>{f(s, "name") || f(s, "label") || "—"}</td>
                    <td className={`${tdCls} font-mono text-[12.5px]`}>{f(s, "id") || "—"}</td>
                    <td className={tdCls}>{f(s, "status") || f(s, "state") || "—"}</td>
                    <td className={tdCls}>{f(s, "region") || f(s, "location") || f(s, "datacenter") || "—"}</td>
                    <td className={tdCls}>{f(s, "size") || f(s, "server_type") || f(s, "type") || f(s, "plan") || "—"}</td>
                    <td className={`${tdCls} font-mono text-[12.5px]`}>{f(s, "ip") || f(s, "ipv4") || f(s, "public_ip") || f(s, "main_ip") || "—"}</td>
                  </tr>))}</tbody></table>
          </div>)}
        <form onSubmit={createServer} className="space-y-4 border-t border-slate-900/5 pt-4 dark:border-white/10">
          <h3 className="text-[14px] font-bold">Create server at {providerLabel(provider)}</h3>
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
            {(["name", "region", "size", "image"] as const).map((k) => (
              <div key={k}><label className={labelCls}>{k[0].toUpperCase() + k.slice(1)}</label>
                <input className={inputCls} value={create[k]} required
                  placeholder={{ name: "web-1", region: "provider region", size: "provider size/type", image: "provider image" }[k]}
                  onChange={(e) => setCreate({ ...create, [k]: e.target.value })} /></div>))}
          </div>
          <label className={checkCls}>
            <input type="checkbox" className="mt-0.5 h-4 w-4" checked={billableOk}
              onChange={(e) => setBillableOk(e.target.checked)} />
            <span>I understand this creates a real, potentially billable server at {providerLabel(provider)}.</span>
          </label>
          <button className={btnPrimary} disabled={busy === "cloud-create" || !billableOk}>
            {busy === "cloud-create" ? "Creating…" : "Create server"}</button>
          {created && <div><p className={labelCls}>Created server record</p><pre className={preCls}>{created}</pre></div>}
        </form>
      </section>

      <form onSubmit={syncDns} className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Cloudflare DNS sync</h2>
        <p className={noteCls}>Needs a saved Cloudflare token above. Syncs the panel DNS zone into the Cloudflare zone and reports the result counts. Check the counts afterwards — a sync can overwrite records in the Cloudflare zone.</p>
        <div className="grid gap-4 sm:grid-cols-2">
          <div><label className={labelCls}>Panel zone ID</label>
            <input className={inputCls} value={dns.zone_id} required placeholder="zone_id"
              onChange={(e) => setDns({ ...dns, zone_id: e.target.value })} /></div>
          <div><label className={labelCls}>Cloudflare zone ID</label>
            <input className={inputCls} value={dns.cf_zone_id} required placeholder="cf_zone_id"
              onChange={(e) => setDns({ ...dns, cf_zone_id: e.target.value })} /></div>
        </div>
        <button className={btnPrimary} disabled={busy === "cloud-dns"}>
          {busy === "cloud-dns" ? "Syncing…" : "Sync DNS to Cloudflare"}</button>
        {dnsResult && <div><p className={labelCls}>Sync result</p><pre className={preCls}>{dnsResult}</pre></div>}
      </form>
    </div>
  );
}

/* ---------- 4. Roles (RBAC) & SSO ---------- */

function RolesTab({ demo, run, busy, setMsg }: TabProps) {
  const [permissions, setPermissions] = useState<string[]>([]);
  const [roles, setRoles] = useState<Row[]>([]);
  const [accounts, setAccounts] = useState<Row[]>([]);
  const [roleName, setRoleName] = useState("");
  const [rolePerms, setRolePerms] = useState<string[]>([]);
  const [assign, setAssign] = useState({ user_id: "", role_id: "" });
  const [sso, setSso] = useState({
    enabled: false, issuer: "", client_id: "", client_secret: "",
    redirect_uri: "", allowed_domain: "",
  });
  const [ssoConfigured, setSsoConfigured] = useState<boolean | null>(null);
  const [ssoTest, setSsoTest] = useState("");

  const load = useCallback(async () => {
    if (demo) return;
    const [perms, roleList, accountList, ssoSettings] = await Promise.allSettled([
      req("/api/v1/rbac/permissions"), req("/api/v1/rbac/roles"),
      req("/api/v1/accounts"), req("/api/v1/sso/settings"),
    ]);
    if (perms.status === "fulfilled") {
      const d = perms.value.data;
      setPermissions(Array.isArray(d) ? strList(d) : []);
    }
    if (roleList.status === "fulfilled") setRoles(listOf(roleList.value));
    if (accountList.status === "fulfilled") setAccounts(listOf(accountList.value));
    if (ssoSettings.status === "fulfilled") {
      const d = rowOf(ssoSettings.value);
      setSsoConfigured(f(d, "client_id") !== "" || truthy(d, "configured"));
      setSso((cur) => ({ ...cur, enabled: truthy(d, "enabled"), issuer: f(d, "issuer"),
        client_id: f(d, "client_id"), client_secret: "",
        redirect_uri: f(d, "redirect_uri"), allowed_domain: f(d, "allowed_domain") }));
    }
    const failed = [perms, roleList, accountList, ssoSettings].find((r) => r.status === "rejected");
    if (failed && failed.status === "rejected") setMsg({ kind: "err", text: errText(failed.reason) });
  }, [demo, setMsg]);
  useEffect(() => { void load(); }, [load]);

  const togglePerm = (p: string) =>
    setRolePerms(rolePerms.includes(p) ? rolePerms.filter((x) => x !== p) : [...rolePerms, p]);

  async function createRole(e: FormEvent) {
    e.preventDefault();
    const r = await run("role-create",
      () => req("/api/v1/rbac/roles", "POST", { name: roleName.trim(), permissions: rolePerms }),
      `Role “${roleName.trim()}” created.`);
    if (r) { setRoleName(""); setRolePerms([]); void load(); }
  }
  async function deleteRole(role: Row) {
    if (!window.confirm(`Delete role “${f(role, "name")}”? Users assigned to it will lose it.`)) return;
    const r = await run("role-delete",
      () => req(`/api/v1/rbac/roles/${encodeURIComponent(f(role, "id"))}`, "DELETE"),
      `Role “${f(role, "name")}” deleted.`);
    if (r) void load();
  }
  async function assignRole(e: FormEvent) {
    e.preventDefault();
    const r = await run("role-assign",
      () => req("/api/v1/rbac/assign", "POST", { user_id: assign.user_id, role_id: assign.role_id }),
      "Role assigned.");
    if (r) void load();
  }
  async function saveSso(e: FormEvent) {
    e.preventDefault();
    const body: Row = {
      enabled: sso.enabled, issuer: sso.issuer.trim(), client_id: sso.client_id.trim(),
      redirect_uri: sso.redirect_uri.trim(), allowed_domain: sso.allowed_domain.trim(),
    };
    if (sso.client_secret) body.client_secret = sso.client_secret;
    const r = await run("sso-save", () => req("/api/v1/sso/settings", "PUT", body), "SSO settings saved.");
    if (r) { setSso((cur) => ({ ...cur, client_secret: "" })); void load(); }
  }
  async function testSso() {
    const r = await run("sso-test", () => req("/api/v1/sso/test", "POST", {}), "SSO discovery test finished.");
    if (r) setSsoTest(jsonText(r.data ?? r));
  }

  if (demo) return <DemoNote>On a real install this lists every panel permission, lets an admin build custom roles from them and assign a role to a user account, and holds OIDC single sign-on settings with an issuer discovery test. The client secret is write-only.</DemoNote>;

  const accountLabel = (a: Row) =>
    [f(a, "name"), f(a, "email")].filter(Boolean).join(" · ") + (f(a, "role") ? ` (${f(a, "role")})` : "");

  return (
    <div className="space-y-5">
      <section className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Permissions</h2>
        <p className={noteCls}>Every permission the panel knows about. Tick the ones a new role should have, then create the role below. Give a role only what it needs.</p>
        {permissions.length === 0
          ? <p className={noteCls}>No permissions reported by the API yet.</p>
          : <div className="flex flex-wrap gap-2">
              {permissions.map((p) => (
                <button type="button" key={p} onClick={() => togglePerm(p)} aria-pressed={rolePerms.includes(p)}
                  className={`rounded-full px-3 py-1.5 font-mono text-[12px] font-semibold ring-1 ${rolePerms.includes(p)
                    ? "bg-pine-900 text-white ring-pine-900" : "ring-slate-900/15 hover:bg-sand-100 dark:ring-white/20 dark:hover:bg-white/10"}`}>{p}</button>))}
            </div>}
        <form onSubmit={createRole} className="flex flex-wrap items-end gap-3 border-t border-slate-900/5 pt-4 dark:border-white/10">
          <div className="min-w-[220px] flex-1"><label className={labelCls}>New role name</label>
            <input className={inputCls} value={roleName} required placeholder="support-agent"
              onChange={(e) => setRoleName(e.target.value)} /></div>
          <span className={noteCls}>{rolePerms.length} permission{rolePerms.length === 1 ? "" : "s"} selected</span>
          <button className={btnPrimary} disabled={busy === "role-create" || !roleName.trim()}>
            {busy === "role-create" ? "Creating…" : "Create role"}</button>
        </form>
      </section>

      <section className={`${card} overflow-x-auto`}>
        <div className="px-5 py-4"><h2 className="text-[15px] font-bold">Custom roles</h2>
          <p className={noteCls}>Roles defined on this panel. Deleting a role removes it from everyone assigned to it.</p></div>
        <table className="w-full min-w-[640px] text-left text-[13.5px]">{tableHead(["Role", "Permissions", ""])}
          <tbody>{roles.length === 0
            ? emptyRow(3, "No custom roles yet — create one above.")
            : roles.map((r) => {
              const perms = fieldList(r, "permissions");
              return (
                <tr key={f(r, "id")} className="border-b border-slate-900/5 dark:border-white/5">
                  <td className={`${tdCls} font-semibold`}>{f(r, "name")}
                    <span className="block font-mono text-[11.5px] font-normal text-slate-500">{f(r, "id")}</span></td>
                  <td className={tdCls}>{perms.length === 0
                    ? <span className="text-slate-500">none</span>
                    : <span className="flex max-w-[460px] flex-wrap gap-1">
                        {perms.map((p) => <span key={p} className="rounded bg-slate-500/10 px-1.5 py-0.5 font-mono text-[11px]">{p}</span>)}
                      </span>}</td>
                  <td className={tdCls}><button className={btnDanger} disabled={busy === "role-delete"}
                    onClick={() => void deleteRole(r)}>Delete</button></td>
                </tr>);
            })}</tbody></table>
        <form onSubmit={assignRole} className="grid gap-4 border-t border-slate-900/5 p-5 dark:border-white/10 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
          <div><label className={labelCls}>User</label>
            <select className={inputCls} value={assign.user_id} required
              onChange={(e) => setAssign({ ...assign, user_id: e.target.value })}>
              <option value="">Select user…</option>
              {accounts.map((a) => <option key={f(a, "id")} value={f(a, "id")}>{accountLabel(a)}</option>)}
            </select></div>
          <div><label className={labelCls}>Role</label>
            <select className={inputCls} value={assign.role_id} required
              onChange={(e) => setAssign({ ...assign, role_id: e.target.value })}>
              <option value="">Select role…</option>
              {roles.map((r) => <option key={f(r, "id")} value={f(r, "id")}>{f(r, "name")}</option>)}
            </select></div>
          <button className={btnPrimary} disabled={busy === "role-assign" || !assign.user_id || !assign.role_id}>
            {busy === "role-assign" ? "Assigning…" : "Assign role"}</button>
        </form>
      </section>

      <form onSubmit={saveSso} className={`${card} space-y-4 p-6`}>
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="text-[15px] font-bold">Single sign-on (OIDC)</h2>
          {ssoConfigured !== null && (ssoConfigured
            ? <Badge tone="green">client configured</Badge> : <Badge tone="amber">not configured</Badge>)}
          {sso.enabled ? <Badge tone="green">enabled</Badge> : <Badge>disabled</Badge>}
        </div>
        <Warn><strong>Skeleton in v0.8.0:</strong> you can save OIDC settings here and test issuer discovery, but treat the full sign-in/callback flow as unproven until you have tested it end to end on your install. Keep a working local admin login — do not depend on SSO alone for access.</Warn>
        <p className={noteCls}>The client secret is stored server-side and never displayed; leave it blank to keep the saved secret. “Allowed domain” optionally restricts sign-ins to one email domain.</p>
        <div className="grid gap-4 sm:grid-cols-2">
          <div><label className={labelCls}>Issuer URL</label>
            <input className={inputCls} value={sso.issuer} placeholder="https://accounts.google.com"
              onChange={(e) => setSso({ ...sso, issuer: e.target.value })} /></div>
          <div><label className={labelCls}>Client ID</label>
            <input className={inputCls} value={sso.client_id} placeholder="client-id"
              onChange={(e) => setSso({ ...sso, client_id: e.target.value })} /></div>
          <div><label className={labelCls}>Client secret</label>
            <input className={inputCls} type="password" autoComplete="new-password" value={sso.client_secret}
              placeholder={ssoConfigured ? "Saved — leave blank to keep it" : "Paste client secret"}
              onChange={(e) => setSso({ ...sso, client_secret: e.target.value })} /></div>
          <div><label className={labelCls}>Redirect URI</label>
            <input className={inputCls} value={sso.redirect_uri} placeholder="https://panel.example.com/api/v1/sso/callback"
              onChange={(e) => setSso({ ...sso, redirect_uri: e.target.value })} /></div>
          <div><label className={labelCls}>Allowed email domain (optional)</label>
            <input className={inputCls} value={sso.allowed_domain} placeholder="example.com"
              onChange={(e) => setSso({ ...sso, allowed_domain: e.target.value })} /></div>
          <div className="flex items-end pb-1">
            <label className={checkCls}>
              <input type="checkbox" className="mt-0.5 h-4 w-4" checked={sso.enabled}
                onChange={(e) => setSso({ ...sso, enabled: e.target.checked })} />
              <span>Enable SSO</span>
            </label>
          </div>
        </div>
        <div className="flex flex-wrap gap-3">
          <button className={btnPrimary} disabled={busy === "sso-save"}>
            {busy === "sso-save" ? "Saving…" : "Save SSO settings"}</button>
          <button type="button" className={btnGhost} disabled={busy === "sso-test"} onClick={() => void testSso()}>
            {busy === "sso-test" ? "Testing…" : "Test discovery"}</button>
        </div>
        {ssoTest && <div><p className={labelCls}>Discovery test result</p><pre className={preCls}>{ssoTest}</pre></div>}
      </form>
    </div>
  );
}

/* ---------- 5. Web server ---------- */

function WebServerTab({ demo, run, busy, setMsg }: TabProps) {
  const [current, setCurrent] = useState("");
  const [available, setAvailable] = useState<Row[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [selected, setSelected] = useState("");
  const [domain, setDomain] = useState("");
  const [preview, setPreview] = useState<{ config: string; valid: boolean | null; errors: string[] } | null>(null);

  const load = useCallback(async () => {
    if (demo) return;
    try {
      const d = rowOf(await req("/api/v1/webserver"));
      const cur = f(d, "current");
      setCurrent(cur);
      setSelected((s) => s || cur);
      setAvailable(Array.isArray(d.available) ? (d.available as Row[]) : []);
      setLoaded(true);
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
  }, [demo, setMsg]);
  useEffect(() => { void load(); }, [load]);

  const selectedRow = available.find((a) => f(a, "id") === selected);
  const selectedInstalled = selectedRow ? truthy(selectedRow, "installed") : false;

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!selected) return;
    const r = await run("ws-save", () => req("/api/v1/webserver", "PUT", { web_server: selected }),
      `Web server set to ${selected}.`);
    if (r) void load();
  }
  async function runPreview(e: FormEvent) {
    e.preventDefault();
    const r = await run("ws-preview",
      () => req("/api/v1/webserver/preview", "POST", { web_server: selected, domain: domain.trim() }),
      "Config preview generated.");
    if (r) {
      const d = rowOf(r);
      setPreview({
        config: f(d, "config"),
        valid: d.valid === undefined ? null : truthy(d, "valid"),
        errors: strList(d.errors),
      });
    }
  }

  if (demo) return <DemoNote>On a real install this shows which web server is current (Nginx by default), which alternatives are installed, and previews the generated site config for a domain before you switch anything.</DemoNote>;

  return (
    <div className="space-y-5">
      <Warn><strong>Nginx is the default and the fully supported web server.</strong> Choosing another server records the panel setting — it does not by itself prove that server is installed or that existing sites were migrated. Check “installed” below and preview a config first, and test on a non-production site before switching a live one.</Warn>

      <form onSubmit={save} className={`${card} space-y-4 p-6`}>
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="text-[15px] font-bold">Web server</h2>
          {current && <Badge tone="green">current: {current}</Badge>}
          <button type="button" className={`${btnGhost} ml-auto`} onClick={() => void load()}>Refresh</button>
        </div>
        {available.length === 0
          ? <p className={noteCls}>{loaded ? "No web servers reported by the API." : "Loading…"}</p>
          : <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              {available.map((a) => {
                const id = f(a, "id");
                const installed = truthy(a, "installed");
                return (
                  <label key={id} className={`block cursor-pointer space-y-2 rounded-xl p-4 ring-1 ${selected === id
                    ? "bg-emerald-500/[.06] ring-emerald-600/40" : "ring-slate-900/10 hover:bg-sand-50 dark:ring-white/15 dark:hover:bg-white/[.03]"}`}>
                    <span className="flex items-center gap-2.5">
                      <input type="radio" name="web-server" className="h-4 w-4" checked={selected === id}
                        onChange={() => setSelected(id)} />
                      <span className="text-[14px] font-bold">{f(a, "label") || id}</span>
                      {id === current && <Badge tone="green">current</Badge>}
                    </span>
                    <span className="flex flex-wrap gap-1.5">
                      {installed ? <Badge tone="green">installed</Badge> : <Badge tone="red">not installed</Badge>}
                      <span className="font-mono text-[11.5px] text-slate-500">{id}</span>
                    </span>
                    {f(a, "note") && <span className={`${noteCls} block`}>{f(a, "note")}</span>}
                  </label>);
              })}
            </div>}
        {selected && !selectedInstalled && selected !== current && (
          <p className={noteCls}>{selected} is not installed on this server, so it cannot be selected yet. Install it first, then refresh.</p>)}
        <button className={btnPrimary}
          disabled={busy === "ws-save" || !selected || selected === current || !selectedInstalled}>
          {busy === "ws-save" ? "Saving…" : selected === current ? "Already the current web server" : `Use ${selected || "selected server"}`}</button>
      </form>

      <form onSubmit={runPreview} className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Preview generated config</h2>
        <p className={noteCls}>Generates the site config for the selected web server ({selected || "none selected"}) and a domain, without applying it. Preview works even for a server that is not installed yet, so you can inspect the output before switching.</p>
        <div className="flex flex-wrap items-end gap-3">
          <div className="min-w-[240px] flex-1"><label className={labelCls}>Domain</label>
            <input className={inputCls} value={domain} required placeholder="example.com"
              onChange={(e) => setDomain(e.target.value)} /></div>
          <button className={btnPrimary} disabled={busy === "ws-preview" || !selected || !domain.trim()}>
            {busy === "ws-preview" ? "Generating…" : "Preview config"}</button>
        </div>
        {preview && (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[13.5px] font-bold">Result</span>
              {preview.valid === true && <Badge tone="green">valid</Badge>}
              {preview.valid === false && <Badge tone="red">invalid</Badge>}
              {preview.valid === null && <Badge>validity not reported</Badge>}
            </div>
            {preview.errors.length > 0 && (
              <ul className="list-disc space-y-1 rounded-xl bg-red-500/10 px-8 py-3 text-[13.5px] text-red-700 ring-1 ring-red-600/25 dark:text-red-300">
                {preview.errors.map((err) => <li key={err}>{err}</li>)}
              </ul>)}
            {preview.config
              ? <pre className={preCls}>{preview.config}</pre>
              : <p className={noteCls}>No config text returned.</p>}
          </div>)}
      </form>
    </div>
  );
}
