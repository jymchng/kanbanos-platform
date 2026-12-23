// Theme preference: system / light / dark, persisted per browser.
// The resolved theme is applied as the `dark` class plus data-theme on <html>,
// which drives the CSS custom properties in index.css.

export type ThemePreference = "system" | "light" | "dark";
export type ResolvedTheme = "light" | "dark";

export const THEME_STORAGE_KEY = "kanbanos_theme";
export const THEME_EVENT = "kanbanos:theme";

const PREFERENCES: ThemePreference[] = ["system", "light", "dark"];

export function isThemePreference(value: unknown): value is ThemePreference {
  return typeof value === "string" && (PREFERENCES as string[]).includes(value);
}

/** Cycles the three-way preference: system -> light -> dark -> system. */
export function nextThemePreference(current: ThemePreference): ThemePreference {
  return current === "system" ? "light" : current === "light" ? "dark" : "system";
}

/** System follows the OS preference; light/dark override it. */
export function resolveTheme(preference: ThemePreference, systemPrefersDark: boolean): ResolvedTheme {
  if (preference === "system") return systemPrefersDark ? "dark" : "light";
  return preference;
}

export function readThemePreference(storage: Pick<Storage, "getItem">): ThemePreference {
  try {
    const raw = storage.getItem(THEME_STORAGE_KEY);
    return isThemePreference(raw) ? raw : "system";
  } catch {
    return "system";
  }
}

export function writeThemePreference(preference: ThemePreference, storage: Pick<Storage, "setItem">): void {
  try {
    storage.setItem(THEME_STORAGE_KEY, preference);
  } catch {
    // Storage unavailable: the theme still applies for this page.
  }
}

/** Applies a resolved theme to the root element (class + data attribute + UA scheme). */
export function applyTheme(theme: ResolvedTheme, root: HTMLElement): void {
  root.classList.toggle("dark", theme === "dark");
  root.dataset.theme = theme;
  root.style.colorScheme = theme;
}

export function systemPrefersDark(): boolean {
  return typeof window !== "undefined" && Boolean(window.matchMedia?.("(prefers-color-scheme: dark)")?.matches);
}

/**
 * Applies the stored preference immediately (call before rendering to avoid a
 * flash) and keeps it in sync with the OS setting and other tabs.
 */
export function initTheme(): () => void {
  const apply = () => applyTheme(resolveTheme(readThemePreference(window.localStorage), systemPrefersDark()), document.documentElement);
  apply();
  const media = window.matchMedia?.("(prefers-color-scheme: dark)");
  const onChange = () => apply();
  media?.addEventListener?.("change", onChange);
  window.addEventListener(THEME_EVENT, apply);
  window.addEventListener("storage", apply);
  return () => {
    media?.removeEventListener?.("change", onChange);
    window.removeEventListener(THEME_EVENT, apply);
    window.removeEventListener("storage", apply);
  };
}

/** Stores a preference, applies it and notifies every listener in this tab. */
export function setThemePreference(preference: ThemePreference): void {
  writeThemePreference(preference, window.localStorage);
  applyTheme(resolveTheme(preference, systemPrefersDark()), document.documentElement);
  window.dispatchEvent(new Event(THEME_EVENT));
}
