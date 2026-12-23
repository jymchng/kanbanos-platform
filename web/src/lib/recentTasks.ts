/**
 * Persisted "recently opened" tasks for the command palette.
 *
 * Entries are stored per workspace in localStorage, newest first, deduped by
 * task id and capped so the list stays small. A window event lets the shell
 * refresh immediately when a task is opened.
 */

export interface RecentTask {
  id: string;
  number: number;
  title: string;
  stateKey: string;
}

export const RECENT_TASKS_LIMIT = 12;
export const RECENT_TASKS_EVENT = "kanbanos:recent-tasks";

const storageKey = (workspaceId: string) => `kanbanos_recent_tasks:${workspaceId}`;

function isRecentTask(value: unknown): value is RecentTask {
  if (!value || typeof value !== "object") return false;
  const entry = value as Record<string, unknown>;
  return (
    typeof entry.id === "string" &&
    entry.id !== "" &&
    typeof entry.number === "number" &&
    Number.isInteger(entry.number) &&
    entry.number > 0 &&
    typeof entry.title === "string" &&
    entry.title !== "" &&
    typeof entry.stateKey === "string" &&
    entry.stateKey !== ""
  );
}

/** Reads the workspace's recent tasks, newest first. Corrupt data is ignored. */
export function readRecentTasks(workspaceId: string): RecentTask[] {
  if (!workspaceId || typeof window === "undefined") return [];
  try {
    const raw = window.localStorage.getItem(storageKey(workspaceId));
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter(isRecentTask).slice(0, RECENT_TASKS_LIMIT);
  } catch {
    return [];
  }
}

/**
 * Records an opened task at the front of the list, removing any earlier entry
 * for the same task and trimming to the cap. Returns the new list.
 */
export function recordRecentTask(workspaceId: string, task: RecentTask): RecentTask[] {
  if (!workspaceId || !task.id) return readRecentTasks(workspaceId);
  const next = [
    task,
    ...readRecentTasks(workspaceId).filter((entry) => entry.id !== task.id),
  ].slice(0, RECENT_TASKS_LIMIT);
  if (typeof window !== "undefined") {
    try {
      window.localStorage.setItem(storageKey(workspaceId), JSON.stringify(next));
      window.dispatchEvent(new CustomEvent(RECENT_TASKS_EVENT, { detail: { workspaceId } }));
    } catch {
      // Storage unavailable: the palette simply shows nothing persisted.
    }
  }
  return next;
}
