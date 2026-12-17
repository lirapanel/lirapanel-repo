// SPDX-License-Identifier: AGPL-3.0-only
// rc27 (the project owner): rich create flows for Email Accounts + Databases,
// change-password modals (email + database), database export
// (.sql/.sql.gz) + import with upload progress, and upload-limit
// controls (per-website, per-PHP-version, panel-level) in the PHP
// Manager. Light/day theme default; dark only on user choice.
// No external requests — everything is same-origin panel API.
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import {
  apiRequest, DEMO_TOKEN, getToken, type PanelRole, type Website,
} from "./api";
import { StockIcon } from "./stock-icons";
import {
  AccessCard, Badge, Modal, Spinner, btnAccent, btnGhost, btnPrimary, card,
  errText, inputCls, labelCls, noteCls, type AccessRow,
} from "./ui";

type Rec = Record<string, unknown>;
const asRec = (v: unknown): Rec => (v && typeof v === "object" ? (v as Rec) : {});
const pick = (r: Rec, ...keys: string[]): string => {
  for (const k of keys) if (typeof r[k] === "string" && r[k]) return r[k] as string;
  return "";
};
const pickNum = (r: Rec, ...keys: string[]): number => {
  for (const k of keys) if (typeof r[k] === "number") return r[k] as number;
  return 0;
};
const unwrap = (v: unknown): Rec => {
  const r = asRec(v);
  return asRec(r.data ?? r);
};
const warnCls = "rounded-xl bg-amber-500/10 px-4 py-3 text-[13px] leading-relaxed text-amber-800 ring-1 ring-amber-600/30 dark:text-amber-200";
const errCls = "rounded-xl bg-red-500/[.07] px-4 py-3 text-[13px] font-semibold leading-relaxed text-red-700 ring-1 ring-red-600/25 dark:text-red-300";
const okCls = "rounded-xl bg-emerald-500/[.08] px-4 py-3 text-[13px] font-semibold leading-relaxed text-emerald-800 ring-1 ring-emerald-600/25 dark:text-emerald-200";

/* ---------------- password tools ---------------- */

export function generatePassword(len = 20): string {
  const letters = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKMNPQRSTUVWXYZ";
  const digits = "23456789";
  const symbols = "!@#$%^&*-_=+";
  const pickFrom = (set: string) => {
    const b = new Uint32Array(1);
    crypto.getRandomValues(b);
    return set[b[0] % set.length];
  };
  const chars: string[] = [];
  for (let i = 0; i < len - 6; i++) chars.push(pickFrom(letters));
  for (let i = 0; i < 4; i++) chars.push(pickFrom(digits));
  for (let i = 0; i < 2; i++) chars.push(pickFrom(symbols));
  for (let i = chars.length - 1; i > 0; i--) {
    const b = new Uint32Array(1);
    crypto.getRandomValues(b);
    const j = b[0] % (i + 1);
    [chars[i], chars[j]] = [chars[j], chars[i]];
  }
  return chars.join("");
}

export function passwordStrength(pw: string): { score: number; label: string } {
  if (!pw) return { score: 0, label: "Blank = generate a strong password" };
  let score = 0;
  if (pw.length >= 8) score++;
  if (pw.length >= 12) score++;
  if (pw.length >= 16) score++;
  if (/[a-z]/.test(pw) && /[A-Z]/.test(pw)) score++;
  if (/\d/.test(pw)) score++;
  if (/[^A-Za-z0-9]/.test(pw)) score++;
  const label = score <= 2 ? "Weak" : score === 3 ? "Fair" : score === 4 ? "Good" : score === 5 ? "Strong" : "Excellent";
  return { score, label };
}

export function PasswordField({ label, value, onChange, minLength = 10, placeholder, autoFocus }: {
  label: string; value: string; onChange: (v: string) => void;
  minLength?: number; placeholder?: string; autoFocus?: boolean;
}) {
  const [show, setShow] = useState(false);
  const [copied, setCopied] = useState(false);
  const strength = passwordStrength(value);
  const tooShort = value.length > 0 && value.length < minLength;
  const barColor = strength.score <= 2 ? "bg-red-500" : strength.score === 3 ? "bg-amber-500"
    : strength.score === 4 ? "bg-lime-500" : "bg-emerald-500";
  return (
    <div>
      <span className={labelCls}>{label}</span>
      <div className="flex flex-wrap gap-1.5">
        <input type={show ? "text" : "password"} value={value} autoFocus={autoFocus}
          onChange={(e) => onChange(e.target.value)} autoComplete="new-password"
          placeholder={placeholder ?? "Blank = generate"} className={`${inputCls} min-w-[180px] flex-1 font-mono`} />
        <button type="button" className={btnGhost} onClick={() => setShow(!show)}>{show ? "Hide" : "Show"}</button>
        <button type="button" className={btnAccent} onClick={() => { onChange(generatePassword()); setShow(true); }}>Generate</button>
        <button type="button" className={btnGhost} disabled={!value} onClick={async () => {
          try { await navigator.clipboard.writeText(value); setCopied(true); window.setTimeout(() => setCopied(false), 1600); }
          catch { setCopied(false); }
        }}>{copied ? "Copied ✓" : "Copy"}</button>
      </div>
      <div className="mt-2 flex items-center gap-2" aria-label={`Password strength: ${strength.label}`}>
        <div className="h-2 flex-1 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10">
          <div className={`h-full rounded-full transition-all ${barColor}`}
            style={{ width: `${Math.max(value ? 8 : 0, (strength.score / 6) * 100)}%` }} />
        </div>
        <span className={`text-[12px] font-bold ${tooShort ? "text-red-600 dark:text-red-400" : "text-slate-500 dark:text-slate-400"}`}>
          {tooShort ? `Too short — at least ${minLength} characters` : strength.label}
        </span>
      </div>
    </div>
  );
}

/* ---------------- rich create shell ---------------- */

export function CreateHeader({ icon, title, sub, context }: {
  icon: string; title: string; sub: string;
  context: { label: string; value: string; sub?: string; icon?: string }[];
}) {
  return (
    <div className="mb-5">
      <div className="flex flex-wrap items-center gap-3.5">
        <span className="grid h-14 w-14 shrink-0 place-items-center rounded-2xl bg-teal-500/[.09] ring-1 ring-teal-600/20 dark:bg-teal-400/[.08]">
          <StockIcon slug={icon} size={38} />
        </span>
        <div className="min-w-0 flex-1">
          <h3 className="text-[18px] font-extrabold tracking-tight">{title}</h3>
          <p className={noteCls}>{sub}</p>
        </div>
      </div>
      {context.length > 0 && (
        <div className="mt-4 grid gap-2.5 sm:grid-cols-2 lg:grid-cols-4">
          {context.map((c) => (
            <div key={c.label} className="flex items-center gap-2.5 rounded-xl bg-sand-50 px-3.5 py-3 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10">
              {c.icon && <StockIcon slug={c.icon} size={26} />}
              <span className="min-w-0">
                <span className="block truncate text-[14px] font-extrabold tabular-nums">{c.value}</span>
                <span className="block truncate text-[11.5px] font-semibold text-slate-500 dark:text-slate-400">
                  {c.label}{c.sub ? ` · ${c.sub}` : ""}
                </span>
              </span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

export function SummaryStrip({ items }: { items: { label: string; value: string }[] }) {
  return (
    <div className="flex flex-wrap items-center gap-x-5 gap-y-1.5 rounded-xl bg-teal-500/[.07] px-4 py-3 ring-1 ring-teal-600/20 dark:bg-teal-400/[.06]">
      <span className="text-[11px] font-extrabold uppercase tracking-wider text-teal-700 dark:text-teal-300">Summary</span>
      {items.map((i) => (
        <span key={i.label} className="text-[13px]">
          <span className="font-semibold text-slate-500 dark:text-slate-400">{i.label}: </span>
          <b className="break-all font-mono text-[12.5px]">{i.value || "—"}</b>
        </span>
      ))}
    </div>
  );
}

export function FieldError({ text }: { text?: string }) {
  if (!text) return null;
  return <p className="mt-1.5 text-[12.5px] font-semibold text-red-600 dark:text-red-400">{text}</p>;
}

/* ---------------- change password modal ---------------- */

export function ChangePasswordModal({ demo, kind, targetLabel, endpoint, rowsFor, hint, onClose, onDone }: {
  demo: boolean;
  kind: "email" | "database";
  targetLabel: string;
  endpoint: string;
  rowsFor: (password: string, resp: Rec) => AccessRow[];
  hint: string;
  onClose: () => void;
  onDone: (message: string) => void;
}) {
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<{ password: string; rows: AccessRow[]; message: string } | null>(null);
  const minLength = kind === "email" ? 10 : 8;
  const mismatch = confirm.length > 0 && password !== confirm;
  const tooShort = password.length > 0 && password.length < minLength;

  if (result) {
    return (
      <Modal wide title={`${kind === "email" ? "Mailbox" : "Database"} password changed`}
        sub="Save the new password now — it is shown only once and is never stored in plain text."
        onClose={onClose}>
        <div className="space-y-3">
          {result.message && <p className={okCls}>{result.message}</p>}
          <AccessCard title={targetLabel} icon={kind === "email" ? "mailbox" : "database"}
            rows={result.rows} hint={hint} onClose={onClose} />
          <div className="flex justify-end">
            <button className={btnPrimary} onClick={onClose}>Done</button>
          </div>
        </div>
      </Modal>
    );
  }

  return (
    <Modal wide title={`Change password — ${targetLabel}`}
      sub={kind === "email"
        ? "The new password works immediately for WebMail, IMAP, POP3 and SMTP. Update mail apps and devices after changing."
        : "Apps using this database user must be updated with the new password (e.g. wp-config.php)."}
      onClose={onClose}>
      <form className="space-y-4" onSubmit={async (e) => {
        e.preventDefault();
        if (tooShort) { setError(`Password must be at least ${minLength} characters.`); return; }
        if (mismatch) { setError("Password and confirmation do not match."); return; }
        if (demo) { setError("Demo mode — password changes are disabled here. On a real install this changes the live password."); return; }
        setBusy(true); setError("");
        try {
          const resp = asRec(await apiRequest(endpoint, "POST",
            password ? { password, confirm_password: confirm || password } : {}));
          const pw = pick(resp, "password_once") || password;
          const message = pick(resp, "message");
          setResult({ password: pw, rows: rowsFor(pw, resp), message });
          onDone(message || `Password changed for ${targetLabel}.`);
        } catch (err) {
          setError(errText(err));
        } finally { setBusy(false); }
      }}>
        <div className="flex items-center gap-3 rounded-xl bg-sand-50 px-4 py-3 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10">
          <StockIcon slug={kind === "email" ? "mailbox" : "database"} size={30} />
          <div className="min-w-0">
            <p className="truncate font-mono text-[14px] font-extrabold">{targetLabel}</p>
            <p className={noteCls}>{kind === "email" ? "Email account" : "MariaDB user"} · leave blank to generate a strong password</p>
          </div>
          <span className="ml-auto"><Badge tone="amber">shown once</Badge></span>
        </div>
        <PasswordField label="New password" value={password} onChange={setPassword}
          minLength={minLength} autoFocus />
        <div>
          <span className={labelCls}>Confirm new password</span>
          <input type="password" value={confirm} onChange={(e) => setConfirm(e.target.value)}
            autoComplete="new-password" placeholder={password ? "Type it again" : "Not needed when generating"}
            className={`${inputCls} font-mono`} />
          <FieldError text={mismatch ? "Passwords do not match." : undefined} />
        </div>
        {error && <p className={errCls}>{error}</p>}
        <div className="flex flex-wrap justify-end gap-2">
          <button type="button" className={btnGhost} onClick={onClose}>Cancel</button>
          <button className={btnPrimary} disabled={busy || tooShort || mismatch}>
            {busy ? <><Spinner /> Changing…</> : password ? "Change password" : "Generate & change password"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/* ---------------- database import modal (XHR progress) ---------------- */

export function DatabaseImportModal({ demo, dbName, endpoint, limitMB, onClose, onDone }: {
  demo: boolean; dbName: string; endpoint: string; limitMB?: number;
  onClose: () => void; onDone: (message: string) => void;
}) {
  const fileRef = useRef<HTMLInputElement>(null);
  const [fileName, setFileName] = useState("");
  const [fileSize, setFileSize] = useState(0);
  const [progress, setProgress] = useState<number | null>(null);
  const [phase, setPhase] = useState("");
  const [error, setError] = useState("");
  const [result, setResult] = useState<{ message: string; counts: Rec } | null>(null);
  const busy = progress !== null && !result && !error;

  const fmtSize = (n: number) => n >= 1024 * 1024 ? `${(n / 1024 / 1024).toFixed(1)} MiB`
    : n >= 1024 ? `${(n / 1024).toFixed(1)} KiB` : `${n} B`;

  return (
    <Modal wide title={`Import into ${dbName}`}
      sub={`Upload a .sql or .sql.gz dump. Tables in the dump replace existing ones in ${dbName} only.`}
      onClose={busy ? () => undefined : onClose}>
      <form className="space-y-4" onSubmit={(e) => {
        e.preventDefault();
        const file = fileRef.current?.files?.[0];
        if (!file) { setError("Choose a .sql or .sql.gz file first."); return; }
        if (!/\.(sql|sql\.gz|gz)$/i.test(file.name)) {
          setError("Only .sql and .sql.gz files can be imported."); return;
        }
        if (limitMB && file.size > limitMB * 1024 * 1024) {
          setError(`File is ${fmtSize(file.size)} — larger than the panel import limit of ${limitMB} MiB. Ask an admin to raise it under PHP Manager → Upload limits.`);
          return;
        }
        if (demo) { setError("Demo mode — imports are disabled here. On a real install the dump is validated, then applied to this database only."); return; }
        setError(""); setResult(null); setProgress(0); setPhase("Uploading…");
        const fd = new FormData();
        fd.append("file", file);
        const xhr = new XMLHttpRequest();
        xhr.open("POST", endpoint);
        const token = getToken();
        if (token && token !== DEMO_TOKEN) xhr.setRequestHeader("Authorization", `Bearer ${token}`);
        xhr.upload.onprogress = (ev) => {
          if (ev.lengthComputable) {
            const pct = Math.round((ev.loaded / ev.total) * 100);
            setProgress(pct);
            setPhase(pct >= 100 ? "Validating + importing on the server…" : `Uploading… ${pct}%`);
          }
        };
        xhr.onload = () => {
          let body: Rec = {};
          try { body = asRec(JSON.parse(xhr.responseText)); } catch { /* plain text */ }
          if (xhr.status >= 200 && xhr.status < 300) {
            const message = pick(body, "message") || `Imported ${file.name} into ${dbName}.`;
            setProgress(100); setPhase("Done");
            setResult({ message, counts: asRec(body.counts) });
            onDone(message);
          } else {
            setProgress(null);
            setError(pick(asRec(body.error), "message") || pick(body, "message") || `Import failed (${xhr.status})`);
          }
        };
        xhr.onerror = () => { setProgress(null); setError("Upload failed — connection error. Nothing was imported."); };
        xhr.send(fd);
      }}>
        <div className="flex items-center gap-3 rounded-xl bg-sand-50 px-4 py-3 ring-1 ring-slate-900/[.05] dark:bg-white/[.03] dark:ring-white/10">
          <StockIcon slug="database" size={30} />
          <div className="min-w-0 flex-1">
            <p className="truncate font-mono text-[14px] font-extrabold">{dbName}</p>
            <p className={noteCls}>Target database · user/grant statements in the dump are rejected</p>
          </div>
          {limitMB ? <Badge tone="teal">max {limitMB} MiB</Badge> : null}
        </div>
        <label className="block">
          <span className={labelCls}>SQL dump file (.sql / .sql.gz)</span>
          <input ref={fileRef} required type="file" accept=".sql,.gz,.sql.gz" className={inputCls}
            onChange={(e) => {
              const f = e.target.files?.[0];
              setFileName(f?.name ?? ""); setFileSize(f?.size ?? 0); setError(""); setResult(null);
            }} />
        </label>
        {fileName && (
          <SummaryStrip items={[
            { label: "File", value: fileName },
            { label: "Size", value: fmtSize(fileSize) },
            { label: "Into", value: dbName },
          ]} />
        )}
        <p className={warnCls}>Export a backup of {dbName} first if it holds live data — import replaces the tables contained in the dump.</p>
        {progress !== null && (
          <div>
            <div className="mb-1.5 flex items-center gap-2 text-[13px] font-bold">
              {busy && <Spinner />}<span>{phase}</span>
              <span className="ml-auto tabular-nums text-slate-500 dark:text-slate-400">{progress}%</span>
            </div>
            <div className="h-2.5 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10" role="progressbar"
              aria-valuenow={progress} aria-valuemin={0} aria-valuemax={100} aria-label="Import progress">
              <div className={`h-full rounded-full transition-all duration-300 ${result ? "bg-emerald-500" : "job-progress bg-mint-500"}`}
                style={{ width: `${Math.max(3, progress)}%` }} />
            </div>
          </div>
        )}
        {result && (
          <div className={okCls}>
            <p>{result.message}</p>
            {Object.keys(result.counts).length > 0 && (
              <p className="mt-1 font-mono text-[12.5px]">
                {pickNum(result.counts, "statements")} statements · {pickNum(result.counts, "tables")} tables ·{" "}
                {pickNum(result.counts, "inserts")} inserts · {fmtSize(pickNum(result.counts, "bytes"))}
              </p>
            )}
          </div>
        )}
        {error && <p className={errCls}>{error}</p>}
        <div className="flex flex-wrap justify-end gap-2">
          <button type="button" className={btnGhost} disabled={busy} onClick={onClose}>
            {result ? "Close" : "Cancel"}
          </button>
          {!result && (
            <button className={btnPrimary} disabled={busy}>
              {busy ? <><Spinner /> Importing…</> : "Import dump"}
            </button>
          )}
        </div>
      </form>
    </Modal>
  );
}

/* ---------------- upload limits panel ---------------- */

interface PhpLimits { memory_mb: number; upload_mb: number; post_mb: number; max_execution_seconds: number; max_input_seconds: number }
const emptyLimits: PhpLimits = { memory_mb: 256, upload_mb: 64, post_mb: 64, max_execution_seconds: 120, max_input_seconds: 120 };
const limitsFrom = (r: Rec): PhpLimits => ({
  memory_mb: pickNum(r, "memory_mb") || emptyLimits.memory_mb,
  upload_mb: pickNum(r, "upload_mb") || emptyLimits.upload_mb,
  post_mb: pickNum(r, "post_mb") || pickNum(r, "upload_mb") || emptyLimits.post_mb,
  max_execution_seconds: pickNum(r, "max_execution_seconds") || emptyLimits.max_execution_seconds,
  max_input_seconds: pickNum(r, "max_input_seconds") || emptyLimits.max_input_seconds,
});

function LimitFields({ value, onChange, capMB, isAdmin }: {
  value: PhpLimits; onChange: (v: PhpLimits) => void; capMB: number; isAdmin: boolean;
}) {
  const num = (label: string, key: keyof PhpLimits, min: number, max: number, hint: string) => (
    <label key={key}>
      <span className={labelCls}>{label}</span>
      <input type="number" min={min} max={max} value={value[key]}
        onChange={(e) => onChange({ ...value, [key]: parseInt(e.target.value, 10) || 0 })}
        className={inputCls} />
      <span className={`mt-1 block ${noteCls}`}>{hint}</span>
    </label>
  );
  const postLow = value.post_mb > 0 && value.post_mb < value.upload_mb;
  const memLow = value.memory_mb > 0 && value.memory_mb < value.post_mb;
  const overCap = !isAdmin && capMB > 0 && (value.upload_mb > capMB || value.post_mb > capMB);
  return (
    <div className="space-y-3">
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
        {num("Upload max filesize (MB)", "upload_mb", 1, 2048, "upload_max_filesize · 1–2048")}
        {num("Post max size (MB)", "post_mb", 1, 2048, "post_max_size · must be ≥ upload")}
        {num("Memory limit (MB)", "memory_mb", 32, 8192, "memory_limit · 32–8192")}
        {num("Max execution (sec)", "max_execution_seconds", 30, 3600, "max_execution_time · 30–3600")}
        {num("Max input (sec)", "max_input_seconds", 30, 3600, "max_input_time · 30–3600")}
      </div>
      {postLow && <p className={warnCls}>post_max_size is smaller than upload_max_filesize — it will be raised to {value.upload_mb} MB automatically when saved, otherwise uploads silently fail.</p>}
      {memLow && <p className={warnCls}>memory_limit ({value.memory_mb} MB) is smaller than post_max_size ({value.post_mb} MB): large uploads may run out of memory. Consider memory_limit ≥ post_max_size.</p>}
      {overCap && <p className={errCls}>Your account cap is {capMB} MB (set by the admin) — upload/post above that will be refused.</p>}
    </div>
  );
}

export function UploadLimitsPanel({ demo, role, websites, currentVersion, onMessage }: {
  demo: boolean; role: PanelRole; websites: Website[]; currentVersion: string;
  onMessage: (kind: "ok" | "err", text: string) => void;
}) {
  const isAdmin = role === "super_admin";
  const [loading, setLoading] = useState(!demo);
  const [capMB, setCapMB] = useState(512);
  const [importMB, setImportMB] = useState(256);
  const [fileMB, setFileMB] = useState(256);
  const [siteId, setSiteId] = useState("");
  const [siteLimits, setSiteLimits] = useState<PhpLimits>(emptyLimits);
  const [versionLimits, setVersionLimits] = useState<PhpLimits>(emptyLimits);
  const [effective, setEffective] = useState<Record<string, PhpLimits>>({});
  const [busy, setBusy] = useState("");
  const [warnings, setWarnings] = useState<string[]>([]);

  const load = useCallback(async () => {
    if (demo) {
      setCapMB(512); setImportMB(256); setFileMB(256);
      const eff: Record<string, PhpLimits> = {};
      for (const w of websites) {
        eff[w.id] = {
          memory_mb: w.php_memory_mb || 256, upload_mb: w.php_upload_mb || 64,
          post_mb: w.php_upload_mb || 64,
          max_execution_seconds: w.php_max_execution_seconds || 120, max_input_seconds: 120,
        };
      }
      setEffective(eff);
      return;
    }
    setLoading(true);
    try {
      const data = unwrap(await apiRequest("/api/v1/upload-limits"));
      setCapMB(pickNum(data, "php_upload_cap_mb") || 512);
      setImportMB(pickNum(data, "db_import_max_mb") || 256);
      setFileMB(pickNum(data, "file_manager_max_mb") || 256);
      const eff: Record<string, PhpLimits> = {};
      for (const row of (Array.isArray(data.websites) ? data.websites : [])) {
        const r = asRec(row);
        eff[pick(r, "website_id")] = limitsFrom(asRec(r.effective));
      }
      setEffective(eff);
      const vlim = asRec(asRec(data.php_version_limits)[currentVersion]);
      setVersionLimits(Object.keys(vlim).length ? limitsFrom(vlim) : limitsFrom(asRec(data.default_php)));
    } catch (e) {
      onMessage("err", `Could not load upload limits: ${errText(e)}`);
    } finally { setLoading(false); }
  }, [demo, websites, currentVersion, onMessage]);

  useEffect(() => { void load(); }, [load]);
  useEffect(() => { if (!siteId && websites.length) setSiteId(websites[0].id); }, [websites, siteId]);
  useEffect(() => {
    if (siteId && effective[siteId]) setSiteLimits(effective[siteId]);
  }, [siteId, effective]);

  const site = websites.find((w) => w.id === siteId);
  const demoNote = "Demo/sample values — on a real install these read and write the live php-fpm pools.";

  async function saveSite() {
    if (demo) { onMessage("err", demoNote); return; }
    if (!site) return;
    setBusy("site"); setWarnings([]);
    try {
      const resp = asRec(await apiRequest(`/api/v1/websites/${encodeURIComponent(site.id)}/php-settings`, "POST", siteLimits));
      setWarnings(Array.isArray(resp.warnings) ? resp.warnings.map(String) : []);
      onMessage("ok", pick(resp, "message") || `Upload limits saved for ${site.domain}.`);
      await load();
    } catch (e) { onMessage("err", errText(e)); } finally { setBusy(""); }
  }
  async function saveVersion() {
    if (demo) { onMessage("err", demoNote); return; }
    setBusy("version"); setWarnings([]);
    try {
      const resp = asRec(await apiRequest(`/api/v1/php/versions/${encodeURIComponent(currentVersion)}/limits`, "PUT", versionLimits));
      setWarnings(Array.isArray(resp.warnings) ? resp.warnings.map(String) : []);
      onMessage("ok", pick(resp, "message") || `PHP ${currentVersion} limits saved.`);
      await load();
    } catch (e) { onMessage("err", errText(e)); } finally { setBusy(""); }
  }
  async function savePanel() {
    if (demo) { onMessage("err", demoNote); return; }
    setBusy("panel");
    try {
      const resp = asRec(await apiRequest("/api/v1/admin/upload-limits", "PUT", {
        db_import_max_mb: importMB, file_manager_max_mb: fileMB, php_upload_cap_mb: capMB,
      }));
      onMessage("ok", pick(resp, "message") || "Panel upload limits saved.");
      await load();
    } catch (e) { onMessage("err", errText(e)); } finally { setBusy(""); }
  }

  return (
    <section className={`${card} p-5`} aria-label="Upload limits">
      <CreateHeader icon="php" title="Upload limits"
        sub="Extend how large uploads can be: per website, per PHP version (admin), and panel-wide for database import + file manager. Saved values are written to the php-fpm pool (php_admin_value) and the site vhost, then php-fpm reloads."
        context={[
          { label: "Your cap", value: isAdmin ? "No cap (admin)" : `${capMB} MB`, sub: "upload / post", icon: "shield" },
          { label: "DB import max", value: `${importMB} MiB`, sub: ".sql / .sql.gz", icon: "database" },
          { label: "File manager max", value: `${fileMB} MiB`, sub: "per file", icon: "folder-open" },
          { label: "Websites", value: String(websites.length), sub: loading ? "loading…" : "effective limits below", icon: "globe" },
        ]} />
      {demo && <p className={`mb-4 ${warnCls}`}>{demoNote}</p>}
      {warnings.map((w) => <p key={w} className={`mb-3 ${warnCls}`}>{w}</p>)}

      <h4 className="mb-1 text-[14.5px] font-extrabold tracking-tight">Per-website PHP limits</h4>
      <p className={`mb-3 ${noteCls}`}>
        Applies to one website&apos;s php-fpm pool. Current effective values are shown
        {site ? <> for <b>{site.domain}</b> (PHP {site.php_version || "?"})</> : null}.
        {!isAdmin && <> You can raise them up to the admin cap of {capMB} MB.</>}
      </p>
      {websites.length === 0 ? (
        <p className={noteCls}>No websites yet — add a website first, then set its upload limits here.</p>
      ) : (
        <div className="space-y-3">
          <label className="block max-w-[420px]">
            <span className={labelCls}>Website</span>
            <select value={siteId} onChange={(e) => setSiteId(e.target.value)} className={inputCls}>
              {websites.map((w) => (
                <option key={w.id} value={w.id}>{w.domain} (PHP {w.php_version || "?"})</option>
              ))}
            </select>
          </label>
          <LimitFields value={siteLimits} onChange={setSiteLimits} capMB={capMB} isAdmin={isAdmin} />
          <SummaryStrip items={[
            { label: "Site", value: site?.domain ?? "" },
            { label: "upload_max_filesize", value: `${siteLimits.upload_mb}M` },
            { label: "post_max_size", value: `${Math.max(siteLimits.post_mb, siteLimits.upload_mb)}M` },
            { label: "memory_limit", value: `${siteLimits.memory_mb}M` },
            { label: "max_execution_time", value: `${siteLimits.max_execution_seconds}s` },
          ]} />
          <div className="flex flex-wrap gap-2">
            {[64, 128, 256, 512].filter((v) => isAdmin || v <= capMB).map((v) => (
              <button key={v} type="button" className={btnGhost}
                onClick={() => setSiteLimits({ ...siteLimits, upload_mb: v, post_mb: Math.max(v, siteLimits.post_mb), memory_mb: Math.max(siteLimits.memory_mb, v) })}>
                Preset {v} MB upload
              </button>
            ))}
            <span className="ml-auto">
              <button className={btnPrimary} disabled={busy === "site" || !site} onClick={() => void saveSite()}>
                {busy === "site" ? <><Spinner /> Saving…</> : "Save website limits"}
              </button>
            </span>
          </div>
        </div>
      )}

      {isAdmin && (
        <>
          <hr className="my-6 border-slate-900/[.06] dark:border-white/10" />
          <h4 className="mb-1 text-[14.5px] font-extrabold tracking-tight">Per-PHP-version defaults — PHP {currentVersion}</h4>
          <p className={`mb-3 ${noteCls}`}>
            Default limits for every website on PHP {currentVersion} that has no own values.
            Saving re-applies the pools of websites on this version (their own per-website values still win).
            Select a version card above to edit another version.
          </p>
          <div className="space-y-3">
            <LimitFields value={versionLimits} onChange={setVersionLimits} capMB={capMB} isAdmin />
            <div className="flex justify-end">
              <button className={btnPrimary} disabled={busy === "version"} onClick={() => void saveVersion()}>
                {busy === "version" ? <><Spinner /> Saving…</> : `Save PHP ${currentVersion} defaults`}
              </button>
            </div>
          </div>

          <hr className="my-6 border-slate-900/[.06] dark:border-white/10" />
          <h4 className="mb-1 text-[14.5px] font-extrabold tracking-tight">Panel limits &amp; customer cap (admin)</h4>
          <p className={`mb-3 ${noteCls}`}>
            Database import and file-manager upload maximums apply immediately.
            The cap is the highest upload/post a customer or reseller may set per website.
            The panel nginx body size is installed generously (2048m); raising the import
            limit above the nginx value needs an nginx reload after editing the panel vhost.
          </p>
          <div className="grid gap-3 sm:grid-cols-3">
            <label><span className={labelCls}>DB import max (MiB)</span>
              <input type="number" min={1} max={2048} value={importMB}
                onChange={(e) => setImportMB(parseInt(e.target.value, 10) || 0)} className={inputCls} /></label>
            <label><span className={labelCls}>File manager max (MiB)</span>
              <input type="number" min={1} max={2048} value={fileMB}
                onChange={(e) => setFileMB(parseInt(e.target.value, 10) || 0)} className={inputCls} /></label>
            <label><span className={labelCls}>Customer PHP cap (MB)</span>
              <input type="number" min={1} max={2048} value={capMB}
                onChange={(e) => setCapMB(parseInt(e.target.value, 10) || 0)} className={inputCls} /></label>
          </div>
          <div className="mt-3 flex justify-end">
            <button className={btnPrimary} disabled={busy === "panel"} onClick={() => void savePanel()}>
              {busy === "panel" ? <><Spinner /> Saving…</> : "Save panel limits"}
            </button>
          </div>
        </>
      )}
      {!isAdmin && (
        <p className={`mt-4 ${noteCls}`}>
          Need more than {capMB} MB? Ask your host to raise the cap — the admin sets it here in PHP Manager.
        </p>
      )}
    </section>
  );
}

export function SectionTitle({ children }: { children: ReactNode }) {
  return <h4 className="text-[14.5px] font-extrabold tracking-tight">{children}</h4>;
}
