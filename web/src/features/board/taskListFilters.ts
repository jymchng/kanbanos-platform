import type { TaskGroupBy } from "./taskGrouping";

/** Task-list state that belongs in the URL. */
export interface TaskListFilters {
  type: string;
  state: string;
  priority: string;
  blocked: string;
  resolution: string;
  sort: string;
  voted: boolean;
  milestone: string;
  component: string;
  affects: string;
  fix: string;
  group: TaskGroupBy;
  q: string;
}

export const emptyTaskListFilters: TaskListFilters = {
  type: "",
  state: "",
  priority: "",
  blocked: "",
  resolution: "",
  sort: "",
  voted: false,
  milestone: "",
  component: "",
  affects: "",
  fix: "",
  group: "none",
  q: "",
};

const GROUPS: TaskGroupBy[] = ["none", "component", "fix_version"];
const KEYS = {
  type: "type",
  state: "state",
  priority: "priority",
  blocked: "blocked",
  resolution: "resolution",
  sort: "sort",
  voted: "voted",
  milestone: "milestone",
  component: "component",
  affects: "affects",
  fix: "fix",
  group: "group",
  q: "q",
} as const;

/** Reads filters, tolerating missing and unknown values. */
export function parseTaskListFilters(params: URLSearchParams): TaskListFilters {
  const group = params.get(KEYS.group) as TaskGroupBy | null;
  return {
    type: params.get(KEYS.type) ?? "",
    state: params.get(KEYS.state) ?? "",
    priority: params.get(KEYS.priority) ?? "",
    blocked: params.get(KEYS.blocked) ?? "",
    resolution: params.get(KEYS.resolution) ?? "",
    sort: params.get(KEYS.sort) ?? "",
    voted: params.get(KEYS.voted) === "1",
    milestone: params.get(KEYS.milestone) ?? "",
    component: params.get(KEYS.component) ?? "",
    affects: params.get(KEYS.affects) ?? "",
    fix: params.get(KEYS.fix) ?? "",
    group: group && GROUPS.includes(group) ? group : "none",
    q: params.get(KEYS.q) ?? "",
  };
}

/**
 * Writes filters back, keeping unrelated keys (the open task and saved search)
 * and omitting defaults so a clean list has a clean URL.
 */
export function writeTaskListFilters(
  base: URLSearchParams,
  filters: TaskListFilters,
): URLSearchParams {
  const next = new URLSearchParams(base);
  const write = (key: string, value: string) => {
    if (value) next.set(key, value);
    else next.delete(key);
  };
  write(KEYS.type, filters.type);
  write(KEYS.state, filters.state);
  write(KEYS.priority, filters.priority);
  write(KEYS.blocked, filters.blocked);
  write(KEYS.resolution, filters.resolution);
  write(KEYS.sort, filters.sort);
  write(KEYS.voted, filters.voted ? "1" : "");
  write(KEYS.milestone, filters.milestone);
  write(KEYS.component, filters.component);
  write(KEYS.affects, filters.affects);
  write(KEYS.fix, filters.fix);
  write(KEYS.group, filters.group === "none" ? "" : filters.group);
  write(KEYS.q, filters.q);
  return next;
}

/** True when any filter narrows the list (search included). */
export function hasTaskListFilters(filters: TaskListFilters): boolean {
  return Object.entries(filters).some(([key, value]) =>
    key === "group" ? value !== "none" : typeof value === "boolean" ? value : value !== "",
  );
}
