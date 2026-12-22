// JSON import/export for ordered alert routing rules. Import is validated
// against an explicit schema (issues carry JSON paths), previews conflicts and
// can merge with or replace the current list. Applying an import is atomic:
// an invalid result returns the original list untouched.

export interface ImportedRule {
  enabled: boolean;
  priorities: string[];
  typeKeys: string[];
  assigneeIds: string[];
  boardId: string;
  recipients: string[];
}

export interface ValidationIssue {
  path: string;
  message: string;
  severity?: "error" | "warning";
}

/** True when at least one issue blocks an import (warnings do not). */
export function hasImportErrors(issues: ValidationIssue[]): boolean {
  return issues.some((issue) => (issue.severity ?? "error") === "error");
}

export interface ParseResult {
  rules: ImportedRule[];
  issues: ValidationIssue[];
}

export interface RoutingConflict {
  code: string;
  ruleIndex: number;
  relatedIndex: number;
  message: string;
}

export type ImportMode = "merge" | "replace";

export interface ApplyResult {
  rules: ImportedRule[];
  conflicts: RoutingConflict[];
  added: number;
  mode: ImportMode;
  error?: string;
  /** True when the import was rejected and the original list is returned. */
  rolledBack: boolean;
}

// Mirrors internal/shared/id.UUIDPattern: canonical lowercase UUIDv4, which is
// exactly what validateAlertPolicy accepts. Do not loosen this without
// loosening the server.
export const ROUTING_UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

export function isCatchAllRule(rule: ImportedRule): boolean {
  return (
    rule.priorities.length === 0 &&
    rule.typeKeys.length === 0 &&
    rule.assigneeIds.length === 0 &&
    rule.boardId === ""
  );
}

function stringArray(value: unknown, path: string, issues: ValidationIssue[]): string[] {
  if (value === undefined) return [];
  if (!Array.isArray(value)) {
    issues.push({ path, message: "must be an array of strings" });
    return [];
  }
  const out: string[] = [];
  value.forEach((item, index) => {
    if (typeof item !== "string" || item.trim() === "") {
      issues.push({ path: `${path}[${index}]`, message: "must be a non-empty string" });
      return;
    }
    if (!out.includes(item)) out.push(item);
  });
  return out;
}

function uuidArray(value: unknown, path: string, issues: ValidationIssue[]): string[] {
  const out = stringArray(value, path, issues);
  out.forEach((item, index) => {
    if (!ROUTING_UUID_PATTERN.test(item)) issues.push({ path: `${path}[${index}]`, message: `"${item}" is not a UUID` });
  });
  return out;
}

/** Parses and validates the exported JSON shape. */
export function parseRoutingImport(raw: string): ParseResult {
  const issues: ValidationIssue[] = [];
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return { rules: [], issues: [{ path: "$", message: "must be valid JSON" }] };
  }
  if (!Array.isArray(parsed)) {
    return { rules: [], issues: [{ path: "$", message: "must be a JSON array of routing rules" }] };
  }

  const rules: ImportedRule[] = [];
  parsed.forEach((item, index) => {
    const path = `[${index}]`;
    if (!item || typeof item !== "object" || Array.isArray(item)) {
      issues.push({ path, message: "must be a rule object" });
      return;
    }
    const rule = item as Record<string, unknown>;
    if (rule.enabled !== undefined && typeof rule.enabled !== "boolean") {
      issues.push({ path: `${path}.enabled`, message: "must be a boolean" });
    }
    let boardId = "";
    if (rule.board_id !== undefined) {
      if (typeof rule.board_id !== "string" || !ROUTING_UUID_PATTERN.test(rule.board_id)) {
        issues.push({ path: `${path}.board_id`, message: "must be a UUID string" });
      } else {
        boardId = rule.board_id;
      }
    }
    const known = new Set(["enabled", "priorities", "type_keys", "assignee_ids", "board_id", "recipients"]);
    for (const key of Object.keys(rule)) {
      if (!known.has(key)) {
        issues.push({ path: `${path}.${key}`, message: "unknown field; it will be ignored", severity: "warning" });
      }
    }
    const recipients = uuidArray(rule.recipients, `${path}.recipients`, issues);
    const entry: ImportedRule = {
      enabled: rule.enabled !== false,
      priorities: stringArray(rule.priorities, `${path}.priorities`, issues),
      typeKeys: stringArray(rule.type_keys, `${path}.type_keys`, issues),
      assigneeIds: uuidArray(rule.assignee_ids, `${path}.assignee_ids`, issues),
      boardId,
      recipients,
    };
    if (entry.enabled && recipients.length === 0) {
      issues.push({ path: `${path}.recipients`, message: "an enabled rule needs at least one recipient" });
    }
    rules.push(entry);
  });

  const enabledCatchAll = rules
    .map((rule, index) => ({ rule, index }))
    .filter((entry) => entry.rule.enabled && isCatchAllRule(entry.rule));
  if (enabledCatchAll.length > 1) {
    issues.push({ path: `[${enabledCatchAll[1].index}]`, message: "only one enabled catch-all rule is allowed" });
  }
  if (enabledCatchAll.length > 0) {
    const enabledRules = rules.map((rule, index) => ({ rule, index })).filter((entry) => entry.rule.enabled);
    const lastEnabled = enabledRules[enabledRules.length - 1];
    if (lastEnabled && lastEnabled.index !== enabledCatchAll[0].index) {
      issues.push({
        path: `[${enabledCatchAll[0].index}]`,
        message: "an enabled catch-all rule must be the last enabled rule",
      });
    }
  }
  return { rules, issues };
}

export function exportRoutingRules(rules: ImportedRule[]): string {
  return JSON.stringify(
    rules.map((rule) => ({
      enabled: rule.enabled,
      ...(rule.priorities.length > 0 ? { priorities: rule.priorities } : {}),
      ...(rule.typeKeys.length > 0 ? { type_keys: rule.typeKeys } : {}),
      ...(rule.assigneeIds.length > 0 ? { assignee_ids: rule.assigneeIds } : {}),
      ...(rule.boardId ? { board_id: rule.boardId } : {}),
      recipients: rule.recipients,
    })),
    null,
    2,
  );
}

function sameSet(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  const set = new Set(a);
  return b.every((value) => set.has(value));
}

function sameCriteria(a: ImportedRule, b: ImportedRule): boolean {
  return sameSet(a.priorities, b.priorities) && sameSet(a.typeKeys, b.typeKeys) &&
    sameSet(a.assigneeIds, b.assigneeIds) && a.boardId === b.boardId;
}

function subsetOf(later: ImportedRule, earlier: ImportedRule): boolean {
  if (earlier.priorities.length > 0) {
    const allowed = new Set(earlier.priorities);
    if (later.priorities.length === 0 || !later.priorities.every((value) => allowed.has(value))) return false;
  }
  if (earlier.typeKeys.length > 0) {
    const allowed = new Set(earlier.typeKeys);
    if (later.typeKeys.length === 0 || !later.typeKeys.every((value) => allowed.has(value))) return false;
  }
  if (earlier.assigneeIds.length > 0) {
    const allowed = new Set(earlier.assigneeIds);
    if (later.assigneeIds.length === 0 || !later.assigneeIds.every((value) => allowed.has(value))) return false;
  }
  if (earlier.boardId !== "" && later.boardId !== earlier.boardId) return false;
  return true;
}

function overlaps(a: ImportedRule, b: ImportedRule): boolean {
  if (a.boardId && b.boardId && a.boardId !== b.boardId) return false;
  if (a.priorities.length > 0 && b.priorities.length > 0 && !a.priorities.some((value) => b.priorities.includes(value))) {
    return false;
  }
  if (a.typeKeys.length > 0 && b.typeKeys.length > 0 && !a.typeKeys.some((value) => b.typeKeys.includes(value))) {
    return false;
  }
  return true;
}

/** Previews duplicate, unreachable and overlapping rules in a final list. */
export function previewRoutingConflicts(rules: ImportedRule[]): RoutingConflict[] {
  const conflicts: RoutingConflict[] = [];
  const enabled = rules.map((rule, index) => ({ rule, index })).filter((entry) => entry.rule.enabled);
  enabled.forEach((current, position) => {
    for (const earlier of enabled.slice(0, position)) {
      if (isCatchAllRule(earlier.rule)) {
        conflicts.push({
          code: "unreachable_rule", ruleIndex: current.index, relatedIndex: earlier.index,
          message: `Rule ${current.index + 1} is unreachable: catch-all rule ${earlier.index + 1} already matches everything.`,
        });
        break;
      }
      if (sameCriteria(earlier.rule, current.rule)) {
        conflicts.push({
          code: "duplicate_rule", ruleIndex: current.index, relatedIndex: earlier.index,
          message: `Rule ${current.index + 1} duplicates rule ${earlier.index + 1}; only the first can win.`,
        });
        break;
      }
      if (subsetOf(current.rule, earlier.rule)) {
        conflicts.push({
          code: "unreachable_rule", ruleIndex: current.index, relatedIndex: earlier.index,
          message: `Rule ${current.index + 1} is unreachable: rule ${earlier.index + 1} matches every task it matches.`,
        });
        break;
      }
      if (!isCatchAllRule(current.rule) && overlaps(current.rule, earlier.rule)) {
        conflicts.push({
          code: "overlapping_rules", ruleIndex: current.index, relatedIndex: earlier.index,
          message: `Rule ${current.index + 1} overlaps rule ${earlier.index + 1}; the earlier rule wins for shared tasks.`,
        });
      }
    }
  });
  return conflicts;
}

function invariantError(rules: ImportedRule[]): string | undefined {
  const enabled = rules.map((rule, index) => ({ rule, index })).filter((entry) => entry.rule.enabled);
  const catchAlls = enabled.filter((entry) => isCatchAllRule(entry.rule));
  if (catchAlls.length > 1) return "the imported list would have more than one enabled catch-all rule";
  if (catchAlls.length === 1 && catchAlls[0].index !== enabled[enabled.length - 1].index) {
    return "the catch-all rule must be the last enabled rule";
  }
  return undefined;
}

/**
 * Applies an import atomically. Merge keeps the current rules, appends the
 * imported ones and leaves exactly one catch-all at the end; replace swaps the
 * list. Any invariant failure returns the original list (rollback).
 */
export function applyRoutingImport(
  current: ImportedRule[],
  imported: ImportedRule[],
  mode: ImportMode,
): ApplyResult {
  const currentCatchAll = current.filter((rule) => rule.enabled && isCatchAllRule(rule));
  const importedCatchAll = imported.filter((rule) => rule.enabled && isCatchAllRule(rule));
  if (mode === "merge" && currentCatchAll.length > 0 && importedCatchAll.length > 0) {
    return {
      rules: current, conflicts: [], added: 0, mode, rolledBack: true,
      error: "merge would create two enabled catch-all rules; use replace or remove one",
    };
  }

  let next: ImportedRule[];
  if (mode === "replace") {
    next = [...imported];
  } else {
    const catchAll = importedCatchAll[0] ?? currentCatchAll[0];
    next = [
      ...current.filter((rule) => !(rule.enabled && isCatchAllRule(rule))),
      ...imported.filter((rule) => !(rule.enabled && isCatchAllRule(rule))),
      ...(catchAll ? [catchAll] : []),
    ];
  }

  const error = invariantError(next);
  if (error) return { rules: current, conflicts: [], added: 0, mode, error, rolledBack: true };
  return {
    rules: next,
    conflicts: previewRoutingConflicts(next),
    added: imported.length,
    mode,
    rolledBack: false,
  };
}
