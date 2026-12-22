// View switching for a board. The board definition owns which presentations are
// allowed (`allowed_views`) and which one opens first (`default_view`); this
// module maps that configuration onto the views the web app implements.

import type { BoardDefinition } from "@/lib/api";

export type BoardViewMode = "kanban" | "list" | "calendar" | "workload";

export const BOARD_VIEW_LABELS: Record<BoardViewMode, string> = {
  kanban: "Board",
  list: "List",
  calendar: "Calendar",
  workload: "Workload",
};

export const BOARD_VIEW_ORDER: BoardViewMode[] = ["kanban", "list", "calendar", "workload"];

/**
 * Maps `allowed_views` to implemented views. The list view renders the
 * `table` presentation too, so either entry enables it.
 */
export function allowedViewModes(definition?: BoardDefinition | null): BoardViewMode[] {
  const allowed = definition?.allowed_views;
  if (!allowed || allowed.length === 0) return [...BOARD_VIEW_ORDER];
  const modes: BoardViewMode[] = [];
  if (allowed.includes("kanban")) modes.push("kanban");
  if (allowed.includes("list") || allowed.includes("table")) modes.push("list");
  if (allowed.includes("calendar")) modes.push("calendar");
  // Workload is a web-side projection over the same snapshot, not a board
  // presentation the server needs to allow.
  modes.push("workload");
  return modes.length > 0 ? modes : ["kanban"];
}

/** Resolves a requested view (usually `?view=`) against the board's config. */
export function resolveViewMode(
  requested: string | null,
  definition?: BoardDefinition | null,
): BoardViewMode {
  const modes = allowedViewModes(definition);
  if (requested && (modes as string[]).includes(requested)) return requested as BoardViewMode;
  const preferred = definition?.default_view;
  const mapped = preferred === "table" ? "list" : preferred;
  if (mapped && (modes as string[]).includes(mapped)) return mapped as BoardViewMode;
  return modes[0];
}
