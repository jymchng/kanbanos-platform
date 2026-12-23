import { useMemo, useSyncExternalStore } from "react";

export interface PrefetchSettings {
  /** When false, intent prefetching is a no-op everywhere. */
  enabled: boolean;
  /** Maximum number of prefetched queries kept in the cache. */
  budget: number;
  /** Opt-in warmup of likely next queries while the browser is idle. */
  idleWarmup: boolean;
}

export const PREFETCH_BUDGET_MIN = 1;
export const PREFETCH_BUDGET_MAX = 100;
export const DEFAULT_PREFETCH_SETTINGS: PrefetchSettings = { enabled: true, budget: 20, idleWarmup: false };

const STORAGE_KEY = "kanbanos.prefetch.settings";
const CHANGE_EVENT = "kanbanos:prefetch-settings";

function storage(): Storage | null {
  try {
    return typeof window === "undefined" ? null : window.localStorage;
  } catch {
    return null;
  }
}

export function clampPrefetchBudget(value: number): number {
  if (!Number.isFinite(value)) return DEFAULT_PREFETCH_SETTINGS.budget;
  return Math.min(PREFETCH_BUDGET_MAX, Math.max(PREFETCH_BUDGET_MIN, Math.round(value)));
}

function parsePrefetchSettings(raw: string | null): PrefetchSettings {
  if (!raw) return DEFAULT_PREFETCH_SETTINGS;
  try {
    const parsed = JSON.parse(raw) as Partial<PrefetchSettings>;
    return {
      enabled: parsed.enabled !== false,
      budget: clampPrefetchBudget(parsed.budget ?? DEFAULT_PREFETCH_SETTINGS.budget),
      idleWarmup: parsed.idleWarmup === true,
    };
  } catch {
    return DEFAULT_PREFETCH_SETTINGS;
  }
}

// Reads happen on every prefetch intent; cache the parse keyed by the raw
// stored string so a changed value (this tab or another) is still picked up.
let cachedRaw: string | null | undefined;
let cachedSettings: PrefetchSettings = DEFAULT_PREFETCH_SETTINGS;

/** Reads the current user settings, falling back to defaults. */
export function readPrefetchSettings(): PrefetchSettings {
  const raw = storage()?.getItem(STORAGE_KEY) ?? null;
  if (raw === cachedRaw) return cachedSettings;
  cachedRaw = raw;
  cachedSettings = parsePrefetchSettings(raw);
  return cachedSettings;
}

export function writePrefetchSettings(next: Partial<PrefetchSettings>): PrefetchSettings {
  const current = readPrefetchSettings();
  const merged: PrefetchSettings = {
    ...current,
    ...next,
    budget: clampPrefetchBudget(next.budget ?? current.budget),
  };
  const serialized = JSON.stringify(merged);
  storage()?.setItem(STORAGE_KEY, serialized);
  cachedRaw = serialized;
  cachedSettings = merged;
  window.dispatchEvent(new Event(CHANGE_EVENT));
  return merged;
}

export function subscribePrefetchSettings(listener: () => void): () => void {
  window.addEventListener(CHANGE_EVENT, listener);
  window.addEventListener("storage", listener);
  return () => {
    window.removeEventListener(CHANGE_EVENT, listener);
    window.removeEventListener("storage", listener);
  };
}

/** React binding for the persisted prefetch settings. */
export function usePrefetchSettings(): PrefetchSettings {
  const raw = useSyncExternalStore(
    subscribePrefetchSettings,
    () => storage()?.getItem(STORAGE_KEY) ?? "",
    () => "",
  );
  // Same stored value => same object, so consumers can use it in dependency
  // arrays and memo comparisons.
  return useMemo(() => parsePrefetchSettings(raw), [raw]);
}
