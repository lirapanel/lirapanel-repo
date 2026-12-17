// SPDX-License-Identifier: AGPL-3.0-only
// rc23: Install Command builder (Platform / Settings). the project owner picks
// the features to install or not with checkboxes and gets one
// copy-paste install command. Fail2ban + ClamAV are ON by default.
// Every checkbox maps to installer flags --with-<id> /
// --without-<id> (backend catalog: GET /api/v1/platform/install-command;
// the local list below mirrors it so the builder also works offline).
// Light/day theme is the default; dark only on user choice.
import { useMemo, useState } from "react";
import { StockIcon } from "./stock-icons";
import { Badge, btnAccent, btnGhost, card, noteCls } from "./ui";

export interface InstallFeature {
  id: string; label: string; description: string; def: boolean; group: string;
}

export const INSTALL_FEATURES: InstallFeature[] = [
  { id: "nginx", label: "Nginx web server (required)", description: "Panel UI + websites — installer REFUSES --without-nginx (no usable panel without it)", def: true, group: "Core" },
  { id: "mariadb", label: "MariaDB database", description: "Website databases (alias --with-mysql)", def: true, group: "Core" },
  { id: "php", label: "PHP-FPM (base)", description: "Default PHP for websites/webmail/phpMyAdmin; off also skips phpMyAdmin + WP-CLI", def: true, group: "Core" },
  { id: "ssl", label: "SSL (Certbot)", description: "Let's Encrypt certificates; off = self-signed panel cert only", def: true, group: "Core" },
  { id: "phpmyadmin", label: "phpMyAdmin", description: "Database manager at /phpmyadmin (Debian/Ubuntu; not auto-installed on EL/Debian 11)", def: true, group: "Core" },
  { id: "filemanager", label: "File Manager", description: "Built-in panel file manager; off = API refuses its endpoints", def: true, group: "Core" },
  { id: "backups", label: "Backups", description: "Built-in panel backups + schedules; off = API refuses, existing files kept", def: true, group: "Core" },
  { id: "email", label: "Email server", description: "Postfix + Dovecot (IMAP/POP3) + OpenDKIM", def: true, group: "Core" },
  { id: "dns", label: "DNS server (BIND9)", description: "Authoritative DNS, 53/tcp+udp", def: true, group: "Core" },
  { id: "ftp", label: "FTP server", description: "vsftpd FTP accounts", def: true, group: "Core" },
  { id: "webmail", label: "WebMail", description: "Browser webmail at /webmail", def: false, group: "Core" },
  { id: "docker", label: "Docker", description: "Docker + Compose for one-click apps and stacks", def: false, group: "Apps" },
  { id: "node", label: "Node.js", description: "Node.js + npm for Node apps", def: false, group: "Apps" },
  { id: "python", label: "Python", description: "python3-venv + pip for Python apps", def: true, group: "Apps" },
  { id: "redis", label: "Redis", description: "Redis cache/queue server (127.0.0.1 only)", def: false, group: "Apps" },
  { id: "rclone", label: "rclone", description: "S3 backup uploads", def: false, group: "Apps" },
  { id: "ruby", label: "Ruby", description: "Ruby + bundler for Ruby apps", def: false, group: "Apps" },
  { id: "golang", label: "Go", description: "Go toolchain for Go apps", def: false, group: "Apps" },
  { id: "bun", label: "Bun (manual)", description: "Records the choice + prints manual install steps", def: false, group: "Apps" },
  { id: "fail2ban", label: "Fail2ban", description: "Bans IPs after repeated failed logins (SSH + panel)", def: true, group: "Security" },
  { id: "clamav", label: "ClamAV antivirus", description: "Malware scans; daemon uses ~1 GB RAM for signatures", def: true, group: "Security" },
  { id: "rspamd", label: "Rspamd", description: "Spam filtering (milter wiring is a manual tested step)", def: false, group: "Security" },
  { id: "modsecurity", label: "ModSecurity WAF", description: "Nginx ModSecurity + OWASP CRS (DetectionOnly first)", def: false, group: "Security" },
  { id: "php84", label: "PHP 8.4", description: "Extra PHP version (OS repo: ondrej PPA Ubuntu / sury Debian / Remi EL)", def: false, group: "PHP & web" },
  { id: "php83", label: "PHP 8.3", description: "Extra PHP version (distro or OS repo)", def: false, group: "PHP & web" },
  { id: "php82", label: "PHP 8.2", description: "Extra PHP version (OS repo: ondrej PPA Ubuntu / sury Debian / Remi EL)", def: false, group: "PHP & web" },
  { id: "apache", label: "Apache (stopped)", description: "Installed stopped with a template; nginx stays on 80", def: false, group: "PHP & web" },
  { id: "openlitespeed", label: "OpenLiteSpeed (manual)", description: "Records the choice + prints manual install steps", def: false, group: "PHP & web" },
  { id: "postgres", label: "PostgreSQL store", description: "PostgreSQL JSONB state store instead of the JSON file", def: false, group: "Platform" },
  { id: "mtls", label: "mTLS agents", description: "Mutual-TLS listener for remote agents (:8443)", def: false, group: "Platform" },
];

export function buildInstallCommand(selected: Record<string, boolean>): string {
  const parts = ["curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s --"];
  for (const f of INSTALL_FEATURES) {
    parts.push(`${selected[f.id] ? "--with-" : "--without-"}${f.id}`);
  }
  return parts.join(" ");
}

const GROUP_ICONS: Record<string, string> = {
  Core: "server-stack", Apps: "docker", Security: "shield",
  "PHP & web": "php", Platform: "network-nodes",
};

export const INSTALL_OSES = [
  { id: "ubuntu-24.04", label: "Ubuntu 24.04 — proven", note: "Live-proven path. apt + ufw." },
  { id: "ubuntu-22.04", label: "Ubuntu 22.04", note: "Code-supported, VM validation pending. apt + ufw." },
  { id: "ubuntu-26.04", label: "Ubuntu 26.04 — future", note: "Future/best-effort until released and tested." },
  { id: "debian-13", label: "Debian 13", note: "Code-supported, VM validation pending. apt + ufw, sury for extra PHP." },
  { id: "debian-12", label: "Debian 12", note: "Code-supported, VM validation pending. apt + ufw, sury for extra PHP." },
  { id: "debian-11", label: "Debian 11", note: "Code-supported; default PHP 8.2 from sury, phpMyAdmin skipped." },
  { id: "almalinux-9", label: "AlmaLinux 9", note: "Code-supported, VM validation pending. dnf + firewalld, EPEL + Remi PHP, SELinux configured." },
  { id: "almalinux-8", label: "AlmaLinux 8", note: "Code-supported, VM validation pending. dnf + firewalld, EPEL + Remi PHP." },
  { id: "centos-stream-9", label: "CentOS Stream 9", note: "Code-supported, VM validation pending. dnf + firewalld, EPEL + Remi PHP." },
  { id: "centos-8", label: "CentOS 8 — end-of-life", note: "EOL: vault repos, no security updates. Plan a move to AlmaLinux 9 / Stream 9." },
];

export function InstallCommandBuilder() {
  const [selected, setSelected] = useState<Record<string, boolean>>(() =>
    Object.fromEntries(INSTALL_FEATURES.map((f) => [f.id, f.def])));
  const [dryRun, setDryRun] = useState(true);
  const [os, setOs] = useState(INSTALL_OSES[0].id);
  const [copied, setCopied] = useState(false);
  const command = useMemo(
    () => buildInstallCommand(selected) + (dryRun ? " --dry-run" : ""),
    [selected, dryRun]);
  const enabled = INSTALL_FEATURES.filter((f) => selected[f.id]).length;
  const groups = [...new Set(INSTALL_FEATURES.map((f) => f.group))];

  async function copy() {
    try {
      await navigator.clipboard.writeText(command);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  }

  return (
    <div className="space-y-4">
      <section className={`${card} p-5`}>
        <div className="flex flex-wrap items-start gap-3">
          <StockIcon slug="terminal" size={40} />
          <div className="min-w-0 flex-1">
            <h3 className="text-[15px] font-extrabold tracking-tight">Install command builder</h3>
            <p className={noteCls}>
              Tick what this server should install, untick what it should not — the command below
              updates live with explicit <span className="font-mono">--with-…</span> /{" "}
              <span className="font-mono">--without-…</span> flags for every feature.{" "}
              <b>Core features (nginx, MariaDB, PHP, SSL, phpMyAdmin, File Manager,
              Backups), Fail2ban and ClamAV are ON by default.</b> Nginx is required —
              unticking it emits <span className="font-mono">--without-nginx</span>, which the
              installer refuses with a clear error instead of half-installing. Run it on a fresh VPS
              (or an existing LiraPanel server to upgrade — data is preserved on upgrade);
              it downloads the installer from lirapanel.com/release, no extracted folder needed.
            </p>
          </div>
          <Badge tone="teal">{enabled}/{INSTALL_FEATURES.length} features on</Badge>
        </div>
        <div className="mt-4 flex flex-wrap items-center gap-2">
          <label className="flex items-center gap-2 text-[13px] font-semibold">
            Server OS
            <select className="rounded-lg bg-sand-50 px-2.5 py-1.5 text-[13px] font-semibold ring-1 ring-slate-900/10 dark:bg-white/[.04] dark:ring-white/15"
              value={os} onChange={(e) => setOs(e.target.value)}>
              {INSTALL_OSES.map((o) => <option key={o.id} value={o.id}>{o.label}</option>)}
            </select>
          </label>
          <span className={noteCls}>
            {INSTALL_OSES.find((o) => o.id === os)?.note} The command is the same on every
            supported OS — the installer detects the OS and maps packages, services,
            repos and firewall itself. Preview with <span className="font-mono">curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --os-info</span> or add <span className="font-mono">--dry-run</span>.
          </span>
        </div>
        <div className="mt-4 flex flex-wrap gap-2">
          <button type="button" className={btnGhost} onClick={() =>
            setSelected(Object.fromEntries(INSTALL_FEATURES.map((f) => [f.id, f.def])))}>
            Reset to defaults
          </button>
          <button type="button" className={btnGhost} onClick={() =>
            setSelected(Object.fromEntries(INSTALL_FEATURES.map((f) => [f.id, true])))}>
            Select all
          </button>
          <button type="button" className={btnGhost} onClick={() =>
            setSelected(Object.fromEntries(INSTALL_FEATURES.map((f) => [f.id, false])))}>
            Select none
          </button>
          <label className="ml-auto flex cursor-pointer items-center gap-2 text-[13px] font-semibold">
            <input type="checkbox" className="h-4 w-4" checked={dryRun}
              onChange={(e) => setDryRun(e.target.checked)} />
            Preview first (<span className="font-mono">--dry-run</span>, changes nothing)
          </label>
        </div>
      </section>

      {groups.map((group) => (
        <section key={group} className={`${card} overflow-hidden`}>
          <div className="flex items-center gap-2.5 border-b border-slate-900/[.06] px-5 py-3.5 dark:border-white/10">
            <StockIcon slug={GROUP_ICONS[group] || "gear"} size={26} />
            <h4 className="text-[14px] font-extrabold tracking-tight">{group}</h4>
          </div>
          <div className="grid gap-2 p-4 sm:grid-cols-2 xl:grid-cols-3">
            {INSTALL_FEATURES.filter((f) => f.group === group).map((f) => (
              <label key={f.id}
                className={`flex cursor-pointer items-start gap-3 rounded-xl p-3.5 ring-1 transition ${
                  selected[f.id]
                    ? "bg-mint-500/[.07] ring-mint-500/40"
                    : "bg-sand-50 ring-slate-900/[.05] hover:ring-slate-900/15 dark:bg-white/[.03] dark:ring-white/10"}`}>
                <input type="checkbox" className="mt-0.5 h-4 w-4 shrink-0"
                  checked={!!selected[f.id]}
                  onChange={(e) => setSelected({ ...selected, [f.id]: e.target.checked })} />
                <span className="min-w-0">
                  <span className="flex flex-wrap items-center gap-1.5 text-[13.5px] font-extrabold">
                    {f.label}
                    {f.def && <Badge tone="green">default on</Badge>}
                  </span>
                  <span className={`mt-0.5 block ${noteCls}`}>{f.description}</span>
                  <span className="mt-1 block font-mono text-[11.5px] text-slate-500 dark:text-slate-400">
                    {selected[f.id] ? `--with-${f.id}` : `--without-${f.id}`}
                  </span>
                </span>
              </label>
            ))}
          </div>
        </section>
      ))}

      <section className={`${card} p-5`}>
        <div className="flex flex-wrap items-center gap-3">
          <h4 className="flex-1 text-[14px] font-extrabold tracking-tight">Your install command</h4>
          <button type="button" className={btnAccent} onClick={() => void copy()}>
            {copied ? "✓ Copied" : "Copy command"}
          </button>
        </div>
        <pre className="mt-3 overflow-x-auto whitespace-pre-wrap break-all rounded-xl bg-slate-900 p-4 font-mono text-[12.5px] leading-relaxed text-slate-100 dark:bg-black/50">{command}</pre>
        <p className={`mt-3 ${noteCls}`}>
          Steps: 1) SSH into a fresh VPS as root, 2) paste the command
          {dryRun ? " (preview — remove --dry-run for the real install)" : ""}, 3) answer the
          panel-hostname prompt (or append <span className="font-mono">--hostname=panel.yourdomain.com</span>).
          ClamAV note: the daemon uses roughly 1 GB RAM for signatures; on a small VPS untick it.
          Extra PHP uses the OS-correct repo (ondrej PPA on Ubuntu, sury on Debian, Remi on
          Alma/CentOS) — a third-party trust decision where the distro lacks that version.
          Only Ubuntu 24.04 is live-proven; other OSes need a test-VM install first.
        </p>
      </section>
    </div>
  );
}
