/** Remembers the last workspace visited so deep links work outside workspace routes. */

const LAST_WORKSPACE_KEY = "kanbanos_last_workspace";

export function lastWorkspaceId(): string | null {
  try {
    return window.localStorage.getItem(LAST_WORKSPACE_KEY);
  } catch {
    return null;
  }
}

export function rememberWorkspaceId(workspaceId: string | null | undefined): void {
  if (!workspaceId) return;
  try {
    window.localStorage.setItem(LAST_WORKSPACE_KEY, workspaceId);
  } catch {
    // storage unavailable; deep links fall back to the route param
  }
}
