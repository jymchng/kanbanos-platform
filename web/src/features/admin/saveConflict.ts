const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** The latest record with the fields edited in `mine` (compared to `base`) put on top. */
export function mergeEdits<T extends object>(base: T, mine: T, latest: T): T {
  const merged = { ...latest };
  for (const key of Object.keys(mine) as (keyof T)[]) {
    if (!same(mine[key], base[key])) merged[key] = mine[key];
  }
  return merged;
}

/** A record as display texts by field label. */
export type FieldTexts = Record<string, string>;

export interface ConflictRow {
  field: string;
  /** When the form was opened. */
  before: string;
  /** Stored now. */
  now: string;
  /** After saving again. */
  after: string;
}

/** The fields someone else changed since the form was opened. */
export function conflictRows(before: FieldTexts, now: FieldTexts, after: FieldTexts): ConflictRow[] {
  return [...new Set([...Object.keys(before), ...Object.keys(now)])]
    .filter((field) => (before[field] ?? "") !== (now[field] ?? ""))
    .map((field) => ({
      field,
      before: before[field] ?? "",
      now: now[field] ?? "",
      after: after[field] ?? "",
    }));
}
