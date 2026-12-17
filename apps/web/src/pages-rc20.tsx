// SPDX-License-Identifier: AGPL-3.0-only
// rc20: IP Management (shared / dedicated IPs, assign to accounts) plus
// rc24: only public IPs on real interfaces are detected/listed —
// Tailscale, Docker and other private/internal addresses are hidden
// (backend filters the data; the copy below says so plainly).
// the shared ASYNC CMS install flow (live progress modal + polling)
// used by both Add Website (pages-rc8) and the CMS Catalog.
//
// Backend contract (rc20):
//   GET    /api/v1/ips                 -> {data:{ips:[...],summary,note}}
//   POST   /api/v1/ips                 admin {address,label,mode,rdns,interface}
//   PATCH  /api/v1/ips/{id}            admin {label,rdns,mode,...}
//   DELETE /api/v1/ips/{id}            admin
//   POST   /api/v1/ips/{id}/assign     admin {user_id,mode}
//   POST   /api/v1/ips/{id}/unassign   admin {user_id}
//   POST   /api/v1/marketplace/{app}/install {website_id,async:true,...}
//          -> 202 {job_id} (older backends may still answer synchronously
//             with credentials — handled below, never a dead end)
//   GET    /api/v1/marketplace/install-jobs/{id}
//          -> {data:{status,stage,percent,log,credentials,error}}
// Light/day theme is the default everywhere; dark only on user choice.
// No external assets — icons come from the self-hosted sprite.
import {
  useCallback, useEffect, useMemo, useRef, useState, type FormEvent,
} from "react";
import {
  api, apiRequest, ApiError, type Account, type PanelRole,
} from "./api";
import { StockIcon, productIcon } from "./stock-icons";
import {
  AccessCard, Badge, EmptyState, Modal, SearchInput, Spinner,
  absoluteSiteUrl, btnAccent, btnDanger, btnGhost, btnPrimary, card,
  errText, inputCls, labelCls, noteCls, tdCls, thCls, type AccessRow,
} from "./ui";

/* ===================================================================== */
/* Defensive parsing helpers (same style as pages-rc8)                   */
/* ===================================================================== */

type Rec = Record<string, unknown>;
const asRec = (v: unknown): Rec =>
  (v && typeof v === "object" && !Array.isArray(v) ? (v as Rec) : {});
const unwrap = (v: unknown): Rec => {
  const r = asRec(v);
  const d = asRec(r.data);
  return Object.keys(d).length ? { ...r, ...d } : r;
};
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
    if (v === true || v === 1 || v === "true" || v === "yes") return true;
    if (v === false || v === 0 || v === "false" || v === "no") return false;
  }
  return undefined;
};
const pickNum = (r: Rec, ...keys: string[]): number | undefined => {
  for (const k of keys) {
    if (r[k] !== undefined && r[k] !== null && r[k] !== "" && Number.isFinite(Number(r[k]))) {
      return Number(r[k]);
    }
  }
  return undefined;
};
const strList = (v: unknown): string[] =>
  Array.isArray(v)
    ? v.map((x) => (typeof x === "object"
        ? pick(asRec(x), "domain", "name", "value", "host", "hostname", "line", "message")
        : String(x))).filter(Boolean)
    : typeof v === "string" && v ? v.split(/\r?\n/).filter(Boolean) : [];
const isMissing = (e: unknown): boolean =>
  e instanceof ApiError && [404, 405, 501].includes(e.status);

type Msg = { kind: "ok" | "err"; text: string } | null;
const DEMO_MSG: Msg = {
  kind: "err",
  text: "Demo mode — sample data only, changes are disabled. Sign in on a real install to make changes.",
};
function Banner({ msg }: { msg: Msg }) {
  if (!msg) return null;
  return (
    <p role="status" className={`rounded-xl px-4 py-3 text-[13.5px] font-medium ring-1 ${
      msg.kind === "ok"
        ? "bg-emerald-500/10 text-emerald-800 ring-emerald-600/25 dark:text-emerald-200"
        : "bg-red-500/10 text-red-700 ring-red-600/25 dark:text-red-300"}`}>
      {msg.text}
    </p>
  );
}
const warnCls =
  "rounded-xl bg-amber-500/10 px-4 py-3 text-[13px] leading-relaxed text-amber-800 ring-1 ring-amber-600/30 dark:text-amber-200";

/** PHP versions offered in selects, newest first (8.5 included, rc20). */
export const PHP_VERSION_OPTIONS = ["8.5", "8.4", "8.3", "8.2", "8.1"];

/* ===================================================================== */
/* IP records                                                            */
/* ===================================================================== */

export type IpMode = "shared" | "dedicated";
export interface IpAssignment {
  userId: string; email: string; name: string; role: string; mode: string;
}
export interface IpRecord {
  id: string;
  address: string;
  family: string; // "ipv4" | "ipv6" (as reported / derived)
  label: string;
  mode: IpMode;
  rdns: string;
  iface: string;
  detected: boolean;
  assigned: IpAssignment[];
  websites: string[];
  usageCount: number;
}
export interface IpSummary {
  total: number; dedicated: number; shared: number;
  assigned: number; unassigned: number;
}

const familyOf = (address: string, reported: string): string => {
  const r = reported.toLowerCase().replace(/[^a-z0-9]/g, "");
  if (r.includes("6")) return "ipv6";
  if (r.includes("4")) return "ipv4";
  return address.includes(":") ? "ipv6" : "ipv4";
};

export function parseIps(raw: unknown): { ips: IpRecord[]; summary: IpSummary; note: string } {
  const root = unwrap(raw);
  const rawList: unknown[] = Array.isArray(raw) ? raw
    : Array.isArray(root.ips) ? root.ips
    : Array.isArray(asRec(raw).data) ? (asRec(raw).data as unknown[])
    : Array.isArray(root.items) ? root.items : [];
  const ips: IpRecord[] = rawList.map((item) => {
    const r = asRec(item);
    const address = pick(r, "address", "ip", "ip_address");
    const assignedRaw = Array.isArray(r.assigned) ? r.assigned
      : Array.isArray(r.assignments) ? r.assignments
      : Array.isArray(r.users) ? r.users : [];
    const assigned: IpAssignment[] = assignedRaw.map((a) => {
      if (typeof a === "string") {
        return { userId: a, email: a, name: "", role: "", mode: "" };
      }
      const u = asRec(a);
      return {
        userId: pick(u, "user_id", "id", "account_id"),
        email: pick(u, "email"),
        name: pick(u, "name"),
        role: pick(u, "role"),
        mode: pick(u, "mode").toLowerCase(),
      };
    }).filter((a) => a.userId || a.email);
    const websites = strList(r.websites ?? r.domains ?? r.sites);
    return {
      id: pick(r, "id") || address,
      address,
      family: familyOf(address, pick(r, "family", "type", "version")),
      label: pick(r, "label", "name", "description"),
      mode: pick(r, "mode").toLowerCase() === "dedicated" ? "dedicated" as const : "shared" as const,
      rdns: pick(r, "rdns", "reverse_dns", "ptr", "hostname"),
      iface: pick(r, "interface", "iface", "device"),
      detected: pickBool(r, "detected", "auto_detected", "is_detected") ?? false,
      assigned,
      websites,
      usageCount: pickNum(r, "usage_count", "usage", "websites_count") ?? websites.length,
    };
  }).filter((ip) => ip.address);
  const s = asRec(root.summary);
  const summary: IpSummary = {
    total: pickNum(s, "total") ?? ips.length,
    dedicated: pickNum(s, "dedicated") ?? ips.filter((i) => i.mode === "dedicated").length,
    shared: pickNum(s, "shared") ?? ips.filter((i) => i.mode === "shared").length,
    assigned: pickNum(s, "assigned") ?? ips.filter((i) => i.assigned.length > 0).length,
    unassigned: pickNum(s, "unassigned") ?? ips.filter((i) => i.assigned.length === 0).length,
  };
  return { ips, summary, note: pick(root, "note", "message") };
}

/** Demo sample IPs — documentation ranges only, always labelled demo. */
export const DEMO_IPS: IpRecord[] = [
  {
    id: "ip_demo_main", address: "203.0.113.10", family: "ipv4",
    label: "Main shared IP (demo sample)", mode: "shared",
    rdns: "server.example.com", iface: "eth0", detected: true,
    assigned: [
      { userId: "usr_customer", email: "customer@lirapanel.local", name: "Demo Customer", role: "customer", mode: "shared" },
      { userId: "usr_reseller", email: "reseller@lirapanel.local", name: "Demo Reseller", role: "reseller", mode: "shared" },
    ],
    websites: ["demo-shop.example.com", "demo-blog.example.com"], usageCount: 2,
  },
  {
    id: "ip_demo_dedicated", address: "203.0.113.11", family: "ipv4",
    label: "Dedicated — demo customer (demo sample)", mode: "dedicated",
    rdns: "shop.example.com", iface: "eth0", detected: false,
    assigned: [
      { userId: "usr_customer", email: "customer@lirapanel.local", name: "Demo Customer", role: "customer", mode: "dedicated" },
    ],
    websites: ["demo-shop.example.com"], usageCount: 1,
  },
  {
    id: "ip_demo_v6", address: "2001:db8::10", family: "ipv6",
    label: "IPv6 shared (demo sample)", mode: "shared",
    rdns: "server.example.com", iface: "eth0", detected: true,
    assigned: [], websites: [], usageCount: 0,
  },
];

/** Fetch the IP list for pickers (Add Website). Never throws. The real
 *  backend returns only IPs the signed-in account may use; demo mirrors
 *  that by filtering the samples to the demo account for the role. */
export async function fetchIpOptions(
  demo: boolean, role: PanelRole = "super_admin",
): Promise<{ ips: IpRecord[]; note: string }> {
  if (demo) {
    const ips = role === "super_admin" ? DEMO_IPS
      : DEMO_IPS.filter((ip) => ip.assigned.some((a) => a.role === role));
    return { ips, note: "Demo sample IPs." };
  }
  try {
    const { ips, note } = parseIps(await apiRequest("/api/v1/ips"));
    return { ips, note };
  } catch {
    return { ips: [], note: "" };
  }
}

/* ===================================================================== */
/* IP Management page                                                    */
/* ===================================================================== */

const modeBadge = (mode: string) =>
  mode === "dedicated"
    ? <Badge tone="violet">◆ dedicated</Badge>
    : <Badge tone="teal">shared</Badge>;

export function IpManagementPage({ demo, role }: { demo: boolean; role: PanelRole }) {
  const isAdmin = role === "super_admin";
  const [msg, setMsg] = useState<Msg>(null);
  /* Demo mirrors the backend rule: non-admins see only their own IPs. */
  const demoIps = isAdmin ? DEMO_IPS
    : DEMO_IPS.filter((ip) => ip.assigned.some((a) => a.role === role));
  const [ips, setIps] = useState<IpRecord[]>(demo ? demoIps : []);
  const [summary, setSummary] = useState<IpSummary>(demo
    ? parseIps({ data: { ips: demoIps } }).summary
    : { total: 0, dedicated: 0, shared: 0, assigned: 0, unassigned: 0 });
  const [note, setNote] = useState("");
  const [loading, setLoading] = useState(!demo);
  const [missing, setMissing] = useState(false);
  const [busy, setBusy] = useState("");
  const [query, setQuery] = useState("");
  const [modeFilter, setModeFilter] = useState<"all" | IpMode>("all");
  const [copied, setCopied] = useState("");

  /* Add-IP form (admin) */
  const [addForm, setAddForm] = useState({
    address: "", label: "", mode: "shared" as IpMode, rdns: "", iface: "",
  });
  /* Edit / delete / assign / unassign dialogs (admin) */
  const [editFor, setEditFor] = useState<IpRecord | null>(null);
  const [editForm, setEditForm] = useState({ label: "", rdns: "", mode: "shared" as IpMode, iface: "" });
  const [deleteFor, setDeleteFor] = useState<IpRecord | null>(null);
  const [assignFor, setAssignFor] = useState<IpRecord | null>(null);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [accountsLoading, setAccountsLoading] = useState(false);
  const [accountQuery, setAccountQuery] = useState("");
  const [pickedUsers, setPickedUsers] = useState<Record<string, boolean>>({});
  const [assignMode, setAssignMode] = useState<IpMode>("shared");
  const [unassignFor, setUnassignFor] = useState<{ ip: IpRecord; user: IpAssignment } | null>(null);

  const load = useCallback(async () => {
    if (demo) return;
    setLoading(true);
    try {
      const parsed = parseIps(await apiRequest("/api/v1/ips"));
      setIps(parsed.ips);
      setSummary(parsed.summary);
      setNote(parsed.note);
      setMissing(false);
    } catch (e) {
      if (isMissing(e)) {
        setMissing(true);
        setIps([]);
      } else {
        setMsg({ kind: "err", text: `Could not load IP addresses: ${errText(e)}` });
      }
    } finally { setLoading(false); }
  }, [demo]);
  useEffect(() => { void load(); }, [load]);

  /** Run one admin action; demo/missing degrade honestly. */
  async function act(key: string, fn: () => Promise<unknown>, okText: string): Promise<boolean> {
    if (demo) { setMsg(DEMO_MSG); return false; }
    setBusy(key); setMsg(null);
    try {
      const res = asRec(await fn());
      setMsg({ kind: "ok", text: pick(res, "message") || okText });
      await load();
      return true;
    } catch (e) {
      setMsg({ kind: "err", text: isMissing(e)
        ? "This backend has no IP management endpoint yet (POST /api/v1/ips) — nothing was changed."
        : errText(e) });
      return false;
    } finally { setBusy(""); }
  }

  const shown = useMemo(() => ips.filter((ip) => {
    if (modeFilter !== "all" && ip.mode !== modeFilter) return false;
    const q = query.trim().toLowerCase();
    if (!q) return true;
    return `${ip.address} ${ip.label} ${ip.rdns} ${ip.iface} ${ip.family} ${ip.mode} ${
      ip.assigned.map((a) => `${a.name} ${a.email}`).join(" ")} ${ip.websites.join(" ")}`
      .toLowerCase().includes(q);
  }), [ips, modeFilter, query]);

  async function openAssign(ip: IpRecord) {
    setAssignFor(ip);
    setPickedUsers({});
    setAccountQuery("");
    setAssignMode(ip.mode);
    if (demo) {
      setAccounts([
        { id: "usr_customer", name: "Demo Customer", email: "customer@lirapanel.local", role: "customer", status: "active" },
        { id: "usr_reseller", name: "Demo Reseller", email: "reseller@lirapanel.local", role: "reseller", status: "active" },
      ]);
      return;
    }
    setAccountsLoading(true);
    try {
      const r = await api.accounts();
      setAccounts(Array.isArray(r.data) ? r.data.filter(Boolean) : []);
    } catch (e) {
      setMsg({ kind: "err", text: `Could not load accounts: ${errText(e)}` });
    } finally { setAccountsLoading(false); }
  }

  async function submitAssign(e: FormEvent) {
    e.preventDefault();
    if (!assignFor) return;
    const userIds = Object.keys(pickedUsers).filter((id) => pickedUsers[id]);
    if (!userIds.length) {
      setMsg({ kind: "err", text: "Pick at least one account to assign." });
      return;
    }
    if (demo) { setMsg(DEMO_MSG); setAssignFor(null); return; }
    setBusy("assign"); setMsg(null);
    const failed: string[] = [];
    for (const userId of userIds) {
      try {
        await apiRequest(`/api/v1/ips/${encodeURIComponent(assignFor.id)}/assign`, "POST",
          { user_id: userId, mode: assignMode });
      } catch (err) {
        const who = accounts.find((a) => a.id === userId);
        failed.push(`${who?.email ?? userId}: ${errText(err)}`);
      }
    }
    setBusy("");
    setAssignFor(null);
    await load();
    setMsg(failed.length
      ? { kind: "err", text: `Assigned ${userIds.length - failed.length} of ${userIds.length}. Failed — ${failed.join("; ")}` }
      : { kind: "ok", text: `${assignFor.address} assigned (${assignMode}) to ${userIds.length} account${userIds.length === 1 ? "" : "s"}.` });
  }

  const copyIp = async (address: string) => {
    try {
      await navigator.clipboard.writeText(address);
      setCopied(address);
      window.setTimeout(() => setCopied(""), 1600);
    } catch { setCopied(""); }
  };

  const stats: { label: string; value: number; sub: string; icon: string }[] = [
    { label: "Total IPs", value: summary.total, sub: "public addresses", icon: "network-nodes" },
    { label: "Dedicated", value: summary.dedicated, sub: "one account each", icon: "locked-key" },
    { label: "Shared", value: summary.shared, sub: "many accounts", icon: "globe" },
    { label: "Assigned", value: summary.assigned, sub: "in use by accounts", icon: "customers" },
    { label: "Unassigned", value: summary.unassigned, sub: "free to assign", icon: "package" },
  ];

  return (
    <div className="space-y-4">
      <Banner msg={msg} />
      {demo && (
        <Banner msg={{ kind: "err", text: "Demo IP Management — the addresses below are labelled samples (documentation ranges), not real server IPs. Changes are disabled." }} />
      )}
      {missing && !demo && (
        <p className={warnCls}>
          This backend has no IP management endpoint yet (GET /api/v1/ips) — the list is
          honestly empty until it lands. Websites keep using the server&apos;s main IP.
        </p>
      )}
      {!isAdmin && (
        <p className="rounded-xl bg-teal-500/[.08] px-4 py-3 text-[13px] leading-relaxed text-teal-900 ring-1 ring-teal-600/25 dark:text-teal-100">
          These are the IP addresses assigned to your account. Point your domain&apos;s
          DNS <b>A record</b> (IPv4) / <b>AAAA record</b> (IPv6) at one of them, and pick
          one when adding a website. Ask your hosting admin if you need a dedicated IP.
        </p>
      )}
      <p className="rounded-xl bg-teal-500/[.08] px-4 py-3 text-[13px] leading-relaxed text-teal-900 ring-1 ring-teal-600/25 dark:text-teal-100">
        <b>Only public IPs are shown.</b> Detection lists only public addresses on
        this server&apos;s real network interfaces — Tailscale, Docker and other
        private / internal addresses are hidden, because they cannot be used for
        websites or DNS.{" "}
        {isAdmin
          ? "If a public IP from your provider is missing, check it is routed to this server, refresh, or add it below."
          : "If you need another public IP, ask your hosting admin."}
      </p>
      {note && <p className={noteCls}>{note}</p>}

      {/* stats strip */}
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-5">
        {stats.map((s) => (
          <div key={s.label} className={`${card} flex items-center gap-3 px-4 py-3.5`}>
            <StockIcon slug={s.icon} size={34} />
            <div className="min-w-0">
              <div className="truncate text-[11px] font-bold uppercase tracking-wider text-slate-400">{s.label}</div>
              <div className="text-[20px] font-extrabold leading-tight tracking-tight tabular-nums">{s.value}</div>
              <div className="truncate text-[12px] text-slate-500 dark:text-slate-400">{s.sub}</div>
            </div>
          </div>
        ))}
      </div>

      {/* admin: add IP */}
      {isAdmin && (
        <section className={`${card} p-5`}>
          <div className="mb-4 flex flex-wrap items-center gap-3">
            <StockIcon slug="network-nodes" size={36} />
            <div className="min-w-0 flex-1">
              <h3 className="text-[15px] font-extrabold tracking-tight">Add IP address</h3>
              <p className={noteCls}>
                Add a <b>public</b> IPv4/IPv6 address already routed to this server, then assign it
                shared (many accounts) or dedicated (one account). Public addresses detected
                on real interfaces appear in the list automatically; Tailscale, Docker and
                private addresses are hidden and should not be added for websites or DNS.
              </p>
            </div>
            <button className={btnGhost} disabled={demo || loading} onClick={() => void load()}>
              ↻ Refresh
            </button>
          </div>
          <form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3" onSubmit={async (e) => {
            e.preventDefault();
            const ok = await act("add-ip", () => apiRequest("/api/v1/ips", "POST", {
              address: addForm.address.trim(),
              label: addForm.label.trim(),
              mode: addForm.mode,
              rdns: addForm.rdns.trim(),
              interface: addForm.iface.trim(),
            }), `IP ${addForm.address.trim()} added.`);
            if (ok) setAddForm({ address: "", label: "", mode: "shared", rdns: "", iface: "" });
          }}>
            <label><span className={labelCls}>IP address</span>
              <input required value={addForm.address} placeholder="93.184.216.37 or 2606:4700:4700::10"
                onChange={(e) => setAddForm({ ...addForm, address: e.target.value })}
                className={`${inputCls} font-mono`} /></label>
            <label><span className={labelCls}>Label</span>
              <input value={addForm.label} placeholder="e.g. Shop dedicated IP"
                onChange={(e) => setAddForm({ ...addForm, label: e.target.value })}
                className={inputCls} /></label>
            <label><span className={labelCls}>Mode</span>
              <select value={addForm.mode} className={inputCls}
                onChange={(e) => setAddForm({ ...addForm, mode: e.target.value as IpMode })}>
                <option value="shared">Shared — many accounts</option>
                <option value="dedicated">Dedicated — one account</option>
              </select></label>
            <label><span className={labelCls}>Reverse DNS (rDNS / PTR)</span>
              <input value={addForm.rdns} placeholder="mail.example.com"
                onChange={(e) => setAddForm({ ...addForm, rdns: e.target.value })}
                className={`${inputCls} font-mono`} /></label>
            <label><span className={labelCls}>Interface (optional)</span>
              <input value={addForm.iface} placeholder="eth0"
                onChange={(e) => setAddForm({ ...addForm, iface: e.target.value })}
                className={`${inputCls} font-mono`} /></label>
            <div className="flex items-end">
              <button className={`${btnAccent} w-full sm:w-auto`} disabled={busy === "add-ip"}>
                {busy === "add-ip" ? "Adding…" : "+ Add IP"}
              </button>
            </div>
          </form>
        </section>
      )}

      {/* search + filter */}
      <div className="flex flex-wrap items-center gap-2">
        <SearchInput value={query} onChange={setQuery}
          placeholder="Search IP, label, rDNS, account, website…" width="w-[320px]" />
        <div className="flex gap-1.5" role="group" aria-label="Filter by mode">
          {(["all", "shared", "dedicated"] as const).map((m) => (
            <button key={m} type="button" aria-pressed={modeFilter === m}
              onClick={() => setModeFilter(m)}
              className={`rounded-full px-3.5 py-1.5 text-[12.5px] font-bold capitalize ring-1 transition ${
                modeFilter === m
                  ? "bg-pine-700 text-white ring-pine-700 dark:bg-mint-500 dark:text-[#06231f] dark:ring-mint-500"
                  : "bg-white text-slate-600 ring-slate-900/10 hover:bg-sand-100 dark:bg-white/[.04] dark:text-slate-300 dark:ring-white/15"}`}>
              {m === "all" ? "All IPs" : m}
            </button>
          ))}
        </div>
        <span className="ml-auto text-[12.5px] font-semibold text-slate-400">
          {loading ? "Loading…" : `${shown.length} of ${ips.length} IP${ips.length === 1 ? "" : "s"}`}
        </span>
        {!isAdmin && (
          <button className={btnGhost} disabled={demo || loading} onClick={() => void load()}>
            ↻ Refresh
          </button>
        )}
      </div>

      {/* IP table */}
      <section className={`${card} overflow-hidden`}>
        <div className="flex flex-wrap items-center gap-2 border-b border-slate-900/[.06] px-4 py-3 dark:border-white/10">
          <StockIcon slug="globe-eu" size={24} />
          <h3 className="text-[15px] font-extrabold tracking-tight">
            {isAdmin ? "Server public IP addresses" : "My IP addresses"}
          </h3>
          <Badge tone="teal">{shown.length} shown</Badge>
          {demo && <Badge tone="amber">demo samples</Badge>}
        </div>
        {loading ? (
          <p className="px-5 py-10 text-center text-[13.5px] text-slate-500">Loading IP addresses…</p>
        ) : shown.length === 0 ? (
          <EmptyState icon="network-nodes"
            title={query || modeFilter !== "all" ? "No IPs match" : isAdmin ? "No public IP addresses yet" : "No IPs assigned to you yet"}
            sub={query || modeFilter !== "all"
              ? "Try a different search or filter."
              : isAdmin
                ? "Only public IPs on real network interfaces are detected — Tailscale, Docker and private addresses are hidden on purpose. Refresh to re-check detection, or add a public IP above if your provider routed one to this server but it was not detected."
                : "Your websites use the server's shared public IP until an admin assigns one to your account. Private/internal server addresses are never listed here."}
            action={(query || modeFilter !== "all")
              ? <button className={btnGhost} onClick={() => { setQuery(""); setModeFilter("all"); }}>Clear search</button>
              : undefined} />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[1080px] text-left text-[13.5px]">
              <thead>
                <tr className="border-b border-slate-900/[.06] bg-sand-100/80 text-[11px] font-extrabold uppercase tracking-wider text-slate-500 dark:border-white/10 dark:bg-white/[.04] dark:text-slate-400">
                  {["IP address", "Mode", "rDNS / Interface", "Assigned to", "Websites / Usage",
                    ...(isAdmin ? ["Actions"] : [])].map((col) => (
                    <th key={col} className={thCls}>{col}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {shown.map((ip) => (
                  <tr key={ip.id}
                    className="border-b border-slate-900/5 align-top last:border-0 hover:bg-sand-50 dark:border-white/5 dark:hover:bg-white/[.03]">
                    <td className={tdCls}>
                      <span className="flex items-center gap-2">
                        <StockIcon slug={ip.family === "ipv6" ? "globe-asia" : "globe-eu"} size={26} />
                        <span className="min-w-0">
                          <span className="flex flex-wrap items-center gap-1.5">
                            <b className="break-all font-mono text-[13.5px]">{ip.address}</b>
                            <Badge tone="blue">{ip.family === "ipv6" ? "IPv6" : "IPv4"}</Badge>
                            {ip.detected && <Badge tone="green">detected</Badge>}
                            <button type="button" className="text-[11.5px] font-bold text-pine-700 hover:underline dark:text-mint-400"
                              onClick={() => void copyIp(ip.address)}>
                              {copied === ip.address ? "Copied ✓" : "Copy"}
                            </button>
                          </span>
                          {ip.label && (
                            <span className="mt-0.5 block text-[12.5px] text-slate-500 dark:text-slate-400">{ip.label}</span>
                          )}
                        </span>
                      </span>
                    </td>
                    <td className={tdCls}>{modeBadge(ip.mode)}</td>
                    <td className={tdCls}>
                      <span className="block break-all font-mono text-[12.5px]">{ip.rdns || "— no rDNS"}</span>
                      <span className="block text-[12px] text-slate-500 dark:text-slate-400">
                        {ip.iface ? `interface ${ip.iface}` : "interface —"}
                      </span>
                    </td>
                    <td className={tdCls}>
                      {ip.assigned.length ? (
                        <span className="flex max-w-[340px] flex-wrap gap-1.5">
                          {ip.assigned.map((a) => (
                            <span key={`${a.userId}-${a.email}`}
                              className="inline-flex items-center gap-1.5 rounded-full bg-sand-100 py-1 pl-2.5 pr-1.5 text-[12px] font-semibold ring-1 ring-slate-900/[.06] dark:bg-white/[.05] dark:ring-white/10"
                              title={`${a.name || a.email}${a.role ? ` · ${a.role}` : ""}${a.mode ? ` · ${a.mode}` : ""}`}>
                              <span className="max-w-[190px] truncate">{a.name || a.email || a.userId}</span>
                              {a.mode && <Badge tone={a.mode === "dedicated" ? "violet" : "teal"}>{a.mode}</Badge>}
                              {isAdmin && (
                                <button type="button" aria-label={`Unassign ${a.email || a.name} from ${ip.address}`}
                                  title="Unassign"
                                  className="grid h-5 w-5 place-items-center rounded-full text-red-600 transition hover:bg-red-500/15 dark:text-red-300"
                                  onClick={() => setUnassignFor({ ip, user: a })}>
                                  ✕
                                </button>
                              )}
                            </span>
                          ))}
                        </span>
                      ) : <span className="text-slate-400">Unassigned</span>}
                    </td>
                    <td className={tdCls}>
                      <b className="tabular-nums">{ip.usageCount}</b>
                      <span className="text-slate-500 dark:text-slate-400"> website{ip.usageCount === 1 ? "" : "s"}</span>
                      {ip.websites.length > 0 && (
                        <span className="mt-0.5 block max-w-[260px] truncate text-[12px] text-slate-500 dark:text-slate-400"
                          title={ip.websites.join(", ")}>
                          {ip.websites.slice(0, 3).join(", ")}
                          {ip.websites.length > 3 ? ` +${ip.websites.length - 3} more` : ""}
                        </span>
                      )}
                    </td>
                    {isAdmin && (
                      <td className={tdCls}>
                        <div className="flex flex-wrap gap-1.5">
                          <button className={btnAccent} onClick={() => void openAssign(ip)}>Assign</button>
                          <button className={btnGhost} onClick={() => {
                            setEditFor(ip);
                            setEditForm({ label: ip.label, rdns: ip.rdns, mode: ip.mode, iface: ip.iface });
                          }}>Edit</button>
                          <button className={btnDanger} onClick={() => setDeleteFor(ip)}>Delete</button>
                        </div>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <p className={noteCls}>
        Only public IPs are listed — Tailscale, Docker and other private/internal
        addresses are hidden. Shared IPs serve many accounts on one address; a
        dedicated IP belongs to a single account (needed for some SSL, mail
        reputation and SEO setups).
        Changing an assignment does not move existing websites — pick the IP when
        adding a website, and update DNS at your registrar.
      </p>

      {/* edit dialog */}
      {editFor && (
        <Modal title={`Edit ${editFor.address}`}
          sub="Label, reverse DNS and mode. The address itself cannot change."
          onClose={() => setEditFor(null)}>
          <form className="space-y-3" onSubmit={async (e) => {
            e.preventDefault();
            const ok = await act("edit-ip", () => apiRequest(
              `/api/v1/ips/${encodeURIComponent(editFor.id)}`, "PATCH", {
                label: editForm.label.trim(), rdns: editForm.rdns.trim(),
                mode: editForm.mode, interface: editForm.iface.trim(),
              }), `${editFor.address} updated.`);
            if (ok) setEditFor(null);
          }}>
            <label className="block"><span className={labelCls}>Label</span>
              <input value={editForm.label} className={inputCls}
                onChange={(e) => setEditForm({ ...editForm, label: e.target.value })} /></label>
            <label className="block"><span className={labelCls}>Reverse DNS (rDNS / PTR)</span>
              <input value={editForm.rdns} className={`${inputCls} font-mono`} placeholder="mail.example.com"
                onChange={(e) => setEditForm({ ...editForm, rdns: e.target.value })} /></label>
            <label className="block"><span className={labelCls}>Interface</span>
              <input value={editForm.iface} className={`${inputCls} font-mono`} placeholder="eth0"
                onChange={(e) => setEditForm({ ...editForm, iface: e.target.value })} /></label>
            <label className="block"><span className={labelCls}>Mode</span>
              <select value={editForm.mode} className={inputCls}
                onChange={(e) => setEditForm({ ...editForm, mode: e.target.value as IpMode })}>
                <option value="shared">Shared — many accounts</option>
                <option value="dedicated">Dedicated — one account</option>
              </select></label>
            <div className="flex justify-end gap-2 pt-1">
              <button type="button" className={btnGhost} onClick={() => setEditFor(null)}>Cancel</button>
              <button className={btnPrimary} disabled={busy === "edit-ip"}>
                {busy === "edit-ip" ? "Saving…" : "Save changes"}
              </button>
            </div>
          </form>
        </Modal>
      )}

      {/* assign dialog */}
      {assignFor && (
        <Modal wide title={`Assign ${assignFor.address}`}
          sub="Pick one or more accounts. Dedicated = this IP belongs to that account alone; shared = several accounts use it."
          onClose={() => setAssignFor(null)}>
          <form className="space-y-3" onSubmit={submitAssign}>
            <div className="flex flex-wrap items-center gap-2">
              <SearchInput value={accountQuery} onChange={setAccountQuery}
                placeholder="Search accounts…" width="w-[240px]" />
              <div className="ml-auto flex gap-1.5" role="group" aria-label="Assignment mode">
                {(["shared", "dedicated"] as const).map((m) => (
                  <button key={m} type="button" aria-pressed={assignMode === m}
                    onClick={() => setAssignMode(m)}
                    className={`rounded-full px-3.5 py-1.5 text-[12.5px] font-bold capitalize ring-1 transition ${
                      assignMode === m
                        ? "bg-pine-700 text-white ring-pine-700 dark:bg-mint-500 dark:text-[#06231f] dark:ring-mint-500"
                        : "bg-white text-slate-600 ring-slate-900/10 hover:bg-sand-100 dark:bg-white/[.04] dark:text-slate-300 dark:ring-white/15"}`}>
                    {m}
                  </button>
                ))}
              </div>
            </div>
            {assignMode === "dedicated" && Object.values(pickedUsers).filter(Boolean).length > 1 && (
              <p className={warnCls}>Dedicated normally means one account — you picked several; the backend may refuse the extra assignments.</p>
            )}
            <div className="nice-scroll max-h-[340px] space-y-1.5 overflow-y-auto pr-1">
              {accountsLoading ? (
                <p className="py-6 text-center text-[13.5px] text-slate-500">Loading accounts…</p>
              ) : accounts
                .filter((a) => !accountQuery.trim()
                  || `${a.name} ${a.email} ${a.role}`.toLowerCase().includes(accountQuery.trim().toLowerCase()))
                .map((a) => {
                  const already = assignFor.assigned.some(
                    (x) => x.userId === a.id || (x.email && x.email === a.email));
                  return (
                    <label key={a.id}
                      className={`flex cursor-pointer items-center gap-3 rounded-xl px-3.5 py-2.5 ring-1 transition ${
                        already
                          ? "bg-emerald-500/[.07] ring-emerald-600/25"
                          : "bg-sand-50 ring-slate-900/[.05] hover:ring-mint-500/40 dark:bg-white/[.03] dark:ring-white/10"}`}>
                      <input type="checkbox" className="h-4 w-4 shrink-0"
                        checked={already || !!pickedUsers[a.id]} disabled={already}
                        onChange={(e) => setPickedUsers({ ...pickedUsers, [a.id]: e.target.checked })} />
                      <StockIcon slug={a.role === "reseller" ? "reseller" : a.role === "super_admin" ? "shield" : "customers"} size={26} />
                      <span className="min-w-0 flex-1">
                        <b className="block truncate text-[13.5px]">{a.name || a.email}</b>
                        <span className="block truncate text-[12px] text-slate-500 dark:text-slate-400">{a.email}</span>
                      </span>
                      <Badge tone={a.role === "super_admin" ? "amber" : a.role === "reseller" ? "violet" : "teal"}>
                        {(a.role || "customer").replace(/_/g, " ")}
                      </Badge>
                      {already && <Badge tone="green">assigned ✓</Badge>}
                    </label>
                  );
                })}
              {!accountsLoading && accounts.length === 0 && (
                <p className="py-6 text-center text-[13.5px] text-slate-500">
                  No accounts returned by the API yet.
                </p>
              )}
            </div>
            <div className="flex flex-wrap items-center gap-2 pt-1">
              <span className="text-[12.5px] font-semibold text-slate-400">
                {Object.values(pickedUsers).filter(Boolean).length} selected · {assignMode}
              </span>
              <span className="ml-auto flex gap-2">
                <button type="button" className={btnGhost} onClick={() => setAssignFor(null)}>Cancel</button>
                <button className={btnAccent} disabled={busy === "assign"}>
                  {busy === "assign" ? "Assigning…" : `Assign IP (${assignMode})`}
                </button>
              </span>
            </div>
          </form>
        </Modal>
      )}

      {/* unassign confirm */}
      {unassignFor && (
        <Modal title={`Unassign ${unassignFor.ip.address}?`}
          sub={`${unassignFor.user.name || unassignFor.user.email} will no longer be able to pick this IP for new websites. Existing websites keep running.`}
          onClose={() => setUnassignFor(null)}>
          <div className="flex justify-end gap-2">
            <button className={btnGhost} onClick={() => setUnassignFor(null)}>Cancel</button>
            <button className="inline-flex items-center justify-center rounded-lg bg-red-600 px-4 py-2 text-[13px] font-bold text-white transition hover:bg-red-500 disabled:opacity-50"
              disabled={busy === "unassign"}
              onClick={async () => {
                const target = unassignFor;
                const ok = await act("unassign", () => apiRequest(
                  `/api/v1/ips/${encodeURIComponent(target.ip.id)}/unassign`, "POST",
                  { user_id: target.user.userId }),
                  `${target.ip.address} unassigned from ${target.user.email || target.user.name}.`);
                if (ok) setUnassignFor(null);
              }}>
              {busy === "unassign" ? "Unassigning…" : "Unassign"}
            </button>
          </div>
        </Modal>
      )}

      {/* delete confirm */}
      {deleteFor && (
        <Modal title={`Delete ${deleteFor.address}?`}
          sub={`The IP record${deleteFor.assigned.length ? ` and its ${deleteFor.assigned.length} assignment(s)` : ""} will be removed from the panel. Websites already using it are not deleted, but new sites cannot pick it.`}
          onClose={() => setDeleteFor(null)}>
          <div className="flex justify-end gap-2">
            <button className={btnGhost} onClick={() => setDeleteFor(null)}>Cancel</button>
            <button className="inline-flex items-center justify-center rounded-lg bg-red-600 px-4 py-2 text-[13px] font-bold text-white transition hover:bg-red-500 disabled:opacity-50"
              disabled={busy === "delete-ip"}
              onClick={async () => {
                const target = deleteFor;
                const ok = await act("delete-ip", () => apiRequest(
                  `/api/v1/ips/${encodeURIComponent(target.id)}`, "DELETE"),
                  `${target.address} deleted.`);
                if (ok) setDeleteFor(null);
              }}>
              {busy === "delete-ip" ? "Deleting…" : "Delete IP"}
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

/* ===================================================================== */
/* Async CMS install — shared by Add Website + CMS Catalog               */
/* ===================================================================== */

export interface CmsCredentials {
  siteUrl: string; adminUrl: string;
  adminUser: string; adminPassword: string; adminEmail: string;
  database: string; dbUser: string; dbPassword: string;
  dbHost: string; dbPort: string;
}
export interface CmsInstallJob {
  id: string;
  status: string;
  stage: string;
  percent: number;
  log: string[];
  credentials: CmsCredentials | null;
  error: string;
}

export const cmsJobDone = (status: string): boolean =>
  /succeeded|success|completed|done|installed|ready/i.test(status || "");
export const cmsJobFailed = (status: string): boolean =>
  /failed|failure|error|cancelled|canceled/i.test(status || "");

function parseCredentials(raw: unknown, domain = "", ssl = false): CmsCredentials | null {
  /* Job payloads nest everything under data:{...credentials:{...}}. */
  const root = unwrap(raw);
  const creds = asRec(root.credentials);
  const wp = asRec(root.wordpress);
  const data = asRec(root.data);
  const fields = asRec(data.fields);
  const merged: Rec = { ...fields, ...data, ...wp, ...creds };
  if (!Object.keys(merged).length) return null;
  const scheme = ssl ? "https" as const : "http" as const;
  const siteUrl = absoluteSiteUrl(
    pick(merged, "site_url", "url", "siteUrl"), domain, scheme);
  const adminRaw = pick(merged, "admin_url", "wp_admin_url", "adminUrl");
  const out: CmsCredentials = {
    siteUrl,
    adminUrl: adminRaw ? absoluteSiteUrl(adminRaw, domain, scheme) : "",
    adminUser: pick(merged, "admin_user", "admin_username", "username", "user"),
    adminPassword: pick(merged, "admin_password", "password_once"),
    adminEmail: pick(merged, "admin_email", "email"),
    database: pick(merged, "database", "db_name", "database_name"),
    dbUser: pick(merged, "db_user", "database_user", "db_username")
      || (pick(merged, "database", "db_name") ? pick(creds, "username", "user") : ""),
    dbPassword: pick(merged, "db_password", "database_password")
      || (pick(merged, "database", "db_name") ? pick(creds, "password") : ""),
    dbHost: pick(merged, "db_host", "database_host", "host"),
    dbPort: pick(merged, "db_port", "database_port", "port"),
  };
  /* Flat credentials:{username,password} are the DATABASE login when a
   * database is present and no separate admin user was reported. */
  if (out.database && !out.dbUser && out.adminUser && !pick(merged, "admin_user", "admin_username")) {
    out.dbUser = out.adminUser;
    out.adminUser = "";
  }
  if (out.database && !out.dbPassword && pick(creds, "password")) {
    out.dbPassword = pick(creds, "password");
  }
  /* A running job payload (status/stage/log only) must not look like
   * credentials just because a site URL can be synthesised. */
  const hasAny = [out.adminUser, out.adminPassword, out.adminEmail,
    out.database, out.dbUser, out.dbPassword].some(Boolean);
  return hasAny ? out : null;
}

export function parseCmsJob(raw: unknown, fallback?: CmsInstallJob, domain = "", ssl = false): CmsInstallJob {
  const r = unwrap(raw);
  const status = pick(r, "status", "state") || fallback?.status || "running";
  const done = cmsJobDone(status);
  const log = strList(r.log ?? r.logs ?? r.output);
  return {
    id: pick(r, "job_id", "id") || fallback?.id || "",
    status,
    stage: pick(r, "stage", "phase", "step", "message") || fallback?.stage
      || (done ? "Done" : cmsJobFailed(status) ? "Failed" : "Installing"),
    percent: Math.min(100, Math.max(0,
      pickNum(r, "percent", "progress") ?? (done ? 100 : fallback?.percent ?? 5))),
    log: log.length ? log : fallback?.log ?? [],
    credentials: parseCredentials(raw, domain, ssl) ?? fallback?.credentials ?? null,
    error: pick(r, "error", "error_message") || fallback?.error || "",
  };
}

/**
 * Start a CMS install the async way. Returns the running job to poll, or
 * a finished job when an older backend answered synchronously with
 * credentials (202 {job_id} is the rc20 contract).
 */
export async function startCmsInstall(
  appId: string,
  body: Record<string, unknown>,
  domain = "",
  ssl = false,
): Promise<CmsInstallJob> {
  const res = await api.installApp(appId, { ...body, async: true });
  const job = parseCmsJob(res, undefined, domain, ssl);
  if (job.id && !cmsJobDone(job.status) && !cmsJobFailed(job.status)) return job;
  if (job.credentials || cmsJobDone(job.status)) {
    return { ...job, status: job.status || "succeeded", percent: 100, stage: "Done" };
  }
  if (job.id) return job;
  /* No job id and no credentials: treat the 2xx as a completed install
   * with nothing to show, rather than spinning forever. */
  return {
    ...job, status: "succeeded", percent: 100, stage: "Done",
    log: [...job.log, pick(unwrap(res), "message") || "Install completed."],
  };
}

/**
 * Poll GET /marketplace/install-jobs/{id} every second until the job
 * finishes. onUpdate receives every state for the progress modal.
 * Resolves with the final job (check cmsJobFailed / error); a missing
 * job endpoint resolves as failed with an honest message instead of
 * hanging the UI.
 */
export async function waitForCmsInstall(
  job: CmsInstallJob,
  onUpdate: (job: CmsInstallJob) => void,
  domain = "",
  ssl = false,
  timeoutMs = 10 * 60 * 1000,
): Promise<CmsInstallJob> {
  let current = job;
  onUpdate(current);
  if (!current.id || cmsJobDone(current.status) || cmsJobFailed(current.status)) return current;
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    await new Promise((resolve) => window.setTimeout(resolve, 1000));
    try {
      current = parseCmsJob(
        await apiRequest(`/api/v1/marketplace/install-jobs/${encodeURIComponent(current.id)}`),
        current, domain, ssl);
    } catch (e) {
      if (isMissing(e)) {
        current = {
          ...current, status: "failed", stage: "No job endpoint",
          error: "The install started, but this backend has no install-job endpoint "
            + "(GET /marketplace/install-jobs/{id}). Check Applications → Installed "
            + "in a minute to see the result.",
        };
        onUpdate(current);
        return current;
      }
      /* Transient poll errors keep polling until the deadline. */
      continue;
    }
    onUpdate(current);
    if (cmsJobDone(current.status) || cmsJobFailed(current.status)) return current;
  }
  current = {
    ...current, status: "failed", stage: "Timed out",
    error: "The install is taking longer than 10 minutes. It may still finish on "
      + "the server — check Applications → Installed before retrying.",
  };
  onUpdate(current);
  return current;
}

/** Access-card rows for CMS credentials (admin login + database). */
export function cmsCredentialRows(creds: CmsCredentials | null): AccessRow[] {
  if (!creds) return [];
  return [
    { label: "Admin username", value: creds.adminUser, mono: true },
    { label: "Admin password", value: creds.adminPassword, secret: true },
    { label: "Admin email", value: creds.adminEmail, mono: true },
    { label: "Database", value: creds.database, mono: true },
    { label: "Database user", value: creds.dbUser, mono: true },
    { label: "Database password", value: creds.dbPassword, secret: true },
    { label: "Database host", value: creds.dbHost || (creds.database ? "localhost" : ""), mono: true },
    { label: "Database port", value: creds.dbPort || (creds.database ? "3306" : ""), mono: true },
  ];
}

/** Live install progress modal: stage, bar, percent and scrolling log. */
export function CmsInstallModal({ appName, domain, job, onClose, closeLabel }: {
  appName: string;
  domain: string;
  job: CmsInstallJob;
  /** Omit while the caller must wait (Add Website auto-navigation). */
  onClose?: () => void;
  closeLabel?: string;
}) {
  const done = cmsJobDone(job.status);
  const failed = cmsJobFailed(job.status);
  const logRef = useRef<HTMLPreElement>(null);
  useEffect(() => {
    const el = logRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [job.log.length, job.percent]);

  return (
    <Modal wide
      title={failed ? `${appName} install failed`
        : done ? `${appName} installed` : `Installing ${appName}…`}
      sub={domain ? `Into ${domain} — keep this tab open, progress updates live.` : undefined}
      hideClose={!onClose}
      onClose={onClose ?? (() => undefined)}>
      <div className="space-y-3">
        <div className="flex flex-wrap items-center gap-3">
          <StockIcon slug={productIcon(appName)} size={40} />
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2 text-[13.5px] font-bold">
              {failed ? "❌ Install failed" : done ? "🎉 Done" : <><Spinner /> {job.stage || "Installing"}…</>}
              <Badge tone={failed ? "red" : done ? "green" : "amber"}>{job.status || "running"}</Badge>
            </div>
            <p className={noteCls}>
              {failed
                ? "The website itself is safe — fix the problem below and install again from Applications → CMS Catalog."
                : done
                  ? "Finishing up — your access details are next."
                  : "Downloading files, creating the database and writing the app config. This usually takes under a minute."}
            </p>
          </div>
          <span className="text-[20px] font-extrabold tabular-nums">{Math.round(job.percent)}%</span>
        </div>
        <div className="h-3 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10" role="progressbar"
          aria-valuenow={Math.round(job.percent)} aria-valuemin={0} aria-valuemax={100}
          aria-label={`${appName} install progress`}>
          <div className={`h-full rounded-full transition-all duration-500 ${
            failed ? "bg-red-500" : done ? "bg-emerald-500" : "job-progress bg-mint-500"}`}
            style={{ width: `${Math.max(3, job.percent)}%` }} />
        </div>
        <pre ref={logRef} aria-live="polite"
          className="job-log nice-scroll max-h-[260px] overflow-auto whitespace-pre-wrap break-all rounded-xl bg-[#0a1517] p-4 font-mono text-[12px] leading-relaxed text-slate-100">
          {(job.log.length ? job.log : [`Starting ${appName} install…`]).join("\n")}
        </pre>
        {job.error && <p className={warnCls}>{job.error}</p>}
        {onClose && (
          <div className="flex justify-end gap-2">
            <button className={failed || done ? btnPrimary : btnGhost} onClick={onClose}>
              {closeLabel ?? (failed || done ? "Close" : "Hide — install continues")}
            </button>
          </div>
        )}
      </div>
    </Modal>
  );
}

/** Success access card for a finished CMS install (never raw JSON). */
export function CmsAccessCard({ appName, domain, credentials, onClose, hint }: {
  appName: string;
  domain: string;
  credentials: CmsCredentials | null;
  onClose?: () => void;
  hint?: string;
}) {
  const scheme = credentials?.siteUrl.startsWith("https") ? "https" as const : "http" as const;
  const siteUrl = credentials?.siteUrl
    || (domain ? absoluteSiteUrl("", domain, scheme) : "");
  const adminUrl = credentials?.adminUrl
    || (/wordpress/i.test(appName) && siteUrl
      ? `${siteUrl.replace(/\/$/, "")}/wp-admin` : "");
  return (
    <AccessCard title={`${appName} installed${domain ? ` on ${domain}` : ""}`}
      icon={productIcon(appName)}
      url={siteUrl || undefined} adminUrl={adminUrl || undefined}
      rows={cmsCredentialRows(credentials)}
      hint={hint ?? "Finish the app setup wizard immediately if it asks — whoever completes it first owns the admin account."}
      onClose={onClose} />
  );
}

/** Applications offered on the Add Website page (rc20). */
export const ADD_WEBSITE_APPS: { id: string; name: string; blurb: string }[] = [
  { id: "none", name: "None", blurb: "Empty website — upload your own files" },
  { id: "wordpress", name: "WordPress", blurb: "Blog / website CMS, admin created for you" },
  { id: "drupal", name: "Drupal", blurb: "Powerful CMS for bigger sites" },
  { id: "joomla", name: "Joomla", blurb: "CMS with menus, modules and templates" },
  { id: "nextcloud", name: "Nextcloud", blurb: "Your own file cloud and sharing" },
  { id: "ghost", name: "Ghost", blurb: "Fast, modern blogging platform" },
  { id: "matomo", name: "Matomo", blurb: "Privacy-friendly web analytics" },
  { id: "opencart", name: "OpenCart", blurb: "Online store / e-commerce" },
  { id: "mediawiki", name: "MediaWiki", blurb: "Wiki software (Wikipedia's engine)" },
];
