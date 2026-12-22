// Pure helpers for the presence and board-activity page. Kept out of the
// components so the filtering, tone and pagination rules are testable without
// a DOM.

import type { AgentPresence, BoardActivityEntry, BoardActivityKind } from "@/lib/api";
import type { BadgeVariant } from "@/components/ui/Badge";
import { shortId } from "@/lib/format";

// ------------------------------------------------------------------ presence

/** Selectable active windows, in seconds (the API's active_within_seconds). */
export const PRESENCE_WINDOWS = [
  { value: 300, label: "5 minutes" },
  { value: 3600, label: "1 hour" },
  { value: 86400, label: "24 hours" },
] as const;

export const DEFAULT_PRESENCE_WINDOW = 3600;

export const PRESENCE_STATUSES = ["available", "busy", "offline", "disabled"] as const;

export type PresenceTone = "green" | "amber" | "slate" | "red";

export function presenceTone(status?: string): PresenceTone {
  switch ((status ?? "").toLowerCase()) {
    case "available":
      return "green";
    case "busy":
      return "amber";
    case "disabled":
      return "red";
    default:
      return "slate";
  }
}

export const presenceDotClass: Record<PresenceTone, string> = {
  green: "bg-emerald-400",
  amber: "bg-amber-400",
  slate: "bg-slate-400",
  red: "bg-red-400",
};

export function presenceStatusLabel(status?: string): string {
  const value = (status ?? "").trim().toLowerCase();
  return value === "" ? "unknown" : value;
}

/** A human label for an agent, falling back through name, handle and id. */
export function presenceName(presence: AgentPresence): string {
  return presence.agent_name?.trim() || presence.username?.trim() || shortId(presence.agent_id);
}

// ------------------------------------------------------------------ activity

export const ACTIVITY_PAGE_SIZE = 50;

export type ActivityKindFilter = "all" | BoardActivityKind;

export const ACTIVITY_KIND_OPTIONS: { value: ActivityKindFilter; label: string }[] = [
  { value: "all", label: "All entries" },
  { value: "transition", label: "Transitions" },
  { value: "comment", label: "Comments" },
  { value: "presence", label: "Presence" },
  { value: "task_event", label: "Task events" },
];

export function activityKindLabel(kind: string): string {
  switch (kind) {
    case "transition":
      return "Transition";
    case "comment":
      return "Comment";
    case "presence":
      return "Presence";
    case "task_event":
      return "Task event";
    default:
      return kind || "Event";
  }
}

export function activityKindVariant(kind: string): BadgeVariant {
  switch (kind) {
    case "transition":
      return "indigo";
    case "comment":
      return "blue";
    case "presence":
      return "green";
    case "task_event":
      return "slate";
    default:
      return "default";
  }
}

export function activityDotClass(kind: string): string {
  switch (kind) {
    case "transition":
      return "bg-indigo-400 ring-indigo-950";
    case "comment":
      return "bg-blue-400 ring-blue-950";
    case "presence":
      return "bg-emerald-400 ring-emerald-950";
    default:
      return "bg-slate-400 ring-slate-900";
  }
}

export interface ActivityFilters {
  kind: ActivityKindFilter;
  actor: string;
  task: string;
  text: string;
}

export const emptyActivityFilters: ActivityFilters = { kind: "all", actor: "", task: "", text: "" };

export function hasActiveActivityFilters(filters: ActivityFilters): boolean {
  return (
    filters.kind !== "all" ||
    filters.actor.trim() !== "" ||
    filters.task.trim() !== "" ||
    filters.text.trim() !== ""
  );
}

/** Filters are applied to the entries already loaded from the server. */
export function filterActivity(
  entries: BoardActivityEntry[],
  filters: ActivityFilters,
): BoardActivityEntry[] {
  const actor = filters.actor.trim().toLowerCase();
  const task = filters.task.trim().toLowerCase();
  const text = filters.text.trim().toLowerCase();
  return entries.filter((entry) => {
    if (filters.kind !== "all" && entry.kind !== filters.kind) return false;
    if (actor) {
      const haystack = [entry.actor_name, entry.actor_id, entry.actor_type].filter(Boolean).join(" ").toLowerCase();
      if (!haystack.includes(actor)) return false;
    }
    if (task) {
      const haystack = [entry.task_title, entry.task_id].filter(Boolean).join(" ").toLowerCase();
      if (!haystack.includes(task)) return false;
    }
    if (text) {
      // Search the text a reader can see, plus the payload note the row shows.
      const haystack = [
        entry.kind,
        entry.action,
        entry.summary,
        entry.task_title,
        entry.task_id,
        entry.actor_name,
        entry.actor_id,
        entry.actor_type,
        activityDetail(entry),
      ]
        .filter(Boolean)
        .join(" ")
        .toLowerCase();
      if (!haystack.includes(text)) return false;
    }
    return true;
  });
}

/** Display name for the actor of an entry; presence rows carry a name. */
export function activityActorLabel(entry: BoardActivityEntry): string {
  return entry.actor_name?.trim() || (entry.actor_id ? shortId(entry.actor_id) : "system");
}

/**
 * Extra text worth showing below an entry summary: a transition note from
 * the payload, when it is not already the summary.
 */
export function activityDetail(entry: BoardActivityEntry): string | null {
  if (!entry.payload || typeof entry.payload !== "object") return null;
  const note = (entry.payload as Record<string, unknown>).note;
  if (typeof note !== "string") return null;
  const trimmed = note.trim();
  if (!trimmed || trimmed === (entry.summary ?? "").trim()) return null;
  return trimmed;
}

/**
 * Offset of the next server page, or undefined when everything is loaded.
 * `loaded` is the number of entries fetched so far, `total` the server count.
 */
export function nextActivityOffset(loaded: number, total: number): number | undefined {
  if (!Number.isFinite(total) || total <= 0) return undefined;
  return loaded < total ? loaded : undefined;
}

const ACTIVITY_QUERY_KEYS = { kind: "kind", actor: "actor", task: "task", text: "q" } as const;

/** Reads feed filters from the URL so they survive reloads and paging. */
export function activityFiltersFromSearchParams(params: URLSearchParams): ActivityFilters {
  const requested = params.get(ACTIVITY_QUERY_KEYS.kind) ?? "all";
  const kind = ACTIVITY_KIND_OPTIONS.some((option) => option.value === requested)
    ? (requested as ActivityKindFilter)
    : "all";
  return {
    kind,
    actor: params.get(ACTIVITY_QUERY_KEYS.actor) ?? "",
    task: params.get(ACTIVITY_QUERY_KEYS.task) ?? "",
    text: params.get(ACTIVITY_QUERY_KEYS.text) ?? "",
  };
}

/**
 * Writes filters back to a URLSearchParams, keeping unrelated keys (the board
 * selection) and dropping defaults so the URL stays clean.
 */
export function activityFiltersToSearchParams(
  filters: ActivityFilters,
  base: URLSearchParams = new URLSearchParams(),
): URLSearchParams {
  const next = new URLSearchParams(base);
  const write = (key: string, value: string) => {
    if (value) next.set(key, value);
    else next.delete(key);
  };
  write(ACTIVITY_QUERY_KEYS.kind, filters.kind === "all" ? "" : filters.kind);
  write(ACTIVITY_QUERY_KEYS.actor, filters.actor);
  write(ACTIVITY_QUERY_KEYS.task, filters.task);
  write(ACTIVITY_QUERY_KEYS.text, filters.text);
  return next;
}

/** The board to show: the requested one when it exists, else the first. */
export function resolveActivityBoardId(requested: string | null, boardIds: string[]): string {
  if (requested && boardIds.includes(requested)) return requested;
  return boardIds[0] ?? "";
}
