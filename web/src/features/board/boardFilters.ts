// Filter model for the kanban board plus the helpers that keep it in sync
// with saved views. Saved views are stored server-side as free-form JSONB
// (`SavedView.config`); the shape below is the contract this UI writes.

import type { Card } from "@/lib/api";

export type CancelledFilter = "any" | "only" | "exclude";

export interface BoardFilters {
  text: string;
  typeKeys: string[];
  priorities: string[];
  assigneeIds: string[];
  componentIds: string[];
  fixVersionIds: string[];
  tags: string[];
  /** Cancelled-card filter: any keeps everything, only/exclude narrow it. */
  cancelled: CancelledFilter;
  /** Milestone ids; empty means every milestone. */
  milestoneIds?: string[];
}

/** Sentinel used by the assignee filter to mean "cards with no assignee". */
export const UNASSIGNED = "__unassigned__";

export function emptyFilters(): BoardFilters {
  return { text: "", typeKeys: [], priorities: [], assigneeIds: [], componentIds: [], fixVersionIds: [], tags: [], cancelled: "any", milestoneIds: [] };
}

export function countActiveFilters(filters: BoardFilters): number {
  return (
    (filters.text.trim() ? 1 : 0) +
    filters.typeKeys.length +
    filters.priorities.length +
    filters.assigneeIds.length +
    filters.componentIds.length +
    filters.fixVersionIds.length +
    filters.tags.length +
    (filters.cancelled !== "any" ? 1 : 0) +
    (filters.milestoneIds?.length ?? 0)
  );
}

export function toggleValue(values: string[], value: string): string[] {
  return values.includes(value) ? values.filter((item) => item !== value) : [...values, value];
}

export interface CardMatchContext {
  assigneeName?: (id: string) => string;
}

/**
 * The server applies the same rules to boards that are not fully loaded
 * (boardCardFilterFromQuery and cardTextExpr); change both together. The text
 * rules of both are tested with cardTextExamples.json.
 *
 * A card matches when every active filter group matches (AND across groups,
 * OR within a group, e.g. any of the selected tags).
 */
export function matchesFilters(card: Card, filters: BoardFilters, context: CardMatchContext = {}): boolean {
  if (filters.typeKeys.length > 0 && !filters.typeKeys.includes(card.type_key)) return false;

  if (filters.cancelled === "only" && !card.cancelled_at) return false;
  if (filters.cancelled === "exclude" && card.cancelled_at) return false;

  if ((filters.milestoneIds?.length ?? 0) > 0) {
    if (!card.milestone_id || !filters.milestoneIds!.includes(card.milestone_id)) return false;
  }

  const priority = (card.priority ?? "").toLowerCase();
  if (filters.priorities.length > 0 && !filters.priorities.includes(priority)) return false;

  if (filters.assigneeIds.length > 0) {
    const assignees = card.assignee_ids ?? [];
    const matches = filters.assigneeIds.some((id) =>
      id === UNASSIGNED ? assignees.length === 0 : assignees.includes(id),
    );
    if (!matches) return false;
  }

  if (filters.componentIds.length > 0 && !(card.component_ids ?? []).some((id) => filters.componentIds.includes(id))) {
    return false;
  }
  if (filters.fixVersionIds.length > 0 && !(card.fix_version_ids ?? []).some((id) => filters.fixVersionIds.includes(id))) {
    return false;
  }

  if (filters.tags.length > 0 && !(card.tags ?? []).some((tag) => filters.tags.includes(tag))) return false;

  const needle = filters.text.trim().toLowerCase();
  if (!needle) return true;
  const names = (card.assignee_ids ?? []).map((id) => context.assigneeName?.(id) ?? id);
  const shown = [
    card.title,
    String(card.number),
    card.type_key,
    priority,
    card.state_key,
    card.cancelled_at ? "cancelled" : "",
    ...(card.tags ?? []),
  ]
    .filter(Boolean)
    .join(" ");
  return [shown, ...names].some((text) => text.toLowerCase().includes(needle));
}

export interface SavedViewConfig {
  version: 1;
  filters: BoardFilters;
}

export function serializeViewConfig(filters: BoardFilters): SavedViewConfig {
  return { version: 1, filters };
}

function stringList(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : [];
}

/** Defensive parser: views are free-form JSONB and may come from older clients. */
export function sanitizeFilters(value: unknown): BoardFilters {
  if (!value || typeof value !== "object") return emptyFilters();
  const raw = value as Record<string, unknown>;
  const cancelled =
    raw.cancelled === "only" || raw.cancelled === "exclude" ? (raw.cancelled as CancelledFilter) : "any";
  return {
    text: typeof raw.text === "string" ? raw.text : "",
    typeKeys: stringList(raw.typeKeys),
    priorities: stringList(raw.priorities),
    assigneeIds: stringList(raw.assigneeIds),
    componentIds: stringList(raw.componentIds),
    fixVersionIds: stringList(raw.fixVersionIds),
    tags: stringList(raw.tags),
    cancelled,
    milestoneIds: stringList(raw.milestoneIds),
  };
}

export function parseViewConfig(config: unknown): BoardFilters | null {
  if (!config || typeof config !== "object") return null;
  const raw = config as Record<string, unknown>;
  if ("filters" in raw) return sanitizeFilters(raw.filters);
  if ("text" in raw || "typeKeys" in raw || "assigneeIds" in raw || "cancelled" in raw) return sanitizeFilters(raw);
  return null;
}

// ---------------------------------------------------------------------------
// URL state: board links carry the active view and filters so they can be
// shared. Lists use repeated params (type=a&type=b) to stay unambiguous.
// ---------------------------------------------------------------------------

const FILTER_PARAM_KEYS = ["q", "type", "priority", "assignee", "component", "fix_version", "tag", "cancelled", "milestone"] as const;

export function filtersFromSearchParams(params: URLSearchParams): BoardFilters {
  const cancelledParam = params.get("cancelled");
  return {
    text: params.get("q") ?? "",
    typeKeys: params.getAll("type").filter(Boolean),
    priorities: params.getAll("priority").filter(Boolean),
    assigneeIds: params.getAll("assignee").filter(Boolean),
    componentIds: params.getAll("component").filter(Boolean),
    fixVersionIds: params.getAll("fix_version").filter(Boolean),
    tags: params.getAll("tag").filter(Boolean),
    cancelled: cancelledParam === "only" ? "only" : cancelledParam === "active" ? "exclude" : "any",
    milestoneIds: params.getAll("milestone").filter(Boolean),
  };
}

export function hasFilterParams(params: URLSearchParams): boolean {
  return FILTER_PARAM_KEYS.some((key) => params.getAll(key).some((value) => value !== ""));
}

export function filtersToSearchParams(filters: BoardFilters, viewId: string | null): URLSearchParams {
  const params = new URLSearchParams();
  if (viewId) params.set("view", viewId);
  if (filters.text.trim()) params.set("q", filters.text);
  for (const value of filters.typeKeys) params.append("type", value);
  for (const value of filters.priorities) params.append("priority", value);
  for (const value of filters.assigneeIds) params.append("assignee", value);
  for (const value of filters.componentIds) params.append("component", value);
  for (const value of filters.fixVersionIds) params.append("fix_version", value);
  for (const value of filters.tags) params.append("tag", value);
  for (const value of filters.milestoneIds ?? []) params.append("milestone", value);
  if (filters.cancelled === "only") params.set("cancelled", "only");
  else if (filters.cancelled === "exclude") params.set("cancelled", "active");
  return params;
}

// ---------------------------------------------------------------------------
// Per-board default saved view (a user preference; the API has no field for
// it, so it lives next to the board in this browser).
// ---------------------------------------------------------------------------

const DEFAULT_VIEW_KEY_PREFIX = "kanbanos_board_default_view:";

function defaultViewKey(boardId: string, identityId: string): string {
  return `${DEFAULT_VIEW_KEY_PREFIX}${boardId}:${identityId || "anonymous"}`;
}

export function readDefaultView(boardId: string, identityId: string): string | null {
  if (!boardId || !localStorageAvailable()) return null;
  try {
    return window.localStorage.getItem(defaultViewKey(boardId, identityId));
  } catch {
    return null;
  }
}

export function writeDefaultView(boardId: string, identityId: string, viewId: string | null): void {
  if (!boardId || !localStorageAvailable()) return;
  try {
    if (viewId) window.localStorage.setItem(defaultViewKey(boardId, identityId), viewId);
    else window.localStorage.removeItem(defaultViewKey(boardId, identityId));
  } catch {
    // storage unavailable; the choice lasts for this session only
  }
}

// ---------------------------------------------------------------------------
// localStorage fallback (used only when the views API is unavailable)
// ---------------------------------------------------------------------------

export interface LocalSavedView {
  id: string;
  name: string;
  filters: BoardFilters;
  created_at: string;
}

const LOCAL_KEY_PREFIX = "kanbanos_board_views:";

function localStorageAvailable(): boolean {
  try {
    return typeof window !== "undefined" && !!window.localStorage;
  } catch {
    return false;
  }
}

export function readLocalViews(boardId: string): LocalSavedView[] {
  if (!boardId || !localStorageAvailable()) return [];
  try {
    const raw = window.localStorage.getItem(`${LOCAL_KEY_PREFIX}${boardId}`);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const views: LocalSavedView[] = [];
    for (const item of parsed) {
      if (!item || typeof item !== "object") continue;
      const view = item as Record<string, unknown>;
      if (typeof view.id !== "string" || typeof view.name !== "string") continue;
      views.push({
        id: view.id,
        name: view.name,
        filters: sanitizeFilters(view.filters),
        created_at: typeof view.created_at === "string" ? view.created_at : "",
      });
    }
    return views;
  } catch {
    return [];
  }
}

export function writeLocalViews(boardId: string, views: LocalSavedView[]): void {
  if (!boardId || !localStorageAvailable()) return;
  try {
    window.localStorage.setItem(`${LOCAL_KEY_PREFIX}${boardId}`, JSON.stringify(views));
  } catch {
    // storage unavailable or full; views stay in memory for this session
  }
}

export function newLocalViewId(): string {
  return `local-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
}
