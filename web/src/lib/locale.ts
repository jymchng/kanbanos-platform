/**
 * The tenant's formatting locale (tenant `config.locale`).
 *
 * The value is loaded at login and refreshed once per shell load, and cached in
 * localStorage so the first paint already uses it. `null` means "not
 * configured or not usable": formatters then follow the browser's locale.
 *
 * Display code does not read this module; it calls the helpers in `format.ts`.
 */
import { useSyncExternalStore } from "react";

const STORAGE_KEY = "kanbanos_locale";

/**
 * Canonical BCP 47 tag, or null when the value is missing, malformed
 * ("en_US", "not a locale") or unknown to this browser ("xx").
 */
export function normalizeLocale(value: unknown): string | null {
  if (typeof value !== "string" || !value.trim()) return null;
  try {
    return Intl.DateTimeFormat.supportedLocalesOf(value.trim())[0] ?? null;
  } catch {
    return null; // RangeError: structurally invalid tag
  }
}

function readStored(): string | null {
  try {
    return normalizeLocale(window.localStorage.getItem(STORAGE_KEY));
  } catch {
    return null;
  }
}

let current: string | null = readStored();
let writes = 0;
const listeners = new Set<() => void>();

/** The active locale, or null to follow the browser. */
export function getLocale(): string | null {
  return current;
}

/** Counts setLocale calls, so a slow read can tell that it is out of date. */
export function getLocaleWrites(): number {
  return writes;
}

/** Applies a configured locale everywhere; returns whether the locale changed. */
export function setLocale(value: unknown): boolean {
  const next = normalizeLocale(value);
  writes += 1;
  try {
    if (next) window.localStorage.setItem(STORAGE_KEY, next);
    else window.localStorage.removeItem(STORAGE_KEY);
  } catch {
    // storage unavailable: the locale still applies until the next reload
  }
  if (next === current) return false;
  current = next;
  for (const listener of listeners) listener();
  return true;
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** Re-renders the calling component when the locale changes. */
export function useLocale(): string | null {
  return useSyncExternalStore(subscribe, getLocale);
}
