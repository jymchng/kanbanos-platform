/**
 * Pinning, labels and baseline comparison for named routing-rule versions.
 *
 * Versions are tenant/ruleset scoped. Pinned versions are exempt from
 * eviction, but they still occupy cap slots, so pinning reduces the room left
 * for unpinned entries. This module is self-contained on main and uses the
 * same storage namespace as the version-history work so the two can be
 * reconciled when both land.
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

export interface RoutingVersion {
  id: string;
  name: string;
  rules: RoutingRule[];
  createdAt: string;
  /** Pinned versions are never evicted, but they do occupy cap slots. */
  pinned?: boolean;
  labels?: string[];
  note?: string;
}

export const MAX_ROUTING_VERSIONS = 10;
// Kept separate from routingVersions.ts: the two panels store different
// record shapes for the same ruleset and must not overwrite each other.
const STORAGE_PREFIX = "kanbanos.routing.pins";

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

function newVersionId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") return crypto.randomUUID();
  return `${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

function ruleStringArray(value: unknown, field: string, index: number): string[] | undefined {
  if (value === undefined || value === null) return undefined;
  if (!Array.isArray(value) || !value.every((entry) => typeof entry === "string")) {
    throw new Error(`Rule ${index + 1}: ${field} must be an array of strings.`);
  }
  return value.map((entry) => entry.trim()).filter(Boolean);
}

/**
 * Validates and normalizes routing rules. This mirrors the routing editor's
 * parser so pinning never stores or reads a malformed rule.
 */
export function normalizeRoutingRules(value: unknown): RoutingRule[] {
  if (!Array.isArray(value)) throw new Error("Routing rules must be a JSON array.");
  return value.map((entry, index) => {
    if (!entry || typeof entry !== "object" || Array.isArray(entry)) {
      throw new Error(`Rule ${index + 1} must be an object.`);
    }
    const raw = entry as Record<string, unknown>;
    const recipients = ruleStringArray(raw.recipients, "recipients", index);
    if (!recipients || recipients.length === 0) {
      throw new Error(`Rule ${index + 1}: recipients must be a non-empty array of strings.`);
    }
    const rule: RoutingRule = { recipients };
    const priorities = ruleStringArray(raw.priorities, "priorities", index);
    if (priorities?.length) rule.priorities = priorities;
    const typeKeys = ruleStringArray(raw.type_keys, "type_keys", index);
    if (typeKeys?.length) rule.type_keys = typeKeys;
    const assigneeIds = ruleStringArray(raw.assignee_ids, "assignee_ids", index);
    if (assigneeIds?.length) rule.assignee_ids = assigneeIds;
    if (raw.board_id !== undefined && raw.board_id !== null) {
      if (typeof raw.board_id !== "string") throw new Error(`Rule ${index + 1}: board_id must be a string.`);
      if (raw.board_id.trim()) rule.board_id = raw.board_id.trim();
    }
    if (raw.enabled !== undefined) {
      if (typeof raw.enabled !== "boolean") throw new Error(`Rule ${index + 1}: enabled must be a boolean.`);
      rule.enabled = raw.enabled;
    }
    return rule;
  });
}

export function capRoutingVersions(
  versions: RoutingVersion[],
  max: number = MAX_ROUTING_VERSIONS,
): RoutingVersion[] {
  const pinned = versions.filter((version) => version.pinned);
  const unpinned = versions.filter((version) => !version.pinned);
  const room = Math.max(0, max - pinned.length);
  return [...pinned, ...unpinned.slice(0, room)];
}

/** Validates stored versions and drops anything corrupt. */
export function normalizeRoutingVersions(value: unknown): RoutingVersion[] {
  if (!Array.isArray(value)) return [];
  const out: RoutingVersion[] = [];
  const seen = new Set<string>();
  for (const entry of value) {
    if (!entry || typeof entry !== "object" || Array.isArray(entry)) continue;
    const raw = entry as Record<string, unknown>;
    if (typeof raw.id !== "string" || !raw.id || seen.has(raw.id)) continue;
    if (typeof raw.name !== "string" || !raw.name) continue;
    if (!Array.isArray(raw.rules)) continue;
    let rules: RoutingRule[];
    try {
      rules = normalizeRoutingRules(raw.rules);
    } catch {
      continue;
    }
    seen.add(raw.id);
    out.push({
      id: raw.id,
      name: raw.name,
      rules,
      createdAt: typeof raw.createdAt === "string" ? raw.createdAt : "",
      pinned: raw.pinned === true,
      labels: Array.isArray(raw.labels)
        ? normalizeLabels(raw.labels.filter((label): label is string => typeof label === "string"))
        : undefined,
      note: typeof raw.note === "string" ? raw.note : undefined,
    });
  }
  return out;
}

export function readRoutingVersions(tenantId: string, rulesetKey: string): RoutingVersion[] {
  const raw = storage()?.getItem(routingVersionKey(tenantId, rulesetKey));
  if (!raw) return [];
  try {
    return normalizeRoutingVersions(JSON.parse(raw));
  } catch {
    return [];
  }
}

export function writeRoutingVersions(
  tenantId: string,
  rulesetKey: string,
  versions: RoutingVersion[],
): RoutingVersion[] {
  const capped = capRoutingVersions(versions);
  storage()?.setItem(routingVersionKey(tenantId, rulesetKey), JSON.stringify(capped));
  return capped;
}

export interface SaveRoutingVersionInput {
  tenantId: string;
  rulesetKey: string;
  name: string;
  rules: RoutingRule[];
  labels?: string[];
  note?: string;
  pinned?: boolean;
  now?: Date;
}

/** Saves (upserting by name) and re-applies the pin-aware cap. */
export function saveRoutingVersion(input: SaveRoutingVersionInput): RoutingVersion[] {
  const name = input.name.trim() || "Untitled";
  const version: RoutingVersion = {
    id: newVersionId(),
    name,
    rules: clone(input.rules),
    createdAt: (input.now ?? new Date()).toISOString(),
    pinned: input.pinned === true,
    labels: normalizeLabels(input.labels),
    note: input.note?.trim() ?? "",
  };
  const existing = readRoutingVersions(input.tenantId, input.rulesetKey).filter(
    (entry) => entry.name !== name,
  );
  return writeRoutingVersions(input.tenantId, input.rulesetKey, [version, ...existing]);
}

/** Pins or unpins a version, then re-caps (pinning frees/consumes slots). */
export function setRoutingVersionPinned(
  tenantId: string,
  rulesetKey: string,
  versionId: string,
  pinned: boolean,
): RoutingVersion[] {
  const versions = readRoutingVersions(tenantId, rulesetKey).map((version) =>
    version.id === versionId ? { ...version, pinned } : version,
  );
  return writeRoutingVersions(tenantId, rulesetKey, versions);
}

export interface RoutingVersionMeta {
  labels?: string[];
  note?: string;
}

/** Edits labels/notes in place; persisted per tenant and ruleset. */
export function updateRoutingVersionMeta(
  tenantId: string,
  rulesetKey: string,
  versionId: string,
  meta: RoutingVersionMeta,
): RoutingVersion[] {
  const versions = readRoutingVersions(tenantId, rulesetKey).map((version) =>
    version.id === versionId
      ? {
          ...version,
          labels: meta.labels === undefined ? version.labels : normalizeLabels(meta.labels),
          note: meta.note === undefined ? version.note : meta.note.trim(),
        }
      : version,
  );
  return writeRoutingVersions(tenantId, rulesetKey, versions);
}

export function deleteRoutingVersion(
  tenantId: string,
  rulesetKey: string,
  versionId: string,
): RoutingVersion[] {
  return writeRoutingVersions(
    tenantId,
    rulesetKey,
    readRoutingVersions(tenantId, rulesetKey).filter((version) => version.id !== versionId),
  );
}

export function normalizeLabels(labels: string[] | undefined): string[] {
  const seen = new Set<string>();
  for (const label of labels ?? []) {
    const trimmed = label.trim();
    if (trimmed) seen.add(trimmed);
  }
  return [...seen];
}

export type RoutingDiffKind = "added" | "removed" | "changed" | "same";

export interface RoutingDiffRow {
  index: number;
  kind: RoutingDiffKind;
  before?: RoutingRule;
  after?: RoutingRule;
  fields: string[];
}

const COMPARED_FIELDS = ["enabled", "priorities", "type_keys", "assignee_ids", "board_id", "recipients"];

function fieldValues(rule: RoutingRule, field: string): unknown {
  const value = rule[field];
  return Array.isArray(value) ? [...value].sort() : value;
}

/** Positional diff: routing is first-match-wins, so order changes matter. */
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

export interface BaselineDiff {
  baseline: RoutingVersion;
  rows: RoutingDiffRow[];
}

/**
 * Compares the current rules against a pinned baseline. Defaults to the most
 * recently created pinned version; returns null when nothing is pinned.
 */
export function diffFromPinnedBaseline(
  versions: RoutingVersion[],
  currentRules: RoutingRule[],
  baselineId?: string,
): BaselineDiff | null {
  const pinned = versions.filter((version) => version.pinned);
  const baseline = baselineId
    ? pinned.find((version) => version.id === baselineId)
    : pinned[0];
  if (!baseline) return null;
  return { baseline, rows: diffRoutingRules(baseline.rules, currentRules) };
}
