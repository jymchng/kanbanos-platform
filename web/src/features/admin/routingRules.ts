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

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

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

export function isCatchAll(rule: RoutingRuleDraft): boolean {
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
    if (isCatchAll(entry.rule) && position !== enabled.length - 1) {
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
  const catchAll = enabled.find((entry) => isCatchAll(entry.rule));
  if (catchAll && catchAll.index !== enabled[enabled.length - 1].index) {
    return { rules, error: "Catch-all rule must stay last; move it below the other enabled rules." };
  }
  return { rules: next };
}

/** Moves one rule by one position (keyboard up/down). */
export function moveRuleBy(rules: RoutingRuleDraft[], index: number, delta: number): MoveResult {
  return moveRule(rules, index, index + delta);
}
