// SPDX-License-Identifier: AGPL-3.0-only
// rc3 shared UI kit: one modern look for every inner page — page header,
// stat strip, search, cards, tables, modals, empty states and toasts.
// Light/day is the default everywhere; `dark:` variants apply only after
// the user selects Dark (see theme.ts). No page forces its own theme.
import { Component, useCallback, useEffect, useRef, useState, type ErrorInfo, type ReactNode } from "react";
import { StockIcon } from "./stock-icons";

export const card =
  "rounded-2xl bg-white ring-1 ring-slate-900/[.06] shadow-[0_1px_2px_rgba(16,24,40,.05),0_12px_32px_-20px_rgba(16,24,40,.22)] dark:bg-[#121c2e] dark:ring-white/10 dark:shadow-none";
export const inputCls =
  "w-full rounded-[10px] bg-white px-3.5 py-2.5 text-[14px] text-ink ring-1 ring-slate-900/10 outline-none placeholder:text-slate-400 focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:ring-white/15 dark:text-slate-100 dark:placeholder:text-slate-500";
export const labelCls = "mb-1.5 block text-[13px] font-semibold";
export const btnPrimary =
  "inline-flex items-center justify-center gap-1.5 rounded-[10px] bg-[#0b1424] px-4 py-2.5 text-[13.5px] font-bold text-white shadow-[0_6px_16px_-8px_rgba(11,20,36,.55)] transition hover:-translate-y-px hover:bg-pine-800 hover:shadow-[0_10px_20px_-10px_rgba(11,20,36,.6)] disabled:opacity-50 dark:bg-slate-100 dark:text-slate-900 dark:hover:bg-white";
export const btnAccent =
  "inline-flex items-center justify-center gap-1.5 rounded-[10px] bg-pine-700 px-4 py-2.5 text-[13.5px] font-bold text-white shadow-[0_6px_16px_-8px_rgba(17,102,90,.6)] transition hover:-translate-y-px hover:bg-pine-600 disabled:opacity-50 dark:bg-mint-500 dark:text-[#06231f] dark:hover:bg-mint-400";
export const btnGhost =
  "inline-flex items-center justify-center gap-1.5 rounded-lg bg-white px-3 py-1.5 text-[12.5px] font-semibold text-slate-700 ring-1 ring-slate-900/10 transition hover:-translate-y-px hover:bg-sand-100 hover:text-ink hover:shadow-sm disabled:opacity-50 dark:bg-white/[.04] dark:text-slate-200 dark:ring-white/15 dark:hover:bg-white/10 dark:hover:text-white";
export const btnDanger =
  "inline-flex items-center justify-center gap-1.5 rounded-lg bg-white px-3 py-1.5 text-[12.5px] font-semibold text-red-700 ring-1 ring-red-600/25 transition hover:bg-red-500/10 disabled:opacity-50 dark:bg-transparent dark:text-red-300";
export const btnDangerSolid =
  "inline-flex items-center justify-center gap-1.5 rounded-lg bg-red-600 px-4 py-2 text-[13px] font-bold text-white transition hover:bg-red-500 disabled:opacity-50";
export const thCls = "px-4 py-2.5 font-semibold";
export const tdCls = "px-4 py-3";
export const noteCls = "text-[12.5px] leading-relaxed text-slate-500 dark:text-slate-400";

export const errText = (e: unknown) => (e instanceof Error ? e.message : "Request failed");
export const DEMO_TEXT =
  "Demo mode — the API is offline, so changes are disabled. Sign in on a real install to make changes.";

/* ---------------- toasts ---------------- */
export interface Toast { id: number; kind: "ok" | "err" | "info"; text: string }
export function useToasts() {
  const [toasts, setToasts] = useState<Toast[]>([]);
  const next = useRef(1);
  const push = useCallback((kind: Toast["kind"], text: string) => {
    const id = next.current++;
    setToasts((t) => [...t.slice(-4), { id, kind, text }]);
    window.setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), kind === "err" ? 7000 : 4500);
  }, []);
  const ok = useCallback((text: string) => push("ok", text), [push]);
  const err = useCallback((text: string) => push("err", text), [push]);
  const info = useCallback((text: string) => push("info", text), [push]);
  const dismiss = useCallback((id: number) => setToasts((t) => t.filter((x) => x.id !== id)), []);
  return { toasts, ok, err, info, dismiss };
}
export type ToastApi = ReturnType<typeof useToasts>;

export function Toasts({ toasts, dismiss }: { toasts: Toast[]; dismiss: (id: number) => void }) {
  if (!toasts.length) return null;
  return (
    <div className="pointer-events-none fixed bottom-5 right-5 z-[90] flex w-[min(380px,calc(100vw-40px))] flex-col gap-2" role="status" aria-live="polite">
      {toasts.map((t) => (
        <div key={t.id}
          className={`toast-in pointer-events-auto flex items-start gap-2.5 rounded-xl px-4 py-3 text-[13.5px] font-medium shadow-lg ring-1 ${
            t.kind === "ok"
              ? "bg-emerald-600 text-white ring-emerald-700/40"
              : t.kind === "err"
                ? "bg-red-600 text-white ring-red-700/40"
                : "bg-[#0b1424] text-white ring-white/10 dark:bg-slate-100 dark:text-slate-900"}`}>
          <span aria-hidden className="mt-px shrink-0 font-bold">{t.kind === "ok" ? "✓" : t.kind === "err" ? "⚠" : "ℹ"}</span>
          <span className="min-w-0 flex-1 leading-snug">{t.text}</span>
          <button aria-label="Dismiss" onClick={() => dismiss(t.id)} className="shrink-0 opacity-70 transition hover:opacity-100">✕</button>
        </div>
      ))}
    </div>
  );
}

/* ---------------- badges / status ---------------- */
export function Badge({ children, tone = "slate" }: { children: ReactNode; tone?: string }) {
  const tones: Record<string, string> = {
    green: "bg-emerald-500/10 text-emerald-700 ring-emerald-600/25 dark:text-emerald-300",
    amber: "bg-amber-500/10 text-amber-700 ring-amber-600/25 dark:text-amber-300",
    red: "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300",
    slate: "bg-slate-500/10 text-slate-600 ring-slate-500/25 dark:text-slate-300",
    teal: "bg-teal-500/10 text-teal-700 ring-teal-600/25 dark:text-teal-300",
    blue: "bg-blue-500/10 text-blue-700 ring-blue-600/25 dark:text-blue-300",
    violet: "bg-violet-500/10 text-violet-700 ring-violet-600/25 dark:text-violet-300",
  };
  return (
    <span className={`inline-flex items-center gap-1 whitespace-nowrap rounded-full px-2 py-0.5 text-[11px] font-bold tracking-wide ring-1 ${tones[tone] ?? tones.slate}`}>
      {children}
    </span>
  );
}
export function statusTone(s: string): string {
  const v = (s || "").toLowerCase();
  if (["online", "active", "succeeded", "running", "completed", "success", "paid", "ready", "healthy"].includes(v)) return "green";
  if (["maintenance", "queued", "provisioning", "suspended", "pending", "inactive", "overdue", "installing", "starting", "checking"].includes(v)) return "amber";
  if (["offline", "failed", "cancelled", "error", "stopped"].includes(v)) return "red";
  return "slate";
}

/* ---------------- page header + stat strip ---------------- */
export function PageHeader({ icon, title, sub, actions }: {
  icon?: string; title: string; sub?: string; actions?: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-center gap-3">
      {icon && (
        <span className="grid h-11 w-11 shrink-0 place-items-center rounded-xl bg-white ring-1 ring-slate-900/[.06] dark:bg-white/[.05] dark:ring-white/10">
          <StockIcon slug={icon} size={30} />
        </span>
      )}
      <div className="min-w-0">
        <h2 className="text-[19px] font-extrabold leading-tight tracking-tight">{title}</h2>
        {sub && <p className={noteCls}>{sub}</p>}
      </div>
      {actions && <div className="ml-auto flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

export interface StatItem { label: string; value: string; sub?: string; icon?: string; tone?: string }
export function StatStrip({ items }: { items: StatItem[] }) {
  return (
    <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
      {items.map((s, i) => (
        <div key={`${s.label}-${i}`} className={`${card} flex items-center gap-3 px-4 py-3.5 shadow-[inset_0_3px_0_#14806f,0_1px_2px_rgba(16,24,40,.05),0_12px_32px_-20px_rgba(16,24,40,.22)] transition duration-150 hover:-translate-y-0.5 hover:shadow-[inset_0_3px_0_#14806f,0_16px_32px_-20px_rgba(16,24,40,.35)] dark:shadow-[inset_0_3px_0_#2dd4bf]`}>
          {s.icon && <StockIcon slug={s.icon} size={34} />}
          <div className="min-w-0">
            <div className="truncate text-[11px] font-bold uppercase tracking-wider text-slate-400">{s.label}</div>
            <div className="truncate text-[20px] font-extrabold leading-tight tracking-tight tabular-nums">{s.value}</div>
            {s.sub && <div className="truncate text-[12px] text-slate-500 dark:text-slate-400">{s.sub}</div>}
          </div>
          {s.tone && <span className="ml-auto"><Badge tone={s.tone}>{s.tone === "green" ? "●" : "●"}</Badge></span>}
        </div>
      ))}
    </div>
  );
}

export function SearchInput({ value, onChange, placeholder, width = "w-[240px]" }: {
  value: string; onChange: (v: string) => void; placeholder: string; width?: string;
}) {
  return (
    <div className={`relative max-w-full ${width}`}>
      <span aria-hidden className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-[14px] text-slate-400">⌕</span>
      <input type="search" value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder}
        aria-label={placeholder}
        className="w-full rounded-[10px] bg-white py-2.5 pl-9 pr-3 text-[13.5px] ring-1 ring-slate-900/10 outline-none placeholder:text-slate-400 focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:ring-white/15 dark:text-slate-100" />
    </div>
  );
}

/* ---------------- modal / confirm / empty ---------------- */
let openModals = 0;
let savedBodyOverflow = "";
export function Modal({ title, sub, onClose, children, wide = false, hideClose = false }: {
  title: string; sub?: string; onClose: () => void; children: ReactNode; wide?: boolean;
  /** rc20: progress modals that must not be dismissed mid-install. */
  hideClose?: boolean;
}) {
  /* Escape closes (unless hideClose: a mid-install progress modal must
   * not be dismissable), and the page behind must not scroll. A module
   * counter keeps nested modals from unlocking each other early. */
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !hideClose) onClose();
    };
    window.addEventListener("keydown", onKey);
    if (openModals === 0) savedBodyOverflow = document.body.style.overflow;
    openModals += 1;
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      openModals = Math.max(0, openModals - 1);
      if (openModals === 0) document.body.style.overflow = savedBodyOverflow;
    };
  }, [hideClose, onClose]);
  return (
    <div className="fixed inset-0 z-[70] grid place-items-center overflow-y-auto bg-black/50 p-4 backdrop-blur-[2px]" onClick={onClose}>
      <div className={`${card} modal-in my-auto w-full ${wide ? "max-w-[720px]" : "max-w-[460px]"} p-6`}
        onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label={title}>
        <div className="mb-4 flex items-start justify-between gap-3">
          <div>
            <h2 className="text-[17px] font-extrabold tracking-tight">{title}</h2>
            {sub && <p className={`mt-0.5 ${noteCls}`}>{sub}</p>}
          </div>
          {!hideClose && (
            <button onClick={onClose} aria-label="Close"
              className="grid h-8 w-8 shrink-0 place-items-center rounded-lg text-slate-400 ring-1 ring-slate-900/10 transition hover:bg-sand-100 hover:text-slate-700 dark:ring-white/15 dark:hover:bg-white/10 dark:hover:text-white">✕</button>
          )}
        </div>
        {children}
      </div>
    </div>
  );
}

export function ConfirmModal({ title, body, confirmLabel, busy, onCancel, onConfirm, children }: {
  title: string; body: string; confirmLabel: string; busy: boolean;
  onCancel: () => void; onConfirm: () => void; children?: ReactNode;
}) {
  return (
    <Modal title={title} onClose={onCancel}>
      <p className="text-[14px] leading-relaxed text-slate-600 dark:text-slate-300">{body}</p>
      {children}
      <div className="mt-6 flex justify-end gap-2">
        <button className={btnGhost} onClick={onCancel} disabled={busy}>Cancel</button>
        <button className={btnDangerSolid} onClick={onConfirm} disabled={busy}>{busy ? "Working…" : confirmLabel}</button>
      </div>
    </Modal>
  );
}

export function EmptyState({ icon, title, sub, action }: {
  icon: string; title: string; sub: string; action?: ReactNode;
}) {
  return (
    <div className="m-3 grid place-items-center rounded-2xl border-2 border-dashed border-slate-900/10 bg-sand-50/70 px-6 py-12 text-center dark:border-white/10 dark:bg-white/[.02]">
      <StockIcon slug={icon} size={64} />
      <h3 className="mt-4 text-[16px] font-extrabold tracking-tight">{title}</h3>
      <p className={`mx-auto mt-1 max-w-[420px] ${noteCls}`}>{sub}</p>
      {action && <div className="mt-5 flex flex-wrap justify-center gap-2">{action}</div>}
    </div>
  );
}

export function TableHead({ cols }: { cols: string[] }) {
  return (
    <thead>
      <tr className="border-b border-slate-900/[.06] bg-sand-100/80 text-left text-[11px] font-extrabold uppercase tracking-wider text-slate-500 dark:border-white/10 dark:bg-white/[.04] dark:text-slate-400">
        {cols.map((c) => <th key={c} className={thCls}>{c}</th>)}
      </tr>
    </thead>
  );
}
export const emptyRow = (cols: number, text: string) => (
  <tr><td colSpan={cols} className="px-5 py-10 text-center text-[13.5px] text-slate-500 dark:text-slate-400">{text}</td></tr>
);

/* ---------------- formatting ---------------- */
export function fmtBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  const u = ["B", "KB", "MB", "GB", "TB"];
  const i = Math.min(u.length - 1, Math.floor(Math.log(n) / Math.log(1024)));
  return `${(n / 1024 ** i).toFixed(i === 0 ? 0 : 1)} ${u[i]}`;
}
export function fmtDate(s?: string): string {
  if (!s) return "—";
  const d = new Date(s);
  return Number.isNaN(d.getTime()) ? s : d.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}
export function fmtUptime(sec: number): string {
  if (!sec) return "—";
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600);
  return d > 0 ? `${d}d ${h}h` : `${h}h ${Math.floor((sec % 3600) / 60)}m`;
}

/* ---------------- inner-page shell (rc3) ----------------
 * Every menu page gets the same rich frame: stock icon, title,
 * description, "what you can do here" chips and a help tip — so no
 * page opens as a bare form/list. Pages with their own richer header
 * (Dashboard, Websites, File Manager, monitors) don't use this. */
export function PageShell({ icon, title, sub, features, tip, actions, children }: {
  icon: string; title: string; sub: string; features?: string[];
  tip?: string; actions?: ReactNode; children: ReactNode;
}) {
  return (
    <div className="space-y-4">
      <div className={`${card} overflow-hidden`}>
        <div className="relative flex flex-wrap items-center gap-3.5 px-5 py-4 pl-6"><span aria-hidden className="absolute inset-y-0 left-0 w-1.5 bg-pine-700 dark:bg-mint-500" />
          <span className="grid h-14 w-14 shrink-0 place-items-center rounded-2xl bg-sand-50 shadow-[inset_0_1px_0_rgba(255,255,255,.9),0_8px_18px_-12px_rgba(16,24,40,.4)] ring-1 ring-slate-900/[.07] dark:bg-white/[.05] dark:shadow-none dark:ring-white/10">
            <StockIcon slug={icon} size={42} />
          </span>
          <div className="min-w-0 flex-1">
            <h2 className="text-[21px] font-extrabold leading-tight tracking-tight">{title}</h2>
            <p className="mt-0.5 max-w-[760px] text-[13px] leading-relaxed text-slate-500 dark:text-slate-400">{sub}</p>
            {!!features?.length && (
              <div className="mt-2 flex flex-wrap gap-1.5">
                {features.map((f) => <Badge key={f} tone="teal">{f}</Badge>)}
              </div>
            )}
          </div>
          {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
        </div>
        {tip && (
          <p className="border-t border-slate-900/[.06] bg-sand-50/80 px-5 py-2.5 text-[12.5px] leading-relaxed text-slate-500 dark:border-white/10 dark:bg-white/[.02] dark:text-slate-400">
            <b className="text-pine-700 dark:text-mint-400">Tip:</b> {tip}
          </p>
        )}
      </div>
      {children}
    </div>
  );
}

/* rc7 loading skeleton — use instead of blank/spinner-only states */
export function SkeletonRows({ rows = 5 }: { rows?: number }) {
  return (
    <div className="space-y-2 p-4" aria-label="Loading">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex items-center gap-3">
          <div className="skeleton h-9 w-9 shrink-0" />
          <div className="skeleton h-4 flex-1" />
          <div className="skeleton h-4 w-24 shrink-0" />
        </div>
      ))}
    </div>
  );
}
export function SkeletonCards({ cards = 4 }: { cards?: number }) {
  return (
    <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4" aria-label="Loading">
      {Array.from({ length: cards }, (_, i) => <div key={i} className="skeleton h-[92px]" />)}
    </div>
  );
}

/* ---------------- public URL helpers (rc19) ----------------
 * Docker catalog apps (n8n & friends) break under a /apps/<stack>/
 * subpath: their assets/API calls assume the site root, so the proxied
 * page renders blank. The public link is therefore the app's own port
 * on the server host — http://<serverIP>:<port>/ — and /apps/<stack>/
 * is only ever used when the API explicitly returns it AND no port is
 * known. Never invent a /apps/<stack>/ fallback, never link 127.0.0.1. */
const LOOPBACK_HOSTS = ["127.0.0.1", "localhost", "0.0.0.0", "::1", "[::1]"];
const APPS_PATH = /^\/apps\/[^/]+(\/.*)?$/;
const browserHost = () => (typeof window !== "undefined" ? window.location.hostname : "");
const browserOrigin = () => (typeof window !== "undefined" ? window.location.origin : "");
const hostForUrl = (host: string) => (host.includes(":") && !host.startsWith("[") ? `[${host}]` : host);
const validPort = (p: string | number | undefined): string => {
  const n = Number(p);
  return Number.isInteger(n) && n > 0 && n < 65536 ? String(n) : "";
};

export interface PublicAccessOptions { port?: string | number; proxyUrl?: string }
/** Resolve the Open-App URL for a Docker app/stack.
 *  Preference: absolute public URL (access_url, then proxy_url) >
 *  http://<current-host>:<port>/ when a port is known > an explicit
 *  API /apps/<stack>/ path (only when no port is known) > "".
 *  A loopback URL keeps its port but moves to the public host. */
export function publicAccessUrl(raw: string, opts: PublicAccessOptions | string = {}): string {
  const o: PublicAccessOptions = typeof opts === "string" ? {} : opts;
  const host = browserHost();
  const origin = browserOrigin();
  const port = validPort(o.port);
  let explicitPath = "";
  for (const candidate of [raw, o.proxyUrl ?? ""]) {
    const url = (candidate || "").trim();
    if (!url) continue;
    if (url.startsWith("/")) {
      /* Explicit relative path from the API (e.g. /apps/n8n/): remember
       * it, but a known port below still wins over the subpath. */
      if (!explicitPath) explicitPath = origin ? `${origin}${url}` : url;
      continue;
    }
    let u: URL | null = null;
    try { u = new URL(url); } catch {
      try { u = new URL(`http://${url}`); } catch { u = null; }
    }
    if (!u || !/^https?:$/.test(u.protocol)) continue;
    if (APPS_PATH.test(u.pathname)) {
      if (!explicitPath) explicitPath = url;
      continue;
    }
    if (LOOPBACK_HOSTS.includes(u.hostname)) {
      if (u.port && host) return `http://${hostForUrl(host)}:${u.port}${u.pathname}${u.search}`;
      continue; /* loopback without a port is never a public link */
    }
    return url; /* absolute public URL (rc19: http://<serverIP>:<port>/) */
  }
  if (port && host) return `http://${hostForUrl(host)}:${port}/`;
  return explicitPath;
}

/** Absolute site/admin URL for CMS installs (WordPress & co).
 *  Sanitises whatever the API returned: relative paths and loopback
 *  hosts move onto the website domain, a broken /apps/<slug>/ prefix
 *  is stripped to the site root, bare domains gain a scheme. A real
 *  absolute public URL is returned verbatim. */
export function absoluteSiteUrl(raw: string, domain = "", scheme: "http" | "https" = "http"): string {
  const cleanDomain = (domain || "").trim().toLowerCase().replace(/^https?:\/\//, "").split("/")[0];
  const base = cleanDomain ? `${scheme}://${cleanDomain}` : browserOrigin();
  const url = (raw || "").trim();
  if (!url) return base;
  const stripApps = (path: string) => {
    const m = path.match(APPS_PATH);
    return m ? (m[1] || "/") : path;
  };
  if (url.startsWith("/")) return base ? `${base}${stripApps(url)}` : url;
  if (!/^https?:\/\//i.test(url)) {
    /* "example.com/wp-admin" or a bare "wp-admin" path. */
    if (/^[a-z0-9-]+(\.[a-z0-9-]+)+([/:?#]|$)/i.test(url)) return `${scheme}://${url}`;
    return base ? `${base}/${url.replace(/^\.?\//, "")}` : url;
  }
  try {
    const u = new URL(url);
    if (LOOPBACK_HOSTS.includes(u.hostname) || APPS_PATH.test(u.pathname)) {
      const host = cleanDomain || (LOOPBACK_HOSTS.includes(u.hostname) ? "" : u.hostname);
      if (!host) return "";
      return `${scheme}://${host}${stripApps(u.pathname)}${u.search}`;
    }
    return url;
  } catch { return base; }
}

/** Small inline spinner for "Starting… wait" states. */
export function Spinner({ className = "h-3.5 w-3.5" }: { className?: string }) {
  return (
    <span aria-hidden
      className={`inline-block shrink-0 animate-spin rounded-full border-2 border-current border-t-transparent ${className}`} />
  );
}

/* ---------------- rc13 stylish access / credentials card ----------------
 * One modern card for every install/create success (CMS, Docker,
 * WordPress, database, email, FTP): logo + name, Open App / Admin
 * buttons, copyable rows, masked secrets with show/hide, download
 * credentials, shown-once warning. Never raw JSON. */
export interface AccessRow { label: string; value: string; secret?: boolean; mono?: boolean }
export function AccessCard({ title, icon, url, adminUrl, rows, hint, onClose, starting = false }: {
  title: string; icon?: string; url?: string; adminUrl?: string;
  rows: AccessRow[]; hint?: string; onClose?: () => void;
  /** App installed but not responding yet: Open App stays disabled
   *  ("Starting… wait") and the URL is shown as text, not a link,
   *  until the caller flips this off (done/running + access_ready). */
  starting?: boolean;
}) {
  const [shown, setShown] = useState<Record<string, boolean>>({});
  const [copied, setCopied] = useState("");
  const visible = rows.filter((r) => r.value);
  /* Only http(s)/relative URLs become links — an API value like
   * javascript:/data: must never turn into a clickable Open App. */
  const safeUrl = (u?: string): string => {
    const v = (u ?? "").trim();
    if (!v) return "";
    if (v.startsWith("/") && !v.startsWith("//")) return v;
    try {
      const parsed = new URL(v);
      return parsed.protocol === "http:" || parsed.protocol === "https:" ? v : "";
    } catch { return ""; }
  };
  const linkUrl = safeUrl(url);
  const linkAdminUrl = safeUrl(adminUrl);
  const copy = async (label: string, text: string) => {
    let ok = false;
    try {
      if (navigator.clipboard?.writeText) { await navigator.clipboard.writeText(text); ok = true; }
    } catch { ok = false; }
    if (!ok) {
      /* Clipboard API needs a secure context; the panel is often first
       * opened over plain http on an IP, where copy silently failed. */
      try {
        const ta = document.createElement("textarea");
        ta.value = text; ta.style.position = "fixed"; ta.style.opacity = "0";
        document.body.appendChild(ta); ta.select();
        ok = document.execCommand("copy");
        ta.remove();
      } catch { ok = false; }
    }
    setCopied(ok ? label : `failed:${label}`);
    window.setTimeout(() => setCopied(""), 2000);
  };
  const text = [title, linkUrl && `URL: ${linkUrl}`, linkAdminUrl && `Admin: ${linkAdminUrl}`,
    ...visible.map((r) => `${r.label}: ${r.value}`), hint && `Note: ${hint}`].filter(Boolean).join("\n");
  const download = () => {
    const blob = new Blob([text + "\n"], { type: "text/plain" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `${title.toLowerCase().replace(/[^a-z0-9]+/g, "-")}-access.txt`;
    document.body.appendChild(a); a.click(); a.remove();
    window.setTimeout(() => URL.revokeObjectURL(a.href), 4000);
  };
  return (
    <section className="overflow-hidden rounded-2xl bg-emerald-500/[.07] ring-1 ring-emerald-600/25 dark:bg-emerald-400/[.06]">
      <div className="flex flex-wrap items-center gap-3 border-b border-emerald-600/15 px-5 py-4">
        <span className="grid h-12 w-12 shrink-0 place-items-center rounded-xl bg-white ring-1 ring-slate-900/[.06] dark:bg-white/[.06] dark:ring-white/10">
          <StockIcon slug={icon || "package"} size={34} />
        </span>
        <div className="min-w-0 flex-1">
          <h3 className="truncate text-[16px] font-extrabold tracking-tight">{title}</h3>
          {starting ? (
            <p className="flex items-center gap-1.5 text-[12.5px] font-semibold text-amber-700 dark:text-amber-300">
              <Spinner /> Starting — waiting for the app to respond. Open App unlocks automatically, no refresh needed.
            </p>
          ) : (
            <p className="text-[12.5px] font-semibold text-emerald-700 dark:text-emerald-300">🎉 Ready — save these details now, passwords are shown only once</p>
          )}
        </div>
        <div className="flex flex-wrap gap-2">
          {starting ? (
            <button type="button" className={btnAccent} disabled aria-disabled="true"
              title="The app is still starting — this unlocks when it responds">
              <Spinner /> Starting… wait
            </button>
          ) : linkUrl && <a className={btnAccent} href={linkUrl} target="_blank" rel="noreferrer">Open App ↗</a>}
          {!starting && linkAdminUrl && linkAdminUrl !== linkUrl && <a className={btnPrimary} href={linkAdminUrl} target="_blank" rel="noreferrer">Admin ↗</a>}
          {onClose && <button className={btnGhost} onClick={onClose}>Hide</button>}
        </div>
      </div>
      <div className="px-5 py-2">
        {linkUrl && (
          <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.05] py-2.5 dark:border-white/[.06]">
            <span className="w-[150px] shrink-0 text-[11px] font-extrabold uppercase tracking-wider text-slate-400">URL</span>
            {starting ? (
              <span className="min-w-0 flex-1 break-all font-mono text-[13px] font-semibold text-slate-500 dark:text-slate-400">{linkUrl}</span>
            ) : (
              <a className="min-w-0 flex-1 break-all font-mono text-[13px] font-semibold text-pine-700 underline-offset-2 hover:underline dark:text-mint-300" href={linkUrl} target="_blank" rel="noreferrer">{linkUrl}</a>
            )}
            <button className={btnGhost} onClick={() => copy("URL", linkUrl)}>{copied === "URL" ? "Copied ✓" : copied === "failed:URL" ? "Copy failed" : "Copy"}</button>
          </div>
        )}
        {linkAdminUrl && linkAdminUrl !== linkUrl && (
          <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.05] py-2.5 dark:border-white/[.06]">
            <span className="w-[150px] shrink-0 text-[11px] font-extrabold uppercase tracking-wider text-slate-400">Admin URL</span>
            <a className="min-w-0 flex-1 break-all font-mono text-[13px] font-semibold text-pine-700 underline-offset-2 hover:underline dark:text-mint-300" href={linkAdminUrl} target="_blank" rel="noreferrer">{linkAdminUrl}</a>
            <button className={btnGhost} onClick={() => copy("Admin URL", linkAdminUrl)}>{copied === "Admin URL" ? "Copied ✓" : copied === "failed:Admin URL" ? "Copy failed" : "Copy"}</button>
          </div>
        )}
        {visible.map((r, i) => (
          <div key={`${r.label}-${i}`} className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.05] py-2.5 last:border-0 dark:border-white/[.06]">
            <span className="w-[150px] shrink-0 text-[11px] font-extrabold uppercase tracking-wider text-slate-400">{r.label}</span>
            <span className={`min-w-0 flex-1 break-all text-[13.5px] font-semibold ${r.mono || r.secret ? "font-mono" : ""}`}>
              {r.secret && !shown[`${r.label}-${i}`] ? "••••••••••••" : r.value}
            </span>
            {r.secret && (
              <button className={btnGhost} onClick={() => setShown((s) => ({ ...s, [`${r.label}-${i}`]: !s[`${r.label}-${i}`] }))}>
                {shown[`${r.label}-${i}`] ? "Hide" : "Show"}
              </button>
            )}
            <button className={btnGhost} onClick={() => copy(`${r.label}-${i}`, r.value)}>{copied === `${r.label}-${i}` ? "Copied ✓" : copied === `failed:${r.label}-${i}` ? "Copy failed" : "Copy"}</button>
          </div>
        ))}
      </div>
      {hint && (hint.includes("⚠") ? (
        <p className="mx-5 mb-3 rounded-xl bg-amber-500/10 px-4 py-3 text-[13px] font-medium leading-relaxed text-amber-800 ring-1 ring-amber-600/30 dark:text-amber-200">{hint}</p>
      ) : <p className={`px-5 pb-3 ${noteCls}`}>{hint}</p>)}
      <div className="flex flex-wrap gap-2 border-t border-emerald-600/15 px-5 py-3.5">
        <button className={btnGhost} onClick={() => copy("all", text)}>{copied === "all" ? "Copied ✓" : copied === "failed:all" ? "Copy failed — select the text manually" : "Copy all details"}</button>
        <button className={btnGhost} onClick={download}>⬇ Download credentials</button>
        <span className="ml-auto text-[12px] font-bold text-amber-700 dark:text-amber-300">⚠ Shown once — store in a password manager</span>
      </div>
    </section>
  );
}

/* ---------------- rc18 error boundary: never a blank page ----------------
 * Salman rc17: after Add Website the panel showed a blank page. A render
 * throw anywhere unmounted the whole React tree. This boundary catches it,
 * keeps the shell alive (when placed inside App) and offers recovery. */
export class ErrorBoundary extends Component<
  { children: ReactNode; onDashboard?: () => void; label?: string },
  { error: Error | null }
> {
  state: { error: Error | null } = { error: null };
  static getDerivedStateFromError(error: Error) { return { error }; }
  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error("[LiraPanel] page error boundary caught:", error, info.componentStack);
  }
  render() {
    const { error } = this.state;
    if (!error) return this.props.children;
    return (
      <section role="alert" className={`${card} mx-auto max-w-[640px] p-6 text-center`}>
        <div className="mb-3 flex justify-center"><StockIcon slug="bug" size={52} /></div>
        <h3 className="text-[17px] font-extrabold tracking-tight">
          This page hit a display problem{this.props.label ? ` (${this.props.label})` : ""}
        </h3>
        <p className={`mx-auto mt-2 max-w-[480px] ${noteCls}`}>
          Your data is safe — the last action may already have completed on the server.
          Reload the panel, or go back to the dashboard and check the list.
        </p>
        <p className="mx-auto mt-3 max-w-[520px] break-all rounded-lg bg-red-500/10 px-3 py-2 font-mono text-[12px] text-red-700 ring-1 ring-red-600/20 dark:text-red-300">
          {error.message || String(error)}
        </p>
        <div className="mt-5 flex flex-wrap justify-center gap-2">
          <button className={btnPrimary} onClick={() => window.location.reload()}>Reload panel</button>
          {this.props.onDashboard && (
            <button className={btnGhost} onClick={() => { this.setState({ error: null }); this.props.onDashboard?.(); }}>
              Go to Dashboard
            </button>
          )}
          <button className={btnGhost} onClick={() => this.setState({ error: null })}>Try again</button>
        </div>
      </section>
    );
  }
}
