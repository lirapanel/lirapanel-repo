// SPDX-License-Identifier: AGPL-3.0-only
// Single source of truth for product branding.
// "LiraPanel" is the final product name (renamed from the VeloPanel working name in rc2).
// To rename: set VITE_APP_NAME (and optionally VITE_APP_TAGLINE) at build
// time, or change the defaults here. See README "Renaming" for the full
// procedure (docs, module paths, domains).
export const brand = {
  name: import.meta.env.VITE_APP_NAME ?? "LiraPanel",
  tagline:
    import.meta.env.VITE_APP_TAGLINE ??
    "The Open-Source Hosting & Infrastructure Platform",
  // rc26 (the project owner): beside/under the logo it reads "LiraPanel" with
  // "Web Control" underneath — no "Community edition" in logo, sidebar
  // or login branding. Edition stays available for Settings/About.
  subtitle: "Web Control",
  edition: "Community",
  version: "1.0.0",
  milestone: "Release Candidate 27 — VPS Test",
};
