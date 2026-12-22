import { describe, expect, it } from "vitest";
import type { Card } from "@/lib/api";
import { UNASSIGNED_WORKLOAD, WorkloadRow, buildWorkload, cardPoints, formatPoints } from "../workload";

const card = (overrides: Partial<Card> & { id: string }): Card => ({
  number: 1,
  title: "Card",
  type_key: "task",
  state_key: "todo",
  version: 1,
  ...overrides,
});

describe("cardPoints", () => {
  it("reads a numeric points field and falls back to one", () => {
    expect(cardPoints(card({ id: "a", fields: { story_points: 5 } }))).toBe(5);
    expect(cardPoints(card({ id: "b", fields: { points: "3" } }))).toBe(3);
    expect(cardPoints(card({ id: "c", fields: { estimate: 2.5 } }))).toBe(2.5);
    expect(cardPoints(card({ id: "d" }))).toBe(1);
    expect(cardPoints(card({ id: "e", fields: { story_points: "nope" } }))).toBe(1);
  });
});

describe("buildWorkload", () => {
  it("groups open cards and points per assignee, excluding cancelled cards", () => {
    const rows = buildWorkload(
      [
        card({ id: "1", assignee_ids: ["u1"], fields: { points: 3 } }),
        card({ id: "2", assignee_ids: ["u1", "u2"], fields: { points: 2 } }),
        card({ id: "3", assignee_ids: ["u2"] }),
        card({ id: "4", assignee_ids: ["u1"], cancelled_at: "2026-01-01T00:00:00Z", fields: { points: 100 } }),
      ],
      { assigneeName: (id) => ({ u1: "Ada", u2: "Bo" })[id] ?? id },
    );
    const byId = new Map<string, WorkloadRow>(rows.map((row) => [row.id, row]));
    expect(byId.get("u1")?.openCards).toBe(2);
    expect(byId.get("u1")?.points).toBe(5);
    expect(byId.get("u1")?.name).toBe("Ada");
    expect(byId.get("u2")?.openCards).toBe(2);
    expect(byId.get("u2")?.points).toBe(3);
    expect(rows[0].id).toBe("u1");
  });

  it("keeps unassigned cards in their own bucket, last", () => {
    const rows = buildWorkload([
      card({ id: "1", assignee_ids: [] }),
      card({ id: "2", assignee_ids: ["u1"], fields: { points: 4 } }),
    ]);
    expect(rows[rows.length - 1].id).toBe(UNASSIGNED_WORKLOAD);
    expect(rows[rows.length - 1].openCards).toBe(1);
  });

  it("marks a bucket overloaded above capacity", () => {
    const rows = buildWorkload(
      [
        card({ id: "1", assignee_ids: ["u1"], fields: { points: 6 } }),
        card({ id: "2", assignee_ids: ["u1"], fields: { points: 3 } }),
        card({ id: "3", assignee_ids: ["u2"], fields: { points: 8 } }),
      ],
      { capacity: 8 },
    );
    const byId = new Map<string, WorkloadRow>(rows.map((row) => [row.id, row]));
    expect(byId.get("u1")?.overloaded).toBe(true);
    expect(byId.get("u2")?.overloaded).toBe(false);
  });
});

describe("formatPoints", () => {
  it("keeps integers clean and trims fractional zeros", () => {
    expect(formatPoints(3)).toBe("3");
    expect(formatPoints(3.5)).toBe("3.5");
    expect(formatPoints(3.0)).toBe("3");
  });
});
