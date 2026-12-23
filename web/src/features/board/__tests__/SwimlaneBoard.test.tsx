import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import type { Card, ColumnWithCards } from "@/lib/api";
import { SwimlaneBoard } from "../SwimlaneBoard";

const card = (id: string, title: string, assignee?: string): Card =>
  ({
    id,
    number: Number(id),
    title,
    type_key: "task",
    state_key: "todo",
    assignee_ids: assignee ? [assignee] : [],
  }) as Card;

const columns: ColumnWithCards[] = [
  {
    column: { key: "todo", label: "To do", state_keys: ["todo"], position: 0 },
    cards: [card("1", "Alpha card", "alice"), card("2", "Beta card", "bob")],
    wip_usage: 2,
    wip_limit: null,
    over_limit: false,
  } as ColumnWithCards,
  {
    column: { key: "done", label: "Done", state_keys: ["done"], position: 1 },
    cards: [card("3", "Gamma card", "alice")],
    wip_usage: 1,
    wip_limit: null,
    over_limit: false,
  } as ColumnWithCards,
];

function renderBoard(overrides: Partial<Parameters<typeof SwimlaneBoard>[0]> = {}) {
  const props = {
    columns,
    group: "assignee" as const,
    assigneeName: (id: string) => (id === "alice" ? "Alice" : "Bob"),
    selectedAssigneeIds: [],
    selectedPriorities: [],
    selectedTypeKeys: [],
    itemKey: (item: Card) => item.id,
    renderCard: (item: Card) => <div>{item.title}</div>,
    dragOverColumn: null,
    onDragOver: vi.fn(),
    onDragLeave: vi.fn(),
    onDrop: vi.fn(),
    ...overrides,
  };
  return { ...render(<SwimlaneBoard {...props} />), props };
}

describe("SwimlaneBoard", () => {
  it("renders one collapsible lane per group with its cards", async () => {
    renderBoard();
    expect(screen.getByRole("region", { name: "Alice swimlane" })).toBeTruthy();
    expect(screen.getByRole("region", { name: "Bob swimlane" })).toBeTruthy();
    expect(screen.getByText("Alpha card")).toBeTruthy();
    expect(screen.getByText("Gamma card")).toBeTruthy();

    const header = screen.getByRole("button", { name: /Alice/ });
    expect(header.getAttribute("aria-expanded")).toBe("true");
    await userEvent.click(header);
    expect(header.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByText("Alpha card")).toBeNull();
    expect(screen.queryByText("Gamma card")).toBeNull();
  });

  it("renders an explicit empty state for a selected lane with no cards", () => {
    renderBoard({ columns: [], selectedAssigneeIds: ["ghost"], assigneeName: (id) => id });
    expect(screen.getByRole("region", { name: "ghost swimlane" })).toBeTruthy();
    expect(screen.getByText(/No cards match the current filters in this lane/)).toBeTruthy();
  });

  it("restores a collapsed lane after remount", async () => {
    window.localStorage.clear();
    const first = renderBoard({ boardId: "b1", viewId: "v1" });
    await userEvent.click(screen.getByRole("button", { name: /Alice/ }));
    expect(screen.queryByText("Alpha card")).toBeNull();
    first.unmount();

    renderBoard({ boardId: "b1", viewId: "v1" });
    expect(screen.getByRole("button", { name: /Alice/ }).getAttribute("aria-expanded")).toBe("false");
    window.localStorage.clear();
  });

  it("forwards drag-over and drop to the underlying workflow column", () => {
    const onDragOver = vi.fn();
    const onDrop = vi.fn();
    renderBoard({ onDragOver, onDrop });
    const cell = screen.getByRole("region", { name: "Alice / To do" });
    fireEvent.dragOver(cell);
    expect(onDragOver).toHaveBeenCalledTimes(1);
    expect(onDragOver.mock.calls[0][1].column.key).toBe("todo");
    fireEvent.drop(cell);
    expect(onDrop).toHaveBeenCalledTimes(1);
    expect(onDrop.mock.calls[0][0].column.key).toBe("todo");
  });
});
