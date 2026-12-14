/**
 * Theme storage and application, shared by the inline anti-flash
 * script in app/layout.jsx and ThemeToggle. Light is the default (per
 * explicit user preference, overriding the dashboard's original
 * dark-mode-first direction from docs/FRONTEND_DESIGN.md §1) — "dark"
 * is opt-in and persisted once a user picks it.
 */

export const THEME_STORAGE_KEY = "veyra-theme";

/** Dispatched on window whenever applyTheme runs, so a component that
 * isn't an ancestor/descendant of ThemeToggle (e.g. JsonEditor, used
 * on pages with no direct relationship to AppShell's header) can still
 * react to a theme change without a shared React context — the
 * dashboard has no global state provider today, and a single global
 * event is simpler than introducing one just for this. */
export const THEME_CHANGE_EVENT = "veyra-theme-change";

/** Reads the stored theme ("light" or "dark"), or null if never set. */
export function getStoredTheme() {
  if (typeof window === "undefined") return null;
  const value = window.localStorage.getItem(THEME_STORAGE_KEY);
  return value === "dark" || value === "light" ? value : null;
}

/** Applies theme to <html> (the "dark" class Tailwind's dark-mode
 * selector and app/globals.css's :root.dark token overrides key off
 * of) and persists it. */
export function applyTheme(theme) {
  if (typeof document === "undefined") return;
  document.documentElement.classList.toggle("dark", theme === "dark");
  window.localStorage.setItem(THEME_STORAGE_KEY, theme);
  window.dispatchEvent(new CustomEvent(THEME_CHANGE_EVENT, { detail: theme }));
}

/** Current effective theme, read from the DOM rather than storage —
 * safe to call after mount, when the inline script (or a prior
 * applyTheme call) has already set the class. */
export function currentTheme() {
  if (typeof document === "undefined") return "light";
  return document.documentElement.classList.contains("dark") ? "dark" : "light";
}

/**
 * Source for the inline <script> in app/layout.jsx's <head>, which
 * must run synchronously before the page paints: reads the stored
 * preference and sets the "dark" class immediately, so a returning
 * dark-mode user never sees a flash of the light theme (and a
 * first-time visitor, with nothing stored, gets light — the default —
 * with no script needed at all, but running it anyway keeps exactly
 * one code path responsible for "what class does <html> start with").
 * Inlined as a plain string (not imported from this module at
 * runtime) because it has to execute as a blocking <script> tag
 * before React hydrates, not as part of the bundle.
 */
export const THEME_INIT_SCRIPT = `
(function () {
  try {
    var stored = window.localStorage.getItem(${JSON.stringify(THEME_STORAGE_KEY)});
    if (stored === "dark") {
      document.documentElement.classList.add("dark");
    }
  } catch (e) {}
})();
`;
