// SPDX-License-Identifier: AGPL-3.0-only
// v0.9.0 page ("Platform & Security v0.9"): agent mTLS status / revoke /
// rotate, store backend (JSON or optional PostgreSQL) status, SSO ID-token
// verification tester (JWKS), plugin publisher signing, version/dependency
// inventory, manual update check, and passphrase-encrypted config
// export/import.
//
// Honest limits, also stated in the UI: mTLS is off by default and is
// enabled in server configuration, not from this page; PostgreSQL is
// optional (JSON store is the default); private keys are never stored by
// this page — a generated keypair is shown once, and a key pasted into the
// sign form is sent to the panel for that one signing operation only.
// Every section degrades gracefully if its endpoint is absent (older
// backend): the error is shown in place instead of breaking the page.
import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { apiDownload, apiRequest } from "./api";
import { brand, currentPanelVersion, normalizePanelVersion } from "./config/brand";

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
const monoCls = "break-all font-mono text-[12.5px]";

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
    teal: "bg-teal-500/10 text-teal-700 ring-teal-600/25 dark:text-teal-300",
  };
  return <span className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-semibold ring-1 ${tones[tone] ?? tones.slate}`}>{children}</span>;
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
/** In-place error for a section whose endpoint may not exist yet. */
function LoadError({ what, error, onRetry }: { what: string; error: string; onRetry: () => void }) {
  return (
    <div className="space-y-3 rounded-xl bg-red-500/[.06] px-4 py-3 ring-1 ring-red-600/25">
      <p className="text-[13.5px] leading-relaxed text-red-700 dark:text-red-300">
        <strong>{what} could not be loaded:</strong> {error}
      </p>
      <p className={noteCls}>If this panel&apos;s backend is older than the web UI the endpoint may not exist yet — the rest of this page still works.</p>
      <button className={btnGhost} onClick={onRetry}>Retry</button>
    </div>
  );
}
function ConfirmModal({ title, body, confirmLabel, busy, onCancel, onConfirm, children }: {
  title: string; body: ReactNode; confirmLabel: string; busy: boolean;
  onCancel: () => void; onConfirm: () => void; children?: ReactNode;
}) {
  return (
    <div className="fixed inset-0 z-50 grid place-items-center bg-black/50 p-4" onClick={onCancel}>
      <div className={`${card} max-h-[90vh] w-full max-w-[460px] overflow-y-auto p-6`}
        onClick={(e) => e.stopPropagation()} role="dialog" aria-label={title}>
        <div className="mb-4 flex items-start justify-between gap-3">
          <h2 className="text-[17px] font-bold tracking-tight">{title}</h2>
          <button onClick={onCancel} aria-label="Close" className="text-slate-400 hover:text-slate-700 dark:hover:text-white">✕</button>
        </div>
        <div className="space-y-3 text-[14px] leading-relaxed text-slate-600 dark:text-slate-300">{body}</div>
        {children}
        <div className="mt-6 flex flex-wrap justify-end gap-2">
          <button className={btnGhost} onClick={onCancel} disabled={busy}>Cancel</button>
          <button className="rounded-lg bg-red-600 px-4 py-2 text-[13px] font-bold text-white hover:bg-red-500 disabled:opacity-50"
            onClick={onConfirm} disabled={busy}>{busy ? "Working…" : confirmLabel}</button>
        </div>
      </div>
    </div>
  );
}
function CopyButton({ text, label = "Copy" }: { text: string; label?: string }) {
  const [state, setState] = useState("");
  return (
    <button type="button" className={btnGhost} disabled={!text} onClick={async () => {
      try { await navigator.clipboard.writeText(text); setState("Copied ✓"); }
      catch { setState("Copy failed — select it manually"); }
    }}>{state || label}</button>
  );
}
function KeyValue({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid gap-1 border-b border-slate-900/5 py-2.5 last:border-0 dark:border-white/5 sm:grid-cols-[220px_1fr] sm:gap-4">
      <dt className="text-[12.5px] font-semibold text-slate-500 dark:text-slate-400">{label}</dt>
      <dd className="min-w-0 text-[13.5px]">{children}</dd>
    </div>
  );
}

/* Defensive rendering helpers (backend shapes may vary slightly). */
const req = (path: string, method = "GET", body?: unknown) => apiRequest<Row>(path, method, body);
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
const has = (r: Row, k: string): boolean => {
  const fields = (r.fields ?? {}) as Row;
  return (r[k] ?? fields[k]) !== undefined && (r[k] ?? fields[k]) !== null;
};
const strList = (v: unknown): string[] =>
  Array.isArray(v) ? v.map((x) => {
    if (x && typeof x === "object") {
      const o = x as Row;
      return f(o, "serial") || f(o, "name") || f(o, "id") || f(o, "version") || JSON.stringify(x);
    }
    return String(x);
  }) : [];
const jsonText = (v: unknown): string => {
  try { return JSON.stringify(v, null, 2); } catch { return String(v); }
};
const SENSITIVE_KEY = /secret|password|passwd|token|private|credential|database_url$/i;
/** Render any extra fields the API returned, redacting secret-looking ones. */
function GenericExtras({ row, known }: { row: Row; known: string[] }) {
  const fields = (row.fields && typeof row.fields === "object" ? (row.fields as Row) : {});
  const merged: Row = { ...fields, ...row };
  delete merged.fields;
  const extras = Object.entries(merged).filter(([k]) => !known.includes(k));
  if (extras.length === 0) return null;
  return (
    <>
      {extras.map(([k, v]) => (
        <KeyValue key={k} label={k}>
          {SENSITIVE_KEY.test(k)
            ? <span className="text-slate-500">hidden</span>
            : typeof v === "boolean"
              ? <Badge tone={v ? "green" : "slate"}>{v ? "yes" : "no"}</Badge>
              : Array.isArray(v)
                ? (v.length === 0 ? <span className="text-slate-500">none</span>
                  : <span className="flex flex-wrap gap-1.5">{strList(v).map((x, i) => (
                      <span key={i} className="rounded bg-slate-500/10 px-1.5 py-0.5 font-mono text-[11.5px]">{x}</span>))}</span>)
                : v && typeof v === "object"
                  ? <pre className={preCls}>{jsonText(v)}</pre>
                  : <span className={monoCls}>{String(v)}</span>}
        </KeyValue>
      ))}
    </>
  );
}

type RunFn = (key: string, fn: () => Promise<Row>, ok: string) => Promise<Row | null>;
interface TabProps { demo: boolean; run: RunFn; busy: string; setBusy: (b: string) => void; setMsg: (m: Msg) => void }

export const V9_TABS = ["mtls", "store", "sso", "signing", "versions", "config"] as const;
export function V9Page({ demo, initialTab = "" }: { demo: boolean; initialTab?: string }) {
  const [tab, setTab] = useState<string>(
    (V9_TABS as readonly string[]).includes(initialTab) ? initialTab : "mtls");
  // Deep link / feature tile targeting a tab (e.g. #platform-v9/versions).
  useEffect(() => {
    if ((V9_TABS as readonly string[]).includes(initialTab)) setTab(initialTab);
  }, [initialTab]);
  const selectTab = (id: string) => {
    setTab(id);
    window.history.pushState(null, "", `#platform-v9/${id}`); window.dispatchEvent(new HashChangeEvent("hashchange"));
  };
  const [msg, setMsg] = useState<Msg>(null);
  const [busy, setBusy] = useState("");
  const tabs = [
    ["mtls", "Agent mTLS"], ["store", "Store"], ["sso", "SSO Verify"],
    ["signing", "Plugin Signing"], ["versions", "Versions & Updates"],
    ["config", "Config Export / Import"],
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
  const tabProps: TabProps = { demo, run, busy, setBusy, setMsg };

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-[24px] font-bold tracking-tight">Platform &amp; Security</h1>
        <p className={noteCls}>
          {brand.name} v{currentPanelVersion()} — agent mTLS, the store backend (JSON by default, PostgreSQL optional),
          SSO token verification, plugin publisher signing, version inventory with a
          manual-only update check, and passphrase-encrypted config export/import.
          mTLS is off by default, and private keys are never stored by this page.
        </p>
      </div>
      <div className="flex flex-wrap gap-2">
        {tabs.map(([id, label]) => (
          <button key={id} onClick={() => { selectTab(id); setMsg(null); }}
            className={`rounded-full px-4 py-2 text-[13px] font-semibold ring-1 ${tab === id
              ? "bg-pine-900 text-white ring-pine-900" : "ring-slate-900/10 hover:bg-sand-100 dark:ring-white/15 dark:hover:bg-white/10"}`}>{label}</button>
        ))}
      </div>
      <Banner msg={msg} />
      <div data-section={tab}>
        {tab === "mtls" && <MtlsTab {...tabProps} />}
        {tab === "store" && <StoreTab {...tabProps} />}
        {tab === "sso" && <SsoVerifyTab {...tabProps} />}
        {tab === "signing" && <SigningTab {...tabProps} />}
        {tab === "versions" && <VersionsTab {...tabProps} />}
        {tab === "config" && <ConfigTab {...tabProps} />}
      </div>
    </div>
  );
}

/* ---------- 1. Agent mTLS ---------- */

function MtlsTab({ demo, run, busy }: TabProps) {
  const [status, setStatus] = useState<Row | null>(null);
  const [loadError, setLoadError] = useState("");
  const [serial, setSerial] = useState("");
  const [confirmRevoke, setConfirmRevoke] = useState(false);
  const [confirmRotate, setConfirmRotate] = useState(false);

  const load = useCallback(async () => {
    if (demo) return;
    try {
      setStatus(rowOf(await req("/api/v1/system/mtls")));
      setLoadError("");
    } catch (e) { setLoadError(errText(e)); }
  }, [demo]);
  useEffect(() => { void load(); }, [load]);

  if (demo) return <DemoNote>On a real install this shows whether agent mTLS is enabled (it is off by default), the listener address and CA/server certificate fingerprints, and the revoked-certificate list. An admin can revoke an agent certificate by serial number or rotate the CA, each behind a confirmation dialog.</DemoNote>;

  const enabled = status ? truthy(status, "enabled") : false;
  const revoked = status ? strList(status.revoked_serials) : [];

  async function revoke() {
    const s = serial.trim();
    const r = await run("mtls-revoke",
      () => req("/api/v1/system/mtls", "POST", { action: "revoke", serial: s }),
      `Certificate serial ${s} revoked.`);
    setConfirmRevoke(false);
    if (r) { setSerial(""); void load(); }
  }
  async function rotate() {
    const r = await run("mtls-rotate",
      () => req("/api/v1/system/mtls", "POST", { action: "rotate" }),
      "mTLS CA rotated.");
    setConfirmRotate(false);
    if (r) void load();
  }

  return (
    <div className="space-y-5">
      <Warn>
        <strong>mTLS is off by default.</strong> It is enabled in the panel&apos;s server
        configuration (and agents must be enrolled with certificates) — this page only
        reports status and offers revoke/rotate. While it is off, agent traffic relies
        on the existing enrollment-token authentication, so keep that token secret.
      </Warn>

      <section className={`${card} space-y-3 p-6`}>
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="text-[15px] font-bold">Agent mTLS status</h2>
          {status && (enabled ? <Badge tone="green">● enabled</Badge> : <Badge tone="amber">disabled (default)</Badge>)}
          <button className={`${btnGhost} ml-auto`} onClick={() => void load()}>Refresh</button>
        </div>
        {loadError
          ? <LoadError what="mTLS status" error={loadError} onRetry={() => void load()} />
          : !status
            ? <p className={noteCls}>Loading…</p>
            : (
              <dl>
                <KeyValue label="Listener address">{f(status, "addr") ? <span className={monoCls}>{f(status, "addr")}</span> : <span className="text-slate-500">not reported</span>}</KeyValue>
                <KeyValue label="CA fingerprint">
                  {f(status, "ca_fingerprint")
                    ? <span className="flex flex-wrap items-center gap-2"><span className={monoCls}>{f(status, "ca_fingerprint")}</span><CopyButton text={f(status, "ca_fingerprint")} /></span>
                    : <span className="text-slate-500">not reported — no CA yet, or mTLS is off</span>}
                </KeyValue>
                <KeyValue label="Server fingerprint">
                  {f(status, "server_fingerprint")
                    ? <span className="flex flex-wrap items-center gap-2"><span className={monoCls}>{f(status, "server_fingerprint")}</span><CopyButton text={f(status, "server_fingerprint")} /></span>
                    : <span className="text-slate-500">not reported</span>}
                </KeyValue>
                <KeyValue label="Revoked serials">
                  {revoked.length === 0
                    ? <span className="text-slate-500">none revoked</span>
                    : <span className="flex flex-wrap gap-1.5">{revoked.map((s) => (
                        <span key={s} className="rounded bg-red-500/10 px-1.5 py-0.5 font-mono text-[11.5px] text-red-700 ring-1 ring-red-600/25 dark:text-red-300">{s}</span>))}</span>}
                </KeyValue>
                <GenericExtras row={status} known={["enabled", "addr", "ca_fingerprint", "server_fingerprint", "revoked_serials", "note"]} />
              </dl>
            )}
        {status && f(status, "note") && <p className={noteCls}>{f(status, "note")}</p>}
      </section>

      <div className="grid gap-5 lg:grid-cols-2">
        <form className={`${card} space-y-4 p-6`} onSubmit={(e) => { e.preventDefault(); if (serial.trim()) setConfirmRevoke(true); }}>
          <h2 className="text-[15px] font-bold">Revoke an agent certificate</h2>
          <p className={noteCls}>
            Revoking a serial number blocks that agent certificate from connecting over
            mTLS. Use it when a server is decommissioned or its key may have leaked.
            The agent will need a newly issued certificate to reconnect.
            {!enabled && " mTLS is currently disabled, so the panel may reject this until it is enabled."}
          </p>
          <div><label className={labelCls}>Certificate serial</label>
            <input className={`${inputCls} font-mono`} value={serial} required placeholder="e.g. 3f9a…"
              onChange={(e) => setSerial(e.target.value)} /></div>
          <button className={btnDanger} disabled={!serial.trim() || busy === "mtls-revoke"}>
            {busy === "mtls-revoke" ? "Revoking…" : "Revoke certificate…"}</button>
        </form>

        <section className={`${card} space-y-4 p-6`}>
          <h2 className="text-[15px] font-bold">Rotate the mTLS CA</h2>
          <p className={noteCls}>
            Rotation replaces the certificate authority. Existing agent certificates
            issued by the old CA may stop being trusted, so agents may need to be
            re-enrolled with new certificates. Plan a maintenance window and make sure
            you still have another way into each server (SSH/console) before rotating.
          </p>
          <button className={btnDanger} disabled={busy === "mtls-rotate"} onClick={() => setConfirmRotate(true)}>
            {busy === "mtls-rotate" ? "Rotating…" : "Rotate CA…"}</button>
        </section>
      </div>

      {confirmRevoke && (
        <ConfirmModal title="Revoke this certificate?" confirmLabel="Revoke certificate"
          busy={busy === "mtls-revoke"} onCancel={() => setConfirmRevoke(false)} onConfirm={() => void revoke()}
          body={<>
            <p>The agent certificate with serial <span className={monoCls}>{serial.trim()}</span> will
            be added to the revocation list and refused over mTLS.</p>
            <p>If this serial belongs to a live server, that agent will disconnect until it is
            issued a new certificate. This cannot be undone from this page.</p>
          </>} />
      )}
      {confirmRotate && (
        <ConfirmModal title="Rotate the mTLS CA?" confirmLabel="Rotate CA"
          busy={busy === "mtls-rotate"} onCancel={() => setConfirmRotate(false)} onConfirm={() => void rotate()}
          body={<>
            <p><strong>This is disruptive.</strong> A new CA will be generated. Agent certificates
            signed by the current CA may no longer be trusted, and affected agents may need
            re-enrollment before they can reconnect.</p>
            <p>Only continue if you have alternative access (SSH/console) to every enrolled
            server and a maintenance window. Fingerprints above will change.</p>
            {!enabled && <p>mTLS is currently disabled — the panel may reject rotation until it is enabled in server configuration.</p>}
          </>} />
      )}
    </div>
  );
}

/* ---------- 2. Store backend ---------- */

function StoreTab({ demo }: TabProps) {
  const [store, setStore] = useState<Row | null>(null);
  const [loadError, setLoadError] = useState("");

  const load = useCallback(async () => {
    if (demo) return;
    try {
      setStore(rowOf(await req("/api/v1/system/store")));
      setLoadError("");
    } catch (e) { setLoadError(errText(e)); }
  }, [demo]);
  useEffect(() => { void load(); }, [load]);

  if (demo) return <DemoNote>On a real install this shows which store backend the panel is using — the default JSON file store, or optional PostgreSQL — whether a database URL is configured (the URL itself is never shown), and which migrations have been applied.</DemoNote>;

  const backend = store ? f(store, "backend") : "";
  const migrations = store ? strList(store.migrations_applied) : [];
  const urlConfigured = store ? truthy(store, "database_url_configured") : false;

  return (
    <div className="space-y-5">
      <Warn>
        <strong>PostgreSQL is optional.</strong> The JSON file store is the default and is
        fine for a single-server install. Switching backends is a server-side
        configuration and migration step (with a backup first) — it is not done from
        this page, and the database URL/credentials are never displayed here.
      </Warn>
      <section className={`${card} space-y-3 p-6`}>
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="text-[15px] font-bold">Store backend</h2>
          {backend && <Badge tone={backend.toLowerCase().includes("postgres") ? "teal" : "slate"}>{backend}</Badge>}
          <button className={`${btnGhost} ml-auto`} onClick={() => void load()}>Refresh</button>
        </div>
        {loadError
          ? <LoadError what="Store status" error={loadError} onRetry={() => void load()} />
          : !store
            ? <p className={noteCls}>Loading…</p>
            : (
              <dl>
                <KeyValue label="Backend">
                  {backend
                    ? <span className="flex flex-wrap items-center gap-2"><span className="font-semibold">{backend}</span>
                        <span className={noteCls}>{backend.toLowerCase().includes("postgres")
                          ? "PostgreSQL store is active." : "File-based store (the default)."}</span></span>
                    : <span className="text-slate-500">not reported</span>}
                </KeyValue>
                <KeyValue label="Database URL configured">
                  {has(store, "database_url_configured")
                    ? (urlConfigured ? <Badge tone="green">configured (hidden)</Badge> : <Badge tone="amber">not configured</Badge>)
                    : <span className="text-slate-500">not reported</span>}
                </KeyValue>
                <KeyValue label="Migrations applied">
                  {migrations.length === 0
                    ? <span className="text-slate-500">none reported</span>
                    : <span className="flex flex-wrap gap-1.5">{migrations.map((m) => (
                        <span key={m} className="rounded bg-slate-500/10 px-1.5 py-0.5 font-mono text-[11.5px]">{m}</span>))}</span>}
                </KeyValue>
                <GenericExtras row={store} known={["backend", "database_url_configured", "migrations_applied", "note"]} />
              </dl>
            )}
        {store && f(store, "note") && <p className={noteCls}>{f(store, "note")}</p>}
      </section>
    </div>
  );
}

/* ---------- 3. SSO ID-token verification tester ---------- */

function SsoVerifyTab({ demo, busy, setBusy, setMsg }: TabProps) {
  const [settings, setSettings] = useState<Row | null>(null);
  const [loadError, setLoadError] = useState("");
  const [token, setToken] = useState("");
  const [result, setResult] = useState<{ valid: boolean; claims?: unknown; error?: string } | null>(null);

  const load = useCallback(async () => {
    if (demo) return;
    try {
      setSettings(rowOf(await req("/api/v1/sso/settings")));
      setLoadError("");
    } catch (e) { setLoadError(errText(e)); }
  }, [demo]);
  useEffect(() => { void load(); }, [load]);

  if (demo) return <DemoNote>On a real install this shows the saved SSO (OIDC) settings summary and lets an admin paste an ID token to verify it against the issuer&apos;s JWKS — checking the signature, issuer, audience and expiry — and inspect the returned claims before relying on SSO sign-in.</DemoNote>;

  async function verify(e: FormEvent) {
    e.preventDefault();
    const idToken = token.trim();
    if (!idToken) return;
    setBusy("sso-verify"); setMsg(null); setResult(null);
    try {
      const d = rowOf(await req("/api/v1/sso/verify-id-token", "POST", { id_token: idToken }));
      setResult({
        valid: truthy(d, "valid"),
        claims: d.claims,
        error: f(d, "error") || undefined,
      });
    } catch (err) {
      setResult({ valid: false, error: errText(err) });
    } finally { setBusy(""); }
  }

  return (
    <div className="space-y-5">
      <section className={`${card} space-y-3 p-6`}>
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="text-[15px] font-bold">SSO settings summary</h2>
          {settings && (truthy(settings, "enabled") ? <Badge tone="green">enabled</Badge> : <Badge>disabled</Badge>)}
          <button className={`${btnGhost} ml-auto`} onClick={() => void load()}>Refresh</button>
        </div>
        <p className={noteCls}>Read-only here — edit SSO settings on the Platform page (Roles &amp; SSO). The client secret is never shown.</p>
        {loadError
          ? <LoadError what="SSO settings" error={loadError} onRetry={() => void load()} />
          : !settings
            ? <p className={noteCls}>Loading…</p>
            : (
              <dl>
                <KeyValue label="Issuer">{f(settings, "issuer") ? <span className={monoCls}>{f(settings, "issuer")}</span> : <span className="text-slate-500">not set</span>}</KeyValue>
                <KeyValue label="Client ID">{f(settings, "client_id") ? <span className={monoCls}>{f(settings, "client_id")}</span> : <span className="text-slate-500">not set</span>}</KeyValue>
                <KeyValue label="Redirect URI">{f(settings, "redirect_uri") ? <span className={monoCls}>{f(settings, "redirect_uri")}</span> : <span className="text-slate-500">not set</span>}</KeyValue>
                <KeyValue label="Allowed email domain">{f(settings, "allowed_domain") || <span className="text-slate-500">any</span>}</KeyValue>
                <GenericExtras row={settings} known={["enabled", "issuer", "client_id", "redirect_uri", "allowed_domain"]} />
              </dl>
            )}
      </section>

      <form onSubmit={verify} className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Verify an ID token (JWKS)</h2>
        <p className={noteCls}>
          Paste an OIDC ID token (JWT) issued by your provider. The panel verifies it
          against the issuer&apos;s JWKS — signature, issuer, audience and expiry — and
          returns the claims. The token is sent to your panel server for this check
          only and is not stored by this page; still, only paste tokens you own, and
          remember they expire quickly. A valid result here proves verification works,
          not that the whole sign-in flow is configured end to end.
        </p>
        <div><label className={labelCls}>ID token</label>
          <textarea className={`${inputCls} font-mono text-[12px]`} rows={4} required value={token}
            placeholder="eyJhbGciOi…" autoComplete="off" spellCheck={false}
            onChange={(e) => setToken(e.target.value)} /></div>
        <div className="flex flex-wrap gap-2">
          <button className={btnPrimary} disabled={busy === "sso-verify" || !token.trim()}>
            {busy === "sso-verify" ? "Verifying…" : "Verify token"}</button>
          <button type="button" className={btnGhost} disabled={!token}
            onClick={() => { setToken(""); setResult(null); }}>Clear token</button>
        </div>
        {result && (
          <div className="space-y-3 border-t border-slate-900/5 pt-4 dark:border-white/10">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[13.5px] font-bold">Result</span>
              {result.valid ? <Badge tone="green">✓ valid</Badge> : <Badge tone="red">✕ invalid</Badge>}
            </div>
            {result.error && <p className="rounded-xl bg-red-500/[.06] px-4 py-3 text-[13.5px] text-red-700 ring-1 ring-red-600/25 dark:text-red-300">{result.error}</p>}
            {result.claims !== undefined && result.claims !== null && (
              <div><p className={labelCls}>Claims</p><pre className={preCls}>{jsonText(result.claims)}</pre></div>)}
            {!result.valid && !result.error && (
              <p className={noteCls}>The panel reported the token as invalid without a specific reason. Check the issuer/client settings above and that the token has not expired.</p>)}
          </div>
        )}
      </form>
    </div>
  );
}

/* ---------- 4. Plugin signing ---------- */

function SigningTab({ demo, run, busy }: TabProps) {
  const [publishers, setPublishers] = useState<Row[]>([]);
  const [publishersError, setPublishersError] = useState("");
  const [requireSigned, setRequireSigned] = useState<boolean | null>(null);
  const [settingsError, setSettingsError] = useState("");
  const [form, setForm] = useState({ name: "", public_key: "" });
  const [deleteFor, setDeleteFor] = useState<Row | null>(null);
  const [confirmRequire, setConfirmRequire] = useState(false);
  const [keypair, setKeypair] = useState<{ public_key: string; private_key: string; warning: string } | null>(null);
  const [signForm, setSignForm] = useState({ manifest: "", private_key: "" });
  const [signature, setSignature] = useState("");

  const load = useCallback(async () => {
    if (demo) return;
    const [pubs, settings] = await Promise.allSettled([
      req("/api/v1/plugins/publishers"),
      req("/api/v1/plugins/signing-settings"),
    ]);
    if (pubs.status === "fulfilled") { setPublishers(listOf(pubs.value)); setPublishersError(""); }
    else setPublishersError(errText(pubs.reason));
    if (settings.status === "fulfilled") {
      setRequireSigned(truthy(rowOf(settings.value), "require_signed"));
      setSettingsError("");
    } else setSettingsError(errText(settings.reason));
  }, [demo]);
  useEffect(() => { void load(); }, [load]);

  if (demo) return <DemoNote>On a real install this manages trusted plugin publishers (name + public key), the “require signed plugins” switch, one-time keypair generation, and a manifest-signing tool. Private keys are shown once and never stored by the panel or this page.</DemoNote>;

  async function saveRequireSigned(next: boolean) {
    const r = await run("signing-settings",
      () => req("/api/v1/plugins/signing-settings", "POST", { require_signed: next }),
      next ? "Signed plugins are now required." : "Signed plugins are no longer required.");
    setConfirmRequire(false);
    if (r) void load();
  }
  function toggleRequireSigned(next: boolean) {
    if (next && publishers.length === 0) { setConfirmRequire(true); return; }
    void saveRequireSigned(next);
  }
  async function addPublisher(e: FormEvent) {
    e.preventDefault();
    const r = await run("publisher-add",
      () => req("/api/v1/plugins/publishers", "POST", {
        name: form.name.trim(), public_key: form.public_key.trim(),
      }),
      `Publisher “${form.name.trim()}” added.`);
    if (r) { setForm({ name: "", public_key: "" }); void load(); }
  }
  async function deletePublisher() {
    if (!deleteFor) return;
    const id = f(deleteFor, "id");
    const name = f(deleteFor, "name");
    const r = await run("publisher-delete",
      () => req(`/api/v1/plugins/publishers/${encodeURIComponent(name || id)}`, "DELETE"),
      `Publisher “${name}” removed.`);
    setDeleteFor(null);
    if (r) void load();
  }
  async function generateKeypair() {
    const r = await run("keypair", () => req("/api/v1/plugins/publishers/keypair", "POST", {}),
      "Keypair generated — save the private key now, it is shown only once.");
    if (r) {
      const d = rowOf(r);
      setKeypair({
        public_key: f(d, "public_key"),
        private_key: f(d, "private_key"),
        warning: f(d, "warning"),
      });
    }
  }
  async function signManifest(e: FormEvent) {
    e.preventDefault();
    let manifest: unknown = signForm.manifest.trim();
    try { manifest = JSON.parse(signForm.manifest); } catch { /* send raw text manifest */ }
    const r = await run("sign",
      () => req("/api/v1/plugins/sign", "POST", { manifest, private_key: signForm.private_key.trim() }),
      "Manifest signed.");
    if (r) setSignature(f(rowOf(r), "signature") || jsonText(r.data ?? r));
  }

  return (
    <div className="space-y-5">
      <Warn>
        <strong>Private keys are never stored</strong> — not by this page, and a generated
        keypair&apos;s private key is shown once only. Anyone holding a publisher private
        key can sign plugins as that publisher, so store it offline like a password.
        The sign tool below sends the key to your panel for that one operation; only use
        it over HTTPS on a panel you trust.
      </Warn>

      <section className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Signing policy</h2>
        {settingsError
          ? <LoadError what="Signing settings" error={settingsError} onRetry={() => void load()} />
          : (
            <>
              <label className={checkCls}>
                <input type="checkbox" className="mt-0.5 h-4 w-4" disabled={requireSigned === null || busy === "signing-settings"}
                  checked={requireSigned === true}
                  onChange={(e) => toggleRequireSigned(e.target.checked)} />
                <span><strong>Require signed plugins</strong> — only install plugins whose
                manifest signature verifies against a trusted publisher below.</span>
              </label>
              <p className={noteCls}>
                {requireSigned === null ? "Loading current setting…"
                  : requireSigned
                    ? "Unsigned or untrusted plugins will be refused. Make sure at least one publisher you trust is listed below."
                    : "Unsigned plugins can be installed. That is convenient for development, but anyone who can upload a plugin can run its code — turn this on for production."}
              </p>
            </>
          )}
      </section>

      <section className={`${card} overflow-x-auto`}>
        <div className="flex flex-wrap items-center gap-3 px-5 py-4">
          <div>
            <h2 className="text-[15px] font-bold">Trusted publishers</h2>
            <p className={noteCls}>Public keys whose plugin signatures this panel trusts. Removing a publisher stops trusting its future signatures; already-installed plugins are not removed.</p>
          </div>
          <button className={`${btnGhost} ml-auto`} onClick={() => void load()}>Refresh</button>
        </div>
        {publishersError
          ? <div className="px-5 pb-5"><LoadError what="Publishers" error={publishersError} onRetry={() => void load()} /></div>
          : (
            <table className="w-full min-w-[680px] text-left text-[13.5px]">{tableHead(["Publisher", "Public key", ""])}
              <tbody>{publishers.length === 0
                ? emptyRow(3, "No trusted publishers yet — add one below, or generate a keypair and add its public key.")
                : publishers.map((p, i) => {
                  const key = f(p, "public_key");
                  return (
                    <tr key={f(p, "id") || f(p, "name") || String(i)} className="border-b border-slate-900/5 dark:border-white/5">
                      <td className={tdCls}>
                        <span className="font-semibold">{f(p, "name") || "—"}</span>
                        {(f(p, "fingerprint") || f(p, "id")) && (
                          <span className="block font-mono text-[11.5px] text-slate-500">{f(p, "fingerprint") || f(p, "id")}</span>)}
                        {f(p, "created_at") && <span className="block text-[11.5px] text-slate-500">added {f(p, "created_at")}</span>}
                      </td>
                      <td className={tdCls}>
                        <span className="flex max-w-[420px] items-start gap-2">
                          <span className={`${monoCls} line-clamp-2`}>{key || "—"}</span>
                          {key && <CopyButton text={key} />}
                        </span>
                      </td>
                      <td className={tdCls}>
                        <button className={btnDanger} disabled={busy === "publisher-delete"}
                          onClick={() => setDeleteFor(p)}>Remove</button>
                      </td>
                    </tr>);
                })}</tbody></table>
          )}
        <form onSubmit={addPublisher} className="space-y-4 border-t border-slate-900/5 p-5 dark:border-white/10">
          <h3 className="text-[14px] font-bold">Add publisher</h3>
          <div className="grid gap-4 sm:grid-cols-[1fr_2fr]">
            <div><label className={labelCls}>Publisher name</label>
              <input className={inputCls} required value={form.name} placeholder="acme-plugins"
                onChange={(e) => setForm({ ...form, name: e.target.value })} /></div>
            <div><label className={labelCls}>Public key</label>
              <textarea className={`${inputCls} font-mono text-[12px]`} rows={3} required value={form.public_key}
                placeholder="Paste the publisher public key" spellCheck={false}
                onChange={(e) => setForm({ ...form, public_key: e.target.value })} /></div>
          </div>
          <p className={noteCls}>Only add a public key you obtained from the publisher through a channel you trust — whoever holds the matching private key can sign plugins this panel will accept.</p>
          <button className={btnPrimary} disabled={busy === "publisher-add" || !form.name.trim() || !form.public_key.trim()}>
            {busy === "publisher-add" ? "Adding…" : "Add publisher"}</button>
        </form>
      </section>

      <section className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Generate a publisher keypair</h2>
        <p className={noteCls}>
          Creates a fresh keypair for signing your own plugins. Add the public key as a
          trusted publisher above; keep the private key offline. It is shown once —
          if you lose it, generate a new pair and update the publisher entry.
        </p>
        <button className={btnPrimary} disabled={busy === "keypair"} onClick={() => void generateKeypair()}>
          {busy === "keypair" ? "Generating…" : "Generate keypair"}</button>
        {keypair && (
          <div className="space-y-4 rounded-xl bg-amber-500/10 p-4 ring-1 ring-amber-600/30">
            <p className="text-[13.5px] font-bold text-amber-800 dark:text-amber-200">
              ⚠ Save the private key now — it is shown only once and is not stored anywhere.
            </p>
            {keypair.warning && <p className={noteCls}>{keypair.warning}</p>}
            <div>
              <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                <span className="text-[13px] font-semibold">Public key (add as trusted publisher)</span>
                <CopyButton text={keypair.public_key} label="Copy public key" />
              </div>
              <pre className={preCls}>{keypair.public_key || "(not returned)"}</pre>
            </div>
            <div>
              <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                <span className="text-[13px] font-semibold">Private key (secret — shown once)</span>
                <CopyButton text={keypair.private_key} label="Copy private key" />
              </div>
              <pre className={preCls}>{keypair.private_key || "(not returned)"}</pre>
            </div>
            <div className="flex flex-wrap gap-2">
              <button className={btnGhost} disabled={!keypair.public_key}
                onClick={() => setForm({ ...form, public_key: keypair.public_key })}>
                Fill “Add publisher” with this public key</button>
              <button className={btnGhost} disabled={!keypair.private_key}
                onClick={() => setSignForm({ ...signForm, private_key: keypair.private_key })}>
                Use private key in sign form below</button>
              <button className={btnDanger} onClick={() => setKeypair(null)}>
                I have saved it — hide keypair</button>
            </div>
          </div>
        )}
      </section>

      <form onSubmit={signManifest} className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Sign a plugin manifest</h2>
        <p className={noteCls}>
          Paste the signing fields as JSON — name, version, author (your trusted
          publisher name) and checksum and the publisher private key. The signature is returned
          for you to ship with the plugin. The key is used for this request only and is
          not stored by this page — clear it when you are done.
        </p>
        <div><label className={labelCls}>Manifest</label>
          <textarea className={`${inputCls} font-mono text-[12px]`} rows={6} required value={signForm.manifest}
            placeholder={'{\n  "name": "my-plugin",\n  "version": "1.0.0",\n  "author": "publisher-name (must match a trusted publisher)",\n  "checksum": "sha256-of-plugin-zip"\n}'} spellCheck={false}
            onChange={(e) => setSignForm({ ...signForm, manifest: e.target.value })} /></div>
        <div><label className={labelCls}>Private key</label>
          <textarea className={`${inputCls} font-mono text-[12px]`} rows={3} required value={signForm.private_key}
            placeholder="Paste publisher private key" autoComplete="off" spellCheck={false}
            onChange={(e) => setSignForm({ ...signForm, private_key: e.target.value })} /></div>
        <div className="flex flex-wrap gap-2">
          <button className={btnPrimary} disabled={busy === "sign" || !signForm.manifest.trim() || !signForm.private_key.trim()}>
            {busy === "sign" ? "Signing…" : "Sign manifest"}</button>
          <button type="button" className={btnGhost} disabled={!signForm.private_key && !signature}
            onClick={() => { setSignForm({ ...signForm, private_key: "" }); setSignature(""); }}>Clear key &amp; signature</button>
        </div>
        {signature && (
          <div>
            <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
              <span className="text-[13px] font-semibold">Signature</span>
              <CopyButton text={signature} label="Copy signature" />
            </div>
            <pre className={preCls}>{signature}</pre>
          </div>
        )}
      </form>

      {deleteFor && (
        <ConfirmModal title={`Remove publisher “${f(deleteFor, "name")}”?`} confirmLabel="Remove publisher"
          busy={busy === "publisher-delete"} onCancel={() => setDeleteFor(null)} onConfirm={() => void deletePublisher()}
          body={<>
            <p>This panel will stop trusting plugin signatures from this publisher.</p>
            <p>Already-installed plugins stay installed. If “require signed plugins” is on,
            new installs signed by this publisher will be refused.</p>
          </>} />
      )}
      {confirmRequire && (
        <ConfirmModal title="Require signed plugins with no publishers?" confirmLabel="Require signed anyway"
          busy={busy === "signing-settings"} onCancel={() => setConfirmRequire(false)}
          onConfirm={() => void saveRequireSigned(true)}
          body={<>
            <p>There are currently <strong>no trusted publishers</strong>, so turning this on
            will refuse every plugin install until you add one.</p>
            <p>Add a publisher first unless you deliberately want installs locked down.</p>
          </>} />
      )}
    </div>
  );
}

/* ---------- 5. Versions & manual update check ---------- */

function VersionsTab({ demo, run, busy }: TabProps) {
  const [versions, setVersions] = useState<Row | null>(null);
  const [loadError, setLoadError] = useState("");
  const [filter, setFilter] = useState("");
  const [update, setUpdate] = useState<Row | null>(null);
  const [updateError, setUpdateError] = useState("");

  const load = useCallback(async () => {
    if (demo) return;
    try {
      setVersions(rowOf(await req("/api/v1/system/versions")));
      setLoadError("");
    } catch (e) { setLoadError(errText(e)); }
  }, [demo]);
  useEffect(() => { void load(); }, [load]);

  if (demo) return <DemoNote>On a real install this lists the panel, Go and OS versions plus every bundled dependency version, and offers a manual update check. The check only runs when you press the button — this page never checks automatically.</DemoNote>;

  // v1.2.4: the API reports panel_version / go_version (older builds
  // used panel / go). Read both, and always fall back to the single
  // brand.version constant so Panel never shows "not reported".
  const panelVersion = normalizePanelVersion(
    versions ? (f(versions, "panel_version") || f(versions, "panel")) : "");
  const goVersion = versions ? (f(versions, "go_version") || f(versions, "go")) : "";
  const deps: Row[] = versions && Array.isArray(versions.dependencies)
    ? (versions.dependencies as Row[]) : [];
  const shownDeps = deps.filter((d) =>
    `${f(d, "path")} ${f(d, "version")}`.toLowerCase().includes(filter.trim().toLowerCase()));

  async function checkForUpdates() {
    setUpdateError("");
    const r = await run("update-check", () => req("/api/v1/system/update-check"),
      "Update check finished.");
    if (r) setUpdate(rowOf(r));
    else setUpdateError("The update check failed — see the message above. No update source may be configured on this panel.");
  }

  return (
    <div className="space-y-5">
      <section className={`${card} space-y-3 p-6`}>
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="text-[15px] font-bold">Versions</h2>
          <Badge tone="teal">{brand.name} v{panelVersion}</Badge>
          <button className={`${btnGhost} ml-auto`} onClick={() => void load()}>Refresh</button>
        </div>
        {loadError
          ? <LoadError what="Version information" error={loadError} onRetry={() => void load()} />
          : !versions
            ? <p className={noteCls}>Loading…</p>
            : (
              <dl>
                <KeyValue label="Panel">v{panelVersion}</KeyValue>
                <KeyValue label="Go">{goVersion || <span className="text-slate-500">not reported</span>}</KeyValue>
                <KeyValue label="Operating system">{[f(versions, "os"), f(versions, "arch")].filter(Boolean).join(" / ") || <span className="text-slate-500">not reported</span>}</KeyValue>
                <GenericExtras row={versions} known={["panel", "panel_version", "go", "go_version", "os", "arch", "dependencies", "app_name"]} />
              </dl>
            )}
      </section>

      <section className={`${card} overflow-x-auto`}>
        <div className="flex flex-wrap items-end gap-3 px-5 py-4">
          <div>
            <h2 className="text-[15px] font-bold">Dependencies</h2>
            <p className={noteCls}>{deps.length} reported by the panel binary. Useful when checking whether a known-vulnerable library version is bundled.</p>
          </div>
          <div className="ml-auto min-w-[200px]">
            <label className={labelCls}>Filter</label>
            <input className={inputCls} value={filter} placeholder="Search path or version…"
              onChange={(e) => setFilter(e.target.value)} />
          </div>
        </div>
        <table className="w-full min-w-[560px] text-left text-[13.5px]">{tableHead(["Dependency", "Version"])}
          <tbody>{shownDeps.length === 0
            ? emptyRow(2, loadError ? "Dependencies unavailable — see the error above."
              : deps.length === 0 ? "No dependencies reported by the API."
              : "No dependencies match the filter.")
            : shownDeps.map((d, i) => (
              <tr key={`${f(d, "path")}-${i}`} className="border-b border-slate-900/5 dark:border-white/5">
                <td className={`${tdCls} font-mono text-[12.5px]`}>{f(d, "path") || f(d, "name") || "—"}</td>
                <td className={`${tdCls} font-mono text-[12.5px]`}>{f(d, "version") || "—"}</td>
              </tr>))}</tbody></table>
      </section>

      <section className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Update check</h2>
        <p className={noteCls}>
          Manual only: this page never checks for updates automatically and nothing is
          downloaded or installed from here. Pressing the button asks the panel to check
          its configured update source once. If no update source is configured, the
          panel will say so instead of guessing.
        </p>
        <button className={btnPrimary} disabled={busy === "update-check"} onClick={() => void checkForUpdates()}>
          {busy === "update-check" ? "Checking…" : "Check for updates"}</button>
        {updateError && <Warn>{updateError}</Warn>}
        {update && (
          <div className="space-y-3 border-t border-slate-900/5 pt-4 dark:border-white/10">
            <div className="flex flex-wrap items-center gap-2">
              {truthy(update, "configured")
                ? <Badge tone="green">update source configured</Badge>
                : <Badge tone="amber">no update source configured</Badge>}
              {has(update, "update_available") && (truthy(update, "update_available")
                ? <Badge tone="amber">update available</Badge>
                : <Badge tone="green">up to date</Badge>)}
            </div>
            <dl>
              <KeyValue label="Current version">v{normalizePanelVersion(f(update, "current_version") || f(update, "current"))}</KeyValue>
              <KeyValue label="Latest version">{(f(update, "latest_version") || f(update, "latest"))
                ? `v${(f(update, "latest_version") || f(update, "latest")).replace(/^v/i, "")}`
                : <span className="text-slate-500">not reported</span>}</KeyValue>
              <GenericExtras row={update} known={["configured", "current", "current_version", "latest", "latest_version", "update_available", "note"]} />
            </dl>
            {f(update, "note") && <p className={noteCls}>{f(update, "note")}</p>}
            {truthy(update, "update_available") && (
              <p className={noteCls}>Back up the panel (config export below, plus your store) before upgrading, and follow the release notes for the new version — upgrading is a server-side step, not done from this page.</p>)}
          </div>
        )}
      </section>
    </div>
  );
}

/* ---------- 6. Config export / import ---------- */

function ConfigTab({ demo, run, busy, setBusy, setMsg }: TabProps) {
  const [exportPass, setExportPass] = useState("");
  const [exportPass2, setExportPass2] = useState("");
  const [importPass, setImportPass] = useState("");
  const [payload, setPayload] = useState("");
  const [payloadName, setPayloadName] = useState("");
  const [confirmImport, setConfirmImport] = useState(false);
  const [importResult, setImportResult] = useState("");

  if (demo) return <DemoNote>On a real install an admin can download the panel configuration as a passphrase-encrypted file, and import such a file back (for example when moving to a new server). The passphrase is never stored, and a lost passphrase cannot be recovered.</DemoNote>;

  async function exportConfig(e: FormEvent) {
    e.preventDefault();
    if (!exportPass) return;
    if (exportPass !== exportPass2) {
      setMsg({ kind: "err", text: "Export passphrases do not match." });
      return;
    }
    setBusy("config-export"); setMsg(null);
    try {
      const { blob, filename } = await apiDownload("/api/v1/system/config/export", {
        "X-Export-Passphrase": exportPass,
      });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = filename || "lirapanel-config-export.enc";
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      setExportPass(""); setExportPass2("");
      setMsg({ kind: "ok", text: "Encrypted config export downloaded. Store the file and its passphrase separately — anyone with both can read your configuration." });
    } catch (err) {
      setMsg({ kind: "err", text: errText(err) });
    } finally { setBusy(""); }
  }

  async function onImportFile(file: File | undefined) {
    if (!file) return;
    try {
      setPayload(await file.text());
      setPayloadName(`${file.name} (${file.size.toLocaleString()} bytes)`);
      setImportResult("");
      setMsg(null);
    } catch {
      setMsg({ kind: "err", text: "Could not read that file in the browser. Try pasting the export contents instead." });
    }
  }

  async function importConfig() {
    let envelope: unknown;
    try { envelope = JSON.parse(payload.trim()); } catch {
      setMsg({ kind: "err", text: "Import payload is not valid JSON — paste the full exported file contents." });
      setConfirmImport(false);
      return;
    }
    const r = await run("config-import",
      () => apiRequest("/api/v1/system/config/import", "POST", envelope,
        { "X-Export-Passphrase": importPass }),
      "Configuration imported.");
    setConfirmImport(false);
    if (r) {
      setImportResult(jsonText(r.data ?? r));
      setImportPass(""); setPayload(""); setPayloadName("");
    }
  }

  return (
    <div className="space-y-5">
      <Warn>
        An export contains sensitive panel configuration, encrypted with your
        passphrase. <strong>Anyone with the file and the passphrase can read it</strong>,
        and if you lose the passphrase the export cannot be recovered. Use a long,
        unique passphrase and store it separately from the file.
      </Warn>

      <form onSubmit={exportConfig} className={`${card} space-y-4 p-6`}>
        <h2 className="text-[15px] font-bold">Export configuration</h2>
        <p className={noteCls}>
          Downloads an encrypted export of the panel configuration. The passphrase is
          sent to your panel in a request header for this download only and is not
          stored by this page.
        </p>
        <div className="grid gap-4 sm:grid-cols-2">
          <div><label className={labelCls}>Export passphrase</label>
            <input className={inputCls} type="password" required autoComplete="new-password"
              value={exportPass} placeholder="Long, unique passphrase"
              onChange={(e) => setExportPass(e.target.value)} /></div>
          <div><label className={labelCls}>Repeat passphrase</label>
            <input className={inputCls} type="password" required autoComplete="new-password"
              value={exportPass2} placeholder="Repeat it exactly"
              onChange={(e) => setExportPass2(e.target.value)} /></div>
        </div>
        {exportPass && exportPass2 && exportPass !== exportPass2 && (
          <p className="text-[13px] font-medium text-red-700 dark:text-red-300">Passphrases do not match.</p>)}
        <button className={btnPrimary} disabled={busy === "config-export" || !exportPass || exportPass !== exportPass2}>
          {busy === "config-export" ? "Exporting…" : "Download encrypted export"}</button>
      </form>

      <form className={`${card} space-y-4 p-6`}
        onSubmit={(e) => { e.preventDefault(); if (payload.trim() && importPass) setConfirmImport(true); }}>
        <h2 className="text-[15px] font-bold">Import configuration</h2>
        <p className={noteCls}>
          Choose a previously exported file (read in your browser and sent as text), or
          paste its contents. Importing overwrites the current panel configuration —
          export a backup of the current config first. You may need to sign in again
          afterwards.
        </p>
        <div><label className={labelCls}>Export file</label>
          <input className={inputCls} type="file"
            onChange={(e) => void onImportFile(e.target.files?.[0])} />
          {payloadName && <p className={`${noteCls} mt-1.5`}>Loaded: {payloadName}</p>}</div>
        <div><label className={labelCls}>…or paste export contents</label>
          <textarea className={`${inputCls} font-mono text-[12px]`} rows={4} value={payload}
            placeholder="Paste the encrypted export payload" spellCheck={false}
            onChange={(e) => { setPayload(e.target.value); setPayloadName(""); }} />
          {payload && <p className={`${noteCls} mt-1.5`}>{payload.trim().length.toLocaleString()} characters ready to import.</p>}</div>
        <div className="max-w-[420px]"><label className={labelCls}>Export passphrase</label>
          <input className={inputCls} type="password" required autoComplete="off"
            value={importPass} placeholder="Passphrase used for this export"
            onChange={(e) => setImportPass(e.target.value)} /></div>
        <button className={btnDanger} disabled={busy === "config-import" || !payload.trim() || !importPass}>
          {busy === "config-import" ? "Importing…" : "Import configuration…"}</button>
        {importResult && (
          <div><p className={labelCls}>Import result</p><pre className={preCls}>{importResult}</pre></div>)}
      </form>

      {confirmImport && (
        <ConfirmModal title="Import this configuration?" confirmLabel="Import and overwrite"
          busy={busy === "config-import"} onCancel={() => setConfirmImport(false)}
          onConfirm={() => void importConfig()}
          body={<>
            <p><strong>This overwrites the current panel configuration</strong> with the
            contents of this export{payloadName ? ` (${payloadName})` : ""}.</p>
            <p>Make sure you have a fresh export of the current configuration first, and
            that this file came from a panel you trust. Settings, integrations and
            credentials in the export will replace the current ones, and you may need
            to sign in again.</p>
          </>} />
      )}
    </div>
  );
}
