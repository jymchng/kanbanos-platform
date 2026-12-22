import { describe, expect, it, vi } from "vitest";
import type { WorkflowTransition } from "@/lib/api";
import { BulkActionDeps, BulkCard, runBulkAction } from "../bulkActions";

const card = (id: string, overrides: Partial<BulkCard> = {}): BulkCard => ({
  id,
  number: Number(id.replace(/\D/g, "")) || 1,
  title: `Card ${id}`,
  version: 3,
  state_key: "todo",
  tags: [],
  assignee_ids: [],
  ...overrides,
});

const transition = (key: string, to: string): WorkflowTransition => ({
  key,
  from: "todo",
  to,
  label: to,
});

function deps(overrides: Partial<BulkActionDeps> = {}): BulkActionDeps {
  return {
    transitions: vi.fn().mockResolvedValue([]),
    transition: vi.fn().mockResolvedValue({}),
    update: vi.fn().mockResolvedValue({}),
    archive: vi.fn().mockResolvedValue({}),
    cancel: vi.fn().mockResolvedValue({}),
    ...overrides,
  };
}

describe("runBulkAction", () => {
  it("reports per-card outcomes and keeps going after failures", async () => {
    const d = deps({
      transitions: vi.fn(async (id: string) => (id === "1" ? [transition("t1", "review")] : id === "2" ? [transition("t2", "review")] : [])),
      transition: vi.fn(async (id: string) => {
        if (id === "2") throw new Error("boom");
        return {};
      }),
    });
    const outcomes = await runBulkAction([card("1"), card("2"), card("3")], { type: "move", toState: "review" }, d);

    expect(outcomes.map((outcome) => [outcome.cardId, outcome.ok])).toEqual([
      ["1", true],
      ["2", false],
      ["3", false],
    ]);
    expect(outcomes[1].error).toBe("boom");
    expect(outcomes[2].error).toContain("No transition");
    expect(d.transition).toHaveBeenCalledWith("1", "t1");
  });

  it("assigns every card with its own version", async () => {
    const update = vi.fn().mockResolvedValue({});
    await runBulkAction(
      [card("1", { version: 4 }), card("2", { version: 9 })],
      { type: "assign", assigneeIds: ["u1", "u2"] },
      deps({ update }),
    );
    expect(update).toHaveBeenNthCalledWith(1, "1", { assignee_ids: ["u1", "u2"] }, 4);
    expect(update).toHaveBeenNthCalledWith(2, "2", { assignee_ids: ["u1", "u2"] }, 9);
  });

  it("merges a tag without duplicating it", async () => {
    const update = vi.fn().mockResolvedValue({});
    await runBulkAction([card("1", { tags: ["a"] }), card("2", { tags: ["a", "b"] })], { type: "tag", tag: "a" }, deps({ update }));
    expect(update).toHaveBeenNthCalledWith(1, "1", { tags: ["a"] }, 3);
    expect(update).toHaveBeenNthCalledWith(2, "2", { tags: ["a", "b"] }, 3);
  });

  it("archives and cancels through their own endpoints", async () => {
    const d = deps();
    await runBulkAction([card("1")], { type: "archive" }, d);
    expect(d.archive).toHaveBeenCalledWith("1");
    await runBulkAction([card("2")], { type: "cancel", reason: "duplicate" }, d);
    expect(d.cancel).toHaveBeenCalledWith("2", "duplicate");
  });
});
