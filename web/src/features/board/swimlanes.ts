// Swimlane grouping for the kanban board. A lane is a horizontal slice of the
// board (assignee, priority or task type) that keeps the workflow columns and
// their drag targets. Filters run before grouping, so a lane only ever holds
// cards that passed the board filters.

import type { Card, ColumnWithCards } from "@/lib/api";
import { UNASSIGNED } from "./boardFilters";

export type SwimlaneGroup = "none" | "assignee" | "priority" | "type";

export const SWIMLANE_OPTIONS: Array<{ value: SwimlaneGroup; label: string }> = [
  { value: "none", label: "No swimlanes" },
  { value: "assignee", label: "Swimlane by assignee" },
  { value: "priority", label: "Swimlane by priority" },
  { value: "type", label: "Swimlane by type" },
];

const PRIORITY_ORDER = ["critical", "high", "medium", "low", "none"];

export interface Swimlane {
  /** Stable group key, unique within the current grouping. */
  key: string;
  label: string;
  /** Cards per board column key. Empty columns are omitted. */
  cardsByColumn: Map<string, Card[]>;
  total: number;
}

export interface SwimlaneOptions {
  assigneeName?: (id: string) => string;
  /** Selected filter values are kept as (possibly empty) lanes. */
  selectedAssigneeIds?: string[];
  selectedPriorities?: string[];
  selectedTypeKeys?: string[];
}

function laneOf(card: Card, group: SwimlaneGroup, options: SwimlaneOptions): { key: string; label: string } {
  switch (group) {
    case "assignee": {
      const id = card.assignee_ids?.[0];
      if (!id) return { key: UNASSIGNED, label: "Unassigned" };
      return { key: id, label: options.assigneeName?.(id) ?? id };
    }
    case "priority": {
      const priority = (card.priority ?? "").toLowerCase();
      return priority ? { key: priority, label: priority } : { key: "none", label: "No priority" };
    }
    case "type":
      return { key: card.type_key, label: card.type_key };
    default:
      return { key: "all", label: "All cards" };
  }
}

function sortKey(group: SwimlaneGroup, lane: Swimlane): [number, string] {
  if (group === "priority") {
    const index = PRIORITY_ORDER.indexOf(lane.key);
    return [index === -1 ? PRIORITY_ORDER.length : index, lane.key];
  }
  if (group === "assignee" && lane.key === UNASSIGNED) return [1, ""];
  return [0, lane.label.toLowerCase()];
}

/**
 * Builds the lanes for one grouping. Lanes are derived from the visible cards
 * plus any selected filter values, so an active filter that hides everything
 * still renders its lane with an explicit empty state instead of vanishing.
 */
export function buildSwimlanes(
  columns: ColumnWithCards[],
  group: SwimlaneGroup,
  options: SwimlaneOptions = {},
): Swimlane[] {
  if (group === "none") return [];
  const lanes = new Map<string, Swimlane>();
  const ensure = (key: string, label: string): Swimlane => {
    let lane = lanes.get(key);
    if (!lane) {
      lane = { key, label, cardsByColumn: new Map(), total: 0 };
      lanes.set(key, lane);
    }
    return lane;
  };

  if (group === "assignee") {
    for (const id of options.selectedAssigneeIds ?? []) {
      ensure(id, id === UNASSIGNED ? "Unassigned" : options.assigneeName?.(id) ?? id);
    }
  } else if (group === "priority") {
    for (const priority of options.selectedPriorities ?? []) {
      ensure(priority, priority);
    }
  } else if (group === "type") {
    for (const typeKey of options.selectedTypeKeys ?? []) {
      ensure(typeKey, typeKey);
    }
  }

  for (const column of columns) {
    for (const card of column.cards) {
      const { key, label } = laneOf(card, group, options);
      const lane = ensure(key, label);
      const cards = lane.cardsByColumn.get(column.column.key) ?? [];
      cards.push(card);
      lane.cardsByColumn.set(column.column.key, cards);
      lane.total += 1;
    }
  }

  return Array.from(lanes.values()).sort((a, b) => {
    const [aRank, aKey] = sortKey(group, a);
    const [bRank, bKey] = sortKey(group, b);
    if (aRank !== bRank) return aRank - bRank;
    return aKey.localeCompare(bKey);
  });
}

// ---------------------------------------------------------------------------
// Persistence: the chosen grouping is remembered per board and saved view.
// ---------------------------------------------------------------------------

const SWIMLANE_KEY_PREFIX = "kanbanos_board_swimlane:";

function swimlaneKey(boardId: string, viewId: string): string {
  return `${SWIMLANE_KEY_PREFIX}${boardId}:${viewId || "default"}`;
}

function isGroup(value: string | null): value is SwimlaneGroup {
  return value === "none" || value === "assignee" || value === "priority" || value === "type";
}

export function readSwimlane(boardId: string, viewId: string): SwimlaneGroup {
  if (!boardId || typeof window === "undefined") return "none";
  try {
    const stored = window.localStorage.getItem(swimlaneKey(boardId, viewId));
    return isGroup(stored) ? stored : "none";
  } catch {
    return "none";
  }
}

export function writeSwimlane(boardId: string, viewId: string, group: SwimlaneGroup): void {
  if (!boardId || typeof window === "undefined") return;
  try {
    if (group === "none") window.localStorage.removeItem(swimlaneKey(boardId, viewId));
    else window.localStorage.setItem(swimlaneKey(boardId, viewId), group);
  } catch {
    // storage unavailable; the choice lasts for this session only
  }
}
