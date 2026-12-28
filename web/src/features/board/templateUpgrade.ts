// Upgrade assistant for board template documents. It compares an incoming
// export with the current format (v2), reports dropped/renamed/missing fields
// and suggests the fix before the import runs. Unsupported future versions are
// blocked instead of guessed at.

import type { BoardExportDocument } from "@/lib/api";

export const CURRENT_TEMPLATE_VERSION = 2;

export type UpgradeCategory = "renamed" | "dropped" | "missing" | "blocked";

export interface UpgradeChange {
  category: UpgradeCategory;
  /** Incoming path, or the expected path for a missing field. */
  path: string;
  /** New path for a renamed field. */
  replacement?: string;
  detail: string;
  suggestion: string;
}

export interface TemplateUpgradeDiff {
  fromVersion: number;
  toVersion: number;
  status: "current" | "upgrade" | "blocked";
  changes: UpgradeChange[];
  counts: Record<UpgradeCategory, number>;
}

const TOP_LEVEL = new Set(["format", "format_version", "exported_at", "board", "saved_views"]);
const BOARD = new Set([
  "key",
  "name",
  "description",
  "icon",
  "color",
  "type_key",
  "workflow_key",
  "task_types",
  "owner_node_id",
  "columns",
  "swimlanes",
  "filters",
  "wip",
  "default_view",
  "allowed_views",
  "card_fields",
]);
const COLUMN = new Set([
  "key",
  "label",
  "state_keys",
  "position",
  "wip_limit",
  "color",
  "description",
  "collapsed_by_default",
]);
const SAVED_VIEW = new Set(["name", "view_type", "config", "sharing", "shared_with"]);
const SWIMLANES = new Set(["mode", "field_key", "sort_order"]);
const WIP = new Set(["board_level", "behavior", "notify"]);

// Legacy path -> current path. Array indexes are normalized to [] before lookup.
const RENAMES: Record<string, string> = {
  "format": "format", // legacy value kanbanos.board/v1 -> kanbanos.board
  "board.swimlanes_mode": "board.swimlanes.mode",
  "board.default_view_type": "board.default_view",
  "board.allowed_view_types": "board.allowed_views",
  "board.card_field_keys": "board.card_fields",
  "board.columns[].stateKeys": "board.columns[].state_keys",
  "board.columns[].wipLimit": "board.columns[].wip_limit",
  "saved_views[].filters": "saved_views[].config.filters",
  "saved_views[].shared_with_ids": "saved_views[].shared_with",
};

const REQUIRED: Array<{ path: string; suggestion: string }> = [
  { path: "format", suggestion: 'Set format to "kanbanos.board".' },
  { path: "format_version", suggestion: `Add format_version: ${CURRENT_TEMPLATE_VERSION}.` },
  { path: "board", suggestion: "Add the board object." },
  { path: "board.key", suggestion: "Add the board key (lowercase snake_case)." },
  { path: "board.name", suggestion: "Add a board name." },
  { path: "board.workflow_key", suggestion: "Add the published workflow key." },
  { path: "board.columns", suggestion: "Add at least one column projecting workflow states." },
];

function normalizePath(path: string): string {
  return path.replace(/\[\d+\]/g, "[]");
}

/** Turns board.columns[].state_keys into board.columns[0].state_keys. */
function exactReplacement(fullPath: string, normalizedTarget: string): string {
  const indexes = fullPath.match(/\[\d+\]/g) ?? [];
  let next = 0;
  return normalizedTarget.replace(/\[\]/g, () => indexes[next++] ?? "[]");
}

type PathToken = string | number;

/** Parses board.columns[0].state_keys into ["board","columns",0,"state_keys"]. */
export function parseJSONPath(path: string): PathToken[] {
  const tokens: PathToken[] = [];
  for (const part of path.split(".")) {
    const match = /^([^[]*)((?:\[\d+\])*)$/.exec(part);
    if (!match) continue;
    if (match[1]) tokens.push(match[1]);
    for (const index of match[2].match(/\d+/g) ?? []) tokens.push(Number(index));
  }
  return tokens;
}

function getAtPath(root: unknown, tokens: PathToken[]): unknown {
  let current: unknown = root;
  for (const token of tokens) {
    if (typeof token === "number") {
      if (!Array.isArray(current)) return undefined;
      current = current[token];
    } else {
      if (!current || typeof current !== "object" || Array.isArray(current)) return undefined;
      current = (current as Record<string, unknown>)[token];
    }
  }
  return current;
}

function setAtPath(root: unknown, tokens: PathToken[], value: unknown): void {
  if (tokens.length === 0) return;
  let current: unknown = root;
  for (let i = 0; i < tokens.length - 1; i++) {
    const token = tokens[i];
    const next = tokens[i + 1];
    if (typeof token === "number") {
      if (!Array.isArray(current)) return;
      if (current[token] === undefined) current[token] = typeof next === "number" ? [] : {};
      current = current[token];
    } else {
      if (!current || typeof current !== "object") return;
      const parent = current as Record<string, unknown>;
      if (parent[token] === undefined) parent[token] = typeof next === "number" ? [] : {};
      current = parent[token];
    }
  }
  const last = tokens[tokens.length - 1];
  if (typeof last === "number") {
    if (Array.isArray(current)) current[last] = value;
  } else if (current && typeof current === "object") {
    (current as Record<string, unknown>)[last] = value;
  }
}

function deleteAtPath(root: unknown, tokens: PathToken[]): void {
  if (tokens.length === 0) return;
  const parent = getAtPath(root, tokens.slice(0, -1));
  const last = tokens[tokens.length - 1];
  if (typeof last === "number") {
    if (Array.isArray(parent)) parent[last] = undefined;
  } else if (parent && typeof parent === "object" && !Array.isArray(parent)) {
    delete (parent as Record<string, unknown>)[last];
  }
}

/**
 * Applies the safe part of the upgrade in memory: legacy fields move to their
 * current paths, unsupported fields are dropped, and the format/version are
 * stamped. Missing required fields are left absent so the viewer can show
 * them as missing rather than inventing values.
 */
export function upgradeTemplateDocument(document: BoardExportDocument): BoardExportDocument {
  const clone = JSON.parse(JSON.stringify(document)) as BoardExportDocument;
  const diff = diffTemplateDocument(document);
  // A future format is blocked, not downgraded to what this version knows.
  if (diff.status === "blocked") return clone;
  for (const change of diff.changes) {
    if (change.category === "renamed" && change.replacement && change.replacement !== change.path) {
      const value = getAtPath(clone, parseJSONPath(change.path));
      if (value === undefined) continue;
      deleteAtPath(clone, parseJSONPath(change.path));
      setAtPath(clone, parseJSONPath(change.replacement), value);
    } else if (change.category === "dropped") {
      deleteAtPath(clone, parseJSONPath(change.path));
    }
  }
  clone.format = "kanbanos.board";
  clone.format_version = CURRENT_TEMPLATE_VERSION;
  return clone;
}

function valueAt(root: Record<string, unknown>, path: string): unknown {
  const parts = path.split(".");
  let current: unknown = root;
  for (const part of parts) {
    if (!current || typeof current !== "object" || Array.isArray(current)) return undefined;
    current = (current as Record<string, unknown>)[part];
  }
  return current;
}

function missing(root: Record<string, unknown>, path: string): boolean {
  const value = valueAt(root, path);
  return value === undefined || value === null || value === "";
}

function diffFields(
  object: Record<string, unknown>,
  allowed: Set<string>,
  path: string,
  changes: UpgradeChange[],
): void {
  for (const key of Object.keys(object)) {
    const full = path ? `${path}.${key}` : key;
    const lookup = normalizePath(full);
    const replacement = RENAMES[lookup];
    if (replacement && replacement !== lookup) {
      const exact = exactReplacement(full, replacement);
      changes.push({
        category: "renamed",
        path: full,
        replacement: exact,
        detail: `${full} is no longer the current field name.`,
        suggestion: `Move it to ${exact}.`,
      });
      continue;
    }
    if (!allowed.has(key)) {
      changes.push({
        category: "dropped",
        path: full,
        detail: `${full} is not part of template format v${CURRENT_TEMPLATE_VERSION}.`,
        suggestion: `Remove ${full} (it is ignored by the importer).`,
      });
    }
  }
}

function diffArray(
  value: unknown,
  allowed: Set<string>,
  path: string,
  changes: UpgradeChange[],
): void {
  if (!Array.isArray(value)) return;
  value.forEach((entry, index) => {
    if (!entry || typeof entry !== "object" || Array.isArray(entry)) return;
    diffFields(entry as Record<string, unknown>, allowed, `${path}[${index}]`, changes);
  });
}

/** Computes the upgrade diff for one incoming document. */
export function diffTemplateDocument(document: BoardExportDocument): TemplateUpgradeDiff {
  const raw = document as unknown as Record<string, unknown>;
  const declared = typeof document.format_version === "number" ? document.format_version : 0;
  const fromVersion = declared || 1;
  const changes: UpgradeChange[] = [];

  if (fromVersion > CURRENT_TEMPLATE_VERSION) {
    changes.push({
      category: "blocked",
      path: "format_version",
      detail: `This template is v${fromVersion}; this app understands up to v${CURRENT_TEMPLATE_VERSION}.`,
      suggestion: "Upgrade KanbanOS before importing, or export the template from a supported version.",
    });
    return {
      fromVersion,
      toVersion: CURRENT_TEMPLATE_VERSION,
      status: "blocked",
      changes,
      counts: { renamed: 0, dropped: 0, missing: 0, blocked: 1 },
    };
  }

  if (document.format === "kanbanos.board/v1") {
    changes.push({
      category: "renamed",
      path: "format",
      replacement: "format",
      detail: 'The legacy format value "kanbanos.board/v1" is still accepted.',
      suggestion: 'Set format to "kanbanos.board" (the version now lives in format_version).',
    });
  }

  diffFields(raw, TOP_LEVEL, "", changes);
  const board = (raw.board ?? {}) as Record<string, unknown>;
  if (raw.board && typeof raw.board === "object") diffFields(board, BOARD, "board", changes);
  if (board.columns) diffArray(board.columns, COLUMN, "board.columns", changes);
  if (board.swimlanes && typeof board.swimlanes === "object") {
    diffFields(board.swimlanes as Record<string, unknown>, SWIMLANES, "board.swimlanes", changes);
  }
  if (board.wip && typeof board.wip === "object") {
    diffFields(board.wip as Record<string, unknown>, WIP, "board.wip", changes);
  }
  diffArray(raw.saved_views, SAVED_VIEW, "saved_views", changes);

  for (const required of REQUIRED) {
    if (!missing(raw, required.path)) continue;
    changes.push({
      category: "missing",
      path: required.path,
      detail: `${required.path} is required by template format v${CURRENT_TEMPLATE_VERSION}.`,
      suggestion: required.suggestion,
    });
  }

  const counts = { renamed: 0, dropped: 0, missing: 0, blocked: 0 } as Record<UpgradeCategory, number>;
  for (const change of changes) counts[change.category]++;
  return {
    fromVersion,
    toVersion: CURRENT_TEMPLATE_VERSION,
    status: changes.length > 0 ? "upgrade" : "current",
    changes,
    counts,
  };
}
