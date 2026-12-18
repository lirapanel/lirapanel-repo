// SPDX-License-Identifier: AGPL-3.0-only
// rc15 dashboard right-side stats rail (Salman: feature tiles stay in
// the middle, add a bar on the right showing storage, health, email
// and other things — cPanel-style right stats column).
//
// Admin rail data (all real API, auto-refresh 30s, per-section honest
// "unavailable" on failure — never invented numbers):
//   storage/CPU/RAM/load/uptime  GET /api/v1/system/metrics
//   services status dots         GET /api/v1/system/services
//   health + security scores     GET /api/v1/server/health-score,
//                                GET /api/v1/security/score (rc14)
//   email                        GET /api/v1/mail/status, /mail/domains,
//                                /mailboxes, /mail/queue
//   Docker                       GET /api/v1/docker
//   notifications                GET /api/v1/notifications (rc14)
//   counts/SSL/top-storage       overview + websites props from App
// Bandwidth throughput and SSL expiry dates are only shown when the
// API actually reports them (defensive field picking); otherwise the
// rail says so plainly. Demo mode uses labelled sample data only.
// Customer/reseller rail: own plan quotas as usage bars from
// GET /api/v1/me/dashboard data passed in by App (no admin endpoints).
// Light/day by default; dark only when the user selects it.
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import {
  api, demoMetrics, demoServices,
  type DockerStatus, type MailQueue, type MailStatus, type NotificationsResponse,
  type Overview, type Resource, type SecurityScore, type Server,
  type ServerHealthScore, type ServiceInfo, type SystemMetrics,
  type UserDashboard, type Website,
} from "./api";
import { StockIcon } from "./stock-icons";
import { Badge, btnGhost, card, fmtBytes, fmtUptime, noteCls } from "./ui";

type Go = (page: string) => void;
const REFRESH_MS = 30_000;

const clampPct = (n: number) => Math.min(100, Math.max(0, Number.isFinite(n) ? n : 0));
const barTone = (pct: number) =>
  pct >= 90 ? "bg-red-500" : pct >= 75 ? "bg-amber-500" : "bg-mint-500";
const fmtGb = (gb: number) =>
  gb >= 1024 ? `${(gb / 1024).toFixed(2)} TB`
    : gb < 1 ? `${Math.round(gb * 1024)} MB`
      : `${gb.toFixed(gb >= 100 ? 0 : 1)} GB`;
const fmtMb = (mb: number) =>
  mb >= 1024 ? `${(mb / 1024).toFixed(mb >= 10240 ? 0 : 1)} GB` : `${Math.round(mb)} MB`;

/** Defensive numeric picker for optional/newer backend fields. */
function pickNum(obj: unknown, keys: string[]): number | undefined {
  if (!obj || typeof obj !== "object") return undefined;
  const rec = obj as Record<string, unknown>;
  for (const k of keys) {
    if (rec[k] === undefined || rec[k] === null || rec[k] === "") continue;
    const v = Number(rec[k]);
    if (Number.isFinite(v)) return v;
  }
  return undefined;
}
function pickStr(obj: unknown, keys: string[]): string {
  if (!obj || typeof obj !== "object") return "";
  const rec = obj as Record<string, unknown>;
  for (const k of keys) {
    if (rec[k] !== undefined && rec[k] !== null && String(rec[k]) !== "") return String(rec[k]);
  }
  return "";
}

function RailCard({ icon, title, action, children }: {
  icon: string; title: string; action?: ReactNode; children: ReactNode;
}) {
  return (
    <section className={`${card} p-4`} aria-label={title}>
      <div className="mb-3 flex items-center gap-2.5">
        <span className="grid h-9 w-9 shrink-0 place-items-center rounded-[10px] bg-sand-50 ring-1 ring-slate-900/[.06] dark:bg-white/[.05] dark:ring-white/10">
          <StockIcon slug={icon} size={24} />
        </span>
        <h3 className="min-w-0 flex-1 truncate text-[14.5px] font-extrabold tracking-tight">{title}</h3>
        {action}
      </div>
      {children}
    </section>
  );
}

function Meter({ label, pct, value }: { label: string; pct: number | null; value: string }) {
  return (
    <div>
      <div className="flex items-baseline justify-between gap-2 text-[12.5px]">
        <span className="font-semibold text-slate-500 dark:text-slate-400">{label}</span>
        <span className="truncate font-bold tabular-nums">{value}</span>
      </div>
      <div className="mt-1 h-2 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10"
        role="progressbar" aria-label={label}
        aria-valuenow={pct === null ? undefined : Math.round(clampPct(pct))}
        aria-valuemin={0} aria-valuemax={100}>
        {pct !== null && (
          <div className={`h-full rounded-full transition-[width] duration-500 ${barTone(pct)}`}
            style={{ width: `${clampPct(pct)}%` }} />
        )}
      </div>
    </div>
  );
}

function ScorePill({ label, score, grade, page, go }: {
  label: string; score: number | null; grade?: string; page: string; go: Go;
}) {
  const tone = score === null ? "slate" : score >= 80 ? "green" : score >= 55 ? "amber" : "red";
  return (
    <button type="button" onClick={() => go(page)}
      className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-2 text-left ring-1 ring-slate-900/[.06] transition hover:bg-sand-100 dark:ring-white/10 dark:hover:bg-white/[.05]">
      <span className="min-w-0 flex-1 truncate text-[13px] font-semibold">{label}</span>
      {score === null
        ? <Badge tone="slate">unavailable</Badge>
        : <Badge tone={tone}>{Math.round(score)}/100{grade ? ` · ${grade}` : ""}</Badge>}
    </button>
  );
}

function CountRow({ icon, label, value, page, go }: {
  icon: string; label: string; value: string; page: string; go: Go;
}) {
  return (
    <button type="button" onClick={() => go(page)}
      className="flex w-full items-center gap-2.5 rounded-[10px] px-2 py-1.5 text-left transition hover:bg-sand-100 dark:hover:bg-white/[.05]">
      <StockIcon slug={icon} size={22} />
      <span className="min-w-0 flex-1 truncate text-[13px] font-medium text-slate-600 dark:text-slate-300">{label}</span>
      <span className="text-[13.5px] font-extrabold tabular-nums">{value}</span>
    </button>
  );
}

const serviceDot = (status: string) => {
  const s = status.toLowerCase();
  if (["active", "running", "online"].includes(s)) return "bg-emerald-500";
  if (["inactive", "failed", "offline", "dead"].includes(s)) return "bg-red-500";
  return "bg-amber-500";
};

/* ---------------- demo sample data (labelled, demo prop only) ---------------- */
const demoMailStatus: MailStatus = { postfix: "active", dovecot: "active", opendkim: "active", webmail: "installed" };
const demoDocker: DockerStatus = {
  installed: true,
  containers: [
    { id: "demo1", name: "uptime-kuma-app-1", image: "louislam/uptime-kuma:1", status: "Up 2 days (healthy)", state: "running", ports: "42984:3001", managed: true },
    { id: "demo2", name: "shop-web-1", image: "nginx:alpine", status: "Up 3 days", state: "running", ports: "8081:80", managed: true },
    { id: "demo3", name: "blog-wordpress-1", image: "wordpress:6", status: "Exited (0) 2 hours ago", state: "exited", ports: "8082:80", managed: true },
  ],
  images: [], volumes: [],
};
const demoNotifications: NotificationsResponse = {
  unread_count: 2,
  items: [
    { id: "ntf_demo1", kind: "backup", level: "success", title: "Backup completed", page: "backups", read: false },
    { id: "ntf_demo2", kind: "security", level: "warning", title: "2FA is not enabled", page: "security:2fa", read: false },
  ],
};

interface RailData {
  metrics: SystemMetrics | null;
  services: ServiceInfo[] | null;
  mailStatus: MailStatus | null;
  mailDomains: Resource[] | null;
  mailboxes: Resource[] | null;
  mailQueue: MailQueue | null;
  docker: DockerStatus | null;
  notifications: NotificationsResponse | null;
  security: SecurityScore | null;
  health: ServerHealthScore | null;
}

const emptyRail: RailData = {
  metrics: null, services: null, mailStatus: null, mailDomains: null,
  mailboxes: null, mailQueue: null, docker: null, notifications: null,
  security: null, health: null,
};

/* ---------------- admin rail ---------------- */
export function DashboardRail({ demo, go, overview, servers, websites, metrics: sharedMetrics }: {
  demo: boolean; go: Go; overview: Overview; servers: Server[]; websites: Website[];
  /** v1.2.4: the dashboard's own metrics object, shared so the header,
   *  rail and Server Health always show the same CPU avg value. */
  metrics?: SystemMetrics | null;
}) {
  const [data, setData] = useState<RailData>(demo ? {
    ...emptyRail, metrics: demoMetrics, services: demoServices,
    mailStatus: demoMailStatus, docker: demoDocker, notifications: demoNotifications,
    security: { score: 72, grade: "C", checks: [], recommendations: [] },
    health: { score: 88, grade: "B", checks: [], recommendations: [] },
  } : emptyRail);
  const [loading, setLoading] = useState(!demo);
  const [updatedAt, setUpdatedAt] = useState<Date | null>(demo ? new Date() : null);
  const [failures, setFailures] = useState(0);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);

  const load = useCallback(async () => {
    if (demo) { setUpdatedAt(new Date()); return; }
    const results = await Promise.allSettled([
      api.systemMetrics(), api.systemServices(), api.mailStatus(),
      api.mailDomains(), api.mailboxes(), api.mailQueue(), api.docker(),
      api.notifications(), api.securityScore(), api.serverHealthScore(),
    ]);
    if (!mounted.current) return;
    const val = <T,>(i: number): T | null =>
      results[i].status === "fulfilled"
        ? ((results[i] as PromiseFulfilledResult<{ data: T }>).value.data ?? null)
        : null;
    setData((prev) => ({
      metrics: val<SystemMetrics>(0) ?? prev.metrics,
      services: val<ServiceInfo[]>(1) ?? prev.services,
      mailStatus: val<MailStatus>(2) ?? prev.mailStatus,
      mailDomains: val<Resource[]>(3) ?? prev.mailDomains,
      mailboxes: val<Resource[]>(4) ?? prev.mailboxes,
      mailQueue: val<MailQueue>(5) ?? prev.mailQueue,
      docker: val<DockerStatus>(6) ?? prev.docker,
      notifications: val<NotificationsResponse>(7) ?? prev.notifications,
      security: val<SecurityScore>(8) ?? prev.security,
      health: val<ServerHealthScore>(9) ?? prev.health,
    }));
    setFailures(results.filter((r) => r.status === "rejected").length);
    setUpdatedAt(new Date());
    setLoading(false);
  }, [demo]);

  useEffect(() => {
    void load();
    const id = window.setInterval(() => { void load(); }, REFRESH_MS);
    return () => window.clearInterval(id);
  }, [load]);

  const m = sharedMetrics ?? data.metrics;
  const diskPct = m ? m.disk_percent : overview.avg_disk_percent || null;
  const cpuPct = m ? m.cpu_percent : overview.avg_cpu_percent || null;
  const memPct = m ? m.memory_percent : overview.avg_memory_percent || null;
  const rawNetIn = pickNum(m, ["network_in_mbps", "net_in_mbps", "network_rx_mbps", "rx_mbps"]);
  const rawNetOut = pickNum(m, ["network_out_mbps", "net_out_mbps", "network_tx_mbps", "tx_mbps"]);
  const netReported = (rawNetIn ?? 0) >= 0.05 || (rawNetOut ?? 0) >= 0.05;
  const netIn = netReported ? rawNetIn : undefined;
  const netOut = netReported ? rawNetOut : undefined;
  const topSites = [...websites].sort((a, b) => (b.disk_mb ?? 0) - (a.disk_mb ?? 0)).slice(0, 5);
  const topDisk = Math.max(1, ...topSites.map((w) => w.disk_mb ?? 0));
  const noSsl = websites.filter((w) => !w.ssl);
  const expiring = websites
    .map((w) => ({ w, at: pickStr(w, ["ssl_expires_at", "ssl_expiry", "cert_expires_at", "certificate_expires_at"]) }))
    .filter(({ at }) => {
      const t = Date.parse(at);
      return Number.isFinite(t) && t - Date.now() < 30 * 86400_000;
    });
  const hasExpiryData = websites.some((w) =>
    pickStr(w, ["ssl_expires_at", "ssl_expiry", "cert_expires_at", "certificate_expires_at"]) !== "");
  const containers = data.docker?.containers ?? null;
  const running = containers?.filter((c) => c.state.toLowerCase() === "running").length;
  const queueRaw = (data.mailQueue?.raw ?? "").trim();
  const queueEmpty = /mail queue is empty/i.test(queueRaw);
  const queueCount = pickNum(data.mailQueue, ["count", "queued", "size"]);
  const unread = data.notifications?.unread_count;
  const mailParts: [string, string][] = data.mailStatus ? [
    ["Postfix", data.mailStatus.postfix], ["Dovecot", data.mailStatus.dovecot],
    ["OpenDKIM", data.mailStatus.opendkim], ["Webmail", data.mailStatus.webmail],
  ] : [];
  const dkimReady = (data.mailDomains ?? []).filter((d) =>
    pickStr(d.fields, ["dkim_status", "dkim"]) !== "" &&
    !/missing|none|pending/i.test(pickStr(d.fields, ["dkim_status", "dkim"]))).length;

  return (
    <aside aria-label="Server stats" className="min-w-0 space-y-4">
      <div className="flex items-center gap-2 px-1">
        <h2 className="text-[13px] font-extrabold uppercase tracking-wider text-slate-400">Server stats</h2>
        {demo && <Badge tone="amber">Demo data</Badge>}
        <span className="ml-auto text-[11.5px] tabular-nums text-slate-400">
          {loading ? "Loading…" : updatedAt ? `Updated ${updatedAt.toLocaleTimeString()}` : ""}
        </span>
        <button type="button" className={btnGhost} disabled={loading}
          onClick={() => { setLoading(true); void load(); }} aria-label="Refresh server stats">
          ↻
        </button>
      </div>
      {failures > 0 && !demo && (
        <p role="status" className="rounded-xl bg-amber-500/10 px-3.5 py-2.5 text-[12.5px] font-medium text-amber-800 ring-1 ring-amber-600/25 dark:text-amber-200">
          {failures} stat source{failures === 1 ? "" : "s"} unavailable — showing last known values where possible.
        </p>
      )}

      {/* Storage */}
      <RailCard icon="data-backup" title="Storage"
        action={<button type="button" className={btnGhost} onClick={() => go("files")}>Files →</button>}>
        {m ? (
          <>
            <div className="flex items-baseline gap-1.5">
              <span className="text-[24px] font-extrabold leading-none tracking-tight tabular-nums">{fmtGb(m.disk_used_gb)}</span>
              <span className="text-[12.5px] font-semibold text-slate-400">of {fmtGb(m.disk_total_gb)} used</span>
              <span className="ml-auto text-[13px] font-extrabold tabular-nums">{Math.round(clampPct(m.disk_percent))}%</span>
            </div>
            <div className="mt-2">
              <Meter label="Disk" pct={m.disk_percent}
                value={`${fmtGb(Math.max(0, m.disk_total_gb - m.disk_used_gb))} free`} />
            </div>
          </>
        ) : diskPct !== null ? (
          <Meter label="Disk" pct={diskPct} value={`${Math.round(clampPct(diskPct))}% used`} />
        ) : (
          <p className={noteCls}>{loading ? "Loading storage…" : "Storage is not reported by the API right now."}</p>
        )}
        {topSites.length > 0 && (
          <div className="mt-3.5 border-t border-slate-900/[.06] pt-3 dark:border-white/10">
            <p className="mb-2 text-[11px] font-extrabold uppercase tracking-wider text-slate-400">Top websites by disk</p>
            <ul className="space-y-2">
              {topSites.map((w) => (
                <li key={w.id}>
                  <div className="flex items-baseline justify-between gap-2 text-[12.5px]">
                    <span className="min-w-0 truncate font-semibold" title={w.domain}>{w.domain}</span>
                    <span className="shrink-0 tabular-nums text-slate-500 dark:text-slate-400">
                      {fmtBytes((w.disk_mb ?? 0) * 1024 * 1024)}
                    </span>
                  </div>
                  <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10" aria-hidden>
                    <div className="h-full rounded-full bg-teal-500"
                      style={{ width: `${Math.max(2, ((w.disk_mb ?? 0) / topDisk) * 100)}%` }} />
                  </div>
                </li>
              ))}
            </ul>
          </div>
        )}
      </RailCard>

      {/* Health / CPU / RAM / bandwidth */}
      <RailCard icon="chart-up" title="Health"
        action={<button type="button" className={btnGhost} onClick={() => go("monitoring:service-monitor")}>Monitor →</button>}>
        <div className="space-y-3">
          <Meter label="CPU avg" pct={cpuPct}
            value={cpuPct === null ? "not reported" : `${Math.round(clampPct(cpuPct))}%${m ? ` · load ${m.load1.toFixed(2)}` : ""}`} />
          <Meter label="Memory (RAM)" pct={memPct}
            value={m
              ? `${(m.memory_used_mb / 1024).toFixed(1)} / ${(m.memory_total_mb / 1024).toFixed(1)} GB`
              : memPct === null ? "not reported" : `${Math.round(clampPct(memPct))}%`} />
          <div>
            <div className="flex items-baseline justify-between gap-2 text-[12.5px]">
              <span className="font-semibold text-slate-500 dark:text-slate-400">Bandwidth</span>
              <span className="truncate font-bold tabular-nums">
                {netIn !== undefined || netOut !== undefined
                  ? `↓ ${(netIn ?? 0).toFixed(1)} · ↑ ${(netOut ?? 0).toFixed(1)} Mb/s`
                  : "not reported yet"}
              </span>
            </div>
            {netIn === undefined && netOut === undefined && (
              <p className="mt-0.5 text-[11.5px] text-slate-400">Throughput is not reported by the panel API yet.</p>
            )}
          </div>
          {m && (
            <p className="text-[12px] tabular-nums text-slate-500 dark:text-slate-400">
              {m.hostname} · up {fmtUptime(m.uptime_seconds)}
            </p>
          )}
          <div className="space-y-1.5 border-t border-slate-900/[.06] pt-3 dark:border-white/10">
            <ScorePill label="Server health score" score={data.health?.score ?? null}
              grade={data.health?.grade} page="monitoring:service-monitor" go={go} />
            <ScorePill label="Security score" score={data.security?.score ?? null}
              grade={data.security?.grade} page="security:overview" go={go} />
          </div>
        </div>
      </RailCard>

      {/* Services */}
      <RailCard icon="services-gears" title="Services"
        action={<button type="button" className={btnGhost} onClick={() => go("monitoring:history")}>All →</button>}>
        {data.services?.length ? (
          <ul className="space-y-1">
            {data.services.slice(0, 10).map((s) => (
              <li key={s.name} className="flex items-center gap-2.5 rounded-[10px] px-2 py-1.5 text-[13px]">
                <span aria-hidden className={`h-2.5 w-2.5 shrink-0 rounded-full ${serviceDot(s.status)}`} />
                <span className="min-w-0 flex-1 truncate font-medium" title={s.name}>{s.label || s.name}</span>
                <span className="max-w-[55%] shrink-0 truncate text-right text-[12px] font-semibold capitalize text-slate-400" title={s.status}>{s.status}</span>
              </li>
            ))}
            {data.services.length > 10 && (
              <li className="px-2 pt-1 text-[12px] text-slate-400">+ {data.services.length - 10} more services</li>
            )}
          </ul>
        ) : (
          <p className={noteCls}>{loading ? "Loading services…" : "Service status is unavailable right now."}</p>
        )}
      </RailCard>

      {/* Email */}
      <RailCard icon="mailbox" title="Email"
        action={<button type="button" className={btnGhost} onClick={() => go("email:accounts")}>Mailboxes →</button>}>
        <div className="space-y-0.5">
          <CountRow icon="mailbox" label="Mailboxes" go={go} page="email:accounts"
            value={String(data.mailboxes?.length ?? overview.mailboxes_total)} />
          <CountRow icon="postbox" label="Mail domains" go={go} page="email:settings"
            value={data.mailDomains ? String(data.mailDomains.length) : "—"} />
          <CountRow icon="outbox" label="Mail queue" go={go} page="email:queue"
            value={queueCount !== undefined ? String(queueCount)
              : data.mailQueue ? (queueEmpty ? "Empty" : "Check") : "—"} />
          <CountRow icon="shield" label="DKIM ready domains" go={go} page="email:deliverability"
            value={data.mailDomains ? `${dkimReady} / ${data.mailDomains.length}` : "—"} />
        </div>
        {mailParts.length > 0 ? (
          <ul className="mt-2.5 space-y-1 border-t border-slate-900/[.06] pt-2.5 dark:border-white/10">
            {mailParts.map(([label, status]) => (
              <li key={label} className="flex items-center gap-2.5 px-2 text-[13px]">
                <span aria-hidden className={`h-2.5 w-2.5 shrink-0 rounded-full ${serviceDot(status)}`} />
                <span className="min-w-0 flex-1 truncate font-medium">{label}</span>
                <span className="max-w-[55%] shrink-0 truncate text-right text-[12px] font-semibold capitalize text-slate-400" title={status}>{status}</span>
              </li>
            ))}
          </ul>
        ) : (
          <p className={`mt-2 ${noteCls}`}>{loading ? "Loading mail status…" : "Mail server status is unavailable right now."}</p>
        )}
        <div className="mt-3 flex flex-wrap gap-1.5">
          <button type="button" className={btnGhost} onClick={() => go("email:accounts")}>+ Mailbox</button>
          <button type="button" className={btnGhost} onClick={() => go("email:webmail")}>Webmail</button>
          <button type="button" className={btnGhost} onClick={() => go("email:deliverability")}>Deliverability</button>
        </div>
      </RailCard>

      {/* Counts + SSL + Docker + notifications */}
      <RailCard icon="bar-chart" title="At a glance">
        <div className="space-y-0.5">
          <CountRow icon="laptop" label="Websites" go={go} page="websites:all"
            value={String(Math.max(overview.websites_total, websites.length))} />
          <CountRow icon="globe" label="Domains" go={go} page="domains:all"
            value={String(overview.domains_total)} />
          <CountRow icon="database" label="Databases" go={go} page="databases:all"
            value={String(overview.databases_total)} />
          <CountRow icon="data-backup" label="Backups" go={go} page="backups"
            value={String(overview.backups_total)} />
          <CountRow icon="docker" label="Docker containers" go={go} page="docker:containers"
            value={containers?.length ? `${running} running / ${containers.length}` : String(overview.containers_total)} />
          <CountRow icon="server-stack" label="Servers online" go={go} page="servers"
            value={`${overview.servers_online} / ${Math.max(overview.servers_total, servers.length)}`} />
          <CountRow icon="bell" label="Notifications" go={go} page="overview"
            value={unread === undefined ? "—" : unread > 0 ? `${unread} unread` : "All read"} />
        </div>
        <div className="mt-3 border-t border-slate-900/[.06] pt-3 dark:border-white/10">
          <div className="flex items-center gap-2">
            <StockIcon slug="letsencrypt" size={22} />
            <span className="min-w-0 flex-1 truncate text-[13px] font-semibold">SSL certificates</span>
            <Badge tone={noSsl.length ? "amber" : "green"}>
              {websites.length - noSsl.length}/{websites.length} HTTPS
            </Badge>
          </div>
          {expiring.length > 0 ? (
            <ul className="mt-2 space-y-1">
              {expiring.slice(0, 4).map(({ w, at }) => (
                <li key={w.id} className="flex items-baseline justify-between gap-2 px-1 text-[12.5px]">
                  <span className="min-w-0 truncate font-medium" title={w.domain}>{w.domain}</span>
                  <span className="shrink-0 font-semibold text-amber-600 dark:text-amber-400">
                    expires {new Date(at).toLocaleDateString()}
                  </span>
                </li>
              ))}
            </ul>
          ) : noSsl.length > 0 ? (
            <p className="mt-1.5 text-[12.5px] leading-snug text-slate-500 dark:text-slate-400">
              {noSsl.length} site{noSsl.length === 1 ? "" : "s"} without SSL:{" "}
              <button type="button" className="font-bold text-pine-700 hover:underline dark:text-mint-400"
                onClick={() => go("websites:ssl")}>issue free SSL →</button>
            </p>
          ) : (
            <p className="mt-1.5 text-[12.5px] text-slate-500 dark:text-slate-400">
              {hasExpiryData ? "No certificates expire in the next 30 days."
                : "All sites have HTTPS. Expiry dates are not reported by the API yet."}
            </p>
          )}
        </div>
        {data.notifications?.items?.length ? (
          <ul className="mt-3 space-y-1.5 border-t border-slate-900/[.06] pt-3 dark:border-white/10">
            {data.notifications.items.slice(0, 3).map((n) => (
              <li key={n.id}>
                <button type="button" onClick={() => n.page && go(n.page)}
                  className="flex w-full items-start gap-2 rounded-[10px] px-2 py-1.5 text-left transition hover:bg-sand-100 dark:hover:bg-white/[.05]">
                  <span aria-hidden className={`mt-1.5 h-2 w-2 shrink-0 rounded-full ${n.read ? "bg-slate-300 dark:bg-slate-600" : "bg-mint-500"}`} />
                  <span className="min-w-0 flex-1 truncate text-[12.5px] font-medium" title={n.title}>{n.title}</span>
                </button>
              </li>
            ))}
          </ul>
        ) : null}
      </RailCard>

      {/* Quick actions */}
      <RailCard icon="signal" title="Quick actions">
        <div className="grid grid-cols-2 gap-1.5">
          {([
            ["+ Website", "websites:add"], ["+ Mailbox", "email:accounts"],
            ["+ Database", "databases:all"], ["Backup now", "backups"],
            ["File Manager", "files"], ["Docker apps", "docker:catalog"],
            ["Service Monitor", "monitoring:service-monitor"], ["Security", "security:overview"],
          ] as const).map(([label, page]) => (
            <button key={label} type="button" onClick={() => go(page)}
              className="rounded-[10px] bg-sand-100 px-2.5 py-2 text-[12.5px] font-bold ring-1 ring-slate-900/[.05] transition hover:bg-sand-200/70 dark:bg-white/[.05] dark:ring-white/10 dark:hover:bg-white/10">
              {label}
            </button>
          ))}
        </div>
      </RailCard>
    </aside>
  );
}

/* ---------------- customer / reseller rail (own quotas) ---------------- */
export function UserDashboardRail({ demo, go, dashboard }: {
  demo: boolean; go: Go; dashboard: UserDashboard | null;
}) {
  const usage = dashboard?.usage;
  const quota = (label: string, used: number | null, limit: number, format: (n: number) => string) => {
    const unlimited = limit === 0;
    const pct = used === null || unlimited ? null : (used / Math.max(1, limit)) * 100;
    return (
      <Meter key={label} label={label} pct={pct}
        value={used === null ? "not reported yet"
          : `${format(used)} / ${unlimited ? "Unlimited" : format(limit)}`} />
    );
  };
  const topSites = [...(dashboard?.websites ?? [])]
    .sort((a, b) => (b.disk_mb ?? 0) - (a.disk_mb ?? 0)).slice(0, 5);
  const topDisk = Math.max(1, ...topSites.map((w) => w.disk_mb ?? 0));
  const noSsl = (dashboard?.websites ?? []).filter((w) => !w.ssl);

  return (
    <aside aria-label="Your usage" className="min-w-0 space-y-4">
      <div className="flex items-center gap-2 px-1">
        <h2 className="text-[13px] font-extrabold uppercase tracking-wider text-slate-400">Your usage</h2>
        {demo && <Badge tone="amber">Demo data</Badge>}
        {dashboard?.plan && <span className="ml-auto"><Badge tone="teal">{dashboard.plan.name} plan</Badge></span>}
      </div>

      <RailCard icon="data-backup" title="Storage & quotas">
        {usage ? (
          <div className="space-y-3">
            {quota("Disk space", usage.disk_mb, usage.disk_limit_mb, fmtMb)}
            {quota("Bandwidth", usage.bandwidth_reported ? usage.bandwidth_mb : null,
              usage.bandwidth_limit_mb, fmtMb)}
            {quota("Websites", usage.websites, usage.websites_limit, String)}
            {quota("Databases", usage.databases, usage.databases_limit, String)}
            {quota("Email accounts", usage.email_accounts, usage.email_limit, String)}
          </div>
        ) : (
          <p className={noteCls}>Usage will appear here once your dashboard data loads.</p>
        )}
        {topSites.length > 0 && (
          <div className="mt-3.5 border-t border-slate-900/[.06] pt-3 dark:border-white/10">
            <p className="mb-2 text-[11px] font-extrabold uppercase tracking-wider text-slate-400">Top websites by disk</p>
            <ul className="space-y-2">
              {topSites.map((w) => (
                <li key={w.id}>
                  <div className="flex items-baseline justify-between gap-2 text-[12.5px]">
                    <span className="min-w-0 truncate font-semibold" title={w.domain}>{w.domain}</span>
                    <span className="shrink-0 tabular-nums text-slate-500 dark:text-slate-400">
                      {fmtBytes((w.disk_mb ?? 0) * 1024 * 1024)}
                    </span>
                  </div>
                  <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10" aria-hidden>
                    <div className="h-full rounded-full bg-teal-500"
                      style={{ width: `${Math.max(2, ((w.disk_mb ?? 0) / topDisk) * 100)}%` }} />
                  </div>
                </li>
              ))}
            </ul>
          </div>
        )}
      </RailCard>

      <RailCard icon="mailbox" title="Email & more">
        {usage ? (
          <div className="space-y-0.5">
            <CountRow icon="mailbox" label="Email accounts" go={go} page="email"
              value={String(usage.email_accounts)} />
            <CountRow icon="globe" label="Domains" go={go} page="domains" value={String(usage.domains)} />
            <CountRow icon="folder-open" label="FTP accounts" go={go} page="ftp" value={String(usage.ftp_accounts)} />
            <CountRow icon="data-backup" label="Backups" go={go} page="backups" value={String(usage.backups)} />
            <CountRow icon="alarm" label="Cron jobs" go={go} page="cron" value={String(usage.cron_jobs)} />
            <CountRow icon="tickets" label="Open tickets" go={go} page="support"
              value={String(dashboard?.tickets_open_count ?? 0)} />
          </div>
        ) : (
          <p className={noteCls}>Counts will appear here once your dashboard data loads.</p>
        )}
        <div className="mt-3 border-t border-slate-900/[.06] pt-3 dark:border-white/10">
          <div className="flex items-center gap-2">
            <StockIcon slug="letsencrypt" size={22} />
            <span className="min-w-0 flex-1 truncate text-[13px] font-semibold">SSL certificates</span>
            <Badge tone={noSsl.length ? "amber" : "green"}>
              {(dashboard?.websites.length ?? 0) - noSsl.length}/{dashboard?.websites.length ?? 0} HTTPS
            </Badge>
          </div>
          {noSsl.length > 0 && (
            <p className="mt-1.5 text-[12.5px] text-slate-500 dark:text-slate-400">
              {noSsl.length} site{noSsl.length === 1 ? "" : "s"} without SSL —{" "}
              <button type="button" className="font-bold text-pine-700 hover:underline dark:text-mint-400"
                onClick={() => go("websites:ssl")}>issue free SSL →</button>
            </p>
          )}
        </div>
      </RailCard>

      <RailCard icon="signal" title="Quick actions">
        <div className="grid grid-cols-2 gap-1.5">
          {([
            ["+ Website", "websites"], ["+ Mailbox", "email"],
            ["File Manager", "files"], ["Webmail", "email"],
            ["Backup now", "backups"], ["Support", "support"],
          ] as const).map(([label, page]) => (
            <button key={label} type="button" onClick={() => go(page)}
              className="rounded-[10px] bg-sand-100 px-2.5 py-2 text-[12.5px] font-bold ring-1 ring-slate-900/[.05] transition hover:bg-sand-200/70 dark:bg-white/[.05] dark:ring-white/10 dark:hover:bg-white/10">
              {label}
            </button>
          ))}
        </div>
      </RailCard>
    </aside>
  );
}

