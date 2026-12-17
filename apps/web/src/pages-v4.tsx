// SPDX-License-Identifier: AGPL-3.0-only
// v0.4.0 pages: Email (domains/DKIM, mailboxes, aliases, queue), DNS zones,
// FTP accounts, and Security (2FA, fail2ban, firewall rules, SSH keys,
// audit log, login history). Demo mode shows a notice + empty states and
// never fakes a successful change.
import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import {
  api,
  type Account, type AuditResource, type DnsPropagation, type DnsRecordResource,
  type DnsZoneResource, type Fail2banInfo, type FirewallRulesInfo,
  type FtpAccountResource, type MailAliasResource, type MailDnsRecord,
  type MailDomainResource, type MailQueue, type MailStatus, type MailboxResource,
  type PanelRole, type Resource, type SshKey, type Website,
} from "./api";
import { AccessCard, StatStrip } from "./ui";
import {
  MailboxAccessPanel, WebmailButton, fetchWebmailInfo,
  type WebmailInfo,
} from "./pages-rc6";
import { brand } from "./config/brand";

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
const DEMO_NOTE = "Demo mode — the API is offline. Lists are empty and changes are disabled; nothing here is faked.";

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
const fStr = (r: Resource, ...keys: string[]): string => {
  if (!r || typeof r !== "object") return "";
  for (const k of keys) {
    const v = r.fields?.[k];
    if (v !== undefined && v !== null && String(v) !== "") return String(v);
  }
  return "";
};
const fNum = (r: Resource, key: string): number => {
  const v = Number(r && typeof r === "object" ? r.fields?.[key] : NaN);
  return Number.isFinite(v) ? v : 0;
};
const fBool = (r: Resource, key: string): boolean =>
  !!r && typeof r === "object" && (r.fields?.[key] === true || r.fields?.[key] === 1 || r.fields?.[key] === "true");
function statusTone(s?: string): string {
  const v = (s ?? "").toLowerCase();
  if (["active", "running", "online", "ok", "installed", "enabled", "success", "succeeded"].some((k) => v.includes(k))) return "green";
  if (["inactive", "stopped", "offline", "failed", "error", "disabled", "not installed", "not_installed", "missing"].some((k) => v.includes(k))) return "red";
  if (v) return "amber";
  return "slate";
}
function fmtDate(s?: string): string {
  if (!s) return "—";
  const d = new Date(s);
  return Number.isNaN(d.getTime()) ? s : d.toLocaleString();
}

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

/** Owner picker for admins/resellers; hidden when only your own account exists. */
function useOwners(demo: boolean, enabled = true) {
  const [owners, setOwners] = useState<Account[]>([]);
  useEffect(() => {
    if (demo || !enabled) return;
    api.accounts().then((r) => setOwners(r.data ?? [])).catch(() => undefined);
  }, [demo, enabled]);
  return owners;
}
function OwnerSelect({ owners, value, onChange }: { owners: Account[]; value: string; onChange: (v: string) => void }) {
  if (owners.length <= 1) return null;
  return (
    <label><span className={labelCls}>Owner</span>
      <select value={value} onChange={(e) => onChange(e.target.value)} className={inputCls}>
        <option value="">Me (default)</option>
        {owners.map((a) => <option key={a.id} value={a.id}>{a.name} ({a.email})</option>)}
      </select></label>
  );
}
const ownerBody = (ownerId: string) => (ownerId ? { owner_id: ownerId } : {});

function CopyBtn({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <button type="button" className={btnGhost} onClick={async () => {
      try { await navigator.clipboard.writeText(text); setCopied(true); }
      catch { setCopied(false); }
    }}>{copied ? "Copied ✓" : "Copy"}</button>
  );
}

/* ---------------- Email ---------------- */

export function EmailPage({ demo, role = "super_admin", websites = [] }: { demo: boolean; role?: PanelRole; websites?: Website[] }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  // rc5: mail queue is admin+reseller (GET /mail/queue); customers keep
  // their own mailboxes/aliases/forwarders, DKIM records and webmail info.
  const isCustomer = role === "customer";
  const canQueue = !isCustomer;
  const owners = useOwners(demo, !isCustomer);
  const own = (ownerId: string) => (isCustomer ? {} : ownerBody(ownerId));
  const [status, setStatus] = useState<MailStatus | null>(null);
  const [domains, setDomains] = useState<MailDomainResource[]>([]);
  const [mailboxes, setMailboxes] = useState<MailboxResource[]>([]);
  const [aliases, setAliases] = useState<MailAliasResource[]>([]);
  const [queue, setQueue] = useState<MailQueue | null>(null);
  const [loading, setLoading] = useState(!demo);
  const [domainForm, setDomainForm] = useState({ domain: "", owner_id: "" });
  const [shownDomain, setShownDomain] = useState<MailDomainResource | null>(null);
  const [dnsDomain, setDnsDomain] = useState("");
  const [dnsRecords, setDnsRecords] = useState<MailDnsRecord[] | null>(null);
  const [boxForm, setBoxForm] = useState({ local_part: "", domain: "", password: "", quota_mb: "1024", owner_id: "" });
  const [editBox, setEditBox] = useState<MailboxResource | null>(null);
  const [editForm, setEditForm] = useState({ quota_mb: "", password: "", autoresponder_enabled: false, autoresponder_subject: "", autoresponder_message: "" });
  const [aliasForm, setAliasForm] = useState({ source: "", destination: "", kind: "alias", owner_id: "" });
  const [webmail, setWebmail] = useState<WebmailInfo | null>(null);
  const [createdBox, setCreatedBox] = useState<{ email: string; password: string; webmailUrl: string } | null>(null);

  const load = useCallback(async () => {
    const [s, d, m, a] = await Promise.allSettled([
      api.mailStatus(), api.mailDomains(), api.mailboxes(), api.mailAliases(),
    ]);
    // Never call the admin+reseller queue endpoint as a customer.
    const q = canQueue ? (await Promise.allSettled([api.mailQueue()]))[0] : null;
    fetchWebmailInfo().then(setWebmail).catch(() => setWebmail(null));
    if (s.status === "fulfilled") setStatus(s.value.data);
    if (d.status === "fulfilled") setDomains(d.value.data ?? []);
    if (m.status === "fulfilled") setMailboxes(m.value.data ?? []);
    if (a.status === "fulfilled") setAliases(a.value.data ?? []);
    if (q?.status === "fulfilled") setQueue(q.value.data);
    const failed = [s, d, m, a, ...(q ? [q] : [])].find((r) => r.status === "rejected") as PromiseRejectedResult | undefined;
    if (failed) setMsg({ kind: "err", text: errText(failed.reason) });
  }, [canQueue]);
  useEffect(() => {
    if (demo) return;
    load().finally(() => setLoading(false));
  }, [demo, load]);

  const mailDomainNames = domains.map((d) => fStr(d, "domain")).filter(Boolean);
  // rc6: domains from Websites are auto-shown here too, so a domain added
  // on the Websites/Domains page appears in Email without manual steps.
  const websiteDomains = [...new Set(websites.filter((w) => w.kind !== "redirect").map((w) => w.domain))];
  const domainNames = [...new Set([...mailDomainNames, ...websiteDomains])];
  const boxDomain = boxForm.domain || domainNames[0] || "";
  const webmailFor = (m: MailboxResource) =>
    fStr(m, "webmail_url") || webmail?.url || "";

  async function showDnsRecords(domain: string) {
    if (demo) { setMsg(DEMO_MSG); return; }
    setDnsDomain(domain);
    try {
      const r = await api.mailDnsRecords(domain);
      setDnsRecords(r.data ?? []);
    } catch (e) { setMsg({ kind: "err", text: errText(e) }); setDnsRecords(null); }
  }

  return (
    <div className="space-y-5">
      <Banner msg={msg} />
      <StatStrip items={[
        { label: "Mail domains", value: String(domains.length), sub: "receive mail here", icon: "postbox" },
        { label: "Mailboxes", value: String(mailboxes.length), sub: "email accounts", icon: "mailbox" },
        { label: "Aliases & forwarders", value: String(aliases.length), sub: "redirects to inboxes", icon: "mail-forward" },
        isCustomer
          ? { label: "Webmail", value: status ? `${status.webmail}` : "—", sub: "or use any IMAP mail app", icon: "email-at" }
          : { label: "Mail server", value: status ? `${status.postfix}` : "—", sub: status ? `Dovecot ${status.dovecot} · DKIM ${status.opendkim}` : "status loads from API", icon: "email-at" },
      ]} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}

      <section className={`${card} p-5`}>
        <h2 className="mb-2 text-[15px] font-bold">{isCustomer ? "Webmail & mail access" : "Mail server status"}</h2>
        {loading ? <p className={noteCls}>Loading mail status…</p> : status ? (
          <>
            <div className="flex flex-wrap gap-2">
              {(isCustomer
                ? ([["Webmail", status.webmail]] as const)
                : ([["Postfix (SMTP)", status.postfix], ["Dovecot (IMAP/POP3)", status.dovecot],
                   ["OpenDKIM", status.opendkim], ["Webmail", status.webmail]] as const)).map(([label, v]) => (
                <span key={label} className="inline-flex items-center gap-2 text-[13px] font-medium">
                  {label} <Badge tone={statusTone(v)}>{v || "unknown"}</Badge>
                </span>
              ))}
              <button className={`${btnGhost} ml-auto`} disabled={demo}
                onClick={async () => { setLoading(true); await load(); setLoading(false); }}>↻ Refresh</button>
            </div>
            {!isCustomer && status.note && <p className={`mt-3 ${noteCls}`}>{status.note}</p>}
          </>
        ) : <p className={noteCls}>{demo ? "No mail status in demo mode." : "Mail status unavailable — see the error above."}</p>}
        <div className="mt-3 flex flex-wrap items-center gap-1.5">
          <span className="text-[12.5px] font-bold">Your domains:</span>
          {domainNames.length ? domainNames.map((d) => (
            <span key={d} className="inline-flex items-center gap-1.5">
              <Badge tone={mailDomainNames.includes(d) ? "green" : "amber"}>{d}{mailDomainNames.includes(d) ? " · mail on" : " · mail not enabled"}</Badge>
              {!mailDomainNames.includes(d) && (
                <button className={btnGhost} disabled={busy === `enable-${d}`} onClick={async () => {
                  const res = await run(`enable-${d}`, () => api.createMailDomain({ domain: d, ...own("") }),
                    `Mail enabled for ${d}. Publish the DNS records below.`);
                  if (res) { setShownDomain(res.data); void load(); }
                }}>{busy === `enable-${d}` ? "Enabling…" : "Enable mail"}</button>
              )}
            </span>
          )) : <span className={noteCls}>No domains yet — add a website/domain first and it will appear here automatically.</span>}
        </div>
        <p className={`mt-3 ${noteCls}`}>
          Webmail: {webmail?.url
            ? <a className="font-semibold underline" href={webmail.url} target="_blank" rel="noreferrer">{webmail.url} ↗</a>
            : webmail?.note || (demo ? "status comes from the server on a real install." : "checking…")}
          {webmail?.status ? <> · status <Badge tone={statusTone(webmail.status)}>{webmail.status}</Badge></> : null}
          {" "}Each mailbox row below has a Webmail button with the address prefilled.
        </p>
        <p className={`mt-3 ${noteCls}`}>
          {isCustomer
            ? "Read mail in webmail (if your host enabled it) or any IMAP mail app using your mailbox address and password. Publish the MX, SPF, DKIM and DMARC records shown below at your DNS provider so your mail is trusted."
            : <>Deliverability needs more than mailboxes: publish the MX, SPF, DKIM and DMARC records shown
              below at your DNS provider, and set reverse DNS (PTR) for this server's IP to the mail
              hostname at your VPS provider — {brand.name} cannot set PTR for you. Webmail is optional and
              is not installed by default; use any IMAP mail app, or install a webmail package separately.</>}
        </p>
      </section>

      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Add mail domain</h2>
        <p className={`mb-4 ${noteCls}`}>
          Creates the domain in Postfix/Dovecot and generates a DKIM key. You then publish the DNS
          records it returns — mail will not be trusted until MX/SPF/DKIM/DMARC are live in DNS.
        </p>
        <form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3" onSubmit={async (e: FormEvent) => {
          e.preventDefault();
          const res = await run("domain", () => api.createMailDomain({
            domain: domainForm.domain.trim(), ...own(domainForm.owner_id),
          }), `Mail domain ${domainForm.domain.trim()} added. Publish the DNS records below.`);
          if (res) { setShownDomain(res.data); setDomainForm({ ...domainForm, domain: "" }); void load(); }
        }}>
          <label><span className={labelCls}>Domain</span>
            <input required value={domainForm.domain} onChange={(e) => setDomainForm({ ...domainForm, domain: e.target.value })} className={inputCls} placeholder="example.com" /></label>
          {!isCustomer && <OwnerSelect owners={owners} value={domainForm.owner_id} onChange={(v) => setDomainForm({ ...domainForm, owner_id: v })} />}
          <div className="flex items-end"><button className={btnPrimary} disabled={busy === "domain"}>{busy === "domain" ? "Adding…" : "Add mail domain"}</button></div>
        </form>

        {shownDomain && (
          <div className="mt-5 rounded-xl bg-amber-500/10 p-4 ring-1 ring-amber-600/25">
            <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
              <span className="text-[13.5px] font-bold text-amber-800 dark:text-amber-200">
                Publish these DNS records for {fStr(shownDomain, "domain")}
              </span>
              <button className={btnGhost} onClick={() => setShownDomain(null)}>Hide</button>
            </div>
            <dl className="space-y-2.5 text-[13px]">
              {([["DKIM selector", fStr(shownDomain, "dkim_selector")],
                 ["DKIM TXT value", fStr(shownDomain, "dkim_txt")],
                 ["SPF TXT value", fStr(shownDomain, "spf")],
                 ["DMARC TXT value", fStr(shownDomain, "dmarc")],
                 ["MX record", fStr(shownDomain, "mx")]] as const)
                .filter(([, v]) => v).map(([label, v]) => (
                  <div key={label}>
                    <dt className="font-semibold">{label}</dt>
                    <dd className="mt-0.5 flex flex-wrap items-start gap-2">
                      <code className="min-w-0 flex-1 break-all rounded-lg bg-white/70 px-3 py-2 font-mono text-[12px] dark:bg-black/30">{v}</code>
                      <CopyBtn text={v} />
                    </dd>
                  </div>
                ))}
            </dl>
            <p className={`mt-3 ${noteCls}`}>Use “DNS records” in the table below for the exact host names, then allow time for DNS to propagate.</p>
          </div>
        )}
      </section>

      <section className={`${card} overflow-hidden`}>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[720px] text-left text-[13.5px]">
            {tableHead(["Mail domain", "DKIM selector", "Actions"])}
            <tbody>
              {loading ? emptyRow(3, "Loading mail domains…")
                : domains.length ? domains.map((d) => (
                  <tr key={d.id} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                    <td className={`${tdCls} font-semibold`}>{fStr(d, "domain") || d.id}</td>
                    <td className={`${tdCls} font-mono text-[12.5px]`}>{fStr(d, "dkim_selector") || "—"}</td>
                    <td className={tdCls}>
                      <div className="flex flex-wrap gap-1.5">
                        <button className={btnGhost} onClick={() => void showDnsRecords(fStr(d, "domain"))}>DNS records</button>
                        <button className={btnGhost} disabled={busy === `dkim-${d.id}`} onClick={async () => {
                          if (!window.confirm(`Regenerate the DKIM key for ${fStr(d, "domain")}? The old DKIM DNS record stops working — you must publish the new one.`)) return;
                          const res = await run(`dkim-${d.id}`, () => api.regenerateDkim(d.id), "DKIM key regenerated. Publish the new DNS record below.");
                          if (res?.data) setShownDomain(res.data);
                          if (res) void load();
                        }}>{busy === `dkim-${d.id}` ? "…" : "Regenerate DKIM"}</button>
                        <button className={btnDanger} onClick={async () => {
                          if (window.confirm(`Delete mail domain ${fStr(d, "domain")}? Its mailboxes and aliases may stop working.`)) {
                            if (await run(`deldom-${d.id}`, () => api.deleteMailDomain(d.id), "Mail domain deleted.")) void load();
                          }
                        }}>Delete</button>
                      </div>
                    </td>
                  </tr>
                )) : emptyRow(3, demo ? "No mail domains in demo mode." : "No mail domains yet. Add one above.")}
            </tbody>
          </table>
        </div>
      </section>

      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Required DNS records</h2>
        <p className={`mb-4 ${noteCls}`}>Exact MX/SPF/DKIM/DMARC records to publish at your DNS provider for a domain.</p>
        <form className="flex flex-wrap items-end gap-3" onSubmit={(e) => { e.preventDefault(); void showDnsRecords(dnsDomain.trim()); }}>
          <label className="min-w-[220px] flex-1"><span className={labelCls}>Domain</span>
            <input required value={dnsDomain} onChange={(e) => setDnsDomain(e.target.value)} className={inputCls} placeholder="example.com" /></label>
          <button className={btnPrimary}>Show records</button>
        </form>
        {dnsRecords && (
          dnsRecords.length ? (
            <div className="mt-4 overflow-x-auto">
              <table className="w-full min-w-[720px] text-left text-[13px]">
                {tableHead(["Type", "Host", "Value", "Note", ""])}
                <tbody>
                  {dnsRecords.map((r, i) => (
                    <tr key={`${r.type}-${r.host}-${i}`} className="border-b border-slate-900/5 last:border-0 dark:border-white/5">
                      <td className={tdCls}><Badge tone="teal">{r.type}</Badge></td>
                      <td className={`${tdCls} break-all font-mono text-[12px]`}>{r.host}</td>
                      <td className={`${tdCls} break-all font-mono text-[12px]`}>{r.value}</td>
                      <td className={`${tdCls} text-slate-500 dark:text-slate-400`}>{r.note || "—"}</td>
                      <td className={tdCls}><CopyBtn text={r.value} /></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : <p className={`mt-4 ${noteCls}`}>No records returned for {dnsDomain}. Is it added as a mail domain above?</p>
        )}
      </section>

      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Add mailbox</h2>
        <p className={`mb-4 ${noteCls}`}>A real IMAP/POP3 mailbox with its own password. Quota 0 may mean unlimited, depending on server limits.</p>
        <form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3" onSubmit={async (e) => {
          e.preventDefault();
          if (!boxDomain) { setMsg({ kind: "err", text: "Add a mail domain first." }); return; }
          const res = await run("mailbox", () => api.createMailbox({
            local_part: boxForm.local_part.trim(), domain: boxDomain,
            password: boxForm.password, quota_mb: parseInt(boxForm.quota_mb || "0", 10),
            ...own(boxForm.owner_id),
          }), `Mailbox ${boxForm.local_part.trim()}@${boxDomain} created.`);
          if (res) {
            const email = fStr(res.data, "email") || `${boxForm.local_part.trim()}@${boxDomain}`;
            setCreatedBox({
              email, password: boxForm.password,
              webmailUrl: fStr(res.data, "webmail_url") || webmail?.url || "",
            });
            setBoxForm({ ...boxForm, local_part: "", password: "" });
            void load();
          }
        }}>
          <label><span className={labelCls}>Mailbox name</span>
            <input required value={boxForm.local_part} onChange={(e) => setBoxForm({ ...boxForm, local_part: e.target.value })} className={inputCls} placeholder="info" /></label>
          <label><span className={labelCls}>Domain</span>
            {domainNames.length ? (
              <select value={boxDomain} onChange={(e) => setBoxForm({ ...boxForm, domain: e.target.value })} className={inputCls}>
                {domainNames.map((d) => <option key={d} value={d}>@{d}</option>)}
              </select>
            ) : (
              <input value={boxForm.domain} onChange={(e) => setBoxForm({ ...boxForm, domain: e.target.value })} className={inputCls} placeholder="example.com (add mail domain first)" />
            )}</label>
          <label><span className={labelCls}>Password</span>
            <input required type="text" value={boxForm.password} onChange={(e) => setBoxForm({ ...boxForm, password: e.target.value })} className={inputCls} placeholder="Strong password" autoComplete="off" /></label>
          <label><span className={labelCls}>Quota (MB)</span>
            <input type="number" min="0" value={boxForm.quota_mb} onChange={(e) => setBoxForm({ ...boxForm, quota_mb: e.target.value })} className={inputCls} /></label>
          {!isCustomer && <OwnerSelect owners={owners} value={boxForm.owner_id} onChange={(v) => setBoxForm({ ...boxForm, owner_id: v })} />}
          <div className="flex items-end"><button className={btnPrimary} disabled={busy === "mailbox"}>{busy === "mailbox" ? "Creating…" : "Add mailbox"}</button></div>
        </form>
      </section>

      {createdBox && (
        <MailboxAccessPanel email={createdBox.email} password={createdBox.password}
          webmailUrl={createdBox.webmailUrl} demo={demo}
          onError={(text) => setMsg({ kind: "err", text })}
          onHide={() => setCreatedBox(null)} />
      )}
      <section className={`${card} overflow-hidden`}>
        <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
          <h2 className="text-[15px] font-extrabold tracking-tight">Mailboxes</h2>
          <Badge tone="teal">{mailboxes.length}</Badge>
          <button className={`${btnGhost} ml-auto`} disabled={demo} onClick={async () => { setLoading(true); await load(); setLoading(false); }}>↻ Refresh</button>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[760px] text-left text-[13.5px]">
            {tableHead(["Mailbox", "Domain", "Quota", "Autoresponder", "Actions"])}
            <tbody>
              {loading ? emptyRow(5, "Loading mailboxes…")
                : mailboxes.length ? mailboxes.map((m) => (
                  <tr key={m.id} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                    <td className={`${tdCls} font-semibold`}>{fStr(m, "email") || `${fStr(m, "local_part")}@${fStr(m, "domain")}`}</td>
                    <td className={tdCls}>{fStr(m, "domain") || "—"}</td>
                    <td className={`${tdCls} tabular-nums`}>{fNum(m, "quota_mb") ? `${fNum(m, "quota_mb")} MB` : "—"}</td>
                    <td className={tdCls}>{fBool(m, "autoresponder_enabled") ? <Badge tone="teal">On</Badge> : <Badge>Off</Badge>}</td>
                    <td className={tdCls}>
                      <div className="flex flex-wrap gap-1.5">
                        <WebmailButton demo={demo}
                          email={fStr(m, "email") || `${fStr(m, "local_part")}@${fStr(m, "domain")}`}
                          webmailUrl={webmailFor(m)}
                          onError={(text) => setMsg({ kind: "err", text })} />
                        <button className={btnGhost} onClick={() => {
                          setEditBox(m);
                          setEditForm({
                            quota_mb: String(fNum(m, "quota_mb") || ""),
                            password: "",
                            autoresponder_enabled: fBool(m, "autoresponder_enabled"),
                            autoresponder_subject: fStr(m, "autoresponder_subject"),
                            autoresponder_message: fStr(m, "autoresponder_message"),
                          });
                        }}>Edit</button>
                        <button className={btnDanger} onClick={async () => {
                          if (window.confirm(`Delete mailbox ${fStr(m, "email")}? Stored mail in it will be removed.`)) {
                            if (await run(`delbox-${m.id}`, () => api.deleteMailbox(m.id), "Mailbox deleted.")) void load();
                          }
                        }}>Delete</button>
                      </div>
                    </td>
                  </tr>
                )) : emptyRow(5, demo ? "No mailboxes in demo mode." : "No mailboxes yet. Add one above.")}
            </tbody>
          </table>
        </div>
        {editBox && (
          <form className="grid gap-3 border-t border-slate-900/5 p-5 dark:border-white/10 sm:grid-cols-2" onSubmit={async (e) => {
            e.preventDefault();
            const res = await run("editbox", () => api.patchMailbox(editBox.id, {
              quota_mb: parseInt(editForm.quota_mb || "0", 10),
              ...(editForm.password ? { password: editForm.password } : {}),
              autoresponder_enabled: editForm.autoresponder_enabled,
              autoresponder_subject: editForm.autoresponder_subject,
              autoresponder_message: editForm.autoresponder_message,
            }), `Mailbox ${fStr(editBox, "email")} updated.`);
            if (res) { setEditBox(null); void load(); }
          }}>
            <h3 className="text-[14px] font-bold sm:col-span-2">Edit {fStr(editBox, "email")}</h3>
            <label><span className={labelCls}>Quota (MB)</span>
              <input type="number" min="0" value={editForm.quota_mb} onChange={(e) => setEditForm({ ...editForm, quota_mb: e.target.value })} className={inputCls} /></label>
            <label><span className={labelCls}>New password (blank = keep)</span>
              <input type="text" value={editForm.password} onChange={(e) => setEditForm({ ...editForm, password: e.target.value })} className={inputCls} autoComplete="off" /></label>
            <label className="flex cursor-pointer items-center gap-2.5 self-end rounded-lg bg-sand-100 px-3.5 py-3 text-[13.5px] font-medium dark:bg-white/[.05]">
              <input type="checkbox" checked={editForm.autoresponder_enabled}
                onChange={(e) => setEditForm({ ...editForm, autoresponder_enabled: e.target.checked })} className="h-4 w-4" />
              Autoresponder (vacation reply)
            </label>
            <label><span className={labelCls}>Autoresponder subject</span>
              <input value={editForm.autoresponder_subject} onChange={(e) => setEditForm({ ...editForm, autoresponder_subject: e.target.value })} className={inputCls} placeholder="Out of office" /></label>
            <label className="sm:col-span-2"><span className={labelCls}>Autoresponder message</span>
              <textarea rows={3} value={editForm.autoresponder_message} onChange={(e) => setEditForm({ ...editForm, autoresponder_message: e.target.value })} className={inputCls} /></label>
            <div className="flex gap-2 sm:col-span-2">
              <button className={btnPrimary} disabled={busy === "editbox"}>{busy === "editbox" ? "Saving…" : "Save mailbox"}</button>
              <button type="button" className={btnGhost} onClick={() => setEditBox(null)}>Cancel</button>
            </div>
          </form>
        )}
      </section>

      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Aliases &amp; forwarders</h2>
        <p className={`mb-4 ${noteCls}`}>
          Alias/forwarder delivers mail for the source address to the destination.
          Catch-all receives mail for any address at a domain (source is typically *@example.com).
        </p>
        <form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4" onSubmit={async (e) => {
          e.preventDefault();
          const res = await run("alias", () => api.createMailAlias({
            source: aliasForm.source.trim(), destination: aliasForm.destination.trim(),
            kind: aliasForm.kind, ...own(aliasForm.owner_id),
          }), "Alias created.");
          if (res) { setAliasForm({ ...aliasForm, source: "", destination: "" }); void load(); }
        }}>
          <label><span className={labelCls}>Source address</span>
            <input required value={aliasForm.source} onChange={(e) => setAliasForm({ ...aliasForm, source: e.target.value })} className={inputCls} placeholder="sales@example.com" /></label>
          <label><span className={labelCls}>Destination</span>
            <input required value={aliasForm.destination} onChange={(e) => setAliasForm({ ...aliasForm, destination: e.target.value })} className={inputCls} placeholder="info@example.com" /></label>
          <label><span className={labelCls}>Type</span>
            <select value={aliasForm.kind} onChange={(e) => setAliasForm({ ...aliasForm, kind: e.target.value })} className={inputCls}>
              <option value="alias">Alias</option>
              <option value="forwarder">Forwarder</option>
              <option value="catch_all">Catch-all</option>
            </select></label>
          {!isCustomer && <OwnerSelect owners={owners} value={aliasForm.owner_id} onChange={(v) => setAliasForm({ ...aliasForm, owner_id: v })} />}
          <div className="flex items-end"><button className={btnPrimary} disabled={busy === "alias"}>{busy === "alias" ? "Creating…" : "Add alias"}</button></div>
        </form>
      </section>

      <section className={`${card} overflow-hidden`}>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[680px] text-left text-[13.5px]">
            {tableHead(["Source", "Destination", "Type", "Actions"])}
            <tbody>
              {loading ? emptyRow(4, "Loading aliases…")
                : aliases.length ? aliases.map((a) => (
                  <tr key={a.id} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                    <td className={`${tdCls} font-semibold`}>{fStr(a, "source") || a.id}</td>
                    <td className={tdCls}>{fStr(a, "destination") || "—"}</td>
                    <td className={tdCls}><Badge tone="teal">{(fStr(a, "kind") || "alias").replace("_", "-")}</Badge></td>
                    <td className={tdCls}>
                      <button className={btnDanger} onClick={async () => {
                        if (window.confirm(`Delete alias ${fStr(a, "source")} → ${fStr(a, "destination")}?`)) {
                          if (await run(`delalias-${a.id}`, () => api.deleteMailAlias(a.id), "Alias deleted.")) void load();
                        }
                      }}>Delete</button>
                    </td>
                  </tr>
                )) : emptyRow(4, demo ? "No aliases in demo mode." : "No aliases yet.")}
            </tbody>
          </table>
        </div>
      </section>

      {canQueue && (
      <section className={`${card} p-5`}>
        <div className="mb-3 flex flex-wrap items-center gap-2">
          <h2 className="text-[15px] font-bold">Mail queue</h2>
          {queue && <Badge tone={statusTone(queue.status)}>{queue.status || "unknown"}</Badge>}
          <button className={`${btnGhost} ml-auto`} disabled={demo} onClick={async () => {
            try { const r = await api.mailQueue(); setQueue(r.data); }
            catch (e) { setMsg({ kind: "err", text: errText(e) }); }
          }}>↻ Refresh queue</button>
        </div>
        {queue ? <pre className={preCls}>{queue.raw || "(queue empty)"}</pre>
          : <p className={noteCls}>{demo ? "No queue data in demo mode." : "Queue unavailable — see the error above."}</p>}
        <p className={`mt-3 ${noteCls}`}>A growing queue usually means receiving servers are deferring or rejecting mail — check PTR/SPF/DKIM/DMARC and the server IP's reputation.</p>
      </section>)}
    </div>
  );
}

/* ---------------- DNS ---------------- */

const DNS_TYPES = ["A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV", "CAA", "PTR"];

export function DnsPage({ demo, role = "super_admin", websites = [] }: { demo: boolean; role?: PanelRole; websites?: Website[] }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const isCustomer = role === "customer";
  const owners = useOwners(demo, !isCustomer);
  const [zones, setZones] = useState<DnsZoneResource[]>([]);
  const [zoneId, setZoneId] = useState("");
  const [records, setRecords] = useState<DnsRecordResource[]>([]);
  const [recordsLoading, setRecordsLoading] = useState(false);
  const [loading, setLoading] = useState(!demo);
  const [zoneForm, setZoneForm] = useState({ domain: "", owner_id: "" });
  const [recForm, setRecForm] = useState({ name: "@", type: "A", value: "", ttl: "3600", priority: "" });
  const [editRec, setEditRec] = useState<DnsRecordResource | null>(null);
  const [template, setTemplate] = useState({ kind: "full", ip: "" });
  const [zoneFile, setZoneFile] = useState("");
  const [prop, setProp] = useState({ domain: "", type: "A" });
  const [propResult, setPropResult] = useState<DnsPropagation | null>(null);

  const zone = zones.find((z) => z.id === zoneId) ?? zones[0];

  const loadZones = useCallback(async () => {
    const r = await api.dnsZones();
    const list = r.data ?? [];
    setZones(list);
    return list;
  }, []);
  const loadRecords = useCallback(async (id: string) => {
    setRecordsLoading(true);
    try {
      const r = await api.dnsRecords(id);
      setRecords(r.data ?? []);
    } finally { setRecordsLoading(false); }
  }, []);
  // rc6: after adding a domain/zone, auto-select that zone and load its
  // default records immediately — visible without a manual reload.
  const selectZoneAndLoad = useCallback(async (domain: string, knownId?: string) => {
    const list = await loadZones().catch(() => [] as DnsZoneResource[]);
    const found = list.find((z) => z.id === knownId)
      ?? list.find((z) => fStr(z, "domain").toLowerCase() === domain.trim().toLowerCase())
      ?? list[0];
    if (found) {
      setZoneId(found.id);
      await loadRecords(found.id).catch((e) => setMsg({ kind: "err", text: errText(e) }));
    }
    return found;
  }, [loadZones, loadRecords]);

  useEffect(() => {
    if (demo) return;
    loadZones().catch((e) => setMsg({ kind: "err", text: errText(e) })).finally(() => setLoading(false));
  }, [demo, loadZones]);
  useEffect(() => {
    if (demo || !zone?.id) { setRecords([]); return; }
    loadRecords(zone.id).catch((e) => setMsg({ kind: "err", text: errText(e) }));
  }, [demo, zone?.id, loadRecords]);

  const recBody = () => ({
    name: recForm.name.trim() || "@",
    type: recForm.type,
    value: recForm.value.trim(),
    ttl: parseInt(recForm.ttl || "3600", 10),
    ...(recForm.priority !== "" ? { priority: parseInt(recForm.priority, 10) } : {}),
  });

  return (
    <div className="space-y-5">
      <Banner msg={msg} />
      <StatStrip items={[
        { label: "DNS zones", value: String(zones.length), sub: "domains managed here", icon: "satellite" },
        { label: "Records (selected zone)", value: String(records.length), sub: "A · MX · TXT · CNAME…", icon: "card-index" },
        { label: "Templates", value: "Web + Mail", sub: "one-click record sets", icon: "memo" },
        { label: "Propagation", value: "Worldwide", sub: "check below", icon: "signal" },
      ]} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}

      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">DNS zones</h2>
        <p className={`mb-4 ${noteCls}`}>
          Zones here are served by this VPS only if they are authoritative: at your registrar, point
          the domain's nameservers (NS) to this server's hostnames and add glue records for its IP.
          Until then, the internet keeps using your registrar/DNS provider and edits here have no
          public effect. If you keep DNS at Cloudflare or your registrar, manage records there instead.
        </p>
        <form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3" onSubmit={async (e) => {
          e.preventDefault();
          const res = await run("zone", () => api.createDnsZone({
            domain: zoneForm.domain.trim(), ...(isCustomer ? {} : ownerBody(zoneForm.owner_id)),
          }), `DNS zone ${zoneForm.domain.trim()} created.`);
          if (res) {
            const createdDomain = zoneForm.domain.trim();
            setZoneForm({ ...zoneForm, domain: "" });
            await selectZoneAndLoad(createdDomain, res.data?.id);
          }
        }}>
          <label><span className={labelCls}>Domain</span>
            <input required value={zoneForm.domain} onChange={(e) => setZoneForm({ ...zoneForm, domain: e.target.value })} className={inputCls} placeholder="example.com" /></label>
          {!isCustomer && <OwnerSelect owners={owners} value={zoneForm.owner_id} onChange={(v) => setZoneForm({ ...zoneForm, owner_id: v })} />}
          <div className="flex items-end"><button className={btnPrimary} disabled={busy === "zone"}>{busy === "zone" ? "Creating…" : "Add zone"}</button></div>
        </form>
      </section>

      {(() => {
        const zoneDomains = new Set(zones.map((z) => fStr(z, "domain").toLowerCase()));
        const missing = [...new Set(websites.filter((w) => w.kind !== "redirect").map((w) => w.domain))]
          .filter((d) => !zoneDomains.has(d.toLowerCase()));
        return missing.length ? (
          <section className={`${card} p-5`}>
            <h2 className="mb-1 text-[15px] font-bold">Your domains without a DNS zone here</h2>
            <p className={`mb-3 ${noteCls}`}>These domains were added on Websites/Domains. Create their zone to see and edit the default records (A, www, MX, SPF, DMARC) right here.</p>
            <div className="flex flex-wrap gap-2">
              {missing.map((d) => (
                <span key={d} className="inline-flex items-center gap-1.5">
                  <Badge tone="amber">{d}</Badge>
                  <button className={btnGhost} disabled={busy === `zone-${d}`} onClick={async () => {
                    const res = await run(`zone-${d}`, () => api.createDnsZone({
                      domain: d, ...(isCustomer ? {} : ownerBody(zoneForm.owner_id)),
                    }), `DNS zone ${d} created with default records.`);
                    if (res) await selectZoneAndLoad(d, res.data?.id);
                  }}>{busy === `zone-${d}` ? "Creating…" : "Create zone + default records"}</button>
                </span>
              ))}
            </div>
          </section>
        ) : null;
      })()}

      <section className={`${card} overflow-hidden`}>
        <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
          <h2 className="text-[15px] font-extrabold tracking-tight">Zones</h2>
          <Badge tone="teal">{zones.length}</Badge>
          <button className={`${btnGhost} ml-auto`} disabled={demo} onClick={async () => {
            setLoading(true);
            const list = await loadZones().catch((e) => { setMsg({ kind: "err", text: errText(e) }); return [] as DnsZoneResource[]; });
            const current = list.find((z) => z.id === zoneId) ?? list[0];
            if (current) { setZoneId(current.id); await loadRecords(current.id).catch(() => undefined); }
            setLoading(false);
          }}>↻ Refresh zones + records</button>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[640px] text-left text-[13.5px]">
            {tableHead(["Zone", "Serial", "Actions"])}
            <tbody>
              {loading ? emptyRow(3, "Loading DNS zones…")
                : zones.length ? zones.map((z) => (
                  <tr key={z.id} className={`border-b border-slate-900/5 last:border-0 dark:border-white/5 ${zone?.id === z.id ? "bg-sand-50 dark:bg-white/[.03]" : ""}`}>
                    <td className={`${tdCls} font-semibold`}>{fStr(z, "domain") || z.id}
                      {zone?.id === z.id && <span className="ml-2"><Badge tone="teal">selected</Badge></span>}</td>
                    <td className={`${tdCls} tabular-nums`}>{fStr(z, "serial") || "—"}</td>
                    <td className={tdCls}>
                      <div className="flex flex-wrap gap-1.5">
                        <button className={btnGhost} onClick={() => { setZoneId(z.id); setZoneFile(""); setEditRec(null); if (!demo) void loadRecords(z.id).catch((e) => setMsg({ kind: "err", text: errText(e) })); }}>Manage records</button>
                        <button className={btnGhost} onClick={async () => {
                          if (demo) { setMsg(DEMO_MSG); return; }
                          try {
                            const r = await api.exportDnsZone(z.id);
                            setZoneId(z.id);
                            setZoneFile(r.data.zone_file || "(empty zone file)");
                          } catch (e) { setMsg({ kind: "err", text: errText(e) }); }
                        }}>Export</button>
                        <button className={btnDanger} onClick={async () => {
                          if (window.confirm(`Delete DNS zone ${fStr(z, "domain")} and all its records?`)) {
                            if (await run(`delzone-${z.id}`, () => api.deleteDnsZone(z.id), "DNS zone deleted.")) {
                              setZoneFile("");
                              await loadZones().catch(() => undefined);
                            }
                          }
                        }}>Delete</button>
                      </div>
                    </td>
                  </tr>
                )) : emptyRow(3, demo ? "No DNS zones in demo mode." : "No DNS zones yet. Add one above.")}
            </tbody>
          </table>
        </div>
        {zoneFile && (
          <div className="border-t border-slate-900/5 p-5 dark:border-white/10">
            <div className="mb-2 flex flex-wrap items-center gap-2">
              <h3 className="text-[14px] font-bold">Zone file{zone ? ` — ${fStr(zone, "domain")}` : ""}</h3>
              <span className="ml-auto flex gap-1.5">
                <CopyBtn text={zoneFile} />
                <button className={btnGhost} onClick={() => {
                  const url = URL.createObjectURL(new Blob([zoneFile], { type: "text/plain" }));
                  const a = document.createElement("a");
                  a.href = url;
                  a.download = `${zone ? fStr(zone, "domain") : "zone"}.zone`;
                  document.body.appendChild(a); a.click(); a.remove();
                  URL.revokeObjectURL(url);
                }}>Download .zone</button>
                <button className={btnGhost} onClick={() => setZoneFile("")}>Hide</button>
              </span>
            </div>
            <pre className={preCls}>{zoneFile}</pre>
          </div>
        )}
      </section>

      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Records{zone ? ` — ${fStr(zone, "domain")}` : ""}</h2>
        <p className={`mb-4 ${noteCls}`}>
          Name <code className="font-semibold">@</code> = the domain itself, <code className="font-semibold">www</code> = www subdomain.
          Priority is used by MX/SRV records. Changes take effect after DNS propagation (TTL).
        </p>
        <form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-6" onSubmit={async (e) => {
          e.preventDefault();
          if (!zone) { setMsg({ kind: "err", text: "Add/select a DNS zone first." }); return; }
          const res = editRec
            ? await run("record", () => api.patchDnsRecord(editRec.id, recBody()), "Record updated.")
            : await run("record", () => api.createDnsRecord(zone.id, recBody()), "Record added.");
          if (res) {
            setEditRec(null);
            setRecForm({ ...recForm, value: "", priority: "" });
            await loadRecords(zone.id).catch(() => undefined);
            await loadZones().catch(() => undefined);
          }
        }}>
          <label><span className={labelCls}>Name</span>
            <input required value={recForm.name} onChange={(e) => setRecForm({ ...recForm, name: e.target.value })} className={inputCls} placeholder="@" /></label>
          <label><span className={labelCls}>Type</span>
            <select value={recForm.type} onChange={(e) => setRecForm({ ...recForm, type: e.target.value })} className={inputCls}>
              {DNS_TYPES.map((t) => <option key={t} value={t}>{t}</option>)}
            </select></label>
          <label className="lg:col-span-2"><span className={labelCls}>Value</span>
            <input required value={recForm.value} onChange={(e) => setRecForm({ ...recForm, value: e.target.value })} className={inputCls} placeholder="203.0.113.10" /></label>
          <label><span className={labelCls}>TTL (sec)</span>
            <input type="number" min="60" value={recForm.ttl} onChange={(e) => setRecForm({ ...recForm, ttl: e.target.value })} className={inputCls} /></label>
          <label><span className={labelCls}>Priority</span>
            <input type="number" min="0" value={recForm.priority} onChange={(e) => setRecForm({ ...recForm, priority: e.target.value })} className={inputCls} placeholder="MX/SRV only" /></label>
          <div className="flex items-end gap-2 lg:col-span-6">
            <button className={btnPrimary} disabled={busy === "record" || !zone}>
              {busy === "record" ? "Saving…" : editRec ? "Save record" : "Add record"}
            </button>
            {editRec && <button type="button" className={btnGhost} onClick={() => setEditRec(null)}>Cancel edit</button>}
          </div>
        </form>

        <form className="mt-5 grid gap-3 border-t border-slate-900/5 pt-5 dark:border-white/10 sm:grid-cols-2 lg:grid-cols-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!zone) { setMsg({ kind: "err", text: "Add/select a DNS zone first." }); return; }
            if (!window.confirm(`Apply the "${template.kind}" template to ${fStr(zone, "domain")} using IP ${template.ip}? This adds or replaces template records in the zone.`)) return;
            const res = await run("template", () => api.applyDnsTemplate(zone.id, template.kind, template.ip.trim()),
              `Template "${template.kind}" applied to ${fStr(zone, "domain")}.`);
            if (res) { await loadRecords(zone.id).catch(() => undefined); await loadZones().catch(() => undefined); }
          }}>
          <label><span className={labelCls}>Record template</span>
            <select value={template.kind} onChange={(e) => setTemplate({ ...template, kind: e.target.value })} className={inputCls}>
              <option value="web">Web (A / www)</option>
              <option value="mail">Mail (MX / SPF / DMARC)</option>
              <option value="full">Full (web + mail)</option>
            </select></label>
          <label><span className={labelCls}>Server IP</span>
            <input required value={template.ip} onChange={(e) => setTemplate({ ...template, ip: e.target.value })} className={inputCls} placeholder="203.0.113.10" /></label>
          <div className="flex items-end">
            <button className={btnGhost} disabled={busy === "template" || !zone}>{busy === "template" ? "Applying…" : "Apply template"}</button>
          </div>
          <p className={`${noteCls} self-end`}>Templates are a starting point — review every record afterwards, especially mail records.</p>
        </form>
      </section>

      <section className={`${card} overflow-hidden`}>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[820px] text-left text-[13.5px]">
            {tableHead(["Name", "Type", "Value", "TTL", "Priority", "Actions"])}
            <tbody>
              {recordsLoading ? emptyRow(6, `Loading default records for ${zone ? fStr(zone, "domain") : "zone"}…`)
                : !zone ? emptyRow(6, demo ? "No records in demo mode." : "Select a zone to see its records.")
                : records.length ? records.map((r) => (
                  <tr key={r.id} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                    <td className={`${tdCls} font-semibold`}>{fStr(r, "name") || "@"}</td>
                    <td className={tdCls}><Badge tone="teal">{fStr(r, "type")}</Badge></td>
                    <td className={`${tdCls} max-w-[340px] break-all font-mono text-[12px]`}>{fStr(r, "value")}</td>
                    <td className={`${tdCls} tabular-nums`}>{fStr(r, "ttl") || "—"}</td>
                    <td className={`${tdCls} tabular-nums`}>{fStr(r, "priority") || "—"}</td>
                    <td className={tdCls}>
                      <div className="flex flex-wrap gap-1.5">
                        <button className={btnGhost} onClick={() => {
                          setEditRec(r);
                          setRecForm({
                            name: fStr(r, "name") || "@", type: fStr(r, "type") || "A",
                            value: fStr(r, "value"), ttl: fStr(r, "ttl") || "3600",
                            priority: fStr(r, "priority"),
                          });
                        }}>Edit</button>
                        <button className={btnDanger} onClick={async () => {
                          if (window.confirm(`Delete ${fStr(r, "type")} record ${fStr(r, "name")} → ${fStr(r, "value")}?`)) {
                            if (await run(`delrec-${r.id}`, () => api.deleteDnsRecord(r.id), "Record deleted.")) {
                              await loadRecords(zone.id).catch(() => undefined);
                              await loadZones().catch(() => undefined);
                            }
                          }
                        }}>Delete</button>
                      </div>
                    </td>
                  </tr>
                )) : emptyRow(6, "No records in this zone yet. Add one above, or apply the Full template to create the default A/www/MX/SPF/DMARC records.")}
            </tbody>
          </table>
        </div>
      </section>

      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Propagation check</h2>
        <p className={`mb-4 ${noteCls}`}>Looks up what public DNS currently returns for a domain — use it after changing records or nameservers.</p>
        <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
          e.preventDefault();
          if (demo) { setMsg(DEMO_MSG); return; }
          setPropResult(null);
          try {
            const r = await api.dnsPropagation(prop.domain.trim(), prop.type);
            setPropResult(r.data);
          } catch (err) { setMsg({ kind: "err", text: errText(err) }); }
        }}>
          <label className="min-w-[220px] flex-1"><span className={labelCls}>Domain</span>
            <input required value={prop.domain} onChange={(e) => setProp({ ...prop, domain: e.target.value })} className={inputCls} placeholder="example.com" /></label>
          <label className="w-[140px]"><span className={labelCls}>Type</span>
            <select value={prop.type} onChange={(e) => setProp({ ...prop, type: e.target.value })} className={inputCls}>
              {DNS_TYPES.map((t) => <option key={t} value={t}>{t}</option>)}
            </select></label>
          <button className={btnPrimary}>Check</button>
        </form>
        {propResult && (
          <div className="mt-4 rounded-xl bg-sand-100 px-4 py-3 text-[13.5px] dark:bg-white/[.05]">
            <div className="font-semibold">{propResult.type} records for {propResult.domain}</div>
            {propResult.error
              ? <p className="mt-1 text-red-700 dark:text-red-300">{propResult.error}</p>
              : propResult.values?.length
                ? <ul className="mt-1.5 space-y-1 font-mono text-[12.5px]">{propResult.values.map((v) => <li key={v} className="break-all">{v}</li>)}</ul>
                : <p className={`mt-1 ${noteCls}`}>No {propResult.type} records found in public DNS yet — propagation may still be pending, or the zone is not authoritative.</p>}
          </div>
        )}
      </section>
    </div>
  );
}

/* ---------------- FTP ---------------- */

export function FtpPage({ websites, demo }: { websites: Website[]; demo: boolean }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  const [accounts, setAccounts] = useState<FtpAccountResource[]>([]);
  const [loading, setLoading] = useState(!demo);
  const [form, setForm] = useState({ username: "", password: "", website_id: "" });
  const [resetFor, setResetFor] = useState<FtpAccountResource | null>(null);
  const [resetPassword, setResetPassword] = useState("");
  const [createdFtp, setCreatedFtp] = useState<{ username: string; password: string; domain: string } | null>(null);
  const websiteId = form.website_id || websites[0]?.id || "";

  const load = useCallback(async () => {
    const r = await api.ftpAccounts();
    setAccounts(Array.isArray(r.data) ? r.data.filter(Boolean) : []);
  }, []);
  useEffect(() => {
    if (demo) return;
    load().catch((e) => setMsg({ kind: "err", text: errText(e) })).finally(() => setLoading(false));
  }, [demo, load]);

  const siteDomain = (a: FtpAccountResource) =>
    fStr(a, "domain") || websites.find((w) => w.id === fStr(a, "website_id"))?.domain || "—";

  return (
    <div className="space-y-5">
      <Banner msg={msg} />
      <StatStrip items={[
        { label: "FTP accounts", value: String(accounts.length), sub: "jailed per website", icon: "folder-open" },
        { label: "Websites", value: String(websites.length), sub: "available home folders", icon: "laptop" },
        { label: "Security", value: "Jailed", sub: "cannot leave the site folder", icon: "locked" },
        { label: "Alternative", value: "File Manager", sub: "no FTP client needed", icon: "folder" },
      ]} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}

      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">Add FTP account</h2>
        <p className={`mb-4 ${noteCls}`}>
          The account is jailed to the selected website's home folder. Connect with an FTP client
          (e.g. FileZilla) to this server's hostname or IP, port 21 unless your admin says otherwise.
          Plain FTP sends the password unencrypted — use a strong, unique password, and prefer
          SFTP/SSH keys (Security page) where possible.
        </p>
        <form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4" onSubmit={async (e) => {
          e.preventDefault();
          if (!websiteId) { setMsg({ kind: "err", text: "Add a website first (Websites page)." }); return; }
          const res = await run("ftp", () => api.createFtpAccount({
            username: form.username.trim(), password: form.password, website_id: websiteId,
          }), `FTP account ${form.username.trim()} created.`);
          if (res) {
            setCreatedFtp({ username: form.username.trim(), password: form.password,
              domain: websites.find((w) => w.id === websiteId)?.domain || "" });
            setForm({ ...form, username: "", password: "" }); void load();
          }
        }}>
          <label><span className={labelCls}>Username</span>
            <input required value={form.username} onChange={(e) => setForm({ ...form, username: e.target.value })} className={inputCls} placeholder="ftpuser" autoComplete="off" /></label>
          <label><span className={labelCls}>Password</span>
            <input required type="text" value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} className={inputCls} placeholder="Strong password" autoComplete="off" /></label>
          <label><span className={labelCls}>Website (home folder)</span>
            <select value={websiteId} onChange={(e) => setForm({ ...form, website_id: e.target.value })} className={inputCls}>
              {websites.length ? websites.map((w) => <option key={w.id} value={w.id}>{w.domain}</option>)
                : <option value="">No websites yet</option>}
            </select></label>
          <div className="flex items-end"><button className={btnPrimary} disabled={busy === "ftp"}>{busy === "ftp" ? "Creating…" : "Add FTP account"}</button></div>
        </form>
        {createdFtp && (
          <div className="mt-5">
            <AccessCard title="FTP account ready" icon="folder-open" onClose={() => setCreatedFtp(null)}
              rows={[
                { label: "FTP host", value: createdFtp.domain ? `ftp.${createdFtp.domain}` : "", mono: true },
                { label: "Port", value: "21", mono: true },
                { label: "Username", value: createdFtp.username, mono: true },
                { label: "Password", value: createdFtp.password, secret: true },
                { label: "Website", value: createdFtp.domain, mono: true },
              ]}
              hint="Connect with FileZilla or any FTP client. Plain FTP is unencrypted — prefer SFTP/SSH keys where possible." />
          </div>
        )}
      </section>

      <section className={`${card} overflow-hidden`}>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[760px] text-left text-[13.5px]">
            {tableHead(["Username", "Website", "Home folder", "Actions"])}
            <tbody>
              {loading ? emptyRow(4, "Loading FTP accounts…")
                : accounts.length ? accounts.map((a) => (
                  <tr key={a.id} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                    <td className={`${tdCls} font-semibold`}>{fStr(a, "username") || a.id}</td>
                    <td className={tdCls}>{siteDomain(a)}</td>
                    <td className={`${tdCls} break-all font-mono text-[12px]`}>{fStr(a, "home") || "—"}</td>
                    <td className={tdCls}>
                      <div className="flex flex-wrap gap-1.5">
                        <button className={btnGhost} onClick={() => { setResetFor(a); setResetPassword(""); }}>Change password</button>
                        <button className={btnDanger} onClick={async () => {
                          if (window.confirm(`Delete FTP account ${fStr(a, "username")}? Website files are not deleted.`)) {
                            if (await run(`delftp-${a.id}`, () => api.deleteFtpAccount(a.id), "FTP account deleted.")) void load();
                          }
                        }}>Delete</button>
                      </div>
                    </td>
                  </tr>
                )) : emptyRow(4, demo ? "No FTP accounts in demo mode." : "No FTP accounts yet. Add one above.")}
            </tbody>
          </table>
        </div>
        {resetFor && (
          <form className="flex flex-wrap items-end gap-3 border-t border-slate-900/5 p-5 dark:border-white/10" onSubmit={async (e) => {
            e.preventDefault();
            const res = await run("resetftp", () => api.patchFtpAccount(resetFor.id, resetPassword),
              `Password changed for ${fStr(resetFor, "username")}.`);
            if (res) setResetFor(null);
          }}>
            <label className="min-w-[240px] flex-1"><span className={labelCls}>New password for {fStr(resetFor, "username")}</span>
              <input required type="text" value={resetPassword} onChange={(e) => setResetPassword(e.target.value)} className={inputCls} autoComplete="off" /></label>
            <button className={btnPrimary} disabled={busy === "resetftp"}>{busy === "resetftp" ? "Saving…" : "Save password"}</button>
            <button type="button" className={btnGhost} onClick={() => setResetFor(null)}>Cancel</button>
          </form>
        )}
      </section>
    </div>
  );
}

/* ---------------- Security (v0.4) ---------------- */

function AuditTable({ title, items, loading, demo, emptyText }: {
  title: string; items: AuditResource[]; loading: boolean; demo: boolean; emptyText: string;
}) {
  return (
    <section className={`${card} overflow-hidden`}>
      <div className="px-5 py-4"><h2 className="text-[15px] font-bold">{title}</h2></div>
      <div className="overflow-x-auto">
        <table className="w-full min-w-[820px] text-left text-[13.5px]">
          {tableHead(["When", "Action", "Target / detail", "User", "IP", "Result"])}
          <tbody>
            {loading ? emptyRow(6, `Loading ${title.toLowerCase()}…`)
              : items.length ? items.slice(0, 50).map((a) => {
                const ok = a.fields?.success === undefined ? null : fBool(a, "success");
                return (
                  <tr key={a.id} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                    <td className={`${tdCls} whitespace-nowrap`}>{fmtDate(a.created_at || fStr(a, "created_at"))}</td>
                    <td className={`${tdCls} font-semibold`}>{fStr(a, "action") || "—"}</td>
                    <td className={`${tdCls} max-w-[300px] break-words`}>
                      {fStr(a, "target") || "—"}
                      {fStr(a, "detail") && <div className="text-[12px] text-slate-500 dark:text-slate-400">{fStr(a, "detail")}</div>}
                    </td>
                    <td className={tdCls}>{fStr(a, "email") || "—"}</td>
                    <td className={`${tdCls} tabular-nums`}>{fStr(a, "ip") || "—"}</td>
                    <td className={tdCls}>{ok === null ? <Badge>—</Badge> : ok ? <Badge tone="green">success</Badge> : <Badge tone="red">failed</Badge>}</td>
                  </tr>
                );
              }) : emptyRow(6, demo ? `No ${title.toLowerCase()} in demo mode.` : emptyText)}
          </tbody>
        </table>
      </div>
    </section>
  );
}

export function SecurityPageV4({ demo, role = "super_admin" }: { demo: boolean; role?: PanelRole }) {
  const [msg, setMsg] = useState<Msg>(null);
  const { busy, run } = useRunner(demo, setMsg);
  // rc5 backend roles: fail2ban + firewall-rules READ = admin+reseller,
  // firewall writes + SSH keys = super_admin only, audit/login-history =
  // any role but owner-scoped (admin sees all). Customers get only their
  // own 2FA + password/session security and call none of the above.
  const isAdmin = role === "super_admin";
  const isCustomer = role === "customer";
  const canServerSecurity = !isCustomer; // fail2ban/firewall read, own audit
  const [pwForm, setPwForm] = useState({ current: "", next: "", confirm: "" });
  const [loading, setLoading] = useState(!demo);
  const [twoFa, setTwoFa] = useState<boolean | null>(null);
  const [enroll, setEnroll] = useState<{ secret: string; otpauth_url: string } | null>(null);
  const [confirmCode, setConfirmCode] = useState("");
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([]);
  const [disableForm, setDisableForm] = useState({ password: "", code: "" });
  const [fail2ban, setFail2ban] = useState<Fail2banInfo | null>(null);
  const [firewall, setFirewall] = useState<FirewallRulesInfo | null>(null);
  const [fwForm, setFwForm] = useState({ port: "", proto: "tcp", action: "allow" });
  const [sshKeys, setSshKeys] = useState<SshKey[]>([]);
  const [keyForm, setKeyForm] = useState({ public_key: "", label: "" });
  const [audit, setAudit] = useState<AuditResource[]>([]);
  const [logins, setLogins] = useState<AuditResource[]>([]);

  const load = useCallback(async () => {
    // Only call endpoints this role may use — no 403 noise for customers.
    const jobs: [string, Promise<unknown>][] = [["t", api.twoFactorStatus()]];
    if (canServerSecurity) jobs.push(["f", api.fail2ban()], ["w", api.firewallRules()],
      ["a", api.auditLog()], ["l", api.loginHistory()]);
    if (isAdmin) jobs.push(["k", api.sshKeys()]);
    const settled = await Promise.allSettled(jobs.map(([, p]) => p));
    const byKey = new Map(jobs.map(([key], i) => [key, settled[i]]));
    const data = <T,>(key: string): T | undefined => {
      const r = byKey.get(key);
      return r?.status === "fulfilled" ? (r.value as { data?: T }).data : undefined;
    };
    const t = data<{ enabled?: boolean }>("t");
    if (t) setTwoFa(!!t.enabled);
    const f = data<Fail2banInfo>("f"); if (f) setFail2ban(f);
    const w = data<FirewallRulesInfo>("w"); if (w) setFirewall(w);
    const k = data<SshKey[]>("k"); if (k) setSshKeys(k ?? []);
    const a = data<AuditResource[]>("a"); if (a) setAudit(a ?? []);
    const l = data<AuditResource[]>("l"); if (l) setLogins(l ?? []);
    const failed = settled.find((r) => r.status === "rejected") as PromiseRejectedResult | undefined;
    if (failed) setMsg({ kind: "err", text: errText(failed.reason) });
  }, [canServerSecurity, isAdmin]);
  useEffect(() => {
    if (demo) return;
    load().finally(() => setLoading(false));
  }, [demo, load]);

  return (
    <div className="space-y-5">
      <Banner msg={msg} />
      {demo && <Banner msg={{ kind: "err", text: DEMO_NOTE }} />}
      <div className="flex">
        <button className={`${btnGhost} ml-auto`} disabled={loading || demo}
          onClick={async () => { setLoading(true); setMsg(null); await load(); setLoading(false); }}>
          {loading ? "Refreshing…" : "↻ Refresh all"}
        </button>
      </div>

      <section className={`${card} p-5`}>
        <div className="mb-1 flex flex-wrap items-center gap-2">
          <h2 className="text-[15px] font-bold">Two-factor authentication (2FA)</h2>
          {twoFa !== null && <Badge tone={twoFa ? "green" : "amber"}>{twoFa ? "Enabled" : "Not enabled"}</Badge>}
        </div>
        <p className={`mb-4 ${noteCls}`}>
          Protects your panel login with a 6-digit code from an authenticator app
          (Google Authenticator, Aegis, 1Password…). Recovery codes work once each if you lose the app —
          store them somewhere safe, they are shown only once.
        </p>

        {recoveryCodes.length > 0 && (
          <div className="mb-4 rounded-xl bg-amber-500/10 p-4 ring-1 ring-amber-600/30">
            <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
              <span className="text-[13px] font-bold text-amber-800 dark:text-amber-200">⚠ Save these recovery codes now — shown only once</span>
              <CopyBtn text={recoveryCodes.join("\n")} />
            </div>
            <pre className="overflow-x-auto whitespace-pre-wrap break-all rounded-lg bg-white/70 p-3 font-mono text-[13px] dark:bg-black/30">{recoveryCodes.join("\n")}</pre>
            <button className="mt-3 text-[12.5px] font-semibold text-amber-800 underline dark:text-amber-200" onClick={() => setRecoveryCodes([])}>
              I have saved them — hide
            </button>
          </div>
        )}

        {twoFa === false && !enroll && (
          <button className={btnPrimary} disabled={busy === "enroll"} onClick={async () => {
            const res = await run("enroll", () => api.twoFactorEnroll(), "Scan or enter the secret in your authenticator app, then confirm with a code.");
            if (res?.data) setEnroll(res.data);
          }}>{busy === "enroll" ? "Starting…" : "Enable 2FA"}</button>
        )}

        {enroll && (
          <div className="space-y-4">
            <div className="rounded-xl bg-sand-100 p-4 text-[13.5px] dark:bg-white/[.05]">
              <div className="font-semibold">1. Add this secret to your authenticator app</div>
              <div className="mt-2 flex flex-wrap items-start gap-2">
                <code className="min-w-0 flex-1 break-all rounded-lg bg-white/80 px-3 py-2 font-mono text-[13px] dark:bg-black/30">{enroll.secret}</code>
                <CopyBtn text={enroll.secret} />
              </div>
              {enroll.otpauth_url && (
                <>
                  <div className={`mt-3 ${noteCls}`}>Or open this otpauth link on the device with your authenticator app:</div>
                  <div className="mt-1 flex flex-wrap items-start gap-2">
                    <a href={enroll.otpauth_url} className="min-w-0 flex-1 break-all font-mono text-[12px] text-pine-700 underline dark:text-mint-400">{enroll.otpauth_url}</a>
                    <CopyBtn text={enroll.otpauth_url} />
                  </div>
                </>
              )}
            </div>
            <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
              e.preventDefault();
              const res = await run("confirm2fa", () => api.twoFactorConfirm(confirmCode.trim()),
                "2FA enabled. Save your recovery codes below.");
              if (res) {
                setRecoveryCodes(res.data?.recovery_codes ?? []);
                setEnroll(null); setConfirmCode("");
                void load();
              }
            }}>
              <label className="w-[220px]"><span className={labelCls}>2. Enter the 6-digit code</span>
                <input required value={confirmCode} onChange={(e) => setConfirmCode(e.target.value)} className={`${inputCls} font-mono`}
                  placeholder="123456" inputMode="numeric" autoComplete="one-time-code" /></label>
              <button className={btnPrimary} disabled={busy === "confirm2fa"}>{busy === "confirm2fa" ? "Confirming…" : "Confirm & enable"}</button>
              <button type="button" className={btnGhost} onClick={() => setEnroll(null)}>Cancel</button>
            </form>
          </div>
        )}

        {twoFa === true && (
          <form className="flex flex-wrap items-end gap-3" onSubmit={async (e) => {
            e.preventDefault();
            if (!window.confirm("Disable two-factor authentication for your account?")) return;
            const res = await run("disable2fa", () => api.twoFactorDisable(disableForm.password, disableForm.code.trim()),
              "2FA disabled for your account.");
            if (res) { setDisableForm({ password: "", code: "" }); setRecoveryCodes([]); void load(); }
          }}>
            <label className="min-w-[200px] flex-1"><span className={labelCls}>Current password</span>
              <input required type="password" value={disableForm.password} onChange={(e) => setDisableForm({ ...disableForm, password: e.target.value })}
                className={inputCls} autoComplete="current-password" /></label>
            <label className="w-[220px]"><span className={labelCls}>6-digit or recovery code</span>
              <input required value={disableForm.code} onChange={(e) => setDisableForm({ ...disableForm, code: e.target.value })}
                className={`${inputCls} font-mono`} placeholder="123456" autoComplete="one-time-code" /></label>
            <button className={btnDanger} disabled={busy === "disable2fa"}>{busy === "disable2fa" ? "Disabling…" : "Disable 2FA"}</button>
          </form>
        )}
        {twoFa === null && !loading && <p className={noteCls}>{demo ? "2FA status is not available in demo mode." : "2FA status unavailable — see the error above."}</p>}
      </section>

      {isCustomer && (
        <section className={`${card} p-5`}>
          <h2 className="mb-1 text-[15px] font-bold">Password &amp; sessions</h2>
          <p className={`mb-4 ${noteCls}`}>
            Change your panel password here. Changing it signs out your other
            signed-in sessions; this session stays signed in.
          </p>
          <form className="grid gap-3 sm:grid-cols-3" onSubmit={async (e) => {
            e.preventDefault();
            if (pwForm.next !== pwForm.confirm) { setMsg({ kind: "err", text: "New passwords do not match." }); return; }
            const res = await run("pw", () => api.changePassword(pwForm.current, pwForm.next),
              "Password changed. Other sessions have been signed out.");
            if (res) setPwForm({ current: "", next: "", confirm: "" });
          }}>
            <label><span className={labelCls}>Current password</span>
              <input required type="password" value={pwForm.current} autoComplete="current-password"
                onChange={(e) => setPwForm({ ...pwForm, current: e.target.value })} className={inputCls} /></label>
            <label><span className={labelCls}>New password (min 8 characters)</span>
              <input required type="password" value={pwForm.next} autoComplete="new-password"
                onChange={(e) => setPwForm({ ...pwForm, next: e.target.value })} className={inputCls} /></label>
            <label><span className={labelCls}>Confirm new password</span>
              <input required type="password" value={pwForm.confirm} autoComplete="new-password"
                onChange={(e) => setPwForm({ ...pwForm, confirm: e.target.value })} className={inputCls} /></label>
            <div className="flex items-end">
              <button className={btnPrimary} disabled={busy === "pw"}>{busy === "pw" ? "Changing…" : "Change password"}</button>
            </div>
          </form>
        </section>
      )}

      {canServerSecurity && (
      <div className="grid gap-5 xl:grid-cols-2">
        <section className={`${card} p-5`}>
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <h2 className="text-[15px] font-bold">Fail2ban</h2>
            {fail2ban && <Badge tone={statusTone(fail2ban.status)}>● {fail2ban.status || "unknown"}</Badge>}
          </div>
          {loading && !fail2ban ? <p className={noteCls}>Loading fail2ban…</p>
            : fail2ban ? (
              <>
                {fail2ban.jails?.length ? (
                  <div className="overflow-x-auto">
                    <table className="w-full min-w-[380px] text-left text-[13.5px]">
                      {tableHead(["Jail", "Status", "Banned IPs"])}
                      <tbody>
                        {fail2ban.jails.map((j) => (
                          <tr key={j.name} className="border-b border-slate-900/5 last:border-0 dark:border-white/5">
                            <td className={`${tdCls} font-semibold`}>{j.name}</td>
                            <td className={tdCls}><Badge tone={statusTone(j.status)}>{j.status || "unknown"}</Badge></td>
                            <td className={`${tdCls} tabular-nums`}>{j.banned_count ?? 0}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ) : <p className={noteCls}>No jails reported.</p>}
                {fail2ban.raw && <details className="mt-3"><summary className="cursor-pointer text-[12.5px] font-semibold">Raw output</summary>
                  <pre className={`${preCls} mt-2`}>{fail2ban.raw}</pre></details>}
              </>
            ) : <p className={noteCls}>{demo ? "No fail2ban data in demo mode." : "Fail2ban status unavailable — see the error above."}</p>}
          <p className={`mt-3 ${noteCls}`}>Fail2ban temporarily bans IPs after repeated failed logins (SSH and panel, depending on jail setup).</p>
        </section>

        <section className={`${card} p-5`}>
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <h2 className="text-[15px] font-bold">Firewall (UFW)</h2>
            {firewall && <Badge tone={statusTone(firewall.status)}>● {firewall.status || "unknown"}</Badge>}
          </div>
          {loading && !firewall ? <p className={noteCls}>Loading firewall rules…</p>
            : firewall ? (
              <>
                {firewall.rules?.length ? (
                  <div className="overflow-x-auto">
                    <table className="w-full min-w-[440px] text-left text-[13.5px]">
                      {tableHead(["Port", "Proto", "Action", "From", ""])}
                      <tbody>
                        {firewall.rules.map((r, i) => (
                          <tr key={`${r.port}-${r.proto}-${r.action}-${i}`} className="border-b border-slate-900/5 last:border-0 dark:border-white/5">
                            <td className={`${tdCls} font-semibold tabular-nums`}>{r.port}</td>
                            <td className={tdCls}>{r.proto}</td>
                            <td className={tdCls}><Badge tone={String(r.action).toLowerCase().includes("allow") ? "green" : "red"}>{r.action}</Badge></td>
                            <td className={tdCls}>{r.from || "Anywhere"}</td>
                            <td className={tdCls}>
                              {isAdmin && (
                              <button className={btnDanger} disabled={busy === `fw-${i}`} onClick={async () => {
                                const port = parseInt(String(r.port), 10);
                                const warn = port === 22
                                  ? "This is the SSH port — removing its allow rule can lock you out of the server. "
                                  : "";
                                if (!window.confirm(`${warn}Delete firewall rule ${r.action} ${r.port}/${r.proto}?`)) return;
                                if (await run(`fw-${i}`, () => api.deleteFirewallRule(port, r.proto, r.action), "Firewall rule deleted.")) void load();
                              }}>Delete</button>)}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ) : <p className={noteCls}>No rules reported.</p>}
                {firewall.raw && <details className="mt-3"><summary className="cursor-pointer text-[12.5px] font-semibold">Raw output</summary>
                  <pre className={`${preCls} mt-2`}>{firewall.raw}</pre></details>}
              </>
            ) : <p className={noteCls}>{demo ? "No firewall data in demo mode." : "Firewall rules unavailable — see the error above."}</p>}

          {isAdmin ? (
          <form className="mt-4 grid gap-3 border-t border-slate-900/5 pt-4 dark:border-white/10 sm:grid-cols-4" onSubmit={async (e) => {
            e.preventDefault();
            const port = parseInt(fwForm.port, 10);
            if (!Number.isFinite(port) || port < 1 || port > 65535) { setMsg({ kind: "err", text: "Enter a port between 1 and 65535." }); return; }
            if (fwForm.action === "deny" && port === 22 && !window.confirm("Denying port 22 can lock you out of SSH. Continue?")) return;
            const res = await run("fwadd", () => api.addFirewallRule(port, fwForm.proto, fwForm.action),
              `Firewall rule added: ${fwForm.action} ${port}/${fwForm.proto}.`);
            if (res) { setFwForm({ ...fwForm, port: "" }); void load(); }
          }}>
            <label><span className={labelCls}>Port</span>
              <input required type="number" min="1" max="65535" value={fwForm.port} onChange={(e) => setFwForm({ ...fwForm, port: e.target.value })} className={inputCls} placeholder="2087" /></label>
            <label><span className={labelCls}>Protocol</span>
              <select value={fwForm.proto} onChange={(e) => setFwForm({ ...fwForm, proto: e.target.value })} className={inputCls}>
                <option value="tcp">TCP</option>
                <option value="udp">UDP</option>
              </select></label>
            <label><span className={labelCls}>Action</span>
              <select value={fwForm.action} onChange={(e) => setFwForm({ ...fwForm, action: e.target.value })} className={inputCls}>
                <option value="allow">Allow</option>
                <option value="deny">Deny</option>
              </select></label>
            <div className="flex items-end"><button className={btnPrimary} disabled={busy === "fwadd"}>{busy === "fwadd" ? "Adding…" : "Add rule"}</button></div>
          </form>
          ) : (
            <p className={`mt-4 border-t border-slate-900/5 pt-4 dark:border-white/10 ${noteCls}`}>
              Read-only for resellers — only the server admin can add or remove firewall rules.
            </p>
          )}
          <p className={`mt-3 ${noteCls}`}>
            The installer allows SSH (22), HTTP (80) and HTTPS (443). Only open extra ports you really
            need — every open port is attack surface. Never deny/remove SSH access unless you have
            another way into the server (e.g. your VPS provider's console).
          </p>
        </section>
      </div>)}

      {isAdmin && (<>
      <section className={`${card} p-5`}>
        <h2 className="mb-1 text-[15px] font-bold">SSH keys</h2>
        <p className={`mb-4 ${noteCls}`}>
          Public keys authorised for SSH login to this server. Paste the contents of your
          <code className="mx-1 font-semibold">~/.ssh/id_ed25519.pub</code> (or id_rsa.pub) — never paste a private key.
        </p>
        <form className="grid gap-3 lg:grid-cols-[1fr_220px_auto]" onSubmit={async (e) => {
          e.preventDefault();
          const res = await run("sshkey", () => api.addSshKey(keyForm.public_key.trim(), keyForm.label.trim() || undefined),
            "SSH key added.");
          if (res) { setKeyForm({ public_key: "", label: "" }); void load(); }
        }}>
          <label><span className={labelCls}>Public key</span>
            <textarea required rows={2} value={keyForm.public_key} onChange={(e) => setKeyForm({ ...keyForm, public_key: e.target.value })}
              className={`${inputCls} font-mono text-[12px]`} placeholder="ssh-ed25519 AAAA… you@laptop" spellCheck={false} /></label>
          <label><span className={labelCls}>Label (optional)</span>
            <input value={keyForm.label} onChange={(e) => setKeyForm({ ...keyForm, label: e.target.value })} className={inputCls} placeholder="My laptop" /></label>
          <div className="flex items-end"><button className={btnPrimary} disabled={busy === "sshkey"}>{busy === "sshkey" ? "Adding…" : "Add key"}</button></div>
        </form>
      </section>

      <section className={`${card} overflow-hidden`}>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[760px] text-left text-[13.5px]">
            {tableHead(["Label / comment", "Type", "Fingerprint", "Actions"])}
            <tbody>
              {loading ? emptyRow(4, "Loading SSH keys…")
                : sshKeys.length ? sshKeys.map((k) => (
                  <tr key={k.fingerprint} className="border-b border-slate-900/5 last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                    <td className={`${tdCls} font-semibold`}>{k.label || k.comment || "—"}
                      {k.label && k.comment && <div className="text-[12px] font-normal text-slate-500 dark:text-slate-400">{k.comment}</div>}</td>
                    <td className={tdCls}><Badge tone="teal">{k.type || "key"}</Badge></td>
                    <td className={`${tdCls} break-all font-mono text-[11.5px]`}>{k.fingerprint}</td>
                    <td className={tdCls}>
                      <button className={btnDanger} onClick={async () => {
                        if (window.confirm(`Remove SSH key ${k.label || k.comment || k.fingerprint}? That key will no longer be able to log in.`)) {
                          if (await run(`delkey-${k.fingerprint}`, () => api.deleteSshKey(k.fingerprint), "SSH key removed.")) void load();
                        }
                      }}>Remove</button>
                    </td>
                  </tr>
                )) : emptyRow(4, demo ? "No SSH keys in demo mode." : "No SSH keys yet. Add one above.")}
            </tbody>
          </table>
        </div>
      </section>

      </>)}
      {canServerSecurity && (<>
        <AuditTable title="Login history" items={logins} loading={loading} demo={demo}
          emptyText="No login attempts recorded yet." />
        <AuditTable title="Audit log" items={audit} loading={loading} demo={demo}
          emptyText="No audit entries yet. Panel actions will appear here." />
      </>)}
    </div>
  );
}
