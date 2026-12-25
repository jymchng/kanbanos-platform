import { formatNumber } from "@/lib/format";

/**
 * Export/import for named routing-rule versions (rules, labels, pins, notes).
 *
 * Versions are tenant/ruleset scoped. Imports always target an explicit
 * tenant/ruleset and regenerate version ids, so an export can never overwrite
 * another tenant's records by carrying its ids. Imports support three conflict
 * modes (rename, merge, replace) and a dry-run preview; committing is atomic
 * and rolls back on a storage failure.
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
  pinned?: boolean;
  labels?: string[];
  note?: string;
}

export interface RoutingVersionExport {
  format: "kanbanos.routing-versions";
  version: 1;
  exportedAt: string;
  source: { tenantId: string; rulesetKey: string };
  versions: RoutingVersion[];
}

export const ROUTING_VERSION_FORMAT = "kanbanos.routing-versions";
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
        ? [...new Set(raw.labels.filter((label): label is string => typeof label === "string").map((label) => label.trim()).filter(Boolean))]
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

/** Pin-aware cap: pinned versions are kept, unpinned ones fill the rest. */
export function capRoutingVersions(
  versions: RoutingVersion[],
  max: number = MAX_ROUTING_VERSIONS,
): RoutingVersion[] {
  const pinned = versions.filter((version) => version.pinned);
  const unpinned = versions.filter((version) => !version.pinned);
  return [...pinned, ...unpinned.slice(0, Math.max(0, max - pinned.length))];
}

function writeRoutingVersions(tenantId: string, rulesetKey: string, versions: RoutingVersion[]): RoutingVersion[] {
  const capped = capRoutingVersions(versions);
  storage()?.setItem(routingVersionKey(tenantId, rulesetKey), JSON.stringify(capped));
  return capped;
}

/** Snapshot of every version for a tenant/ruleset, including metadata. */
export function exportRoutingVersions(tenantId: string, rulesetKey: string): RoutingVersionExport {
  return {
    format: ROUTING_VERSION_FORMAT,
    version: 1,
    exportedAt: new Date().toISOString(),
    source: { tenantId, rulesetKey },
    versions: clone(readRoutingVersions(tenantId, rulesetKey)),
  };
}

export function serializeRoutingVersionExport(data: RoutingVersionExport): string {
  return JSON.stringify(data, null, 2);
}

/** Validates the envelope and each version before anything is imported. */
export function parseRoutingVersionExport(raw: string): RoutingVersionExport {
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch (error) {
    throw new Error(`Routing version export is not valid JSON: ${(error as Error).message}`);
  }
  const data = parsed as Partial<RoutingVersionExport> | null;
  if (!data || data.format !== ROUTING_VERSION_FORMAT || data.version !== 1) {
    throw new Error("Unsupported routing version export.");
  }
  if (!data.source || typeof data.source.tenantId !== "string" || typeof data.source.rulesetKey !== "string") {
    throw new Error("Routing version export is missing its source.");
  }
  if (!Array.isArray(data.versions)) throw new Error("Routing version export has no versions.");
  const versions = data.versions.map((version, index) => {
    if (!version || typeof version.name !== "string" || !version.name || !Array.isArray(version.rules)) {
      throw new Error(`Routing version export version ${index + 1} is invalid.`);
    }
    if (version.labels !== undefined && (!Array.isArray(version.labels) || !version.labels.every((label) => typeof label === "string"))) {
      throw new Error(`Routing version export version ${index + 1} has invalid labels.`);
    }
    if (version.pinned !== undefined && typeof version.pinned !== "boolean") {
      throw new Error(`Routing version export version ${index + 1} has an invalid pinned flag.`);
    }
    if (version.note !== undefined && typeof version.note !== "string") {
      throw new Error(`Routing version export version ${index + 1} has an invalid note.`);
    }
    return { ...version, rules: normalizeRoutingRules(version.rules) };
  });
  return { ...(data as RoutingVersionExport), versions };
}

export type ImportMode = "rename" | "merge" | "replace";

export interface RoutingImportOptions {
  /** Target scope; source ids from the file are never reused. */
  tenantId: string;
  rulesetKey: string;
  mode: ImportMode;
  now?: Date;
}

export type RoutingImportConflictKind = "name" | "duplicate-in-import" | "destructive";

export interface RoutingImportConflict {
  kind: RoutingImportConflictKind;
  name: string;
  message: string;
}

export interface RoutingImportPlan {
  mode: ImportMode;
  /** Resulting versions after applying the mode and the pin-aware cap. */
  versions: RoutingVersion[];
  added: string[];
  merged: string[];
  renamed: Array<{ from: string; to: string }>;
  /** Existing names replaced (replace mode) or dropped by the cap. */
  replaced: string[];
  conflicts: RoutingImportConflict[];
  /** Names in the file that the cap would drop. */
  evicted: string[];
}

function unionLabels(a: string[] | undefined, b: string[] | undefined): string[] {
  return [...new Set([...(a ?? []), ...(b ?? [])].map((label) => label.trim()).filter(Boolean))];
}

/**
 * Dry-run: computes what an import would do without writing anything.
 * Conflicts are reported as the mode resolves them, so the preview explains
 * renames, merges and destructive replacements before committing.
 */
export function planRoutingImport(data: RoutingVersionExport, options: RoutingImportOptions): RoutingImportPlan {
  const existing = readRoutingVersions(options.tenantId, options.rulesetKey);
  const incoming = data.versions.map((version) => clone(version));
  const conflicts: RoutingImportConflict[] = [];
  const renamed: Array<{ from: string; to: string }> = [];
  const merged: string[] = [];
  const added: string[] = [];
  const replaced: string[] = [];

  let versions: RoutingVersion[];
  if (options.mode === "replace") {
    replaced.push(...existing.map((version) => version.name));
    for (const version of existing) {
      conflicts.push({
        kind: "destructive",
        name: version.name,
        message: `"${version.name}" will be replaced.`,
      });
    }
    versions = incoming.map((version) => ({ ...version, id: newVersionId() }));
    added.push(...versions.map((version) => version.name));
  } else if (options.mode === "merge") {
    versions = [...existing];
    for (const version of incoming) {
      const index = versions.findIndex((entry) => entry.name === version.name);
      if (index >= 0) {
        const current = versions[index];
        merged.push(version.name);
        conflicts.push({
          kind: "name",
          name: version.name,
          message: `"${version.name}" merged into the existing version.`,
        });
        versions[index] = {
          ...current,
          rules: clone(version.rules),
          labels: unionLabels(current.labels, version.labels),
          note: version.note?.trim() ? version.note : current.note,
          pinned: Boolean(current.pinned || version.pinned),
        };
      } else {
        const entry = { ...version, id: newVersionId() };
        versions.unshift(entry);
        added.push(entry.name);
      }
    }
  } else {
    versions = [...existing];
    const existingNames = new Set(existing.map((version) => version.name));
    const importedNames = new Set<string>();
    const used = new Set(existingNames);
    for (const version of incoming) {
      const original = version.name;
      let name = original;
      if (used.has(name)) {
        const kind =
          existingNames.has(original) && !importedNames.has(original) ? "name" : "duplicate-in-import";
        conflicts.push({
          kind,
          name: original,
          message:
            kind === "name"
              ? `"${original}" already exists; imported copy renamed.`
              : `"${original}" appears twice in the file; the copy was renamed.`,
        });
        let counter = 1;
        name = `${original} (imported)`;
        while (used.has(name)) {
          counter += 1;
          name = `${original} (imported ${formatNumber(counter)})`;
        }
        renamed.push({ from: original, to: name });
      }
      importedNames.add(original);
      used.add(name);
      versions.unshift({ ...version, id: newVersionId(), name });
      added.push(name);
    }
  }

  const capped = capRoutingVersions(versions);
  const keptNames = new Set(capped.map((version) => version.name));
  const evicted = versions.filter((version) => !keptNames.has(version.name)).map((version) => version.name);

  for (const name of added) {
    if (!keptNames.has(name)) replaced.push(name);
    if (evicted.includes(name)) {
      conflicts.push({ kind: "destructive", name, message: `"${name}" would be dropped by the version cap.` });
    }
  }
  for (const name of evicted) {
    if (!replaced.includes(name)) replaced.push(name);
  }

  return { mode: options.mode, versions: capped, added, merged, renamed, replaced, conflicts, evicted };
}

export interface RoutingImportResult {
  ok: boolean;
  plan: RoutingImportPlan;
  versions: RoutingVersion[];
  error?: unknown;
}

/**
 * Applies an import atomically. The previous versions are kept in memory and
 * restored if writing the new set fails, so a failed import changes nothing.
 */
export function applyRoutingImport(data: RoutingVersionExport, options: RoutingImportOptions): RoutingImportResult {
  const plan = planRoutingImport(data, options);
  const previous = readRoutingVersions(options.tenantId, options.rulesetKey);
  try {
    const versions = writeRoutingVersions(options.tenantId, options.rulesetKey, plan.versions);
    return { ok: true, plan, versions };
  } catch (error) {
    try {
      writeRoutingVersions(options.tenantId, options.rulesetKey, previous);
    } catch {
      // Best effort: report the original failure.
    }
    return { ok: false, plan, versions: previous, error };
  }
}
