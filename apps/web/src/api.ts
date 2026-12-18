// SPDX-License-Identifier: AGPL-3.0-only
// API client. Talks to the Go control plane at /api/v1 (proxied by Vite in
// dev/preview). rc22: there is NO demo preview entry anywhere in the UI
// (Salman) — if the API is offline, sign-in shows an honest connection
// error only. Legacy demo sample data below is unreachable from the UI.

export interface Overview {
  servers_total: number; servers_online: number; servers_offline: number;
  websites_total: number; domains_total: number; databases_total: number;
  mailboxes_total: number; containers_total: number; backups_total: number;
  avg_cpu_percent: number; avg_memory_percent: number; avg_disk_percent: number;
  recent_jobs: Job[]; source: string;
}
export interface Server {
  id: string; name: string; hostname: string; ip: string; os: string;
  region: string; status: string; agent_version: string;
  cpu_percent: number; memory_percent: number; disk_percent: number;
  /** cpu_percent is an average over at least this many seconds. */
  cpu_sample_window_seconds?: number;
  uptime_seconds: number;
  kind?: string; ssh_user?: string; ssh_port?: number;
  last_seen_at?: string; enrolled?: boolean;
}
export interface Website {
  id: string; server_id: string; domain: string; php_version: string;
  status: string; ssl: boolean; disk_mb: number;
  owner_id?: string; kind?: string; parent_id?: string; aliases?: string[];
  redirect_to?: string; redirect_code?: number; wordpress?: boolean;
  php_memory_mb?: number; php_upload_mb?: number;
  php_max_execution_seconds?: number; phpinfo?: boolean;
  /* rc20: IP the website is bound to (shared or dedicated). */
  ip_id?: string; ip_address?: string; ip?: string;
}
export interface Account {
  id: string; name: string; email: string; role: string; status: string;
  plan_id?: string; parent_id?: string; must_change_password?: boolean;
  websites_count?: number; databases_count?: number;
}
export interface Plan {
  id: string; name: string; disk_mb: number; bandwidth_mb: number;
  max_websites: number; max_databases: number; max_email: number;
}
export interface Job {
  id: string; type: string; status: string; target: string; message: string;
  created_at: string;
}

/* rc5 customer / reseller dashboard (GET /api/v1/me/dashboard).
 * A limit of 0 means Unlimited. Bandwidth is honestly nullable:
 * `bandwidth_mb: null` + `bandwidth_reported: false` until the backend
 * actually measures it — the UI must say "not reported yet", never 0. */
export type PanelRole = "super_admin" | "reseller" | "customer";
export interface DashboardUsage {
  disk_mb: number; disk_limit_mb: number;
  bandwidth_mb: number | null; bandwidth_reported: boolean; bandwidth_limit_mb: number;
  websites: number; websites_limit: number;
  databases: number; databases_limit: number;
  email_accounts: number; email_limit: number;
  ftp_accounts: number; backups: number; domains: number; cron_jobs: number;
}
export interface DashboardCustomer extends Account {
  plan_name?: string;
  email_accounts?: number; email_count?: number; disk_mb?: number;
}
export interface UserDashboard {
  user: Account;
  plan: Plan | null;
  usage: DashboardUsage;
  websites: Website[];
  invoices_due: Resource[]; invoices_due_total: number; currency: string;
  tickets_open: Resource[]; tickets_open_count: number;
  announcements: Resource[]; // fields: title / body / level
  customers?: DashboardCustomer[]; // reseller only
  impersonation: { active: boolean; actor_email?: string };
}
export interface ImpersonateResult {
  token: string;
  user: Account;
  impersonator: { id: string; email: string; name: string };
}

/** Generic tenant resource (databases, backups): payload lives in `fields`. */
export interface Resource {
  id: string;
  organization_id?: string;
  fields: Record<string, unknown>;
  created_at?: string;
}
export type DatabaseResource = Resource;
export type BackupResource = Resource;

export interface FileEntry {
  name: string; path: string; is_dir: boolean; size: number;
  /** Current backend field. */
  modified_at?: string;
  /** rc3 file-ops contract may send `modified` instead — read both. */
  modified?: string;
  /** Unix permission bits (e.g. 420 = 0644) or an octal string, if sent. */
  mode?: number | string;
  permissions?: string;
}
export interface FileList { path: string; entries: FileEntry[] }
export interface TrashItem { id: string; name: string; original_path: string; deleted_at?: string; size: number; is_dir: boolean }
export interface FileProperties { name: string; path: string; is_dir: boolean; size: number; modified_at?: string; modified?: string; mode?: number|string; permissions?: string; owner?: string; group?: string; uid?: number; gid?: number; children?: number; type?: string }
export interface FileContent { path: string; content: string }
export interface ServiceInfo { name: string; label: string; status: string }
export interface FirewallInfo { status: string; raw: string }
export interface CronJob { id: string; schedule: string; command: string }
export interface SystemMetrics {
  hostname: string; os: string;
  cpu_percent: number; memory_percent: number; disk_percent: number;
  memory_total_mb: number; memory_used_mb: number;
  disk_total_gb: number; disk_used_gb: number;
  load1: number; load5: number; load15: number;
  uptime_seconds: number; ip: string;
}

export interface ApiResponse<T> { data: T; message?: string; total?: number }

/* v0.4.0 email / DNS / FTP / security */
export type MailDomainResource = Resource;
export type MailboxResource = Resource;
export type MailAliasResource = Resource;
export type DnsZoneResource = Resource;
export type DnsRecordResource = Resource;
export type FtpAccountResource = Resource;
export type AuditResource = Resource;
export interface MailStatus {
  postfix: string; dovecot: string; opendkim: string; webmail: string; note?: string;
}
export interface MailDnsRecord { type: string; host: string; value: string; note?: string }
export interface MailQueue { status: string; raw: string }
export interface DnsPropagation { domain: string; type: string; values: string[]; error?: string }
export interface Fail2banInfo {
  status: string;
  jails: { name: string; status: string; banned_count: number }[];
  raw: string;
}
export interface FirewallRule { port: string | number; proto: string; action: string; from?: string; raw?: string }
export interface FirewallRulesInfo { status: string; rules: FirewallRule[]; raw: string }
export interface SshKey { fingerprint: string; type: string; comment?: string; label?: string }


/* v0.5.0 docker / monitoring / marketplace / billing / servers / tickets */
export interface DockerContainer { id: string; name: string; image: string; status: string; state: string; ports: string; managed: boolean }
export interface DockerStatus {
  installed: boolean; error?: string; hint?: string;
  containers: DockerContainer[];
  images: { repository: string; tag: string; id: string; size: string }[];
  volumes: { name: string; driver: string }[];
}
export interface MetricsSample { at: string; cpu: number; memory: number; disk: number; load1: number }
export interface AppRecipe { id: string; name: string; category: string; description: string; status: string; needs_database: boolean }
export interface BillingSettings {
  currency: string; stripe_configured: boolean; paypal_configured: boolean;
  paypal_client_id: string; auto_suspend_overdue: boolean; grace_days: number; note: string;
}
export type InvoiceResource = Resource;
export type SubscriptionResource = Resource;
export type TicketResource = Resource;
export type AlertRuleResource = Resource;
export type AlertEventResource = Resource;
export type UptimeResource = Resource;
export type InstalledAppResource = Resource;

/* rc14 power features: global search, notifications, onboarding,
 * activity, security/server/website health, clone + cache purge.
 * Check/recommendation/activity rows are intentionally flexible —
 * the UI normalises label/name/title, ok/passed/status etc. so a
 * backend field rename degrades gracefully instead of blanking. */
export interface SearchResult {
  type: string; id: string; title: string; subtitle?: string; page: string;
}
export interface SearchResponse { results: SearchResult[] }
export interface PanelNotification {
  id: string; kind?: string; level?: string; title: string; body?: string;
  page?: string; read?: boolean; created_at?: string;
}
export interface NotificationsResponse { items: PanelNotification[]; unread_count: number }
export interface ActivityItem {
  id: string; kind?: string; type?: string; action?: string;
  title?: string; message?: string; label?: string;
  body?: string; detail?: string; subtitle?: string;
  actor?: string; user?: string; email?: string;
  level?: string; status?: string; page?: string;
  created_at?: string; at?: string; time?: string;
  [key: string]: unknown;
}
export interface OnboardingItem {
  id: string; label: string; done: boolean; page?: string; hint?: string;
}
export interface OnboardingResponse { items: OnboardingItem[]; percent: number }
export interface ScoreCheck {
  id?: string; label?: string; name?: string; title?: string;
  ok?: boolean; passed?: boolean; status?: string;
  detail?: string; message?: string; hint?: string; description?: string;
  severity?: string; points?: number; max?: number; page?: string;
  [key: string]: unknown;
}
export type ScoreRecommendation =
  | string
  | { title?: string; label?: string; text?: string; message?: string; hint?: string; page?: string };
export interface SecurityScore {
  score: number; grade?: string; checks: ScoreCheck[]; recommendations: ScoreRecommendation[];
}
export interface ServerHealthScore {
  score: number; grade?: string; checks: ScoreCheck[]; recommendations: ScoreRecommendation[];
}
export interface WebsiteHealth {
  score: number; grade?: string; checks: ScoreCheck[];
  recommendations?: ScoreRecommendation[]; domain?: string;
}
export interface CloneWebsiteResult {
  id?: string; domain?: string; page?: string; message?: string;
  [key: string]: unknown;
}
export interface CronPreset {
  id: string; label?: string; name?: string; schedule: string;
  command?: string; description?: string; hint?: string;
  [key: string]: unknown;
}
/** Account 360: aggregate view — shape rendered defensively by callers. */
export type Account360 = Record<string, unknown> & {
  account?: Account; websites?: Website[]; invoices?: Resource[];
  tickets?: Resource[]; usage?: DashboardUsage;
};

export class ApiError extends Error {
  status: number;
  /** Machine-readable error code from the API (e.g. "totp_required"), if any. */
  code?: string;
  /** Seconds to wait before retrying, from a 429 Retry-After header, if sent. */
  retryAfterSeconds?: number;
  constructor(message: string, status: number, code?: string, retryAfterSeconds?: number) {
    super(message);
    this.status = status;
    this.code = code;
    this.retryAfterSeconds = retryAfterSeconds;
  }
}

const TOKEN_KEY = "lirapanel_token";
const LEGACY_TOKEN_KEY = "velopanel_token"; // rc1 key, migrated on read
export const DEMO_TOKEN = "demo-offline-token";
export const getToken = (): string | null => {
  try {
    const current = localStorage.getItem(TOKEN_KEY);
    if (current) return current;
    const legacy = localStorage.getItem(LEGACY_TOKEN_KEY);
    if (legacy) { localStorage.setItem(TOKEN_KEY, legacy); localStorage.removeItem(LEGACY_TOKEN_KEY); }
    return legacy;
  } catch { return null; /* storage blocked: treat as signed out, never crash */ }
};
export const setToken = (t: string | null) => {
  try {
    if (t) localStorage.setItem(TOKEN_KEY, t);
    else localStorage.removeItem(TOKEN_KEY);
    localStorage.removeItem(LEGACY_TOKEN_KEY);
  } catch { /* storage blocked */ }
};
export const isDemoMode = () => getToken() === DEMO_TOKEN;

/* Legacy demo role key (rc5-rc21). rc22 removed the demo preview from
 * the login page; the key is only read/cleared so an old stored demo
 * session cannot resurrect it. */
const DEMO_ROLE_KEY = "lirapanel_demo_role";
export const getDemoRole = (): PanelRole => {
  try {
    const r = localStorage.getItem(DEMO_ROLE_KEY);
    return r === "customer" || r === "reseller" ? r : "super_admin";
  } catch { return "super_admin"; }
};
export const setDemoRole = (role: PanelRole | null) => {
  try {
    if (role) localStorage.setItem(DEMO_ROLE_KEY, role);
    else localStorage.removeItem(DEMO_ROLE_KEY);
  } catch { /* private mode */ }
};

/* Impersonation ("Login as user"): the admin's own token is parked in
 * sessionStorage (tab-scoped, gone when the tab closes) before switching
 * to the impersonated user's token, so "Return to admin" can restore it. */
export const ADMIN_TOKEN_KEY = "lirapanel-admin-token";
export const IMPERSONATOR_KEY = "lirapanel-impersonator";
export interface ImpersonatorInfo { id?: string; email: string; name?: string }
export const getStoredImpersonator = (): ImpersonatorInfo | null => {
  try {
    const raw = sessionStorage.getItem(IMPERSONATOR_KEY);
    return raw ? (JSON.parse(raw) as ImpersonatorInfo) : null;
  } catch { return null; }
};
export const hasStoredAdminToken = (): boolean => {
  try { return !!sessionStorage.getItem(ADMIN_TOKEN_KEY); } catch { return false; }
};
export const clearImpersonationStorage = () => {
  try {
    sessionStorage.removeItem(ADMIN_TOKEN_KEY);
    sessionStorage.removeItem(IMPERSONATOR_KEY);
  } catch { /* ignore */ }
};

const enc = encodeURIComponent;

/** Parse a Retry-After header: delta-seconds or an HTTP date. */
function retryAfterSeconds(res: Response): number | undefined {
  const raw = res.headers.get("Retry-After");
  if (!raw) return undefined;
  const secs = Number(raw);
  if (Number.isFinite(secs) && secs >= 0) return Math.ceil(secs);
  const when = Date.parse(raw);
  if (!Number.isNaN(when)) return Math.max(0, Math.ceil((when - Date.now()) / 1000));
  return undefined;
}

async function parseError(res: Response): Promise<never> {
  const body = await res.json().catch(() => ({} as Record<string, unknown>));
  const err = (body as { error?: { message?: string; code?: string }; message?: string; code?: string });
  const serverMessage = err?.error?.message ?? err?.message;
  if (res.status === 429) {
    const wait = retryAfterSeconds(res);
    const friendly = wait !== undefined && wait > 0
      ? `Too many requests — the panel is rate-limiting you. Please wait ${wait} second${wait === 1 ? "" : "s"} and try again.`
      : "Too many requests — the panel is rate-limiting you. Please wait a moment and try again.";
    throw new ApiError(
      serverMessage ? `${friendly} (${serverMessage})` : friendly,
      res.status,
      err?.error?.code ?? err?.code ?? "rate_limited",
      wait,
    );
  }
  throw new ApiError(
    serverMessage ?? `Request failed (${res.status})`,
    res.status,
    err?.error?.code ?? err?.code,
  );
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const token = getToken();
  const isForm = typeof FormData !== "undefined" && init.body instanceof FormData;
  let res: Response;
  try {
    res = await fetch(path, {
      ...init,
      signal: init.signal ?? (typeof AbortSignal.timeout === "function"
        ? AbortSignal.timeout(120000) : undefined),
      headers: {
        ...(isForm ? {} : { "Content-Type": "application/json" }),
        ...(token && token !== DEMO_TOKEN ? { Authorization: `Bearer ${token}` } : {}),
        ...init.headers,
      },
    });
  } catch {
    /* rc22: API offline = honest connection error only, no demo preview. */
    throw new ApiError(
      "Could not reach the panel API — the server may be offline or restarting. Check your connection and try again in a moment.",
      0,
      "api_unreachable",
    );
  }
  if (res.status === 401 && token && token !== DEMO_TOKEN && !path.includes("/auth/login")) {
    try {
      localStorage.removeItem("lirapanel_token");
      localStorage.removeItem(LEGACY_TOKEN_KEY);
      sessionStorage.removeItem("lirapanel_token");
      /* A dead impersonated token must not leave a stale admin token
       * parked for the next person who signs in on this tab. */
      clearImpersonationStorage();
    } catch { /* ignore */ }
    window.location.hash = ""; window.location.reload();
  }
  if (!res.ok) return parseError(res);
  if (res.status === 204) return { data: null, message: "Done" } as T;
  const text = await res.text();
  if (!text) return { data: null, message: "Done" } as T;
  try {
    return JSON.parse(text) as T;
  } catch {
    return { data: null, message: text } as T;
  }
}

const json = (body: unknown): RequestInit => ({ body: JSON.stringify(body) });

/**
 * Generic JSON request for newer pages (v0.9+) whose response shapes are
 * rendered defensively. Goes through the same auth + error handling as the
 * typed client above, including friendly 429 rate-limit messages.
 */
export function apiRequest<T = ApiResponse<Record<string, unknown>>>(
  path: string,
  method = "GET",
  body?: unknown,
  extraHeaders?: Record<string, string>,
): Promise<T> {
  return request<T>(path, {
    method,
    ...(body === undefined ? {} : json(body)),
    ...(extraHeaders ? { headers: extraHeaders } : {}),
  });
}

/**
 * Authenticated binary download (e.g. the encrypted config export, which
 * needs an X-Export-Passphrase header). Returns the blob plus the filename
 * from Content-Disposition when the server sends one. Errors — including
 * 429 rate limiting — throw ApiError like every other call.
 */
export async function apiDownload(
  path: string,
  extraHeaders?: Record<string, string>,
): Promise<{ blob: Blob; filename?: string }> {
  const token = getToken();
  const res = await fetch(path, {
    headers: {
      ...(token && token !== DEMO_TOKEN ? { Authorization: `Bearer ${token}` } : {}),
      ...extraHeaders,
    },
  });
  if (res.status === 401 && token && token !== DEMO_TOKEN && !path.includes("/auth/login")) {
    try {
      localStorage.removeItem("lirapanel_token");
      localStorage.removeItem(LEGACY_TOKEN_KEY);
      sessionStorage.removeItem("lirapanel_token");
      /* A dead impersonated token must not leave a stale admin token
       * parked for the next person who signs in on this tab. */
      clearImpersonationStorage();
    } catch { /* ignore */ }
    window.location.hash = ""; window.location.reload();
  }
  if (!res.ok) return parseError(res);
  const disposition = res.headers.get("Content-Disposition") ?? "";
  const match = /filename\*?=(?:UTF-8'')?"?([^";]+)"?/i.exec(disposition);
  return { blob: await res.blob(), filename: match?.[1] };
}

/** rc18: list endpoints must never hand the UI a non-array (blank page). */
export const asArray = <T,>(v: unknown): T[] => (Array.isArray(v) ? (v.filter(Boolean) as T[]) : []);

export const api = {
  login: (email: string, password: string, totp_code?: string) =>
    request<{ token: string; user: { name: string; email: string; role: string } }>(
      "/api/v1/auth/login",
      { method: "POST", ...json(totp_code ? { email, password, totp_code } : { email, password }) },
    ),

  /** True if the API answers at all (even 401); false on network failure. */
  async checkReachable(): Promise<boolean> {
    try {
      await fetch("/api/v1/monitoring/overview", { method: "GET" });
      return true;
    } catch {
      return false;
    }
  },

  overview: () => request<ApiResponse<Overview>>("/api/v1/monitoring/overview"),
  servers: async (): Promise<ApiResponse<Server[]>> => {
    const r = await request<ApiResponse<unknown>>("/api/v1/servers");
    return { ...r, data: asArray<Server>((r as { data?: unknown })?.data) };
  },
  jobs: () => request<ApiResponse<Job[]>>("/api/v1/jobs"),

  /* Websites */
  websites: async (): Promise<ApiResponse<Website[]>> => {
    const r = await request<ApiResponse<unknown>>("/api/v1/websites");
    const d = (r as { data?: unknown })?.data;
    const list = Array.isArray(d) ? d : ((d as { items?: unknown })?.items ?? []);
    return { ...r, data: asArray<Website>(list) };
  },
  createWebsite: (domain: string, php_version: string, owner_id?: string, server_id?: string,
    opts?: { ip_id?: string; ip_address?: string }) =>
    request<ApiResponse<Website> & { access?: Record<string, unknown>; services?: Record<string, unknown> }>("/api/v1/websites", {
      method: "POST",
      // Only fields the backend struct accepts (unknown fields are rejected).
      // rc20: optional ip_id / ip_address binds the site to a shared or
      // dedicated IP assigned to the owner (see pages-rc20 IP Management).
      ...json({ domain, php_version, ...(owner_id ? { owner_id } : {}), ...(server_id ? { server_id } : {}),
        ...(opts?.ip_id ? { ip_id: opts.ip_id } : {}),
        ...(opts?.ip_address ? { ip_address: opts.ip_address } : {}) }),
    }),
  switchPhpVersion: (id: string, version: string) =>
    request<ApiResponse<Website>>(`/api/v1/websites/${enc(id)}/php-version`, { method: "POST", ...json({ version }) }),
  deleteWebsite: (id: string, deleteFiles: boolean) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(id)}?delete_files=${deleteFiles ? "true" : "false"}`, { method: "DELETE" }),
  suspendWebsite: (id: string) =>
    request<ApiResponse<Website>>(`/api/v1/websites/${enc(id)}/suspend`, { method: "POST", ...json({}) }),
  activateWebsite: (id: string) =>
    request<ApiResponse<Website>>(`/api/v1/websites/${enc(id)}/activate`, { method: "POST", ...json({}) }),
  issueSSL: (id: string, email: string) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(id)}/ssl`, { method: "POST", ...json({ email }) }),

  /* Databases */
  databases: () => request<ApiResponse<DatabaseResource[]>>("/api/v1/databases"),
  createDatabase: (name: string, username: string, password?: string) =>
    request<ApiResponse<DatabaseResource> & { credentials?: { database: string; username: string; password: string; host: string; port: number } }>("/api/v1/databases", {
      method: "POST",
      ...json(password ? { name, username, password } : { name, username }),
    }),
  deleteDatabase: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/databases/${enc(id)}`, { method: "DELETE" }),

  /* Backups */
  backups: () => request<ApiResponse<BackupResource[]>>("/api/v1/backups"),
  createBackup: (website_id: string, database_name?: string) =>
    request<ApiResponse<BackupResource>>("/api/v1/backups", {
      method: "POST",
      ...json(database_name ? { website_id, database_name } : { website_id }),
    }),
  restoreBackup: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/backups/${enc(id)}/restore`, { method: "POST", ...json({}) }),
  deleteBackup: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/backups/${enc(id)}`, { method: "DELETE" }),

  /* File manager */
  listFiles: (websiteId: string, path: string) =>
    request<ApiResponse<FileList>>(`/api/v1/websites/${enc(websiteId)}/files?path=${enc(path)}`),
  getFileContent: (websiteId: string, path: string) =>
    request<ApiResponse<FileContent>>(`/api/v1/websites/${enc(websiteId)}/files/content?path=${enc(path)}`),
  saveFileContent: (websiteId: string, path: string, content: string) =>
    request<ApiResponse<FileContent>>(`/api/v1/websites/${enc(websiteId)}/files/content`, {
      method: "POST",
      ...json({ path, content }),
    }),
  uploadFile: (websiteId: string, path: string, file: File) => {
    const form = new FormData();
    form.append("file", file);
    form.append("path", path);
    return request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/upload`, {
      method: "POST",
      body: form,
    });
  },
  deleteFile: (websiteId: string, path: string) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files?path=${enc(path)}`, { method: "DELETE" }),
  mkdir: (websiteId: string, path: string) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/mkdir`, {
      method: "POST",
      ...json({ path }),
    }),
  /* rc3 file operations (backend contract; errors surface as ApiError) */
  createFile: (websiteId: string, path: string, content = "") =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/create`, {
      method: "POST", ...json({ path, content }),
    }),
  renameFile: (websiteId: string, path: string, new_name: string) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/rename`, {
      method: "POST", ...json({ path, new_name }),
    }),
  moveFile: (websiteId: string, path: string, dest_dir: string) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/move`, {
      method: "POST", ...json({ path, dest_dir }),
    }),
  copyFile: (websiteId: string, path: string, dest_dir: string) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/copy`, {
      method: "POST", ...json({ path, dest_dir }),
    }),
  zipFiles: (websiteId: string, paths: string[], name: string) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/zip`, {
      method: "POST", ...json({ paths, name }),
    }),
  unzipFile: (websiteId: string, path: string, dest_dir?: string) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/unzip`, {
      method: "POST", ...json(dest_dir ? { path, dest_dir } : { path }),
    }),
  chmodFile: (websiteId: string, path: string, mode: string) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/chmod`, {
      method: "POST", ...json({ path, mode }),
    }),
  /* rc7 file manager: trash / search / properties / paste / upload progress */
  trashFiles: (websiteId: string, paths: string[]) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/trash`, { method: "POST", ...json({ paths }) }),
  listTrash: (websiteId: string) =>
    request<ApiResponse<TrashItem[]>>(`/api/v1/websites/${enc(websiteId)}/files/trash`),
  restoreTrash: (websiteId: string, ids: string[]) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/trash/restore`, { method: "POST", ...json({ ids }) }),
  deleteTrash: (websiteId: string, ids: string[]) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/trash/delete`, { method: "POST", ...json({ ids }) }),
  emptyTrash: (websiteId: string) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/trash/empty`, { method: "POST", ...json({}) }),
  searchFiles: (websiteId: string, q: string, path = "") =>
    request<ApiResponse<FileEntry[]>>(`/api/v1/websites/${enc(websiteId)}/files/search?q=${enc(q)}&path=${enc(path)}`),
  fileProperties: (websiteId: string, path: string) =>
    request<ApiResponse<FileProperties>>(`/api/v1/websites/${enc(websiteId)}/files/properties?path=${enc(path)}`),
  pasteFiles: (websiteId: string, paths: string[], dest_dir: string, mode: "copy" | "cut", conflict: "skip" | "rename" = "rename") =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(websiteId)}/files/paste`, { method: "POST", ...json({ paths, dest_dir, mode, conflict }) }),
  uploadFileProgress(websiteId: string, path: string, file: File, onProgress: (pct: number) => void): Promise<void> {
    return new Promise((resolve, reject) => {
      const form = new FormData(); form.append("file", file); form.append("path", path);
      const xhr = new XMLHttpRequest();
      xhr.open("POST", `/api/v1/websites/${enc(websiteId)}/files/upload`);
      const token = getToken();
      if (token && token !== DEMO_TOKEN) xhr.setRequestHeader("Authorization", `Bearer ${token}`);
      xhr.upload.onprogress = (e) => { if (e.lengthComputable) onProgress(Math.round((e.loaded / e.total) * 100)); };
      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) { onProgress(100); resolve(); return; }
        let msg = `Upload failed (${xhr.status})`;
        try { msg = JSON.parse(xhr.responseText)?.error?.message || msg; } catch { /* keep */ }
        reject(new Error(msg));
      };
      xhr.onerror = () => reject(new Error("Upload failed — network error"));
      xhr.send(form);
    });
  },
  async downloadFile(websiteId: string, path: string): Promise<Blob> {
    const token = getToken();
    const res = await fetch(
      `/api/v1/websites/${enc(websiteId)}/files/download?path=${enc(path)}`,
      { headers: token && token !== DEMO_TOKEN ? { Authorization: `Bearer ${token}` } : {} },
    );
    if (res.status === 401 && token && token !== DEMO_TOKEN && !path.includes("/auth/login")) {
    try {
      localStorage.removeItem("lirapanel_token");
      localStorage.removeItem(LEGACY_TOKEN_KEY);
      sessionStorage.removeItem("lirapanel_token");
      /* A dead impersonated token must not leave a stale admin token
       * parked for the next person who signs in on this tab. */
      clearImpersonationStorage();
    } catch { /* ignore */ }
    window.location.hash = ""; window.location.reload();
  }
  if (!res.ok) return parseError(res);
    return res.blob();
  },

  /* System / monitoring / security */
  systemMetrics: () => request<ApiResponse<SystemMetrics>>("/api/v1/system/metrics"),
  systemServices: () => request<ApiResponse<ServiceInfo[]>>("/api/v1/system/services"),
  restartService: (name: string) =>
    request<ApiResponse<unknown>>(`/api/v1/system/services/${enc(name)}/restart`, { method: "POST", ...json({}) }),
  firewall: () => request<ApiResponse<FirewallInfo>>("/api/v1/system/firewall"),

  /* Cron */
  cronJobs: () => request<ApiResponse<CronJob[]>>("/api/v1/system/cron"),
  createCronJob: (schedule: string, command: string) =>
    request<ApiResponse<CronJob>>("/api/v1/system/cron", { method: "POST", ...json({ schedule, command }) }),
  deleteCronJob: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/system/cron/${enc(id)}`, { method: "DELETE" }),

  /* v0.3.0 accounts + plans */
  accounts: (role?: string) => request<ApiResponse<Account[]>>(`/api/v1/accounts${role ? `?role=${enc(role)}` : ""}`),
  createAccount: (body: Record<string, unknown>) =>
    request<ApiResponse<Account> & { generated_password?: string }>("/api/v1/accounts", { method: "POST", ...json(body) }),
  patchAccount: (id: string, body: Record<string, unknown>) =>
    request<ApiResponse<Account>>(`/api/v1/accounts/${enc(id)}`, { method: "PATCH", ...json(body) }),
  suspendAccount: (id: string) => request<ApiResponse<Account>>(`/api/v1/accounts/${enc(id)}/suspend`, { method: "POST", ...json({}) }),
  activateAccount: (id: string) => request<ApiResponse<Account>>(`/api/v1/accounts/${enc(id)}/activate`, { method: "POST", ...json({}) }),
  deleteAccount: (id: string) => request<ApiResponse<unknown>>(`/api/v1/accounts/${enc(id)}`, { method: "DELETE" }),
  resetAccountPassword: (id: string) =>
    request<ApiResponse<unknown> & { generated_password?: string }>(`/api/v1/accounts/${enc(id)}/reset-password`, { method: "POST", ...json({}) }),
  plans: () => request<ApiResponse<Plan[]>>("/api/v1/plans"),
  createPlan: (body: Record<string, unknown>) => request<ApiResponse<Plan>>("/api/v1/plans", { method: "POST", ...json(body) }),
  deletePlan: (id: string) => request<ApiResponse<unknown>>(`/api/v1/plans/${enc(id)}`, { method: "DELETE" }),
  changePassword: (current_password: string, new_password: string) =>
    request<ApiResponse<unknown>>("/api/v1/auth/change-password", { method: "POST", ...json({ current_password, new_password }) }),
  me: () => request<ApiResponse<Account>>("/api/v1/auth/me"),

  /* rc5 customer / reseller dashboard + impersonation */
  meDashboard: () => request<ApiResponse<UserDashboard>>("/api/v1/me/dashboard"),
  impersonate: (id: string) =>
    request<ApiResponse<ImpersonateResult>>(`/api/v1/accounts/${enc(id)}/impersonate`, { method: "POST", ...json({}) }),
  stopImpersonation: () =>
    request<ApiResponse<unknown>>("/api/v1/auth/stop-impersonation", { method: "POST", ...json({}) }),

  /* rc5 announcements: list = any signed-in role; create/delete = super_admin */
  announcements: () => request<ApiResponse<Resource[]>>("/api/v1/announcements"),
  createAnnouncement: (body: { title: string; body: string; level: string }) =>
    request<ApiResponse<Resource>>("/api/v1/announcements", { method: "POST", ...json(body) }),
  deleteAnnouncement: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/announcements/${enc(id)}`, { method: "DELETE" }),

  /* v0.3.0 domains / wordpress / php / logs */
  createSubdomain: (websiteId: string, subdomain: string) =>
    request<ApiResponse<Website>>(`/api/v1/websites/${enc(websiteId)}/subdomains`, { method: "POST", ...json({ subdomain }) }),
  createDomain: (body: Record<string, unknown>) =>
    request<ApiResponse<Website>>("/api/v1/domains", { method: "POST", ...json(body) }),
  deleteAlias: (websiteId: string, alias: string) =>
    request<ApiResponse<Website>>(`/api/v1/websites/${enc(websiteId)}/aliases/${enc(alias)}`, { method: "DELETE" }),
  installWordPress: (websiteId: string, body: Record<string, unknown>) =>
    request<{ ok: boolean; message: string; wordpress: Record<string, string> }>(
      `/api/v1/websites/${enc(websiteId)}/wordpress`, { method: "POST", ...json(body) }),
  phpSettings: (websiteId: string, body: Record<string, unknown>) =>
    request<ApiResponse<Website>>(`/api/v1/websites/${enc(websiteId)}/php-settings`, { method: "POST", ...json(body) }),
  websiteLogs: (websiteId: string, type: string) =>
    request<ApiResponse<{ domain: string; type: string; lines: string }>>(
      `/api/v1/websites/${enc(websiteId)}/logs?type=${enc(type)}&lines=200`),
  websiteUsage: (websiteId: string) =>
    request<ApiResponse<{ domain: string; disk_mb: number; bandwidth_mb: number; requests: number; note: string }>>(
      `/api/v1/websites/${enc(websiteId)}/usage`),
  panelSettings: () => request<ApiResponse<{ panel_hostname: string; app_name: string; version: string }>>("/api/v1/system/panel"),
  setPanelHostname: (hostname: string) =>
    request<ApiResponse<unknown>>("/api/v1/system/panel/hostname", { method: "POST", ...json({ hostname }) }),
  panelSSL: (email: string) =>
    request<ApiResponse<unknown>>("/api/v1/system/panel/ssl", { method: "POST", ...json({ email }) }),

  /* v0.4.0 email */
  mailStatus: () => request<ApiResponse<MailStatus>>("/api/v1/mail/status"),
  mailDomains: () => request<ApiResponse<MailDomainResource[]>>("/api/v1/mail/domains"),
  createMailDomain: (body: Record<string, unknown>) =>
    request<ApiResponse<MailDomainResource>>("/api/v1/mail/domains", { method: "POST", ...json(body) }),
  deleteMailDomain: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/mail/domains/${enc(id)}`, { method: "DELETE" }),
  regenerateDkim: (id: string) =>
    request<ApiResponse<MailDomainResource>>(`/api/v1/mail/domains/${enc(id)}/dkim/regenerate`, { method: "POST", ...json({}) }),
  mailboxes: () => request<ApiResponse<MailboxResource[]>>("/api/v1/mailboxes"),
  createMailbox: (body: Record<string, unknown>) =>
    request<ApiResponse<MailboxResource>>("/api/v1/mailboxes", { method: "POST", ...json(body) }),
  patchMailbox: (id: string, body: Record<string, unknown>) =>
    request<ApiResponse<MailboxResource>>(`/api/v1/mailboxes/${enc(id)}`, { method: "PATCH", ...json(body) }),
  deleteMailbox: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/mailboxes/${enc(id)}`, { method: "DELETE" }),
  mailAliases: () => request<ApiResponse<MailAliasResource[]>>("/api/v1/mail/aliases"),
  createMailAlias: (body: Record<string, unknown>) =>
    request<ApiResponse<MailAliasResource>>("/api/v1/mail/aliases", { method: "POST", ...json(body) }),
  deleteMailAlias: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/mail/aliases/${enc(id)}`, { method: "DELETE" }),
  mailQueue: () => request<ApiResponse<MailQueue>>("/api/v1/mail/queue"),
  mailDnsRecords: (domain: string) =>
    request<ApiResponse<MailDnsRecord[]>>(`/api/v1/mail/dns-records?domain=${enc(domain)}`),

  /* v0.4.0 DNS */
  dnsZones: () => request<ApiResponse<DnsZoneResource[]>>("/api/v1/dns/zones"),
  createDnsZone: (body: Record<string, unknown>) =>
    request<ApiResponse<DnsZoneResource>>("/api/v1/dns/zones", { method: "POST", ...json(body) }),
  deleteDnsZone: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/dns/zones/${enc(id)}`, { method: "DELETE" }),
  dnsRecords: (zoneId: string) =>
    request<ApiResponse<DnsRecordResource[]>>(`/api/v1/dns/zones/${enc(zoneId)}/records`),
  createDnsRecord: (zoneId: string, body: Record<string, unknown>) =>
    request<ApiResponse<DnsRecordResource>>(`/api/v1/dns/zones/${enc(zoneId)}/records`, { method: "POST", ...json(body) }),
  patchDnsRecord: (id: string, body: Record<string, unknown>) =>
    request<ApiResponse<DnsRecordResource>>(`/api/v1/dns/records/${enc(id)}`, { method: "PATCH", ...json(body) }),
  deleteDnsRecord: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/dns/records/${enc(id)}`, { method: "DELETE" }),
  exportDnsZone: (zoneId: string) =>
    request<ApiResponse<{ zone_file: string }>>(`/api/v1/dns/zones/${enc(zoneId)}/export`),
  applyDnsTemplate: (zoneId: string, template: string, ip: string) =>
    request<ApiResponse<unknown>>(`/api/v1/dns/zones/${enc(zoneId)}/template`, { method: "POST", ...json({ template, ip }) }),
  dnsPropagation: (domain: string, type: string) =>
    request<ApiResponse<DnsPropagation>>(`/api/v1/dns/propagation?domain=${enc(domain)}&type=${enc(type)}`),

  /* v0.4.0 FTP */
  ftpAccounts: () => request<ApiResponse<FtpAccountResource[]>>("/api/v1/ftp/accounts"),
  createFtpAccount: (body: Record<string, unknown>) =>
    request<ApiResponse<FtpAccountResource>>("/api/v1/ftp/accounts", { method: "POST", ...json(body) }),
  patchFtpAccount: (id: string, password: string) =>
    request<ApiResponse<FtpAccountResource>>(`/api/v1/ftp/accounts/${enc(id)}`, { method: "PATCH", ...json({ password }) }),
  deleteFtpAccount: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/ftp/accounts/${enc(id)}`, { method: "DELETE" }),

  /* v0.4.0 security + 2FA */
  fail2ban: () => request<ApiResponse<Fail2banInfo>>("/api/v1/security/fail2ban"),
  firewallRules: () => request<ApiResponse<FirewallRulesInfo>>("/api/v1/security/firewall/rules"),
  addFirewallRule: (port: number, proto: string, action: string) =>
    request<ApiResponse<unknown>>("/api/v1/security/firewall/rules", { method: "POST", ...json({ port, proto, action }) }),
  deleteFirewallRule: (port: number, proto: string, action: string) =>
    request<ApiResponse<unknown>>("/api/v1/security/firewall/rules", { method: "DELETE", ...json({ port, proto, action }) }),
  sshKeys: () => request<ApiResponse<SshKey[]>>("/api/v1/security/ssh-keys"),
  addSshKey: (public_key: string, label?: string) =>
    request<ApiResponse<unknown>>("/api/v1/security/ssh-keys", {
      method: "POST", ...json(label ? { public_key, label } : { public_key }),
    }),
  deleteSshKey: (fingerprint: string) =>
    request<ApiResponse<unknown>>("/api/v1/security/ssh-keys", { method: "DELETE", ...json({ fingerprint }) }),
  auditLog: () => request<ApiResponse<AuditResource[]>>("/api/v1/security/audit"),
  loginHistory: () => request<ApiResponse<AuditResource[]>>("/api/v1/security/login-history"),
  twoFactorStatus: () => request<ApiResponse<{ enabled: boolean }>>("/api/v1/auth/2fa/status"),
  twoFactorEnroll: () =>
    request<ApiResponse<{ secret: string; otpauth_url: string }>>("/api/v1/auth/2fa/enroll", { method: "POST", ...json({}) }),
  twoFactorConfirm: (code: string) =>
    request<ApiResponse<{ recovery_codes: string[] }>>("/api/v1/auth/2fa/confirm", { method: "POST", ...json({ code }) }),
  twoFactorDisable: (password: string, code: string) =>
    request<ApiResponse<unknown>>("/api/v1/auth/2fa/disable", { method: "POST", ...json({ password, code }) }),
  /* v0.5.0 Docker */
  docker: () => request<ApiResponse<DockerStatus>>("/api/v1/docker"),
  createContainer: (body: Record<string, unknown>) =>
    request<ApiResponse<{ id: string; name: string }>>("/api/v1/docker/containers", { method: "POST", ...json(body) }),
  containerAction: (id: string, action: string) =>
    request<ApiResponse<unknown>>(`/api/v1/docker/containers/${enc(id)}/${action}`, { method: "POST", ...json({}) }),
  containerLogs: (id: string) =>
    request<ApiResponse<{ logs: string }>>(`/api/v1/docker/containers/${enc(id)}/logs?tail=200`),

  /* v0.5.0 monitoring */
  metricsHistory: () => request<ApiResponse<MetricsSample[]>>("/api/v1/monitoring/history?limit=240"),
  alertRules: () => request<ApiResponse<AlertRuleResource[]>>("/api/v1/monitoring/alert-rules"),
  createAlertRule: (body: Record<string, unknown>) =>
    request<ApiResponse<AlertRuleResource>>("/api/v1/monitoring/alert-rules", { method: "POST", ...json(body) }),
  patchAlertRule: (id: string, body: Record<string, unknown>) =>
    request<ApiResponse<AlertRuleResource>>(`/api/v1/monitoring/alert-rules/${enc(id)}`, { method: "PATCH", ...json(body) }),
  deleteAlertRule: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/monitoring/alert-rules/${enc(id)}`, { method: "DELETE" }),
  alertEvents: () => request<ApiResponse<AlertEventResource[]>>("/api/v1/monitoring/alert-events"),
  notifySettings: () => request<ApiResponse<{ webhook_url: string; email: string; note: string }>>("/api/v1/monitoring/notifications"),
  setNotifySettings: (webhook_url: string, email: string) =>
    request<ApiResponse<{ webhook_url: string; email: string }>>("/api/v1/monitoring/notifications", { method: "POST", ...json({ webhook_url, email }) }),
  testNotify: () => request<ApiResponse<Record<string, string>>>("/api/v1/monitoring/notifications/test", { method: "POST", ...json({}) }),
  uptimeChecks: () => request<ApiResponse<UptimeResource[]>>("/api/v1/monitoring/uptime"),
  createUptime: (body: Record<string, unknown>) =>
    request<ApiResponse<UptimeResource>>("/api/v1/monitoring/uptime", { method: "POST", ...json(body) }),
  runUptime: (id: string) =>
    request<ApiResponse<UptimeResource>>(`/api/v1/monitoring/uptime/${enc(id)}/check`, { method: "POST", ...json({}) }),
  deleteUptime: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/monitoring/uptime/${enc(id)}`, { method: "DELETE" }),

  /* v0.5.0 marketplace */
  marketplace: () => request<ApiResponse<AppRecipe[]>>("/api/v1/marketplace"),
  installedApps: () => request<ApiResponse<InstalledAppResource[]>>("/api/v1/marketplace/installed"),
  /* rc20: send {async:true} for a 202 {job_id}; poll
   * GET /api/v1/marketplace/install-jobs/{id} (see pages-rc20). */
  installApp: (app: string, body: Record<string, unknown>) =>
    request<ApiResponse<InstalledAppResource> & { job_id?: string; credentials?: Record<string, unknown>; wordpress?: Record<string, string> }>(
      `/api/v1/marketplace/${enc(app)}/install`, { method: "POST", ...json(body) }),

  /* v0.5.0 billing */
  billingSettings: () => request<ApiResponse<BillingSettings>>("/api/v1/billing/settings"),
  setBillingSettings: (body: Record<string, unknown>) =>
    request<ApiResponse<BillingSettings>>("/api/v1/billing/settings", { method: "POST", ...json(body) }),
  invoices: () => request<ApiResponse<InvoiceResource[]>>("/api/v1/billing/invoices"),
  createInvoice: (body: Record<string, unknown>) =>
    request<ApiResponse<InvoiceResource>>("/api/v1/billing/invoices", { method: "POST", ...json(body) }),
  markInvoicePaid: (id: string, method: string, note: string) =>
    request<ApiResponse<InvoiceResource>>(`/api/v1/billing/invoices/${enc(id)}/mark-paid`, { method: "POST", ...json({ method, note }) }),
  cancelInvoice: (id: string) =>
    request<ApiResponse<InvoiceResource>>(`/api/v1/billing/invoices/${enc(id)}/cancel`, { method: "POST", ...json({}) }),
  invoiceCheckout: (id: string) =>
    request<ApiResponse<{ configured: boolean; message: string }>>(`/api/v1/billing/invoices/${enc(id)}/checkout`, { method: "POST", ...json({}) }),
  subscriptions: () => request<ApiResponse<SubscriptionResource[]>>("/api/v1/billing/subscriptions"),
  createSubscription: (body: Record<string, unknown>) =>
    request<ApiResponse<SubscriptionResource>>("/api/v1/billing/subscriptions", { method: "POST", ...json(body) }),
  patchSubscription: (id: string, body: Record<string, unknown>) =>
    request<ApiResponse<SubscriptionResource>>(`/api/v1/billing/subscriptions/${enc(id)}`, { method: "PATCH", ...json(body) }),
  deleteSubscription: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/billing/subscriptions/${enc(id)}`, { method: "DELETE" }),

  /* v0.5.0 multi-server registry */
  registerRemoteServer: (body: Record<string, unknown>) =>
    request<ApiResponse<Server> & { enrollment?: { token: string; heartbeat_url: string; instructions: string } }>(
      "/api/v1/servers/remote", { method: "POST", ...json(body) }),
  rotateEnrollment: (id: string) =>
    request<ApiResponse<unknown> & { enrollment?: { token: string } }>(
      `/api/v1/servers/${enc(id)}/enrollment-token`, { method: "POST", ...json({}) }),
  deleteServer: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/servers/${enc(id)}`, { method: "DELETE" }),

  /* v0.5.0 support tickets */
  tickets: () => request<ApiResponse<TicketResource[]>>("/api/v1/tickets"),
  createTicket: (body: Record<string, unknown>) =>
    request<ApiResponse<TicketResource>>("/api/v1/tickets", { method: "POST", ...json(body) }),
  replyTicket: (id: string, message: string) =>
    request<ApiResponse<TicketResource>>(`/api/v1/tickets/${enc(id)}/reply`, { method: "POST", ...json({ message }) }),
  patchTicket: (id: string, body: Record<string, unknown>) =>
    request<ApiResponse<TicketResource>>(`/api/v1/tickets/${enc(id)}`, { method: "PATCH", ...json(body) }),

  /* rc14 power features */
  search: (q: string) =>
    request<ApiResponse<SearchResponse>>(`/api/v1/search?q=${enc(q)}`),
  notifications: () =>
    request<ApiResponse<NotificationsResponse>>("/api/v1/notifications"),
  markNotificationsRead: (ids: string[]) =>
    request<ApiResponse<unknown>>("/api/v1/notifications/read", { method: "POST", ...json({ ids }) }),
  activity: (limit?: number) =>
    request<ApiResponse<ActivityItem[]>>(`/api/v1/activity${limit ? `?limit=${limit}` : ""}`),
  onboarding: () =>
    request<ApiResponse<OnboardingResponse>>("/api/v1/onboarding"),
  securityScore: () =>
    request<ApiResponse<SecurityScore>>("/api/v1/security/score"),
  serverHealthScore: () =>
    request<ApiResponse<ServerHealthScore>>("/api/v1/server/health-score"),
  websiteHealth: (id: string) =>
    request<ApiResponse<WebsiteHealth>>(`/api/v1/websites/${enc(id)}/health`),
  cloneWebsite: (id: string, domain: string) =>
    request<ApiResponse<CloneWebsiteResult>>(`/api/v1/websites/${enc(id)}/clone`, { method: "POST", ...json({ domain }) }),
  purgeWebsiteCache: (id: string) =>
    request<ApiResponse<unknown>>(`/api/v1/websites/${enc(id)}/cache/purge`, { method: "POST", ...json({}) }),
  account360: (id: string) =>
    request<ApiResponse<Account360>>(`/api/v1/accounts/${enc(id)}/360`),
  /** Audit log CSV export (authenticated download). */
  auditExport: () => apiDownload("/api/v1/security/audit/export"),
  cronPresets: () =>
    request<ApiResponse<CronPreset[]>>("/api/v1/cron/presets"),

};

export const demoAccounts: Account[] = [
  { id: "usr_admin", name: "Demo Admin", email: "admin@lirapanel.local", role: "super_admin", status: "active", websites_count: 3, databases_count: 2 },
  { id: "usr_reseller", name: "Demo Reseller", email: "reseller@lirapanel.local", role: "reseller", status: "active", plan_id: "plan_growth", websites_count: 3, databases_count: 2 },
  { id: "usr_customer", name: "Demo Customer", email: "customer@lirapanel.local", role: "customer", status: "active", plan_id: "plan_starter", websites_count: 1, databases_count: 1 },
];
export const demoPlans: Plan[] = [
  { id: "plan_starter", name: "Starter", disk_mb: 5120, bandwidth_mb: 51200, max_websites: 1, max_databases: 2, max_email: 5 },
  { id: "plan_growth", name: "Growth", disk_mb: 25600, bandwidth_mb: 256000, max_websites: 10, max_databases: 20, max_email: 50 },
  { id: "plan_business", name: "Business", disk_mb: 102400, bandwidth_mb: 1024000, max_websites: 50, max_databases: 100, max_email: 250 },
  { id: "plan_unlimited", name: "Unlimited", disk_mb: 0, bandwidth_mb: 0, max_websites: 0, max_databases: 0, max_email: 0 },
];

/* ---------------- Demo fallback (explicit opt-in, always badged) ---------------- */
export const demoOverview: Overview = {
  servers_total: 1, servers_online: 1, servers_offline: 0, websites_total: 3,
  domains_total: 3, databases_total: 2, mailboxes_total: 0, containers_total: 0,
  backups_total: 2, avg_cpu_percent: 24, avg_memory_percent: 46, avg_disk_percent: 38,
  recent_jobs: [
    { id: "job_demo1", type: "website.provision", status: "succeeded", target: "demo-shop.example.com", message: "Demo job", created_at: new Date().toISOString() },
    { id: "job_demo2", type: "backup.create", status: "succeeded", target: "demo-blog.example.com", message: "Demo job", created_at: new Date().toISOString() },
  ],
  source: "demo-fallback",
};
export const demoServers: Server[] = [
  { id: "srv_local", name: "this-server (demo)", hostname: "vps.demo.lirapanel.local", ip: "203.0.113.10", os: "Ubuntu 24.04 LTS", region: "Local (demo)", status: "online", agent_version: "1.2.7", cpu_percent: 24, memory_percent: 46, disk_percent: 38, uptime_seconds: 864000 },
];
export const demoWebsites: Website[] = [
  { id: "web_1", server_id: "srv_local", domain: "demo-shop.example.com", php_version: "8.3", status: "active", ssl: true, disk_mb: 1240, wordpress: true, owner_id: "usr_customer" },
  { id: "web_2", server_id: "srv_local", domain: "demo-blog.example.com", php_version: "8.3", status: "active", ssl: false, disk_mb: 860 },
  { id: "web_3", server_id: "srv_local", domain: "demo-agency.example.com", php_version: "8.3", status: "suspended", ssl: true, disk_mb: 410 },
];
export const demoDatabases: DatabaseResource[] = [
  { id: "db_demo1", fields: { name: "demo_shop", username: "demo_shop_user", host: "localhost" }, created_at: new Date().toISOString() },
  { id: "db_demo2", fields: { name: "demo_blog", username: "demo_blog_user", host: "localhost" }, created_at: new Date().toISOString() },
];
export const demoBackups: BackupResource[] = [
  { id: "bk_demo1", fields: { domain: "demo-shop.example.com", target: "demo-shop.example.com", size_mb: 412, status: "completed" }, created_at: new Date().toISOString() },
  { id: "bk_demo2", fields: { domain: "demo-blog.example.com", target: "demo-blog.example.com", size_mb: 188, status: "completed" }, created_at: new Date().toISOString() },
];
export const demoMetrics: SystemMetrics = {
  hostname: "vps.demo.lirapanel.local", os: "Ubuntu 24.04 LTS",
  cpu_percent: 24, memory_percent: 46, disk_percent: 38,
  memory_total_mb: 8192, memory_used_mb: 3768, disk_total_gb: 160, disk_used_gb: 61,
  load1: 0.42, load5: 0.38, load15: 0.31, uptime_seconds: 864000, ip: "203.0.113.10",
};
export const demoServices: ServiceInfo[] = [
  { name: "nginx", label: "Nginx web server", status: "active" },
  { name: "php8.3-fpm", label: "PHP 8.3 FPM", status: "active" },
  { name: "mariadb", label: "MariaDB database", status: "active" },
  { name: "fail2ban", label: "Fail2ban", status: "active" },
];
export const demoCron: CronJob[] = [
  { id: "cron_demo1", schedule: "0 3 * * *", command: "/usr/local/bin/demo-backup.sh" },
];
/** Demo-mode marketplace catalog (mirrors the backend recipes; installs disabled in demo). */
export const demoCatalog: AppRecipe[] = [
  { id: "wordpress", name: "WordPress", category: "CMS", status: "ready", needs_database: true, description: "The world's most popular CMS. One-click with WP-CLI admin creation." },
  { id: "joomla", name: "Joomla", category: "CMS", status: "ready", needs_database: true, description: "Joomla CMS — files, database and configuration.php written for you." },
  { id: "drupal", name: "Drupal", category: "CMS", status: "ready", needs_database: true, description: "Drupal CMS — official tarball, MariaDB and settings.php database block." },
  { id: "ghost", name: "Ghost", category: "Blog", status: "ready", needs_database: false, description: "Ghost blog via Docker with an Nginx reverse proxy for the domain." },
  { id: "matomo", name: "Matomo", category: "Analytics", status: "ready", needs_database: true, description: "Privacy-friendly web analytics you host yourself." },
  { id: "nextcloud", name: "Nextcloud", category: "Files", status: "ready", needs_database: true, description: "Your own file cloud — official zip, MariaDB and config.php." },
  { id: "opencart", name: "OpenCart", category: "E-commerce", status: "ready", needs_database: true, description: "OpenCart store — release zip, MariaDB and config files created." },
  { id: "mediawiki", name: "MediaWiki", category: "Wiki", status: "ready", needs_database: true, description: "MediaWiki — official tarball and MariaDB, finish in the web installer." },
  { id: "prestashop", name: "PrestaShop", category: "E-commerce", status: "coming", needs_database: true, description: "Recipe coming — install manually via Files + Databases for now." },
  { id: "moodle", name: "Moodle", category: "Education", status: "coming", needs_database: true, description: "Recipe coming — install manually via Files + Databases for now." },
];
export const demoFiles: FileList = {
  path: "/",
  entries: [
    { name: "public_html", path: "public_html", is_dir: true, size: 0, modified_at: new Date().toISOString(), mode: 0o755 },
    { name: "wp-content", path: "wp-content", is_dir: true, size: 0, modified_at: new Date().toISOString(), mode: 0o755 },
    { name: "uploads", path: "uploads", is_dir: true, size: 0, modified_at: new Date().toISOString(), mode: 0o755 },
    { name: "index.php", path: "index.php", is_dir: false, size: 2048, modified_at: new Date().toISOString(), mode: 0o644 },
    { name: "wp-config.php", path: "wp-config.php", is_dir: false, size: 3120, modified_at: new Date().toISOString(), mode: 0o600 },
    { name: ".htaccess", path: ".htaccess", is_dir: false, size: 412, modified_at: new Date().toISOString(), mode: 0o644 },
    { name: "style.css", path: "style.css", is_dir: false, size: 18432, modified_at: new Date().toISOString(), mode: 0o644 },
    { name: "logo.png", path: "logo.png", is_dir: false, size: 96400, modified_at: new Date().toISOString(), mode: 0o644 },
    { name: "backup-2026.zip", path: "backup-2026.zip", is_dir: false, size: 5242880, modified_at: new Date().toISOString(), mode: 0o644 },
    { name: "README.txt", path: "README.txt", is_dir: false, size: 512, modified_at: new Date().toISOString(), mode: 0o644 },
  ],
};

/* ---------------- rc5 impersonation switch / return ----------------
 * Shared by AccountsPage ("Login as user"), the reseller dashboard and
 * the impersonation banner. The caller confirms first (audit-logged).
 * Demo mode simulates the switch by changing the demo role only — no
 * API call, and the banner still shows so the flow can be previewed. */
export async function impersonateAccount(
  target: { id: string; email: string; name: string; role: string },
  opts: { demo: boolean; actor?: ImpersonatorInfo | null },
): Promise<void> {
  if (opts.demo) {
    try {
      sessionStorage.setItem(ADMIN_TOKEN_KEY, DEMO_TOKEN);
      sessionStorage.setItem(IMPERSONATOR_KEY, JSON.stringify(
        opts.actor ?? { email: "admin@lirapanel.local", name: "Demo Admin" }));
    } catch { /* ignore */ }
    setDemoRole(target.role === "reseller" ? "reseller" : "customer");
    window.location.reload();
    return;
  }
  const res = await api.impersonate(target.id);
  const adminToken = getToken();
  try {
    if (adminToken) sessionStorage.setItem(ADMIN_TOKEN_KEY, adminToken);
    sessionStorage.setItem(IMPERSONATOR_KEY, JSON.stringify(res.data.impersonator));
  } catch { /* ignore */ }
  setToken(res.data.token);
  window.location.reload();
}

/** Stop impersonating and restore the parked admin token, then reload.
 * The stop call is best-effort: even if it fails we still restore the
 * admin session locally rather than trapping the admin as the user. */
export async function returnFromImpersonation(demo: boolean): Promise<void> {
  let adminToken: string | null = null;
  try { adminToken = sessionStorage.getItem(ADMIN_TOKEN_KEY); } catch { /* ignore */ }
  if (!demo) {
    try { await api.stopImpersonation(); } catch { /* restore anyway */ }
  } else {
    setDemoRole("super_admin");
  }
  clearImpersonationStorage();
  if (adminToken) setToken(adminToken);
  window.location.reload();
}

/* ---------------- rc5 demo dashboard (labelled demo data) ---------------- */
export const demoMe = (role: PanelRole): Account =>
  demoAccounts.find((a) => a.role === role) ?? demoAccounts[0];

export function demoUserDashboard(role: "customer" | "reseller"): UserDashboard {
  const user = demoMe(role);
  const plan = demoPlans.find((p) => p.id === user.plan_id) ?? null;
  const sites = role === "customer"
    ? demoWebsites.filter((w) => w.owner_id === user.id)
    : demoWebsites;
  const diskMb = sites.reduce((n, w) => n + (w.disk_mb ?? 0), 0);
  return {
    user,
    plan,
    usage: {
      disk_mb: diskMb, disk_limit_mb: plan?.disk_mb ?? 0,
      bandwidth_mb: null, bandwidth_reported: false,
      bandwidth_limit_mb: plan?.bandwidth_mb ?? 0,
      websites: sites.length, websites_limit: plan?.max_websites ?? 0,
      databases: role === "customer" ? 1 : 2, databases_limit: plan?.max_databases ?? 0,
      email_accounts: role === "customer" ? 2 : 6, email_limit: plan?.max_email ?? 0,
      ftp_accounts: 1, backups: role === "customer" ? 1 : 2,
      domains: sites.length, cron_jobs: 1,
    },
    websites: sites,
    invoices_due: [{
      id: "inv_demo1",
      fields: {
        number: "INV-DEMO-1001", description: `${plan?.name ?? "Hosting"} plan (demo)`,
        amount: role === "customer" ? 4.99 : 14.99, currency: "USD",
        due_date: new Date(Date.now() + 5 * 86400000).toISOString().slice(0, 10),
        status: "unpaid",
      },
      created_at: new Date().toISOString(),
    }],
    invoices_due_total: role === "customer" ? 4.99 : 14.99,
    currency: "USD",
    tickets_open: [{
      id: "tkt_demo1",
      fields: { subject: "How do I point my domain here? (demo)", status: "open", priority: "normal" },
      created_at: new Date().toISOString(),
    }],
    tickets_open_count: 1,
    announcements: [
      { id: "ann_demo1", fields: { title: "Demo announcement", body: "This is sample demo data — announcements from your host will appear here on a real install.", level: "info" }, created_at: new Date().toISOString() },
      { id: "ann_demo2", fields: { title: "Keep a backup before big changes", body: "Create a backup from Backups before updating WordPress or changing PHP versions.", level: "warning" }, created_at: new Date().toISOString() },
    ],
    customers: role === "reseller" ? [
      { id: "usr_customer", name: "Demo Customer", email: "customer@lirapanel.local", role: "customer", status: "active", plan_id: "plan_starter", plan_name: "Starter", websites_count: 1, databases_count: 1, email_accounts: 2, disk_mb: 1240 },
      { id: "usr_customer2", name: "Demo Shop Owner", email: "shop@lirapanel.local", role: "customer", status: "active", plan_id: "plan_growth", plan_name: "Growth", websites_count: 2, databases_count: 1, email_accounts: 4, disk_mb: 1270 },
      { id: "usr_customer3", name: "Demo Suspended", email: "suspended@lirapanel.local", role: "customer", status: "suspended", plan_id: "plan_starter", plan_name: "Starter", websites_count: 0, databases_count: 0, email_accounts: 0, disk_mb: 0 },
    ] : undefined,
    impersonation: { active: false },
  };
}
