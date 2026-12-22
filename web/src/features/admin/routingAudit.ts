import type { AutomationRoutingSnapshot } from "@/lib/api";

export interface RoutingDiffRow {
  field: "alert_routing" | "alert_fallback_recipients";
  label: string;
  before: string;
  after: string;
}

const render = (value: unknown): string => {
  if (Array.isArray(value) && value.length === 0) return "[]";
  return JSON.stringify(value ?? [], null, 0);
};

/** Field-level diff between two routing snapshots, in display order. */
export function routingDiff(before: AutomationRoutingSnapshot, after: AutomationRoutingSnapshot): RoutingDiffRow[] {
  const rows: RoutingDiffRow[] = [];
  if (render(before.alert_routing) !== render(after.alert_routing)) {
    rows.push({
      field: "alert_routing",
      label: "Routing",
      before: render(before.alert_routing),
      after: render(after.alert_routing),
    });
  }
  if (render(before.alert_fallback_recipients) !== render(after.alert_fallback_recipients)) {
    rows.push({
      field: "alert_fallback_recipients",
      label: "Fallback",
      before: render(before.alert_fallback_recipients),
      after: render(after.alert_fallback_recipients),
    });
  }
  return rows;
}

export interface PageBounds {
  offset: number;
  hasPrevious: boolean;
  hasNext: boolean;
}

/** Clamped offset and page navigation flags for one page of audit entries. */
export function pageBounds(total: number, pageSize: number, page: number): PageBounds {
  const size = Math.max(1, pageSize);
  const pages = Math.max(1, Math.ceil(Math.max(0, total) / size));
  const current = Math.min(Math.max(0, page), pages - 1);
  return {
    offset: current * size,
    hasPrevious: current > 0,
    hasNext: current + 1 < pages,
  };
}

/** Short human label for one routing rule in the reorder list. */
export function routeLabel(route: Record<string, unknown>, index: number): string {
  const parts: string[] = [];
  for (const key of ["priorities", "types", "states", "board_id", "recipients", "assignees"]) {
    const value = route[key];
    if (Array.isArray(value) && value.length > 0) parts.push(`${key}: ${value.join(", ")}`);
    else if (typeof value === "string" && value) parts.push(`${key}: ${value}`);
  }
  return parts.length > 0 ? parts.join(" · ") : `Rule ${index + 1}`;
}

/** Parses the JSON editor, returning [] for invalid or non-array input. */
export function parseRouting(text: string): Array<Record<string, unknown>> {
  try {
    const parsed: unknown = JSON.parse(text);
    return Array.isArray(parsed) ? (parsed as Array<Record<string, unknown>>) : [];
  } catch {
    return [];
  }
}

/** Moves one routing rule, returning the pretty-printed JSON array. */
export function reorderRouting(text: string, from: number, to: number): string {
  const routes = [...parseRouting(text)];
  if (from < 0 || from >= routes.length || to < 0 || to >= routes.length || from === to) return text;
  const [moved] = routes.splice(from, 1);
  routes.splice(to, 0, moved);
  return JSON.stringify(routes, null, 2);
}
