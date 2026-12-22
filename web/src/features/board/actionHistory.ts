// Reversible board actions shown in the small history panel. Entries are
// capped, expire after a while and are dropped when the board changes.

export const ACTION_HISTORY_LIMIT = 20;
export const ACTION_HISTORY_TTL_MS = 5 * 60_000;

export interface HistoryCardRef {
  id: string;
  number: number;
  title?: string;
}

export interface ActionHistoryEntry {
  id: string;
  kind: "bulk" | "inline";
  label: string;
  at: number;
  expiresAt: number;
  conflicts: number;
  /** Cards the action touched; opening one does not depend on it being mounted. */
  cards: HistoryCardRef[];
}

let nextHistoryId = 0;

export function makeHistoryEntry(
  kind: ActionHistoryEntry["kind"],
  label: string,
  cards: HistoryCardRef[] = [],
  now: number = Date.now(),
): ActionHistoryEntry {
  nextHistoryId += 1;
  return {
    id: `${kind}-${now}-${nextHistoryId}`,
    kind,
    label,
    at: now,
    expiresAt: now + ACTION_HISTORY_TTL_MS,
    conflicts: 0,
    cards,
  };
}

export type HistoryKindFilter = "all" | ActionHistoryEntry["kind"];
export type HistoryConflictFilter = "all" | "with" | "without";

export interface HistoryFilters {
  kind: HistoryKindFilter;
  conflicts: HistoryConflictFilter;
  text: string;
}

export function emptyHistoryFilters(): HistoryFilters {
  return { kind: "all", conflicts: "all", text: "" };
}

/** Combines kind, conflict and free-text filters (AND across the three). */
export function filterActionHistory(
  entries: ActionHistoryEntry[],
  filters: HistoryFilters,
): ActionHistoryEntry[] {
  const text = filters.text.trim().toLowerCase();
  return entries.filter((entry) => {
    if (filters.kind !== "all" && entry.kind !== filters.kind) return false;
    if (filters.conflicts === "with" && entry.conflicts === 0) return false;
    if (filters.conflicts === "without" && entry.conflicts > 0) return false;
    if (!text) return true;
    const haystack = [
      entry.label,
      entry.kind,
      ...entry.cards.flatMap((card) => [card.title ?? "", String(card.number), card.id]),
    ]
      .join(" ")
      .toLowerCase();
    return haystack.includes(text);
  });
}

/** Adds an entry at the front, deduping by id, then keeps the newest `limit`. */
export function pushActionHistory(
  entries: ActionHistoryEntry[],
  entry: ActionHistoryEntry,
  limit: number = ACTION_HISTORY_LIMIT,
): ActionHistoryEntry[] {
  return [entry, ...entries.filter((item) => item.id !== entry.id)].slice(0, limit);
}

/** Drops entries whose window has passed. */
export function pruneActionHistory(
  entries: ActionHistoryEntry[],
  now: number = Date.now(),
): ActionHistoryEntry[] {
  return entries.filter((entry) => entry.expiresAt > now);
}

/** Earliest expiry still pending, for scheduling one timer. */
export function nextHistoryExpiry(entries: ActionHistoryEntry[]): number | null {
  if (entries.length === 0) return null;
  return Math.min(...entries.map((entry) => entry.expiresAt));
}

/** Records conflicts on the newest entry of a kind after an undo/redo. */
export function recordHistoryConflicts(
  entries: ActionHistoryEntry[],
  kind: ActionHistoryEntry["kind"],
  conflicts: number,
): ActionHistoryEntry[] {
  const index = entries.findIndex((entry) => entry.kind === kind);
  if (index === -1) return entries;
  return entries.map((entry, position) => (position === index ? { ...entry, conflicts } : entry));
}
