// SPDX-License-Identifier: AGPL-3.0-only
// Single source of truth for product branding AND the panel version
// shown in the UI (sidebar, footer, login, Versions & Updates).
// "LiraPanel" is the final product name (renamed from the VeloPanel working name in rc2).
// To rename: set VITE_APP_NAME (and optionally VITE_APP_TAGLINE) at build
// time, or change the defaults here. See README "Renaming" for the full
// procedure (docs, module paths, domains).
//
// Version rule (v1.2.4): every version label in the panel comes from
// here or from the API's panel_version (GET /api/v1/branding and
// GET /api/v1/system/versions, both backed by the API `version`
// constant). Never hard-code a version string in a page — use
// brand.version / normalizePanelVersion() so the sidebar, footer,
// login and Versions page can never disagree again.
export const brand = {
  name: import.meta.env.VITE_APP_NAME ?? "LiraPanel",
  tagline:
    import.meta.env.VITE_APP_TAGLINE ??
    "The Open-Source Hosting & Infrastructure Platform",
  // rc26 (Salman): beside/under the logo it reads "LiraPanel" with
  // "Web Control" underneath — no "Community edition" in logo, sidebar
  // or login branding. Edition stays available for Settings/About.
  subtitle: "Web Control",
  edition: "Community",
  version: "1.2.8",
  milestone: "Stable release",
};

/** Accept an API-reported panel version ("1.2.8", "v1.2.8") only when
 *  it is a plain x.y.z release; anything else (missing, "not
 *  reported", a dev build string) falls back to brand.version so the
 *  UI always shows one consistent version. */
let runtimePanelVersion = brand.version;
export function normalizePanelVersion(raw: unknown): string {
  const s = typeof raw === "string" ? raw.trim().replace(/^v/i, "") : "";
  /* Fall back to the API-reported runtime version (not the build-time
   * constant) so a page whose endpoint omits panel_version cannot
   * disagree with the sidebar/footer on an older/newer API. */
  return /^\d+\.\d+\.\d+$/.test(s) ? s : runtimePanelVersion;
}

/* The API-reported panel version, once branding has loaded. Pages that
 * render a version label outside App's panelVersion state (Servers,
 * Platform & Security header) must read this — never brand.version
 * directly — or an older/newer API would show two versions at once. */
export function setRuntimePanelVersion(raw: unknown): string {
  runtimePanelVersion = normalizePanelVersion(raw);
  return runtimePanelVersion;
}
export function currentPanelVersion(): string {
  return runtimePanelVersion;
}
