// SPDX-License-Identifier: AGPL-3.0-only
// rc21/rc22: stylish modern login screens — PanelLogin + WebmailLogin.
//
// Salman (rc21): the panel login page must be more stylish/modern, with a
// clear Webmail Login link on it, and the webmail login page must look
// like a proper hosting-panel login (matching design), not a bare form.
//
// Routing (wired in App.tsx): while unauthenticated, hash #webmail-login
// (or #webmail) shows WebmailLogin; anything else shows PanelLogin.
//
// Backend contracts:
//   POST /api/v1/auth/login            {email,password,totp_code?}
//     -> {token,user}; error code "totp_required" asks for the 2FA code.
//   GET  /api/v1/public/webmail        -> installed/status note (rc21 backend)
//   POST /api/v1/public/webmail/login  {email,password}
//     -> {ok,redirect_url} or an error envelope {error:{message,code}}.
//   GET  /api/v1/branding              -> white-label name / login message.
// Salman rc21: NO forgot-password link and NO 2FA field on the clean
// login page (email + password + Webmail link only). 2FA is enabled
// inside the panel; only after credentials submit, if the account has
// 2FA on, does the next step ask for the code.
//
// rc22 (Salman): NO demo preview on the login page at all — no
// demo section, no demo role buttons. If the API is offline,
// sign-in simply shows an honest connection error.
//
// rc24 (Salman): admin signs in only on HTTPS port 2087, customer /
// reseller only on HTTPS port 2083. PanelLogin reads window.location.port
// to label itself and link to the other port; a backend
// "wrong_panel_port" error is rendered with a clickable link to the
// correct sign-in URL (parsed from the backend message when present).
//
// Light/day theme is the default everywhere (hero included — no mixed
// theme); dark applies to the whole screen only when the user selects it.
// No CDN / external assets: icons come from the self-hosted sprite,
// the logo and small glyphs are handwritten inline SVG.
import { useEffect, useState, type FormEvent, type KeyboardEvent, type ReactNode } from "react";
import { api, ApiError, setToken } from "./api";
import { brand, normalizePanelVersion } from "./config/brand";
import { LanguageSelector, useI18n } from "./i18n";
import { StockIcon } from "./stock-icons";
import { Spinner, errText } from "./ui";

/* ===================================================================== */
/* Shared bits                                                           */
/* ===================================================================== */

const REMEMBER_PANEL_KEY = "lirapanel-remember-email";
const REMEMBER_WEBMAIL_KEY = "lirapanel-remember-webmail-email";

function rememberedEmail(key: string): string {
  try { return localStorage.getItem(key) ?? ""; } catch { return ""; }
}
function storeRememberedEmail(key: string, email: string | null) {
  try {
    if (email) localStorage.setItem(key, email);
    else localStorage.removeItem(key);
  } catch { /* private mode: remembering is best-effort, email only */ }
}

/** White-label branding for the login screens (name + login message).
 *  Falls back to the build-time brand when the API is offline; a backend
 *  still reporting the old working name must not resurrect it. */
function useLoginBrand(): { name: string; loginMessage: string; version: string } {
  const [state, setState] = useState({ name: brand.name, loginMessage: "", version: brand.version });
  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const res = await fetch("/api/v1/branding");
        if (!res.ok) return;
        const d = ((await res.json()) as { data?: Record<string, unknown> })?.data ?? {};
        const clean = (v: unknown) => {
          const s = typeof v === "string" ? v.trim() : "";
          return s === "VeloPanel" ? brand.name : s;
        };
        if (cancelled) return;
        setState({
          name: clean(d.logo_text) || clean(d.panel_name) || brand.name,
          loginMessage: typeof d.login_message === "string" ? d.login_message.trim() : "",
          // Same single version source as the panel (API panel_version,
          // validated, brand.version fallback).
          version: normalizePanelVersion(d.panel_version),
        });
      } catch { /* offline/demo: keep build-time brand */ }
    })();
    return () => { cancelled = true; };
  }, []);
  return state;
}

function BrandMark({ name, light = false }: { name: string; light?: boolean }) {
  return (
    <span className="flex items-center gap-2.5">
      <img src="/lirapanel-icon.png" alt="" aria-hidden className="h-11 w-11 shrink-0 object-contain" />
      <span className="min-w-0 leading-tight">
        <span className={`block truncate text-[18px] font-extrabold tracking-tight ${light ? "text-white" : "text-ink dark:text-white"}`}>
          {name}
        </span>
        <span className="block text-[11px] font-bold uppercase tracking-[.14em] text-pine-700 dark:text-mint-400">
          {brand.subtitle}
        </span>
      </span>
    </span>
  );
}

function ThemeToggle({ dark, setDark }: { dark: boolean; setDark: (d: boolean) => void }) {
  return (
    <button
      type="button"
      onClick={() => setDark(!dark)}
      aria-label={dark ? "Switch to light mode" : "Switch to dark mode"}
      title={dark ? "Switch to light mode" : "Switch to dark mode"}
      className="grid h-9 w-9 shrink-0 place-items-center rounded-lg bg-white text-slate-600 ring-1 ring-slate-900/10 transition hover:bg-sand-100 hover:text-ink dark:bg-white/[.04] dark:text-slate-300 dark:ring-white/15 dark:hover:bg-white/10 dark:hover:text-white"
    >
      {dark ? (
        <svg viewBox="0 0 24 24" className="h-[18px] w-[18px]" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" aria-hidden>
          <circle cx="12" cy="12" r="4" />
          <path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" />
        </svg>
      ) : (
        <svg viewBox="0 0 24 24" className="h-[18px] w-[18px]" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
          <path d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8z" />
        </svg>
      )}
    </button>
  );
}

function EyeIcon({ open }: { open: boolean }) {
  return open ? (
    <svg viewBox="0 0 24 24" className="h-5 w-5" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M2.5 12S6 5 12 5s9.5 7 9.5 7-3.5 7-9.5 7-9.5-7-9.5-7z" />
      <circle cx="12" cy="12" r="3" />
    </svg>
  ) : (
    <svg viewBox="0 0 24 24" className="h-5 w-5" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M3 3l18 18" />
      <path d="M10.6 5.2A9.8 9.8 0 0 1 12 5c6 0 9.5 7 9.5 7a17.6 17.6 0 0 1-3 3.9M6.6 6.9A16.9 16.9 0 0 0 2.5 12S6 19 12 19c1.5 0 2.9-.4 4.1-1" />
      <path d="M9.9 9.9a3 3 0 0 0 4.2 4.2" />
    </svg>
  );
}

const fieldCls =
  "w-full rounded-xl bg-white py-3 pl-11 pr-11 text-[14.5px] text-ink ring-1 ring-slate-900/10 outline-none placeholder:text-slate-400 focus:ring-2 focus:ring-mint-500 dark:bg-white/[.05] dark:text-slate-100 dark:ring-white/15 dark:placeholder:text-slate-500";
const labelCls = "mb-1.5 block text-[13px] font-bold text-ink dark:text-slate-200";
const primaryBtnCls =
  "flex w-full items-center justify-center gap-2 rounded-xl bg-pine-700 py-3 text-[15px] font-extrabold text-white shadow-[0_10px_24px_-10px_rgba(17,102,90,.75)] transition hover:-translate-y-px hover:bg-pine-600 disabled:translate-y-0 disabled:opacity-60 dark:bg-mint-500 dark:text-[#06231f] dark:hover:bg-mint-400";
const secondaryBtnCls =
  "flex w-full items-center justify-center gap-2.5 rounded-xl bg-sand-50 px-4 py-3 text-[14.5px] font-extrabold text-pine-800 ring-1 ring-pine-700/25 transition hover:-translate-y-px hover:bg-mint-400/10 hover:ring-pine-700/45 dark:bg-white/[.04] dark:text-mint-400 dark:ring-mint-400/30 dark:hover:bg-white/[.08]";

function FieldIcon({ slug }: { slug: string }) {
  return (
    <span className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2" aria-hidden>
      <StockIcon slug={slug} size={22} />
    </span>
  );
}

function PasswordField({
  id, label, value, onChange, autoComplete = "current-password", placeholder,
  headerRight, hint,
}: {
  id: string; label: string; value: string; onChange: (v: string) => void;
  autoComplete?: string; placeholder?: string; headerRight?: ReactNode; hint?: ReactNode;
}) {
  const [show, setShow] = useState(false);
  const [caps, setCaps] = useState(false);
  const checkCaps = (e: KeyboardEvent<HTMLInputElement>) => {
    try { setCaps(e.getModifierState("CapsLock")); } catch { /* older browser */ }
  };
  return (
    <div>
      <div className="mb-1.5 flex items-center justify-between gap-3">
        <label htmlFor={id} className="text-[13px] font-bold text-ink dark:text-slate-200">{label}</label>
        {headerRight}
      </div>
      <div className="relative">
        <FieldIcon slug="locked" />
        <input
          id={id} name={id} type={show ? "text" : "password"} required value={value}
          onChange={(e) => onChange(e.target.value)}
          onKeyDown={checkCaps} onKeyUp={checkCaps} onBlur={() => setCaps(false)}
          autoComplete={autoComplete} placeholder={placeholder} className={fieldCls}
        />
        <button
          type="button" onClick={() => setShow((v) => !v)}
          aria-label={show ? "Hide password" : "Show password"}
          aria-pressed={show} title={show ? "Hide password" : "Show password"}
          className="absolute right-1.5 top-1/2 grid h-9 w-9 -translate-y-1/2 place-items-center rounded-lg text-slate-400 transition hover:bg-sand-100 hover:text-ink dark:hover:bg-white/10 dark:hover:text-white"
        >
          <EyeIcon open={show} />
        </button>
      </div>
      {caps && (
        <p className="mt-1.5 text-[12px] font-semibold text-amber-700 dark:text-amber-300">
          Caps Lock is on — passwords are case-sensitive.
        </p>
      )}
      {hint}
    </div>
  );
}

function Alert({ kind, children }: { kind: "err" | "info" | "ok"; children: ReactNode }) {
  const tones = {
    err: "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300",
    info: "bg-teal-500/10 text-teal-800 ring-teal-600/25 dark:text-teal-200",
    ok: "bg-emerald-500/10 text-emerald-800 ring-emerald-600/25 dark:text-emerald-200",
  } as const;
  return (
    <p role={kind === "err" ? "alert" : "status"} className={`rounded-xl px-4 py-3 text-[13px] font-medium leading-relaxed ring-1 ${tones[kind]}`}>
      {children}
    </p>
  );
}

interface HeroFeature { icon: string; title: string; text: string }
interface HeroBadge { icon: string; text: string }

/** Decorative mini dashboard / mailbox preview (pure CSS, no fake data —
 *  bars and tiles only, hidden from assistive tech). */
function HeroPreview({ variant }: { variant: "panel" | "webmail" }) {
  const tiles = variant === "panel"
    ? ["laptop", "globe", "email-at", "folder", "database", "docker", "shield"]
    : ["inbox", "mail-incoming", "mail-forward", "outbox", "postbox", "mailbox", "shield"];
  return (
    <div aria-hidden className="mt-9 hidden max-w-[520px] overflow-hidden rounded-2xl bg-white shadow-[0_24px_48px_-24px_rgba(11,20,36,.35)] ring-1 ring-slate-900/[.07] dark:bg-white/[.04] dark:ring-white/10 xl:block">
      <div className="flex items-center gap-1.5 border-b border-slate-900/[.06] px-4 py-2.5 dark:border-white/10">
        <span className="h-2.5 w-2.5 rounded-full bg-red-400" />
        <span className="h-2.5 w-2.5 rounded-full bg-amber-400" />
        <span className="h-2.5 w-2.5 rounded-full bg-emerald-400" />
        <span className="ml-3 h-4 flex-1 rounded-md bg-sand-100 dark:bg-white/[.07]" />
      </div>
      <div className="flex gap-4 p-4">
        <div className="hidden w-[92px] shrink-0 space-y-2 sm:block">
          {[0, 1, 2, 3, 4].map((i) => (
            <div key={i} className={`h-6 rounded-lg ${i === 0 ? "bg-mint-400/25 ring-1 ring-mint-500/40" : "bg-sand-100 dark:bg-white/[.06]"}`} />
          ))}
        </div>
        <div className="min-w-0 flex-1">
          <div className="grid grid-cols-7 gap-1.5">
            {tiles.map((slug) => (
              <span key={slug} className="grid aspect-square place-items-center rounded-lg bg-sand-50 ring-1 ring-slate-900/[.05] dark:bg-white/[.05] dark:ring-white/10">
                <StockIcon slug={slug} size={22} />
              </span>
            ))}
          </div>
          <div className="mt-3 flex h-[52px] items-end gap-1.5 rounded-lg bg-sand-50 px-3 pb-2.5 pt-2 ring-1 ring-slate-900/[.05] dark:bg-white/[.05] dark:ring-white/10">
            {[38, 55, 44, 68, 58, 82, 72, 95, 84, 100].map((h, i) => (
              <span key={i} className={`flex-1 rounded-sm ${i % 3 === 2 ? "bg-amber-400/80" : "bg-mint-500/70"}`} style={{ height: `${h}%` }} />
            ))}
          </div>
        </div>
      </div>
    </div>
  );
}

function AuthShell({
  dark, setDark, variant, brandName, version = brand.version, eyebrow, headline, copy, features, badges, children,
}: {
  dark: boolean; setDark: (d: boolean) => void; variant: "panel" | "webmail";
  brandName: string; version?: string; eyebrow: string; headline: ReactNode; copy: string;
  features: HeroFeature[]; badges: HeroBadge[]; children: ReactNode;
}) {
  return (
    <div className="grid min-h-dvh bg-sand-50 text-ink dark:bg-[#0d1626] dark:text-slate-100 lg:grid-cols-[1.05fr_.95fr]">
      {/* ---- hero (light by default, dark only on user choice) ---- */}
      <section className="relative overflow-hidden bg-[#e9f4f1] px-5 pb-6 pt-5 dark:bg-[#0b1424] sm:px-8 lg:flex lg:flex-col lg:px-12 lg:py-9 xl:px-16">
        <div aria-hidden className="pointer-events-none absolute -right-44 -top-44 h-[460px] w-[460px] rounded-full bg-mint-400/[.16] dark:bg-mint-400/[.07]" />
        <div aria-hidden className="pointer-events-none absolute -bottom-56 -left-40 h-[420px] w-[420px] rounded-full bg-amber-400/[.12] dark:bg-amber-400/[.05]" />
        <div aria-hidden className="pointer-events-none absolute right-10 top-24 hidden h-24 w-24 rounded-full ring-[14px] ring-pine-700/[.07] dark:ring-mint-400/10 lg:block" />

        <div className="relative">
          <BrandMark name={brandName} />
        </div>

        <div className="relative mt-5 max-w-[560px] lg:my-auto lg:py-8">
          <p className="text-[11.5px] font-extrabold uppercase tracking-[.22em] text-pine-700 dark:text-mint-400">
            {eyebrow}
          </p>
          <h1 className="mt-2.5 text-[27px] font-extrabold leading-[1.1] tracking-tight text-pine-950 dark:text-white sm:mt-3 sm:text-[40px] sm:leading-[1.08] xl:text-[46px]">
            {headline}
          </h1>
          <p className="mt-4 hidden max-w-[500px] text-[15px] leading-relaxed text-slate-600 dark:text-white/65 sm:block">
            {copy}
          </p>

          <ul className="mt-7 hidden gap-3 sm:grid sm:grid-cols-2 lg:grid">
            {features.map((f) => (
              <li key={f.title} className="flex gap-3 rounded-2xl bg-white/80 p-3.5 ring-1 ring-slate-900/[.05] dark:bg-white/[.04] dark:ring-white/10">
                <StockIcon slug={f.icon} size={34} />
                <span className="min-w-0">
                  <span className="block text-[13.5px] font-extrabold leading-tight text-ink dark:text-white">{f.title}</span>
                  <span className="mt-0.5 block text-[12.5px] leading-snug text-slate-500 dark:text-white/55">{f.text}</span>
                </span>
              </li>
            ))}
          </ul>

          <HeroPreview variant={variant} />

          <ul className="mt-5 flex flex-wrap gap-2 lg:mt-7" aria-label="Security and licence">
            {badges.map((b) => (
              <li key={b.text} className="flex items-center gap-1.5 rounded-full bg-white/85 py-1.5 pl-2 pr-3 text-[12px] font-bold text-pine-800 ring-1 ring-pine-700/15 dark:bg-white/[.05] dark:text-mint-400 dark:ring-mint-400/25">
                <StockIcon slug={b.icon} size={18} />
                {b.text}
              </li>
            ))}
          </ul>
        </div>

        <p className="relative mt-7 hidden text-[12px] font-medium text-slate-500 dark:text-white/40 lg:block">
          {brandName} {brand.subtitle} v{version} · {brand.milestone} · {brand.tagline}
        </p>
      </section>

      {/* ---- sign-in card ---- */}
      <section className="flex items-start justify-center px-4 py-6 sm:px-6 sm:py-9 lg:items-center lg:py-8">
        <div className="rise w-full max-w-[450px]">
          <div className="mb-4 flex items-center justify-end gap-2">
            <LanguageSelector compact />
            <ThemeToggle dark={dark} setDark={setDark} />
          </div>
          <div className="rounded-3xl bg-white p-6 shadow-[0_1px_2px_rgba(16,24,40,.06),0_28px_56px_-28px_rgba(16,24,40,.35)] ring-1 ring-slate-900/[.07] dark:bg-[#121c2e] dark:shadow-none dark:ring-white/10 sm:p-7">
            {children}
          </div>
          <p className="mt-4 text-center text-[12px] font-medium text-slate-400 dark:text-slate-500">
            {brandName} {brand.subtitle} v{version} · AGPL-3.0 open source
          </p>
        </div>
      </section>
    </div>
  );
}

function CardHeader({ icon, title, sub }: { icon: string; title: string; sub: string }) {
  return (
    <div className="flex items-start gap-3.5">
      <span className="grid h-12 w-12 shrink-0 place-items-center rounded-2xl bg-mint-400/15 ring-1 ring-mint-500/30">
        <StockIcon slug={icon} size={32} />
      </span>
      <span className="min-w-0">
        <h2 className="text-[24px] font-extrabold leading-tight tracking-tight text-ink dark:text-white">{title}</h2>
        <p className="mt-1 text-[13.5px] leading-relaxed text-slate-500 dark:text-slate-400">{sub}</p>
      </span>
    </div>
  );
}

function RememberRow({
  id, checked, onChange, label, children,
}: {
  id: string; checked: boolean; onChange: (v: boolean) => void; label: string; children?: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-2">
      <label htmlFor={id} className="flex cursor-pointer items-center gap-2 text-[13px] font-semibold text-slate-600 dark:text-slate-300">
        <input
          id={id} type="checkbox" checked={checked}
          onChange={(e) => onChange(e.target.checked)}
          className="h-4 w-4 shrink-0 accent-[#11665a]"
        />
        {label}
      </label>
      {children}
    </div>
  );
}

/* ===================================================================== */
/* Panel login                                                           */
/* ===================================================================== */

/** rc24 port split: admin = 2087, customer/reseller = 2083 (both HTTPS).
 *  Any other port (demo, panel domain on 443, dev server) is "generic":
 *  no role is assumed and both sign-in links are offered. */
const ADMIN_PORT = "2087";
const USER_PORT = "2083";
type PanelPortKind = "admin" | "user" | "generic";

function panelPortKind(): PanelPortKind {
  if (typeof window === "undefined") return "generic";
  if (window.location.port === ADMIN_PORT) return "admin";
  if (window.location.port === USER_PORT) return "user";
  return "generic";
}

/** https://<current hostname>:<port>/ — hostname only, never the path,
 *  query or hash, so the cross-port link lands on that port's login. */
function panelPortUrl(port: string): string {
  if (typeof window === "undefined" || !window.location.hostname) return "";
  const host = window.location.hostname;
  const bracketed = host.includes(":") && !host.startsWith("[") ? `[${host}]` : host;
  return `https://${bracketed}:${port}/`;
}

/** Correct sign-in URL for a "wrong_panel_port" error: prefer the URL the
 *  backend put in its message; on a known panel port the account belongs
 *  on the opposite one; on a generic port fall back to the port the
 *  message names. "" if none is known. */
function wrongPortUrl(message: string, kind: PanelPortKind): string {
  const match = message.match(/https?:\/\/[^\s"'<>]+/i);
  if (match) {
    const candidate = match[0].replace(/[).,;:]+$/, "");
    try {
      const parsed = new URL(candidate);
      if (parsed.protocol === "https:" || parsed.protocol === "http:") return parsed.href;
    } catch { /* fall through to constructing the URL */ }
  }
  if (kind === "admin") return panelPortUrl(USER_PORT);
  if (kind === "user") return panelPortUrl(ADMIN_PORT);
  if (message.includes(ADMIN_PORT)) return panelPortUrl(ADMIN_PORT);
  if (message.includes(USER_PORT)) return panelPortUrl(USER_PORT);
  return "";
}

export function PanelLogin({ dark, setDark, onLogin }: {
  dark: boolean; setDark: (d: boolean) => void;
  onLogin: () => void;
}) {
  const { t } = useI18n();
  const { name: brandName, loginMessage, version: panelVersion } = useLoginBrand();
  const [email, setEmail] = useState(() => rememberedEmail(REMEMBER_PANEL_KEY));
  const [remember, setRemember] = useState(() => rememberedEmail(REMEMBER_PANEL_KEY) !== "");
  const [password, setPassword] = useState("");
  const [totp, setTotp] = useState("");
  const [needsTotp, setNeedsTotp] = useState(false);
  const [error, setError] = useState("");
  /* rc24: account tried the wrong port — keep the backend message plus a
   * clickable correct-port URL instead of a plain error string. */
  const [wrongPort, setWrongPort] = useState<{ message: string; href: string } | null>(null);
  const [busy, setBusy] = useState(false);

  const portKind = panelPortKind();
  const adminUrl = panelPortUrl(ADMIN_PORT);
  const userUrl = panelPortUrl(USER_PORT);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy(true); setError(""); setWrongPort(null);
    try {
      const res = await api.login(email.trim(), password, needsTotp ? totp.trim() : undefined);
      storeRememberedEmail(REMEMBER_PANEL_KEY, remember ? email.trim() : null);
      setToken(res.token);
      onLogin();
    } catch (err) {
      if (err instanceof ApiError && err.code === "wrong_panel_port") {
        const message = errText(err);
        setWrongPort({ message, href: wrongPortUrl(message, portKind) });
      } else if (err instanceof ApiError && err.code === "totp_required") {
        setNeedsTotp(true);
        setError("Enter the 6-digit code from your authenticator app, or a saved recovery code.");
      } else {
        setError(errText(err));
      }
    } finally { setBusy(false); }
  }


  return (
    <AuthShell
      dark={dark} setDark={setDark} variant="panel" brandName={brandName} version={panelVersion}
      eyebrow={portKind === "admin" ? "Admin sign in"
        : portKind === "user" ? "Customer / reseller sign in"
        : "Hosting control panel"}
      headline={<>Your server.<br />One dashboard.<br /><span className="text-pine-700 dark:text-mint-400">Under your control.</span></>}
      copy={`${brandName} is the open-source hosting control panel — websites, PHP, SSL, databases, email, files, backups and monitoring for your VPS, managed from a single dashboard.`}
      features={[
        { icon: "laptop", title: "Websites, PHP & SSL", text: "Nginx sites, PHP versions and free certificates" },
        { icon: "mailbox", title: "Email & webmail", text: "Mailboxes, DKIM/SPF/DMARC and WebMail" },
        { icon: "database", title: "Files & databases", text: "File manager, MariaDB and phpMyAdmin" },
        { icon: "chart-up", title: "Backups & monitoring", text: "Scheduled backups, cron and service health" },
      ]}
      badges={[
        { icon: "key", text: "Two-factor (2FA) ready" },
        { icon: "locked-key", text: "Argon2id password hashing" },
        { icon: "scroll", text: "AGPL-3.0 open source" },
      ]}
    >
      <CardHeader
        icon="shield"
        title={needsTotp ? "Two-factor verification" : t("dash.welcomeBack")}
        sub={needsTotp
          ? "Your account has 2FA enabled inside the panel. Enter the code to finish signing in."
          : portKind === "admin"
            ? `Admin sign in — the ${brandName} server admin only, on port ${ADMIN_PORT}.`
            : portKind === "user"
              ? `Customer / reseller sign in — your hosting account, on port ${USER_PORT}.`
              : `Sign in to your ${brandName} panel — admin, reseller or customer.`}
      />

      {loginMessage && <div className="mt-5"><Alert kind="info">{loginMessage}</Alert></div>}

      <form onSubmit={submit} className="mt-5 space-y-4">
        {!needsTotp && (<>
        <div>
          <label htmlFor="panel-email" className={labelCls}>Username or email</label>
          <div className="relative">
            <FieldIcon slug="email-at" />
            <input
              id="panel-email" name="email" type="text" required value={email}
              onChange={(e) => setEmail(e.target.value)}
              placeholder={portKind === "user" ? "you@yourdomain.com" : "admin"}
              autoComplete="username" autoFocus={!email}
              className={fieldCls}
            />
          </div>
        </div>

        <PasswordField
          id="panel-password" label="Password" value={password} onChange={setPassword}
          placeholder="Your panel password"
        />


        </>)}
        {needsTotp && (
          <div>
            <label htmlFor="panel-totp" className={labelCls}>Two-factor code</label>
            <div className="relative">
              <FieldIcon slug="key" />
              <input
                id="panel-totp" name="totp" required value={totp} autoFocus
                onChange={(e) => setTotp(e.target.value)}
                placeholder="123456 or recovery code" autoComplete="one-time-code"
                className={`${fieldCls} font-mono tracking-widest`}
              />
            </div>
            <p className="mt-1.5 text-[12px] text-slate-500 dark:text-slate-400">
              From your authenticator app. A saved recovery code works too.
            </p>
          </div>
        )}

        {!needsTotp && (
          <RememberRow
            id="panel-remember" checked={remember} onChange={setRemember}
            label="Remember my username/email on this device"
          />
        )}

        {error && <Alert kind={needsTotp && error.startsWith("Enter the 6-digit") ? "info" : "err"}>{error}</Alert>}
        {wrongPort && (
          <Alert kind="err">
            <span className="block">
              {wrongPort.href
                ? wrongPort.message.replace(/https?:\/\/[^\s"'<>]+/gi, "")
                    .replace(/\s+/g, " ").replace(/\s*[:\-–—]\s*$/, "").trim()
                  || "This account must sign in on the other panel port."
                : wrongPort.message}
            </span>
            {wrongPort.href && (
              <a href={wrongPort.href}
                className="mt-1.5 inline-block break-all font-extrabold text-pine-800 underline underline-offset-2 hover:text-pine-700 dark:text-mint-400 dark:hover:text-mint-300">
                Sign in here: {wrongPort.href} →
              </a>
            )}
          </Alert>
        )}

        <button type="submit" disabled={busy} className={primaryBtnCls}>
          {busy && <Spinner />}
          {busy ? `${t("common.signIn")}…` : needsTotp ? "✓ Verify code & sign in" : t("common.signIn")}
        </button>
        {needsTotp && (
          <button type="button" className="w-full text-center text-[13px] font-bold text-pine-700 hover:underline dark:text-mint-400"
            onClick={() => { setNeedsTotp(false); setTotp(""); setError(""); setWrongPort(null); }}>
            ← Back to login
          </button>
        )}
      </form>

      <p className="mt-4 text-[12.5px] leading-relaxed text-slate-500 dark:text-slate-400">
        {portKind === "admin"
          ? <>Admin only on this port ({ADMIN_PORT}): use the credentials printed by the installer.
              Customer and reseller accounts cannot sign in here.</>
          : portKind === "user"
            ? <>Customers and resellers only on this port ({USER_PORT}): use the email/password
                from your host. The server admin cannot sign in here.</>
            : <>Customers and resellers: use the email/password from your host.
                Admin: the credentials printed by the installer.</>}
      </p>

      {/* rc24: cross-port sign-in link(s) */}
      {portKind === "admin" && userUrl && (
        <p className="mt-3 text-center">
          <a href={userUrl}
            className="inline-block rounded-xl bg-sand-50 px-4 py-2.5 text-[13.5px] font-extrabold text-pine-800 ring-1 ring-pine-700/25 transition hover:bg-mint-400/10 hover:ring-pine-700/45 dark:bg-white/[.04] dark:text-mint-400 dark:ring-mint-400/30 dark:hover:bg-white/[.08]">
            Customer / reseller? Sign in on port {USER_PORT} →
          </a>
        </p>
      )}
      {portKind === "user" && adminUrl && (
        <p className="mt-3 text-center">
          <a href={adminUrl}
            className="inline-block rounded-xl bg-sand-50 px-4 py-2.5 text-[13.5px] font-extrabold text-pine-800 ring-1 ring-pine-700/25 transition hover:bg-mint-400/10 hover:ring-pine-700/45 dark:bg-white/[.04] dark:text-mint-400 dark:ring-mint-400/30 dark:hover:bg-white/[.08]">
            Admin? Sign in on port {ADMIN_PORT} →
          </a>
        </p>
      )}
      {portKind === "generic" && (adminUrl || userUrl) && (
        <p className="mt-3 flex flex-wrap items-center justify-center gap-x-4 gap-y-1.5 text-center text-[12.5px] font-bold">
          {adminUrl && (
            <a href={adminUrl} className="text-pine-700 underline-offset-2 hover:underline dark:text-mint-400">
              Admin? Sign in on port {ADMIN_PORT} →
            </a>
          )}
          {userUrl && (
            <a href={userUrl} className="text-pine-700 underline-offset-2 hover:underline dark:text-mint-400">
              Customer / reseller? Sign in on port {USER_PORT} →
            </a>
          )}
        </p>
      )}

      <div className="my-4 flex items-center gap-3" aria-hidden>
        <span className="h-px flex-1 bg-slate-900/[.07] dark:bg-white/10" />
        <span className="text-[11px] font-extrabold uppercase tracking-[.18em] text-slate-400">or</span>
        <span className="h-px flex-1 bg-slate-900/[.07] dark:bg-white/10" />
      </div>

      <a href="#webmail-login" className={secondaryBtnCls}>
        <StockIcon slug="mailbox" size={26} />
        Open WebMail
        <span aria-hidden className="text-[16px] leading-none">→</span>
      </a>
      <p className="mt-2 text-center text-[12px] text-slate-400 dark:text-slate-500">
        Just need your email? Sign in to webmail with your mailbox address — no panel login needed.
      </p>

    </AuthShell>
  );
}

/* ===================================================================== */
/* Webmail login                                                         */
/* ===================================================================== */

type WebmailStatus =
  | { state: "checking"; note: string }
  | { state: "ready" | "not-installed" | "unknown"; note: string };

type Rec = Record<string, unknown>;
const asRec = (v: unknown): Rec => (v && typeof v === "object" && !Array.isArray(v) ? (v as Rec) : {});
const pickStr = (r: Rec, ...keys: string[]): string => {
  for (const k of keys) {
    const v = r[k];
    if (typeof v === "string" && v.trim() !== "") return v.trim();
  }
  return "";
};

export function WebmailLogin({ dark, setDark, onBack }: {
  dark: boolean; setDark: (d: boolean) => void; onBack: () => void;
}) {
  const { name: brandName, version: panelVersion } = useLoginBrand();
  const [email, setEmail] = useState(() => rememberedEmail(REMEMBER_WEBMAIL_KEY));
  const [remember, setRemember] = useState(() => rememberedEmail(REMEMBER_WEBMAIL_KEY) !== "");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [opening, setOpening] = useState(false);
  const [status, setStatus] = useState<WebmailStatus>({
    state: "checking", note: "Checking webmail status on this server…",
  });

  /* Installed/status note from the rc21 public endpoint. Defensive: the
   * note is advisory only — signing in (or opening WebMail directly)
   * stays available whatever this check says. */
  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const res = await fetch("/api/v1/public/webmail", { headers: { Accept: "application/json" } });
        if (!res.ok) throw new Error(`status ${res.status}`);
        const body = asRec(await res.json().catch(() => ({})));
        const d = { ...body, ...asRec(body.data) };
        const installed = d.installed;
        const statusText = pickStr(d, "status", "state");
        const serverNote = pickStr(d, "note", "message");
        if (cancelled) return;
        if (installed === false || /not.?installed|missing|disabled/i.test(statusText)) {
          setStatus({
            state: "not-installed",
            note: serverNote
              || "Webmail does not look installed on this server yet. Ask the server admin to enable WebMail, or try opening it directly below.",
          });
        } else if (installed === true || /ready|active|installed|online|ok/i.test(statusText)) {
          setStatus({
            state: "ready",
            note: serverNote || "WebMail is installed on this server — sign in with your mailbox below.",
          });
        } else {
          setStatus({
            state: "unknown",
            note: serverNote || "Sign in with your full mailbox address and mailbox password below.",
          });
        }
      } catch {
        if (!cancelled) {
          setStatus({
            state: "unknown",
            note: "Could not check webmail status from the panel API. You can still try signing in here, or open WebMail directly below.",
          });
        }
      }
    })();
    return () => { cancelled = true; };
  }, []);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || opening) return;
    setBusy(true); setError("");
    try {
      const res = await fetch("/api/v1/public/webmail/login", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json", Accept: "application/json" },
        body: JSON.stringify({ email: email.trim(), password }),
      });
      const body = asRec(await res.json().catch(() => ({})));
      const data = asRec(body.data);
      const redirect = pickStr(body, "redirect_url") || pickStr(data, "redirect_url");
      if (res.ok && body.ok !== false) {
        storeRememberedEmail(REMEMBER_WEBMAIL_KEY, remember ? email.trim() : null);
        setOpening(true);
        /* Only http(s)/same-origin redirects: a javascript:/data:
         * redirect_url from a compromised/misconfigured backend must
         * never execute in the panel origin. */
        let target = "/webmail/";
        if (redirect) {
          try {
            const parsed = new URL(redirect, window.location.origin);
            if (parsed.protocol === "http:" || parsed.protocol === "https:") target = parsed.href;
          } catch { /* keep /webmail/ */ }
        }
        window.location.href = target;
        return; // keep the button busy while the browser navigates away
      }
      const serverMessage = pickStr(asRec(body.error), "message") || pickStr(body, "message");
      setError(
        serverMessage
        || (res.status === 404 || res.status === 501
          ? "Webmail sign-in is not available on this server yet. Try “Open WebMail” below, or ask your host/admin."
          : res.status === 429
            ? "Too many sign-in attempts — please wait a moment and try again."
            : `Webmail sign-in failed (${res.status}). Check your full mailbox address and password, then try again.`),
      );
    } catch {
      setError("Could not reach the panel API to sign you in to webmail. Check your connection, or use “Open WebMail” below.");
    } finally {
      setBusy(false);
    }
  }

  const domain = email.includes("@") ? email.split("@").pop()?.trim() : "";
  const statusDot = {
    checking: "bg-slate-400", ready: "bg-emerald-500",
    "not-installed": "bg-amber-500", unknown: "bg-slate-400",
  }[status.state];

  return (
    <AuthShell
      dark={dark} setDark={setDark} variant="webmail" brandName={brandName} version={panelVersion}
      eyebrow="WebMail"
      headline={<>Your mail.<br />Anywhere you<br /><span className="text-pine-700 dark:text-mint-400">sign in.</span></>}
      copy={`Read and send email for your domain from any browser with ${brandName} WebMail — no mail app to install, nothing to configure.`}
      features={[
        { icon: "inbox", title: "Read & reply", text: "Your inbox, folders and attachments in the browser" },
        { icon: "mail-incoming", title: "Send from your domain", text: "Mail goes out as your own mailbox address" },
        { icon: "magnifier", title: "Search your mail", text: "Find old messages across folders in seconds" },
        { icon: "shield", title: "Mailbox password", text: "The same password your mail app uses" },
      ]}
      badges={[
        { icon: "mailbox", text: "WebMail" },
        { icon: "email-at", text: "Full mailbox address" },
        { icon: "locked-key", text: "Same mailbox password" },
      ]}
    >
      <CardHeader
        icon="mailbox"
        title="WebMail Login"
        sub="Sign in to your mailbox to read and send email."
      />

      <p role="status" className="mt-5 flex items-start gap-2.5 rounded-xl bg-sand-50 px-4 py-3 text-[12.5px] font-medium leading-relaxed text-slate-600 ring-1 ring-slate-900/[.06] dark:bg-white/[.04] dark:text-slate-300 dark:ring-white/10">
        <span aria-hidden className={`mt-1.5 h-2 w-2 shrink-0 rounded-full ${statusDot}`} />
        {status.note}
      </p>

      <form onSubmit={submit} className="mt-6 space-y-4">
        <div>
          <label htmlFor="webmail-email" className={labelCls}>Mailbox email address</label>
          <div className="relative">
            <FieldIcon slug="email-at" />
            <input
              id="webmail-email" name="email" type="email" required value={email}
              onChange={(e) => setEmail(e.target.value)}
              placeholder="you@yourdomain.com" autoComplete="username" autoFocus={!email}
              className={fieldCls}
            />
          </div>
          <p className="mt-1.5 text-[12px] leading-relaxed text-slate-500 dark:text-slate-400">
            Use your <b>full mailbox address</b> (for example you@yourdomain.com) — not just
            the username, and not your panel login unless they are the same address.
            {domain ? (
              <> Domain: <span className="font-bold text-pine-700 dark:text-mint-400">{domain}</span></>
            ) : null}
          </p>
        </div>

        <PasswordField
          id="webmail-password" label="Mailbox password" value={password} onChange={setPassword}
          placeholder="Your mailbox password"
        />


        <RememberRow
          id="webmail-remember" checked={remember} onChange={setRemember}
          label="Remember my mailbox on this device"
        />

        {error && <Alert kind="err">{error}</Alert>}
        {opening && <Alert kind="ok">Signed in — opening your mailbox…</Alert>}

        <button type="submit" disabled={busy || opening} className={primaryBtnCls}>
          {(busy || opening) && <Spinner />}
          {opening ? "Opening your mailbox…" : busy ? "Signing in…" : "Sign in to WebMail"}
        </button>
      </form>

      <div className="my-5 flex items-center gap-3" aria-hidden>
        <span className="h-px flex-1 bg-slate-900/[.07] dark:bg-white/10" />
        <span className="text-[11px] font-extrabold uppercase tracking-[.18em] text-slate-400">or</span>
        <span className="h-px flex-1 bg-slate-900/[.07] dark:bg-white/10" />
      </div>

      <a href="/webmail/" className={secondaryBtnCls}>
        <StockIcon slug="mailbox" size={26} />
        Open WebMail
        <span aria-hidden className="text-[16px] leading-none">→</span>
      </a>
      <p className="mt-2 text-center text-[12px] leading-relaxed text-slate-400 dark:text-slate-500">
        Opens WebMail at /webmail/ — you will sign in there with the same mailbox address and password.
      </p>

      <div className="mt-6 border-t border-slate-900/[.06] pt-5 text-center dark:border-white/10">
        <button
          type="button" onClick={onBack}
          className="inline-flex items-center gap-2 text-[13.5px] font-extrabold text-pine-700 underline-offset-2 transition hover:underline dark:text-mint-400"
        >
          <span aria-hidden>←</span> Back to panel login
        </button>
        <p className="mt-1.5 text-[12px] text-slate-400 dark:text-slate-500">
          For websites, domains, databases and server settings.
        </p>
      </div>
    </AuthShell>
  );
}
