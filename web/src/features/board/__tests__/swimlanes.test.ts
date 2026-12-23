import { afterEach, describe, expect, it } from "vitest";
import type { Card, ColumnWithCards } from "@/lib/api";
import { UNASSIGNED } from "../boardFilters";
import { buildSwimlanes, readCollapsedLanes, readSwimlane, writeCollapsedLanes, writeSwimlane } from "../swimlanes";

const card = (id: string, patch: Partial<Card> = {}): Card =>
  ({
    id,
    number: Number(id.replace(/\D/g, "")) || 1,
    title: `Card ${id}`,
    type_key: "task",
    state_key: "backlog",
    ...patch,
  }) as Card;

const column = (key: string, label: string, cards: Card[]): ColumnWithCards =>
  ({
    column: { key, label, state_keys: [key], position: 0 },
    cards,
    wip_usage: cards.length,
    wip_limit: null,
    over_limit: false,
  }) as ColumnWithCards;

afterEach(() => window.localStorage.clear());

describe("buildSwimlanes", () => {
  it("groups by assignee, first assignee only, with unassigned last", () => {
    const columns = [
      column("todo", "To do", [
        card("1", { assignee_ids: ["bob"] }),
        card("2", { assignee_ids: ["alice", "bob"] }),
        card("3", { assignee_ids: [] }),
      ]),
      column("done", "Done", [card("4", { assignee_ids: ["alice"] })]),
    ];
    const lanes = buildSwimlanes(columns, "assignee", { assigneeName: (id) => id.toUpperCase() });

    expect(lanes.map((lane) => lane.key)).toEqual(["alice", "bob", UNASSIGNED]);
    expect(lanes.map((lane) => lane.label)).toEqual(["ALICE", "BOB", "Unassigned"]);
    expect(lanes[0].cardsByColumn.get("todo")?.map((c) => c.id)).toEqual(["2"]);
    expect(lanes[0].cardsByColumn.get("done")?.map((c) => c.id)).toEqual(["4"]);
    expect(lanes[1].cardsByColumn.get("todo")?.map((c) => c.id)).toEqual(["1"]);
    expect(lanes[2].total).toBe(1);
  });

  it("orders priority lanes from critical to none", () => {
    const columns = [
      column("todo", "To do", [
        card("1", { priority: "low" }),
        card("2", { priority: "critical" }),
        card("3", { priority: undefined }),
        card("4", { priority: "high" }),
      ]),
    ];
    expect(buildSwimlanes(columns, "priority").map((lane) => lane.key)).toEqual([
      "critical",
      "high",
      "low",
      "none",
    ]);
  });

  it("groups by task type", () => {
    const columns = [
      column("todo", "To do", [
        card("1", { type_key: "bug" }),
        card("2", { type_key: "task" }),
        card("3", { type_key: "bug" }),
      ]),
    ];
    const lanes = buildSwimlanes(columns, "type");
    expect(lanes.map((lane) => [lane.key, lane.total])).toEqual([
      ["bug", 2],
      ["task", 1],
    ]);
  });

  it("keeps selected filter values as empty lanes", () => {
    const lanes = buildSwimlanes([column("todo", "To do", [])], "assignee", {
      selectedAssigneeIds: [UNASSIGNED, "alice"],
      assigneeName: (id) => id,
    });
    expect(lanes.map((lane) => lane.key)).toEqual(["alice", UNASSIGNED]);
    expect(lanes.every((lane) => lane.total === 0)).toBe(true);
  });

  it("returns no lanes when grouping is off", () => {
    expect(buildSwimlanes([column("todo", "To do", [card("1")])], "none")).toEqual([]);
  });
});

describe("swimlane persistence", () => {
  it("remembers the grouping per board and view", () => {
    writeSwimlane("board-1", "view-1", "priority");
    writeSwimlane("board-1", "default", "type");
    writeSwimlane("board-2", "view-1", "assignee");

    expect(readSwimlane("board-1", "view-1")).toBe("priority");
    expect(readSwimlane("board-1", "default")).toBe("type");
    expect(readSwimlane("board-2", "view-1")).toBe("assignee");
    expect(readSwimlane("board-2", "other")).toBe("none");

    writeSwimlane("board-1", "view-1", "none");
    expect(readSwimlane("board-1", "view-1")).toBe("none");
  });

  it("remembers collapsed lanes per board, view and grouping", () => {
    const collapsed = new Set(["alice", "bob"]);
    writeCollapsedLanes("board-1", "view-1", "assignee", collapsed);
    expect(readCollapsedLanes("board-1", "view-1", "assignee")).toEqual(collapsed);
    expect(readCollapsedLanes("board-1", "view-1", "priority")).toEqual(new Set());
    expect(readCollapsedLanes("board-2", "view-1", "assignee")).toEqual(new Set());

    writeCollapsedLanes("board-1", "view-1", "assignee", new Set());
    expect(readCollapsedLanes("board-1", "view-1", "assignee")).toEqual(new Set());
  });
});
