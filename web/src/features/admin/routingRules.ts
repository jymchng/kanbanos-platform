// Pure model for the ordered routing-rule editor. Rules are edited as drafts
// with comma-separated criteria and serialized back to the API's JSON shape,
// so the structured tab and the raw JSON tab stay one source of truth.

export interface RoutingRuleDraft {
  enabled: boolean;
  priorities: string;
  typeKeys: string;
  assigneeIds: string;
  boardId: string;
  recipients: string;
}

export interface ParsedRoutingRules {
  rules: RoutingRuleDraft[];
  error?: string;
}

// UUIDv4, matching the server's id.IsValid.
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

export function emptyRoutingRule(): RoutingRuleDraft {
  return { enabled: true, priorities: "", typeKeys: "", assigneeIds: "", boardId: "", recipients: "" };
}

export function splitList(value: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of value.split(",")) {
    const item = part.trim();
    if (!item || seen.has(item)) continue;
    seen.add(item);
    out.push(item);
  }
  return out;
}

export function joinList(value: unknown): string {
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string").join(", ") : "";
}

/** Parses the raw JSON tab defensively; malformed input keeps the error. */
export function parseRoutingRules(raw: string): ParsedRoutingRules {
  if (!raw.trim()) return { rules: [] };
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return { rules: [], error: "Routing rules must be valid JSON." };
  }
  if (!Array.isArray(parsed)) {
    return { rules: [], error: "Routing rules must be a JSON array." };
  }
  const rules: RoutingRuleDraft[] = [];
  for (const [index, item] of parsed.entries()) {
    if (!item || typeof item !== "object" || Array.isArray(item)) {
      return { rules: [], error: `Rule ${index + 1} must be a JSON object.` };
    }
    const rule = item as Record<string, unknown>;
    if (rule.enabled !== undefined && typeof rule.enabled !== "boolean") {
      return { rules: [], error: `Rule ${index + 1}: enabled must be a boolean.` };
    }
    for (const field of ["priorities", "type_keys", "assignee_ids", "recipients"] as const) {
      const value = rule[field];
      if (value !== undefined && (!Array.isArray(value) || value.some((entry) => typeof entry !== "string"))) {
        return { rules: [], error: `Rule ${index + 1}: ${field} must be an array of strings.` };
      }
    }
    if (rule.board_id !== undefined && typeof rule.board_id !== "string") {
      return { rules: [], error: `Rule ${index + 1}: board_id must be a string.` };
    }
    rules.push({
      enabled: rule.enabled !== false,
      priorities: joinList(rule.priorities),
      typeKeys: joinList(rule.type_keys),
      assigneeIds: joinList(rule.assignee_ids),
      boardId: typeof rule.board_id === "string" ? rule.board_id : "",
      recipients: joinList(rule.recipients),
    });
  }
  return { rules };
}

export function ruleToJSON(rule: RoutingRuleDraft): Record<string, unknown> {
  return {
    enabled: rule.enabled,
    ...(splitList(rule.priorities).length > 0 ? { priorities: splitList(rule.priorities) } : {}),
    ...(splitList(rule.typeKeys).length > 0 ? { type_keys: splitList(rule.typeKeys) } : {}),
    ...(splitList(rule.assigneeIds).length > 0 ? { assignee_ids: splitList(rule.assigneeIds) } : {}),
    ...(rule.boardId.trim() ? { board_id: rule.boardId.trim() } : {}),
    recipients: splitList(rule.recipients),
  };
}

export function serializeRoutingRules(rules: RoutingRuleDraft[]): string {
  return JSON.stringify(rules.map(ruleToJSON), null, 2);
}

export function isCatchAllRule(rule: RoutingRuleDraft): boolean {
  return (
    splitList(rule.priorities).length === 0 &&
    splitList(rule.typeKeys).length === 0 &&
    splitList(rule.assigneeIds).length === 0 &&
    rule.boardId.trim() === ""
  );
}

/** Live, non-blocking validation. Structural problems are errors; ordering
 * problems are explanations the editor shows next to the list. */
export function validateRoutingRules(rules: RoutingRuleDraft[]): string[] {
  const errors: string[] = [];
  const enabled = rules.map((rule, index) => ({ rule, index })).filter((entry) => entry.rule.enabled);
  for (const { rule, index } of enabled) {
    if (splitList(rule.recipients).length === 0) {
      errors.push(`Rule ${index + 1}: at least one recipient is required.`);
    }
    for (const recipient of splitList(rule.recipients)) {
      if (!UUID.test(recipient)) errors.push(`Rule ${index + 1}: recipient "${recipient}" is not a UUID.`);
    }
    if (rule.boardId.trim() && !UUID.test(rule.boardId.trim())) {
      errors.push(`Rule ${index + 1}: board id "${rule.boardId.trim()}" is not a UUID.`);
    }
  }
  enabled.forEach((entry, position) => {
    if (isCatchAllRule(entry.rule) && position !== enabled.length - 1) {
      errors.push(`Rule ${entry.index + 1}: a catch-all rule must be the last enabled rule.`);
    }
  });
  return errors;
}

export interface MoveResult {
  rules: RoutingRuleDraft[];
  error?: string;
}

/** Reorders rules (drag or keyboard) and refuses to strand a catch-all. */
export function moveRule(rules: RoutingRuleDraft[], from: number, to: number): MoveResult {
  if (from === to || from < 0 || to < 0 || from >= rules.length || to >= rules.length) {
    return { rules };
  }
  const next = [...rules];
  const [moved] = next.splice(from, 1);
  next.splice(to, 0, moved);

  const enabled = next.map((rule, index) => ({ rule, index })).filter((entry) => entry.rule.enabled);
  const catchAll = enabled.find((entry) => isCatchAllRule(entry.rule));
  if (catchAll && catchAll.index !== enabled[enabled.length - 1].index) {
    return { rules, error: "Catch-all rule must stay last; move it below the other enabled rules." };
  }
  return { rules: next };
}

/** Moves one rule by one position (keyboard up/down). */
export function moveRuleBy(rules: RoutingRuleDraft[], index: number, delta: number): MoveResult {
  return moveRule(rules, index, index + delta);
}

/**
 * Alert routing helpers for the automation editor.
 *
 * The server evaluates `execution_policy.alert_routing` in order with
 * first-match-wins, then falls back to `alert_fallback_recipients`. These
 * helpers mirror that contract in the UI: starter templates, a preview of the
 * resulting order, conflict detection and an atomic bulk append.
 */

/**
 * API-shaped rule used by templates, bulk add and the routing preview.
 *
 * The editor above works on the camelCase `RoutingRuleDraft`; both models
 * serialize to the same server JSON (`priorities`, `type_keys`,
 * `assignee_ids`, `board_id`, `recipients`). Keep the two field lists and
 * their catch-all semantics (`isCatchAllRule` / `isCatchAll`) in sync when the
 * API model changes.
 */
export interface AlertRoute {
  enabled?: boolean;
  priorities?: string[];
  type_keys?: string[];
  assignee_ids?: string[];
  board_id?: string;
  recipients: string[];
}

export type RoutingTemplateId = "critical-only" | "per-board" | "per-assignee" | "fallback";

export interface RoutingTemplateContext {
  recipient: string;
  boardId?: string;
  assigneeId?: string;
}

export interface RoutingTemplate {
  id: RoutingTemplateId;
  name: string;
  description: string;
  /** Context field the template needs before it can build a route. */
  needs?: "board" | "assignee";
  build: (context: RoutingTemplateContext) => AlertRoute | null;
}

const clean = (values: string[] | undefined) => (values ?? []).map((value) => value.trim()).filter(Boolean);

export const ROUTING_TEMPLATES: RoutingTemplate[] = [
  {
    id: "critical-only",
    name: "Critical only",
    description: "Route critical tasks to one recipient.",
    build: ({ recipient }) =>
      recipient.trim() ? { priorities: ["critical"], recipients: [recipient.trim()] } : null,
  },
  {
    id: "per-board",
    name: "Per board",
    description: "Route every task on one board to a recipient.",
    needs: "board",
    build: ({ recipient, boardId }) =>
      recipient.trim() && boardId?.trim()
        ? { board_id: boardId.trim(), recipients: [recipient.trim()] }
        : null,
  },
  {
    id: "per-assignee",
    name: "Per assignee",
    description: "Route tasks assigned to one person.",
    needs: "assignee",
    build: ({ recipient, assigneeId }) =>
      recipient.trim() && assigneeId?.trim()
        ? { assignee_ids: [assigneeId.trim()], recipients: [recipient.trim()] }
        : null,
  },
  {
    id: "fallback",
    name: "Fallback",
    description: "Catch-all for anything no earlier rule matched. Always sorted last.",
    build: ({ recipient }) => (recipient.trim() ? { recipients: [recipient.trim()] } : null),
  },
];

export function templateById(id: RoutingTemplateId): RoutingTemplate | undefined {
  return ROUTING_TEMPLATES.find((template) => template.id === id);
}

export function hasCriteria(route: AlertRoute): boolean {
  return (
    clean(route.priorities).length > 0 ||
    clean(route.type_keys).length > 0 ||
    clean(route.assignee_ids).length > 0 ||
    Boolean(route.board_id?.trim())
  );
}

export function isCatchAll(route: AlertRoute): boolean {
  return !hasCriteria(route);
}

/** Canonical criteria, used to spot rules that can never match. */
export function routeSignature(route: AlertRoute): string {
  return JSON.stringify({
    priorities: [...clean(route.priorities)].sort(),
    type_keys: [...clean(route.type_keys)].sort(),
    assignee_ids: [...clean(route.assignee_ids)].sort(),
    board_id: route.board_id?.trim() ?? "",
  });
}

export type RoutingConflictKind = "duplicate-criteria" | "unreachable" | "missing-recipients";

export interface RoutingConflict {
  kind: RoutingConflictKind;
  /** Zero-based index in the previewed order. */
  index: number;
  message: string;
}

export interface RoutingPreview {
  routes: AlertRoute[];
  conflicts: RoutingConflict[];
  /** True when the preview moved a catch-all rule to the end. */
  reordered: boolean;
}

/**
 * Appends rules and shows the order the server will evaluate. Catch-all rules
 * are moved last (stable), then the list is checked for rules that can never
 * match: duplicates of earlier criteria and anything after a catch-all.
 */
export function previewRoutingAdd(existing: AlertRoute[], additions: AlertRoute[]): RoutingPreview {
  const combined = [...existing, ...additions];
  const conditional = combined.filter((route) => !isCatchAll(route));
  const fallbacks = combined.filter(isCatchAll);
  const routes = [...conditional, ...fallbacks];
  const reordered = routes.some((route, index) => route !== combined[index]);

  const conflicts: RoutingConflict[] = [];
  const seen = new Map<string, number>();
  routes.forEach((route, index) => {
    if (clean(route.recipients).length === 0) {
      conflicts.push({
        kind: "missing-recipients",
        index,
        message: `Rule ${index + 1} has no recipients.`,
      });
    }
    const earlierCatchAll = routes.slice(0, index).find(isCatchAll);
    if (earlierCatchAll) {
      conflicts.push({
        kind: "unreachable",
        index,
        message: `Rule ${index + 1} comes after a catch-all and can never match.`,
      });
    }
    const signature = routeSignature(route);
    const previous = seen.get(signature);
    if (previous !== undefined) {
      conflicts.push({
        kind: "duplicate-criteria",
        index,
        message: `Rule ${index + 1} duplicates rule ${previous + 1}; the later one can never match.`,
      });
    } else {
      seen.set(signature, index);
    }
  });

  return { routes, conflicts, reordered };
}

export interface RoutingApplyResult {
  ok: boolean;
  routes: AlertRoute[];
  conflicts: RoutingConflict[];
  error?: unknown;
}

/**
 * Atomically appends rules. Nothing is persisted when the preview has
 * conflicts, and if persisting fails the previous routes are returned
 * unchanged (rollback).
 */
export async function applyRoutingAdd(
  existing: AlertRoute[],
  additions: AlertRoute[],
  persist: (routes: AlertRoute[]) => void | Promise<void>,
): Promise<RoutingApplyResult> {
  const preview = previewRoutingAdd(existing, additions);
  if (preview.conflicts.length > 0) {
    return { ok: false, routes: existing, conflicts: preview.conflicts };
  }
  try {
    await persist(preview.routes);
    return { ok: true, routes: preview.routes, conflicts: [] };
  } catch (error) {
    return { ok: false, routes: existing, conflicts: [], error };
  }
}

// Mirrors internal/shared/id.UUIDPattern: lowercase canonical UUIDv4, the exact
// set the automation policy validator accepts.
export const ROUTING_UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

const ROUTE_FIELDS = new Set([
  "enabled", "priorities", "type_keys", "assignee_ids", "board_id", "recipients",
]);

function stringArray(value: unknown, field: string, index: number): string[] | undefined {
  if (value === undefined || value === null) return undefined;
  if (!Array.isArray(value) || !value.every((entry) => typeof entry === "string")) {
    throw new Error(`Rule ${index + 1}: ${field} must be an array of strings.`);
  }
  return value.map((entry) => entry.trim()).filter(Boolean);
}

/**
 * Validates and normalizes one routing rule. Criteria and recipients must be
 * string arrays, and a rule without a recipient can never notify anyone.
 */
export function normalizeAlertRoute(value: unknown, index = 0): AlertRoute {
  if (!value || typeof value !== "object" || Array.isArray(value)) {
    throw new Error(`Rule ${index + 1} must be an object.`);
  }
  const raw = value as Record<string, unknown>;
  const unknown = Object.keys(raw).filter((key) => !ROUTE_FIELDS.has(key));
  if (unknown.length > 0) {
    throw new Error(`Rule ${index + 1}: unknown field(s) ${unknown.join(", ")}.`);
  }
  const uuidArray = (values: string[], field: string) => {
    for (const entry of values) {
      if (!ROUTING_UUID_PATTERN.test(entry)) {
        throw new Error(`Rule ${index + 1}: ${field} entry "${entry}" is not a lowercase UUIDv4.`);
      }
    }
  };
  const recipients = stringArray(raw.recipients, "recipients", index);
  if (!recipients || recipients.length === 0) {
    throw new Error(`Rule ${index + 1}: recipients must be a non-empty array of strings.`);
  }
  uuidArray(recipients, "recipients");
  const route: AlertRoute = { recipients };
  const priorities = stringArray(raw.priorities, "priorities", index);
  if (priorities?.length) route.priorities = priorities;
  const typeKeys = stringArray(raw.type_keys, "type_keys", index);
  if (typeKeys?.length) route.type_keys = typeKeys;
  const assigneeIds = stringArray(raw.assignee_ids, "assignee_ids", index);
  if (assigneeIds?.length) {
    uuidArray(assigneeIds, "assignee_ids");
    route.assignee_ids = assigneeIds;
  }
  if (raw.board_id !== undefined && raw.board_id !== null) {
    if (typeof raw.board_id !== "string") throw new Error(`Rule ${index + 1}: board_id must be a string.`);
    if (raw.board_id.trim()) {
      if (!ROUTING_UUID_PATTERN.test(raw.board_id.trim())) {
        throw new Error(`Rule ${index + 1}: board_id must be a lowercase UUIDv4.`);
      }
      route.board_id = raw.board_id.trim();
    }
  }
  if (raw.enabled !== undefined) {
    if (typeof raw.enabled !== "boolean") throw new Error(`Rule ${index + 1}: enabled must be a boolean.`);
    route.enabled = raw.enabled;
  }
  return route;
}

export function parseAlertRoutes(value: unknown): AlertRoute[] {
  if (!Array.isArray(value)) throw new Error("Routing rules must be a JSON array.");
  return value.map((entry, index) => normalizeAlertRoute(entry, index));
}

/** Parses the routing JSON blob; empty means no rules. Throws on invalid JSON. */
export function parseRouting(value: string): AlertRoute[] {
  const trimmed = value.trim();
  if (!trimmed) return [];
  return parseAlertRoutes(JSON.parse(trimmed) as unknown);
}
