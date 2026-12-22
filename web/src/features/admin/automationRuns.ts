import type { AutomationRunParams } from "@/lib/api";

/** Filter form state for the automation run history table. */
export interface AutomationRunFilters {
  status: string;
  trigger: string;
  taskId: string;
  /** "" = all, "true" = dry runs only, "false" = real runs only. */
  dryRun: string;
}

export const EMPTY_RUN_FILTERS: AutomationRunFilters = { status: "", trigger: "", taskId: "", dryRun: "" };

/** Maps the form state and a zero-based page to the runs API query. */
export function automationRunQuery(
  filters: AutomationRunFilters,
  page: number,
  limit: number,
): AutomationRunParams {
  return {
    limit,
    offset: Math.max(0, page) * limit,
    ...(filters.status ? { status: filters.status } : {}),
    ...(filters.trigger.trim() ? { trigger: filters.trigger.trim() } : {}),
    ...(filters.taskId.trim() ? { task_id: filters.taskId.trim() } : {}),
    ...(filters.dryRun ? { dry_run: filters.dryRun === "true" } : {}),
  };
}

/** Human label for a run row, keeping dry runs distinct from real runs. */
export function runLabel(run: { dry_run?: boolean; status: string }): string {
  return run.dry_run ? "dry run" : run.status;
}

/** A retry is only meaningful for a finished run with failed actions. */
export function canRetry(run: {
  dry_run?: boolean;
  status: string;
  action_results?: Array<{ status: string }>;
}): boolean {
  return !run.dry_run && run.status !== "running" &&
    (run.action_results ?? []).some((action) => action.status === "failed");
}

/** Replay any finished run; dry runs are replayed as dry runs by the caller. */
export function canReplay(run: { status: string }): boolean {
  return run.status !== "running";
}
