// Workload aggregation for the board's workload view. A card's points come
// from its story_points/points/estimate field (falling back to one point), and
// each assignee on a card carries that card's full points so the view answers
// "who is on the hook for this work".

import type { Card } from "@/lib/api";
import { formatNumber } from "@/lib/format";

export const UNASSIGNED_WORKLOAD = "__unassigned__";
export const DEFAULT_ASSIGNEE_CAPACITY = 8;

export interface WorkloadRow {
  id: string;
  name: string;
  cards: Card[];
  openCards: number;
  points: number;
  capacity: number;
  overloaded: boolean;
}

/** Points for one card: a numeric field wins, otherwise one point per card. */
export function cardPoints(card: Card): number {
  const fields = card.fields ?? {};
  for (const key of ["story_points", "points", "estimate"]) {
    const value = fields[key];
    if (typeof value === "number" && Number.isFinite(value) && value >= 0) return value;
    if (typeof value === "string" && value.trim() !== "") {
      const parsed = Number(value);
      if (Number.isFinite(parsed) && parsed >= 0) return parsed;
    }
  }
  return 1;
}

export interface WorkloadOptions {
  capacity?: number;
  assigneeName?: (id: string) => string;
}

/**
 * Groups open (non-cancelled) cards by assignee. Cards with no assignee go to
 * one Unassigned bucket. Rows are ordered by points, then name, so the busiest
 * people surface first.
 */
export function buildWorkload(cards: Card[], options: WorkloadOptions = {}): WorkloadRow[] {
  const capacity = options.capacity ?? DEFAULT_ASSIGNEE_CAPACITY;
  const nameOf = options.assigneeName ?? ((id: string) => id);
  const byId = new Map<string, WorkloadRow>();

  const rowFor = (id: string, name: string): WorkloadRow => {
    const existing = byId.get(id);
    if (existing) return existing;
    const row: WorkloadRow = {
      id, name, cards: [], openCards: 0, points: 0, capacity, overloaded: false,
    };
    byId.set(id, row);
    return row;
  };

  for (const card of cards) {
    if (card.cancelled_at) continue;
    const points = cardPoints(card);
    const assignees = card.assignee_ids ?? [];
    if (assignees.length === 0) {
      const row = rowFor(UNASSIGNED_WORKLOAD, "Unassigned");
      row.cards.push(card);
      row.openCards += 1;
      row.points += points;
      continue;
    }
    for (const assignee of assignees) {
      const row = rowFor(assignee, nameOf(assignee));
      row.cards.push(card);
      row.openCards += 1;
      row.points += points;
    }
  }

  const rows = Array.from(byId.values());
  for (const row of rows) row.overloaded = row.points > capacity;
  rows.sort((a, b) => {
    if (a.id === UNASSIGNED_WORKLOAD) return 1;
    if (b.id === UNASSIGNED_WORKLOAD) return -1;
    if (b.points !== a.points) return b.points - a.points;
    return a.name.localeCompare(b.name);
  });
  return rows;
}

/** Trims a floating point total for display: 3, 3.5, not 3.50. */
export function formatPoints(points: number): string {
  return formatNumber(points, "", { maximumFractionDigits: 1 });
}
