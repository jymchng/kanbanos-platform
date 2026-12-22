import type { AutomationActionResult, AutomationRun } from "@/lib/api";

export type DiffState = "matching" | "fixed" | "failed" | "skipped" | "changed" | "missing";

export interface ActionSide {
  actionType: string;
  status: string;
  error?: string;
  startedAt?: string;
  finishedAt?: string | null;
}

export interface ActionDiffRow {
  index: number;
  actionType: string;
  origin?: ActionSide;
  child?: ActionSide;
  state: DiffState;
}

function side(result?: AutomationActionResult): ActionSide | undefined {
  if (!result) return undefined;
  return {
    actionType: result.action_type,
    status: result.status,
    error: result.error,
    startedAt: result.started_at,
    finishedAt: result.finished_at,
  };
}

function byIndex(run: AutomationRun): Map<number, AutomationActionResult> {
  const map = new Map<number, AutomationActionResult>();
  (run.action_results ?? []).forEach((result, position) => {
    map.set(result.index ?? position, result);
  });
  return map;
}

/**
 * Aligns an origin run with a retry/replay by action index. A completed retry of
 * a failed action is "fixed"; a failed child action is "failed"; skipped
 * actions stay "skipped"; equal outcomes are "matching".
 */
export function diffRunActions(origin: AutomationRun, child: AutomationRun): ActionDiffRow[] {
  const before = byIndex(origin);
  const after = byIndex(child);
  const indexes = Array.from(new Set([...before.keys(), ...after.keys()])).sort((a, b) => a - b);
  return indexes.map((index) => {
    const originResult = before.get(index);
    const childResult = after.get(index);
    const originSide = side(originResult);
    const childSide = side(childResult);
    const actionType = childSide?.actionType ?? originSide?.actionType ?? `action ${index}`;
    let state: DiffState;
    if (!originSide || !childSide) {
      state = "missing";
    } else if (childSide.status === "failed") {
      state = "failed";
    } else if (childSide.status === "skipped") {
      state = "skipped";
    } else if (originSide.status === "failed" && childSide.status === "completed") {
      state = "fixed";
    } else if (originSide.status === childSide.status && (originSide.error ?? "") === (childSide.error ?? "")) {
      state = "matching";
    } else {
      state = "changed";
    }
    return { index, actionType, origin: originSide, child: childSide, state };
  });
}

export type TimelineKind =
  | "run_started"
  | "action_started"
  | "action_finished"
  | "run_finished";

export interface TimelineEvent {
  id: string;
  kind: TimelineKind;
  at: string;
  label: string;
  actionType?: string;
  status?: string;
}

function timestamp(value?: string | null): number {
  if (!value) return Number.NaN;
  return new Date(value).getTime();
}

/** Started/finished events for a run and each of its actions, oldest first. */
export function runTimeline(run: AutomationRun): TimelineEvent[] {
  const events: TimelineEvent[] = [];
  if (run.started_at && !Number.isNaN(timestamp(run.started_at))) {
    events.push({
      id: `${run.id}:run_started`,
      kind: "run_started",
      at: run.started_at,
      label: `${run.kind ?? "run"} started`,
      status: "started",
    });
  }
  (run.action_results ?? []).forEach((result, position) => {
    const index = result.index ?? position;
    const type = result.action_type;
    if (result.started_at && !Number.isNaN(timestamp(result.started_at))) {
      events.push({
        id: `${run.id}:${index}:action_started`,
        kind: "action_started",
        at: result.started_at,
        label: `${type} started`,
        actionType: type,
        status: "started",
      });
    }
    if (result.finished_at && !Number.isNaN(timestamp(result.finished_at))) {
      events.push({
        id: `${run.id}:${index}:action_finished`,
        kind: "action_finished",
        at: result.finished_at,
        label: `${type} ${result.status}`,
        actionType: type,
        status: result.status,
      });
    }
  });
  if (run.finished_at && !Number.isNaN(timestamp(run.finished_at))) {
    events.push({
      id: `${run.id}:run_finished`,
      kind: "run_finished",
      at: run.finished_at,
      label: `${run.kind ?? "run"} ${run.status}`,
      status: run.status,
    });
  }
  return events.sort((a, b) => timestamp(a.at) - timestamp(b.at));
}

export interface TimelineFilter {
  phase: "all" | "started" | "finished";
  actionType: string;
  status: string;
}

export const EMPTY_TIMELINE_FILTER: TimelineFilter = { phase: "all", actionType: "", status: "" };

export function filterTimeline(events: TimelineEvent[], filter: TimelineFilter): TimelineEvent[] {
  return events.filter((event) => {
    if (filter.phase === "started" && !event.kind.endsWith("_started")) return false;
    if (filter.phase === "finished" && !event.kind.endsWith("_finished")) return false;
    if (filter.actionType && event.actionType !== filter.actionType) return false;
    if (filter.status && event.status !== filter.status) return false;
    return true;
  });
}

export function timelineActionTypes(events: TimelineEvent[]): string[] {
  return Array.from(new Set(events.flatMap((event) => (event.actionType ? [event.actionType] : [])))).sort();
}
