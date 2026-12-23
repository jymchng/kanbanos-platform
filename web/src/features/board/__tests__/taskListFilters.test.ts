import { describe, expect, it } from "vitest";
import { emptyTaskListFilters, hasTaskListFilters, parseTaskListFilters, writeTaskListFilters } from "../taskListFilters";

describe("task list URL filters", () => {
  it("round-trips every filter and keeps unrelated keys", () => {
    const filters = {
      type: "bug",
      state: "review",
      priority: "high",
      blocked: "true",
      resolution: "duplicate",
      sort: "votes",
      voted: true,
      milestone: "m1",
      component: "c1",
      affects: "v1",
      fix: "v2",
      group: "fix_version" as const,
      q: "login",
    };
    const params = writeTaskListFilters(new URLSearchParams("task=t1&saved=s1"), filters);
    expect(params.get("task")).toBe("t1");
    expect(params.get("saved")).toBe("s1");
    expect(params.get("voted")).toBe("1");
    expect(parseTaskListFilters(params)).toEqual(filters);
  });

  it("omits defaults and falls back for an unknown group", () => {
    const params = writeTaskListFilters(new URLSearchParams("group=bogus&task=t1"), emptyTaskListFilters);
    expect(params.toString()).toBe("task=t1");
    expect(parseTaskListFilters(new URLSearchParams("group=bogus")).group).toBe("none");
  });

  it("detects an active filter", () => {
    expect(hasTaskListFilters(emptyTaskListFilters)).toBe(false);
    expect(hasTaskListFilters({ ...emptyTaskListFilters, q: "x" })).toBe(true);
    expect(hasTaskListFilters({ ...emptyTaskListFilters, voted: true })).toBe(true);
  });
});
