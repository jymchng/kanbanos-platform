import { describe, expect, it, vi } from "vitest";
import {
  AlertRoute,
  applyRoutingAdd,
  parseAlertRoutes,
  parseRouting,
  previewRoutingAdd,
  ROUTING_TEMPLATES,
  templateById,
} from "../routingRules";

const route = (overrides: Partial<AlertRoute> = {}): AlertRoute => ({
  recipients: ["agent-1"],
  ...overrides,
});

describe("routing templates", () => {
  it("builds each starter template from the context", () => {
    const context = { recipient: "agent-1", boardId: "board-1", assigneeId: "user-1" };

    expect(templateById("critical-only")?.build(context)).toEqual({
      priorities: ["critical"],
      recipients: ["agent-1"],
    });
    expect(templateById("per-board")?.build(context)).toEqual({
      board_id: "board-1",
      recipients: ["agent-1"],
    });
    expect(templateById("per-assignee")?.build(context)).toEqual({
      assignee_ids: ["user-1"],
      recipients: ["agent-1"],
    });
    expect(templateById("fallback")?.build(context)).toEqual({ recipients: ["agent-1"] });
    expect(ROUTING_TEMPLATES).toHaveLength(4);
  });

  it("refuses to build a template without its required context", () => {
    expect(templateById("per-board")?.build({ recipient: "agent-1" })).toBeNull();
    expect(templateById("per-assignee")?.build({ recipient: "agent-1" })).toBeNull();
    expect(templateById("critical-only")?.build({ recipient: " " })).toBeNull();
  });
});

describe("previewRoutingAdd", () => {
  it("appends rules and moves catch-alls last", () => {
    const existing = [route({ priorities: ["low"] })];
    const additions = [route({ recipients: ["fallback"] }), route({ priorities: ["high"] })];

    const preview = previewRoutingAdd(existing, additions);

    expect(preview.routes).toEqual([
      existing[0],
      additions[1],
      additions[0],
    ]);
    expect(preview.reordered).toBe(true);
    expect(preview.conflicts).toEqual([]);
  });

  it("flags duplicate criteria as unreachable", () => {
    const existing = [route({ priorities: ["critical"] })];
    const preview = previewRoutingAdd(existing, [route({ priorities: ["critical"], recipients: ["agent-2"] })]);

    expect(preview.conflicts).toEqual([
      expect.objectContaining({ kind: "duplicate-criteria", index: 1 }),
    ]);
  });

  it("flags a second catch-all as unreachable and duplicated", () => {
    const preview = previewRoutingAdd([route({ recipients: ["a"] })], [route({ recipients: ["b"] })]);

    expect(preview.conflicts.map((conflict) => conflict.kind).sort()).toEqual([
      "duplicate-criteria",
      "unreachable",
    ]);
  });

  it("flags rules without recipients", () => {
    const preview = previewRoutingAdd([], [route({ recipients: [] })]);

    expect(preview.conflicts).toEqual([
      expect.objectContaining({ kind: "missing-recipients", index: 0 }),
    ]);
  });
});

describe("applyRoutingAdd", () => {
  it("does not persist anything when the preview has conflicts", async () => {
    const persist = vi.fn();
    const existing = [route({ priorities: ["critical"] })];

    const result = await applyRoutingAdd(
      existing,
      [route({ priorities: ["critical"], recipients: ["agent-2"] })],
      persist,
    );

    expect(result.ok).toBe(false);
    expect(result.routes).toBe(existing);
    expect(result.conflicts).toHaveLength(1);
    expect(persist).not.toHaveBeenCalled();
  });

  it("persists the previewed order on success", async () => {
    const persist = vi.fn();
    const addition = route({ priorities: ["high"] });

    const result = await applyRoutingAdd([], [addition], persist);

    expect(result.ok).toBe(true);
    expect(persist).toHaveBeenCalledWith([addition]);
  });

  it("rolls back to the previous routes when persisting fails", async () => {
    const existing = [route({ priorities: ["low"] })];
    const persist = vi.fn().mockRejectedValue(new Error("network down"));

    const result = await applyRoutingAdd(existing, [route({ priorities: ["high"] })], persist);

    expect(result.ok).toBe(false);
    expect(result.routes).toBe(existing);
    expect(result.error).toBeInstanceOf(Error);
  });
});

describe("parseRouting", () => {
  it("treats empty input as no rules and rejects non-arrays", () => {
    expect(parseRouting("")).toEqual([]);
    expect(() => parseRouting("{}")).toThrow(/JSON array/);
    expect(() => parseRouting("[not json")).toThrow();
  });

  const validId = "a1000000-0000-4000-8000-000000000001";

  it("rejects malformed routes instead of letting the panel crash", () => {
    expect(() => parseAlertRoutes([{}])).toThrow(/recipients/);
    expect(() => parseRouting('[{"recipients":[]}]')).toThrow(/recipients/);
    expect(() => parseRouting('[{"recipients":"agent-1"}]')).toThrow(/recipients/);
    expect(() => parseRouting(`[{"recipients":["${validId}"],"priorities":"high"}]`)).toThrow(/priorities/);
    expect(() => parseRouting(`[{"recipients":["${validId}"],"assignee_ids":[42]}]`)).toThrow(/assignee_ids/);
  });

  it("matches the server's lowercase UUIDv4 validation", () => {
    expect(() => parseRouting(`[{"recipients":["${validId.toUpperCase()}"]}]`)).toThrow(/UUIDv4/);
    expect(() => parseRouting('[{"recipients":["a1000000-0000-5000-8000-000000000001"]}]')).toThrow(/UUIDv4/);
    expect(() => parseRouting(`[{"recipients":["${validId}"],"assignee_ids":["agent-1"]}]`)).toThrow(/UUIDv4/);
    expect(() => parseRouting(`[{"recipients":["${validId}"],"board_id":"board-1"}]`)).toThrow(/UUIDv4/);
  });

  it("surfaces unknown fields", () => {
    expect(() => parseRouting(`[{"recipients":["${validId}"],"mystery":true}]`)).toThrow(/unknown field.*mystery/);
  });

  it("normalizes a valid route", () => {
    expect(parseRouting(`[{"recipients":[" ${validId} "," "],"priorities":[" high ",""],"enabled":true}]`)).toEqual([
      { recipients: [validId], priorities: ["high"], enabled: true },
    ]);
  });
});
