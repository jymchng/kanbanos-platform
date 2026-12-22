import { describe, expect, it } from "vitest";
import { automationRunQuery, canReplay, canRetry, EMPTY_RUN_FILTERS, runLabel } from "../automationRuns";

describe("automation run history query", () => {
  it("maps the page to limit/offset", () => {
    expect(automationRunQuery(EMPTY_RUN_FILTERS, 0, 10)).toEqual({ limit: 10, offset: 0 });
    expect(automationRunQuery(EMPTY_RUN_FILTERS, 3, 10)).toEqual({ limit: 10, offset: 30 });
    expect(automationRunQuery(EMPTY_RUN_FILTERS, -1, 10)).toEqual({ limit: 10, offset: 0 });
  });

  it("forwards only active filters, trimming text", () => {
    expect(
      automationRunQuery(
        { status: "failed", trigger: " task_stale ", taskId: " task-1 ", dryRun: "true" },
        1,
        5,
      ),
    ).toEqual({
      limit: 5,
      offset: 5,
      status: "failed",
      trigger: "task_stale",
      task_id: "task-1",
      dry_run: true,
    });
    expect(automationRunQuery({ ...EMPTY_RUN_FILTERS, dryRun: "false" }, 0, 10)).toEqual({
      limit: 10,
      offset: 0,
      dry_run: false,
    });
  });

  it("labels dry runs distinctly from real runs", () => {
    expect(runLabel({ dry_run: true, status: "dry_run" })).toBe("dry run");
    expect(runLabel({ dry_run: false, status: "failed" })).toBe("failed");
  });

  it("offers retry only for finished runs with failed actions", () => {
    expect(canRetry({ status: "failed", action_results: [{ status: "failed" }] })).toBe(true);
    expect(canRetry({ status: "failed", action_results: [{ status: "completed" }] })).toBe(false);
    expect(canRetry({ status: "failed", dry_run: true, action_results: [{ status: "failed" }] })).toBe(false);
    expect(canRetry({ status: "running", action_results: [{ status: "failed" }] })).toBe(false);
    expect(canReplay({ status: "completed" })).toBe(true);
    expect(canReplay({ status: "running" })).toBe(false);
  });
});
