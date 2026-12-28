import { describe, expect, it } from "vitest";
import type { TriageBatch } from "@/lib/api";
import {
  emptyTriageDraft,
  toggleAll,
  toggleId,
  triageBatchSummary,
  triageValidationError,
} from "./triageHelpers";

describe("triage selection", () => {
  it("toggles one card without touching the rest", () => {
    expect(toggleId([], "a")).toEqual(["a"]);
    expect(toggleId(["a", "b"], "a")).toEqual(["b"]);
    expect(toggleId(["a"], "b")).toEqual(["a", "b"]);
  });

  it("selects all, then clears when everything is already selected", () => {
    expect(toggleAll([], ["a", "b"])).toEqual(["a", "b"]);
    expect(toggleAll(["a"], ["a", "b"])).toEqual(["a", "b"]);
    expect(toggleAll(["a", "b"], ["a", "b"])).toEqual([]);
  });
});

describe("triage validation", () => {
  it("requires an assignee, an original task and a decline note", () => {
    expect(triageValidationError("assign", emptyTriageDraft)).toMatch(/assignee/i);
    expect(triageValidationError("duplicate", emptyTriageDraft)).toMatch(/original card/i);
    expect(triageValidationError("decline", emptyTriageDraft)).toMatch(/note/i);
    expect(triageValidationError("accept", emptyTriageDraft)).toBeNull();
    expect(
      triageValidationError("assign", { ...emptyTriageDraft, assigneeIds: ["u1"] }),
    ).toBeNull();
    expect(
      triageValidationError("decline", { ...emptyTriageDraft, note: "not a bug" }),
    ).toBeNull();
  });
});

describe("triageBatchSummary", () => {
  it("reports successes and the first failures", () => {
    const batch: TriageBatch = {
      succeeded: 1,
      failed: 1,
      results: [
        { task_id: "11111111-1111", task: { id: "11111111-1111" } as never },
        { task_id: "22222222-2222", code: "conflict", error: "already triaged" },
      ],
    };
    const summary = triageBatchSummary(batch, [{ id: "22222222-2222", number: 14 }]);
    expect(summary).toContain("1 card updated");
    expect(summary).toContain("1 failed");
    expect(summary).toContain("#14: already triaged");
  });

  it("uses the plural form for a clean bulk result", () => {
    expect(triageBatchSummary({ succeeded: 3, failed: 0, results: [] }, [])).toBe("3 cards updated");
  });
});
