// Filter model for the review queue plus per-identity persistence. The board
// saved views API is board-scoped and has no review-queue view type, so these
// filter presets live in this browser, keyed by the signed-in identity.

import type { ReviewItem } from "./reviewHelpers";

export interface ReviewFilters {
  text: string;
  /** Empty string means "all states". */
  stateKey: string;
  /** Empty string means "all priorities". */
  priority: string;
  /** Quick filter: only items with a pending review request for me. */
  requestedFromMe: boolean;
}

export function emptyReviewFilters(): ReviewFilters {
  return { text: "", stateKey: "", priority: "", requestedFromMe: false };
}

export function countActiveReviewFilters(filters: ReviewFilters): number {
  return (
    (filters.text.trim() ? 1 : 0) +
    (filters.stateKey ? 1 : 0) +
    (filters.priority ? 1 : 0) +
    (filters.requestedFromMe ? 1 : 0)
  );
}

/** Defensive parser: presets survive shape drift between app versions. */
export function sanitizeReviewFilters(value: unknown): ReviewFilters {
  if (!value || typeof value !== "object") return emptyReviewFilters();
  const raw = value as Record<string, unknown>;
  return {
    text: typeof raw.text === "string" ? raw.text : "",
    stateKey: typeof raw.stateKey === "string" ? raw.stateKey : "",
    priority: typeof raw.priority === "string" ? raw.priority : "",
    requestedFromMe: raw.requestedFromMe === true,
  };
}

/** AND across filter groups; text matches title, number, state and priority. */
export function matchesReviewFilters(item: ReviewItem, filters: ReviewFilters): boolean {
  if (filters.requestedFromMe && !item.requestedFromMe) return false;
  if (filters.stateKey && item.stateKey !== filters.stateKey) return false;
  if (filters.priority && (item.priority ?? "") !== filters.priority) return false;
  const needle = filters.text.trim().toLowerCase();
  if (!needle) return true;
  const haystack = [
    item.title,
    String(item.number ?? ""),
    item.number !== undefined ? `#${item.number}` : "",
    item.stateKey,
    item.priority ?? "",
    item.boardName ?? "",
  ]
    .join(" ")
    .toLowerCase();
  return haystack.includes(needle);
}

export function filterReviewItems(items: ReviewItem[], filters: ReviewFilters): ReviewItem[] {
  return items.filter((item) => matchesReviewFilters(item, filters));
}

// ---------------------------------------------------------------------------
// Per-identity saved filters (localStorage)
// ---------------------------------------------------------------------------

export interface SavedReviewFilter {
  id: string;
  name: string;
  filters: ReviewFilters;
  created_at: string;
}

export interface ReviewFilterStore {
  version: 1;
  saved: SavedReviewFilter[];
  /** Last applied filters, restored on the next visit. */
  last?: ReviewFilters;
}

const STORAGE_PREFIX = "kanbanos_review_filters:";

export function reviewFilterStorageKey(identityId: string): string {
  return `${STORAGE_PREFIX}${identityId || "anonymous"}`;
}

function storageAvailable(): boolean {
  try {
    return typeof window !== "undefined" && !!window.localStorage;
  } catch {
    return false;
  }
}

export function emptyReviewFilterStore(): ReviewFilterStore {
  return { version: 1, saved: [] };
}

export function readReviewFilterStore(identityId: string): ReviewFilterStore {
  if (!storageAvailable()) return emptyReviewFilterStore();
  try {
    const raw = window.localStorage.getItem(reviewFilterStorageKey(identityId));
    if (!raw) return emptyReviewFilterStore();
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    const saved = Array.isArray(parsed.saved)
      ? parsed.saved
          .filter((entry): entry is Record<string, unknown> => !!entry && typeof entry === "object")
          .map((entry) => ({
            id: typeof entry.id === "string" ? entry.id : newSavedReviewFilterId(),
            name: typeof entry.name === "string" ? entry.name : "Untitled filter",
            filters: sanitizeReviewFilters(entry.filters),
            created_at: typeof entry.created_at === "string" ? entry.created_at : new Date().toISOString(),
          }))
      : [];
    return {
      version: 1,
      saved,
      last: parsed.last === undefined ? undefined : sanitizeReviewFilters(parsed.last),
    };
  } catch {
    return emptyReviewFilterStore();
  }
}

export function writeReviewFilterStore(identityId: string, store: ReviewFilterStore): void {
  if (!storageAvailable()) return;
  try {
    window.localStorage.setItem(reviewFilterStorageKey(identityId), JSON.stringify(store));
  } catch {
    // storage unavailable or full; filters last for this session only
  }
}

export function newSavedReviewFilterId(): string {
  return `rf_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 8)}`;
}
