import { describe, expect, it } from "vitest";
import type { BoardSnapshot, Card, ReviewQueueItem, Task, WorkflowTransition } from "@/lib/api";
import { buildReviewItems, moveReviewIndex, rankReviewTransitions } from "../reviewHelpers";

function card(overrides: Partial<Card> & { id: string; number: number; title: string; state_key: string }): Card {
  return { type_key: "task", version: 1, ...overrides };
}

function task(
  overrides: Partial<Task> & { id: string; number: number; title: string; state_key: string },
): Task {
  return {
    tenant_id: "tenant-1",
    workspace_id: "ws-1",
    type_key: "task",
    workflow_key: "software_dev",
    assignee_ids: [],
    version: 1,
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

function queueItem(overrides: Partial<ReviewQueueItem> & { task_id: string }): ReviewQueueItem {
  return {
    id: `review-${overrides.task_id}`,
    tenant_id: "tenant-1",
    reviewer_id: "user-1",
    status: "pending",
    requested_at: "2026-01-01T00:00:00Z",
    task_title: "Queued task",
    task_type_key: "task",
    task_state_key: "review",
    ...overrides,
  };
}

function snapshot(
  columns: Array<{ label: string; stateKeys: string[]; cards: Card[] }>,
  name = "Engineering",
): BoardSnapshot {
  const definitionColumns = columns.map((column, index) => ({
    key: column.stateKeys[0] ?? `column-${index}`,
    label: column.label,
    state_keys: column.stateKeys,
  }));
  return {
    definition: {
      id: "board-1",
      tenant_id: "tenant-1",
      workspace_id: "ws-1",
      key: "eng",
      name,
      workflow_key: "software_dev",
      columns: definitionColumns,
    },
    columns: columns.map((column, index) => ({
      column: definitionColumns[index],
      cards: column.cards,
      wip_usage: column.cards.length,
      wip_limit: null,
      over_limit: false,
    })),
    total: columns.reduce((total, column) => total + column.cards.length, 0),
  };
}

describe("buildReviewItems", () => {
  it("takes cards from review-like columns and review-state cards elsewhere", () => {
    const items = buildReviewItems(
      [
        snapshot([
          {
            label: "Review",
            stateKeys: ["in_review"],
            cards: [card({ id: "a", number: 1, title: "Needs review", state_key: "in_review" })],
          },
          {
            label: "In progress",
            stateKeys: ["in_progress"],
            cards: [
              card({ id: "b", number: 2, title: "Odd review state", state_key: "changes_requested" }),
              card({ id: "c", number: 3, title: "Not review", state_key: "in_progress" }),
            ],
          },
        ]),
      ],
      [],
    );
    expect(items.map((entry) => entry.id)).toEqual(["a", "b"]);
    expect(items[0].boardName).toBe("Engineering");
    expect(items[0].origin).toBe("board");
  });

  it("dedupes board and task-list entries and sorts by number", () => {
    const items = buildReviewItems(
      [
        snapshot([
          {
            label: "Review",
            stateKeys: ["review"],
            cards: [card({ id: "b", number: 20, title: "On the board", state_key: "review" })],
          },
        ]),
      ],
      [
        task({ id: "b", number: 20, title: "On the board", state_key: "review" }),
        task({ id: "a", number: 3, title: "Only in the list", state_key: "pending_approval" }),
        task({ id: "c", number: 4, title: "Not review", state_key: "in_progress" }),
      ],
    );
    expect(items.map((entry) => entry.id)).toEqual(["a", "b"]);
    expect(items.find((entry) => entry.id === "b")?.boardName).toBe("Engineering");
    expect(items.find((entry) => entry.id === "a")?.origin).toBe("task-list");
  });

  it("marks queue requests addressed to me and adds queue-only tasks", () => {
    const items = buildReviewItems(
      [
        snapshot([
          {
            label: "Review",
            stateKeys: ["review"],
            cards: [card({ id: "a", number: 1, title: "Board item", state_key: "review" })],
          },
        ]),
      ],
      [],
      [
        queueItem({ task_id: "a", id: "review-a", requested_by: "user-9" }),
        queueItem({ task_id: "z", task_title: "Queue only", task_priority: "high", board_id: null }),
      ],
    );
    expect(items.map((entry) => entry.id)).toEqual(["a", "z"]);
    const boardItem = items.find((entry) => entry.id === "a");
    expect(boardItem?.requestedFromMe).toBe(true);
    expect(boardItem?.reviewId).toBe("review-a");
    expect(boardItem?.requestedBy).toBe("user-9");
    const queueOnly = items.find((entry) => entry.id === "z");
    expect(queueOnly?.title).toBe("Queue only");
    expect(queueOnly?.priority).toBe("high");
    expect(queueOnly?.requestedFromMe).toBe(true);
    expect(queueOnly?.origin).toBe("task-list");
  });
});

describe("moveReviewIndex", () => {
  it("clamps at both ends and handles empty lists", () => {
    expect(moveReviewIndex(0, 3, 1)).toBe(1);
    expect(moveReviewIndex(2, 3, 1)).toBe(2);
    expect(moveReviewIndex(1, 3, -1)).toBe(0);
    expect(moveReviewIndex(0, 0, 1)).toBe(0);
  });
});

describe("rankReviewTransitions", () => {
  const transition = (key: string, to: string, label?: string): WorkflowTransition => ({
    key,
    from: "review",
    to,
    label: label ?? key,
  });

  it("puts approve-like transitions first for approve", () => {
    const ranked = rankReviewTransitions(
      [transition("reject", "in_progress"), transition("approve", "done"), transition("comment", "review")],
      "approve",
    );
    expect(ranked.map((entry) => entry.key)).toEqual(["approve", "reject", "comment"]);
  });

  it("puts request-changes transitions first for request changes", () => {
    const ranked = rankReviewTransitions(
      [transition("approve", "done"), transition("request_changes", "in_progress")],
      "request_changes",
    );
    expect(ranked[0].key).toBe("request_changes");
  });

  it("keeps every transition available", () => {
    const all = [transition("a", "x"), transition("b", "y")];
    expect(rankReviewTransitions(all, "approve")).toHaveLength(2);
  });
});
