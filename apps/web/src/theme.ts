// SPDX-License-Identifier: AGPL-3.0-only
// Theme preference.
//
// Product rule (rc2): the DEFAULT theme is day/light for everyone —
// including first load, logged-out login screen, and users whose OS or
// browser prefers dark. `prefers-color-scheme` is deliberately never read.
// Dark mode exists only when the user explicitly selects it with the panel
// toggle; that choice (and only that choice) is persisted in localStorage
// under "lirapanel-theme" and restored on later visits. Choosing light
// again persists "light", so the panel stays light until changed again.
// The matching no-flash inline script lives in index.html.

export const THEME_KEY = "lirapanel-theme";
export type ThemeChoice = "light" | "dark";

/** Initial dark state: true ONLY if the user previously chose dark. */
export function initialDark(): boolean {
  try {
    return localStorage.getItem(THEME_KEY) === "dark";
  } catch {
    return false; // storage unavailable -> light default
  }
}

/** Apply the theme class + native color-scheme to <html>. */
export function applyTheme(dark: boolean): void {
  document.documentElement.classList.toggle("dark", dark);
  document.documentElement.style.colorScheme = dark ? "dark" : "light";
}

/** Persist an explicit user choice. Never called for the default. */
export function persistTheme(dark: boolean): void {
  try {
    localStorage.setItem(THEME_KEY, dark ? "dark" : "light");
  } catch {
    /* private mode / storage full: theme still applies for this session */
  }
}
