import { describe, expect, it } from "vitest";
import type { AutomationRun } from "@/lib/api";
import {
  diffRunActions,
  filterTimeline,
  runTimeline,
  timelineActionTypes,
} from "../runDiff";

function result(
  index: number,
  action_type: string,
  status: string,
  error = "",
  started_at = "2026-12-22T10:00:00Z",
  finished_at: string | null = "2026-12-22T10:00:05Z",
) {
  return { index, action_type, status, error, started_at, finished_at };
}

function run(id: string, action_results: ReturnType<typeof result>[]): AutomationRun {
  return {
    id,
    tenant_id: "t1",
    automation_id: "auto-1",
    status: "failed",
    action_results,
    started_at: "2026-12-22T10:00:00Z",
    finished_at: "2026-12-22T10:05:00Z",
  };
}

describe("diffRunActions", () => {
  it("aligns by index and classifies matching, fixed, failed, skipped and missing actions", () => {
    const origin = run("origin", [
      result(0, "add_tag", "completed"),
      result(1, "create_comment", "failed", "boom"),
      result(2, "send_notification", "skipped"),
      result(3, "change_status", "failed", "invalid transition"),
    ]);
    const child = run("child", [
      result(0, "add_tag", "completed"),
      result(1, "create_comment", "completed"),
      result(2, "send_notification", "skipped"),
      result(3, "change_status", "failed", "invalid transition"),
      result(4, "add_tag", "completed"),
    ]);

    const rows = diffRunActions(origin, child);
    expect(rows.map((row) => [row.index, row.state])).toEqual([
      [0, "matching"],
      [1, "fixed"],
      [2, "skipped"],
      [3, "failed"],
      [4, "missing"],
    ]);
    expect(rows[3].child?.error).toBe("invalid transition");
  });

  it("marks a changed outcome that is neither a fix nor a failure", () => {
    const rows = diffRunActions(
      run("origin", [result(0, "add_tag", "completed")]),
      run("child", [result(0, "add_tag", "skipped")]),
    );
    expect(rows[0].state).toBe("skipped");

    const changed = diffRunActions(
      run("origin", [result(0, "add_tag", "skipped")]),
      run("child", [result(0, "add_tag", "completed")]),
    );
    expect(changed[0].state).toBe("changed");
  });
});

describe("runTimeline", () => {
  const origin = run("origin", [
    result(0, "add_tag", "completed", "", "2026-12-22T10:01:00Z", "2026-12-22T10:02:00Z"),
    result(1, "create_comment", "failed", "boom", "2026-12-22T10:02:30Z", "2026-12-22T10:03:00Z"),
  ]);

  it("orders run and action started/finished events", () => {
    const events = runTimeline(origin);
    expect(events.map((event) => event.kind)).toEqual([
      "run_started",
      "action_started",
      "action_finished",
      "action_started",
      "action_finished",
      "run_finished",
    ]);
    expect(events[4].status).toBe("failed");
  });

  it("filters by phase, action type and status", () => {
    const events = runTimeline(origin);
    expect(filterTimeline(events, { phase: "started", actionType: "", status: "" })).toHaveLength(3);
    expect(filterTimeline(events, { phase: "finished", actionType: "", status: "" })).toHaveLength(3);
    expect(filterTimeline(events, { phase: "all", actionType: "add_tag", status: "" })).toHaveLength(2);
    expect(filterTimeline(events, { phase: "finished", actionType: "", status: "failed" })).toHaveLength(2);
    expect(timelineActionTypes(events)).toEqual(["add_tag", "create_comment"]);
  });
});
