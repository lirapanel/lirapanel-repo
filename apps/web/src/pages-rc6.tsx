// SPDX-License-Identifier: AGPL-3.0-only
// rc6 frontend fixes for Salman's rc5 live issues:
//  1. Settings → Panel domain & SSL: clear DNS A-record steps, domain +
//     email form, pre-check/status with a checks list, HTTPS URL, and the
//     https://IP:2087 (admin) / https://IP:2083 (customer/reseller)
//     fallback note — rc24 port split. (GET/POST /system/panel/hostname,
//     POST /system/panel/check, POST /system/panel/ssl)
//  2. Website/WordPress success access panel (site, wp-admin, username,
//     one-time password with copy, docroot, PHP, SSL, FTP/database links)
//     fed by the create/wordpress `access{}` + `wordpress{status,error}`
//     contract, with WordPress retry — no manual reload anywhere.
//  3. Docker Stacks top catalog grid (GET /docker/catalog) with one-click
//     install (POST /docker/catalog/{id}/install), one-time credentials,
//     open URL, then the stacks list refreshes.
//  4. Databases: phpMyAdmin (GET /databases/phpmyadmin +
//     POST /databases/{id}/phpmyadmin-token), change password, privileges
//     editor, rename/update, import upload, export download, delete.
//  5. Webmail helpers (mailbox `webmail_url`, GET /mail/webmail) used by
//     the Email page: Webmail button prefilled with the mailbox address.
// Light/day default everywhere; dark only when the user selected it.
// Demo mode never fakes a change: sample data is labelled and mutating
// actions explain they need a real install. A missing endpoint (older
// backend) degrades to a clear notice, never a dead button.
import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react";
import {
  api, apiDownload, apiRequest, ApiError, DEMO_TOKEN, demoDatabases, getToken,
  type Account, type DatabaseResource, type Resource,
} from "./api";
import { StockIcon, productIcon } from "./stock-icons";
import {
  Badge, ConfirmModal, DEMO_TEXT, EmptyState, Modal, SearchInput, StatStrip,
  absoluteSiteUrl, btnAccent, btnDanger, btnGhost, btnPrimary, card, errText,
  fmtDate, inputCls, labelCls, noteCls, publicAccessUrl, statusTone, tdCls, thCls,
} from "./ui";

/* ---------------- defensive response helpers ---------------- */
type Rec = Record<string, unknown>;
const asRec = (v: unknown): Rec => (v && typeof v === "object" && !Array.isArray(v) ? (v as Rec) : {});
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
    if (typeof v === "boolean") return v;
    if (v === "true" || v === 1) return true;
    if (v === "false" || v === 0) return false;
  }
  return undefined;
};
/** Unwrap {data:{…}} / {data:{access:{…}}} / flat shapes alike. */
const unwrap = (res: unknown): Rec => {
  const r = asRec(res);
  const data = asRec(r.data);
  return { ...r, ...data };
};
const isMissing = (e: unknown): boolean =>
  e instanceof ApiError && [404, 405, 501].includes(e.status);
const isBadBody = (e: unknown): boolean =>
  e instanceof ApiError && [400, 422].includes(e.status);

export function CopyBtn({ text, label = "Copy" }: { text: string; label?: string }) {
  const [copied, setCopied] = useState(false);
  const [failed, setFailed] = useState(false);
  return (
    <button type="button" className={btnGhost} title={failed ? "Copy failed — select the text and copy it manually" : undefined}
      onClick={async () => {
        try { await navigator.clipboard.writeText(text); setCopied(true); setFailed(false); }
        catch { setCopied(false); setFailed(true); }
      }}>
      {copied ? "Copied ✓" : failed ? "Copy failed — select manually" : label}
    </button>
  );
}

function AccessRow({ label, value, href, mono = false, secret = false }: {
  label: string; value?: string; href?: string; mono?: boolean; secret?: boolean;
}) {
  if (!value) return null;
  return (
    <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/5 py-2 last:border-0 dark:border-white/5">
      <span className="w-[150px] shrink-0 text-[11px] font-extrabold uppercase tracking-wider text-slate-400">{label}</span>
      {href
        ? <a href={href} target="_blank" rel="noreferrer" className="min-w-0 flex-1 break-all font-semibold text-pine-700 underline dark:text-mint-400">{value} ↗</a>
        : <span className={`min-w-0 flex-1 break-all font-semibold ${mono || secret ? "font-mono text-[13px]" : ""}`}>{value}</span>}
      <CopyBtn text={value} />
    </div>
  );
}

const okBanner = "rounded-xl bg-emerald-500/10 px-4 py-3 text-[13.5px] font-semibold text-emerald-800 ring-1 ring-emerald-600/25 dark:text-emerald-200";
const errBanner = "rounded-xl bg-red-500/10 px-4 py-3 text-[13.5px] font-medium text-red-700 ring-1 ring-red-600/25 dark:text-red-300";
const warnBanner = "rounded-xl bg-amber-500/10 px-4 py-3 text-[13.5px] font-medium text-amber-800 ring-1 ring-amber-600/30 dark:text-amber-200";

/* ===================================================================== */
/* 1. Panel domain & SSL (Settings, super admin)                         */
/* ===================================================================== */

export interface PanelCheck { name: string; status: string; detail: string }
interface PanelInfo {
  domain: string; httpsUrl: string; status: string; sslStatus: string;
  email: string; ip: string; checks: PanelCheck[];
}

function parseChecks(raw: unknown): PanelCheck[] {
  const out: PanelCheck[] = [];
  const one = (name: string, v: unknown) => {
    const r = asRec(v);
    const ok = pickBool(r, "ok", "passed", "pass", "success");
    out.push({
      name: pick(r, "name", "label", "check", "title") || name,
      status: pick(r, "status", "result", "state") || (ok === undefined ? "" : ok ? "passed" : "failed"),
      detail: pick(r, "detail", "message", "description", "hint", "error", "value"),
    });
  };
  if (Array.isArray(raw)) raw.forEach((v, i) => (typeof v === "string" ? out.push({ name: v, status: "", detail: "" }) : one(`Check ${i + 1}`, v)));
  else if (raw && typeof raw === "object") Object.entries(raw as Rec).forEach(([k, v]) => one(k.replace(/_/g, " "), v));
  return out;
}
function parsePanel(res: unknown, fallbackDomain = ""): PanelInfo {
  const r = unwrap(res);
  const domain = pick(r, "domain", "hostname", "panel_hostname", "panel_domain") || fallbackDomain;
  return {
    domain,
    httpsUrl: pick(r, "https_url", "panel_url", "url") || (domain ? `https://${domain}` : ""),
    status: pick(r, "status", "state"),
    sslStatus: pick(r, "ssl_status", "ssl", "certificate_status"),
    email: pick(r, "email", "ssl_email"),
    ip: pick(r, "ip", "server_ip", "public_ip"),
    checks: parseChecks(r.checks),
  };
}
const checkTone = (s: string): string => {
  const v = s.toLowerCase();
  if (["passed", "pass", "ok", "success", "active", "ready", "valid", "issued", "true"].some((k) => v.includes(k))) return "green";
  if (["fail", "error", "invalid", "missing", "not", "false"].some((k) => v.includes(k))) return "red";
  if (v) return "amber";
  return "slate";
};

export function PanelDomainCard({ demo, serverIp = "" }: { demo: boolean; serverIp?: string }) {
  const [domain, setDomain] = useState(demo ? "panel.example.com" : "");
  const [email, setEmail] = useState("");
  const [info, setInfo] = useState<PanelInfo | null>(null);
  const [busy, setBusy] = useState("");
  const [msg, setMsg] = useState<{ kind: "ok" | "err"; text: string } | null>(null);
  const [missing, setMissing] = useState(false);

  const host = domain.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/.*$/, "");
  const hostOk = /^(?=.{4,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$/i.test(host);
  const recordName = hostOk ? host.split(".").slice(0, -2).join(".") || "@" : "panel";
  const browserHost = typeof window !== "undefined" ? window.location.hostname : "";
  const ip = info?.ip || serverIp || (/^\d+\.\d+\.\d+\.\d+$/.test(browserHost) ? browserHost : "");
  /* rc24: admin signs in only on HTTPS 2087, customer/reseller only on
   * HTTPS 2083 — the IP fallback follows the same split. */
  const adminFallbackUrl = ip ? `https://${ip}:2087` : "";
  const userFallbackUrl = ip ? `https://${ip}:2083` : "";

  const load = useCallback(async () => {
    try {
      const r = await apiRequest("/api/v1/system/panel/hostname");
      const p = parsePanel(r);
      setInfo(p);
      if (p.domain) setDomain(p.domain);
      if (p.email) setEmail(p.email);
      setMissing(false);
    } catch (e) {
      if (isMissing(e)) {
        // Older backend: fall back to the pre-rc6 panel settings endpoint.
        try {
          const r = await api.panelSettings();
          const p = parsePanel(r);
          setInfo(p);
          if (p.domain) setDomain(p.domain);
        } catch { setMissing(true); }
      } else setMsg({ kind: "err", text: `Could not load panel domain settings: ${errText(e)}` });
    }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);

  async function save(): Promise<boolean> {
    if (demo) { setMsg({ kind: "err", text: DEMO_TEXT }); return false; }
    if (!hostOk) { setMsg({ kind: "err", text: "Enter a valid panel domain like panel.example.com (no http://, no spaces)." }); return false; }
    setBusy("save"); setMsg(null);
    try {
      let r: unknown;
      try { r = await apiRequest("/api/v1/system/panel/hostname", "POST", { hostname: host }); }
      catch (e) { if (!isBadBody(e)) throw e; r = await apiRequest("/api/v1/system/panel/hostname", "POST", { domain: host }); }
      const p = parsePanel(r, host);
      setInfo((prev) => ({ ...p, checks: p.checks.length ? p.checks : prev?.checks ?? [] }));
      setMsg({ kind: "ok", text: `Panel domain saved: ${host}. Next: run the pre-check below, then issue SSL.` });
      return true;
    } catch (e) {
      setMsg({ kind: "err", text: `Saving the panel domain failed: ${errText(e)}` });
      return false;
    } finally { setBusy(""); }
  }

  async function check() {
    if (!hostOk) { setMsg({ kind: "err", text: "Enter the panel domain first, e.g. panel.example.com." }); return; }
    if (demo) {
      setInfo({
        domain: host, httpsUrl: `https://${host}`, status: "demo", sslStatus: "not issued (demo)", email, ip: ip || "203.0.113.10",
        checks: [
          { name: "DNS A record", status: "demo", detail: `In demo mode nothing is checked for real. On your server this verifies ${host} resolves to this VPS.` },
          { name: "Ports 80 / 443", status: "demo", detail: "On a real install this verifies the web server answers for the panel domain." },
          { name: "SSL certificate", status: "demo", detail: "Issued with Let's Encrypt once DNS points here." },
        ],
      });
      setMsg({ kind: "ok", text: "Demo pre-check shown below — on a real install these checks run against live DNS." });
      return;
    }
    setBusy("check"); setMsg(null);
    try {
      let r: unknown;
      try { r = await apiRequest("/api/v1/system/panel/check", "POST", { domain: host }); }
      catch (e) {
        if (isMissing(e)) throw new Error("This backend has no panel pre-check endpoint yet (POST /system/panel/check). Save the hostname, make sure the A record points here, then issue SSL — any error will be shown exactly.");
        if (!isBadBody(e)) throw e;
        r = await apiRequest("/api/v1/system/panel/check", "POST", { hostname: host });
      }
      const p = parsePanel(r, host);
      setInfo(p);
      const failed = p.checks.filter((c) => checkTone(c.status) === "red");
      setMsg(failed.length
        ? { kind: "err", text: `Pre-check finished with ${failed.length} problem(s) — see the checks list below and fix DNS first, then check again.` }
        : { kind: "ok", text: `Pre-check passed for ${p.domain || host}. You can issue the SSL certificate now.` });
    } catch (e) {
      setMsg({ kind: "err", text: `Pre-check failed: ${errText(e)}` });
    } finally { setBusy(""); }
  }

  async function issueSsl() {
    if (demo) { setMsg({ kind: "err", text: DEMO_TEXT }); return; }
    if (!hostOk) { setMsg({ kind: "err", text: "Enter the panel domain first, e.g. panel.example.com." }); return; }
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.trim())) {
      setMsg({ kind: "err", text: "Enter a valid email for Let's Encrypt certificate notices, e.g. you@example.com." });
      return;
    }
    setBusy("ssl"); setMsg(null);
    try {
      if (!(await save())) return;
      setBusy("ssl");
      let r: unknown;
      try { r = await apiRequest("/api/v1/system/panel/ssl", "POST", { domain: host, email: email.trim() }); }
      catch (e) { if (!isBadBody(e)) throw e; r = await api.panelSSL(email.trim()); }
      const p = parsePanel(r, host);
      setInfo((prev) => ({ ...p, checks: p.checks.length ? p.checks : prev?.checks ?? [] }));
      setMsg({ kind: "ok", text: `SSL issued. Your panel is now at ${p.httpsUrl || `https://${host}`} — bookmark it. The ${adminFallbackUrl || "https://YOUR_VPS_IP:2087"} admin address (customers/resellers: ${userFallbackUrl || "https://YOUR_VPS_IP:2083"}) keeps working as a fallback.` });
      void load();
    } catch (e) {
      setMsg({ kind: "err", text: `Issuing panel SSL failed: ${errText(e)} — most often DNS does not point to this server yet. Fix the A record below, wait a few minutes, run the pre-check, then try again.` });
    } finally { setBusy(""); }
  }

  const steps: [string, ReactNode][] = [
    ["1 · Add the DNS record", <>At your DNS provider (registrar / Cloudflare), add this record, then wait a few minutes for it to spread:</>],
    ["2 · Save + pre-check", <>Enter the domain and your email below, save, then run the pre-check. It verifies DNS and ports before any certificate is requested.</>],
    ["3 · Issue SSL", <>One click gets a free Let&apos;s Encrypt certificate and switches the panel to HTTPS. Your login and password do not change.</>],
  ];

  return (
    <section className={`${card} overflow-hidden lg:col-span-2`}>
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-900/[.06] px-5 py-4 dark:border-white/10">
        <StockIcon slug="letsencrypt" size={38} />
        <div className="min-w-0 flex-1">
          <h2 className="text-[16px] font-extrabold tracking-tight">Panel domain &amp; SSL</h2>
          <p className={noteCls}>Open the panel at your own address like <b>https://panel.example.com</b> instead of the server IP. Super admin only.</p>
        </div>
        {info?.status && <Badge tone={checkTone(info.status)}>Status: {info.status}</Badge>}
        {info?.sslStatus && <Badge tone={checkTone(info.sslStatus)}>SSL: {info.sslStatus}</Badge>}
        {demo && <Badge tone="amber">Demo data</Badge>}
      </div>

      <div className="space-y-5 px-5 py-5">
        {msg && <p role="status" className={msg.kind === "ok" ? okBanner : errBanner}>{msg.text}</p>}
        {missing && !demo && (
          <p className={warnBanner}>This backend does not expose the panel-domain endpoints yet, so the domain cannot be saved from here. Update the panel backend, or keep using the admin address {adminFallbackUrl || "https://YOUR_VPS_IP:2087"} (customers/resellers: {userFallbackUrl || "https://YOUR_VPS_IP:2083"}).</p>
        )}

        <div className="grid gap-3 md:grid-cols-3">
          {steps.map(([title, body]) => (
            <div key={title} className="rounded-xl bg-sand-50 px-4 py-3.5 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10">
              <div className="text-[13px] font-extrabold">{title}</div>
              <p className={`mt-1 ${noteCls}`}>{body}</p>
            </div>
          ))}
        </div>

        <div className="overflow-x-auto rounded-xl ring-1 ring-slate-900/[.07] dark:ring-white/10">
          <table className="w-full min-w-[560px] text-left text-[13px]">
            <thead><tr className="bg-sand-100/80 text-[11px] font-extrabold uppercase tracking-wider text-slate-500 dark:bg-white/[.04] dark:text-slate-400">
              <th className={thCls}>DNS type</th><th className={thCls}>Name / Host</th><th className={thCls}>Value (this server)</th><th className={thCls}>TTL</th><th className={thCls}></th>
            </tr></thead>
            <tbody>
              <tr>
                <td className={tdCls}><Badge tone="teal">A</Badge></td>
                <td className={`${tdCls} font-mono font-bold`}>{recordName}</td>
                <td className={`${tdCls} font-mono font-bold`}>{ip || "your VPS public IP"}</td>
                <td className={tdCls}>300 (5 min)</td>
                <td className={tdCls}>{ip && <CopyBtn text={ip} label="Copy IP" />}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <p className={noteCls}>
          Example: for <b>panel.example.com</b> the Name is <b>panel</b>. If you use Cloudflare, set the record to
          <b> DNS only</b> (grey cloud) while the certificate is issued. Do not add an AAAA record unless this server really has IPv6.
        </p>

        <form className="grid gap-3 sm:grid-cols-2" onSubmit={(e: FormEvent) => { e.preventDefault(); void save(); }}>
          <label className="block"><span className={labelCls}>Panel domain</span>
            <input value={domain} onChange={(e) => setDomain(e.target.value)} className={inputCls}
              placeholder="panel.example.com" autoComplete="off" aria-invalid={!!domain && !hostOk} />
            {domain && !hostOk && <span className="mt-1.5 block text-[12px] font-semibold text-red-600 dark:text-red-400">Enter a valid domain like panel.example.com.</span>}
          </label>
          <label className="block"><span className={labelCls}>Email for certificate notices</span>
            <input type="email" value={email} onChange={(e) => setEmail(e.target.value)} className={inputCls}
              placeholder="you@example.com" autoComplete="email" />
          </label>
          <div className="flex flex-wrap gap-2 sm:col-span-2">
            <button type="submit" className={btnPrimary} disabled={!!busy || missing}>
              {busy === "save" ? "Saving…" : "Save panel domain"}</button>
            <button type="button" className={btnGhost} disabled={!!busy || missing} onClick={() => void check()}>
              {busy === "check" ? "Checking DNS…" : "✓ Pre-check DNS & SSL readiness"}</button>
            <button type="button" className={btnAccent} disabled={!!busy || missing} onClick={() => void issueSsl()}>
              {busy === "ssl" ? "Issuing certificate…" : "🔒 Issue SSL & enable HTTPS"}</button>
            {!demo && <button type="button" className={btnGhost} disabled={!!busy} onClick={() => void load()}>↻ Refresh status</button>}
          </div>
        </form>

        {info && (info.checks.length > 0 || info.httpsUrl) && (
          <div className="rounded-xl bg-sand-50 px-4 py-3 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10">
            <div className="mb-1 flex flex-wrap items-center gap-2">
              <h3 className="text-[13.5px] font-extrabold">Panel access &amp; checks{info.domain ? ` — ${info.domain}` : ""}</h3>
              {info.status && <Badge tone={checkTone(info.status)}>{info.status}</Badge>}
            </div>
            <AccessRow label="HTTPS panel URL" value={info.httpsUrl} href={info.httpsUrl || undefined} />
            <AccessRow label="Admin fallback :2087" value={adminFallbackUrl} href={adminFallbackUrl || undefined} />
            <AccessRow label="Customer/reseller :2083" value={userFallbackUrl} href={userFallbackUrl || undefined} />
            {info.checks.length > 0 && (
              <ul className="mt-2 space-y-1.5">
                {info.checks.map((c, i) => (
                  <li key={`${c.name}-${i}`} className="flex flex-wrap items-start gap-2 text-[13px]">
                    <Badge tone={checkTone(c.status)}>{checkTone(c.status) === "green" ? "✓" : checkTone(c.status) === "red" ? "✕" : "•"} {c.status || "info"}</Badge>
                    <span className="font-bold capitalize">{c.name}</span>
                    {c.detail && <span className="min-w-0 flex-1 text-slate-500 dark:text-slate-400">{c.detail}</span>}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
        <p className={noteCls}>
          Fallback: admin <b>{adminFallbackUrl || "https://YOUR_VPS_IP:2087"}</b> and
          customer/reseller <b>{userFallbackUrl || "https://YOUR_VPS_IP:2083"}</b> keep working
          even if DNS or SSL has a problem — you can always sign in on the admin
          port (2087) and fix the domain. Ports 80 and 443 must be open for the certificate.
        </p>
      </div>
    </section>
  );
}

/* ===================================================================== */
/* 2. Website / WordPress success access panel                           */
/* ===================================================================== */

export interface WebsiteAccess {
  domain: string; siteUrl: string; wpAdminUrl: string; wpUsername: string;
  wpPasswordOnce: string; docroot: string; phpVersion: string; sslStatus: string;
}
export interface WordPressState { status: string; error: string }

export const emptyAccess = (domain = ""): WebsiteAccess => ({
  domain, siteUrl: "", wpAdminUrl: "", wpUsername: "", wpPasswordOnce: "",
  docroot: "", phpVersion: "", sslStatus: "",
});

/** Read `access{}` + `wordpress{status,error}` from a create/wordpress
 *  response, tolerating the pre-rc6 flat shapes too. */
export function extractWebsiteAccess(res: unknown, fallback: Partial<WebsiteAccess> = {}): { access: WebsiteAccess; wordpress: WordPressState } {
  const r = unwrap(res);
  const a = { ...asRec(r.access), ...asRec(asRec(r.data).access) };
  const wp = { ...asRec(r.wordpress), ...asRec(asRec(r.data).wordpress) };
  const domain = pick(a, "domain") || pick(r, "domain") || fallback.domain || "";
  const sslRaw = pick(a, "ssl_status", "ssl") || pick(r, "ssl_status");
  const sslBool = pickBool(a, "ssl") ?? pickBool(r, "ssl");
  /* rc19 CMS link audit: site/admin links are always absolute URLs on
   * the website domain — relative, loopback or /apps/<slug>/ values
   * from the API are sanitised, and the scheme follows SSL (including
   * the caller's known SSL state when the response omits it). */
  const scheme = (sslBool || /active|issued|enabled/i.test(sslRaw)
    || /active|issued|enabled/i.test(fallback.sslStatus || "")) ? "https" as const : "http" as const;
  const siteRaw = pick(a, "site_url", "url", "website_url") || pick(r, "site_url", "url") || fallback.siteUrl || "";
  const adminRaw = pick(a, "wp_admin_url", "admin_url", "wordpress_admin_url")
    || pick(wp, "admin_url", "wp_admin_url") || fallback.wpAdminUrl || "";
  const access: WebsiteAccess = {
    domain,
    siteUrl: domain || siteRaw ? absoluteSiteUrl(siteRaw, domain, scheme) : "",
    wpAdminUrl: adminRaw ? absoluteSiteUrl(adminRaw, domain, scheme) : "",
    wpUsername: pick(a, "wp_username", "admin_user", "username") || pick(wp, "admin_user", "username") || fallback.wpUsername || "",
    wpPasswordOnce: pick(a, "wp_password_once", "admin_password", "password_once", "password")
      || pick(wp, "admin_password", "password_once", "password") || fallback.wpPasswordOnce || "",
    docroot: pick(a, "docroot", "document_root", "root", "web_root") || pick(r, "docroot", "document_root")
      || fallback.docroot || (domain ? `/var/www/${domain}/public_html` : ""),
    phpVersion: pick(a, "php_version", "php") || pick(r, "php_version") || fallback.phpVersion || "",
    sslStatus: sslRaw || (sslBool === undefined ? fallback.sslStatus || "" : sslBool ? "active (HTTPS)" : "not issued yet"),
  };
  if (!access.wpAdminUrl && access.wpUsername && access.siteUrl) access.wpAdminUrl = `${access.siteUrl.replace(/\/$/, "")}/wp-admin`;
  return {
    access,
    wordpress: {
      status: pick(wp, "status", "state") || (access.wpUsername ? "installed" : ""),
      error: pick(wp, "error", "message_error"),
    },
  };
}
export const mergeAccess = (a: WebsiteAccess, b: WebsiteAccess): WebsiteAccess => ({
  domain: b.domain || a.domain, siteUrl: b.siteUrl || a.siteUrl,
  wpAdminUrl: b.wpAdminUrl || a.wpAdminUrl, wpUsername: b.wpUsername || a.wpUsername,
  wpPasswordOnce: b.wpPasswordOnce || a.wpPasswordOnce, docroot: b.docroot || a.docroot,
  phpVersion: b.phpVersion || a.phpVersion, sslStatus: b.sslStatus || a.sslStatus,
});

export function WebsiteAccessPanel({ access, wordpress, title, go, goFiles, websiteId, onRetryWordPress, retryBusy = false, onDone, doneLabel = "Done" }: {
  access: WebsiteAccess; wordpress?: WordPressState; title?: string;
  go?: (page: string) => void; goFiles?: (id: string) => void; websiteId?: string;
  onRetryWordPress?: () => void; retryBusy?: boolean;
  onDone?: () => void; doneLabel?: string;
}) {
  const wpFailed = !!wordpress && (/fail|error/i.test(wordpress.status) || !!wordpress.error);
  const wpOk = !!wordpress && /install|ready|success|complete|active/i.test(wordpress.status) && !wpFailed;
  const allText = [
    access.siteUrl && `Website: ${access.siteUrl}`,
    access.wpAdminUrl && `WordPress admin: ${access.wpAdminUrl}`,
    access.wpUsername && `WordPress username: ${access.wpUsername}`,
    access.wpPasswordOnce && `WordPress password (shown once): ${access.wpPasswordOnce}`,
    access.docroot && `Document root: ${access.docroot}`,
    access.phpVersion && `PHP: ${access.phpVersion}`,
    access.sslStatus && `SSL: ${access.sslStatus}`,
  ].filter(Boolean).join("\n");
  return (
    <div className="space-y-3">
      <p className={okBanner}>
        🎉 {title || `${access.domain || "Website"} is ready`} — the list behind this panel has already refreshed, no reload needed.
        {access.wpPasswordOnce ? " Save the WordPress password now: it is shown only once." : ""}
      </p>
      {wordpress && (wpFailed ? (
        <div className={errBanner}>
          <b>WordPress install {wordpress.status || "failed"}.</b>
          {wordpress.error ? <> {wordpress.error}</> : null}
          <span className="mt-2 flex flex-wrap gap-2">
            {onRetryWordPress && (
              <button type="button" className={btnPrimary} disabled={retryBusy} onClick={onRetryWordPress}>
                {retryBusy ? "Retrying WordPress install…" : "↻ Retry WordPress install"}</button>
            )}
            {go && <button type="button" className={btnGhost} onClick={() => go("wordpress")}>Open WordPress page</button>}
          </span>
        </div>
      ) : wpOk ? (
        <p className={okBanner}>✓ WordPress status: {wordpress.status}. Sign in at wp-admin with the username{access.wpPasswordOnce ? " and one-time password" : ""} below.</p>
      ) : wordpress.status ? (
        <p className={warnBanner}>WordPress status: {wordpress.status}{wordpress.error ? ` — ${wordpress.error}` : ""}</p>
      ) : null)}
      <div className="rounded-xl bg-sand-50 px-4 py-2 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10">
        <AccessRow label="Website" value={access.siteUrl} href={access.siteUrl || undefined} />
        <AccessRow label="WordPress admin" value={access.wpAdminUrl} href={access.wpAdminUrl || undefined} />
        <AccessRow label="WP username" value={access.wpUsername} mono />
        <AccessRow label="WP password (once)" value={access.wpPasswordOnce} secret />
        <AccessRow label="Document root" value={access.docroot} mono />
        <AccessRow label="PHP version" value={access.phpVersion ? `PHP ${access.phpVersion.replace(/^PHP\s*/i, "")}` : ""} />
        <AccessRow label="SSL status" value={access.sslStatus} />
      </div>
      <div className="flex flex-wrap gap-2">
        {access.siteUrl && <a className={btnAccent} href={access.siteUrl} target="_blank" rel="noreferrer">↗ Visit website</a>}
        {access.wpAdminUrl && <a className={btnPrimary} href={access.wpAdminUrl} target="_blank" rel="noreferrer">WordPress admin ↗</a>}
        {allText && <CopyBtn text={allText} label="Copy all access details" />}
        {goFiles && websiteId && <button type="button" className={btnGhost} onClick={() => goFiles(websiteId)}>File Manager</button>}
        {go && <button type="button" className={btnGhost} onClick={() => go("ftp")}>FTP accounts</button>}
        {go && <button type="button" className={btnGhost} onClick={() => go("databases:all")}>Databases / phpMyAdmin</button>}
        {go && <button type="button" className={btnGhost} onClick={() => go("dns:records")}>DNS records</button>}
        {go && <button type="button" className={btnGhost} onClick={() => go("email:accounts")}>Email / Webmail</button>}
        {onDone && <button type="button" className={btnPrimary} onClick={onDone}>{doneLabel}</button>}
      </div>
      <p className={noteCls}>
        DNS reminder: the domain&apos;s A record must point to this server for the site and SSL to work publicly.
        Default DNS + mail records are created with the domain — see DNS and Email in the menu.
      </p>
    </div>
  );
}

/* ===================================================================== */
/* 3. Docker catalog (top of Docker Stacks)                              */
/* ===================================================================== */

export interface DockerCatalogApp {
  id: string; name: string; description: string; category: string;
  icon: string; port: string; status: string;
}
const DEMO_CATALOG: DockerCatalogApp[] = [
  { id: "wordpress", name: "WordPress", description: "WordPress + MariaDB, ready to publish.", category: "CMS", icon: "wordpress", port: "", status: "ready" },
  { id: "nextcloud", name: "Nextcloud", description: "Your own files, calendar and contacts cloud.", category: "Files", icon: "cloud", port: "", status: "ready" },
  { id: "ghost", name: "Ghost", description: "Modern publishing platform for blogs.", category: "CMS", icon: "ghost", port: "", status: "ready" },
  { id: "grafana", name: "Grafana", description: "Dashboards and graphs for your metrics.", category: "Monitoring", icon: "grafana", port: "", status: "ready" },
  { id: "prometheus", name: "Prometheus", description: "Metrics collection and alerting.", category: "Monitoring", icon: "prometheus", port: "", status: "ready" },
  { id: "matomo", name: "Matomo", description: "Privacy-friendly web analytics.", category: "Analytics", icon: "matomo", port: "", status: "ready" },
  { id: "phpmyadmin", name: "phpMyAdmin", description: "Manage MariaDB/MySQL in the browser.", category: "Database", icon: "mysql", port: "", status: "ready" },
  { id: "postgresql", name: "PostgreSQL", description: "PostgreSQL database server.", category: "Database", icon: "postgresql", port: "", status: "ready" },
  { id: "redis", name: "Redis", description: "In-memory cache and queue store.", category: "Cache", icon: "redis", port: "", status: "ready" },
  { id: "nginx", name: "Nginx", description: "Plain Nginx web server container.", category: "Web", icon: "nginx", port: "", status: "ready" },
  { id: "nodejs", name: "Node.js", description: "Node.js runtime container for your app.", category: "Runtime", icon: "nodejs", port: "", status: "ready" },
  { id: "mariadb", name: "MariaDB", description: "MariaDB database server.", category: "Database", icon: "mysql", port: "", status: "ready" },
];
function parseCatalog(res: unknown): DockerCatalogApp[] {
  const r = unwrap(res);
  const list = (Array.isArray(res) ? res : Array.isArray(r.data) ? r.data
    : (r.apps ?? r.catalog ?? r.items ?? r.recipes)) as unknown;
  if (!Array.isArray(list)) return [];
  return list.map((v) => {
    const a = asRec(v);
    const name = pick(a, "name", "title", "label") || pick(a, "id");
    return {
      id: pick(a, "id", "slug", "app") || name.toLowerCase().replace(/[^a-z0-9]+/g, "-"),
      name,
      description: pick(a, "description", "desc", "summary"),
      category: pick(a, "category", "group"),
      icon: pick(a, "icon", "logo") || productIcon(`${name} ${pick(a, "image")}`, "docker"),
      port: pick(a, "port", "default_port", "host_port"),
      status: pick(a, "status", "state") || "ready",
    };
  }).filter((a) => a.id && a.name);
}

export function DockerCatalog({ demo, onInstalled }: { demo: boolean; onInstalled?: () => Promise<void> | void }) {
  const [apps, setApps] = useState<DockerCatalogApp[]>(demo ? DEMO_CATALOG : []);
  const [loading, setLoading] = useState(!demo);
  const [missing, setMissing] = useState(false);
  const [query, setQuery] = useState("");
  const [installFor, setInstallFor] = useState<DockerCatalogApp | null>(null);
  const [instanceName, setInstanceName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<{ url: string; username: string; passwordOnce: string; port: string } | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const list = parseCatalog(await apiRequest("/api/v1/docker/catalog"));
      setApps(list.length ? list : DEMO_CATALOG);
      setMissing(false);
      if (!list.length) setError("The catalog endpoint answered but returned no apps — showing the default app list; installs may be refused by this backend.");
    } catch (e) {
      setApps(DEMO_CATALOG);
      if (isMissing(e)) {
        setMissing(true);
        setError("This backend has no Docker catalog endpoint yet (GET /docker/catalog), so one-click installs are disabled. You can still create a Compose stack or single container below.");
      } else setError(`Could not load the Docker catalog: ${errText(e)}`);
    } finally { setLoading(false); }
  }, []);
  useEffect(() => { if (!demo) void load(); }, [demo, load]);

  const shown = useMemo(() => apps.filter((a) =>
    !query.trim() || `${a.name} ${a.description} ${a.category}`.toLowerCase().includes(query.trim().toLowerCase())), [apps, query]);

  function openInstall(app: DockerCatalogApp) {
    setInstallFor(app);
    setInstanceName(app.id.replace(/[^a-z0-9-]/gi, "-").toLowerCase());
    setResult(null);
    setError("");
  }
  async function install(e: FormEvent) {
    e.preventDefault();
    if (!installFor) return;
    if (demo) { setError(DEMO_TEXT); return; }
    if (missing) { setError("One-click install needs the backend catalog endpoint — see the notice above the catalog."); return; }
    const name = instanceName.trim();
    if (!/^[a-zA-Z0-9][a-zA-Z0-9_-]*$/.test(name)) {
      setError("Instance name may only contain letters, numbers, dashes and underscores, e.g. my-wordpress.");
      return;
    }
    setBusy(true); setError("");
    try {
      let r: unknown;
      try { r = await apiRequest(`/api/v1/docker/catalog/${encodeURIComponent(installFor.id)}/install`, "POST", { name }); }
      catch (err) {
        if (!isBadBody(err)) throw err;
        r = await apiRequest(`/api/v1/docker/catalog/${encodeURIComponent(installFor.id)}/install`, "POST", { instance_name: name });
      }
      const root = unwrap(r);
      const a = { ...asRec(root.access), ...asRec(asRec(root.data).access) };
      const port = pick(a, "port", "host_port", "public_port") || pick(root, "port", "host_port", "public_port");
      setResult({
        /* rc19: public-port URL, never an invented /apps/<stack>/
         * subpath (blank page for n8n-style apps) or 127.0.0.1. */
        url: publicAccessUrl(
          pick(a, "access_url", "url", "site_url") || pick(root, "access_url", "url"),
          { port, proxyUrl: pick(a, "proxy_url") || pick(root, "proxy_url") }),
        username: pick(a, "username", "user", "admin_user"),
        passwordOnce: pick(a, "password_once", "password", "admin_password"),
        port,
      });
      // Refresh the stacks list below immediately — no manual reload.
      await onInstalled?.();
    } catch (err) {
      setError(`Installing ${installFor.name} failed: ${errText(err)}`);
    } finally { setBusy(false); }
  }

  return (
    <section className={`${card} overflow-hidden`}>
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-900/[.06] px-5 py-4 dark:border-white/10">
        <StockIcon slug="docker" size={38} />
        <div className="min-w-0 flex-1">
          <h2 className="text-[16px] font-extrabold tracking-tight">One-click Docker apps</h2>
          <p className={noteCls}>Pick an app, name the instance, install — login details are shown once and the stack appears in the list below.</p>
        </div>
        {demo && <Badge tone="amber">Demo catalog</Badge>}
        <SearchInput value={query} onChange={setQuery} placeholder="Search apps…" width="w-[200px]" />
        {!demo && <button type="button" className={btnGhost} disabled={loading} onClick={() => void load()}>{loading ? "Loading…" : "↻ Refresh catalog"}</button>}
      </div>
      <div className="space-y-4 px-5 py-5">
        {error && !installFor && <p role="status" className={missing ? warnBanner : errBanner}>{error}</p>}
        {loading ? <p className={noteCls}>Loading app catalog…</p>
          : shown.length === 0 ? (
            <EmptyState icon="magnifier" title="No apps match" sub={`Nothing matches “${query.trim()}” in the catalog.`}
              action={<button type="button" className={btnGhost} onClick={() => setQuery("")}>Clear search</button>} />
          ) : (
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
              {shown.map((app) => (
                <article key={app.id} className="flex flex-col rounded-2xl bg-sand-50 p-4 ring-1 ring-slate-900/[.05] transition hover:-translate-y-0.5 hover:ring-mint-500/40 dark:bg-white/[.03] dark:ring-white/10">
                  <div className="flex items-start gap-3">
                    <StockIcon slug={app.icon} size={40} />
                    <div className="min-w-0 flex-1">
                      <h3 className="truncate text-[14.5px] font-extrabold tracking-tight">{app.name}</h3>
                      <div className="mt-0.5 flex flex-wrap gap-1">
                        {app.category && <Badge tone="teal">{app.category}</Badge>}
                        {app.port && <Badge>port {app.port}</Badge>}
                        <Badge tone={statusTone(app.status)}>{app.status}</Badge>
                      </div>
                    </div>
                  </div>
                  <p className={`mt-2.5 flex-1 ${noteCls}`}>{app.description || "One-click Docker stack."}</p>
                  <button type="button" className={`${btnAccent} mt-3.5 w-full`} disabled={missing}
                    title={missing ? "Disabled: this backend has no Docker catalog endpoint yet" : undefined}
                    onClick={() => openInstall(app)}>
                    {missing ? "Install unavailable (no catalog API)" : `Install ${app.name}`}
                  </button>
                </article>
              ))}
            </div>
          )}
      </div>

      {installFor && (
        <Modal title={`Install ${installFor.name}`} sub={installFor.description || "One-click Docker stack on this server."}
          onClose={() => { if (!busy) setInstallFor(null); }}>
          {result ? (
            <div className="space-y-3">
              <p className={okBanner}>🎉 {installFor.name} installed as <b>{instanceName}</b> — the stacks list below has refreshed.
                {result.passwordOnce ? " Save the password now: it is shown only once." : ""}</p>
              <div className="rounded-xl bg-sand-50 px-4 py-2 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10">
                <AccessRow label="Open URL" value={result.url} href={result.url || undefined} />
                <AccessRow label="Username" value={result.username} mono />
                <AccessRow label="Password (once)" value={result.passwordOnce} secret />
                <AccessRow label="Port" value={result.port} mono />
              </div>
              {result.url && <p className={warnBanner}>⚠ This app is on a public port — anyone who knows the URL can reach it. Open it now and create the admin account immediately; whoever finishes the first setup owns the app.</p>}
              {!result.url && <p className={warnBanner}>The backend did not return an access URL — check the stack&apos;s published port in the list below and open http://YOUR_SERVER_IP:PORT.</p>}
              <div className="flex flex-wrap justify-end gap-2">
                {result.url && <a className={btnAccent} href={result.url} target="_blank" rel="noreferrer">Open {installFor.name} ↗</a>}
                <CopyBtn text={[result.url && `URL: ${result.url}`, result.username && `Username: ${result.username}`,
                  result.passwordOnce && `Password (shown once): ${result.passwordOnce}`, result.port && `Port: ${result.port}`]
                  .filter(Boolean).join("\n")} label="Copy all" />
                <button type="button" className={btnPrimary} onClick={() => setInstallFor(null)}>Done — see stacks below</button>
              </div>
            </div>
          ) : (
            <form onSubmit={install} className="space-y-4">
              {error && <p role="alert" className={errBanner}>{error}</p>}
              <label className="block"><span className={labelCls}>Instance / stack name</span>
                <input required autoFocus value={instanceName} onChange={(e) => setInstanceName(e.target.value)}
                  className={inputCls} placeholder="my-app" pattern="[a-zA-Z0-9][a-zA-Z0-9_-]*" />
                <span className={`mt-1.5 block ${noteCls}`}>Used as the Compose project + container name prefix. Must be unique on this server.</span>
              </label>
              <p className={warnBanner}>
                ⚠ This pulls the {installFor.name} image(s), starts containers and publishes a port on this server.
                {installFor.port ? ` Default port: ${installFor.port}.` : " The backend picks a free port."}
                {" "}Generated login credentials are shown <b>once</b> after install — save them immediately.
                {demo ? " Demo mode: install is disabled, nothing will be created." : ""}
              </p>
              <div className="flex justify-end gap-2">
                <button type="button" className={btnGhost} disabled={busy} onClick={() => setInstallFor(null)}>Cancel</button>
                <button type="submit" className={btnAccent} disabled={busy}>
                  {busy ? `Installing ${installFor.name}… (pulling image)` : `Install ${installFor.name}`}</button>
              </div>
            </form>
          )}
        </Modal>
      )}
    </section>
  );
}

/* ===================================================================== */
/* 5. Webmail helpers (Email page)                                       */
/* ===================================================================== */

export interface WebmailInfo { url: string; status: string; note: string; missing: boolean }

/** Prefill the mailbox address: {email} placeholder, or WebMail's
 *  ?_user= parameter when the URL has no user yet. */
export function webmailUrlFor(base: string, email: string): string {
  if (!base) return "";
  if (base.includes("{email}")) return base.replaceAll("{email}", encodeURIComponent(email));
  if (!email || /[?&](_user|user|username|email)=/.test(base)) return base;
  return `${base}${base.includes("?") ? "&" : "?"}_user=${encodeURIComponent(email)}`;
}

export async function fetchWebmailInfo(): Promise<WebmailInfo> {
  try {
    const r = unwrap(await apiRequest("/api/v1/mail/webmail"));
    return {
      url: pick(r, "webmail_url", "url", "login_url"),
      status: pick(r, "status", "state") || (pickBool(r, "installed", "enabled") ? "installed" : ""),
      note: pick(r, "note", "message", "hint"),
      missing: false,
    };
  } catch (e) {
    if (isMissing(e)) return { url: "", status: "", note: "This backend has no webmail endpoint yet (GET /mail/webmail).", missing: true };
    throw e;
  }
}

export function WebmailButton({ demo, email, webmailUrl, fallbackUrl = "", onError }: {
  demo: boolean; email: string; webmailUrl?: string; fallbackUrl?: string;
  onError?: (text: string) => void;
}) {
  const [busy, setBusy] = useState(false);
  const known = webmailUrl || fallbackUrl;
  async function open() {
    if (demo) { onError?.(DEMO_TEXT); return; }
    if (known) { window.open(webmailUrlFor(known, email), "_blank", "noreferrer"); return; }
    setBusy(true);
    try {
      const info = await fetchWebmailInfo();
      if (info.url) window.open(webmailUrlFor(info.url, email), "_blank", "noreferrer");
      else onError?.(info.note || "WebMail is not set up on this server yet. Use any IMAP mail app with this mailbox address and password, or ask the admin to install webmail (installer flag --with-webmail).");
    } catch (e) {
      onError?.(`Could not open WebMail: ${errText(e)}`);
    } finally { setBusy(false); }
  }
  return (
    <button type="button" className={btnGhost} disabled={busy} onClick={() => void open()}
      title={`Open WebMail for ${email} (address prefilled)`}>
      {busy ? "Opening…" : "✉ Open WebMail"}
    </button>
  );
}

export function MailboxAccessPanel({ email, password, webmailUrl, demo, onError, onHide }: {
  email: string; password?: string; webmailUrl?: string; demo: boolean;
  onError?: (text: string) => void; onHide?: () => void;
}) {
  const url = webmailUrl ? webmailUrlFor(webmailUrl, email) : "";
  return (
    <div className="rounded-xl bg-emerald-500/10 p-4 ring-1 ring-emerald-600/25">
      <div className="mb-1 flex flex-wrap items-center justify-between gap-2">
        <span className="text-[13.5px] font-bold text-emerald-800 dark:text-emerald-200">🎉 Mailbox ready — save these details</span>
        {onHide && <button type="button" className={btnGhost} onClick={onHide}>Hide</button>}
      </div>
      <AccessRow label="Email address" value={email} mono />
      <AccessRow label="Password" value={password} secret />
      <AccessRow label="Webmail" value={url} href={url || undefined} />
      <div className="mt-2 flex flex-wrap gap-2">
        <WebmailButton demo={demo} email={email} webmailUrl={webmailUrl} onError={onError} />
        <CopyBtn text={[`Email: ${email}`, password && `Password: ${password}`, url && `Webmail: ${url}`,
          "IMAP/POP3 + SMTP: use this server's mail hostname with the address + password above."].filter(Boolean).join("\n")}
          label="Copy mailbox details" />
      </div>
      {!url && <p className={`mt-2 ${noteCls}`}>No WebMail URL was returned — the Open WebMail button checks the server, and any IMAP mail app works with the address + password.</p>}
    </div>
  );
}

/* ===================================================================== */
/* 4. Databases (phpMyAdmin, password, privileges, rename, import/export) */
/* ===================================================================== */

const ALL_PRIVILEGES = [
  "SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "INDEX", "ALTER",
  "REFERENCES", "CREATE TEMPORARY TABLES", "LOCK TABLES", "EXECUTE",
  "CREATE VIEW", "SHOW VIEW", "CREATE ROUTINE", "ALTER ROUTINE", "EVENT", "TRIGGER",
];
const fStr = (r: Resource, ...keys: string[]): string => {
  const flat = r as unknown as Rec;
  for (const k of keys) {
    const v = r.fields?.[k] ?? flat[k];
    if (v !== undefined && v !== null && String(v) !== "") return String(v);
  }
  return "";
};
const dbName = (d: DatabaseResource) => fStr(d, "name", "database_name", "database") || d.id;
const dbUser = (d: DatabaseResource) => fStr(d, "username", "user");
function currentPrivileges(d: DatabaseResource): string[] {
  const raw = d.fields?.privileges ?? (d as unknown as Rec).privileges;
  const list = Array.isArray(raw) ? raw.map(String)
    : typeof raw === "string" ? raw.split(/[,\s]+/).filter(Boolean) : [];
  const upper = list.map((p) => p.toUpperCase().replace(/_/g, " "));
  if (upper.some((p) => p.includes("ALL"))) return [...ALL_PRIVILEGES];
  return ALL_PRIVILEGES.filter((p) => upper.includes(p));
}

export function DatabasesPageRc6({ demo }: { demo: boolean }) {
  const [items, setItems] = useState<DatabaseResource[]>(demo ? demoDatabases : []);
  const [loading, setLoading] = useState(!demo);
  const [msg, setMsg] = useState<{ kind: "ok" | "err"; text: string } | null>(null);
  const [busy, setBusy] = useState("");
  const [query, setQuery] = useState("");
  const [form, setForm] = useState({ name: "", username: "", password: "" });
  const [creds, setCreds] = useState<{ name: string; username: string; password: string } | null>(null);
  const [pma, setPma] = useState<{ url: string; status: string; note: string; missing: boolean } | null>(
    demo ? { url: "", status: "demo", note: "Demo mode — phpMyAdmin status comes from the server on a real install.", missing: false } : null);
  const [deleteFor, setDeleteFor] = useState<DatabaseResource | null>(null);
  const [passwordFor, setPasswordFor] = useState<DatabaseResource | null>(null);
  const [newPassword, setNewPassword] = useState("");
  const [privFor, setPrivFor] = useState<DatabaseResource | null>(null);
  const [privs, setPrivs] = useState<string[]>([]);
  const [renameFor, setRenameFor] = useState<DatabaseResource | null>(null);
  const [renameForm, setRenameForm] = useState({ name: "", username: "" });
  const [importFor, setImportFor] = useState<DatabaseResource | null>(null);
  const importFile = useRef<HTMLInputElement>(null);

  const load = useCallback(async () => {
    const r = await api.databases();
    setItems(r.data ?? []);
  }, []);
  const loadPma = useCallback(async () => {
    try {
      const r = unwrap(await apiRequest("/api/v1/databases/phpmyadmin"));
      setPma({
        url: pick(r, "url", "phpmyadmin_url", "login_url"),
        status: pick(r, "status", "state") || (pickBool(r, "installed", "enabled") ? "installed" : pickBool(r, "installed", "enabled") === false ? "not installed" : ""),
        note: pick(r, "note", "message", "hint"),
        missing: false,
      });
    } catch (e) {
      setPma(isMissing(e)
        ? { url: "", status: "", note: "This backend has no phpMyAdmin endpoint yet (GET /databases/phpmyadmin) — database credentials below still work in any MySQL client.", missing: true }
        : { url: "", status: "", note: `phpMyAdmin status unavailable: ${errText(e)}`, missing: false });
    }
  }, []);
  useEffect(() => {
    if (demo) return;
    load().catch((e) => setMsg({ kind: "err", text: errText(e) })).finally(() => setLoading(false));
    void loadPma();
  }, [demo, load, loadPma]);

  const shown = items.filter((d) => !query.trim()
    || `${dbName(d)} ${dbUser(d)}`.toLowerCase().includes(query.trim().toLowerCase()));

  async function act(key: string, fn: () => Promise<{ message?: string }>, okText: string): Promise<boolean> {
    if (demo) { setMsg({ kind: "err", text: DEMO_TEXT }); return false; }
    setBusy(key); setMsg(null);
    try {
      const res = await fn();
      setMsg({ kind: "ok", text: res?.message || okText });
      await load().catch(() => undefined);
      return true;
    } catch (e) {
      setMsg({ kind: "err", text: errText(e) });
      return false;
    } finally { setBusy(""); }
  }

  async function create(e: FormEvent) {
    e.preventDefault();
    if (demo) { setMsg({ kind: "err", text: DEMO_TEXT }); return; }
    setBusy("create"); setMsg(null); setCreds(null);
    try {
      const res = await api.createDatabase(form.name.trim(), form.username.trim(), form.password || undefined);
      const f = asRec(res.data?.fields);
      const c = asRec((res as unknown as Rec).credentials);
      setCreds({
        name: pick(c, "database", "name") || pick(f, "name", "database_name") || form.name.trim(),
        username: pick(c, "username", "user") || pick(f, "username", "user") || form.username.trim(),
        password: pick(c, "password") || pick(f, "password", "generated_password") || form.password,
      });
      setMsg({ kind: "ok", text: res.message || "Database created and the list below has refreshed. Save the credentials — the password is shown only once." });
      setForm({ name: "", username: "", password: "" });
      await load().catch(() => undefined);
    } catch (err) {
      setMsg({ kind: "err", text: errText(err) });
    } finally { setBusy(""); }
  }

  async function openPhpMyAdmin(d?: DatabaseResource) {
    if (demo) { setMsg({ kind: "err", text: DEMO_TEXT }); return; }
    setBusy(d ? `pma-${d.id}` : "pma"); setMsg(null);
    try {
      if (d) {
        const r = unwrap(await apiRequest(`/api/v1/databases/${encodeURIComponent(d.id)}/phpmyadmin-token`, "POST", {}));
        const url = pick(r, "url", "login_url", "token_url", "phpmyadmin_url");
        if (!url) throw new Error("The server did not return a phpMyAdmin login link. It may not be installed — check the phpMyAdmin status above.");
        window.open(url, "_blank", "noreferrer");
        setMsg({ kind: "ok", text: `phpMyAdmin opened for ${dbName(d)} in a new tab (one-time login link${pick(r, "expires_at", "expires") ? `, expires ${pick(r, "expires_at", "expires")}` : ""}).` });
      } else if (pma?.url) {
        window.open(pma.url, "_blank", "noreferrer");
      } else {
        await loadPma();
        setMsg({ kind: "err", text: pma?.note || "phpMyAdmin URL is not available yet — see the status above." });
      }
    } catch (e) {
      setMsg({ kind: "err", text: isMissing(e)
        ? "This backend has no phpMyAdmin token endpoint yet (POST /databases/{id}/phpmyadmin-token). Use the database credentials in any MySQL client meanwhile."
        : `Opening phpMyAdmin failed: ${errText(e)}` });
    } finally { setBusy(""); }
  }

  async function exportDb(d: DatabaseResource) {
    if (demo) { setMsg({ kind: "err", text: DEMO_TEXT }); return; }
    setBusy(`export-${d.id}`); setMsg(null);
    try {
      const { blob, filename } = await apiDownload(`/api/v1/databases/${encodeURIComponent(d.id)}/export`);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = filename || `${dbName(d)}.sql`;
      document.body.appendChild(a); a.click(); a.remove();
      URL.revokeObjectURL(url);
      setMsg({ kind: "ok", text: `Export downloaded: ${a.download}` });
    } catch (e) {
      setMsg({ kind: "err", text: isMissing(e)
        ? "This backend has no database export endpoint yet (GET /databases/{id}/export). Use Backups to include a MariaDB dump meanwhile."
        : `Export failed: ${errText(e)}` });
    } finally { setBusy(""); }
  }

  async function importDb(e: FormEvent) {
    e.preventDefault();
    if (!importFor) return;
    if (demo) { setMsg({ kind: "err", text: DEMO_TEXT }); return; }
    const file = importFile.current?.files?.[0];
    if (!file) { setMsg({ kind: "err", text: "Choose a .sql (or .sql.gz) file to import first." }); return; }
    setBusy("import"); setMsg(null);
    const send = async (field: string) => {
      const formData = new FormData();
      formData.append(field, file);
      const token = getToken();
      const res = await fetch(`/api/v1/databases/${encodeURIComponent(importFor.id)}/import`, {
        method: "POST", body: formData,
        headers: token && token !== DEMO_TOKEN ? { Authorization: `Bearer ${token}` } : {},
      });
      const text = await res.text();
      let body: Rec = {};
      try { body = asRec(JSON.parse(text)); } catch { /* plain text */ }
      if (!res.ok) throw new ApiError(pick(asRec(body.error), "message") || pick(body, "message") || `Import failed (${res.status})`, res.status);
      return body;
    };
    try {
      let body: Rec;
      try { body = await send("file"); }
      catch (err) { if (!isBadBody(err)) throw err; body = await send("dump"); }
      setMsg({ kind: "ok", text: pick(body, "message") || `Imported ${file.name} into ${dbName(importFor)}.` });
      setImportFor(null);
      await load().catch(() => undefined);
    } catch (err) {
      setMsg({ kind: "err", text: isMissing(err)
        ? "This backend has no database import endpoint yet (POST /databases/{id}/import)."
        : `Import failed: ${errText(err)}` });
    } finally { setBusy(""); }
  }

  const credsText = creds ? `Database: ${creds.name}\nUsername: ${creds.username}\nPassword: ${creds.password}\nHost: localhost\nPort: 3306` : "";

  return (
    <div className="space-y-4">
      {msg && <p role="status" className={msg.kind === "ok" ? okBanner : errBanner}>{msg.text}</p>}
      <StatStrip items={[
        { label: "Databases", value: String(items.length), sub: "MariaDB on this server", icon: "database" },
        { label: "Database users", value: String(new Set(items.map(dbUser).filter(Boolean)).size), sub: "one per site is best", icon: "customers" },
        { label: "phpMyAdmin", value: pma?.status || (loading ? "checking…" : "unknown"), sub: pma?.url ? "one-click login per database" : "see status below", icon: "mysql" },
        { label: "Host", value: "localhost", sub: "port 3306 · local only", icon: "server-stack" },
      ]} />

      <section className={`${card} flex flex-wrap items-center gap-3 px-5 py-4`}>
        <StockIcon slug="mysql" size={36} />
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-extrabold tracking-tight">phpMyAdmin {pma?.status && <Badge tone={statusTone(pma.status)}>{pma.status}</Badge>}</h2>
          <p className={noteCls}>{pma?.note || (pma?.url
            ? "Open phpMyAdmin, or use the per-database button for a one-time signed-in link."
            : "Checking whether phpMyAdmin is installed on this server…")}</p>
        </div>
        <button type="button" className={btnGhost} disabled={busy === "pma" || demo} onClick={() => void loadPma()}>↻ Check status</button>
        <button type="button" className={btnAccent} disabled={busy === "pma" || !!pma?.missing}
          title={pma?.missing ? "Disabled: this backend has no phpMyAdmin endpoint yet" : undefined}
          onClick={() => void openPhpMyAdmin()}>
          {busy === "pma" ? "Opening…" : "Open phpMyAdmin ↗"}</button>
      </section>

      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-extrabold tracking-tight">Create database</h2>
        <p className={`mb-4 ${noteCls}`}>MariaDB database + user on this server. Leave the password blank to generate a strong one — it is shown only once.</p>
        <form onSubmit={create} className="flex flex-wrap items-end gap-3">
          <label className="min-w-[180px] flex-1"><span className={labelCls}>Database name</span>
            <input required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="myapp_db" className={inputCls} /></label>
          <label className="min-w-[180px] flex-1"><span className={labelCls}>Username</span>
            <input required value={form.username} onChange={(e) => setForm({ ...form, username: e.target.value })} placeholder="myapp_user" className={inputCls} /></label>
          <label className="min-w-[180px] flex-1"><span className={labelCls}>Password (optional)</span>
            <input type="text" value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} placeholder="Blank = generate" autoComplete="off" className={inputCls} /></label>
          <button className={btnPrimary} disabled={busy === "create"}>{busy === "create" ? "Creating…" : "Create database"}</button>
        </form>
        {creds && (
          <div className="mt-5 rounded-xl bg-amber-500/10 p-4 ring-1 ring-amber-600/30">
            <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
              <span className="text-[13px] font-bold text-amber-800 dark:text-amber-200">⚠ Save these credentials now — shown only once</span>
              <span className="flex gap-2"><CopyBtn text={credsText} label="Copy credentials" />
                <button type="button" className={btnGhost} onClick={() => setCreds(null)}>I have saved them — hide</button></span>
            </div>
            <pre className="overflow-x-auto whitespace-pre-wrap break-all rounded-lg bg-white/70 p-3 font-mono text-[13px] dark:bg-black/30">{credsText}</pre>
          </div>
        )}
      </section>

      <section className={`${card} overflow-hidden`}>
        <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
          <StockIcon slug="database" size={24} />
          <h2 className="text-[15px] font-extrabold tracking-tight">Your databases</h2>
          <Badge tone="teal">{shown.length} of {items.length}</Badge>
          <span className="ml-auto flex flex-wrap items-center gap-2">
            <SearchInput value={query} onChange={setQuery} placeholder="Search database or user…" />
            <button type="button" className={btnGhost} disabled={demo || loading}
              onClick={async () => { setLoading(true); await load().catch((e) => setMsg({ kind: "err", text: errText(e) })); setLoading(false); }}>
              ↻ Refresh</button>
          </span>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[980px] text-left text-[13.5px]">
            <thead><tr className="border-b border-slate-900/[.06] bg-sand-100/80 text-[11px] font-extrabold uppercase tracking-wider text-slate-500 dark:border-white/10 dark:bg-white/[.04] dark:text-slate-400">
              {["Database", "Username", "Host", "Privileges", "Created", "Actions"].map((c) => <th key={c} className={thCls}>{c}</th>)}
            </tr></thead>
            <tbody>
              {loading ? <tr><td colSpan={6} className="px-5 py-10 text-center text-slate-500">Loading databases…</td></tr>
                : shown.length ? shown.map((d) => {
                  const priv = currentPrivileges(d);
                  return (
                    <tr key={d.id} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                      <td className={`${tdCls} font-bold`}>
                        <span className="flex items-center gap-2"><StockIcon slug="mysql" size={22} />{dbName(d)}</span></td>
                      <td className={`${tdCls} font-mono text-[12.5px]`}>{dbUser(d) || "—"}</td>
                      <td className={tdCls}>{fStr(d, "host") || "localhost"}</td>
                      <td className={tdCls}>{priv.length
                        ? <Badge tone={priv.length === ALL_PRIVILEGES.length ? "green" : "amber"}>{priv.length === ALL_PRIVILEGES.length ? "ALL" : `${priv.length} privileges`}</Badge>
                        : <span className="text-slate-400">not reported</span>}</td>
                      <td className={tdCls}>{fmtDate(d.created_at || fStr(d, "created_at"))}</td>
                      <td className={tdCls}>
                        <div className="flex flex-wrap gap-1.5">
                          <button type="button" className={btnGhost} disabled={busy === `pma-${d.id}`}
                            onClick={() => void openPhpMyAdmin(d)}>{busy === `pma-${d.id}` ? "Opening…" : "phpMyAdmin ↗"}</button>
                          <button type="button" className={btnGhost} onClick={() => { setPasswordFor(d); setNewPassword(""); }}>Change password</button>
                          <button type="button" className={btnGhost} onClick={() => { setPrivFor(d); setPrivs(currentPrivileges(d)); }}>Privileges</button>
                          <button type="button" className={btnGhost} onClick={() => { setRenameFor(d); setRenameForm({ name: dbName(d), username: dbUser(d) }); }}>Rename</button>
                          <button type="button" className={btnGhost} disabled={busy === `export-${d.id}`}
                            onClick={() => void exportDb(d)}>{busy === `export-${d.id}` ? "Exporting…" : "Export ⤓"}</button>
                          <button type="button" className={btnGhost} onClick={() => setImportFor(d)}>Import ⤒</button>
                          <button type="button" className={btnDanger} onClick={() => setDeleteFor(d)}>Delete</button>
                        </div>
                      </td>
                    </tr>
                  );
                }) : (
                  <tr><td colSpan={6} className="px-5 py-10 text-center text-slate-500">
                    {query ? `No database matches “${query.trim()}”.` : "No databases yet. Create your first one above — name, user, done."}
                  </td></tr>
                )}
            </tbody>
          </table>
        </div>
      </section>

      {passwordFor && (
        <Modal title={`Change password — ${dbUser(passwordFor) || dbName(passwordFor)}`}
          sub="Apps using this database user must be updated with the new password (e.g. wp-config.php)." onClose={() => setPasswordFor(null)}>
          <form className="space-y-4" onSubmit={async (e) => {
            e.preventDefault();
            if (demo) { setMsg({ kind: "err", text: DEMO_TEXT }); return; }
            setBusy("db-password"); setMsg(null);
            try {
              const body = newPassword ? { password: newPassword } : {};
              const r = unwrap(await apiRequest(`/api/v1/databases/${encodeURIComponent(passwordFor.id)}/password`, "POST", body));
              const shownPw = pick(r, "password_once", "password", "generated_password") || newPassword;
              setCreds({ name: dbName(passwordFor), username: dbUser(passwordFor), password: shownPw });
              setMsg({ kind: "ok", text: `Password changed for ${dbUser(passwordFor)}. Save it below — shown only once.` });
              setPasswordFor(null);
              await load().catch(() => undefined);
            } catch (err) {
              setMsg({ kind: "err", text: isMissing(err) ? "This backend has no change-password endpoint yet (POST /databases/{id}/password)." : errText(err) });
            } finally { setBusy(""); }
          }}>
            <label className="block"><span className={labelCls}>New password (blank = generate strong one)</span>
              <input type="text" value={newPassword} onChange={(e) => setNewPassword(e.target.value)} className={inputCls}
                placeholder="Blank = generate" autoComplete="off" /></label>
            <div className="flex justify-end gap-2">
              <button type="button" className={btnGhost} onClick={() => setPasswordFor(null)}>Cancel</button>
              <button className={btnPrimary} disabled={busy === "db-password"}>{busy === "db-password" ? "Changing…" : "Change password"}</button>
            </div>
          </form>
        </Modal>
      )}

      {privFor && (
        <Modal wide title={`Privileges — ${dbUser(privFor)} on ${dbName(privFor)}`}
          sub="Tick exactly what this database user may do. Most websites need ALL on their own database only." onClose={() => setPrivFor(null)}>
          <div className="mb-3 flex flex-wrap gap-2">
            <button type="button" className={btnGhost} onClick={() => setPrivs([...ALL_PRIVILEGES])}>Select ALL</button>
            <button type="button" className={btnGhost} onClick={() => setPrivs(["SELECT"])}>Read-only (SELECT)</button>
            <button type="button" className={btnGhost} onClick={() => setPrivs([])}>Select none</button>
            <Badge tone="teal">{privs.length} of {ALL_PRIVILEGES.length} selected</Badge>
          </div>
          <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
            {ALL_PRIVILEGES.map((p) => (
              <label key={p} className={`flex cursor-pointer items-center gap-2.5 rounded-lg px-3 py-2.5 text-[12.5px] font-bold ring-1 transition ${
                privs.includes(p) ? "bg-teal-500/[.07] ring-mint-500/50" : "bg-white ring-slate-900/10 hover:bg-sand-50 dark:bg-white/[.03] dark:ring-white/15"}`}>
                <input type="checkbox" checked={privs.includes(p)} className="h-4 w-4 accent-teal-600"
                  onChange={(e) => setPrivs(e.target.checked ? [...privs, p] : privs.filter((x) => x !== p))} />
                {p}
              </label>
            ))}
          </div>
          <div className="mt-5 flex justify-end gap-2">
            <button type="button" className={btnGhost} onClick={() => setPrivFor(null)}>Cancel</button>
            <button type="button" className={btnPrimary} disabled={busy === "db-privs"} onClick={async () => {
              const ok = await act("db-privs", async () => {
                try {
                  return await apiRequest(`/api/v1/databases/${encodeURIComponent(privFor.id)}/privileges`, "PATCH", { privileges: privs });
                } catch (err) {
                  if (isMissing(err)) throw new Error("This backend has no privileges endpoint yet (PATCH /databases/{id}/privileges).");
                  if (!isBadBody(err)) throw err;
                  return apiRequest(`/api/v1/databases/${encodeURIComponent(privFor.id)}/privileges`, "PATCH", { privileges: privs.join(",") });
                }
              }, `Privileges updated for ${dbUser(privFor)} (${privs.length} granted).`);
              if (ok) setPrivFor(null);
            }}>{busy === "db-privs" ? "Saving…" : "Save privileges"}</button>
          </div>
        </Modal>
      )}

      {renameFor && (
        <Modal title={`Rename / update — ${dbName(renameFor)}`}
          sub="Renaming a database or user breaks apps still using the old names — update their config right after." onClose={() => setRenameFor(null)}>
          <form className="space-y-4" onSubmit={async (e) => {
            e.preventDefault();
            const body: Rec = {};
            if (renameForm.name.trim() && renameForm.name.trim() !== dbName(renameFor)) body.name = renameForm.name.trim();
            if (renameForm.username.trim() && renameForm.username.trim() !== dbUser(renameFor)) body.username = renameForm.username.trim();
            if (!Object.keys(body).length) { setMsg({ kind: "err", text: "Nothing changed — edit the name or username first." }); return; }
            const ok = await act("db-rename", async () => {
              try { return await apiRequest(`/api/v1/databases/${encodeURIComponent(renameFor.id)}`, "PATCH", body); }
              catch (err) {
                if (isMissing(err)) throw new Error("This backend has no database rename endpoint yet (PATCH /databases/{id}).");
                throw err;
              }
            }, `Database updated: ${renameForm.name.trim()} / ${renameForm.username.trim()}.`);
            if (ok) setRenameFor(null);
          }}>
            <label className="block"><span className={labelCls}>Database name</span>
              <input required value={renameForm.name} onChange={(e) => setRenameForm({ ...renameForm, name: e.target.value })} className={inputCls} /></label>
            <label className="block"><span className={labelCls}>Username</span>
              <input required value={renameForm.username} onChange={(e) => setRenameForm({ ...renameForm, username: e.target.value })} className={inputCls} /></label>
            <div className="flex justify-end gap-2">
              <button type="button" className={btnGhost} onClick={() => setRenameFor(null)}>Cancel</button>
              <button className={btnPrimary} disabled={busy === "db-rename"}>{busy === "db-rename" ? "Saving…" : "Save changes"}</button>
            </div>
          </form>
        </Modal>
      )}

      {importFor && (
        <Modal title={`Import into ${dbName(importFor)}`}
          sub="Upload a .sql or .sql.gz dump. Existing tables with the same names may be overwritten — export a backup first." onClose={() => setImportFor(null)}>
          <form className="space-y-4" onSubmit={importDb}>
            <label className="block"><span className={labelCls}>SQL file</span>
              <input ref={importFile} required type="file" accept=".sql,.gz,.sql.gz" className={inputCls} /></label>
            <p className={warnBanner}>⚠ Import runs the SQL as this database user. Only import dumps you trust.</p>
            <div className="flex justify-end gap-2">
              <button type="button" className={btnGhost} disabled={busy === "import"} onClick={() => setImportFor(null)}>Cancel</button>
              <button className={btnPrimary} disabled={busy === "import"}>{busy === "import" ? "Importing…" : "Import SQL"}</button>
            </div>
          </form>
        </Modal>
      )}

      {deleteFor && (
        <ConfirmModal title={`Delete database ${dbName(deleteFor)}?`} confirmLabel="Delete database" busy={busy === "delete"}
          body="The database and its user will be dropped permanently. Export it first (Export button) if you need the data."
          onCancel={() => setDeleteFor(null)}
          onConfirm={async () => {
            if (await act("delete", () => api.deleteDatabase(deleteFor.id), `Database ${dbName(deleteFor)} deleted.`)) setDeleteFor(null);
          }} />
      )}
    </div>
  );
}

/* ===================================================================== */
/* 6. First-login security prompt                                        */
/* ===================================================================== */


const FIRST_LOGIN_KEY = "lirapanel-first-login-security-dismissed:";
/** Clear per-session dismissals (called on sign-out, so the prompt
 *  returns at the next login until the issues are actually fixed). */
export function clearFirstLoginDismissals() {
  try {
    const keys: string[] = [];
    for (let i = 0; i < sessionStorage.length; i++) {
      const k = sessionStorage.key(i);
      if (k?.startsWith(FIRST_LOGIN_KEY)) keys.push(k);
    }
    keys.forEach((k) => sessionStorage.removeItem(k));
  } catch { /* private mode */ }
}

/** Change the signed-in account's login email. Known endpoint first
 *  (PATCH /accounts/{id}), then a dedicated change-email endpoint if the
 *  backend provides one instead. */
export async function changeLoginEmail(accountId: string, email: string): Promise<void> {
  try {
    await api.patchAccount(accountId, { email });
  } catch (e) {
    if (!isBadBody(e) && !isMissing(e)) throw e;
    await apiRequest("/api/v1/auth/change-email", "POST", { email });
  }
}

export function FirstLoginSecurityPrompt({ me, demo, go, onEmailChanged }: {
  me: Account | null; demo: boolean; go: (page: string) => void;
  onEmailChanged?: (email: string) => void;
}) {
  const extra = (me ?? {}) as unknown as Rec;
  const email = (me?.email ?? "").trim().toLowerCase();
  const defaultEmail = email === "admin@example.com";
  const flag = (...keys: string[]) => keys.some((k) => extra[k] === true || extra[k] === "true" || extra[k] === 1);
  const mustPassword = !!me?.must_change_password || flag("must_change_password", "password_must_change", "must_change");
  const mustEmail = flag("must_change_email", "email_must_change");
  const firstLogin = flag("first_login", "is_first_login");
  const triggered = !demo && !!me && (defaultEmail || mustPassword || mustEmail || firstLogin);
  const dismissKey = `${FIRST_LOGIN_KEY}${me?.id || email}`;
  const [dismissed, setDismissed] = useState<boolean>(() => {
    try { return sessionStorage.getItem(dismissKey) === "1"; } catch { return false; }
  });
  const [modalOpen, setModalOpen] = useState(true);
  const [newEmail, setNewEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ kind: "ok" | "err"; text: string } | null>(null);
  /* After the email is fixed the trigger flags clear and this component
   * would unmount instantly — taking the success message and the
   * password/2FA next steps with it. Keep it up until dismissed. */
  const [emailDone, setEmailDone] = useState(false);

  // A different account signing in (same tab) gets its own prompt state.
  useEffect(() => {
    try { setDismissed(sessionStorage.getItem(dismissKey) === "1"); } catch { setDismissed(false); }
    setModalOpen(true);
    setMsg(null);
    setEmailDone(false);
  }, [dismissKey]);

  if ((!triggered && !emailDone) || dismissed) return null;

  const reasons: string[] = [
    ...(defaultEmail ? [`You are signed in with the default admin email admin@example.com — anyone who knows the installer defaults will try it first.`] : []),
    ...(mustEmail && !defaultEmail ? ["Your account is flagged: the login email must be changed."] : []),
    ...(mustPassword ? ["Your account is flagged: the password must be changed (it may be a generated/default password)."] : []),
    ...(firstLogin && !defaultEmail && !mustPassword && !mustEmail ? ["This looks like a first login — secure the account before adding customers or websites."] : []),
  ];
  const dismiss = () => {
    try { sessionStorage.setItem(dismissKey, "1"); } catch { /* ignore */ }
    setDismissed(true);
    setModalOpen(false);
  };
  const goAndClose = (page: string) => { setModalOpen(false); go(page); };

  async function saveEmail(e: FormEvent) {
    e.preventDefault();
    const value = newEmail.trim().toLowerCase();
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value) || value === "admin@example.com") {
      setMsg({ kind: "err", text: "Enter your real email address (not admin@example.com) — it is used for sign-in and certificate/security notices." });
      return;
    }
    if (!me) return;
    setBusy(true); setMsg(null);
    try {
      await changeLoginEmail(me.id, value);
      setEmailDone(true);
      onEmailChanged?.(value);
      setMsg({ kind: "ok", text: `Login email changed to ${value}. Use it next time you sign in. Now change the password and enable 2FA below.` });
      setNewEmail("");
    } catch (err) {
      setMsg({ kind: "err", text: `Changing the email failed: ${errText(err)}` });
    } finally { setBusy(false); }
  }

  const checklist = (
    <ul className="space-y-2.5 text-[13.5px]">
      <li className="flex flex-wrap items-center gap-2">
        <StockIcon slug="email-at" size={24} />
        <span className="min-w-0 flex-1"><b>1. Change login email</b> — currently <span className="font-mono font-bold">{me?.email}</span></span>
      </li>
      <li className="flex flex-wrap items-center gap-2">
        <StockIcon slug="locked" size={24} />
        <span className="min-w-0 flex-1"><b>2. Change password</b> — use a long, unique password{mustPassword ? " (required for this account)" : ""}.</span>
        <button type="button" className={btnGhost} onClick={() => goAndClose("settings:general")}>Change password →</button>
      </li>
      <li className="flex flex-wrap items-center gap-2">
        <StockIcon slug="key" size={24} />
        <span className="min-w-0 flex-1"><b>3. Enable two-factor authentication (2FA)</b> — a code from your phone in addition to the password.</span>
        <button type="button" className={btnGhost} onClick={() => goAndClose("security:2fa")}>Enable 2FA →</button>
      </li>
    </ul>
  );

  return (
    <>
      <div role="alert" className="mx-auto mt-4 flex w-full max-w-[1480px] flex-wrap items-center gap-3 px-4 sm:px-6">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-3 rounded-2xl bg-amber-500/10 px-4 py-3 ring-1 ring-amber-600/35">
          <StockIcon slug="shield" size={32} />
          <p className="min-w-0 flex-1 text-[13.5px] leading-relaxed text-amber-900 dark:text-amber-100">
            <b>Secure your admin account.</b> {reasons[0] ?? "Login email updated — now change the password and enable 2FA."}
          </p>
          <span className="flex flex-wrap gap-2">
            <button type="button" className={btnPrimary} onClick={() => setModalOpen(true)}>Secure account</button>
            <button type="button" className={btnGhost} onClick={() => go("settings:general")}>Change email / password</button>
            <button type="button" className={btnGhost} onClick={() => go("security:2fa")}>Enable 2FA</button>
            <button type="button" className={btnGhost} onClick={dismiss} title="Hide for this session only — it returns at your next login until fixed">
              Remind me next login
            </button>
          </span>
        </div>
      </div>

      {modalOpen && (
        <Modal title="🔒 First-login security check"
          sub="Take one minute to secure this account before using the panel for real work."
          onClose={() => setModalOpen(false)}>
          <div className="space-y-4">
            {reasons.map((r) => <p key={r} className={warnBanner}>⚠ {r}</p>)}
            {msg && <p role="status" className={msg.kind === "ok" ? okBanner : errBanner}>{msg.text}</p>}
            {checklist}
            <form onSubmit={saveEmail} className="flex flex-wrap items-end gap-2 border-t border-slate-900/5 pt-4 dark:border-white/10">
              <label className="min-w-[220px] flex-1"><span className={labelCls}>New login email</span>
                <input type="email" required value={newEmail} onChange={(e) => setNewEmail(e.target.value)}
                  className={inputCls} placeholder="you@yourdomain.com" autoComplete="email" /></label>
              <button className={btnAccent} disabled={busy}>{busy ? "Saving…" : "Save email"}</button>
            </form>
            <div className="flex flex-wrap items-center gap-2">
              <p className={`min-w-0 flex-1 ${noteCls}`}>
                Dismissing hides this for the current session only — it comes back at your next login
                until the default email / must-change flags are gone.
              </p>
              <button type="button" className={btnGhost} onClick={dismiss}>Remind me next login</button>
              <button type="button" className={btnPrimary} onClick={() => setModalOpen(false)}>Continue to panel</button>
            </div>
          </div>
        </Modal>
      )}
    </>
  );
}
