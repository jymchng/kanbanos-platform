// Per-user history of viewed template diffs. Entries are capped, newest
// first, and pinned entries are never evicted. Corrupt storage falls back to
// an empty history instead of breaking the gallery.

export const TEMPLATE_DIFF_HISTORY_VERSION = 1;
export const MAX_TEMPLATE_DIFF_HISTORY = 10;
const STORAGE_PREFIX = "kanbanos_template_diff_history:";

export interface TemplateDiffHistoryEntry {
  /** Template id; one entry per template, re-viewing moves it to the front. */
  templateId: string;
  templateName: string;
  /** Template format version shown when it was recorded. */
  version: number;
  /** ISO timestamp of the last view. */
  timestamp: string;
  pinned: boolean;
}

export interface TemplateDiffHistoryDocument {
  version: typeof TEMPLATE_DIFF_HISTORY_VERSION;
  entries: TemplateDiffHistoryEntry[];
}

export interface TemplateDiffHistoryStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

export function templateDiffHistoryKey(identityId: string): string {
  return `${STORAGE_PREFIX}${identityId || "anonymous"}`;
}

export function emptyTemplateDiffHistory(): TemplateDiffHistoryDocument {
  return { version: TEMPLATE_DIFF_HISTORY_VERSION, entries: [] };
}

function isEntry(value: unknown): value is TemplateDiffHistoryEntry {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const raw = value as Record<string, unknown>;
  return (
    typeof raw.templateId === "string" &&
    raw.templateId !== "" &&
    typeof raw.templateName === "string" &&
    typeof raw.version === "number" &&
    Number.isFinite(raw.version) &&
    typeof raw.timestamp === "string" &&
    raw.timestamp !== "" &&
    !Number.isNaN(Date.parse(raw.timestamp)) &&
    typeof raw.pinned === "boolean"
  );
}

/** Drops invalid/duplicate entries, keeps order and applies the cap. */
export function normalizeTemplateDiffHistory(value: unknown, cap = MAX_TEMPLATE_DIFF_HISTORY): TemplateDiffHistoryDocument {
  if (!value || typeof value !== "object" || Array.isArray(value)) return emptyTemplateDiffHistory();
  const raw = value as Record<string, unknown>;
  if (raw.version !== TEMPLATE_DIFF_HISTORY_VERSION || !Array.isArray(raw.entries)) {
    return emptyTemplateDiffHistory();
  }
  const seen = new Set<string>();
  const entries: TemplateDiffHistoryEntry[] = [];
  for (const item of raw.entries) {
    if (!isEntry(item) || seen.has(item.templateId)) continue;
    seen.add(item.templateId);
    entries.push({ ...item });
  }
  return { version: TEMPLATE_DIFF_HISTORY_VERSION, entries: capHistory(entries, cap) };
}

/** Keeps the newest unpinned entries up to cap; pinned entries always stay. */
export function capHistory(entries: TemplateDiffHistoryEntry[], cap = MAX_TEMPLATE_DIFF_HISTORY): TemplateDiffHistoryEntry[] {
  if (cap < 0) return entries;
  let keptUnpinned = 0;
  const out: TemplateDiffHistoryEntry[] = [];
  for (const entry of entries) {
    if (!entry.pinned) {
      if (keptUnpinned >= cap) continue;
      keptUnpinned++;
    }
    out.push(entry);
  }
  return out;
}

/** Records a view at the front, replacing the previous entry for the template. */
export function recordTemplateDiff(
  history: TemplateDiffHistoryEntry[],
  input: { templateId: string; templateName: string; version: number },
  timestamp: string,
  cap = MAX_TEMPLATE_DIFF_HISTORY,
): TemplateDiffHistoryEntry[] {
  const previous = history.find((entry) => entry.templateId === input.templateId);
  const entry: TemplateDiffHistoryEntry = {
    ...input,
    timestamp,
    pinned: previous?.pinned ?? false,
  };
  return capHistory([entry, ...history.filter((item) => item.templateId !== input.templateId)], cap);
}

/** Pins/unpins one entry; a pin can push the list over the cap by design. */
export function toggleTemplateDiffPin(
  history: TemplateDiffHistoryEntry[],
  templateId: string,
  cap = MAX_TEMPLATE_DIFF_HISTORY,
): TemplateDiffHistoryEntry[] {
  return capHistory(
    history.map((entry) =>
      entry.templateId === templateId ? { ...entry, pinned: !entry.pinned } : entry,
    ),
    cap,
  );
}

/**
 * Reopens an entry: it becomes the newest item (keeping its pin) and is
 * returned so the caller can select the template. Unknown ids are a no-op.
 */
export function reopenTemplateDiff(
  history: TemplateDiffHistoryEntry[],
  templateId: string,
  timestamp: string,
): { entry: TemplateDiffHistoryEntry | null; history: TemplateDiffHistoryEntry[] } {
  const found = history.find((entry) => entry.templateId === templateId);
  if (!found) return { entry: null, history };
  const entry = { ...found, timestamp };
  return {
    entry,
    history: [entry, ...history.filter((item) => item.templateId !== templateId)],
  };
}

export interface TemplateDiffHistoryFilter {
  query: string;
  pinnedOnly: boolean;
}

/** Filters by template name or version ("2" or "v2") and pin state. */
export function filterTemplateDiffHistory(
  entries: TemplateDiffHistoryEntry[],
  filter: TemplateDiffHistoryFilter,
): TemplateDiffHistoryEntry[] {
  const needle = filter.query.trim().toLowerCase();
  return entries.filter((entry) => {
    if (filter.pinnedOnly && !entry.pinned) return false;
    if (!needle) return true;
    return (
      entry.templateName.toLowerCase().includes(needle) ||
      String(entry.version) === needle.replace(/^v/, "") ||
      `v${entry.version}`.includes(needle)
    );
  });
}

/** Adds/removes one id; selection is by id so reordering never loses it. */
export function toggleHistorySelection(selected: string[], templateId: string): string[] {
  return selected.includes(templateId)
    ? selected.filter((id) => id !== templateId)
    : [...selected, templateId];
}

/** Drops selected ids that no longer exist in the history. */
export function pruneHistorySelection(
  selected: string[],
  entries: TemplateDiffHistoryEntry[],
): string[] {
  const existing = new Set(entries.map((entry) => entry.templateId));
  const next = selected.filter((id) => existing.has(id));
  return next.length === selected.length ? selected : next;
}

/** Removes every selected entry (including pinned ones, after confirmation). */
export function clearSelectedHistory(
  entries: TemplateDiffHistoryEntry[],
  selected: string[],
): TemplateDiffHistoryEntry[] {
  const remove = new Set(selected);
  return entries.filter((entry) => !remove.has(entry.templateId));
}

export function readTemplateDiffHistory(
  storage: TemplateDiffHistoryStorage | null,
  identityId: string,
): TemplateDiffHistoryDocument {
  if (!storage) return emptyTemplateDiffHistory();
  try {
    const raw = storage.getItem(templateDiffHistoryKey(identityId));
    if (!raw) return emptyTemplateDiffHistory();
    return normalizeTemplateDiffHistory(JSON.parse(raw) as unknown);
  } catch {
    return emptyTemplateDiffHistory();
  }
}

export function writeTemplateDiffHistory(
  storage: TemplateDiffHistoryStorage | null,
  identityId: string,
  history: TemplateDiffHistoryEntry[],
): void {
  if (!storage) return;
  try {
    storage.setItem(
      templateDiffHistoryKey(identityId),
      JSON.stringify({ version: TEMPLATE_DIFF_HISTORY_VERSION, entries: history }),
    );
  } catch {
    // History stays in memory for this session.
  }
}

export function clearTemplateDiffHistory(
  storage: TemplateDiffHistoryStorage | null,
  identityId: string,
): void {
  if (!storage) return;
  try {
    storage.removeItem(templateDiffHistoryKey(identityId));
  } catch {
    // Nothing to clear.
  }
}
