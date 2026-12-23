import { render } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Card, ColumnWithCards } from "@/lib/api";

vi.mock("../swimlanes", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../swimlanes")>();
  return {
    ...actual,
    // Vitest cleanup can invoke the spy without arguments; keep that a no-op.
    buildSwimlanes: vi.fn((...args: Parameters<typeof actual.buildSwimlanes>) =>
      args[0] ? actual.buildSwimlanes(...args) : [],
    ),
  };
});

import { buildSwimlanes } from "../swimlanes";
import { SwimlaneBoard } from "../SwimlaneBoard";

const card: Card = {
  id: "task-1",
  number: 1,
  title: "One",
  type_key: "task",
  state_key: "todo",
  assignee_ids: ["alice"],
  version: 1,
};

const columns: ColumnWithCards[] = [
  {
    column: { key: "todo", label: "To do", state_keys: ["todo"], position: 0 },
    cards: [card],
    wip_usage: 1,
    wip_limit: null,
    over_limit: false,
  } as ColumnWithCards,
];

const assigneeName = (id: string) => id;
const selected: string[] = [];
const props = {
  columns,
  group: "assignee" as const,
  assigneeName,
  selectedAssigneeIds: selected,
  selectedPriorities: selected,
  selectedTypeKeys: selected,
  itemKey: (item: Card) => item.id,
  renderCard: (item: Card) => <div>{item.title}</div>,
  dragOverColumn: null,
  onDragOver: vi.fn(),
  onDragLeave: vi.fn(),
  onDrop: vi.fn(),
};

describe("SwimlaneBoard grouping memoization", () => {
  beforeEach(() => vi.mocked(buildSwimlanes).mockClear());

  it("rebuilds lanes only when a grouping input changes", () => {
    const view = render(<SwimlaneBoard {...props} />);
    expect(buildSwimlanes).toHaveBeenCalledTimes(1);

    // Same props (a parent re-render): the memo keeps the previous lanes.
    view.rerender(<SwimlaneBoard {...props} />);
    expect(buildSwimlanes).toHaveBeenCalledTimes(1);

    view.rerender(<SwimlaneBoard {...props} group="priority" />);
    expect(buildSwimlanes).toHaveBeenCalledTimes(2);
  });
});
