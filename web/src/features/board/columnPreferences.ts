// Per-board, per-user column preferences for the board and list views.
// The stored shape is versioned and defensive: a corrupt or stale entry
// falls back to the board's own column order instead of breaking the board.

export const COLUMN_PREFERENCES_VERSION = 1;
const STORAGE_PREFIX = "kanbanos_board_column_prefs:";

export interface ColumnPreferenceState {
  version: typeof COLUMN_PREFERENCES_VERSION;
  /** Every known column key, including hidden ones, in display order. */
  order: string[];
  hidden: string[];
}

export interface ColumnPreferenceStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

export function columnPreferenceKey(boardId: string, identityId: string): string {
  return `${STORAGE_PREFIX}${boardId}:${identityId || "anonymous"}`;
}

export function defaultColumnPreferences(columnKeys: string[]): ColumnPreferenceState {
  return { version: COLUMN_PREFERENCES_VERSION, order: [...columnKeys], hidden: [] };
}

function uniqueKnown(values: unknown, known: Set<string>): string[] {
  if (!Array.isArray(values)) return [];
  const out: string[] = [];
  for (const value of values) {
    if (typeof value !== "string" || !known.has(value) || out.includes(value)) continue;
    out.push(value);
  }
  return out;
}

/** Keeps stored order/hidden keys that still exist and appends new columns. */
export function normalizeColumnPreferences(value: unknown, columnKeys: string[]): ColumnPreferenceState {
  const fallback = defaultColumnPreferences(columnKeys);
  if (!value || typeof value !== "object") return fallback;
  const raw = value as Record<string, unknown>;
  if (raw.version !== COLUMN_PREFERENCES_VERSION) return fallback;
  const known = new Set(columnKeys);
  const order = uniqueKnown(raw.order, known);
  for (const key of columnKeys) if (!order.includes(key)) order.push(key);
  return {
    version: COLUMN_PREFERENCES_VERSION,
    order,
    hidden: uniqueKnown(raw.hidden, known),
  };
}

export function readColumnPreferences(
  storage: ColumnPreferenceStorage | null,
  boardId: string,
  identityId: string,
  columnKeys: string[],
): ColumnPreferenceState {
  const fallback = defaultColumnPreferences(columnKeys);
  if (!storage || !boardId) return fallback;
  try {
    const raw = storage.getItem(columnPreferenceKey(boardId, identityId));
    if (!raw) return fallback;
    return normalizeColumnPreferences(JSON.parse(raw) as unknown, columnKeys);
  } catch {
    // Corrupt JSON, quota errors and private-mode storage all mean "defaults".
    return fallback;
  }
}

export function writeColumnPreferences(
  storage: ColumnPreferenceStorage | null,
  boardId: string,
  identityId: string,
  preferences: ColumnPreferenceState,
): void {
  if (!storage || !boardId) return;
  try {
    storage.setItem(columnPreferenceKey(boardId, identityId), JSON.stringify(preferences));
  } catch {
    // Preferences stay in memory for this session.
  }
}

export function clearColumnPreferences(
  storage: ColumnPreferenceStorage | null,
  boardId: string,
  identityId: string,
): void {
  if (!storage || !boardId) return;
  try {
    storage.removeItem(columnPreferenceKey(boardId, identityId));
  } catch {
    // Nothing to clear.
  }
}

/** Orders items by the preference order, dropping keys not in the board. */
export function orderItems<T>(items: T[], keyOf: (item: T) => string, preferences: ColumnPreferenceState): T[] {
  const byKey = new Map(items.map((item) => [keyOf(item), item]));
  const out: T[] = [];
  for (const key of preferences.order) {
    const item = byKey.get(key);
    if (item !== undefined) out.push(item);
  }
  return out;
}

/** Orders then removes hidden items. */
export function visibleItems<T>(items: T[], keyOf: (item: T) => string, preferences: ColumnPreferenceState): T[] {
  const hidden = new Set(preferences.hidden);
  return orderItems(items, keyOf, preferences).filter((item) => !hidden.has(keyOf(item)));
}

export function toggleColumn(preferences: ColumnPreferenceState, key: string): ColumnPreferenceState {
  if (!preferences.order.includes(key)) return preferences;
  const hidden = preferences.hidden.includes(key)
    ? preferences.hidden.filter((entry) => entry !== key)
    : [...preferences.hidden, key];
  return { ...preferences, hidden };
}

/** Moves a column one slot earlier (-1) or later (+1); edges are no-ops. */
export function moveColumn(
  preferences: ColumnPreferenceState,
  key: string,
  direction: -1 | 1,
): ColumnPreferenceState {
  const index = preferences.order.indexOf(key);
  const next = index + direction;
  if (index < 0 || next < 0 || next >= preferences.order.length) return preferences;
  const order = [...preferences.order];
  [order[index], order[next]] = [order[next], order[index]];
  return { ...preferences, order };
}

export function resetColumnPreferences(columnKeys: string[]): ColumnPreferenceState {
  return defaultColumnPreferences(columnKeys);
}
