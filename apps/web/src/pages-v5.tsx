// SPDX-License-Identifier: AGPL-3.0-only
// v0.5.0 pages: Docker, Monitoring+ (history chart, alert rules/events,
// notifications, uptime), Support tickets, and the
// remote-server registry section. Demo mode never fakes a change.
import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import {
  api, demoCatalog,
  type AppRecipe, type DockerStatus,
  type MetricsSample, type Resource, type Server, type Website,
} from "./api";
import { StockIcon, productIcon } from "./stock-icons";
import { brand } from "./config/brand";
import { SearchInput, StatStrip } from "./ui";

const card = "rounded-2xl bg-white ring-1 ring-slate-900/[.06] shadow-[0_1px_2px_rgba(16,24,40,.05),0_12px_32px_-20px_rgba(16,24,40,.22)] dark:bg-[#121c2e] dark:ring-white/10 dark:shadow-none";
const inputCls = "w-full rounded-[10px] bg-white px-3.5 py-2.5 text-[14px] text-ink ring-1 ring-slate-900/10 outline-none placeholder:text-slate-400 focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:ring-white/15 dark:text-slate-100 dark:placeholder:text-slate-500";
const labelCls = "mb-1.5 block text-[13px] font-semibold";
const btnPrimary = "rounded-[10px] bg-[#0b1424] px-4 py-2.5 text-[13.5px] font-bold text-white shadow-sm transition hover:bg-pine-800 disabled:opacity-50 dark:bg-slate-100 dark:text-slate-900 dark:hover:bg-white";
const btnGhost = "rounded-lg bg-white px-3 py-1.5 text-[12.5px] font-semibold text-slate-700 ring-1 ring-slate-900/10 transition hover:bg-sand-100 hover:text-ink disabled:opacity-50 dark:bg-white/[.04] dark:text-slate-200 dark:ring-white/15 dark:hover:bg-white/10 dark:hover:text-white";
const btnDanger = "rounded-lg bg-white px-3 py-1.5 text-[12.5px] font-semibold text-red-700 ring-1 ring-red-600/25 transition hover:bg-red-500/10 disabled:opacity-50 dark:bg-transparent dark:text-red-300";
const thCls = "px-5 py-3 font-semibold";
const tdCls = "px-5 py-3.5";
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
const tableHead = (cols: string[]) => (
  <thead><tr className="border-b border-slate-900/[.06] bg-slate-50 text-[11px] uppercase tracking-wider text-slate-400 dark:border-white/10 dark:bg-white/[.03]">
    {cols.map((c) => <th key={c} className={thCls}>{c}</th>)}
  </tr></thead>
);
const emptyRow = (cols: number, text: string) => (
  <tr><td colSpan={cols} className="px-5 py-8 text-center text-[13.5px] text-slate-500 dark:text-slate-400">{text}</td></tr>
);
const fStr = (r: Resource, key: string): string => {
  const v = r.fields?.[key] ?? (r as unknown as Record<string, unknown>)[key];
  return v === undefined || v === null ? "" : String(v);
};
const fBool = (r: Resource, key: string): boolean => r.fields?.[key] === true;
function tone(s: string): string {
  const v = s.toLowerCase();
  if (["active", "running", "online", "up", "paid", "installed", "resolved", "ready", "answered"].includes(v)) return "green";
  if (["down", "offline", "overdue", "firing", "urgent", "exited", "dead"].includes(v)) return "red";
  if (["pending", "unpaid", "open", "high", "paused", "coming"].includes(v)) return "amber";
  return "slate";
}
function useRunner(demo: boolean, setMsg: (m: Msg) => void) {
  const [busy, setBusy] = useState("");
  async function run<T extends { message?: string }>(key: string, fn: () => Promise<T>, okText: string): Promise<T | null> {
    if (demo) { setMsg(DEMO_MSG); return null; }
    setBusy(key); setMsg(null);
    try {
      const res = await fn();
      setMsg({ kind: "ok", text: res.message || okText });
      return res;
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); return null; }
    finally { setBusy(""); }
  }
  return { busy, run };
}

/* ---------------- Docker ---------------- */

export function DockerPage({ demo, embedded = false }: { demo: boolean; embedded?: boolean }) {
  const [status, setStatus] = useState<DockerStatus | null>(null);
  const [msg, setMsg] = useState<Msg>(null);
  const [logs, setLogs] = useState("");
  const [name, setName] = useState("");
  const [image, setImage] = useState("");
  const [ports, setPorts] = useState("");
  const [envText, setEnvText] = useState("");
  const [restart, setRestart] = useState("unless-stopped");
  const { busy, run } = useRunner(demo, setMsg);

  const load = useCallback(async () => {
    try { setStatus((await api.docker()).data); }
    catch (e) { setMsg({ kind: "err", text: errText(e) }); }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);

  async function create(e: FormEvent) {
    e.preventDefault();
    const env: Record<string, string> = {};
    for (const line of envText.split("\n")) {
      const i = line.indexOf("=");
      if (i > 0) env[line.slice(0, i).trim()] = line.slice(i + 1).trim();
    }
    const res = await run("create", () => api.createContainer({
      name, image, restart,
      ports: ports.split(",").map((p) => p.trim()).filter(Boolean), env,
    }), "Container started.");
    if (res) { setName(""); setImage(""); setPorts(""); setEnvText(""); await load(); }
  }

  return (
    <div className="space-y-5">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: "Demo mode — Docker needs a real install (installer flag --with-docker)." }} />}
      {!embedded && status && !status.installed && (
        <section className={`${card} p-6`}>
          <h2 className="text-[16px] font-bold">Docker is not installed on this server</h2>
          <p className={`mt-2 ${noteCls}`}>{status.error}</p>
          <pre className={`${preCls} mt-4`}>curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-docker</pre>
          <p className={`mt-3 ${noteCls}`}>Re-running the installer is an upgrade: your state, password, websites and mailboxes are preserved (with a backup).</p>
        </section>
      )}
      {status?.installed && (
        <>
          {embedded && (
            <div>
              <h2 className="text-[15px] font-bold">Images, volumes &amp; single containers</h2>
              <p className={noteCls}>Stacks and per-container actions are above. Create a one-off container here.</p>
            </div>
          )}
          {!embedded && (
          <section className={`${card} overflow-hidden`}>
            <div className="flex items-center px-5 py-4">
              <h2 className="text-[15px] font-bold">Containers</h2>
              <button className={`${btnGhost} ml-auto`} onClick={() => void load()}>↻ Refresh</button>
            </div>
            <div className="overflow-x-auto">
              <table className="w-full min-w-[760px] text-left text-[13.5px]">
                {tableHead(["Name", "Image", "Status", "Ports", "Actions"])}
                <tbody>
                  {status.containers.length ? status.containers.map((c) => (
                    <tr key={c.id} className="border-b border-slate-900/5 last:border-0 dark:border-white/5">
                      <td className={tdCls}><div className="font-semibold">{c.name}</div>
                        <div className="font-mono text-[11px] text-slate-400">{c.id.slice(0, 12)}{c.managed ? " · lirapanel" : ""}</div></td>
                      <td className={`${tdCls} font-mono text-[12.5px]`}>{c.image}</td>
                      <td className={tdCls}><Badge tone={tone(c.state)}>● {c.status}</Badge></td>
                      <td className={`${tdCls} font-mono text-[12px]`}>{c.ports || "—"}</td>
                      <td className={tdCls}><div className="flex flex-wrap gap-1.5">
                        {c.state === "running"
                          ? <button className={btnGhost} disabled={busy === c.id} onClick={async () => { if (await run(c.id, () => api.containerAction(c.name, "stop"), "Stopped.")) await load(); }}>Stop</button>
                          : <button className={btnGhost} disabled={busy === c.id} onClick={async () => { if (await run(c.id, () => api.containerAction(c.name, "start"), "Started.")) await load(); }}>Start</button>}
                        <button className={btnGhost} disabled={busy === c.id} onClick={async () => { if (await run(c.id, () => api.containerAction(c.name, "restart"), "Restarted.")) await load(); }}>Restart</button>
                        <button className={btnGhost} onClick={async () => {
                          const res = await run("logs", () => api.containerLogs(c.name), "Logs loaded.");
                          if (res) setLogs(res.data.logs || "(no logs)");
                        }}>Logs</button>
                        <button className={btnDanger} disabled={busy === c.id} onClick={async () => {
                          if (!window.confirm(`Remove container ${c.name}? Its writable layer is deleted (volumes stay).`)) return;
                          if (await run(c.id, () => api.containerAction(c.name, "remove"), "Removed.")) await load();
                        }}>Remove</button>
                      </div></td>
                    </tr>
                  )) : emptyRow(5, "No containers yet — create one below.")}
                </tbody>
              </table>
            </div>
          </section>
          )}
          {logs && <pre className={preCls}>{logs}</pre>}
          <div className="grid gap-4 lg:grid-cols-2">
            <section className={`${card} p-5`}>
              <h2 className="text-[15px] font-bold">Images</h2>
              <ul className="mt-3 space-y-1.5 text-[13px]">
                {status.images.length ? status.images.map((i) => (
                  <li key={i.id + i.tag} className="flex justify-between gap-3">
                    <span className="font-mono">{i.repository}:{i.tag}</span><span className="text-slate-400">{i.size}</span>
                  </li>)) : <li className={noteCls}>No images pulled yet.</li>}
              </ul>
              <h2 className="mt-5 text-[15px] font-bold">Volumes</h2>
              <ul className="mt-3 space-y-1.5 text-[13px]">
                {status.volumes.length ? status.volumes.map((v) => (
                  <li key={v.name} className="flex justify-between gap-3">
                    <span className="font-mono">{v.name}</span><span className="text-slate-400">{v.driver}</span>
                  </li>)) : <li className={noteCls}>No volumes.</li>}
              </ul>
            </section>
            <section className={`${card} p-5`}>
              <h2 className="text-[15px] font-bold">Create container</h2>
              <form onSubmit={create} className="mt-4 space-y-3">
                <div className="grid gap-3 sm:grid-cols-2">
                  <label><span className={labelCls}>Name</span>
                    <input required value={name} onChange={(e) => setName(e.target.value)} placeholder="my-app" className={inputCls} /></label>
                  <label><span className={labelCls}>Image</span>
                    <input required value={image} onChange={(e) => setImage(e.target.value)} placeholder="nginx:alpine" className={inputCls} /></label>
                </div>
                <div className="grid gap-3 sm:grid-cols-2">
                  <label><span className={labelCls}>Ports (host:container, comma separated)</span>
                    <input value={ports} onChange={(e) => setPorts(e.target.value)} placeholder="8081:80" className={inputCls} /></label>
                  <label><span className={labelCls}>Restart policy</span>
                    <select value={restart} onChange={(e) => setRestart(e.target.value)} className={inputCls}>
                      <option value="unless-stopped">unless-stopped</option>
                      <option value="always">always</option>
                      <option value="on-failure">on-failure</option>
                      <option value="no">no</option>
                    </select></label>
                </div>
                <label className="block"><span className={labelCls}>Environment (one KEY=value per line)</span>
                  <textarea value={envText} onChange={(e) => setEnvText(e.target.value)} rows={3} placeholder={"MODE=production"} className={`${inputCls} font-mono`} /></label>
                <button className={btnPrimary} disabled={busy === "create"}>{busy === "create" ? "Pulling + starting…" : "Create container"}</button>
                <p className={noteCls}>Safety: containers run with <code>no-new-privileges</code> and all Linux capabilities dropped.
                  Privileged mode, host networking and bind mounts are not offered in the panel.</p>
              </form>
            </section>
          </div>
        </>
      )}
    </div>
  );
}

/* ---------------- Monitoring+ ---------------- */

function HistoryChart({ samples }: { samples: MetricsSample[] }) {
  if (samples.length < 2) {
    return <p className={noteCls}>History is collecting — one sample per minute, kept 24 hours. Check back in a few minutes for the chart.</p>;
  }
  const W = 720, H = 180, PAD = 8;
  const line = (key: "cpu" | "memory" | "disk") => samples.map((s, i) => {
    const x = PAD + (i / (samples.length - 1)) * (W - PAD * 2);
    const y = H - PAD - (Math.min(100, Math.max(0, s[key])) / 100) * (H - PAD * 2);
    return `${i === 0 ? "M" : "L"}${x.toFixed(1)},${y.toFixed(1)}`;
  }).join(" ");
  return (
    <div>
      <svg viewBox={`0 0 ${W} ${H}`} className="w-full" role="img" aria-label="CPU, memory and disk history chart">
        {[25, 50, 75].map((g) => (
          <line key={g} x1={PAD} x2={W - PAD} y1={H - PAD - (g / 100) * (H - PAD * 2)} y2={H - PAD - (g / 100) * (H - PAD * 2)}
            stroke="currentColor" strokeOpacity="0.12" />
        ))}
        <path d={line("cpu")} fill="none" stroke="#2dd4bf" strokeWidth="2" />
        <path d={line("memory")} fill="none" stroke="#f59e0b" strokeWidth="2" />
        <path d={line("disk")} fill="none" stroke="#818cf8" strokeWidth="2" />
      </svg>
      <div className="mt-2 flex flex-wrap gap-4 text-[12px] text-slate-500 dark:text-slate-400">
        <span><span className="mr-1 inline-block h-2 w-2 rounded-full bg-[#2dd4bf]" />CPU</span>
        <span><span className="mr-1 inline-block h-2 w-2 rounded-full bg-[#f59e0b]" />Memory</span>
        <span><span className="mr-1 inline-block h-2 w-2 rounded-full bg-[#818cf8]" />Disk</span>
        <span className="ml-auto">{samples.length} samples · last {new Date(samples[samples.length - 1].at).toLocaleTimeString()}</span>
      </div>
    </div>
  );
}

export function MonitoringPlus({ demo, websites }: { demo: boolean; websites: Website[] }) {
  const [samples, setSamples] = useState<MetricsSample[]>([]);
  const [rules, setRules] = useState<Resource[]>([]);
  const [events, setEvents] = useState<Resource[]>([]);
  const [checks, setChecks] = useState<Resource[]>([]);
  const [webhook, setWebhook] = useState("");
  const [email, setEmail] = useState("");
  const [metric, setMetric] = useState("cpu");
  const [threshold, setThreshold] = useState("85");
  const [service, setService] = useState("nginx");
  const [uptimeURL, setUptimeURL] = useState("");
  const [uptimeSite, setUptimeSite] = useState("");
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);

  const load = useCallback(async () => {
    const [h, r, e, u, n] = await Promise.allSettled([
      api.metricsHistory(), api.alertRules(), api.alertEvents(), api.uptimeChecks(), api.notifySettings()]);
    if (h.status === "fulfilled") setSamples(h.value.data ?? []);
    if (r.status === "fulfilled") setRules(r.value.data ?? []);
    if (e.status === "fulfilled") setEvents(e.value.data ?? []);
    if (u.status === "fulfilled") setChecks(u.value.data ?? []);
    if (n.status === "fulfilled") { setWebhook(n.value.data.webhook_url); setEmail(n.value.data.email); }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);

  return (
    <div className="space-y-5">
      <Banner msg={msg} />
      <section className={`${card} p-5`}>
        <div className="flex items-center"><h2 className="text-[15px] font-bold">Resource history (24h)</h2>
          <button className={`${btnGhost} ml-auto`} disabled={demo} onClick={() => void load()}>↻ Refresh</button></div>
        <div className="mt-4"><HistoryChart samples={samples} /></div>
      </section>

      <div className="grid gap-4 lg:grid-cols-2">
        <section className={`${card} p-5`}>
          <h2 className="text-[15px] font-bold">Alert rules</h2>
          <form className="mt-4 space-y-3" onSubmit={async (e) => {
            e.preventDefault();
            const body: Record<string, unknown> = metric === "service"
              ? { metric, service } : { metric, threshold: Number(threshold) };
            if (await run("rule", () => api.createAlertRule(body), "Alert rule created.")) await load();
          }}>
            <div className="grid gap-3 sm:grid-cols-3">
              <label><span className={labelCls}>Metric</span>
                <select value={metric} onChange={(e) => setMetric(e.target.value)} className={inputCls}>
                  <option value="cpu">CPU %</option><option value="memory">Memory %</option>
                  <option value="disk">Disk %</option><option value="service">Service down</option>
                </select></label>
              {metric === "service"
                ? <label><span className={labelCls}>Service</span>
                    <select value={service} onChange={(e) => setService(e.target.value)} className={inputCls}>
                      {["nginx", "php-fpm", "mariadb", "postfix", "dovecot", "fail2ban", "docker", "bind9", "vsftpd"].map((s) =>
                        <option key={s} value={s}>{s}</option>)}
                    </select></label>
                : <label><span className={labelCls}>Threshold %</span>
                    <input type="number" min={1} max={100} value={threshold} onChange={(e) => setThreshold(e.target.value)} className={inputCls} /></label>}
              <div className="flex items-end"><button className={btnPrimary} disabled={busy === "rule"}>Add rule</button></div>
            </div>
          </form>
          <ul className="mt-4 divide-y divide-slate-900/5 dark:divide-white/5">
            {rules.length ? rules.map((r) => (
              <li key={r.id} className="flex flex-wrap items-center gap-2 py-2.5 text-[13.5px]">
                <span className="font-semibold">{fStr(r, "name")}</span>
                {fBool(r, "firing") && <Badge tone="red">● firing</Badge>}
                {!fBool(r, "enabled") && <Badge>disabled</Badge>}
                <span className="ml-auto flex gap-1.5">
                  <button className={btnGhost} onClick={async () => {
                    if (await run(r.id, () => api.patchAlertRule(r.id, { enabled: !fBool(r, "enabled") }), "Rule updated.")) await load();
                  }}>{fBool(r, "enabled") ? "Disable" : "Enable"}</button>
                  <button className={btnDanger} onClick={async () => {
                    if (await run(r.id, () => api.deleteAlertRule(r.id), "Rule deleted.")) await load();
                  }}>Delete</button>
                </span>
              </li>)) : <li className={`py-3 ${noteCls}`}>No alert rules yet. Example: CPU above 85%, or nginx down.</li>}
          </ul>
          <h3 className="mt-5 text-[13px] font-bold uppercase tracking-wide text-slate-400">Recent alert events</h3>
          <ul className="mt-2 space-y-1.5 text-[13px]">
            {events.length ? events.slice(0, 10).map((e) => (
              <li key={e.id} className="flex flex-wrap items-center gap-2">
                <Badge tone={tone(fStr(e, "state"))}>{fStr(e, "state")}</Badge>
                <span className="font-semibold">{fStr(e, "rule_name")}</span>
                <span className="text-slate-500 dark:text-slate-400">{fStr(e, "detail")}</span>
                <span className="ml-auto text-[12px] text-slate-400">{fStr(e, "at") ? new Date(fStr(e, "at")).toLocaleString() : ""}</span>
              </li>)) : <li className={noteCls}>No alerts fired yet.</li>}
          </ul>
        </section>

        <div className="space-y-4">
          <section className={`${card} p-5`}>
            <h2 className="text-[15px] font-bold">Notifications</h2>
            <form className="mt-4 space-y-3" onSubmit={async (e) => {
              e.preventDefault();
              if (await run("notify", () => api.setNotifySettings(webhook, email), "Notification settings saved.")) await load();
            }}>
              <label className="block"><span className={labelCls}>Webhook URL (Slack/Discord/n8n/custom)</span>
                <input value={webhook} onChange={(e) => setWebhook(e.target.value)} placeholder="https://hooks.example.com/…" className={inputCls} /></label>
              <label className="block"><span className={labelCls}>Alert email (via local Postfix)</span>
                <input type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="you@example.com" className={inputCls} /></label>
              <div className="flex gap-2">
                <button className={btnPrimary} disabled={busy === "notify"}>Save</button>
                <button type="button" className={btnGhost} disabled={busy === "test"} onClick={async () => {
                  const res = await run("test", () => api.testNotify(), "Test sent.");
                  if (res) setMsg({ kind: "ok", text: "Test result: " + Object.entries(res.data).map(([k, v]) => `${k}: ${v}`).join(" · ") });
                }}>Send test</button>
              </div>
              <p className={noteCls}>Webhook receives JSON <code>{"{event, rule, detail, at}"}</code>. Email needs the mail stack
                (<code>--with-email</code>) and working outbound mail — failures are shown, never hidden.</p>
            </form>
          </section>

          <section className={`${card} p-5`}>
            <h2 className="text-[15px] font-bold">Website uptime checks</h2>
            <form className="mt-4 space-y-3" onSubmit={async (e) => {
              e.preventDefault();
              const body: Record<string, unknown> = uptimeSite ? { website_id: uptimeSite } : { url: uptimeURL };
              if (await run("uptime", () => api.createUptime(body), "Uptime check added.")) { setUptimeURL(""); await load(); }
            }}>
              <div className="grid gap-3 sm:grid-cols-2">
                <label><span className={labelCls}>Website</span>
                  <select value={uptimeSite} onChange={(e) => setUptimeSite(e.target.value)} className={inputCls}>
                    <option value="">— custom URL below —</option>
                    {websites.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>)}
                  </select></label>
                <label><span className={labelCls}>or URL</span>
                  <input value={uptimeURL} onChange={(e) => setUptimeURL(e.target.value)} placeholder="https://example.com/" className={inputCls} /></label>
              </div>
              <button className={btnPrimary} disabled={busy === "uptime"}>Add check</button>
              <p className={noteCls}>Checked every 5 minutes. Up/down changes raise alert events + notifications.</p>
            </form>
            <ul className="mt-4 divide-y divide-slate-900/5 dark:divide-white/5">
              {checks.length ? checks.map((c) => (
                <li key={c.id} className="flex flex-wrap items-center gap-2 py-2.5 text-[13.5px]">
                  <Badge tone={tone(fStr(c, "status"))}>● {fStr(c, "status") || "pending"}</Badge>
                  <span className="font-mono text-[12.5px]">{fStr(c, "url")}</span>
                  <span className="text-[12px] text-slate-400">{fStr(c, "last_detail")}</span>
                  <span className="ml-auto flex gap-1.5">
                    <button className={btnGhost} onClick={async () => {
                      if (await run(c.id, () => api.runUptime(c.id), "Checked.")) await load();
                    }}>Check now</button>
                    <button className={btnDanger} onClick={async () => {
                      if (await run(c.id, () => api.deleteUptime(c.id), "Check deleted.")) await load();
                    }}>Delete</button>
                  </span>
                </li>)) : <li className={`py-3 ${noteCls}`}>No uptime checks yet.</li>}
            </ul>
          </section>
        </div>
      </div>
    </div>
  );
}

/* ---------------- Marketplace ---------------- */

export function MarketplacePage({ demo, websites, refresh }: {
  demo: boolean; websites: Website[]; refresh: () => Promise<void>;
}) {
  const [catalog, setCatalog] = useState<AppRecipe[]>(demo ? demoCatalog : []);
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState("All");
  const [installed, setInstalled] = useState<Resource[]>([]);
  const [websiteId, setWebsiteId] = useState("");
  const [msg, setMsg] = useState<Msg>(null);
  const [creds, setCreds] = useState("");
  const { busy, run } = useRunner(demo, setMsg);

  const load = useCallback(async () => {
    const [c, i] = await Promise.allSettled([api.marketplace(), api.installedApps()]);
    if (c.status === "fulfilled") setCatalog(c.value.data ?? []);
    if (i.status === "fulfilled") setInstalled(i.value.data ?? []);
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);
  useEffect(() => { if (!websiteId && websites.length) setWebsiteId(websites[0].id); }, [websites, websiteId]);

  // rc6: Installed must show WordPress sites too. Merge websites flagged
  // wordpress into the backend installed list (deduped by app+domain), so
  // WP sites appear even before/without the backend list including them.
  const installedRows: Resource[] = (() => {
    const seen = new Set(installed.map((a) =>
      `${(fStr(a, "app_name") || fStr(a, "app")).toLowerCase()}|${fStr(a, "domain").toLowerCase()}`));
    const wpRows: Resource[] = websites
      .filter((w) => w.wordpress && !seen.has(`wordpress|${w.domain.toLowerCase()}`))
      .map((w) => ({
        id: `wp-${w.id}`,
        fields: {
          app_name: "WordPress", app: "wordpress", domain: w.domain,
          database: "", status: w.status || "installed", installed_at: "",
          site_url: `${w.ssl ? "https" : "http"}://${w.domain}`,
          wp_admin_url: `${w.ssl ? "https" : "http"}://${w.domain}/wp-admin`,
        },
      }));
    return [...installed, ...wpRows];
  })();

  return (
    <div className="space-y-5">
      <Banner msg={msg} />
      {creds && <pre className={preCls}>{creds}</pre>}
      <StatStrip items={[
        { label: "Apps in catalog", value: String(catalog.length), sub: `${catalog.filter((a) => a.status === "ready").length} one-click ready`, icon: "shop" },
        { label: "Categories", value: String(new Set(catalog.map((a) => a.category)).size), sub: [...new Set(catalog.map((a) => a.category))].join(" · ") || "—", icon: "card-index" },
        { label: "Installed", value: String(installedRows.length), sub: "incl. WordPress sites", icon: "package" },
        { label: "Websites", value: String(websites.length), sub: "ready to install into", icon: "laptop" },
      ]} />
      <section className={`${card} p-5`}>
        <label className="block max-w-[420px]"><span className={labelCls}>Install into website</span>
          <select value={websiteId} onChange={(e) => setWebsiteId(e.target.value)} className={inputCls}>
            {websites.length ? websites.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>)
              : <option value="">No websites yet — create one first</option>}
          </select></label>
        <p className={`mt-2 ${noteCls}`}>Ready recipes download the official package, create a MariaDB database and write the app config.
          Credentials are shown once after install. “Coming” apps are honestly not installable yet.</p>
      </section>
      <div className="flex flex-wrap items-center gap-2">
        <SearchInput value={query} onChange={setQuery} placeholder="Search apps… (WordPress, shop, wiki)" width="w-[280px]" />
        {["All", ...new Set(catalog.map((a) => a.category))].map((c) => (
          <button key={c} onClick={() => setCategory(c)} aria-pressed={category === c}
            className={`rounded-full px-3 py-1.5 text-[12.5px] font-semibold ring-1 transition ${
              category === c ? "bg-[#0b1424] text-white ring-[#0b1424] dark:bg-slate-100 dark:text-slate-900"
                : "bg-white text-slate-600 ring-slate-900/10 hover:bg-sand-100 dark:bg-white/[.04] dark:text-slate-300 dark:ring-white/15"}`}>{c}</button>
        ))}
      </div>
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {catalog.filter((a) => (category === "All" || a.category === category)
          && (!query.trim() || `${a.name} ${a.category} ${a.description}`.toLowerCase().includes(query.trim().toLowerCase()))).map((app) => (
          <article key={app.id} className={`${card} flex flex-col p-5`}>
            <div className="flex items-start justify-between gap-2">
              <div className="flex items-center gap-3">
                <StockIcon slug={productIcon(`${app.id} ${app.name}`)} size={46} />
                <h2 className="text-[16px] font-bold tracking-tight">{app.name}</h2>
              </div>
              <Badge tone={app.status === "ready" ? "green" : "amber"}>{app.status === "ready" ? "One-click" : "Coming"}</Badge>
            </div>
            <p className="mt-1 text-[11px] font-semibold uppercase tracking-wider text-slate-400">{app.category}{app.needs_database ? " · database" : ""}</p>
            <p className={`mt-2 flex-1 ${noteCls}`}>{app.description}</p>
            <button className={`${btnPrimary} mt-4`} disabled={app.status !== "ready" || busy === app.id || !websiteId}
              title={app.status !== "ready" ? "Disabled: this recipe is not installable yet" : !websiteId ? "Disabled: create a website first" : undefined}
              onClick={async () => {
                const res = await run(app.id, () => api.installApp(app.id, { website_id: websiteId }), `${app.name} installed.`);
                if (res) {
                  const lines = [`${app.name} installed — save these credentials now (shown once):`];
                  if (res.credentials) lines.push(`Database: ${res.credentials.database}\nDB user: ${res.credentials.username}\nDB password: ${res.credentials.password}\nDB host: localhost`);
                  if (res.wordpress) lines.push(`WP admin: ${res.wordpress.admin_url || res.wordpress.url}\nWP user: ${res.wordpress.admin_user}\nWP password: ${res.wordpress.admin_password}`);
                  const access = (res as unknown as { access?: Record<string, string> }).access;
                  if (access?.site_url) lines.push(`Website: ${access.site_url}`);
                  if (access?.wp_admin_url) lines.push(`WordPress admin: ${access.wp_admin_url}`);
                  if (access?.wp_username) lines.push(`WordPress username: ${access.wp_username}`);
                  if (access?.wp_password_once) lines.push(`WordPress password (shown once): ${access.wp_password_once}`);
                  setCreds(lines.join("\n"));
                  await load(); await refresh();
                }
              }}>
              {app.status !== "ready" ? "Recipe coming" : busy === app.id ? "Installing…" : `Install ${app.name}`}
            </button>
          </article>
        ))}
        {!catalog.length && <p className={noteCls}>Loading catalog…</p>}
      </div>
      <section className={`${card} overflow-hidden`}>
        <div className="flex flex-wrap items-center gap-2 px-5 py-4">
          <h2 className="text-[15px] font-bold">Installed apps</h2>
          <Badge tone="teal">{installedRows.length}</Badge>
          <span className="text-[12.5px] text-slate-500 dark:text-slate-400">WordPress sites are included.</span>
          <button className={`${btnGhost} ml-auto`} disabled={demo} onClick={() => void load()}>↻ Refresh</button>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[620px] text-left text-[13.5px]">
            {tableHead(["App", "Website", "Database", "Status", "Installed"])}
            <tbody>
              {installedRows.length ? installedRows.map((a) => {
                const appName = fStr(a, "app_name") || fStr(a, "app");
                const domain = fStr(a, "domain");
                const isWp = /wordpress/i.test(appName);
                const siteUrl = fStr(a, "site_url") || fStr(a, "url") || (domain ? `https://${domain}` : "");
                const wpAdmin = fStr(a, "wp_admin_url") || fStr(a, "admin_url")
                  || (isWp && siteUrl ? `${siteUrl.replace(/\/$/, "")}/wp-admin` : "");
                return (
                <tr key={a.id} className="border-b border-slate-900/5 last:border-0 dark:border-white/5">
                  <td className={`${tdCls} font-semibold`}>
                    <span className="flex items-center gap-2">
                      <StockIcon slug={productIcon(`${appName} ${fStr(a, "app")}`)} size={24} />{appName || "—"}
                      {isWp && <Badge tone="teal">WP site</Badge>}
                    </span></td>
                  <td className={tdCls}>
                    {domain ? (
                      <span className="flex flex-wrap items-center gap-2">
                        <a className="font-semibold hover:underline" href={siteUrl} target="_blank" rel="noreferrer">{domain} ↗</a>
                        {wpAdmin && <a className={btnGhost} href={wpAdmin} target="_blank" rel="noreferrer">wp-admin ↗</a>}
                      </span>
                    ) : "—"}
                  </td>
                  <td className={`${tdCls} font-mono text-[12.5px]`}>{fStr(a, "database") || "—"}</td>
                  <td className={tdCls}><Badge tone={tone(fStr(a, "status") || "installed")}>{fStr(a, "status") || "installed"}</Badge></td>
                  <td className={tdCls}>{fStr(a, "installed_at") ? new Date(fStr(a, "installed_at")).toLocaleString() : "—"}</td>
                </tr>); }) : emptyRow(5, "Nothing installed yet. Install an app above, or add WordPress from the WordPress page — it will appear here.")}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}

/* ---------------- Support tickets ---------------- */

export function SupportPage({ demo }: { demo: boolean }) {
  const [tickets, setTickets] = useState<Resource[]>([]);
  const [selected, setSelected] = useState<Resource | null>(null);
  const [subject, setSubject] = useState("");
  const [message, setMessage] = useState("");
  const [priority, setPriority] = useState("normal");
  const [reply, setReply] = useState("");
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);

  const load = useCallback(async () => {
    try {
      const list = (await api.tickets()).data ?? [];
      setTickets(list);
      setSelected((cur) => list.find((t) => t.id === cur?.id) ?? cur);
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);

  const messages = (t: Resource) => (Array.isArray(t.fields?.messages) ? t.fields.messages : []) as
    { author: string; role: string; body: string; at: string }[];

  return (
    <div className="space-y-5">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: "Demo mode — tickets need a real install." }} />}
      <StatStrip items={[
        { label: "Tickets", value: String(tickets.length), sub: "in the queue", icon: "tickets" },
        { label: "Open", value: String(tickets.filter((t) => ["open", "pending", "answered"].includes(fStr(t, "status"))).length), sub: "need attention", icon: "mail-incoming" },
        { label: "High priority", value: String(tickets.filter((t) => fStr(t, "priority") === "high").length), sub: "answer first", icon: "alarm" },
        { label: "Closed", value: String(tickets.filter((t) => fStr(t, "status") === "closed").length), sub: "resolved", icon: "shield" },
      ]} />
      <div className="grid gap-4 lg:grid-cols-[380px_1fr]">
        <div className="space-y-4">
          <section className={`${card} p-5`}>
            <h2 className="text-[15px] font-bold">New ticket</h2>
            <form className="mt-4 space-y-3" onSubmit={async (e) => {
              e.preventDefault();
              const res = await run("new", () => api.createTicket({ subject, message, priority }), "Ticket created.");
              if (res) { setSubject(""); setMessage(""); setSelected(res.data); await load(); }
            }}>
              <label className="block"><span className={labelCls}>Subject</span>
                <input required value={subject} onChange={(e) => setSubject(e.target.value)} className={inputCls} /></label>
              <label className="block"><span className={labelCls}>Priority</span>
                <select value={priority} onChange={(e) => setPriority(e.target.value)} className={inputCls}>
                  <option value="low">Low</option><option value="normal">Normal</option>
                  <option value="high">High</option><option value="urgent">Urgent</option>
                </select></label>
              <label className="block"><span className={labelCls}>Message</span>
                <textarea required rows={4} value={message} onChange={(e) => setMessage(e.target.value)} className={inputCls} /></label>
              <button className={btnPrimary} disabled={busy === "new"}>Create ticket</button>
            </form>
          </section>
          <section className={`${card} overflow-hidden`}>
            <div className="px-5 py-4"><h2 className="text-[15px] font-bold">Tickets</h2></div>
            <ul className="divide-y divide-slate-900/5 dark:divide-white/5">
              {tickets.length ? tickets.map((t) => (
                <li key={t.id}>
                  <button className={`w-full px-5 py-3.5 text-left transition hover:bg-sand-50 dark:hover:bg-white/[.03] ${selected?.id === t.id ? "bg-mint-400/10" : ""}`}
                    onClick={() => setSelected(t)}>
                    <span className="flex flex-wrap items-center gap-2">
                      <span className="font-semibold">{fStr(t, "subject")}</span>
                      <Badge tone={tone(fStr(t, "status"))}>{fStr(t, "status")}</Badge>
                      <Badge tone={tone(fStr(t, "priority"))}>{fStr(t, "priority")}</Badge>
                    </span>
                    <span className="mt-0.5 block text-[12px] text-slate-400">
                      {fStr(t, "created_by")} · {messages(t).length} message(s)
                    </span>
                  </button>
                </li>)) : <li className={`px-5 py-6 ${noteCls}`}>No tickets yet.</li>}
            </ul>
          </section>
        </div>

        <section className={`${card} p-5`}>
          {selected ? (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-[16px] font-bold tracking-tight">{fStr(selected, "subject")}</h2>
                <Badge tone={tone(fStr(selected, "status"))}>{fStr(selected, "status")}</Badge>
                <Badge tone={tone(fStr(selected, "priority"))}>{fStr(selected, "priority")}</Badge>
                <span className="ml-auto flex gap-1.5">
                  {fStr(selected, "status") !== "closed"
                    ? <button className={btnGhost} onClick={async () => {
                        const res = await run("patch", () => api.patchTicket(selected.id, { status: "closed" }), "Ticket closed.");
                        if (res) { setSelected(res.data); await load(); }
                      }}>Close ticket</button>
                    : <button className={btnGhost} onClick={async () => {
                        const res = await run("patch", () => api.patchTicket(selected.id, { status: "open" }), "Ticket reopened.");
                        if (res) { setSelected(res.data); await load(); }
                      }}>Reopen</button>}
                </span>
              </div>
              <div className="mt-5 space-y-3">
                {messages(selected).map((m, i) => (
                  <article key={i} className={`rounded-xl p-4 ring-1 ${m.role === "customer"
                    ? "bg-sand-50 ring-slate-900/5 dark:bg-white/[.03] dark:ring-white/10"
                    : "bg-mint-400/10 ring-mint-400/25"}`}>
                    <div className="flex flex-wrap gap-2 text-[12px] text-slate-500 dark:text-slate-400">
                      <span className="font-bold text-ink dark:text-slate-100">{m.author}</span>
                      <span>{m.role}</span>
                      <span className="ml-auto">{m.at ? new Date(m.at).toLocaleString() : ""}</span>
                    </div>
                    <p className="mt-1.5 whitespace-pre-wrap text-[13.5px] leading-relaxed">{m.body}</p>
                  </article>
                ))}
              </div>
              <form className="mt-5 space-y-3" onSubmit={async (e) => {
                e.preventDefault();
                const res = await run("reply", () => api.replyTicket(selected.id, reply), "Reply sent.");
                if (res) { setReply(""); setSelected(res.data); await load(); }
              }}>
                <label className="block"><span className={labelCls}>Reply</span>
                  <textarea required rows={3} value={reply} onChange={(e) => setReply(e.target.value)} className={inputCls} /></label>
                <button className={btnPrimary} disabled={busy === "reply"}>Send reply</button>
              </form>
            </>
          ) : (
            <div className="grid min-h-[240px] place-items-center text-center">
              <p className={noteCls}>Select a ticket on the left, or create a new one.<br />
                Customers see only their own tickets; admins/resellers reply from here.</p>
            </div>
          )}
        </section>
      </div>
    </div>
  );
}

/* ---------------- Remote servers (registry) ---------------- */

export function RemoteServers({ demo, servers, refresh }: {
  demo: boolean; servers: Server[]; refresh: () => Promise<void>;
}) {
  const [form, setForm] = useState({ name: "", hostname: "", ip: "", ssh_user: "root", ssh_port: "22", region: "" });
  const [tokenInfo, setTokenInfo] = useState("");
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const remote = servers.filter((s) => s.kind === "remote" || (s.id !== "srv_local" && s.kind !== "local"));

  return (
    <section className={`${card} p-5`}>
      <h2 className="text-[15px] font-bold">Add a remote server (registry + agent heartbeat)</h2>
      <p className={`mt-1 ${noteCls}`}>
        Register another VPS and get a one-time enrollment token. Run the {brand.name} agent there with that token —
        the server flips to <b>online</b> on its first heartbeat and shows live CPU/RAM/disk here.
        Hosting websites <i>on</i> remote servers (mTLS job channel) is the next milestone; this release is registry + heartbeat only.
      </p>
      <Banner msg={msg} />
      {tokenInfo && <pre className={`${preCls} mt-4`}>{tokenInfo}</pre>}
      <form className="mt-4 grid gap-3 sm:grid-cols-3" onSubmit={async (e) => {
        e.preventDefault();
        const res = await run("remote", () => api.registerRemoteServer({
          ...form, ssh_port: Number(form.ssh_port) || 22,
        }), "Remote server registered.");
        if (res?.enrollment) {
          setTokenInfo(
            `Enrollment token (shown ONCE — copy it now):\n${res.enrollment.token}\n\n` +
            `On the remote server:\n  LIRA_PANEL_URL=https://YOUR-PANEL-DOMAIN LIRA_AGENT_TOKEN=${res.enrollment.token} lirapanel-agent heartbeat\n\n` +
            res.enrollment.instructions);
          setForm({ name: "", hostname: "", ip: "", ssh_user: "root", ssh_port: "22", region: "" });
          await refresh();
        }
      }}>
        <label><span className={labelCls}>Name</span>
          <input required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="node-2" className={inputCls} /></label>
        <label><span className={labelCls}>Hostname</span>
          <input required value={form.hostname} onChange={(e) => setForm({ ...form, hostname: e.target.value })} placeholder="node2.example.com" className={inputCls} /></label>
        <label><span className={labelCls}>IP address</span>
          <input value={form.ip} onChange={(e) => setForm({ ...form, ip: e.target.value })} placeholder="203.0.113.50" className={inputCls} /></label>
        <label><span className={labelCls}>SSH user</span>
          <input value={form.ssh_user} onChange={(e) => setForm({ ...form, ssh_user: e.target.value })} className={inputCls} /></label>
        <label><span className={labelCls}>SSH port</span>
          <input type="number" value={form.ssh_port} onChange={(e) => setForm({ ...form, ssh_port: e.target.value })} className={inputCls} /></label>
        <label><span className={labelCls}>Region</span>
          <input value={form.region} onChange={(e) => setForm({ ...form, region: e.target.value })} placeholder="Frankfurt" className={inputCls} /></label>
        <div><button className={btnPrimary} disabled={busy === "remote"}>Register server + get token</button></div>
      </form>

      {remote.length > 0 && (
        <div className="mt-5 overflow-x-auto">
          <table className="w-full min-w-[720px] text-left text-[13.5px]">
            {tableHead(["Server", "Status", "Last heartbeat", "CPU / RAM / Disk", "Actions"])}
            <tbody>
              {remote.map((s) => (
                <tr key={s.id} className="border-b border-slate-900/5 last:border-0 dark:border-white/5">
                  <td className={tdCls}><div className="font-semibold">{s.name}</div>
                    <div className="text-[12px] text-slate-400">{s.hostname} · {s.ip || "no IP"} · ssh {s.ssh_user || "root"}:{s.ssh_port || 22}</div></td>
                  <td className={tdCls}><Badge tone={tone(s.status)}>● {s.status}</Badge>
                    {!s.enrolled && <span className="ml-1"><Badge tone="amber">awaiting agent</Badge></span>}</td>
                  <td className={tdCls}>{s.last_seen_at ? new Date(s.last_seen_at).toLocaleString() : "never"}</td>
                  <td className={`${tdCls} tabular-nums`}>
                    {s.enrolled ? `${Math.round(s.cpu_percent)}% / ${Math.round(s.memory_percent)}% / ${Math.round(s.disk_percent)}%` : "—"}</td>
                  <td className={tdCls}><div className="flex flex-wrap gap-1.5">
                    <button className={btnGhost} disabled={busy === s.id} onClick={async () => {
                      const res = await run(s.id, () => api.rotateEnrollment(s.id), "New token generated.");
                      if (res?.enrollment) {
                        setTokenInfo(`New enrollment token for ${s.name} (shown ONCE):\n${res.enrollment.token}\nThe old token no longer works.`);
                        await refresh();
                      }
                    }}>New token</button>
                    <button className={btnDanger} disabled={busy === s.id} onClick={async () => {
                      if (!window.confirm(`Remove remote server ${s.name} from the registry?`)) return;
                      if (await run(s.id, () => api.deleteServer(s.id), "Server removed.")) await refresh();
                    }}>Remove</button>
                  </div></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
