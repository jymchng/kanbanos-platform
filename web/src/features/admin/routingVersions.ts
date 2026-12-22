/**
 * Named version history for automation alert-routing rules.
 *
 * Versions live in localStorage, scoped by tenant and ruleset, and are capped
 * so a long editing session cannot grow without bound. Restoring is atomic:
 * if applying the version fails, both the rules and the stored history are
 * rolled back.
 */

export interface RoutingRule {
  enabled?: boolean;
  priorities?: string[];
  type_keys?: string[];
  assignee_ids?: string[];
  board_id?: string;
  recipients?: string[];
  [key: string]: unknown;
}

// Shared with the routing import/export panel: the stored model is a superset
// where these three fields are optional metadata. Both readers validate
// entries, so neither feature silently misparses the other's data.
export interface RoutingVersion {
  id: string;
  name: string;
  rules: RoutingRule[];
  createdAt: string;
  pinned?: boolean;
  labels?: string[];
  note?: string;
}

export const MAX_ROUTING_VERSIONS = 10;
const STORAGE_PREFIX = "kanbanos.routing.versions";

export function routingVersionKey(tenantId: string, rulesetKey: string): string {
  return `${STORAGE_PREFIX}.${tenantId}.${rulesetKey}`;
}

function storage(): Storage | null {
  try {
    return typeof window === "undefined" ? null : window.localStorage;
  } catch {
    return null;
  }
}

function clone<T>(value: T): T {
  return typeof structuredClone === "function"
    ? structuredClone(value)
    : (JSON.parse(JSON.stringify(value)) as T);
}

/** Deep copy so editing a clone can never mutate the source ruleset. */
export function cloneRoutingRules(rules: RoutingRule[]): RoutingRule[] {
  return clone(rules);
}

function isRoutingVersion(value: unknown): value is RoutingVersion {
  if (!value || typeof value !== "object") return false;
  const entry = value as Partial<RoutingVersion>;
  return (
    typeof entry.id === "string" &&
    typeof entry.name === "string" &&
    Array.isArray(entry.rules) &&
    typeof entry.createdAt === "string"
  );
}

export function readRoutingVersions(tenantId: string, rulesetKey: string): RoutingVersion[] {
  const raw = storage()?.getItem(routingVersionKey(tenantId, rulesetKey));
  if (!raw) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter(isRoutingVersion) : [];
  } catch {
    return [];
  }
}

/** Pin-aware cap: pinned versions are kept, unpinned ones fill the rest. */
export function capRoutingVersions(
  versions: RoutingVersion[],
  max: number = MAX_ROUTING_VERSIONS,
): RoutingVersion[] {
  const pinned = versions.filter((version) => version.pinned);
  const unpinned = versions.filter((version) => !version.pinned);
  return [...pinned, ...unpinned.slice(0, Math.max(0, max - pinned.length))];
}

export function writeRoutingVersions(
  tenantId: string,
  rulesetKey: string,
  versions: RoutingVersion[],
): void {
  storage()?.setItem(
    routingVersionKey(tenantId, rulesetKey),
    JSON.stringify(capRoutingVersions(versions)),
  );
}

function newVersionId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") return crypto.randomUUID();
  return `${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

export interface SaveRoutingVersionInput {
  tenantId: string;
  rulesetKey: string;
  name: string;
  rules: RoutingRule[];
  now?: Date;
}

/**
 * Saves a named version (upserting by name) and enforces the cap, dropping the
 * oldest entries. Returns the new history, newest first.
 */
export function saveRoutingVersion(input: SaveRoutingVersionInput): RoutingVersion[] {
  const name = input.name.trim() || "Untitled";
  const all = readRoutingVersions(input.tenantId, input.rulesetKey);
  const previous = all.find((entry) => entry.name === name);
  // Keep the id and transfer metadata (pinned/labels/note) on an upsert so the
  // two features sharing this store never drop each other's fields.
  const version: RoutingVersion = {
    ...previous,
    id: previous?.id ?? newVersionId(),
    name,
    rules: cloneRoutingRules(input.rules),
    createdAt: (input.now ?? new Date()).toISOString(),
  };
  const existing = all.filter((entry) => entry.name !== name);
  const next = capRoutingVersions([version, ...existing]);
  writeRoutingVersions(input.tenantId, input.rulesetKey, next);
  return next;
}

export function deleteRoutingVersion(
  tenantId: string,
  rulesetKey: string,
  versionId: string,
): RoutingVersion[] {
  const next = readRoutingVersions(tenantId, rulesetKey).filter((entry) => entry.id !== versionId);
  writeRoutingVersions(tenantId, rulesetKey, next);
  return next;
}

export type RoutingDiffKind = "added" | "removed" | "changed" | "same";

export interface RoutingDiffRow {
  index: number;
  kind: RoutingDiffKind;
  before?: RoutingRule;
  after?: RoutingRule;
  /** Field names that differ for a changed rule. */
  fields: string[];
}

const COMPARED_FIELDS = ["enabled", "priorities", "type_keys", "assignee_ids", "board_id", "recipients"];

function fieldValues(rule: RoutingRule, field: string): unknown {
  const value = rule[field];
  return Array.isArray(value) ? [...value].sort() : value;
}

/**
 * Positional compare, because routing is first-match-wins: a rule moving up or
 * down changes behaviour even when the rule itself is identical.
 */
export function diffRoutingRules(before: RoutingRule[], after: RoutingRule[]): RoutingDiffRow[] {
  const rows: RoutingDiffRow[] = [];
  const length = Math.max(before.length, after.length);
  for (let index = 0; index < length; index += 1) {
    const from = before[index];
    const to = after[index];
    if (!from && to) rows.push({ index, kind: "added", after: to, fields: [] });
    else if (from && !to) rows.push({ index, kind: "removed", before: from, fields: [] });
    else if (from && to) {
      const fields = COMPARED_FIELDS.filter(
        (field) => JSON.stringify(fieldValues(from, field)) !== JSON.stringify(fieldValues(to, field)),
      );
      rows.push({ index, kind: fields.length > 0 ? "changed" : "same", before: from, after: to, fields });
    }
  }
  return rows;
}

export interface RestoreRoutingVersionInput {
  tenantId: string;
  rulesetKey: string;
  versionId: string;
  currentRules: RoutingRule[];
  persist: (rules: RoutingRule[]) => void | Promise<void>;
}

export interface RestoreRoutingVersionResult {
  ok: boolean;
  rules: RoutingRule[];
  versions: RoutingVersion[];
  error?: unknown;
}

/**
 * Applies a stored version atomically. The history is snapshotted first; if
 * persisting the rules fails the history is untouched, and if writing the
 * history fails the previous rules are persisted back (best effort).
 */
export async function restoreRoutingVersion(
  input: RestoreRoutingVersionInput,
): Promise<RestoreRoutingVersionResult> {
  const versions = readRoutingVersions(input.tenantId, input.rulesetKey);
  const target = versions.find((entry) => entry.id === input.versionId);
  if (!target) {
    return { ok: false, rules: input.currentRules, versions, error: new Error("Version not found") };
  }
  const rules = cloneRoutingRules(target.rules);
  try {
    await input.persist(rules);
  } catch (error) {
    return { ok: false, rules: input.currentRules, versions, error };
  }
  // Another tab may have changed the history while the rules were being
  // persisted; never overwrite it with the snapshot we read at the start.
  const latest = readRoutingVersions(input.tenantId, input.rulesetKey);
  if (JSON.stringify(latest) !== JSON.stringify(versions)) {
    try {
      await input.persist(input.currentRules);
    } catch {
      // Best effort: keep the original rules if the rollback also fails.
    }
    return {
      ok: false,
      rules: input.currentRules,
      versions: latest,
      error: new Error("version history changed while restoring; try again"),
    };
  }
  try {
    writeRoutingVersions(input.tenantId, input.rulesetKey, versions);
  } catch (error) {
    try {
      await input.persist(input.currentRules);
    } catch {
      // Best effort: keep the original failure as the reported one.
    }
    return { ok: false, rules: input.currentRules, versions, error };
  }
  return { ok: true, rules, versions };
}
