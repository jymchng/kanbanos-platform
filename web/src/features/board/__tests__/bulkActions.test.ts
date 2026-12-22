import { describe, expect, it, vi } from "vitest";
import type { WorkflowTransition } from "@/lib/api";
import { BulkActionDeps, BulkCard, runBulkAction, runBulkUndo } from "../bulkActions";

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

describe("bulk undo", () => {
  it("offers undo only for the successful subset", async () => {
    const d = deps({
      archive: vi.fn(async (id: string) => {
        if (id === "2") throw new Error("forbidden");
        return {};
      }),
    });
    const outcomes = await runBulkAction([card("1"), card("2")], { type: "archive" }, d);
    expect(outcomes[0].undo?.kind).toBe("archive");
    expect(outcomes[1].undo).toBeUndefined();

    const restore = vi.fn().mockResolvedValue({});
    const undoOutcomes = await runBulkUndo([outcomes[0].undo!], {
      transitions: vi.fn().mockResolvedValue([]),
      transition: vi.fn().mockResolvedValue({}),
      update: vi.fn().mockResolvedValue({}),
      restore,
    });
    expect(undoOutcomes).toEqual([
      { cardId: "1", number: 1, title: "Card 1", kind: "archive", ok: true, error: undefined },
    ]);
    expect(restore).toHaveBeenCalledWith("1");
  });

  it("moves a card back through the reverse transition", async () => {
    const d = deps({
      transitions: vi.fn().mockResolvedValue([transition("to-review", "review")]),
    });
    const outcomes = await runBulkAction([card("1")], { type: "move", toState: "review" }, d);
    expect(outcomes[0].undo).toMatchObject({ kind: "move", fromState: "todo", toState: "review" });

    const transitionBack = vi.fn().mockResolvedValue({});
    const undoOutcomes = await runBulkUndo([outcomes[0].undo!], {
      transitions: vi.fn().mockResolvedValue([transition("to-todo", "todo")]),
      transition: transitionBack,
      update: vi.fn().mockResolvedValue({}),
      restore: vi.fn().mockResolvedValue({}),
    });
    expect(undoOutcomes[0].ok).toBe(true);
    expect(transitionBack).toHaveBeenCalledWith("1", "to-todo");
  });

  it("reports a per-card conflict without stopping the others", async () => {
    const d = deps({
      update: vi.fn(async (id: string) => {
        if (id === "2") throw new Error("concurrency_conflict");
        return { version: 5 };
      }),
    });
    const outcomes = await runBulkAction(
      [card("1", { assignee_ids: ["old"] }), card("2", { assignee_ids: ["old"] })],
      { type: "assign", assigneeIds: ["new"] },
      d,
    );
    expect(outcomes[1].undo).toBeUndefined();

    const update = vi.fn(async (id: string) => {
      if (id === "2") throw new Error("concurrency_conflict");
      return {};
    });
    const undoOutcomes = await runBulkUndo(
      [
        { kind: "assign", cardId: "1", number: 1, title: "Card 1", previousAssigneeIds: ["old"], version: 5 },
        { kind: "assign", cardId: "2", number: 2, title: "Card 2", previousAssigneeIds: ["old"], version: 3 },
      ],
      {
        transitions: vi.fn().mockResolvedValue([]),
        transition: vi.fn().mockResolvedValue({}),
        update,
        restore: vi.fn().mockResolvedValue({}),
      },
    );
    expect(undoOutcomes.map((outcome) => [outcome.cardId, outcome.ok])).toEqual([
      ["1", true],
      ["2", false],
    ]);
    expect(undoOutcomes[1].error).toBe("concurrency_conflict");
    expect(update).toHaveBeenNthCalledWith(1, "1", { assignee_ids: ["old"] }, 5);
    expect(update).toHaveBeenNthCalledWith(2, "2", { assignee_ids: ["old"] }, 3);
  });
});
