/** The board's task drawer is deep-linkable through the `task` query param. */
export const DRAWER_TASK_PARAM = "task";

export function drawerTaskFromParams(params: URLSearchParams): string | null {
  return params.get(DRAWER_TASK_PARAM);
}

/** Returns a copy of `params` with the drawer task set or removed. */
export function withDrawerTask(params: URLSearchParams, taskId: string | null): URLSearchParams {
  const next = new URLSearchParams(params);
  if (taskId) next.set(DRAWER_TASK_PARAM, taskId);
  else next.delete(DRAWER_TASK_PARAM);
  return next;
}
