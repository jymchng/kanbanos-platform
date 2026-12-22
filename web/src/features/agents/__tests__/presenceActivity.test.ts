import { describe, expect, it } from "vitest";
import type { BoardActivityEntry } from "@/lib/api";
import {
  activityActorLabel,
  activityDetail,
  activityFiltersFromSearchParams,
  activityFiltersToSearchParams,
  resolveActivityBoardId,
  activityKindLabel,
  emptyActivityFilters,
  filterActivity,
  hasActiveActivityFilters,
  nextActivityOffset,
  presenceName,
  presenceStatusLabel,
  presenceTone,
} from "../presenceActivity";

function entry(overrides: Partial<BoardActivityEntry>): BoardActivityEntry {
  return {
    id: "entry-1",
    kind: "transition",
    action: "task.transitioned",
    occurred_at: "2026-12-01T10:00:00Z",
    ...overrides,
  };
}

describe("filterActivity", () => {
  const entries = [
    entry({ id: "a", kind: "transition", actor_name: "Alice", task_title: "Fix login" }),
    entry({ id: "b", kind: "comment", actor_id: "agent-7", task_title: "Presence page", summary: "Looks good" }),
    entry({ id: "c", kind: "presence", actor_name: "KOS UI Presence" }),
  ];

  it("keeps everything with empty filters", () => {
    expect(filterActivity(entries, emptyActivityFilters).map((e) => e.id)).toEqual(["a", "b", "c"]);
  });

  it("filters by kind", () => {
    expect(filterActivity(entries, { ...emptyActivityFilters, kind: "comment" }).map((e) => e.id)).toEqual(["b"]);
  });

  it("matches the actor name or id, case-insensitively", () => {
    expect(filterActivity(entries, { ...emptyActivityFilters, actor: "alice" }).map((e) => e.id)).toEqual(["a"]);
    expect(filterActivity(entries, { ...emptyActivityFilters, actor: "AGENT-7" }).map((e) => e.id)).toEqual(["b"]);
  });

  it("matches the task title or id", () => {
    expect(filterActivity(entries, { ...emptyActivityFilters, task: "presence" }).map((e) => e.id)).toEqual(["b"]);
    expect(filterActivity(entries, { ...emptyActivityFilters, task: "fix LOGIN" }).map((e) => e.id)).toEqual(["a"]);
  });

  it("searches visible text: summary, action, kind and payload note", () => {
    const searchable = [
      entry({ id: "a", kind: "transition", action: "task.transitioned", summary: "todo -> ready" }),
      entry({ id: "b", kind: "comment", action: "comment.created", summary: "looks good", payload: { note: "claiming" } }),
    ];
    expect(filterActivity(searchable, { ...emptyActivityFilters, text: "READY" }).map((e) => e.id)).toEqual(["a"]);
    expect(filterActivity(searchable, { ...emptyActivityFilters, text: "looks good" }).map((e) => e.id)).toEqual(["b"]);
    expect(filterActivity(searchable, { ...emptyActivityFilters, text: "comment" }).map((e) => e.id)).toEqual(["b"]);
    expect(filterActivity(searchable, { ...emptyActivityFilters, text: "claiming" }).map((e) => e.id)).toEqual(["b"]);
  });

  it("combines filters", () => {
    expect(filterActivity(entries, { kind: "comment", actor: "alice", task: "", text: "" })).toEqual([]);
    expect(
      filterActivity(entries, { kind: "comment", actor: "agent", task: "presence", text: "fix" }).map((e) => e.id),
    ).toEqual([]);
    expect(
      filterActivity(entries, { kind: "comment", actor: "agent", task: "presence", text: "looks" }).map((e) => e.id),
    ).toEqual(["b"]);
  });
});

describe("hasActiveActivityFilters", () => {
  it("is false only for the empty filters", () => {
    expect(hasActiveActivityFilters(emptyActivityFilters)).toBe(false);
    expect(hasActiveActivityFilters({ ...emptyActivityFilters, kind: "presence" })).toBe(true);
    expect(hasActiveActivityFilters({ ...emptyActivityFilters, actor: "  " })).toBe(false);
    expect(hasActiveActivityFilters({ ...emptyActivityFilters, task: "x" })).toBe(true);
    expect(hasActiveActivityFilters({ ...emptyActivityFilters, text: "  " })).toBe(false);
    expect(hasActiveActivityFilters({ ...emptyActivityFilters, text: "login" })).toBe(true);
  });
});

describe("nextActivityOffset", () => {
  it("returns the loaded count while more pages remain", () => {
    expect(nextActivityOffset(50, 120)).toBe(50);
    expect(nextActivityOffset(100, 120)).toBe(100);
  });

  it("stops at the end or with no known total", () => {
    expect(nextActivityOffset(120, 120)).toBeUndefined();
    expect(nextActivityOffset(0, 0)).toBeUndefined();
    expect(nextActivityOffset(10, Number.NaN)).toBeUndefined();
  });
});

describe("activityDetail", () => {
  it("returns a transition note that is not the summary", () => {
    expect(
      activityDetail(entry({ summary: "todo -> implementation", payload: { note: "Claiming the card" } })),
    ).toBe("Claiming the card");
  });

  it("drops an empty or duplicated note", () => {
    expect(activityDetail(entry({ summary: "same", payload: { note: "same" } }))).toBeNull();
    expect(activityDetail(entry({ payload: { note: "  " } }))).toBeNull();
    expect(activityDetail(entry({ payload: null }))).toBeNull();
  });
});

describe("small labels", () => {
  it("maps presence status to a tone and label", () => {
    expect(presenceTone("available")).toBe("green");
    expect(presenceTone("busy")).toBe("amber");
    expect(presenceTone("disabled")).toBe("red");
    expect(presenceTone("offline")).toBe("slate");
    expect(presenceTone(undefined)).toBe("slate");
    expect(presenceStatusLabel("BUSY")).toBe("busy");
    expect(presenceStatusLabel(undefined)).toBe("unknown");
  });

  it("falls back through name, handle and id", () => {
    const base = {
      agent_id: "ca235d45-20c5-4c8d-ac06-9ff7269da0ab",
      tenant_id: "t",
      status: "available",
      active_task_count: 0,
      task_ids: [],
      last_seen_at: "2026-12-01T10:00:00Z",
      updated_at: "2026-12-01T10:00:00Z",
    };
    expect(presenceName({ ...base, agent_name: "Ada", username: "ada" })).toBe("Ada");
    expect(presenceName({ ...base, username: "ada" })).toBe("ada");
    expect(presenceName(base)).toBe("ca235d45");
  });

  it("labels the actor and kind", () => {
    expect(activityActorLabel(entry({ actor_name: "Alice" }))).toBe("Alice");
    expect(activityActorLabel(entry({ actor_id: "a1000000-0000-4000-8000-000000000001" }))).toBe("a1000000");
    expect(activityActorLabel(entry({}))).toBe("system");
    expect(activityKindLabel("task_event")).toBe("Task event");
    expect(activityKindLabel("comment")).toBe("Comment");
  });
});

describe("activity URL state", () => {
  it("round-trips filters and keeps unrelated query keys", () => {
    const base = new URLSearchParams("board=b1&tab=feed");
    const filters = { kind: "comment" as const, actor: "Alice", task: "#12", text: "login" };
    const params = activityFiltersToSearchParams(filters, base);
    expect(params.get("board")).toBe("b1");
    expect(params.get("tab")).toBe("feed");
    expect(params.get("kind")).toBe("comment");
    expect(params.get("q")).toBe("login");
    expect(activityFiltersFromSearchParams(params)).toEqual(filters);
  });

  it("drops defaults and ignores an unknown kind", () => {
    const params = activityFiltersToSearchParams(emptyActivityFilters, new URLSearchParams("board=b1&kind=bogus"));
    expect(params.toString()).toBe("board=b1");
    expect(activityFiltersFromSearchParams(new URLSearchParams("kind=bogus")).kind).toBe("all");
  });

  it("resolves the requested board only when it exists", () => {
    expect(resolveActivityBoardId("b2", ["b1", "b2"])).toBe("b2");
    expect(resolveActivityBoardId("gone", ["b1", "b2"])).toBe("b1");
    expect(resolveActivityBoardId(null, [])).toBe("");
  });
});
